package ui

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agyprovider"
)

// TestAgyProviderBridgePointsAgyAtLocalGateway checks the whole chain of an
// OpenAI-protocol provider: the app starts a loopback gateway, agy's launch
// spec gets its URL, the generated env file carries the same URL, and the
// gateway translates a Gemini turn into an OpenAI call.
func TestAgyProviderBridgePointsAgyAtLocalGateway(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []map[string]any
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-test","object":"model"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(body, &parsed)
		mu.Lock()
		requests = append(requests, parsed)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"gpt-test",
		  "choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"bridged answer"}}],
		  "usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`)
	}))
	defer endpoint.Close()

	dataDir := t.TempDir()
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: dataDir})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	app.Env = agent.Environment{Env: env, AgyPath: "/bin/sh", AgyVersion: "1.5.24"}
	old := agent.LaunchSpec{ID: agent.AgyID, Name: "Antigravity", Command: "/bin/sh", Args: []string{"acp"}, Env: env}
	app.Agents = []agent.LaunchSpec{old}
	app.AgentIndex = 0
	chat := app.activeChat()
	chat.Agent = old

	app.AgyProviderDraft = agyprovider.Config{
		Enabled:   true,
		Protocol:  agyprovider.ProtocolOpenAI,
		Streaming: agyprovider.StreamingAlways,
		Tools:     agyprovider.ToolDrop,
		BaseURL:   endpoint.URL,
		APIKey:    "sk-test",
	}
	app.saveAgyProvider()
	app.Flush()

	if notice := app.AgyProviderNotice; notice == "" || strings.HasPrefix(notice, "⚠") {
		t.Fatalf("notice = %q", notice)
	}
	gatewayURL := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv)
	if !strings.HasPrefix(gatewayURL, "http://127.0.0.1:") || !strings.HasSuffix(gatewayURL, "/v1beta") {
		t.Fatalf("%s = %q, want the loopback gateway", agyprovider.GatewayURLEnv, gatewayURL)
	}
	if strings.Contains(gatewayURL, "://"+strings.TrimPrefix(endpoint.URL, "http://")+"/") {
		t.Fatalf("agy points at the endpoint instead of the bridge: %q", gatewayURL)
	}
	if got := envEntry(app.Agents[0].Env, agyprovider.GatewayAPIKeyEnv); got != "sk-test" {
		t.Errorf("%s = %q", agyprovider.GatewayAPIKeyEnv, got)
	}

	// The generated env file must carry the bridge URL too, so a --env-file
	// launch reaches the same gateway as the exported environment.
	envData, err := os.ReadFile(filepath.Join(dataDir, agyprovider.EnvFileName))
	if err != nil {
		t.Fatalf("env file: %v", err)
	}
	if !strings.Contains(string(envData), agyprovider.GatewayURLEnv+"="+gatewayURL) {
		t.Errorf("env file = %q, want the bridge URL %q", envData, gatewayURL)
	}

	// A turn through the bridge reaches the endpoint as an OpenAI call.
	response, err := http.Post(gatewayURL+"/models/gpt-test:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		  "labels":{"client":"antigravity-cli"},
		  "tools":[{"functionDeclarations":[{"name":"read_file","parameters":{"type":"object","properties":{}}}]}]}`))
	if err != nil {
		t.Fatalf("bridge turn: %v", err)
	}
	defer response.Body.Close()
	stream, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(stream), "bridged answer") {
		t.Fatalf("stream = %q", stream)
	}
	mu.Lock()
	calls := len(requests)
	var last map[string]any
	if calls > 0 {
		last = requests[calls-1]
	}
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("endpoint calls = %d", calls)
	}
	if _, ok := last["tools"]; ok {
		t.Errorf("tools reached the endpoint despite ToolDrop: %+v", last["tools"])
	}
	if stream, _ := last["stream"].(bool); stream {
		t.Errorf("streaming mode Always sent stream=true")
	}

	// Disabling changes new launches. Existing gateway URLs keep working
	// until shutdown, since connected child environments cannot be replaced.
	app.AgyProviderDraft.Enabled = false
	app.saveAgyProvider()
	app.Flush()
	if got := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv); got != "" {
		t.Errorf("disabled provider exports %s=%q", agyprovider.GatewayURLEnv, got)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	response, err = client.Get(gatewayURL + "/models")
	if err != nil {
		t.Fatalf("disabled provider broke an existing gateway URL: %v", err)
	}
	response.Body.Close()
	app.Shutdown()
	if response, err := client.Get(gatewayURL + "/models"); err == nil {
		response.Body.Close()
		t.Error("the gateway still answers after shutdown")
	}
}

// Even a plain Gemini provider needs the bridge for Auto JSON compatibility.
func TestAgyProviderGeminiUsesStreamingBridge(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	provider := agyprovider.Config{Enabled: true, BaseURL: "https://api.example.com/v1beta"}
	app.AgyProvider = provider
	got := app.agyProvider()
	if got == nil {
		t.Fatal("provider was dropped")
	}
	if app.agyBridge.server == nil || got.BaseURL != app.agyBridge.server.URL {
		t.Fatalf("Gemini provider did not use the bridge: %+v", got)
	}
	if app.AgyProvider.BaseURL != provider.BaseURL {
		t.Error("bridge changed the saved upstream URL")
	}
}

func TestAgyBridgeConfigMapsOptions(t *testing.T) {
	provider := agyprovider.Config{
		Enabled:   true,
		Protocol:  agyprovider.ProtocolAnthropic,
		Streaming: agyprovider.StreamingAlways,
		Tools:     agyprovider.ToolDrop,
		BaseURL:   "https://api.anthropic.com/v1",
		APIKey:    "sk-ant",
		Headers:   "x-tenant: t1",
	}.Normalize()
	config, err := agyBridgeConfig(provider)
	if err != nil {
		t.Fatalf("agyBridgeConfig: %v", err)
	}
	if config.Protocol != "anthropic" || config.Streaming != "always" || config.Tools != "drop" {
		t.Fatalf("config = %+v", config)
	}
	if config.BaseURL != "https://api.anthropic.com/v1" || config.APIKey != "sk-ant" || config.Headers != "x-tenant: t1" {
		t.Fatalf("config = %+v", config)
	}
	gemini, err := agyBridgeConfig(agyprovider.Config{Enabled: true, Protocol: agyprovider.ProtocolGemini, Models: []string{"m"}})
	if err != nil {
		t.Fatalf("agyBridgeConfig: %v", err)
	}
	if gemini.Protocol != "gemini" {
		t.Fatalf("gemini protocol = %q", gemini.Protocol)
	}
	limited := agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolOpenAI,
		BaseURL:  "https://api.example.com/v1",
		ModelEntries: []agyprovider.ModelEntry{{
			ID:              "m",
			ContextWindow:   128000,
			MaxOutputTokens: 4096,
		}},
	}.Normalize()
	config, err = agyBridgeConfig(limited)
	if err != nil {
		t.Fatalf("agyBridgeConfig limits: %v", err)
	}
	if got := config.Limits["m"]; got.ContextWindow != 128000 || got.MaxOutputTokens != 4096 {
		t.Fatalf("limits = %+v", config.Limits)
	}
}

func TestAgyBridgeKeyTracksRelevantFields(t *testing.T) {
	base := agyprovider.Config{Enabled: true, Protocol: agyprovider.ProtocolOpenAI, BaseURL: "https://api.example.com/v1"}.Normalize()
	first, err := agyBridgeConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	same, _ := agyBridgeConfig(base)
	if bridgeKey(first) != bridgeKey(same) {
		t.Fatal("the same configuration produced different keys")
	}
	changed := base
	changed.Tools = agyprovider.ToolDrop
	other, _ := agyBridgeConfig(changed)
	if bridgeKey(first) == bridgeKey(other) {
		t.Fatal("a tool-policy change kept the old bridge key")
	}
	limited := base
	limited.ModelEntries = []agyprovider.ModelEntry{{ID: "m", ContextWindow: 128000, MaxOutputTokens: 4096}}
	limited.Models = []string{"m"}
	limitedBridge, _ := agyBridgeConfig(limited)
	if bridgeKey(first) == bridgeKey(limitedBridge) {
		t.Fatal("a token-limit change kept the old bridge key")
	}
}

func TestSettingsAgyProviderProtocolChoices(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Antigravity provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"Protocol", "Gemini compatible", "OpenAI compatible", "Anthropic compatible", "Streaming", "Tools", "Passthrough", "Drop"} {
		if !tt.HasText(want) {
			t.Errorf("provider settings missing %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("OpenAI compatible"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.AgyProviderDraft.EffectiveProtocol() != agyprovider.ProtocolOpenAI {
		t.Fatalf("protocol = %q", app.AgyProviderDraft.EffectiveProtocol())
	}
	if err := tt.Click("Drop"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.AgyProviderDraft.EffectiveTools() != agyprovider.ToolDrop {
		t.Fatalf("tools = %q", app.AgyProviderDraft.EffectiveTools())
	}
}

// TestAgyProviderCuratedModelsServeAGYList checks the settings-panel list end to
// end: saving it starts a bridge that answers agy's model route with exactly
// those ids, even for a Gemini provider that would otherwise be used directly.
func TestAgyProviderCuratedModelsServeAGYList(t *testing.T) {
	dataDir := t.TempDir()
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: dataDir})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	app.Env = agent.Environment{Env: env, AgyPath: "/bin/sh", AgyVersion: "1.5.24"}
	old := agent.LaunchSpec{ID: agent.AgyID, Name: "Antigravity", Command: "/bin/sh", Args: []string{"acp"}, Env: env}
	app.Agents = []agent.LaunchSpec{old}
	app.AgentIndex = 0
	app.activeChat().Agent = old

	app.AgyProviderDraft = agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolGemini,
		BaseURL:  "https://gemini.example.com/v1beta",
	}
	app.AgyProviderDraft.ModelEntries = []agyprovider.ModelEntry{
		{ID: "  custom-a ", Reasoning: " HIGH ", ContextWindow: 128000, MaxOutputTokens: 4096},
		{ID: "custom-b"},
		{ID: "custom-a"},
		{ID: "   "},
	}
	app.saveAgyProvider()
	app.Flush()

	if notice := app.AgyProviderNotice; notice == "" || strings.HasPrefix(notice, "⚠") {
		t.Fatalf("notice = %q", notice)
	}
	if got := app.AgyProvider.Models; len(got) != 2 || got[0] != "custom-a" || got[1] != "custom-b" {
		t.Fatalf("saved models = %v", got)
	}
	// The forced effort of a declared model is what the bridge sends on its
	// turns, kept verbatim apart from the trim.
	if reasoning, ok := agyprovider.ReasoningFor(app.AgyProvider.ModelEntries, "custom-a"); !ok || reasoning != "HIGH" {
		t.Fatalf("reasoning = %q, %v", reasoning, ok)
	}
	if _, ok := agyprovider.ReasoningFor(app.AgyProvider.ModelEntries, "custom-b"); ok {
		t.Fatal("a model without a value came out armed")
	}
	gatewayURL := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv)
	if !strings.HasPrefix(gatewayURL, "http://127.0.0.1:") {
		t.Fatalf("%s = %q, want the local gateway for a curated list", agyprovider.GatewayURLEnv, gatewayURL)
	}

	response, err := http.Get(gatewayURL + "/models")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	var list struct {
		Models []struct {
			Name             string `json:"name"`
			InputTokenLimit  int    `json:"inputTokenLimit"`
			OutputTokenLimit int    `json:"outputTokenLimit"`
		} `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 2 || list.Models[0].Name != "models/custom-a" || list.Models[1].Name != "models/custom-b" {
		t.Fatalf("models = %+v", list.Models)
	}
	if list.Models[0].InputTokenLimit != 128000 || list.Models[0].OutputTokenLimit != 4096 {
		t.Errorf("curated limits = %+v", list.Models[0])
	}
	if list.Models[1].InputTokenLimit != 0 || list.Models[1].OutputTokenLimit != 0 {
		t.Errorf("unlimited entry = %+v", list.Models[1])
	}
}

// Always must work without curated models or reasoning overrides.
func TestAgyProviderGeminiAlwaysWithoutModelsUsesBridge(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	app.AgyProvider = agyprovider.Config{Enabled: true, Streaming: agyprovider.StreamingAlways, BaseURL: "https://api.example.com/v1beta"}
	got := app.agyProvider()
	if got == nil || app.agyBridge.server == nil || got.BaseURL != app.agyBridge.server.URL {
		t.Fatalf("provider = %+v, want loopback bridge", got)
	}
}

// TestFetchAgyModelsFillsTheEditor runs the panel's Fetch button against a
// local OpenAI-compatible endpoint.
func TestFetchAgyModelsFillsTheEditor(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/models") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"served-b"},{"id":"served-a","context_length":128000,"max_output_tokens":4096}]}`)
	}))
	defer endpoint.Close()

	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	app.AgyProviderDraft = agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolOpenAI,
		BaseURL:  endpoint.URL,
	}
	app.fetchAgyModels()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.Flush()
		if strings.TrimSpace(app.AgyProviderModelsFetch) == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	app.Flush()
	if got := app.AgyProviderDraft.Models; len(got) != 2 || got[0] != "served-a" || got[1] != "served-b" {
		t.Fatalf("models = %v", got)
	}
	if entry := app.AgyProviderDraft.ModelEntries[0]; entry.ContextWindow != 128000 || entry.MaxOutputTokens != 4096 {
		t.Errorf("fetched limits = %+v", entry)
	}
	if app.AgyProviderContextWindow["served-a"] != "128000" || app.AgyProviderMaxOutputTokens["served-a"] != "4096" {
		t.Errorf("editor limits = %q / %q", app.AgyProviderContextWindow["served-a"], app.AgyProviderMaxOutputTokens["served-a"])
	}
	if !strings.Contains(app.AgyProviderNotice, "Loaded 2 models") {
		t.Fatalf("notice = %q", app.AgyProviderNotice)
	}
}

func TestSettingsAgyProviderModelEditor(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	// A saved model is what gives the panel a row: the reasoning field belongs
	// to a model, not to the section.
	app.AgyProvider = agyprovider.Config{
		Enabled:      true,
		Protocol:     agyprovider.ProtocolOpenAI,
		BaseURL:      "https://api.example.com/v1",
		Models:       []string{"vendor/model"},
		ModelEntries: []agyprovider.ModelEntry{{ID: "vendor/model", Reasoning: "HIGH"}},
	}
	app.saveArchive()
	app.persistSettings()
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Antigravity provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"Models", "Fetch models", "Clear list", "Add model", "vendor/model", "Reasoning effort", "reasoning_effort", "Context window", "Max output", "inputTokenLimit", "Use for every model", "Use agy's setting"} {
		if !tt.HasText(want) {
			t.Errorf("provider settings missing %q; texts: %q", want, tt.Texts())
		}
	}
	// A text field's contents are its accessibility value, not drawn labels,
	// so the saved effort is read from there.
	info, ok := tt.AccessByRole(mui.RoleTextField, "Reasoning effort")
	if !ok {
		t.Fatalf("no Reasoning effort field; texts: %q", tt.Texts())
	}
	if info.Value != "HIGH" {
		t.Errorf("Reasoning effort = %q, want HIGH", info.Value)
	}
	if app.AgyProviderReasoning["vendor/model"] != "HIGH" {
		t.Errorf("editor text = %q", app.AgyProviderReasoning["vendor/model"])
	}
	for _, level := range []string{"Low", "Medium", "High", "XHigh", "Thinking levels"} {
		if tt.HasText(level) {
			t.Errorf("manual reasoning editor still shows %q", level)
		}
	}
	// Exercise real keyboard input, not just the draft setter, and verify
	// that normalization and subsequent frames retain the complete value.
	for step := 0; step < 20 && (info.Offscreen || info.Bounds.H < 15); step++ {
		tt.Scroll(650, 400, 0, 80)
		tt.Frame()
		info, _ = tt.AccessByRole(mui.RoleTextField, "Reasoning effort")
	}
	if err := tt.Click("Reasoning effort"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("vendor-effort_2")
	tt.Frame()
	if got := app.AgyProviderDraft.ModelEntries[0].Reasoning; got != "vendor-effort_2" {
		t.Fatalf("typed reasoning = %q", got)
	}
	tt.Scroll(650, 400, 0, 10000)
	tt.Frame()
	if err := tt.Click("Save provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	app.loadAgyProviderDraft()
	tt.Frame()
	info, ok = tt.AccessByRole(mui.RoleTextField, "Reasoning effort")
	if !ok || info.Value != "vendor-effort_2" {
		t.Fatalf("reloaded reasoning field = %+v, found %v", info, ok)
	}
}

// TestAgyProviderReasoningIsFreeText keeps the editor's field and the stored
// entry in step. The value is whatever the user typed, sent verbatim, so a
// spelling the app does not know survives a save and reload.
func TestAgyProviderReasoningIsFreeText(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	app.AgyProviderDraft = agyprovider.Config{
		Enabled:      true,
		Protocol:     agyprovider.ProtocolOpenAI,
		BaseURL:      "https://api.example.com/v1",
		ModelEntries: []agyprovider.ModelEntry{{ID: "a"}, {ID: "b"}},
	}
	setAgyDraftModelEntries(t, app, app.AgyProviderDraft.ModelEntries)

	// An endpoint-specific spelling reaches the entry unchanged.
	app.agySetModelReasoning(0, "  XHIGH ")
	app.agySetModelReasoning(0, "ultra")
	if got, ok := agyprovider.ReasoningFor(app.AgyProviderDraft.ModelEntries, "a"); !ok || got != "ultra" {
		t.Fatalf("reasoning = %q, %v", got, ok)
	}
	// The other model is untouched: the value belongs to one model.
	if _, ok := agyprovider.ReasoningFor(app.AgyProviderDraft.ModelEntries, "b"); ok {
		t.Fatal("model b picked up a value")
	}

	// "Use for every model" copies it to every row.
	app.agySetAllModelReasoning("ultra")
	app.syncAgyProviderModelText()
	for _, model := range []string{"a", "b"} {
		if got, ok := agyprovider.ReasoningFor(app.AgyProviderDraft.ModelEntries, model); !ok || got != "ultra" {
			t.Fatalf("model %s reasoning = %q, %v", model, got, ok)
		}
		if app.AgyProviderReasoning[model] != "ultra" {
			t.Errorf("editor text for %s = %q, want ultra", model, app.AgyProviderReasoning[model])
		}
	}

	// Clearing goes back to the endpoint's default for that one model.
	app.agySetModelReasoning(1, "")
	if _, ok := agyprovider.ReasoningFor(app.AgyProviderDraft.ModelEntries, "b"); ok {
		t.Fatal("cleared model still forces an effort")
	}
	if entry := app.AgyProviderDraft.ModelEntries[1]; entry.Reasoning != "" || entry.ReasoningMapping != nil || entry.Levels != nil {
		t.Fatalf("cleared entry = %+v", entry)
	}

	// Saving persists exactly what the editor holds.
	app.saveAgyProvider()
	app.Flush()
	if got, ok := agyprovider.ReasoningFor(app.AgyProvider.ModelEntries, "a"); !ok || got != "ultra" {
		t.Fatalf("saved reasoning = %q, %v", got, ok)
	}
}

// setAgyDraftModelEntries installs a draft list the same way the panel does, so
// the test starts from a normalized editor state.
func setAgyDraftModelEntries(t *testing.T, app *App, entries []agyprovider.ModelEntry) {
	t.Helper()
	app.setAgyDraftModels(entries)
	if len(app.AgyProviderDraft.ModelEntries) != len(entries) {
		t.Fatalf("draft entries = %+v, want %d", app.AgyProviderDraft.ModelEntries, len(entries))
	}
}

// TestAgyProviderGeminiForcedReasoningNeedsBridge covers the one case where a
// Gemini endpoint cannot be called directly: a model with a forced effort. agy
// picks the effort itself in gateway mode, so without a listener in between the
// configured value would never reach the endpoint.
func TestAgyProviderGeminiForcedReasoningNeedsBridge(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []map[string]any
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		mu.Lock()
		requests = append(requests, parsed)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+`{"candidates":[{"content":{"parts":[{"text":"gemini ok"}]},"finishReason":"STOP","index":0}]}`+"\r\n\r\n")
		// A Gemini stream ends with the body; without this the client waits
		// for a connection the mock endpoint never closes.
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
	}))
	defer endpoint.Close()

	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	old := agent.LaunchSpec{ID: agent.AgyID, Name: "Antigravity", Command: "/bin/sh", Args: []string{"acp"}, Env: env}
	app.Env = agent.Environment{Env: env, AgyPath: "/bin/sh", AgyVersion: "1.5.24"}
	app.Agents = []agent.LaunchSpec{old}
	app.AgentIndex = 0
	app.activeChat().Agent = old

	app.AgyProviderDraft = agyprovider.Config{
		Enabled:      true,
		Protocol:     agyprovider.ProtocolGemini,
		BaseURL:      endpoint.URL,
		ModelEntries: []agyprovider.ModelEntry{{ID: "gemini-model", Reasoning: "xhigh"}},
		Models:       []string{"gemini-model"},
	}
	app.saveAgyProvider()
	app.Flush()
	if notice := app.AgyProviderNotice; notice == "" || strings.HasPrefix(notice, "⚠") {
		t.Fatalf("notice = %q", notice)
	}
	gatewayURL := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv)
	if !strings.HasPrefix(gatewayURL, "http://127.0.0.1:") {
		t.Fatalf("%s = %q, want the local gateway for a forced effort", agyprovider.GatewayURLEnv, gatewayURL)
	}

	// A turn the way agy sends it: no thought_level of its own.
	response, err := http.Post(gatewayURL+"/models/gemini-model:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		  "generationConfig":{"maxOutputTokens":256,"thinkingConfig":{"includeThoughts":false,"thinkingBudget":0}}}`))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readAgyStream(t, response.Body)
	mu.Lock()
	calls := len(requests)
	first := requests[0]
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("endpoint calls = %d", calls)
	}
	config, _ := first["generationConfig"].(map[string]any)
	thinking, _ := config["thinkingConfig"].(map[string]any)
	if thinking["thinkingLevel"] != "XHIGH" {
		t.Errorf("thinkingConfig = %+v, want the configured XHIGH", thinking)
	}

	// Saving changes the next request even when a connected process keeps
	// the original URL. It must neither replace nor close the listener.
	app.AgyProviderDraft.ModelEntries = []agyprovider.ModelEntry{{ID: "gemini-model", Reasoning: "high"}}
	app.saveAgyProvider()
	app.Flush()
	if current := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv); current != gatewayURL {
		t.Fatalf("save replaced the gateway URL: %q -> %q", gatewayURL, current)
	}
	response, err = http.Post(gatewayURL+"/models/gemini-model:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		  "generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW"}}}`))
	if err != nil {
		t.Fatalf("turn through the original URL: %v", err)
	}
	defer response.Body.Close()
	readAgyStream(t, response.Body)
	mu.Lock()
	updated := requests[len(requests)-1]
	mu.Unlock()
	config, _ = updated["generationConfig"].(map[string]any)
	thinking, _ = config["thinkingConfig"].(map[string]any)
	if thinking["thinkingLevel"] != "HIGH" {
		t.Errorf("saved effort was not applied through the original URL: %+v", thinking)
	}

	// Clearing the value removes the forced effort from the next request.
	app.AgyProviderDraft.ModelEntries = []agyprovider.ModelEntry{{ID: "gemini-model"}}
	app.saveAgyProvider()
	app.Flush()
	if reasoning, ok := agyprovider.ReasoningFor(app.AgyProvider.ModelEntries, "gemini-model"); ok {
		t.Fatalf("reasoning = %q, want none", reasoning)
	}
	current := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv)
	if !strings.HasPrefix(current, "http://127.0.0.1:") {
		t.Fatalf("%s = %q, want the bridge to keep serving the list", agyprovider.GatewayURLEnv, current)
	}
	response, err = http.Post(current+"/models/gemini-model:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		  "generationConfig":{"thinkingConfig":{"includeThoughts":false,"thinkingBudget":0}}}`))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readAgyStream(t, response.Body)
	mu.Lock()
	last := requests[len(requests)-1]
	mu.Unlock()
	config, _ = last["generationConfig"].(map[string]any)
	thinking, _ = config["thinkingConfig"].(map[string]any)
	if thinking["thinkingLevel"] != nil {
		t.Errorf("cleared model still forces %+v", thinking)
	}

	// Clearing the list keeps the same bridge for streaming compatibility;
	// both new and already connected processes use its updated configuration.
	app.AgyProviderDraft.ModelEntries = nil
	app.AgyProviderDraft.Models = nil
	app.saveAgyProvider()
	app.Flush()
	if got := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv); got != gatewayURL {
		t.Errorf("%s = %q, want the existing bridge", agyprovider.GatewayURLEnv, got)
	}
	response, err = http.Post(gatewayURL+"/models/gemini-model:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatalf("clearing the list broke an existing gateway URL: %v", err)
	}
	defer response.Body.Close()
	readAgyStream(t, response.Body)
}

// readAgyStream reads one Gemini SSE frame, which is all these turn checks need:
// the mock endpoint keeps the connection open like a real stream does.
func readAgyStream(t *testing.T, body io.Reader) {
	t.Helper()
	reader := bufio.NewReader(body)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("stream: %v", err)
	}
}

// TestAgyProviderTokenLimitEditor covers the per-model context window and max
// output fields: saved values appear, real keyboard input updates the draft,
// saving round trips, and a typo is rejected instead of stored as zero.
func TestAgyProviderTokenLimitEditor(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	app.AgyProvider = agyprovider.Config{
		Enabled:      true,
		Protocol:     agyprovider.ProtocolOpenAI,
		BaseURL:      "https://api.example.com/v1",
		Models:       []string{"vendor/model"},
		ModelEntries: []agyprovider.ModelEntry{{ID: "vendor/model", ContextWindow: 128000, MaxOutputTokens: 4096}},
	}
	app.saveArchive()
	app.persistSettings()
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Antigravity provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	scrollToField := func(label string) mui.AccessInfo {
		t.Helper()
		var info mui.AccessInfo
		for step := 0; step < 40; step++ {
			tt.Frame()
			found, ok := tt.AccessByRole(mui.RoleTextField, label)
			if ok && !found.Offscreen && found.Bounds.H >= 15 {
				return found
			}
			if ok {
				info = found
			}
			tt.Scroll(650, 400, 0, 80)
		}
		if info.Name != "" {
			return info
		}
		t.Fatalf("no %s field; texts: %q", label, tt.Texts())
		return info
	}
	contextField := scrollToField("Context window")
	if contextField.Value != "128000" {
		t.Fatalf("Context window = %q, want 128000", contextField.Value)
	}
	if err := tt.Click("Context window"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("64000")
	tt.Frame()
	if got := app.AgyProviderDraft.ModelEntries[0].ContextWindow; got != 64000 {
		t.Fatalf("typed context window = %d, want 64000", got)
	}
	maxField := scrollToField("Max output")
	if maxField.Value != "4096" {
		t.Fatalf("Max output = %q, want 4096", maxField.Value)
	}
	if err := tt.Click("Max output"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("8192")
	tt.Frame()
	if got := app.AgyProviderDraft.ModelEntries[0].MaxOutputTokens; got != 8192 {
		t.Fatalf("typed max output = %d, want 8192", got)
	}

	// Invalid text blocks Save instead of silently becoming zero.
	app.AgyProviderContextWindow["vendor/model"] = "12x"
	app.AgyProviderDraft.ModelEntries[0].ContextWindow = 0
	app.saveAgyProvider()
	if notice := app.AgyProviderNotice; !strings.HasPrefix(notice, "⚠") {
		t.Fatalf("invalid token limit notice = %q", notice)
	}
	if app.AgyProvider.ModelEntries[0].ContextWindow != 128000 {
		t.Fatalf("saved entry changed despite invalid input: %+v", app.AgyProvider.ModelEntries[0])
	}

	app.AgyProviderContextWindow["vendor/model"] = "64000"
	app.saveAgyProvider()
	if notice := app.AgyProviderNotice; notice == "" || strings.HasPrefix(notice, "⚠") {
		t.Fatalf("save notice = %q", notice)
	}
	if entry := app.AgyProvider.ModelEntries[0]; entry.ContextWindow != 64000 || entry.MaxOutputTokens != 8192 {
		t.Fatalf("saved entry = %+v", entry)
	}
	app.loadAgyProviderDraft()
	if app.AgyProviderContextWindow["vendor/model"] != "64000" || app.AgyProviderMaxOutputTokens["vendor/model"] != "8192" {
		t.Fatalf("reloaded editor = %q / %q", app.AgyProviderContextWindow["vendor/model"], app.AgyProviderMaxOutputTokens["vendor/model"])
	}
}
