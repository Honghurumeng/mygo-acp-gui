package session

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
)

// TestRealOpenCode is an opt-in smoke test against the installed OpenCode CLI
// and its existing credentials:
//
//	ACP_REAL_OPENCODE=1 go test ./internal/session -run TestRealOpenCode -v -count=1
//
// It calls the real model and may spend credits. OpenCode needs no Node: the
// official installer ships a self-contained binary.
func TestRealOpenCode(t *testing.T) {
	if os.Getenv("ACP_REAL_OPENCODE") == "" {
		t.Skip("set ACP_REAL_OPENCODE=1 to run against the real opencode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.OpenCodeLaunchSpec(env)
	if err != nil {
		t.Fatalf("opencode launch spec: %v", err)
	}
	t.Logf("resolved %s %s at %s", spec.Name, spec.Version, spec.Command)

	updates := make(chan Event, 4096)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate: func(ev Event) {
			select {
			case updates <- ev:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("start opencode: %v", err)
	}
	defer closeSession(t, s)

	info := s.Info()
	if info.SessionID == "" {
		t.Fatal("empty session id")
	}
	if info.AgentInfo == nil || !strings.Contains(strings.ToLower(info.AgentInfo.Name), "opencode") {
		t.Fatalf("agent info = %+v", info.AgentInfo)
	}
	if len(info.AuthMethods) == 0 {
		t.Error("initialize returned no authMethods")
	}
	if info.ConfigOption("model") == nil {
		t.Errorf("configOptions = %+v", info.ConfigOptions)
	}

	promptCtx, promptCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer promptCancel()
	res, err := s.Prompt(promptCtx, "Reply with exactly: ok")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	text := drainEventsText(t, updates)
	t.Logf("stop=%s text=%q", res.StopReason, strings.TrimSpace(text))
	if strings.TrimSpace(text) == "" {
		t.Fatal("opencode returned no agent message")
	}
}

// TestRealOpenCodeShared exercises one real `opencode acp` process hosting two
// conversations in different workspaces:
//
//	ACP_REAL_OPENCODE=1 go test ./internal/session -run '^TestRealOpenCodeShared$' -v -count=1
//
// It calls the real model and may spend credits.
func TestRealOpenCodeShared(t *testing.T) {
	if os.Getenv("ACP_REAL_OPENCODE") == "" {
		t.Skip("set ACP_REAL_OPENCODE=1 to run against the real opencode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.OpenCodeLaunchSpec(env)
	if err != nil {
		t.Fatalf("opencode launch spec: %v", err)
	}
	sh, err := StartShared(ctx, Config{Launch: spec, Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("start shared opencode: %v", err)
	}
	defer func() { _ = sh.Close() }()

	attach := func(workspace string, updates chan Event) *Session {
		s, err := sh.Attach(ctx, Config{
			Launch:    spec,
			Workspace: workspace,
			OnUpdate: func(ev Event) {
				select {
				case updates <- ev:
				default:
				}
			},
		})
		if err != nil {
			t.Fatalf("attach %s: %v", workspace, err)
		}
		return s
	}
	updatesA, updatesB := make(chan Event, 4096), make(chan Event, 4096)
	a, b := attach(t.TempDir(), updatesA), attach(t.TempDir(), updatesB)
	if a.PID() != b.PID() {
		t.Fatalf("views use different processes: %d vs %d", a.PID(), b.PID())
	}
	if a.Info().SessionID == b.Info().SessionID {
		t.Fatal("two views share one ACP session")
	}
	if a.Info().ConfigOption("model") == nil || b.Info().ConfigOption("model") == nil {
		t.Fatalf("missing model options: %+v / %+v", a.Info().ConfigOptions, b.Info().ConfigOptions)
	}

	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() { _, err := a.Prompt(ctx, "Reply with exactly: alpha"); doneA <- err }()
	go func() { _, err := b.Prompt(ctx, "Reply with exactly: beta"); doneB <- err }()
	if err := <-doneA; err != nil {
		t.Fatalf("A prompt: %v", err)
	}
	if err := <-doneB; err != nil {
		t.Fatalf("B prompt: %v", err)
	}

	if err := a.Close(); err != nil {
		t.Fatalf("detach A: %v", err)
	}
	select {
	case <-sh.Done():
		t.Fatal("closing one view killed the shared process")
	default:
	}
	if _, err := b.Prompt(ctx, "Reply with exactly: still-here"); err != nil {
		t.Fatalf("B prompt after A close: %v", err)
	}
}
