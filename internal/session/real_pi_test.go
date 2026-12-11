package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
)

// TestRealPi is an opt-in smoke test against the machine's real pi and
// credentials:
//
//	ACP_REAL_PI=1 go test ./internal/session -run TestRealPi -v
func TestRealPi(t *testing.T) {
	if os.Getenv("ACP_REAL_PI") == "" {
		t.Skip("set ACP_REAL_PI=1 to run against the real pi")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	resources := filepath.Join(repoRoot(t), "resources")
	spec, err := agent.PiLaunchSpec(resources, env)
	if err != nil {
		t.Fatalf("pi launch spec: %v", err)
	}

	updates := make(chan Event, 512)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start pi: %v", err)
	}
	defer closeSession(t, s)

	promptCtx, promptCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer promptCancel()
	res, err := s.Prompt(promptCtx, "Reply with exactly: ok")
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	text, usage := drainEventsWithUsage(t, updates)
	t.Logf("stop=%s text=%q", res.StopReason, strings.TrimSpace(text))
	if strings.TrimSpace(text) == "" {
		t.Fatal("pi returned no agent message")
	}
	if usage == nil || usage.Used <= 0 || usage.Size <= 0 {
		t.Fatalf("pi did not emit a usable usage_update: %+v", usage)
	}
	if tokens, ok := usage.SessionTokens(); !ok || tokens.TotalTokens <= 0 {
		t.Fatalf("pi did not report authoritative session tokens: %+v", usage)
	} else {
		t.Logf("session tokens=%+v", tokens)
	}
	if turnUsage, ok := res.Tokens(); !ok || turnUsage.TotalTokens <= 0 {
		t.Fatalf("pi did not return per-turn usage: %+v (ok=%v)", turnUsage, ok)
	} else {
		t.Logf("context=%d/%d turn=%+v", usage.Used, usage.Size, turnUsage)
	}
}

// drainEventsWithUsage is drainEvents plus the latest usage_update payload.
func drainEventsWithUsage(t *testing.T, updates <-chan Event) (text string, usage *acp.Usage) {
	t.Helper()
	for {
		select {
		case ev := <-updates:
			switch ev.Kind {
			case UpdateMessageChunk:
				// The pi-acp startup prelude (version/extensions/skills) is
				// synthetic adapter text, not the model's answer.
				if !ev.StartupInfo {
					text += ev.Text
				}
			case UpdateUserChunk:
				text += ev.Text
			case UpdateUsage:
				usage = ev.Usage
			}
		default:
			return text, usage
		}
	}
}

// TestRealPiFork is the opt-in end-to-end check for the turn-level fork:
//
//	ACP_REAL_PI=1 go test ./internal/session -run TestRealPiFork -v
//
// It asks pi two questions, forks at the second prompt's entry (which keeps
// everything the first turn produced), and checks the new session file, the
// rekeyed ACP session id and that the same processor still answers.
func TestRealPiFork(t *testing.T) {
	if os.Getenv("ACP_REAL_PI") == "" {
		t.Skip("set ACP_REAL_PI=1 to run against the real pi")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	resources := filepath.Join(repoRoot(t), "resources")
	spec, err := agent.PiLaunchSpec(resources, env)
	if err != nil {
		t.Fatalf("pi launch spec: %v", err)
	}
	updates := make(chan Event, 1024)
	s, err := Start(ctx, Config{
		Launch:    spec,
		Workspace: t.TempDir(),
		OnUpdate:  func(ev Event) { updates <- ev },
	})
	if err != nil {
		t.Fatalf("start pi: %v", err)
	}
	defer closeSession(t, s)

	first, err := s.Prompt(ctx, "Reply with exactly: one")
	if err != nil {
		t.Fatalf("first prompt: %v", err)
	}
	drainEventsWithUsage(t, updates)
	firstEntry := first.UserEntryID()
	if firstEntry == "" {
		t.Fatal("pi-acp did not report the first prompt's entry id")
	}
	second, err := s.Prompt(ctx, "Reply with exactly: two")
	if err != nil {
		t.Fatalf("second prompt: %v", err)
	}
	drainEventsWithUsage(t, updates)
	forkEntry := second.UserEntryID()
	if forkEntry == "" || forkEntry == firstEntry {
		t.Fatalf("second prompt entry %q, first %q", forkEntry, firstEntry)
	}

	before := s.Info().SessionID
	switched, err := s.ForkSession(ctx, forkEntry)
	if err != nil {
		t.Fatalf("fork: %v", err)
	}
	if switched.Cancelled {
		t.Fatal("a pi extension cancelled the fork")
	}
	if switched.SessionID == "" || switched.SessionID == before {
		t.Fatalf("fork reported session %q, before %q", switched.SessionID, before)
	}
	if got := s.Info().SessionID; got != switched.SessionID {
		t.Fatalf("session id after fork = %q, want %q", got, switched.SessionID)
	}

	// The copy keeps the first turn only: forking at the second prompt's entry
	// happens before that prompt was recorded.
	raw, err := os.ReadFile(switched.SessionFile)
	if err != nil {
		t.Fatalf("read forked session file %q: %v", switched.SessionFile, err)
	}
	users := strings.Count(string(raw), `"role":"user"`)
	if users != 1 {
		t.Errorf("forked session has %d user messages, want 1:\n%s", users, raw)
	}

	// The same processor now serves the forked session.
	third, err := s.Prompt(ctx, "Reply with exactly: three")
	if err != nil {
		t.Fatalf("prompt after fork: %v", err)
	}
	text, usage := drainEventsWithUsage(t, updates)
	if strings.TrimSpace(text) == "" {
		t.Error("pi answered nothing after the fork")
	}
	if usage == nil || usage.Used <= 0 {
		t.Errorf("no usage after the fork: %+v", usage)
	}
	if third.UserEntryID() == "" {
		t.Error("the prompt after the fork reported no entry id")
	}
	t.Logf("forked %s -> %s file=%s usage=%+v", before, switched.SessionID, switched.SessionFile, usage)
}
