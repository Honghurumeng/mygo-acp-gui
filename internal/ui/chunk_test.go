package ui

import (
	"testing"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

// liveChunkApp builds the smallest live-turn state needed to drive
// session/update events without an agent process.
func liveChunkApp(t *testing.T) (*App, *Chat, *session.Session, *Message) {
	t.Helper()
	s := &session.Session{}
	app := &App{}
	placeholder := &Message{ID: app.nextID(), Role: RoleAssistant}
	chat := &Chat{
		ID:        1,
		Agent:     agent.LaunchSpec{ID: "opencode"},
		Session:   s,
		Connected: true,
		Info:      session.Info{SessionID: "root"},
		Streaming: true,
		Messages:  []*Message{placeholder},
	}
	chat.turn = &turnState{assistant: placeholder, tools: make(map[string]*Message)}
	app.Active = 0
	app.Chats = []*Chat{chat}
	return app, chat, s, placeholder
}

func chunkEvent(s *session.Session, kind, messageID, text string) session.Event {
	return session.Event{
		Session:   s,
		SessionID: "root",
		Kind:      kind,
		MessageID: messageID,
		Text:      text,
	}
}

// OpenCode multiplexes a child session's tool calls onto the parent stream.
// They must go under the subagent card and must not close the parent's
// assistant row, which is streaming the same message in pieces.
func TestChildToolCallKeepsParentReplyInOneRow(t *testing.T) {
	app, chat, s, row := liveChunkApp(t)

	app.applyUpdate(chat, chunkEvent(s, session.UpdateThoughtChunk, "msg-1:reasoning:0", "Let me start "))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateThoughtChunk, "msg-1:reasoning:0", "an explore agent."))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-1", "I started an explore agent (session "))
	app.applyUpdate(chat, session.Event{
		Session:   s,
		SessionID: "root",
		Kind:      session.UpdateToolCall,
		ChildSession: &session.ChildSession{
			ID:       "child-1",
			ParentID: "root",
			Title:    "Explore repository",
			Depth:    1,
		},
		ToolCall: &session.ToolCall{
			ToolCallID: "ses_child-1:call_1",
			Title:      "glob",
			Kind:       "search",
			Status:     "pending",
		},
	})
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-1", "`ses_child-1`), then it will read the repo."))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateThoughtChunk, "msg-1:reasoning:0", " Waiting for it."))

	want := "I started an explore agent (session `ses_child-1`), then it will read the repo."
	if row.Text != want {
		t.Fatalf("reply text = %q, want %q", row.Text, want)
	}
	if row.Thought != "Let me start an explore agent. Waiting for it." {
		t.Errorf("thought = %q", row.Thought)
	}

	rootAssistants := 0
	for _, message := range chat.Messages {
		if message.Role == RoleAssistant && message.SubagentID == "" {
			rootAssistants++
		}
	}
	if rootAssistants != 1 {
		t.Errorf("root assistant rows = %d, want 1: %+v", rootAssistants, chat.Messages)
	}

	sub := chat.Subagents["child-1"]
	if sub == nil || !sub.Listed || !sub.TrayOnly || sub.Card != nil {
		t.Fatalf("OpenCode child should be tray-only without an inline card: %+v", chat.Subagents)
	}
	for _, message := range chat.Messages {
		if message != nil && message.Role == RoleSubagent {
			t.Fatalf("OpenCode child created an inline subagent card: %+v", message)
		}
	}
	var childTool *Message
	for _, message := range chat.Messages {
		if message.Role == RoleTool && message.SubagentID == "child-1" {
			childTool = message
		}
	}
	if childTool == nil || childTool.Title != "glob" {
		t.Fatalf("child tool row = %+v", childTool)
	}

	// The tray-only child's rows stay hidden from the parent conversation.
	for _, message := range conversationRows(chat) {
		if message.Role == RoleTool || message.SubagentID == "child-1" || message.Role == RoleSubagent {
			t.Errorf("child row leaked into parent rows: %+v", message)
		}
	}
}

// A message that finishes while a child keeps streaming must stay in one row
// after the background result, and the reply to that result must start a new
// row. This is the live shape that produced a split parent paragraph and a
// merged "tail + next answer" row.
func TestChildToolKeepsParentParagraphBeforeNextReply(t *testing.T) {
	app, chat, s, placeholder := liveChunkApp(t)

	app.applyUpdate(chat, chunkEvent(s, session.UpdateThoughtChunk, "msg-1:reasoning:0", "Launching an explore agent."))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-1", "I launched an explore agent for the package layout, "))
	app.applyUpdate(chat, session.Event{
		Session:   s,
		SessionID: "root",
		Kind:      session.UpdateToolCall,
		ChildSession: &session.ChildSession{
			ID:       "child-1",
			ParentID: "root",
			Title:    "Explore repository",
			Depth:    1,
		},
		ToolCall: &session.ToolCall{
			ToolCallID: "ses_child-1:call_1",
			Title:      "grep",
			Kind:       "search",
			Status:     "pending",
		},
	})
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-1", "entry points and built-in agents. I will report back."))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateThoughtChunk, "msg-2:reasoning:0", "The child finished."))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-2", "The subagent is done."))

	want := "I launched an explore agent for the package layout, entry points and built-in agents. I will report back."
	if placeholder.Text != want {
		t.Errorf("parent paragraph = %q, want %q", placeholder.Text, want)
	}
	var parentRows []*Message
	for _, message := range chat.Messages {
		if message.Role == RoleAssistant && message.SubagentID == "" {
			parentRows = append(parentRows, message)
		}
	}
	if len(parentRows) != 2 {
		t.Fatalf("parent assistant rows = %d, want 2: %+v", len(parentRows), parentRows)
	}
	if parentRows[1].Text != "The subagent is done." || parentRows[1].Thought != "The child finished." {
		t.Errorf("next reply = %+v", parentRows[1])
	}
}

// Chunks of one messageId keep one row even when a parent tool call arrives
// between them; a different messageId starts a new row after that tool.
func TestMessageIDGroupsChunksAcrossToolCalls(t *testing.T) {
	app, chat, s, first := liveChunkApp(t)

	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-1", "one"))
	app.applyUpdate(chat, session.Event{
		Session:   s,
		SessionID: "root",
		Kind:      session.UpdateToolCall,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_1",
			Title:      "shell",
			Kind:       "execute",
			Status:     "completed",
		},
	})
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-2", "two"))
	// A late piece of msg-1 still belongs above the tool, not below msg-2.
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "msg-1", " more"))

	if first.Text != "one more" {
		t.Errorf("msg-1 text = %q", first.Text)
	}
	var rows []*Message
	for _, message := range chat.Messages {
		if (message.Role == RoleAssistant || message.Role == RoleTool) && message.SubagentID == "" {
			rows = append(rows, message)
		}
	}
	if len(rows) != 3 || rows[0] != first || rows[1].Role != RoleTool || rows[2].Text != "two" {
		t.Fatalf("rows = %+v", rows)
	}
}

// Agents without messageId keep the old behavior: a tool call closes the
// current row and the following text starts a new one.
func TestChunksWithoutMessageIDSplitAtToolCalls(t *testing.T) {
	app, chat, s, first := liveChunkApp(t)

	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "", "before"))
	app.applyUpdate(chat, session.Event{
		Session:   s,
		SessionID: "root",
		Kind:      session.UpdateToolCall,
		ToolCall:  &session.ToolCall{ToolCallID: "call_1", Title: "shell", Kind: "execute", Status: "completed"},
	})
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "", "after"))

	if first.Text != "before" || chat.turn.assistant == nil || chat.turn.assistant.Text != "after" {
		t.Fatalf("first = %q, current = %+v", first.Text, chat.turn.assistant)
	}
}
