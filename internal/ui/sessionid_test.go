package ui

import (
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
)

func TestConversationMenuCopyID(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []struct{ id, label string }{
		{i18n.English, "Copy ID"}, {i18n.Chinese, "复制 ID"},
	} {
		t.Run(language.id, func(t *testing.T) {
			i18n.Set(language.id)
			for _, tc := range []struct {
				name, agentID, sessionID, pendingID, want string
				connected, connecting                     bool
			}{
				{name: "connected full ID", agentID: "command-code", sessionID: strings.Repeat("abcdef012345", 12),
					want: "command-code:" + strings.Repeat("abcdef012345", 12), connected: true},
				{name: "sleeping", agentID: "pi", sessionID: "saved-session", want: "pi:saved-session"},
				{name: "loading history", agentID: "opencode", pendingID: "ses_pending", want: "opencode:ses_pending", connecting: true},
				{name: "prefer session ID", agentID: "codex", sessionID: "current", pendingID: "previous", want: "codex:current", connected: true},
				{name: "trim surrounding whitespace", agentID: " pi ", sessionID: " session:child\n", want: "pi:session:child"},
				{name: "draft", agentID: "pi"},
				{name: "blank session ID", agentID: "pi", sessionID: " \n "},
				{name: "missing agent", sessionID: "saved-session"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					active := &Chat{ID: 1, Title: "Active", Workspace: "/work/a",
						Agent: agent.LaunchSpec{ID: "agy"}, Info: session.Info{SessionID: "not-the-target"}}
					chat := &Chat{ID: 2, Title: "Target", Workspace: "/work/b",
						Agent: agent.LaunchSpec{ID: tc.agentID}, Info: session.Info{SessionID: tc.sessionID},
						pendingSessionID: tc.pendingID, Connected: tc.connected, Connecting: tc.connecting}
					app := &App{Chats: []*Chat{active, chat}, Workspace: active.Workspace}
					tt := mui.NewTester(func(c *mui.Context) {
						mui.Column(c).Fill().Padding(16).Children(func() { app.conversationRow(c, chat) })
					}, 360, 300)
					tt.SetClipboard("unchanged")
					if err := tt.Click(Tf("Conversation actions for %s", chat.name())); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					disabled := tc.want == ""
					info, ok := tt.AccessByRole(mui.RoleButton, language.label)
					if !ok || info.Disabled != disabled || !tt.HasText(language.label) {
						t.Fatalf("copy action: %+v, found=%v; want disabled=%v", info, ok, disabled)
					}
					if err := tt.Click(language.label); err != nil && !disabled {
						t.Fatal(err)
					}
					tt.Frame()
					want := tc.want
					if disabled {
						want = "unchanged"
					}
					if got := tt.Clipboard(); got != want {
						t.Fatalf("clipboard = %q, want %q", got, want)
					}
					if chat.MenuOpen != disabled {
						t.Fatalf("menu open = %v, want %v", chat.MenuOpen, disabled)
					}
					if app.activeChat() != active || len(app.Chats) != 2 || app.Workspace != active.Workspace {
						t.Fatal("copying a background conversation's ID changed the active conversation or workspace")
					}
				})
			}
		})
	}
}

func TestSavedSessionMenuCopyID(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []struct{ id, label string }{
		{i18n.English, "Copy ID"}, {i18n.Chinese, "复制 ID"},
	} {
		t.Run(language.id, func(t *testing.T) {
			i18n.Set(language.id)
			for _, tc := range []struct {
				name, agentID, sessionID, want string
				deleted                        bool
			}{
				{name: "saved", agentID: "opencode", sessionID: "shared-id", want: "opencode:shared-id"},
				{name: "deleted", agentID: "codex", sessionID: "deleted-session", want: "codex:deleted-session", deleted: true},
				{name: "missing agent", sessionID: "shared-id"},
				{name: "blank agent", agentID: " \t ", sessionID: "shared-id"},
				{name: "missing session ID", agentID: "pi"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					active := &Chat{ID: 1, Title: "Active", Workspace: "/work/a",
						Agent: agent.LaunchSpec{ID: "pi"}, Info: session.Info{SessionID: "shared-id"}}
					app := &App{Chats: []*Chat{active}, Workspace: active.Workspace}
					item := savedSession{
						SessionSummary: acp.SessionSummary{SessionID: tc.sessionID, Title: "Saved target", Cwd: "/work/b"},
						AgentID:        tc.agentID, Show: !tc.deleted, archived: true,
					}
					tt := mui.NewTester(func(c *mui.Context) {
						mui.Column(c).Fill().Padding(16).Children(func() { app.savedSessionRow(c, item) })
					}, 360, 300)
					tt.SetClipboard("unchanged")
					if err := tt.Click(Tf("Saved session actions for %s", savedSessionTitle(item))); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					disabled := tc.want == ""
					info, ok := tt.AccessByRole(mui.RoleButton, language.label)
					if !ok || info.Disabled != disabled || !tt.HasText(language.label) {
						t.Fatalf("copy action: %+v, found=%v; want disabled=%v", info, ok, disabled)
					}
					if err := tt.Click(language.label); err != nil && !disabled {
						t.Fatal(err)
					}
					tt.Frame()
					want := tc.want
					if disabled {
						want = "unchanged"
					}
					if got := tt.Clipboard(); got != want {
						t.Fatalf("clipboard = %q, want %q", got, want)
					}
					if (app.SavedMenuOpen != "") != disabled {
						t.Fatalf("saved menu = %q, want open=%v", app.SavedMenuOpen, disabled)
					}
					if app.activeChat() != active || len(app.Chats) != 1 || active.Connecting || len(app.Archived) != 0 || app.Workspace != active.Workspace {
						t.Fatal("copying a saved session's ID opened, restored or connected a conversation")
					}
				})
			}
		})
	}
}
