package ui

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
	"github.com/reed/acp-gui/internal/terminal"
)

func TestHeaderResumeInTerminalButton(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, tc := range []struct {
		language, label string
	}{
		{i18n.English, "Resume in terminal"},
		{i18n.Chinese, "在终端中继续"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			i18n.Set(tc.language)
			var requests []terminal.Request
			chat := &Chat{
				ID: 1, Title: "Short title",
				Agent:     agent.LaunchSpec{ID: agent.CodexID},
				Workspace: "/work/project",
				Info:      session.Info{SessionID: "thread-1"},
			}
			app := &App{
				SidebarOpen: true,
				Chats:       []*Chat{chat},
				Env: agent.Environment{
					Path:      "/usr/bin:/bin",
					NodePath:  "/opt/node/bin/node",
					CodexPath: "/opt/bin/codex",
				},
				openTerminal: func(req terminal.Request) error {
					requests = append(requests, req)
					return nil
				},
			}
			tt := mui.NewTester(func(c *mui.Context) {
				mui.Column(c).Fill().Children(func() { app.header(c) })
			}, 520, 80)
			tt.Frame()
			info, ok := tt.AccessByRole(mui.RoleButton, tc.label)
			if !ok || info.Name != tc.label {
				t.Fatalf("resume button %q: %+v, found=%v", tc.label, info, ok)
			}
			button := buttonTestRect(t, tt, tc.label)
			title := buttonTestRect(t, tt, "Short title")
			if button.W != button.H || button.W != 21 {
				t.Errorf("resume button bounds = %v, want a 21 × 21 square", button)
			}
			if button.X < title.X+title.W {
				t.Errorf("resume button %v is not after the title %v", button, title)
			}
			if err := tt.Click(tc.label); err != nil {
				t.Fatal(err)
			}
			if len(requests) != 1 {
				t.Fatalf("openTerminal calls = %d, want 1", len(requests))
			}
			req := requests[0]
			if req.Dir != "/work/project" || req.Command != "/opt/bin/codex" ||
				!reflect.DeepEqual(req.Args, []string{"resume", "thread-1"}) {
				t.Fatalf("request = %+v", req)
			}
			path := ""
			for _, env := range req.Env {
				if env.Name == "PATH" {
					path = env.Value
				}
			}
			if !strings.Contains(path, "/opt/bin") || !strings.Contains(path, "/opt/node/bin") {
				t.Errorf("PATH = %q, want the codex and node directories", path)
			}
		})
	}
}

func TestHeaderResumeButtonVisibilityAndPendingID(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.English)
	cases := []struct {
		name      string
		agentID   string
		sessionID string
		pendingID string
		want      bool
	}{
		{name: "draft has no session", agentID: agent.PiID},
		{name: "unsupported agent", agentID: "fake", sessionID: "session-1"},
		{name: "live session", agentID: agent.PiID, sessionID: "session-1", want: true},
		{name: "loading history falls back to pending id", agentID: agent.OpenCodeID, pendingID: "ses_pending", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests []terminal.Request
			chat := &Chat{
				ID: 1, Title: "Title",
				Agent:            agent.LaunchSpec{ID: tc.agentID},
				Workspace:        "/work",
				Info:             session.Info{SessionID: tc.sessionID},
				pendingSessionID: tc.pendingID,
			}
			app := &App{
				SidebarOpen: true,
				Chats:       []*Chat{chat},
				Env:         agent.Environment{PiPath: "/opt/bin/pi", OpenCodePath: "/opt/bin/opencode"},
				openTerminal: func(req terminal.Request) error {
					requests = append(requests, req)
					return nil
				},
			}
			tt := mui.NewTester(func(c *mui.Context) {
				mui.Column(c).Fill().Children(func() { app.header(c) })
			}, 480, 80)
			tt.Frame()
			label := "Resume in terminal"
			_, found := tt.AccessByRole(mui.RoleButton, label)
			if found != tc.want {
				t.Fatalf("resume button found = %v, want %v", found, tc.want)
			}
			if !tc.want {
				if err := tt.Click(label); err == nil {
					t.Fatal("hidden resume button was clickable")
				}
				if len(requests) != 0 {
					t.Fatalf("openTerminal called %d times for a hidden button", len(requests))
				}
				return
			}
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			if len(requests) != 1 {
				t.Fatalf("openTerminal calls = %d, want 1", len(requests))
			}
			wantID := tc.sessionID
			if wantID == "" {
				wantID = tc.pendingID
			}
			if !reflect.DeepEqual(requests[0].Args[len(requests[0].Args)-1], wantID) {
				t.Errorf("resume args = %v, want session id %q", requests[0].Args, wantID)
			}
		})
	}
}

func TestResumeInTerminalErrorAddsMessage(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.English)
	chat := &Chat{
		ID: 1, Title: "Title",
		Agent:     agent.LaunchSpec{ID: agent.PiID},
		Workspace: "/work",
		Info:      session.Info{SessionID: "session-1"},
	}
	app := &App{
		Chats: []*Chat{chat},
		Env:   agent.Environment{PiPath: "/opt/bin/pi"},
		openTerminal: func(terminal.Request) error {
			return errors.New("boom")
		},
	}
	app.resumeInTerminal(chat)
	if len(chat.Messages) != 1 {
		t.Fatalf("messages = %d, want 1 error row", len(chat.Messages))
	}
	message := chat.Messages[0]
	if message.Role != RoleError || !strings.Contains(message.Text, "Could not open a terminal") || !strings.Contains(message.Text, "boom") {
		t.Fatalf("error row = %+v", message)
	}
}
