package ui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
)

// newSharedFakeApp starts the multi-session fake agent as the OpenCode builtin,
// so chats use the shared-process path.
func newSharedFakeApp(t *testing.T) (*App, *mui.Tester, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake-agent integration test is Unix-only for now")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	node, err = filepath.Abs(node)
	if err != nil {
		t.Fatal(err)
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	script := filepath.Join(filepath.Dir(file), "..", "..", "scripts", "fake-shared-agent.mjs")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("fake shared agent: %v", err)
	}
	workspace := t.TempDir()
	app := New(Options{
		Version:   "test",
		Workspace: workspace,
		DataDir:   t.TempDir(),
		// The id decides sharing: opencode is the one builtin with
		// SharedProcess set.
		Agents: []agent.LaunchSpec{{
			ID:      agent.OpenCodeID,
			Name:    "OpenCode",
			Command: node,
			Args:    []string{script},
			Env:     os.Environ(),
			Source:  agent.SourceBuiltin,
		}},
	})
	app.probeConfig = nil
	app.probeModels = nil
	app.savedSynced = map[string]bool{agent.OpenCodeID: true}
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	return app, tt, workspace
}

// TestOpenCodeChatsShareOneProcess checks two conversations of a
// shared-process agent attach to one agent process and keep their streams
// apart.
func TestOpenCodeChatsShareOneProcess(t *testing.T) {
	app, tt, workspace := newSharedFakeApp(t)
	first := app.activeChat()
	connect(t, app, tt)
	second := app.newChatTabIn(workspace)
	connect(t, app, tt)

	if first == nil || second == nil || first.Session == nil || second.Session == nil {
		t.Fatalf("chats not connected: %+v %+v", first, second)
	}
	if first.Session.PID() != second.Session.PID() {
		t.Fatalf("chats use different processes: %d vs %d", first.Session.PID(), second.Session.PID())
	}
	if first.Info.SessionID == second.Info.SessionID {
		t.Fatalf("chats share session id %q", first.Info.SessionID)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	doneFirst := make(chan error, 1)
	doneSecond := make(chan error, 1)
	go func() { _, err := first.Session.Prompt(ctx, "alpha"); doneFirst <- err }()
	go func() { _, err := second.Session.Prompt(ctx, "beta"); doneSecond <- err }()
	if err := <-doneFirst; err != nil {
		t.Fatalf("first prompt: %v", err)
	}
	if err := <-doneSecond; err != nil {
		t.Fatalf("second prompt: %v", err)
	}

	waitFor(t, app, tt, func() bool {
		return transcriptText(first) != "" && transcriptText(second) != ""
	})
	textFirst, textSecond := transcriptText(first), transcriptText(second)
	if !strings.Contains(textFirst, first.Info.SessionID+"|alpha|") {
		t.Errorf("first transcript = %q", textFirst)
	}
	if strings.Contains(textFirst, second.Info.SessionID) {
		t.Errorf("first transcript contains the second chat's stream: %q", textFirst)
	}
	if !strings.Contains(textSecond, second.Info.SessionID+"|beta|") {
		t.Errorf("second transcript = %q", textSecond)
	}
	if strings.Contains(textSecond, first.Info.SessionID) {
		t.Errorf("second transcript contains the first chat's stream: %q", textSecond)
	}

	// Force-stopping one conversation must leave the other attached.
	if err := first.Session.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}
	app.Flush()
	if second.Session == nil {
		t.Fatal("second chat lost its session")
	}
	if _, err := second.Session.Prompt(ctx, "after-close"); err != nil {
		t.Fatalf("second chat after first close: %v", err)
	}
}

// TestOpenCodeIdleChatsDoNotHibernate checks the idle sleeper leaves shared
// sessions attached: the process is already resident, so detaching would only
// force a session/load replay on the next prompt.
func TestOpenCodeIdleChatsDoNotHibernate(t *testing.T) {
	app, tt, _ := newSharedFakeApp(t)
	chat := app.activeChat()
	connect(t, app, tt)
	if chat == nil || chat.Session == nil {
		t.Fatal("chat not connected")
	}
	pid := chat.Session.PID()
	sessionID := chat.Info.SessionID

	chat.lastActiveAt = time.Now().Add(-2 * idleHibernateAfter)
	app.hibernateIdleChats(time.Now())
	app.Flush()

	if chat.Session == nil {
		t.Fatal("idle sleeper detached an OpenCode conversation")
	}
	if chat.Info.SessionID != sessionID {
		t.Errorf("session id = %q, want %q", chat.Info.SessionID, sessionID)
	}
	if chat.Session.PID() != pid {
		t.Errorf("process changed: %d, want %d", chat.Session.PID(), pid)
	}
	select {
	case <-chat.Session.Done():
		t.Fatal("conversation was detached")
	default:
	}
}

// TestOpenCodeWakeReloadsIntoSharedProcess checks a hibernated conversation
// resumes with session/load inside the same shared process.
func TestOpenCodeWakeReloadsIntoSharedProcess(t *testing.T) {
	app, tt, workspace := newSharedFakeApp(t)
	first := app.activeChat()
	connect(t, app, tt)
	pid := first.Session.PID()
	second := app.newChatTabIn(workspace)
	connect(t, app, tt)
	sessionID := first.Info.SessionID

	app.hibernateChat(first)
	app.Flush()
	if first.Session != nil {
		t.Fatal("hibernated chat kept its session")
	}
	if second.Session == nil || second.Session.PID() != pid {
		t.Fatal("hibernating one chat disturbed the shared process")
	}

	first.Input = "wake"
	app.Active = 0
	app.Flush()
	// The first message of a sleeping chat connects and is sent by the
	// connect callback, so sendChat reports false.
	app.sendChat(first)
	waitFor(t, app, tt, func() bool {
		return first.Session != nil && first.Connected && first.Busy == ""
	})
	if first.Session.PID() != pid {
		t.Errorf("wake started a new process: %d, want %d", first.Session.PID(), pid)
	}
	if first.Info.SessionID != sessionID {
		t.Errorf("wake session id = %q, want %q", first.Info.SessionID, sessionID)
	}
	waitFor(t, app, tt, func() bool {
		return strings.Contains(transcriptText(first), "|wake|")
	})
}

// TestOpenCodeSharedProcessCrashDisconnectsChats checks one dead process
// disconnects every conversation and the next connect starts a fresh one.
func TestOpenCodeSharedProcessCrashDisconnectsChats(t *testing.T) {
	app, tt, workspace := newSharedFakeApp(t)
	first := app.activeChat()
	connect(t, app, tt)
	second := app.newChatTabIn(workspace)
	connect(t, app, tt)
	if first.Session == nil || second.Session == nil {
		t.Fatal("chats not connected")
	}
	pid := first.Session.PID()
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Kill(); err != nil {
		t.Fatalf("kill shared process: %v", err)
	}

	waitFor(t, app, tt, func() bool {
		return first.Session == nil && second.Session == nil
	})
	waitFor(t, app, tt, func() bool {
		app.sharedMu.Lock()
		defer app.sharedMu.Unlock()
		entry := app.sharedProcesses[agent.OpenCodeID]
		return entry == nil || entry.sh == nil
	})

	app.Active = 0
	app.Flush()
	app.Connect()
	waitFor(t, app, tt, func() bool { return first.Session != nil && first.Connected })
	if first.Session.PID() == pid {
		t.Error("reconnect reused the dead process")
	}
}

// TestOpenCodeShutdownClosesSharedProcess checks the app kills the shared agent
// process group on exit.
func TestOpenCodeShutdownClosesSharedProcess(t *testing.T) {
	app, tt, _ := newSharedFakeApp(t)
	first := app.activeChat()
	connect(t, app, tt)
	if first == nil || first.Session == nil {
		t.Fatal("chat not connected")
	}
	sessionDone := first.Session.Done()
	sharedDone := func() <-chan struct{} {
		app.sharedMu.Lock()
		defer app.sharedMu.Unlock()
		entry := app.sharedProcesses[agent.OpenCodeID]
		sh := entry.sh
		return sh.Done()
	}
	done := sharedDone()

	app.Shutdown()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown left the shared agent process running")
	}
	select {
	case <-sessionDone:
	case <-time.After(time.Second):
		t.Error("shutdown did not finish the conversation")
	}
}

// transcriptText is the assistant text currently shown for chat.
func transcriptText(chat *Chat) string {
	if chat == nil {
		return ""
	}
	var text strings.Builder
	for _, message := range chat.Messages {
		if message.Role != RoleAssistant {
			continue
		}
		text.WriteString(message.Text)
	}
	return text.String()
}
