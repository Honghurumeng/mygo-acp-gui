package session

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
)

// sharedLaunch builds a LaunchSpec for scripts/fake-shared-agent.mjs, an agent
// that keeps per-session state so one process can serve several conversations.
func sharedLaunch(t *testing.T) (launch agent.LaunchSpec, workspace string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake agent integration tests are Unix-only for now")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	node, err = filepath.Abs(node)
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(repoRoot(t), "scripts", "fake-shared-agent.mjs")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("fake shared agent: %v", err)
	}
	return agent.LaunchSpec{
		ID:      "fake-shared",
		Name:    "fake-shared-agent",
		Command: node,
		Args:    []string{script},
		Env:     os.Environ(),
		Source:  agent.SourceBuiltin,
	}, t.TempDir()
}

func startSharedFake(t *testing.T) *Shared {
	t.Helper()
	launch, workspace := sharedLaunch(t)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	sh, err := StartShared(ctx, Config{
		Launch:    launch,
		Workspace: workspace,
	})
	if err != nil {
		t.Fatalf("start shared fake agent: %v", err)
	}
	t.Cleanup(func() { _ = sh.Close() })
	if sh.PID() <= 0 {
		t.Fatal("shared process has no pid")
	}
	return sh
}

func attachFake(t *testing.T, sh *Shared, updates chan Event) *Session {
	t.Helper()
	workspace := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	s, err := sh.Attach(ctx, Config{
		Launch:    sh.anchor.cfg.Launch,
		Workspace: workspace,
		OnUpdate: func(ev Event) {
			if updates != nil {
				select {
				case updates <- ev:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if s.Info().SessionID == "" {
		t.Fatal("attached session has no id")
	}
	if s.PID() != sh.PID() {
		t.Errorf("view pid = %d, want shared pid %d", s.PID(), sh.PID())
	}
	return s
}

// TestSharedSessionsRunConcurrently proves one process can host two sessions
// whose prompts overlap and whose updates never cross conversations.
func TestSharedSessionsRunConcurrently(t *testing.T) {
	sh := startSharedFake(t)
	updatesA, updatesB := make(chan Event, 256), make(chan Event, 256)
	a := attachFake(t, sh, updatesA)
	b := attachFake(t, sh, updatesB)
	if a.Info().SessionID == b.Info().SessionID {
		t.Fatalf("both views share session id %q", a.Info().SessionID)
	}
	if a.PID() != b.PID() {
		t.Fatalf("views use different processes: %d vs %d", a.PID(), b.PID())
	}

	type outcome struct {
		res acp.PromptResult
		err error
	}
	doneA, doneB := make(chan outcome, 1), make(chan outcome, 1)
	go func() {
		res, err := a.Prompt(context.Background(), "alpha")
		doneA <- outcome{res, err}
	}()
	go func() {
		res, err := b.Prompt(context.Background(), "beta")
		doneB <- outcome{res, err}
	}()

	for _, ch := range []chan outcome{doneA, doneB} {
		select {
		case out := <-ch:
			if out.err != nil {
				t.Fatalf("prompt: %v", out.err)
			}
			if out.res.StopReason != "end_turn" {
				t.Errorf("stop reason = %q", out.res.StopReason)
			}
		case <-time.After(testTimeout):
			t.Fatal("prompt timed out")
		}
	}

	textA := collectChunkText(t, updatesA)
	textB := collectChunkText(t, updatesB)
	if !strings.Contains(textA, a.Info().SessionID+"|alpha|") {
		t.Errorf("A updates = %q", textA)
	}
	if strings.Contains(textA, b.Info().SessionID) {
		t.Errorf("A received B's updates: %q", textA)
	}
	if !strings.Contains(textB, b.Info().SessionID+"|beta|") {
		t.Errorf("B updates = %q", textB)
	}
	if strings.Contains(textB, a.Info().SessionID) {
		t.Errorf("B received A's updates: %q", textB)
	}
}

// TestSharedPermissionRoutesToOwningSession checks session/request_permission
// lands on the conversation that owns the id.
func TestSharedPermissionRoutesToOwningSession(t *testing.T) {
	sh := startSharedFake(t)
	_, workspace := sharedLaunch(t)

	var mu sync.Mutex
	asked := map[string]int{}
	attach := func() *Session {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		s, err := sh.Attach(ctx, Config{
			Launch:    sh.anchor.cfg.Launch,
			Workspace: workspace,
			OnPermission: func(_ context.Context, req PermissionRequest) (acp.RequestPermissionResult, error) {
				mu.Lock()
				asked[req.Session.Info().SessionID]++
				mu.Unlock()
				if req.SessionID != req.Session.Info().SessionID {
					t.Errorf("permission session id = %q, want %q", req.SessionID, req.Session.Info().SessionID)
				}
				return acp.SelectedPermission("allow"), nil
			},
		})
		if err != nil {
			t.Fatalf("attach: %v", err)
		}
		return s
	}
	a, b := attach(), attach()

	if _, err := a.Prompt(context.Background(), "/permission"); err != nil {
		t.Fatalf("A prompt: %v", err)
	}
	mu.Lock()
	gotA, gotB := asked[a.Info().SessionID], asked[b.Info().SessionID]
	mu.Unlock()
	if gotA != 1 {
		t.Errorf("A permission calls = %d, want 1", gotA)
	}
	if gotB != 0 {
		t.Errorf("B received A's permission request (%d calls)", gotB)
	}
}

// TestSharedCancelAndCloseArePerSession checks cancel and close only affect the
// addressed session, and the process keeps serving the other one.
func TestSharedCancelAndCloseArePerSession(t *testing.T) {
	sh := startSharedFake(t)
	_, workspace := sharedLaunch(t)
	attach := func() *Session {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		s, err := sh.Attach(ctx, Config{Launch: sh.anchor.cfg.Launch, Workspace: workspace})
		if err != nil {
			t.Fatalf("attach: %v", err)
		}
		return s
	}
	a, b := attach(), attach()

	slow := make(chan acp.PromptResult, 1)
	slowErr := make(chan error, 1)
	go func() {
		res, err := a.Prompt(context.Background(), "/slow")
		slow <- res
		slowErr <- err
	}()
	time.Sleep(150 * time.Millisecond)
	if err := a.Cancel(); err != nil {
		t.Fatalf("cancel A: %v", err)
	}
	select {
	case err := <-slowErr:
		if err != nil {
			t.Fatalf("A prompt: %v", err)
		}
	case <-time.After(testTimeout):
		t.Fatal("A prompt did not return after cancel")
	}
	select {
	case res := <-slow:
		if res.StopReason != "cancelled" {
			t.Errorf("A stop reason = %q, want cancelled", res.StopReason)
		}
	default:
		t.Fatal("A prompt result missing")
	}

	if _, err := b.Prompt(context.Background(), "after-cancel"); err != nil {
		t.Fatalf("B prompt after A cancel: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("detach A: %v", err)
	}
	select {
	case <-a.Done():
	default:
		t.Error("closed view has an open Done channel")
	}
	if _, err := b.Prompt(context.Background(), "after-close"); err != nil {
		t.Fatalf("B prompt after A close: %v", err)
	}
	select {
	case <-sh.Done():
		t.Fatal("closing one view killed the shared process")
	default:
	}
}

// TestSharedProcessExitNotifiesEveryView checks a dead process still disconnects
// every conversation, with its own Session pointer.
func TestSharedProcessExitNotifiesEveryView(t *testing.T) {
	sh := startSharedFake(t)
	_, workspace := sharedLaunch(t)

	var mu sync.Mutex
	exits := map[*Session]int{}
	exitCh := make(chan struct{}, 2)
	sessions := make([]*Session, 0, 2)
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		s, err := sh.Attach(ctx, Config{
			Launch:    sh.anchor.cfg.Launch,
			Workspace: workspace,
			OnExit: func(exit Exit) {
				mu.Lock()
				exits[exit.Session]++
				mu.Unlock()
				exitCh <- struct{}{}
			},
		})
		cancel()
		if err != nil {
			t.Fatalf("attach: %v", err)
		}
		sessions = append(sessions, s)
	}

	if err := sh.Close(); err != nil {
		t.Fatalf("close shared: %v", err)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-exitCh:
		case <-time.After(5 * time.Second):
			t.Fatal("view did not receive the process exit")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, s := range sessions {
		if exits[s] != 1 {
			t.Errorf("session %s exit callbacks = %d, want 1", s.Info().SessionID, exits[s])
		}
		select {
		case <-s.Done():
		default:
			t.Errorf("session %s Done is still open", s.Info().SessionID)
		}
	}
}

// TestSharedLoadRekeysView checks session/load in a view moves it to the loaded
// id and keeps routing updates there.
func TestSharedLoadRekeysView(t *testing.T) {
	sh := startSharedFake(t)
	_, workspace := sharedLaunch(t)
	updates := make(chan Event, 64)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	view, err := sh.Attach(ctx, Config{
		Launch:    sh.anchor.cfg.Launch,
		Workspace: workspace,
		OnUpdate: func(ev Event) {
			select {
			case updates <- ev:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	oldID := view.Info().SessionID
	if _, err := view.LoadSessionAt(ctx, "shared-history", workspace); err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := view.Info().SessionID; got != "shared-history" {
		t.Fatalf("session id = %q, want shared-history", got)
	}
	// History replay arrives as updates for the view.
	text := collectChunkText(t, updates)
	if !strings.Contains(text, "history answer") {
		t.Errorf("replay updates = %q", text)
	}
	// The old id must no longer route to the view, while the new one does.
	if got := sh.view(oldID); got != nil {
		t.Errorf("old id still routes to %p", got)
	}
	if got := sh.view("shared-history"); got != view {
		t.Errorf("new id routes to %p, want %p", got, view)
	}
	if _, err := view.Prompt(context.Background(), "after-load"); err != nil {
		t.Fatalf("prompt after load: %v", err)
	}
	if text := collectChunkText(t, updates); !strings.Contains(text, "shared-history|after-load|") {
		t.Errorf("post-load updates = %q", text)
	}
}

// TestSharedAttachRejectsDuplicateSession keeps two conversations from fighting
// over the same ACP session.
func TestSharedAttachRejectsDuplicateSession(t *testing.T) {
	sh := startSharedFake(t)
	a := attachFake(t, sh, nil)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	_, err := sh.Attach(ctx, Config{
		Launch:        sh.anchor.cfg.Launch,
		Workspace:     a.cfg.Workspace,
		LoadSessionID: a.Info().SessionID,
	})
	if err == nil {
		t.Fatal("duplicate session was attached twice")
	}
	if !strings.Contains(err.Error(), "already open") {
		t.Errorf("error = %v", err)
	}
	if _, err := a.Prompt(context.Background(), "still-works"); err != nil {
		t.Errorf("original view broke after rejected duplicate: %v", err)
	}
}

// TestSharedLoadChildTranscript replays a child session on a temporary view
// without changing or closing the parent view.
func TestSharedLoadChildTranscript(t *testing.T) {
	sh := startSharedFake(t)
	updates := make(chan Event, 256)
	parent := attachFake(t, sh, updates)

	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	info, events, err := parent.LoadChildTranscript(ctx, "child-history", t.TempDir())
	if err != nil {
		t.Fatalf("load child transcript: %v", err)
	}
	if info.SessionID != "child-history" {
		t.Errorf("child info session id = %q", info.SessionID)
	}
	var text string
	for _, ev := range events {
		if ev.SessionID != "child-history" {
			t.Errorf("event session = %q, want child-history", ev.SessionID)
		}
		if ev.Kind == UpdateMessageChunk {
			text += ev.Text
		}
	}
	if !strings.Contains(text, "history answer") {
		t.Errorf("child replay text = %q", text)
	}
	if parent.Info().SessionID == "" || sh.Views() != 1 {
		t.Errorf("parent view was disturbed: info=%q views=%d", parent.Info().SessionID, sh.Views())
	}
}

// TestSharedChildUpdateRoutesToRootView checks the private child channel is
// dispatched by rootSessionId and buffered when the view is not attached yet.
func TestSharedChildUpdateRoutesToRootView(t *testing.T) {
	sh := &Shared{views: map[string]*Session{}, orphans: map[string][]pendingUpdate{}}
	updates := make(chan Event, 2)
	view := &Session{shared: sh, eventsActive: true, cfg: Config{OnUpdate: func(ev Event) {
		updates <- ev
	}}}
	sh.views["root"] = view

	sh.dispatchChildUpdate(json.RawMessage(`{"rootSessionId":"root","childSessionId":"child",` +
		`"parentSessionId":"root","type":"status","status":"running"}`))
	select {
	case ev := <-updates:
		if ev.Subagent == nil || ev.Subagent.SessionID != "child" || ev.Subagent.State != "running" {
			t.Errorf("routed child status = %+v", ev.Subagent)
		}
	case <-time.After(time.Second):
		t.Fatal("child update did not reach the owning view")
	}

	sh.dispatchChildUpdate(json.RawMessage(`{"rootSessionId":"late","childSessionId":"child",` +
		`"parentSessionId":"late","type":"status","status":"created"}`))
	queued := sh.orphans["late"]
	if len(queued) != 1 || !queued[0].child {
		t.Fatalf("unattached child update was not buffered: %+v", queued)
	}
}

// TestSharedLoadKeepsFullReplay checks a session/load replay larger than the
// orphan cap arrives in full when attaching (and with DeferUpdates, after
// Activate), and when rekeying an existing view.
func TestSharedLoadKeepsFullReplay(t *testing.T) {
	sh := startSharedFake(t)
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()

	updates := make(chan Event, 1024)
	view, err := sh.Attach(ctx, Config{
		Launch:        sh.anchor.cfg.Launch,
		Workspace:     t.TempDir(),
		LoadSessionID: "many-history",
		DeferUpdates:  true,
		OnUpdate: func(ev Event) {
			updates <- ev
		},
	})
	if err != nil {
		t.Fatalf("attach many-history: %v", err)
	}
	defer func() { _ = view.Close() }()
	select {
	case ev := <-updates:
		t.Fatalf("event delivered before Activate: %+v", ev)
	default:
	}
	view.Activate()
	text := collectChunkText(t, updates)
	assertFullReplay(t, text)

	// Loading another long session on an existing view rekeys it; the replay
	// buffered under the new id must also be complete.
	if _, err := view.LoadSessionAt(ctx, "many-rekey", view.cfg.Workspace); err != nil {
		t.Fatalf("load many-rekey: %v", err)
	}
	text = collectChunkText(t, updates)
	assertFullReplay(t, text)

	// Child transcript replay uses a temporary deferred view and must keep
	// the full stream too.
	_, events, err := view.LoadChildTranscript(ctx, "many-child", view.cfg.Workspace)
	if err != nil {
		t.Fatalf("load child transcript: %v", err)
	}
	var childText strings.Builder
	for _, ev := range events {
		if ev.Kind == UpdateMessageChunk {
			childText.WriteString(ev.Text)
		}
	}
	assertFullReplay(t, childText.String())
}

func assertFullReplay(t *testing.T, text string) {
	t.Helper()
	if !strings.Contains(text, "step-0;") || !strings.Contains(text, "step-299;") {
		t.Errorf("replay truncated: has step-0=%t step-299=%t", strings.Contains(text, "step-0;"), strings.Contains(text, "step-299;"))
	}
	if got := strings.Count(text, "step-"); got != 300 {
		t.Errorf("replay steps = %d, want 300", got)
	}
	if !strings.Contains(text, "history answer") {
		t.Errorf("replay misses final answer: %q", text)
	}
}

func collectChunkText(t *testing.T, updates <-chan Event) string {
	t.Helper()
	var text strings.Builder
	for {
		select {
		case ev := <-updates:
			if ev.Kind == UpdateMessageChunk {
				text.WriteString(ev.Text)
			}
		case <-time.After(300 * time.Millisecond):
			return text.String()
		}
	}
}
