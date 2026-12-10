package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
)

// Whitespace is still part of the original chunk stream, but it is not a
// visible answer and must not create a boundary or an empty list item.
func TestTurnDetailsIgnoresWhitespaceBody(t *testing.T) {
	for _, text := range []string{"", " ", "\r\n\t", "\u00a0\u3000"} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			first := &Message{ID: 2, Role: RoleAssistant, Thought: "first thought", Text: text, Done: true}
			blank := &Message{ID: 4, Role: RoleAssistant, Thought: text, Text: text, Done: true}
			last := &Message{ID: 7, Role: RoleAssistant, Text: "\n  Answer.\n", Done: true}
			chat := &Chat{Messages: []*Message{
				{ID: 1, Role: RoleUser, Text: "question", Done: true},
				first,
				{ID: 3, Role: RoleTool, Title: "read a.go", Done: true},
				blank,
				{ID: 5, Role: RoleAssistant, Thought: "second thought", Done: true},
				{ID: 6, Role: RoleTool, Title: "read b.go", Done: true},
				last,
			}}
			rows := conversationRows(chat)
			if got := rowRoles(rows); got != "user,details,assistant" {
				t.Fatalf("folded rows = %s", got)
			}
			if rows[1].GroupThoughts != 2 || rows[1].GroupTools != 2 || rows[1].GroupKey != first.ID {
				t.Fatalf("counts = %+v, want 2 thoughts / 2 tools with key %d", rows[1], first.ID)
			}
			*chat.detailsOpen(first.ID) = true
			rows = conversationRows(chat)
			if got := rowRoles(rows); got != "user,details,assistant,tool,assistant,tool,assistant" {
				t.Fatalf("opened rows = %s", got)
			}
			if rows[2] != first || rows[len(rows)-1] != last || first.hideThought {
				t.Fatal("opening details changed message identity or hid the thought")
			}
			if first.Text != text || blank.Text != text || blank.Thought != text || last.Text != "\n  Answer.\n" {
				t.Fatal("visibility checks rewrote original content")
			}
		})
	}
}

// Reproduce the reported pi turn's successful responses: 13 thought-bearing
// messages, one tool-only message, and 46 calls. Tool result updates must not
// count twice. Exercise both real-time chunk accumulation and replay keys.
func TestTurnDetailsWhitespaceCountsLiveAndReplay(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(fmt.Sprintf("replay=%t", replay), func(t *testing.T) {
			var app *App
			var chat *Chat
			var s *session.Session
			if replay {
				app, chat, s = replayTestApp(t)
				app.applyUpdate(chat, replayEvent(s, session.UpdateUserChunk, "question", "user", time.Time{}))
			} else {
				app, chat, s, _ = liveChunkApp(t)
				chat.Messages = append([]*Message{{ID: app.nextID(), Role: RoleUser, Text: "question", Done: true}}, chat.Messages...)
			}
			chunk := func(kind, text, key string) {
				if replay {
					app.applyUpdate(chat, replayEvent(s, kind, text, key, time.Time{}))
				} else {
					app.applyUpdate(chat, chunkEvent(s, kind, key, text))
				}
			}
			calls := 0
			for step, tools := range []int{5, 6, 6, 6, 1, 5, 4, 1, 3, 1, 1, 5, 1, 1} {
				key := fmt.Sprintf("assistant-%d", step)
				if step != 7 { // one tool-only response
					chunk(session.UpdateThoughtChunk, fmt.Sprintf("thought %d", step), key)
				}
				if step == 4 {
					chunk(session.UpdateMessageChunk, " ", key)
				}
				if step == 6 {
					chunk(session.UpdateMessageChunk, "\r\n\t", "blank")
				}
				for range tools {
					calls++
					id := fmt.Sprintf("call-%d", calls)
					app.applyUpdate(chat, session.Event{Session: s, Kind: session.UpdateToolCall, ToolCall: &session.ToolCall{
						ToolCallID: id, Title: "read a.go", Kind: "read", Status: "pending",
					}})
					app.applyUpdate(chat, session.Event{Session: s, Kind: session.UpdateToolCallDone, ToolCall: &session.ToolCall{
						ToolCallID: id, Status: "completed",
					}})
				}
			}
			if replay {
				app.finishReplay(chat)
			} else {
				chat.turn.finishAssistants()
				chat.Streaming = false
			}
			rows := conversationRows(chat)
			if got := rowRoles(rows); got != "user,details" {
				t.Fatalf("folded rows = %s, want one uninterrupted run", got)
			}
			if rows[1].GroupThoughts != 13 || rows[1].GroupTools != 46 {
				t.Fatalf("counts = %+v, want 13 thoughts / 46 calls", rows[1])
			}
			key := rows[1].GroupKey
			*chat.detailsOpen(key) = true
			rows = conversationRows(chat)
			if len(rows) != 61 || rows[1].GroupKey != key { // prompt, counts, 13 thoughts, 46 tools
				t.Fatalf("opened rows = %d, want 61 with stable key %d", len(rows), key)
			}
			tools, thoughts := 0, 0
			for _, row := range rows {
				switch row.Role {
				case RoleTool:
					tools++
					if row.Status != "completed" {
						t.Errorf("tool %s lost its result", row.ToolCallID)
					}
				case RoleAssistant:
					thoughts++
					if strings.TrimSpace(row.Thought) == "" {
						t.Errorf("blank assistant became a list item: %+v", row)
					}
				}
			}
			if tools != 46 || thoughts != 13 {
				t.Fatalf("expanded counts = %d thoughts / %d tools", thoughts, tools)
			}
		})
	}
}

func TestTurnDetailsWhitespacePreservesLivePrefix(t *testing.T) {
	app, chat, s, reply := liveChunkApp(t)
	chat.Messages = append([]*Message{{ID: app.nextID(), Role: RoleUser, Text: "question", Done: true}}, chat.Messages...)
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "message-1", "\n  "))
	if got := rowRoles(conversationRows(chat)); got != "user,assistant" {
		t.Fatalf("live whitespace placeholder = %s, want waiting row", got)
	}
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "message-1", "hello"))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "message-1", " "))
	app.applyUpdate(chat, chunkEvent(s, session.UpdateMessageChunk, "message-1", "world\n"))
	if reply.Text != "\n  hello world\n" {
		t.Fatalf("streamed text = %q, whitespace chunks were lost", reply.Text)
	}
}

func TestTurnDetailsWhitespaceKeepsFailureBoundaries(t *testing.T) {
	for _, boundary := range []*Message{
		{ID: 4, Role: RoleError, Text: "connection failed", Done: true},
		{ID: 4, Role: RoleSystem, Text: "Turn failed: UND_ERR_SOCKET", NoticeKind: "turn_error", NoticeLevel: "error", Done: true},
		{ID: 4, Role: RoleSystem, Text: "Stopped by user.", NoticeKind: "force_stop", Done: true},
		{ID: 4, Role: RoleSystem, Text: "extension message", NoticeKind: "extension", Done: true},
		{ID: 4, Role: RoleTurn, Elapsed: time.Second, Done: true},
	} {
		chat := &Chat{Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "question", Done: true},
			{ID: 2, Role: RoleAssistant, Text: " ", Thought: "partial thought", Done: true},
			{ID: 3, Role: RoleTool, Title: "read a.go", Done: true},
			boundary,
			{ID: 5, Role: RoleAssistant, Text: "\n", Thought: "after retry", Done: true},
			{ID: 6, Role: RoleTool, Title: "read b.go", Done: true},
		}}
		rows := conversationRows(chat)
		if len(rows) != 4 || rows[1].Role != RoleDetails || rows[2] != boundary || rows[3].Role != RoleDetails {
			t.Fatalf("visible %s boundary lost or crossed: %s", messageRoleName(boundary.Role), rowRoles(rows))
		}
		if rows[1].GroupThoughts != 1 || rows[1].GroupTools != 1 || rows[3].GroupThoughts != 1 || rows[3].GroupTools != 1 {
			t.Fatalf("counts were merged across visible boundary: %+v", rows)
		}
		*chat.detailsOpen(rows[1].GroupKey) = true
		if *chat.detailsOpen(rows[3].GroupKey) {
			t.Fatal("opening one run opened the run beyond the error")
		}
	}
}

func TestTurnDetailsKeepsAssistantImageBoundary(t *testing.T) {
	for _, thought := range []string{"", "image thought"} {
		chat := &Chat{Messages: []*Message{
			{ID: 1, Role: RoleUser, Text: "question", Done: true},
			{ID: 2, Role: RoleTool, Title: "read a.go", Done: true},
			{ID: 3, Role: RoleAssistant, Text: " ", Thought: thought, Done: true,
				Attachments: []Attachment{{Name: "not decoded yet"}}},
			{ID: 4, Role: RoleTool, Title: "read b.go", Done: true},
		}}
		rows := conversationRows(chat)
		if got := rowRoles(rows); got != "user,details,assistant,details" {
			t.Fatalf("image rows = %s, image was hidden or ceased to be a boundary", got)
		}
		if rows[1].GroupTools != 1 || rows[3].GroupTools != 1 {
			t.Fatalf("tools across image boundary were merged: %+v", rows)
		}
	}
}

func TestTurnDetailsWhitespaceI18n(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app, tt, _ := newLanguageApp(t, "", []string{language})
			app.setLanguage(language)
			chat := app.activeChat()
			chat.Messages = []*Message{
				{ID: app.nextID(), Role: RoleUser, Text: "question", Done: true},
				{ID: app.nextID(), Role: RoleAssistant, Thought: "first", Text: " ", Done: true},
				{ID: app.nextID(), Role: RoleTool, Title: "read a.go", Done: true},
				{ID: app.nextID(), Role: RoleAssistant, Thought: "second", Text: "\n", Done: true},
			}
			tt.Frame()
			label := detailsLabel(2, 1, 0)
			want := "2 thoughts · 1 tool call"
			if language == i18n.Chinese {
				want = "2 段思考 · 1 个工具调用"
			}
			_, hasThinking := tt.Find(T("Thinking"))
			if label != want || !tt.HasText(want) || hasThinking {
				t.Fatalf("folded %s counts missing or thinking leaked; texts: %q", language, tt.Texts())
			}
			if err := tt.Click(Tf("Toggle turn details: %s", label)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			_, hasThinking = tt.Find(T("Thinking"))
			if !hasThinking || !tt.HasText("read a.go") {
				t.Fatalf("%s details did not expand; texts: %q", language, tt.Texts())
			}
			chat.Messages = []*Message{
				{ID: app.nextID(), Role: RoleUser, Text: "question", Done: true},
				{ID: app.nextID(), Role: RoleAssistant, Text: "\n "},
			}
			tt.Frame()
			if _, ok := tt.Find(T("Waiting for the agent…")); !ok {
				t.Fatalf("%s whitespace prefix lost the waiting indicator; texts: %q", language, tt.Texts())
			}
		})
	}
}

func TestTurnDetailsRendersAssistantImageWithoutText(t *testing.T) {
	app, tt, _ := newLanguageApp(t, "", []string{i18n.English})
	bitmap := mui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 120, 80)))
	t.Cleanup(bitmap.ReleasePixels)
	chat := app.activeChat()
	chat.Messages = []*Message{
		{ID: app.nextID(), Role: RoleUser, Text: "question", Done: true},
		{ID: app.nextID(), Role: RoleAssistant, Text: " ", Done: true,
			Attachments: []Attachment{{Name: "image", Bitmap: bitmap}}},
	}
	tt.Frame()
	if _, ok := tt.Find(T("View message image")); !ok {
		t.Fatalf("image-only assistant did not render; texts: %q", tt.Texts())
	}
	if tt.HasText(T("Waiting for the agent…")) {
		t.Fatal("image-only answer shows the waiting placeholder")
	}
}

func TestNoticeKeepsAssistantImage(t *testing.T) {
	app, chat, _, reply := liveChunkApp(t)
	reply.Attachments = []Attachment{{Name: "image"}}
	app.addNotice(chat, "Retrying", &session.Notice{Kind: "auto_retry", Level: "warning"})
	if !messageInChat(chat, reply) || !reply.Done {
		t.Fatal("notice removed the image-only assistant")
	}
}
