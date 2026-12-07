package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
)

const emptyReplyWarning = "The agent ended the turn without any output. Please retry or check the model and provider settings."

func TestEmptyReplyWarnsOnlyForAnEmptySuccessfulTurn(t *testing.T) {
	for _, tc := range []struct {
		name       string
		messages   []*Message
		stop       string
		err        error
		cancelling bool
		liveChild  bool
		want       bool
	}{
		{name: "empty end_turn", stop: "end_turn", want: true},
		{name: "missing stop reason", want: true},
		{name: "whitespace", stop: "end_turn", messages: []*Message{{Role: RoleAssistant, Text: " \n\t", Thought: " "}}, want: true},
		{name: "retry notice only", stop: "end_turn", messages: []*Message{{Role: RoleSystem, Text: "Retrying", NoticeKind: "auto_retry", NoticeLevel: "info"}}, want: true},
		{name: "reply", stop: "end_turn", messages: []*Message{{Role: RoleAssistant, Text: "hello"}}},
		{name: "thinking only", stop: "end_turn", messages: []*Message{{Role: RoleAssistant, Thought: "thinking"}}},
		{name: "image only", stop: "end_turn", messages: []*Message{{Role: RoleAssistant, Attachments: []Attachment{{MimeType: "image/png"}}}}},
		{name: "tool only", stop: "end_turn", messages: []*Message{{Role: RoleTool, Title: "read"}}},
		{name: "child only", stop: "end_turn", messages: []*Message{{Role: RoleSubagent, Title: "worker"}}},
		{name: "live child without a card", stop: "end_turn", liveChild: true},
		{name: "cancelled", stop: "cancelled"},
		{name: "cancel requested", stop: "end_turn", cancelling: true},
		{name: "refused", stop: "refusal"},
		{name: "RPC error", stop: "end_turn", err: errors.New("provider unavailable")},
		{name: "closed", err: acp.ErrClosed},
		{name: "existing error", stop: "end_turn", messages: []*Message{{Role: RoleError, Text: "already failed"}}},
		{name: "error notice", stop: "end_turn", messages: []*Message{{Role: RoleSystem, Text: "already failed", NoticeLevel: "error"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, chat, _, _ := liveChunkApp(t)
			// Previous output must not hide an empty reply in the current turn.
			chat.Messages = append([]*Message{{Role: RoleAssistant, Text: "previous reply"}, {Role: RoleUser, Text: "request"}}, chat.Messages...)
			chat.turn.startMessage = 1
			chat.Messages = append(chat.Messages, tc.messages...)
			chat.Cancelling = tc.cancelling
			if tc.liveChild {
				chat.Subagents = map[string]*Subagent{"child": {ID: "child", Live: true, State: "running", spawnTurn: chat.turn}}
			}
			var gotErr error
			chat.onTurnEnd = func(_ *turnState, _ acp.PromptResult, err error) { gotErr = err }
			app.applyPromptResult(chat, chat.turn, acp.PromptResult{StopReason: tc.stop}, tc.err)
			warnings := 0
			for _, message := range chat.Messages {
				if message.Role == RoleError && message.Text == emptyReplyWarning {
					warnings++
				}
				if tc.want && message.Role == RoleAssistant && strings.TrimSpace(message.Text) == "" && strings.TrimSpace(message.Thought) == "" {
					t.Error("empty assistant row left beside warning")
				}
			}
			if (warnings == 1) != tc.want || warnings > 1 {
				t.Errorf("warnings = %d, want warning %v", warnings, tc.want)
			}
			if tc.want && (gotErr == nil || gotErr.Error() != emptyReplyWarning) {
				t.Errorf("task callback error = %v, want empty reply error", gotErr)
			}
			if !tc.want && !errors.Is(gotErr, tc.err) {
				t.Errorf("task callback error = %v, want original %v", gotErr, tc.err)
			}
			if chat.Streaming || chat.Cancelling {
				t.Error("turn remained busy after completion")
			}
		})
	}
}

func TestEmptyReplyWarningIsVisibleAndLocalized(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app, tt := newFakeApp(t)
			app.setLanguage(language)
			t.Cleanup(func() { i18n.Set(i18n.English) })
			connect(t, app, tt)
			chat := current(app)
			notes := recordNotifications(app)
			var turnErr error
			chat.onTurnEnd = func(_ *turnState, _ acp.PromptResult, err error) { turnErr = err }
			chat.Input = "/empty"
			if !app.sendChat(chat) {
				t.Fatal("empty-response test prompt not sent")
			}
			waitFor(t, app, tt, func() bool { return !chat.Streaming })
			tt.Frame()
			want := T(emptyReplyWarning)
			if !tt.HasText(want) {
				t.Errorf("warning not displayed; texts = %q", tt.Texts())
			}
			if turnErr == nil || turnErr.Error() != want {
				t.Errorf("localized turn error = %v, want %q", turnErr, want)
			}
			if chat.LastStop != "end_turn" {
				t.Errorf("original stop reason changed: %q", chat.LastStop)
			}
			if len(*notes) != 1 || (*notes)[0].Kind != notificationFailure || (*notes)[0].Body != want {
				t.Errorf("notifications = %+v, want localized failure", *notes)
			}
			log, err := os.ReadFile(filepath.Join(app.DataDir, "logs", "fake.log"))
			if err != nil || !strings.Contains(string(log), "ended without output") {
				t.Errorf("empty reply diagnostic missing: %s, %v", log, err)
			}
		})
	}
}

// Updates from an obsolete connection must not suppress a current empty reply.
func TestObsoleteChunkDoesNotHideEmptyReply(t *testing.T) {
	app, chat, _, _ := liveChunkApp(t)
	app.applyUpdate(chat, chunkEvent(&session.Session{}, session.UpdateMessageChunk, "", "stale reply"))
	app.applyPromptResult(chat, chat.turn, acp.PromptResult{StopReason: "end_turn"}, nil)
	if len(chat.Messages) != 1 || chat.Messages[0].Role != RoleError || chat.Messages[0].Text != emptyReplyWarning {
		t.Fatalf("messages = %+v, want only empty reply warning", chat.Messages)
	}
}
