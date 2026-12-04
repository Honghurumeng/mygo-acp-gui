package session

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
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
	spec, err := agent.AgyLaunchSpec(env)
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
