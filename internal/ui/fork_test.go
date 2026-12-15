package ui

import (
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

func forkTestChat(messages ...*Message) *Chat {
	return &Chat{ID: 1, Messages: messages}
}

func forkTestPrompt(text, entryID string) *Message {
	return &Message{ID: 1, Role: RoleUser, Text: text, EntryID: entryID, Done: true}
}

// turnForkTarget is what names a turn's fork point, so it decides both which
// agent entry a click forks at and where the transcript is cut.
func TestTurnForkTarget(t *testing.T) {
	t.Run("forks at the next prompt when there are later turns", func(t *testing.T) {
		turn := &Message{ID: 2, Role: RoleTurn, Elapsed: 1}
		chat := forkTestChat(
			forkTestPrompt("one", "entry-1"),
			turn,
			forkTestPrompt("two", "entry-2"),
			&Message{ID: 3, Role: RoleTurn, Elapsed: 1},
		)
		entryID, clone, keep, ok := turnForkTarget(chat, turn)
		if !ok || clone || entryID != "entry-2" || keep != 2 {
			t.Fatalf("target = (%q, clone=%v, keep=%d, ok=%v)", entryID, clone, keep, ok)
		}
	})

	t.Run("keeps the newest turn out of a clone's cut", func(t *testing.T) {
		turn := &Message{ID: 2, Role: RoleTurn, Elapsed: 1}
		chat := forkTestChat(forkTestPrompt("one", "entry-1"), turn)
		entryID, clone, keep, ok := turnForkTarget(chat, turn)
		if !ok || !clone || entryID != "" || keep != 2 {
			t.Fatalf("target = (%q, clone=%v, keep=%d, ok=%v)", entryID, clone, keep, ok)
		}
	})

	t.Run("skips prompts that recorded no entry", func(t *testing.T) {
		turn := &Message{ID: 2, Role: RoleTurn, Elapsed: 1}
		chat := forkTestChat(
			forkTestPrompt("one", "entry-1"),
			turn,
			// /compact and handled extension commands add a visible row but no
			// agent-side user message, so they are not fork points.
			forkTestPrompt("/compact", ""),
			&Message{ID: 3, Role: RoleTurn, Elapsed: 1},
			forkTestPrompt("three", "entry-3"),
		)
		entryID, clone, keep, ok := turnForkTarget(chat, turn)
		if !ok || clone || entryID != "entry-3" || keep != 2 {
			t.Fatalf("target = (%q, clone=%v, keep=%d, ok=%v)", entryID, clone, keep, ok)
		}
	})

	t.Run("refuses when a later prompt has no entry to fork at", func(t *testing.T) {
		turn := &Message{ID: 2, Role: RoleTurn, Elapsed: 1}
		chat := forkTestChat(
			forkTestPrompt("one", ""),
			turn,
			forkTestPrompt("two", ""),
			&Message{ID: 3, Role: RoleTurn, Elapsed: 1},
		)
		if _, _, _, ok := turnForkTarget(chat, turn); ok {
			t.Fatal("expected no fork target without agent entry ids")
		}
	})

	t.Run("ignores subagent prompts", func(t *testing.T) {
		turn := &Message{ID: 2, Role: RoleTurn, Elapsed: 1}
		chat := forkTestChat(
			forkTestPrompt("one", "entry-1"),
			turn,
			&Message{ID: 4, Role: RoleUser, Text: "task", SubagentID: "child"},
		)
		if _, clone, _, ok := turnForkTarget(chat, turn); !ok || !clone {
			t.Fatalf("clone = %v, ok = %v, want a clone", clone, ok)
		}
	})

	t.Run("needs the row to be in the transcript", func(t *testing.T) {
		chat := forkTestChat(forkTestPrompt("one", "entry-1"))
		if _, _, _, ok := turnForkTarget(chat, &Message{ID: 9, Role: RoleTurn}); ok {
			t.Fatal("expected no target for a row that is not in the chat")
		}
	})
}

// The branch action must stay hidden for every agent that does not announce
// pi-acp's session control, and while the chat cannot switch sessions.
func TestCanForkAfterNeedsSessionControl(t *testing.T) {
	live := func() *Chat {
		chat := &Chat{ID: 1}
		chat.Session = sessionStub()
		return chat
	}
	if canFork(&App{}, live()) {
		t.Fatal("announced no session control but the action is available")
	}
	chat := live()
	chat.Info.AgentCapabilities = acp.AgentCapabilities{
		Meta: []byte(`{"piAcp":{"sessionControl":["piAcp/session/fork","piAcp/session/clone"]}}`),
	}
	if !canFork(&App{}, chat) {
		t.Fatal("pi session control announced but the action is hidden")
	}
	for name, mutate := range map[string]func(*Chat){
		"streaming": func(c *Chat) { c.Streaming = true },
		"busy":      func(c *Chat) { c.Busy = "load" },
		"cancelling": func(c *Chat) {
			c.Cancelling = true
		},
		"replay":     func(c *Chat) { c.replaying = true },
		"connecting": func(c *Chat) { c.Connecting = true },
		"closed":     func(c *Chat) { c.Closed = true },
		"draft":      func(c *Chat) { c.Session = nil },
	} {
		chat := live()
		chat.Info.AgentCapabilities = acp.AgentCapabilities{
			Meta: []byte(`{"piAcp":{"sessionControl":["piAcp/session/fork"]}}`),
		}
		mutate(chat)
		if canFork(&App{}, chat) {
			t.Errorf("%s: the fork action stayed available", name)
		}
	}
}

// A sleeping conversation keeps its session id but lost its process. Its turn
// captions still offer the fork: the click wakes the chat and forks afterwards.
func TestCanForkAfterAllowsSleepingChat(t *testing.T) {
	chat := &Chat{ID: 1, Info: session.Info{SessionID: "saved-session"}}
	chat.Info.AgentCapabilities = acp.AgentCapabilities{
		Meta: []byte(`{"piAcp":{"sessionControl":["piAcp/session/fork"]}}`),
	}
	if !chat.sleeping() {
		t.Fatal("a chat with only a session id is not sleeping")
	}
	if !canFork(&App{}, chat) {
		t.Fatal("the sleeping chat hides the fork action")
	}
}

// forkCut re-resolves a sleeping chat's cut in the replayed transcript: by the
// agent entry id for a fork, and not at all for a clone.
func TestForkCut(t *testing.T) {
	messages := []*Message{
		forkTestPrompt("one", "entry-1"),
		{ID: 2, Role: RoleTurn},
		forkTestPrompt("two", "entry-2"),
		{ID: 3, Role: RoleTurn},
	}
	if keep, ok := forkCut(messages, &pendingFork{entryID: "entry-2"}); !ok || keep != 2 {
		t.Fatalf("fork cut = (%d, %v), want (2, true)", keep, ok)
	}
	if _, ok := forkCut(messages, &pendingFork{entryID: "entry-9"}); ok {
		t.Fatal("a fork point the replay lost produced a cut")
	}
	if keep, ok := forkCut(messages, &pendingFork{clone: true}); !ok || keep != 0 {
		t.Fatalf("clone cut = (%d, %v), want (0, true)", keep, ok)
	}
	if _, ok := forkCut(messages, nil); ok {
		t.Fatal("a missing fork produced a cut")
	}
}

// TestForkAfterTurnWithFakeAgent forks the conversation after the first turn
// and checks what the tab shows afterwards: the transcript ends where the fork
// started, the session id moved, and both sessions keep their own sidebar row.
func TestForkAfterTurnWithFakeAgent(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)

	for _, prompt := range []string{"first prompt", "second prompt"} {
		current(app).Input = prompt
		tt.Frame()
		if err := tt.Click("Send"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, app, tt, func() bool {
			return !current(app).Streaming && lastAssistantHas(app, "收到："+prompt)
		})
	}
	chat := current(app)
	oldID := chat.Info.SessionID
	if oldID == "" {
		t.Fatal("session id never arrived")
	}
	if chat.userMessageCount() != 2 {
		t.Fatalf("user rows = %d, want 2", chat.userMessageCount())
	}
	for _, message := range chat.Messages {
		if message.Role == RoleUser && message.EntryID == "" {
			t.Fatalf("user row %q has no agent entry id", message.Text)
		}
	}
	if !tt.HasText("Fork after this turn") {
		t.Fatalf("the turn caption carries no fork action; texts: %q", tt.Texts())
	}
	// The face is the icon alone, so the box is a square and not the text
	// button's wider footprint.
	if forkRect := buttonTestRect(t, tt, T("Fork after this turn")); forkRect.W != forkRect.H {
		t.Errorf("the fork action is %v, want a square", forkRect)
	}
	first := firstTurnSummary(chat)
	if first == nil {
		t.Fatal("the first turn has no caption")
	}

	app.forkAfterTurn(chat, first)

	waitFor(t, app, tt, func() bool {
		chat := current(app)
		return chat.Busy == "" && chat.Info.SessionID != "" && chat.Info.SessionID != oldID
	})
	chat = current(app)
	if chat.userMessageCount() != 1 {
		t.Fatalf("user rows after fork = %d, want 1", chat.userMessageCount())
	}
	for _, message := range chat.Messages {
		if message.Role == RoleUser && message.Text == "second prompt" {
			t.Fatal("the turn after the fork point survived in the transcript")
		}
	}
	if chat.Plan != nil || chat.Subagents != nil {
		t.Error("plan and agents survived a fork they do not belong to")
	}
	if chat.Tokens != nil {
		t.Error("session tokens survived a fork they do not belong to")
	}
	if tt.HasText("Forked.") {
		t.Errorf("fork notice should fold into the status summary; texts: %q", tt.Texts())
	}
	if err := tt.Click("Toggle turn details: 1 status notice"); err != nil {
		t.Fatalf("fork notice fold missing: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Forked.") {
		t.Errorf("fork notice missing after expanding; texts: %q", tt.Texts())
	}
	old := app.Archived[app.archiveIndex("fake", oldID)]
	if len(old.UserTurns) != 2 {
		t.Fatalf("original session turns = %d, want 2 (a fork must not touch it)", len(old.UserTurns))
	}
	forked := app.Archived[app.archiveIndex("fake", chat.Info.SessionID)]
	if forked.SessionID == "" {
		t.Fatal("forked session has no archive row")
	}
	if len(forked.UserTurns) != 1 || forked.UserTurns[0].Number != 1 {
		t.Fatalf("forked session turns = %+v, want only the first turn", forked.UserTurns)
	}
	if forked.UserTurns[0].Tokens != nil {
		t.Error("the copied turn kept its tokens, which would count them twice")
	}
	if forked.Usage != nil || forked.Tokens != nil {
		t.Error("the forked row inherited usage from the branch it left")
	}
}

// TestForkAfterTurnHidesForOtherAgents checks the gate the other agents hit:
// without pi-acp's announcement the caption has no branch action, so nothing
// changes for them.
func TestForkAfterTurnHidesForOtherAgents(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	current(app).Input = "hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：hello")
	})
	// Pretend the agent never announced the session control extension, which
	// is what every non-pi adapter answers initialize with.
	current(app).Info.AgentCapabilities = acp.AgentCapabilities{}
	tt.Frame()
	if tt.HasText("Fork after this turn") {
		t.Fatalf("another agent got a fork action; texts: %q", tt.Texts())
	}
	if firstTurnSummary(current(app)) == nil {
		t.Fatal("the turn caption is missing")
	}
}

// firstTurnSummary is the caption that closes the chat's first turn.
func firstTurnSummary(chat *Chat) *Message {
	for _, message := range chat.Messages {
		if message.Role == RoleTurn && message.Elapsed > 0 {
			return message
		}
	}
	return nil
}

// canFork is the read-only form of the action check, for tests that only need
// the verdict.
func canFork(a *App, chat *Chat) bool { return a.canForkAfter(chat) }

// sessionStub is a session value standing in for a live agent process: the
// checks under test only look at whether the chat has one.
func sessionStub() *session.Session { return &session.Session{} }

// newTurnCaptionApp shows one finished turn in a live-looking chat that
// announces pi-acp's session control. The session has no process, so a click
// that reaches the fork stops at "no active session": the test is about the
// caption's action, not about switching.
func newTurnCaptionApp(t *testing.T) (*App, *mui.Tester, *Chat) {
	t.Helper()
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := app.activeChat()
	chat.Session = sessionStub()
	chat.Info.AgentCapabilities = acp.AgentCapabilities{
		Meta: []byte(`{"piAcp":{"sessionControl":["piAcp/session/fork","piAcp/session/clone"]}}`),
	}
	chat.Messages = append(chat.Messages,
		&Message{ID: app.nextID(), Role: RoleUser, Text: "only prompt", EntryID: "entry-1", Done: true},
		&Message{ID: app.nextID(), Role: RoleTurn, Elapsed: time.Second, Done: true},
	)
	tt.Frame()
	return app, tt, chat
}

// The branch action is quiet: it takes no input until the pointer is over the
// turn it closes, and then it starts the fork instead of only looking like it
// would.
func TestTurnForkActionFollowsThePointer(t *testing.T) {
	app, tt, chat := newTurnCaptionApp(t)

	if err := tt.Click("Fork after this turn"); err == nil {
		t.Fatal("the fork action took a click before the pointer came over the turn")
	}
	tt.Frame()

	caption := ""
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "Took ") {
			caption = text
			break
		}
	}
	if caption == "" {
		t.Fatalf("the turn caption is missing; texts: %q", tt.Texts())
	}
	rect, ok := tt.Find(caption)
	if !ok || rect.W == 0 {
		t.Fatalf("caption %q was not drawn: %v", caption, rect)
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()

	if err := tt.Click("Fork after this turn"); err != nil {
		t.Fatalf("click fork: %v", err)
	}
	waitFor(t, app, tt, func() bool { return chat.Busy == "" })
	failed := false
	for _, message := range chat.Messages {
		if message.Role == RoleError && strings.Contains(message.Text, "Fork failed.") {
			failed = true
			break
		}
	}
	if !failed {
		t.Fatalf("the fork action did not run; texts: %q", tt.Texts())
	}
}

// loadedSleeper opens the fake agent's saved session and puts that chat back to
// sleep, so the fork action meets the same state idle hibernation leaves: a
// transcript, a session id and no process.
func loadedSleeper(t *testing.T, app *App) *Chat {
	t.Helper()
	workspace := app.Workspace
	app.openSavedSession(savedSession{
		SessionSummary: acp.SessionSummary{SessionID: "fake-history", Cwd: workspace, Title: "Fake history"},
		AgentID:        "fake",
		Show:           true,
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		app.Flush()
		chat := app.activeChat()
		if chat != nil && chat.Session != nil && !chat.replaying && chat.Busy == "" &&
			chat.Info.SessionID == "fake-history" && chat.userMessageCount() > 0 {
			return chat
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the saved session never finished replaying")
	return nil
}

// A sleeping conversation has no process to switch sessions, so the action
// wakes it first: the wake replays history and the fork runs on the replayed
// transcript.
func TestForkAfterTurnWakesSleepingChat(t *testing.T) {
	app, tt := newFakeApp(t)
	chat := loadedSleeper(t, app)
	// The replayed turn is the branch's leaf, so this fork is a clone.
	chat.Messages = append(chat.Messages, &Message{ID: app.nextID(), Role: RoleTurn, Elapsed: time.Second, Done: true})
	app.hibernateChat(chat)
	if !chat.sleeping() {
		t.Fatal("the chat did not fall asleep")
	}
	tt.Frame()
	if !app.canForkAfter(chat) {
		t.Fatal("the sleeping chat hides the fork action")
	}
	if !tt.HasText("Fork after this turn") {
		t.Fatalf("the turn caption carries no fork action; texts: %q", tt.Texts())
	}
	oldID := chat.Info.SessionID

	app.forkAfterTurn(chat, chat.Messages[len(chat.Messages)-1])

	waitFor(t, app, tt, func() bool {
		return chat.Session != nil && chat.Busy == "" && !chat.replaying &&
			chat.Info.SessionID != "" && chat.Info.SessionID != oldID
	})
	if tt.HasText("Fork failed.") {
		t.Fatalf("the wake fork failed; texts: %q", tt.Texts())
	}
	if !hasRoleText(app, RoleSystem, "Forked.") {
		t.Fatalf("fork notice missing; messages: %+v", chat.Messages)
	}
	if tt.HasText("Forked.") {
		t.Fatalf("fork notice should fold into the status summary; texts: %q", tt.Texts())
	}
	if !tt.HasText("1 status notice") {
		t.Fatalf("folded fork notice summary missing; texts: %q", tt.Texts())
	}
	// The clone kept the branch the replay restored.
	if chat.userMessageCount() != 1 {
		t.Fatalf("user rows after the wake fork = %d, want 1", chat.userMessageCount())
	}
	if app.archiveIndex("fake", oldID) < 0 {
		t.Error("the original session left the archive")
	}
	if app.archiveIndex("fake", chat.Info.SessionID) < 0 {
		t.Error("the forked session has no archive row")
	}
}

// A replay that did not keep the fork point refuses the fork instead of
// cutting the conversation at a guessed row; the tab stays on its session.
func TestForkAfterTurnRefusesWhenWakeLosesForkPoint(t *testing.T) {
	app, tt := newFakeApp(t)
	chat := loadedSleeper(t, app)
	chat.Messages = append(chat.Messages,
		&Message{ID: app.nextID(), Role: RoleTurn, Elapsed: time.Second, Done: true},
		// A prompt row whose agent entry the fake's replay never reproduces.
		&Message{ID: app.nextID(), Role: RoleUser, Text: "later prompt", EntryID: "entry-missing", Done: true},
		&Message{ID: app.nextID(), Role: RoleTurn, Elapsed: time.Second, Done: true},
	)
	turn := firstTurnSummary(chat)
	if turn == nil {
		t.Fatal("the conversation has no turn caption")
	}
	oldID := chat.Info.SessionID
	app.hibernateChat(chat)
	if !chat.sleeping() {
		t.Fatal("the chat did not fall asleep")
	}

	app.forkAfterTurn(chat, turn)

	waitFor(t, app, tt, func() bool {
		return chat.Session != nil && chat.Busy == "" && !chat.replaying
	})
	if chat.Info.SessionID != oldID {
		t.Fatalf("session id moved to %q, want the original %q", chat.Info.SessionID, oldID)
	}
	failed := false
	for _, message := range chat.Messages {
		if message.Role == RoleError && strings.Contains(message.Text, "Fork failed.") {
			failed = true
			break
		}
	}
	if !failed {
		t.Fatalf("the lost fork point was accepted; texts: %q", tt.Texts())
	}
}
