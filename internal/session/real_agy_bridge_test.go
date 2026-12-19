package session

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agybridge"
	"github.com/reed/acp-gui/internal/agyprovider"
)

// TestRealAgyOpenAIBridge is an opt-in end-to-end check of an
// OpenAI-protocol Antigravity provider: real `agy`, the app's loopback
// gateway, and a mock OpenAI endpoint that only implements the non-streaming
// call.
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyOpenAIBridge -v -count=1
//
// It never reaches the internet and spends no quota.
func TestRealAgyOpenAIBridge(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	var (
		mu     sync.Mutex
		bodies []map[string]any
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"bridge-test-model","object":"model"}]}`)
		case r.Method == http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			bodies = append(bodies, body)
			mu.Unlock()
			if stream, _ := body["stream"].(bool); stream {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":{"message":"stream is not supported"}}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"bridge-test-model",
			  "choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant",
			  "content":"bridged reply from a non-streaming endpoint"}}],
			  "usage":{"prompt_tokens":8,"completion_tokens":6,"total_tokens":14}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer endpoint.Close()

	gateway, err := agybridge.Start(agybridge.Config{
		Protocol:  agybridge.ProtocolOpenAI,
		Streaming: agybridge.StreamingAlways,
		Tools:     agybridge.ToolDrop,
		BaseURL:   endpoint.URL,
		APIKey:    "bridge-key",
	})
	if err != nil {
		t.Fatalf("start bridge: %v", err)
	}
	defer gateway.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
		Enabled:   true,
		Protocol:  agyprovider.ProtocolOpenAI,
		Streaming: agyprovider.StreamingAlways,
		Tools:     agyprovider.ToolDrop,
		BaseURL:   gateway.URL,
		APIKey:    "bridge-key",
	})
	if err != nil {
		t.Fatalf("agy launch spec: %v", err)
	}

	updates := make(chan Event, 256)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start agy: %v", err)
	}
	defer closeSession(t, s)

	model := s.Info().ConfigOption("model")
	if model == nil {
		t.Fatal("bridged session has no model option")
	}
	found := false
	for _, option := range model.Options {
		if option.Value == "bridge-test-model" {
			found = true
		}
	}
	if !found {
		t.Errorf("model options = %+v, want bridge-test-model", model.Options)
	}

	if _, err := s.Prompt(ctx, "say hi"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var text strings.Builder
	deadline := time.After(10 * time.Second)
	for !strings.Contains(text.String(), "bridged reply") {
		select {
		case ev := <-updates:
			if ev.Kind == UpdateMessageChunk {
				text.WriteString(ev.Text)
			}
		case <-deadline:
			t.Fatalf("reply not streamed; text = %q", text.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, body := range bodies {
		if stream, _ := body["stream"].(bool); stream {
			t.Errorf("the bridge forwarded stream=true to a non-streaming endpoint")
		}
		if _, ok := body["tools"]; ok {
			t.Errorf("tools reached the endpoint despite the drop policy")
		}
		if _, ok := body["labels"]; ok {
			t.Errorf("Google labels reached the endpoint")
		}
	}
	if len(bodies) == 0 {
		t.Fatal("the endpoint received no calls")
	}
}

// TestRealAgyCuratedModels is an opt-in check that agy's model picker follows
// the list the settings panel edits, including for a Gemini-protocol provider
// that would otherwise be called directly.
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyCuratedModels -v -count=1
func TestRealAgyCuratedModels(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	var hits int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"gemini reply"}]},"finishReason":"STOP","index":0}]}`+"\r\n\r\n")
	}))
	defer endpoint.Close()

	gateway, err := agybridge.Start(agybridge.Config{
		Protocol: agybridge.ProtocolGemini,
		BaseURL:  endpoint.URL,
		Models:   []string{"curated-one", "curated-two"},
	})
	if err != nil {
		t.Fatalf("start bridge: %v", err)
	}
	defer gateway.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolGemini,
		BaseURL:  gateway.URL,
		Models:   []string{"curated-one", "curated-two"},
	})
	if err != nil {
		t.Fatalf("launch spec: %v", err)
	}
	s, err := Start(ctx, Config{Launch: spec, Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("start agy: %v", err)
	}
	defer closeSession(t, s)

	model := s.Info().ConfigOption("model")
	if model == nil {
		t.Fatal("no model option")
	}
	var got []string
	for _, option := range model.Options {
		got = append(got, option.Value)
	}
	want := []string{"curated-one", "curated-two"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("models = %v, want %v", got, want)
	}
	if hits != 0 {
		t.Fatalf("the bridge queried the endpoint's catalog %d times", hits)
	}
}

// TestRealAgyGeminiJSONBridge checks native JSON-to-SSE compatibility with real
// agy and a loopback-only mock model endpoint; it spends no model quota.
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyGeminiJSONBridge -v -count=1
func TestRealAgyGeminiJSONBridge(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	for _, tc := range []struct {
		name     string
		mode     agybridge.StreamingMode
		fallback bool
	}{
		{"always", agybridge.StreamingAlways, false},
		{"auto JSON", agybridge.StreamingAuto, false},
		{"auto fallback", agybridge.StreamingAuto, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				if r.Method != http.MethodPost {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.fallback && strings.HasSuffix(r.URL.Path, ":streamGenerateContent") {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"code":400,"message":"stream is not supported","status":"INVALID_ARGUMENT"}}`)
					return
				}
				if strings.HasSuffix(r.URL.Path, ":generateContent") && r.URL.Query().Get("alt") == "sse" {
					t.Error("non-streaming request kept alt=sse")
				}
				fmt.Fprint(w, `{"candidates":[{"index":0,"content":{"role":"model","parts":[
				  {"text":"native bridge thinking","thought":true},
				  {"text":"native JSON bridge reply"}]},"finishReason":"STOP"}],
				  "usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":5,"totalTokenCount":8}}`)
			}))
			defer endpoint.Close()
			gateway, err := agybridge.Start(agybridge.Config{
				Protocol: agybridge.ProtocolGemini, Streaming: tc.mode, BaseURL: endpoint.URL,
				Models: []string{"native-bridge-model"},
			})
			if err != nil {
				t.Fatalf("start bridge: %v", err)
			}
			defer gateway.Close()
			spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
				Enabled: true, Protocol: agyprovider.ProtocolGemini, BaseURL: gateway.URL,
				Models: []string{"native-bridge-model"},
			})
			if err != nil {
				t.Fatalf("agy launch spec: %v", err)
			}
			// Isolate mock conversations/logs from the user's actual agy history.
			spec.Args = append(spec.Args, "--gemini-dir", t.TempDir(), "--app-data-dir", "antigravity-cli", "--disable-telemetry")
			updates := make(chan Event, 256)
			s, err := Start(ctx, Config{
				Launch: spec, Workspace: t.TempDir(),
				OnUpdate: func(ev Event) { updates <- ev },
			})
			if err != nil {
				t.Fatalf("start agy: %v", err)
			}
			defer closeSession(t, s)
			if _, err := s.Prompt(ctx, "say hi without tools"); err != nil {
				t.Fatalf("prompt: %v", err)
			}
			var text, thought strings.Builder
			deadline := time.After(5 * time.Second)
			for !strings.Contains(text.String(), "native JSON bridge reply") || !strings.Contains(thought.String(), "native bridge thinking") {
				select {
				case ev := <-updates:
					switch ev.Kind {
					case UpdateMessageChunk:
						text.WriteString(ev.Text)
					case UpdateThoughtChunk:
						thought.WriteString(ev.Text)
					}
				case <-deadline:
					t.Fatalf("native JSON not replayed to ACP: text=%q thought=%q", text.String(), thought.String())
				}
			}
			mu.Lock()
			defer mu.Unlock()
			// Auxiliary title calls can interleave with the user call: validate
			// action counts rather than assuming a global request ordering.
			counts := make(map[string]int)
			for _, path := range paths {
				counts[path]++
			}
			streamCount := counts["/models/native-bridge-model:streamGenerateContent"]
			generateCount := counts["/models/native-bridge-model:generateContent"]
			if len(paths) == 0 || streamCount+generateCount != len(paths) {
				t.Fatalf("unexpected upstream requests: %v", paths)
			}
			switch {
			case tc.mode == agybridge.StreamingAlways && streamCount != 0:
				t.Fatalf("Always sent streaming requests: %v", paths)
			case tc.fallback && (streamCount == 0 || generateCount == 0):
				t.Fatalf("fallback did not use both actions: %v", paths)
			case tc.mode == agybridge.StreamingAuto && !tc.fallback && generateCount != 0:
				t.Fatalf("Auto JSON unnecessarily retried: %v", paths)
			}
			t.Logf("native text and thoughts reached ACP; %d local upstream requests", len(paths))
		})
	}
}

// TestRealAgyKeepAliveSlowNonStreaming verifies with real agy that a slow
// non-streaming Gemini upstream receives SSE keep-alives from agybridge and
// finishes in a single upstream request without agy timing out or retrying.
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyKeepAliveSlowNonStreaming -v -count=1
//	ACP_REAL_AGY=1 ACP_REAL_AGY_SLOW=1 go test ./internal/session -run TestRealAgyKeepAliveSlowNonStreaming -v -count=1
//
// With ACP_REAL_AGY_SLOW=1, the mock sleeps 65s (past agy's 60s
// ResponseHeaderTimeout) using the bridge's default 15s keep-alive interval.
func TestRealAgyKeepAliveSlowNonStreaming(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	delay := 400 * time.Millisecond
	keepAlive := 100 * time.Millisecond
	testTimeout := 2 * time.Minute
	if os.Getenv("ACP_REAL_AGY_SLOW") != "" {
		delay = 65 * time.Second
		keepAlive = 0 // default 15s
		testTimeout = 3 * time.Minute
	}

	var (
		mu       sync.Mutex
		turnHits int
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// Let agy's tiny auxiliary title-generation request return immediately
		// so only the main turn exercises the slow non-streaming path.
		if len(raw) < 5000 {
			fmt.Fprint(w, `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Title"}]},"finishReason":"STOP"}]}`)
			return
		}
		mu.Lock()
		turnHits++
		mu.Unlock()
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, `{"candidates":[{"index":0,"content":{"role":"model","parts":[
		  {"text":"slow non-streaming reply survived keepalive"}]},"finishReason":"STOP"}],
		  "usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":6,"totalTokenCount":9}}`)
	}))
	defer endpoint.Close()

	gateway, err := agybridge.Start(agybridge.Config{
		Protocol:          agybridge.ProtocolGemini,
		Streaming:         agybridge.StreamingAlways,
		BaseURL:           endpoint.URL,
		Models:            []string{"slow-native-model"},
		KeepAliveInterval: keepAlive,
	})
	if err != nil {
		t.Fatalf("start bridge: %v", err)
	}
	defer gateway.Close()

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolGemini,
		BaseURL:  gateway.URL,
		Models:   []string{"slow-native-model"},
	})
	if err != nil {
		t.Fatalf("agy launch spec: %v", err)
	}
	spec.Args = append(spec.Args, "--gemini-dir", t.TempDir(), "--app-data-dir", "antigravity-cli", "--disable-telemetry")
	updates := make(chan Event, 256)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start agy: %v", err)
	}
	defer closeSession(t, s)

	if _, err := s.Prompt(ctx, "say hi without tools"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var text strings.Builder
	deadline := time.After(5 * time.Second)
	for !strings.Contains(text.String(), "slow non-streaming reply survived keepalive") {
		select {
		case ev := <-updates:
			if ev.Kind == UpdateMessageChunk {
				text.WriteString(ev.Text)
			}
		case <-deadline:
			t.Fatalf("slow reply not delivered: text=%q", text.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if turnHits != 1 {
		t.Fatalf("main turn upstream hits = %d, want 1 (agy timed out or retried)", turnHits)
	}
	t.Logf("slow non-streaming turn (%v) succeeded with %d upstream hit", delay, turnHits)
}

// TestRealAgyKeepAliveSlowGenerateContent verifies with real agy that a tool
// issuing an inbound :generateContent call (search_web) accepts leading JSON
// whitespace keep-alives from agybridge and completes without timing out or
// failing protobuf JSON decoding.
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyKeepAliveSlowGenerateContent -v -count=1
func TestRealAgyKeepAliveSlowGenerateContent(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	delay := 400 * time.Millisecond
	keepAlive := 100 * time.Millisecond
	testTimeout := 2 * time.Minute
	if os.Getenv("ACP_REAL_AGY_SLOW") != "" {
		delay = 65 * time.Second
		keepAlive = 0 // default 15s
		testTimeout = 3 * time.Minute
	}

	var (
		mu              sync.Mutex
		streamTurnCalls int
		generateHits    int
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if strings.HasSuffix(r.URL.Path, ":generateContent") {
			mu.Lock()
			generateHits++
			mu.Unlock()
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"candidates":[{"index":0,"content":{"role":"model","parts":[
			  {"text":"grounded search result survived json keepalive"}]},"finishReason":"STOP",
			  "groundingMetadata":{"webSearchQueries":["keepalive test"]}}],
			  "usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":7,"totalTokenCount":12}}`)
			return
		}
		// Let tiny auxiliary requests (title generation) return quickly.
		w.Header().Set("Content-Type", "text/event-stream")
		if len(raw) < 5000 {
			fmt.Fprint(w, "data: "+`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Title"}]},"finishReason":"STOP"}]}`+"\r\n\r\n")
			return
		}
		mu.Lock()
		streamTurnCalls++
		callNum := streamTurnCalls
		mu.Unlock()
		if callNum == 1 {
			fmt.Fprint(w, "data: "+`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"search_web","args":{"query":"keepalive test"}}}]},"finishReason":"STOP"}]}`+"\r\n\r\n")
			return
		}
		// Echo whether the tool result contained our grounded search summary.
		reply := "search_web failed or missing"
		if strings.Contains(string(raw), "grounded search result survived json keepalive") {
			reply = "search_web succeeded after json keepalive"
		}
		fmt.Fprintf(w, "data: "+`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":%q}]},"finishReason":"STOP"}]}`+"\r\n\r\n", reply)
	}))
	defer endpoint.Close()

	gateway, err := agybridge.Start(agybridge.Config{
		Protocol:          agybridge.ProtocolGemini,
		Streaming:         agybridge.StreamingAuto,
		BaseURL:           endpoint.URL,
		Models:            []string{"slow-search-model"},
		KeepAliveInterval: keepAlive,
	})
	if err != nil {
		t.Fatalf("start bridge: %v", err)
	}
	defer gateway.Close()

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolGemini,
		BaseURL:  gateway.URL,
		Models:   []string{"slow-search-model"},
	})
	if err != nil {
		t.Fatalf("agy launch spec: %v", err)
	}
	spec.Args = append(spec.Args, "--gemini-dir", t.TempDir(), "--app-data-dir", "antigravity-cli", "--disable-telemetry")
	updates := make(chan Event, 256)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start agy: %v", err)
	}
	defer closeSession(t, s)

	if _, err := s.Prompt(ctx, "search for keepalive test"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var text strings.Builder
	deadline := time.After(5 * time.Second)
	for !strings.Contains(text.String(), "search_web succeeded after json keepalive") {
		select {
		case ev := <-updates:
			if ev.Kind == UpdateMessageChunk {
				text.WriteString(ev.Text)
			}
		case <-deadline:
			t.Fatalf("search_web result did not survive json keepalive; text=%q", text.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if generateHits != 1 {
		t.Fatalf("upstream :generateContent hits = %d, want 1", generateHits)
	}
	t.Logf("slow search_web :generateContent (%v) succeeded with %d upstream hit", delay, generateHits)
}

// TestRealAgyGatewayModelLimits is an opt-in end-to-end check that agy reads
// the per-model token limits from the bridge catalog: inputTokenLimit becomes
// the ACP usage window size and outputTokenLimit / the bridge override becomes
// generationConfig.maxOutputTokens on the upstream request.
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyGatewayModelLimits -v -count=1
func TestRealAgyGatewayModelLimits(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	var (
		mu     sync.Mutex
		bodies []map[string]any
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"limited reply"}],"role":"model"},"finishReason":"STOP","index":0}]}`+"\n\n")
	}))
	defer endpoint.Close()

	limits := agybridge.ModelLimits{ContextWindow: 128000, MaxOutputTokens: 4096}
	gateway, err := agybridge.Start(agybridge.Config{
		Protocol: agybridge.ProtocolGemini,
		BaseURL:  endpoint.URL,
		Models:   []string{"limited-model"},
		Limits:   map[string]agybridge.ModelLimits{"limited-model": limits},
	})
	if err != nil {
		t.Fatalf("start bridge: %v", err)
	}
	defer gateway.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
		Enabled:  true,
		Protocol: agyprovider.ProtocolGemini,
		BaseURL:  gateway.URL,
		Models:   []string{"limited-model"},
		ModelEntries: []agyprovider.ModelEntry{{
			ID:              "limited-model",
			ContextWindow:   128000,
			MaxOutputTokens: 4096,
		}},
	})
	if err != nil {
		t.Fatalf("launch spec: %v", err)
	}
	updates := make(chan Event, 512)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start agy: %v", err)
	}
	defer closeSession(t, s)

	if _, err := s.Prompt(ctx, "say hi"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	var (
		replied bool
		sawSize bool
	)
	deadline := time.After(10 * time.Second)
	for !replied || !sawSize {
		select {
		case ev := <-updates:
			if ev.Kind == UpdateMessageChunk && strings.Contains(ev.Text, "limited reply") {
				replied = true
			}
			if ev.Kind == UpdateUsage && ev.Usage != nil && ev.Usage.Size == limits.ContextWindow {
				sawSize = true
			}
		case <-deadline:
			t.Fatalf("replied=%v sawSize=%v; usage update with size %d was not seen", replied, sawSize, limits.ContextWindow)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) == 0 {
		t.Fatal("the endpoint received no calls")
	}
	for i, body := range bodies {
		config, _ := body["generationConfig"].(map[string]any)
		if config["maxOutputTokens"] != float64(limits.MaxOutputTokens) {
			t.Errorf("request %d generationConfig = %+v, want maxOutputTokens %d", i, config, limits.MaxOutputTokens)
		}
	}
}
