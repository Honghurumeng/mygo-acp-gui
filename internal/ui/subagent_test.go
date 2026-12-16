package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

func TestSubagentSessionStreamsIntoParentChat(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	chat.Input = "/subagent"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !chat.Streaming && chatMessageHas(chat, "Parent received the subagent result.")
	})

	sub := chat.Subagents["fake-subagent-1"]
	if sub == nil {
		t.Fatalf("subagent session was not registered: %+v", chat.Messages)
	}
	if sub.Title != "Researcher" || sub.Description != "Inspects the workspace" || sub.State != "completed" {
		t.Errorf("subagent state = %+v", sub)
	}
	if sub.Card == nil || sub.Card.Status != "completed" || !strings.Contains(sub.Card.Title, "Researcher") {
		t.Errorf("subagent card = %+v", sub.Card)
	}
	if sub.Card != nil && sub.Card.Role != RoleSubagent {
		t.Errorf("subagent card role = %v, want RoleSubagent", sub.Card.Role)
	}
	for _, want := range []string{
		"Inspect the requested workspace.",
		"I will inspect the files first.",
		"Read workspace files",
		"Subagent found the relevant files.",
	} {
		if !chatMessageHas(chat, want) {
			t.Errorf("subagent transcript missing %q: %+v", want, chat.Messages)
		}
	}
	taskRows := 0
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleInbound && strings.Contains(message.Text, "Inspect the requested workspace.") {
			taskRows++
		}
	}
	if taskRows != 1 {
		t.Errorf("subagent task rendered %d times, want one recipient-view row: %+v", taskRows, chat.Messages)
	}

	tt.Frame()
	for _, want := range []string{"SUBAGENT", "Researcher", "Completed", "Subagent found the relevant files.", "Parent received the subagent result."} {
		if !tt.HasText(want) {
			t.Errorf("subagent UI missing %q; texts: %q", want, tt.Texts())
		}
	}
	for _, hidden := range []string{"I will inspect the files first.", "Read workspace files"} {
		if tt.HasText(hidden) {
			t.Errorf("collapsed subagent exposed child transcript %q; texts: %q", hidden, tt.Texts())
		}
	}
	heading, headingOK := tt.Find("SUBAGENT")
	description, descriptionOK := tt.Find("Inspects the workspace")
	if !headingOK || !descriptionOK {
		t.Fatalf("subagent card content missing; texts: %q", tt.Texts())
	}
	if description.Y <= heading.Y {
		t.Errorf("subagent description is above the card header: heading=%+v description=%+v", heading, description)
	}

	rows := conversationRows(chat)
	for _, want := range []string{"I will inspect the files first.", "Read workspace files"} {
		if rowsAfterContain(rows, want) {
			t.Errorf("collapsed subagent rows contain %q", want)
		}
	}
	sub.Card.DetailOpen = true
	rows = conversationRows(chat)
	cardRow := -1
	for i, message := range rows {
		if message == sub.Card {
			cardRow = i
			break
		}
	}
	if cardRow < 0 {
		t.Fatal("expanded conversation has no subagent card")
	}
	// Expanding draws the transcript inside the card: none of it becomes a
	// parent row between the card and the parent's own reply.
	for _, want := range []string{
		"Inspect the requested workspace.",
		"I will inspect the files first.",
		"Read workspace files",
		"Subagent found the relevant files.",
	} {
		if rowsAfterContain(rows[cardRow+1:], want) {
			t.Errorf("expanded subagent leaked %q into the parent flow", want)
		}
	}
	tt.Frame()
	for _, want := range []string{
		"TRANSCRIPT",
		"Inspect the requested workspace.",
		"Thinking",
		"Read workspace files",
		"Subagent found the relevant files.",
		"Parent received the subagent result.",
	} {
		if !tt.HasText(want) {
			t.Errorf("expanded subagent window missing %q; texts: %q", want, tt.Texts())
		}
	}
	heading, headingOK = tt.Find("SUBAGENT")
	child, childOK := tt.Find("Read workspace files")
	if !headingOK || !childOK {
		t.Fatalf("subagent transcript window missing its rows; texts: %q", tt.Texts())
	}
	if child.Y <= heading.Y {
		t.Errorf("child transcript is not inside the card: heading=%+v child=%+v", heading, child)
	}
}

func TestSubagentCardTogglesTranscript(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	sub := &Subagent{ID: "child-1", Title: "Researcher", State: "running"}
	sub.Card = &Message{
		ID:         app.nextID(),
		Role:       RoleSubagent,
		Title:      "Subagent · Researcher",
		Status:     "in_progress",
		SubagentID: sub.ID,
		Done:       true,
	}
	chat.Subagents = map[string]*Subagent{sub.ID: sub}
	app.addMessage(chat, sub.Card)
	app.addMessage(chat, &Message{
		ID:           app.nextID(),
		Role:         RoleAssistant,
		Text:         "Child result.",
		SubagentID:   sub.ID,
		SubagentName: sub.Title,
		Done:         true,
	})
	app.addMessage(chat, &Message{
		ID:           app.nextID(),
		Role:         RoleTool,
		Title:        "Read child files",
		Status:       "completed",
		ToolCallID:   "child-tool-1",
		SubagentID:   sub.ID,
		SubagentName: sub.Title,
		Done:         true,
	})

	tt := mui.NewTester(app.View, 1060, 760)
	tt.Frame()
	if tt.HasText("Read child files") {
		t.Fatal("collapsed card exposed the child transcript")
	}
	label := "Toggle subagent details: Subagent · Researcher"
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !sub.Card.DetailOpen || !tt.HasText("Read child files") {
		t.Fatalf("click did not expand child transcript; texts: %q", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sub.Card.DetailOpen || tt.HasText("Read child files") {
		t.Fatalf("second click did not collapse child transcript; texts: %q", tt.Texts())
	}
}

// A child transcript longer than the window scrolls inside the card: the
// parent's own rows below the card stay where they are, and the window opens
// at the end so live output is visible while it arrives.
func TestSubagentTranscriptScrollsInsideItsCard(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	sub := &Subagent{ID: "child-1", Title: "Worker", State: "completed"}
	sub.Card = &Message{
		ID:         app.nextID(),
		Role:       RoleSubagent,
		Title:      "Subagent · Worker",
		Status:     "completed",
		SubagentID: sub.ID,
		DetailOpen: true,
		Done:       true,
	}
	chat.Subagents = map[string]*Subagent{sub.ID: sub}
	app.addMessage(chat, sub.Card)
	for i := 0; i < 40; i++ {
		app.addMessage(chat, &Message{
			ID:           app.nextID(),
			Role:         RoleAssistant,
			Text:         fmt.Sprintf("Child output %02d", i),
			SubagentID:   sub.ID,
			SubagentName: sub.Title,
			Done:         true,
		})
	}
	app.addMessage(chat, &Message{ID: app.nextID(), Role: RoleAssistant, Text: "Parent tail.", Done: true})

	tt := mui.NewTester(app.View, 1060, 760)
	tt.Frame()
	if !sub.Transcript.AtEnd() {
		t.Errorf("transcript did not open at its end: %+v", sub.Transcript)
	}
	tail, ok := tt.Find("Parent tail.")
	if !ok {
		t.Fatalf("parent row missing; texts: %q", tt.Texts())
	}
	label, ok := tt.Find("TRANSCRIPT")
	if !ok {
		t.Fatalf("transcript window has no label; texts: %q", tt.Texts())
	}

	// The wheel over the window scrolls the child's transcript, not the
	// conversation list around the card.
	tt.Scroll(label.X+40, label.Y+60, 0, -300)
	tt.Frame()
	if sub.Transcript.AtEnd() {
		t.Errorf("wheel over the window did not scroll the transcript: %+v", sub.Transcript)
	}
	after, ok := tt.Find("Parent tail.")
	if !ok || after.Y != tail.Y {
		t.Errorf("scrolling the window moved the parent flow: before %+v after %+v", tail, after)
	}
}

// The card header names the child, so its transcript rows carry no per-row
// attribution; a child row that has no card (a malformed or late update) keeps
// the chip so it still says where it came from.
func TestSubagentTagOnlyOutsideTheCard(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	sub := &Subagent{ID: "child-1", Title: "Worker", State: "completed"}
	sub.Card = &Message{
		ID:         app.nextID(),
		Role:       RoleSubagent,
		Title:      "Subagent card",
		Status:     "completed",
		SubagentID: sub.ID,
		DetailOpen: true,
		Done:       true,
	}
	chat.Subagents = map[string]*Subagent{sub.ID: sub}
	app.addMessage(chat, sub.Card)
	name := "Researcher " + strings.Repeat("with-a-very-long-title-", 8)
	app.addMessage(chat, &Message{
		ID:           app.nextID(),
		Role:         RoleTool,
		Title:        "Read child files",
		Status:       "completed",
		ToolCallID:   "child-tool-1",
		SubagentID:   sub.ID,
		SubagentName: name,
		Done:         true,
	})

	tt := mui.NewTester(app.View, 1060, 760)
	tt.Frame()
	if !tt.HasText("Read child files") {
		t.Fatalf("child tool card missing; texts: %q", tt.Texts())
	}
	if tt.HasText("Subagent · " + name) {
		t.Errorf("expanded card repeated the child name on a transcript row; texts: %q", tt.Texts())
	}

	// No card for this child: the flat row keeps the marker on the tool card.
	app.addMessage(chat, &Message{
		ID:           app.nextID(),
		Role:         RoleTool,
		Title:        "Orphan tool",
		Status:       "completed",
		ToolCallID:   "orphan-tool",
		SubagentID:   "child-2",
		SubagentName: name,
		Done:         true,
	})
	tt.Frame()
	marker, ok := tt.Find("Subagent · " + name)
	if !ok {
		t.Fatalf("orphan child tool card lost the subagent marker; texts: %q", tt.Texts())
	}
	title, ok := tt.Find("Orphan tool")
	if !ok {
		t.Fatalf("orphan tool card missing; texts: %q", tt.Texts())
	}
	if marker.Y < title.Y-12 || marker.Y > title.Y+12 {
		t.Errorf("marker is not on the tool card header row: marker=%+v title=%+v", marker, title)
	}
}

func TestDeferredTurnWaitsForParentReactionToGoQuiet(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	turn := &turnState{startedAt: time.Now().Add(-2 * time.Second), tools: map[string]*Message{}}
	chat.turn = turn
	chat.deferredTurn = turn
	sub := &Subagent{ID: "child", Live: true, State: "running", spawnTurn: turn}
	chat.Subagents = map[string]*Subagent{sub.ID: sub}

	// A live child keeps the quiet window unarmed.
	app.armDeferredSettle(chat)
	if !chat.deferredSettleAt.IsZero() {
		t.Fatalf("settle window armed while the child was still live: %v", chat.deferredSettleAt)
	}

	sub.State = "completed"
	app.armDeferredSettle(chat)
	if chat.deferredSettleAt.IsZero() {
		t.Fatal("settle window was not armed after the child finished")
	}
	app.settleDeferredTurns(time.Now().Add(10 * time.Millisecond))
	if chat.deferredTurn == nil {
		t.Fatal("deferred turn closed before its grace window")
	}

	// A running root tool keeps the turn open even after the quiet deadline:
	// the auto-resumed parent may be waiting for a long command.
	turn.tools["tool"] = &Message{ID: 1, Role: RoleTool, Status: "in_progress"}
	app.settleDeferredTurns(time.Now().Add(time.Hour))
	if chat.deferredTurn == nil {
		t.Fatal("deferred turn closed while a root tool was running")
	}

	// Its terminal update arms the quiet window again; the turn closes when
	// that window expires.
	turn.tools["tool"].Status = "completed"
	app.noteDeferredParentActivity(chat)
	app.settleDeferredTurns(time.Now().Add(10 * time.Millisecond))
	if chat.deferredTurn == nil {
		t.Fatal("deferred turn closed before the post-tool quiet window")
	}
	app.settleDeferredTurns(time.Now().Add(deferredReactionIdle + time.Second))
	if chat.deferredTurn != nil {
		t.Fatal("deferred turn stayed open after the quiet window")
	}
	var summary *Message
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleTurn {
			summary = message
		}
	}
	if summary == nil || summary.Elapsed <= 0 {
		t.Fatalf("Took row missing after a quiet deferred turn: %+v", summary)
	}
}

func TestLiveSubagentFollowUpKeepsNewTurnDeferred(t *testing.T) {
	app, chat, s, placeholder := liveChunkApp(t)
	placeholder.Text = "First reply"
	turn1 := chat.turn
	turn1.startedAt = time.Now().Add(-10 * time.Second)
	title := "Worker"
	app.applyUpdate(chat, session.Event{
		Session: s, SessionID: "root", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID: "child", Title: &title, State: "running", StateKnown: true, Live: true,
		},
	})
	sub := chat.subagent("child")
	if sub == nil || sub.spawnTurn != turn1 {
		t.Fatalf("initial live child = %+v", sub)
	}
	app.applyUpdate(chat, session.Event{
		Session: s, SessionID: "root", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{SessionID: "child", State: "completed", StateKnown: true, Live: true},
	})
	app.applyPromptResult(chat, turn1, acp.PromptResult{StopReason: "end_turn"}, nil)

	// OpenCode reuses the same child session for a follow-up in the next user
	// turn. Its new run must bind to the new turn instead of keeping the old
	// spawnTurn, otherwise the parent prompt result would end this turn while
	// the child is still working.
	chat.Streaming = true
	turn2 := &turnState{
		assistant:    &Message{ID: app.nextID(), Role: RoleAssistant},
		tools:        make(map[string]*Message),
		number:       2,
		startedAt:    time.Now().Add(-time.Second),
		startMessage: len(chat.Messages),
	}
	chat.turn = turn2
	app.applyUpdate(chat, session.Event{
		Session: s, SessionID: "root", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{SessionID: "child", State: "running", StateKnown: true, Live: true},
	})
	if sub.spawnTurn != turn2 {
		t.Fatalf("follow-up spawnTurn = %p, want turn2 %p", sub.spawnTurn, turn2)
	}
	if sub.State != "running" || !sub.EndedAt.IsZero() {
		t.Fatalf("follow-up child state = %q ended=%v", sub.State, sub.EndedAt)
	}
	app.applyPromptResult(chat, turn2, acp.PromptResult{StopReason: "end_turn"}, nil)
	if chat.deferredTurn != turn2 {
		t.Fatalf("follow-up turn was not deferred: %+v", chat.deferredTurn)
	}
	turns := 0
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleTurn {
			turns++
		}
	}
	if turns != 1 {
		t.Fatalf("Took rows = %d, want only the first turn while the follow-up child runs", turns)
	}

	app.applyUpdate(chat, session.Event{
		Session: s, SessionID: "root", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{SessionID: "child", State: "completed", StateKnown: true, Live: true},
	})
	if chat.deferredTurn == nil {
		t.Fatal("deferred follow-up turn closed when the child only settled")
	}
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "parent-result-2", "Follow-up summary"))
	app.settleDeferredTurns(time.Now().Add(deferredReactionIdle + time.Second))
	if chat.deferredTurn != nil {
		t.Fatal("deferred follow-up turn stayed open after the parent reaction went quiet")
	}
	parentRow, tookRow := -1, -1
	for i, message := range chat.Messages {
		if message == nil {
			continue
		}
		if message.Role == RoleAssistant && message.SubagentID == "" &&
			strings.Contains(message.Text, "Follow-up summary") {
			parentRow = i
		}
		if message.Role == RoleTurn {
			tookRow = i
		}
	}
	if parentRow < 0 || tookRow < parentRow {
		t.Fatalf("follow-up Took row landed before the parent reaction (parent %d, took %d)", parentRow, tookRow)
	}
}

func TestOpenCodeFollowUpToolResultRevivesFinishedChild(t *testing.T) {
	app, chat, s, _ := liveChunkApp(t)
	oldTurn := &turnState{startedAt: time.Now().Add(-10 * time.Second), tools: map[string]*Message{}}
	chat.turn = oldTurn
	chat.Streaming = true
	sub := &Subagent{
		ID: "child", ParentID: "root", State: "completed", Live: true,
		Listed: true, TrayOnly: true, spawnTurn: oldTurn,
		StartedAt: time.Now().Add(-5 * time.Second), EndedAt: time.Now().Add(-4 * time.Second),
	}
	chat.Subagents = map[string]*Subagent{sub.ID: sub}
	chat.Messages = append(chat.Messages, &Message{ID: app.nextID(), Role: RoleUser, Text: "跟进"})
	turn := &turnState{
		tools:     make(map[string]*Message),
		number:    1,
		startedAt: time.Now(),
	}
	chat.turn = turn
	app.applyUpdate(chat, session.Event{
		Session: s, SessionID: "root", Kind: session.UpdateToolCall,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_spawn", Name: "subagent", Status: "completed",
			RawOutput: json.RawMessage(`{"metadata":{"sessionID":"child","status":"running"}}`),
		},
	})
	if sub.State != "running" || sub.spawnTurn != turn {
		t.Fatalf("follow-up child = state %q spawnTurn %p, want running on %p", sub.State, sub.spawnTurn, turn)
	}
	if !sub.EndedAt.IsZero() {
		t.Fatalf("revived child kept its old end time: %v", sub.EndedAt)
	}
}

func TestLiveSubagentKeepsTurnOpenUntilItFinishes(t *testing.T) {
	oldGrace, oldIdle, oldCheck := deferredReactionGrace, deferredReactionIdle, deferredSettleCheck
	deferredReactionGrace, deferredReactionIdle, deferredSettleCheck = 2*time.Second, 250*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() {
		deferredReactionGrace, deferredReactionIdle, deferredSettleCheck = oldGrace, oldIdle, oldCheck
	})
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	chat.Input = "/live-subagent"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	// The parent prompt result is already back, but the live child keeps the
	// turn (and its timer) open.
	waitFor(t, app, tt, func() bool {
		sub := chat.Subagents["fake-live-1"]
		return !chat.Streaming && chat.deferredTurn != nil && sub != nil && sub.Live
	})
	if !tt.HasText("Working") {
		t.Errorf("live timer disappeared while the child was running; texts: %q", tt.Texts())
	}
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleTurn {
			t.Fatalf("Took row was added before the live child finished: %+v", message)
		}
	}

	// The child has finished, but the parent's own reaction to the report is
	// still streaming: the turn must stay open instead of freezing at the
	// child's completion.
	waitFor(t, app, tt, func() bool {
		sub := chat.Subagents["fake-live-1"]
		return sub != nil && sub.State == "completed" &&
			chatMessageHas(chat, "Background result received.")
	})
	if chat.deferredTurn == nil {
		t.Fatal("deferred turn closed as soon as the child finished; it must cover the parent reaction")
	}
	if !tt.HasText("Working") {
		t.Errorf("live timer disappeared before the parent reaction settled; texts: %q", tt.Texts())
	}
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleTurn {
			t.Fatalf("Took row was added before the parent reaction settled: %+v", message)
		}
	}

	// Once the parent reaction has been quiet for the window, the turn closes
	// and the Took row lands after that reaction.
	waitFor(t, app, tt, func() bool {
		sub := chat.Subagents["fake-live-1"]
		return sub != nil && sub.State == "completed" && chat.deferredTurn == nil
	})
	parentRow, tookRow := -1, -1
	for i, message := range chat.Messages {
		if message == nil {
			continue
		}
		if message.Role == RoleAssistant && message.SubagentID == "" &&
			strings.Contains(message.Text, "Background result received.") {
			parentRow = i
		}
		if message.Role == RoleTurn {
			tookRow = i
		}
	}
	if parentRow < 0 {
		t.Fatalf("parent reaction row missing: %+v", chat.Messages)
	}
	if tookRow < parentRow {
		t.Fatalf("Took row landed before the parent reaction (parent %d, took %d)", parentRow, tookRow)
	}
	var summary *Message
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleTurn {
			summary = message
		}
	}
	if summary == nil || summary.Elapsed <= 0 {
		t.Fatalf("deferred Took row missing after the child finished: %+v", summary)
	}

	var childTool *Message
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleTool && message.SubagentID == "fake-live-1" {
			childTool = message
		}
	}
	if childTool == nil || childTool.Status != "completed" {
		t.Fatalf("child tool was left pending: %+v", childTool)
	}

	sub := chat.Subagents["fake-live-1"]
	if sub == nil || sub.Card == nil {
		t.Fatalf("live subagent card missing: %+v", sub)
	}
	for _, hidden := range []string{"The live subagent is still working.", "Live researcher: shell"} {
		if tt.HasText(hidden) {
			t.Errorf("collapsed subagent exposed child output %q", hidden)
		}
	}
	sub.Card.DetailOpen = true
	tt.Frame()
	for _, want := range []string{
		"The live subagent is still working.",
		"Live researcher: shell",
		"Live subagent finished.",
		"Background result received.",
	} {
		if !tt.HasText(want) {
			t.Errorf("missing %q after the live child finished; texts: %q", want, tt.Texts())
		}
	}
}

func TestFinishSubagentSettlesPendingTools(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	sub := &Subagent{ID: "child-1", Title: "Worker", State: "completed"}
	sub.Card = &Message{ID: app.nextID(), Role: RoleSubagent, Title: "Subagent · Worker", SubagentID: sub.ID, Done: true}
	chat.Subagents = map[string]*Subagent{sub.ID: sub}
	app.addMessage(chat, sub.Card)
	pending := &Message{
		ID:         app.nextID(),
		Role:       RoleTool,
		Title:      "shell",
		Status:     "pending",
		ToolCallID: "child-tool",
		SubagentID: sub.ID,
		Done:       true,
	}
	sub.turn = &turnState{tools: map[string]*Message{"child-tool": pending}}

	app.finishSubagentMessages(sub)
	if pending.Status != "completed" {
		t.Errorf("pending child tool status = %q, want completed", pending.Status)
	}
	if pending.ToolEnd.IsZero() {
		t.Errorf("settled child tool has no end time")
	}
}

func TestSubagentStatusLabels(t *testing.T) {
	tests := []struct {
		state string
		want  string
	}{
		{state: "starting", want: "Starting"},
		{state: "in_progress", want: "Running"},
		{state: "pending", want: "Waiting"},
		{state: "idle", want: "Completed"},
		{state: "completed", want: "Completed"},
		{state: "cancelled", want: "Cancelled"},
		{state: "failed", want: "Failed"},
		{state: "disconnected", want: "Disconnected"},
		{state: "unknown", want: "Unknown"},
	}
	for _, test := range tests {
		t.Run(test.state, func(t *testing.T) {
			if got := subagentStatusLabel(subagentStatus(&Subagent{State: test.state})); got != test.want {
				t.Errorf("subagentStatusLabel(%q) = %q, want %q", test.state, got, test.want)
			}
		})
	}
}

func TestLastSubagentReplyIsPlainSummary(t *testing.T) {
	chat := &Chat{Messages: []*Message{
		{Role: RoleAssistant, Text: "older reply", SubagentID: "child-1"},
		{Role: RoleAssistant, Text: "Found `app.go` and **finished**.\n\nDetails omitted.", SubagentID: "child-1"},
		{Role: RoleAssistant, Text: "parent reply"},
	}}
	if got := lastSubagentReply(chat, "child-1"); got != "Found app.go and finished. Details omitted." {
		t.Errorf("summary = %q", got)
	}
}

func TestSubagentPermissionRoutesToParentChat(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	chat.Input = "/subagent /permission"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission != nil && app.Permission.Request.SessionID == "fake-subagent-1"
	})
	if sub := chat.Subagents["fake-subagent-1"]; sub == nil || sub.Title != "Researcher" {
		t.Errorf("permission subagent is not registered: %+v", sub)
	}
	tt.Frame()
	if !tt.HasText("Subagent: Researcher") || !tt.HasText("Let the subagent run a command") {
		t.Fatalf("subagent permission dialog missing context; texts: %q", tt.Texts())
	}

	if err := tt.Click("Allow once"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission == nil && !chat.Streaming && chatMessageHas(chat, "Subagent permission granted.")
	})
}

func TestNotificationSummaryIgnoresSubagentReply(t *testing.T) {
	chat := &Chat{Messages: []*Message{
		{Role: RoleAssistant, Text: "Main answer."},
		{Role: RoleAssistant, Text: "Child investigation notes.", SubagentID: "child-1", SubagentName: "Researcher"},
	}}
	if got := notificationSummary(chat); got != "Main answer." {
		t.Errorf("notification summary = %q, want the root assistant reply", got)
	}
}

func chatMessageHas(chat *Chat, want string) bool {
	if chat == nil {
		return false
	}
	for _, message := range chat.Messages {
		if message != nil && (strings.Contains(message.Text, want) || strings.Contains(message.Thought, want) ||
			strings.Contains(message.Title, want) || strings.Contains(message.Detail, want)) {
			return true
		}
	}
	return false
}

func rowsAfterContain(rows []*Message, want string) bool {
	for _, message := range rows {
		if message == nil {
			continue
		}
		if strings.Contains(message.Text, want) || strings.Contains(message.Thought, want) ||
			strings.Contains(message.Title, want) || strings.Contains(message.Detail, want) {
			return true
		}
	}
	return false
}

func TestSubagentUserChunkUsesInboundRow(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), Agents: []agent.LaunchSpec{}})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := app.activeChat()
	sub := app.ensureSubagent(chat, "child", "root")
	if sub == nil {
		t.Fatal("subagent was not created")
	}
	app.applySubagentEvent(chat, session.Event{Kind: session.UpdateUserChunk, SessionID: "child", Text: "do the thing"})
	app.applySubagentEvent(chat, session.Event{Kind: session.UpdateUserChunk, SessionID: "child", Text: " now"})
	var inbound []*Message
	for _, message := range chat.Messages {
		if message.Role == RoleInbound && message.SubagentID == "child" {
			inbound = append(inbound, message)
		}
	}
	if len(inbound) != 1 || inbound[0].Text != "do the thing now" {
		t.Fatalf("inbound rows = %+v", inbound)
	}

	// An assistant reply closes the inbound row; the next user chunk starts a
	// new one instead of appending to the conversation's earlier row.
	app.applySubagentEvent(chat, session.Event{Kind: session.UpdateMessageChunk, SessionID: "child", Text: "working"})
	app.applySubagentEvent(chat, session.Event{Kind: session.UpdateUserChunk, SessionID: "child", Text: "next"})
	inbound = nil
	for _, message := range chat.Messages {
		if message.Role == RoleInbound && message.SubagentID == "child" {
			inbound = append(inbound, message)
		}
	}
	if len(inbound) != 2 || inbound[0].Text != "do the thing now" || inbound[1].Text != "next" {
		t.Fatalf("inbound rows after reply = %+v", inbound)
	}
}
