package ui

import (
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

	// Turning the provider off stops the gateway and removes the URL.
	app.AgyProviderDraft.Enabled = false
	app.saveAgyProvider()
	app.Flush()
	if got := envEntry(app.Agents[0].Env, agyprovider.GatewayURLEnv); got != "" {
		t.Errorf("disabled provider exports %s=%q", agyprovider.GatewayURLEnv, got)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	if _, err := client.Get(gatewayURL + "/models"); err == nil {
		t.Error("the gateway still answers after the provider was disabled")
	}
}

// TestAgyProviderGeminiNeedsNoBridge keeps the existing Gemini path unchanged:
// the configured URL reaches agy as is and no listener is started.
func TestAgyProviderGeminiNeedsNoBridge(t *testing.T) {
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
	if got.BaseURL != "https://api.example.com/v1beta" {
		t.Errorf("base URL = %q", got.BaseURL)
	}
	if app.agyBridge.server != nil {
		t.Fatal("a Gemini provider started a bridge")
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
		{ID: "  custom-a ", Levels: []string{"low", "high", "bogus"}},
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
	// The thinking levels of a declared model are what the gateway forwards.
	if levels := agyprovider.LevelsFor(app.AgyProvider.ModelEntries, "custom-a"); len(levels) != 2 || levels[0] != "low" || levels[1] != "high" {
		t.Fatalf("levels = %v, want low,high (normalized, bogus dropped)", levels)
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
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 2 || list.Models[0].Name != "models/custom-a" || list.Models[1].Name != "models/custom-b" {
		t.Fatalf("models = %+v", list.Models)
	}
}

// TestAgyProviderGeminiWithoutModelsStaysDirect keeps the plain Gemini path: no
// curated list means no listener and the configured URL reaches agy unchanged.
func TestAgyProviderGeminiWithoutModelsStaysDirect(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	app.AgyProvider = agyprovider.Config{Enabled: true, BaseURL: "https://api.example.com/v1beta"}
	got := app.agyProvider()
	if got == nil || got.BaseURL != "https://api.example.com/v1beta" {
		t.Fatalf("provider = %+v", got)
	}
	if app.agyBridge.server != nil {
		t.Fatal("a Gemini provider without a curated list started a bridge")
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
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"served-b"},{"id":"served-a"}]}`)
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
	if !strings.Contains(app.AgyProviderNotice, "Loaded 2 models") {
		t.Fatalf("notice = %q", app.AgyProviderNotice)
	}
}

func TestSettingsAgyProviderModelEditor(t *testing.T) {
	_, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Antigravity provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"Models", "Fetch models", "Clear list", "Add model", "Thinking levels"} {
		if !tt.HasText(want) {
			t.Errorf("provider settings missing %q; texts: %q", want, tt.Texts())
		}
	}
}
