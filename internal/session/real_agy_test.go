package session

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agyprovider"
)

// TestRealAgyProtocol is an opt-in smoke test against the installed Antigravity
// CLI (`agy`):
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyProtocol -v -count=1
//
// It covers initialize, session/new, the model/thinking configOptions,
// session/set_config_option, session/set_mode, session/list and session/load.
// It deliberately sends no prompt, so it does not call the model and works even
// when the account has no usable license; the chat turn itself is covered by
// the manual checklist in docs/design/agy.md.
func TestRealAgyProtocol(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, nil)
	if err != nil {
		t.Fatalf("agy launch spec: %v", err)
	}
	t.Logf("resolved %s %s at %s", spec.Name, spec.Version, spec.Command)

	workspace := t.TempDir()
	s, err := Start(ctx, Config{Launch: spec, Workspace: workspace})
	if err != nil {
		t.Fatalf("start agy: %v", err)
	}

	info := s.Info()
	if info.SessionID == "" {
		t.Fatal("empty session id")
	}
	if info.AgentInfo == nil || !strings.Contains(strings.ToLower(info.AgentInfo.Name), "antigravity") {
		t.Fatalf("agent info = %+v", info.AgentInfo)
	}
	if len(info.AuthMethods) == 0 {
		t.Error("initialize returned no authMethods")
	}
	model := info.ConfigOption("model")
	if model == nil || len(model.Options) == 0 {
		t.Errorf("model config option = %+v", model)
	}
	thinking := info.ConfigOption("thought_level")
	if thinking == nil || len(thinking.Options) == 0 {
		t.Fatalf("thought_level config option = %+v", thinking)
	}
	// Pick a level other than the current one so the call really changes it.
	want := ""
	for _, choice := range thinking.Options {
		if choice.Value != thinking.CurrentValue {
			want = choice.Value
			break
		}
	}
	if want != "" {
		options, err := s.SetConfigOption(ctx, thinking.ID, want)
		if err != nil {
			t.Fatalf("set thought_level: %v", err)
		}
		updated := ""
		for _, option := range options {
			if option.ID == thinking.ID {
				updated = option.CurrentValue
			}
		}
		if updated != want {
			t.Errorf("thought_level = %q after setting %q", updated, want)
		}
	}

	if len(info.Modes) > 0 {
		target := ""
		for _, mode := range info.Modes {
			if mode.ID != info.CurrentModeID {
				target = mode.ID
				break
			}
		}
		if target != "" {
			if err := s.SetMode(ctx, target); err != nil {
				t.Errorf("set_mode %q: %v", target, err)
			}
		}
	}

	// session/list is supported, but agy only writes a conversation record once
	// a turn runs, so this check only requires the call to succeed. The manual
	// checklist in docs/design/agy.md covers the row appearing after a prompt.
	if _, err := s.ListSessions(ctx, workspace); err != nil {
		t.Errorf("session/list: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("close agy: %v", err)
	}

	// Hibernate/wake uses session/load; it must restore the same session id and
	// replay the stored conversation in a fresh process.
	loaded, err := Start(ctx, Config{
		Launch:        spec,
		Workspace:     workspace,
		LoadSessionID: info.SessionID,
	})
	if err != nil {
		t.Fatalf("session/load: %v", err)
	}
	defer closeSession(t, loaded)
	if got := loaded.Info().SessionID; got != info.SessionID {
		t.Errorf("loaded session id = %q, want %q", got, info.SessionID)
	}
}

// TestRealAgyGateway is an opt-in smoke test of the Antigravity gateway mode
// against a local Gemini-compatible mock:
//
//	ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyGateway -v -count=1
//
// It covers the launch variables, the ACP "gateway" authenticate method, the
// model list fetched from the endpoint and one streamed prompt. It never
// reaches Google and spends no quota.
func TestRealAgyGateway(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1 to run against the real agy")
	}
	var (
		requestsMu sync.Mutex
		requests   []string
	)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestsMu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		requestsMu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"models":[{"name":"models/gateway-test-model","displayName":"Gateway Test Model","supportedGenerationMethods":["generateContent"]}]}`)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, ":streamGenerateContent"):
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"gateway reply"}],"role":"model"},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5,"cachedContentTokenCount":1,"thoughtsTokenCount":1}}`+"\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{}`)
		}
	}))
	defer gateway.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{
		Enabled: true,
		BaseURL: gateway.URL,
		APIKey:  "test-key",
	})
	if err != nil {
		t.Fatalf("agy gateway launch spec: %v", err)
	}
	if spec.AuthMethod != agyprovider.AuthMethod {
		t.Fatalf("auth method = %q", spec.AuthMethod)
	}
	updates := make(chan Event, 256)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start agy gateway: %v", err)
	}
	defer closeSession(t, s)

	model := s.Info().ConfigOption("model")
	if model == nil {
		t.Fatal("gateway session has no model option")
	}
	found := false
	for _, option := range model.Options {
		if option.Value == "gateway-test-model" {
			found = true
		}
	}
	if !found {
		t.Errorf("model options = %+v, want gateway-test-model", model.Options)
	}

	res, err := s.Prompt(ctx, "say hi")
	if err != nil {
		t.Fatalf("gateway prompt: %v", err)
	}
	var text strings.Builder
	deadline := time.After(5 * time.Second)
	for !strings.Contains(text.String(), "gateway reply") {
		select {
		case ev := <-updates:
			if ev.Kind == UpdateMessageChunk {
				text.WriteString(ev.Text)
			}
		case <-deadline:
			requestsMu.Lock()
			seen := append([]string(nil), requests...)
			requestsMu.Unlock()
			t.Fatalf("gateway reply not streamed; text = %q; requests = %v", text.String(), seen)
		}
	}

	// The turn's usage has to reach the ACP prompt result, because that is the
	// only place the app books a turn from: without it the usage panel silently
	// misses every agy turn. agy maps usageMetadata into ACP usage itself,
	// including the `inputTokens = promptTokenCount - cachedContentTokenCount`
	// rule, so the cached read must stay a separate counter rather than shrink
	// into input.
	usage, ok := res.Tokens()
	if !ok {
		t.Fatalf("agy returned no prompt usage: the usageMetadata response was not mapped to ACP prompt usage, so the usage panel will miss agy turns; result = %+v", res)
	}
	if usage.TotalTokens <= 0 || usage.InputTokens <= 0 || usage.CachedReadTokens <= 0 || usage.ThoughtTokens <= 0 {
		t.Errorf("agy prompt usage = %+v, want total/input/cachedRead/thought all above zero: the usageMetadata response was not mapped to ACP prompt usage, so the usage panel will miss agy turns", usage)
	}
}
