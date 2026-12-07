package ui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/session"
)

func TestToolDescription(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`{"command":"ls","description":"  List files  "}`, "List files"},
		{`{"CommandLine":"wc -l AGENTS.md \u0026\u0026 go vet ./...","WaitMsBeforeAsync":10000,"toolSummary":"Check AGENTS.md length and go vet"}`, "Check AGENTS.md length and go vet"},
		{`{"CommandLine":"ls","toolSummary":"  List workspace files  "}`, "List workspace files"},
		{`{"description":"Fallback description","toolSummary":"Preferred summary"}`, "Preferred summary"},
		{`{"description":"Fallback description","toolSummary":"   "}`, "Fallback description"},
		{`{"description":42,"toolSummary":"Summary survives invalid description"}`, "Summary survives invalid description"},
		{`{"description":"Description survives invalid summary","toolSummary":42}`, "Description survives invalid summary"},
		{`{"command":"ls"}`, ""},
		{`{"description":42}`, ""},
		{`{"toolSummary":42}`, ""},
		{`null`, ""},
		{``, ""},
		{`not json`, ""},
	}
	for _, tc := range cases {
		if got := toolDescription(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("toolDescription(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestPermissionDialogUsesToolSummaryHeadline(t *testing.T) {
	app, tt := newFakeApp(t)
	notes := recordNotifications(app)
	chat := current(app)
	p := &permissionPrompt{
		Chat: chat,
		Request: session.PermissionRequest{
			ToolCall: session.ToolCall{
				Title:    "run_command: wc -l AGENTS.md && go vet ./...",
				Kind:     "execute",
				Status:   "pending",
				RawInput: json.RawMessage(`{"CommandLine":"wc -l AGENTS.md \u0026\u0026 go vet ./...","WaitMsBeforeAsync":10000,"toolSummary":"Check AGENTS.md length and go vet"}`),
			},
			Options: []acp.PermissionOption{
				{OptionID: "allow_once", Name: "Allow once", Kind: "allow_once"},
			},
		},
		result: make(chan acp.RequestPermissionResult, 1),
	}
	app.enqueuePermission(p)
	tt.Frame()

	texts := tt.Texts()
	summaryAt, titleAt, inputAt := -1, -1, -1
	for i, text := range texts {
		switch text {
		case "Check AGENTS.md length and go vet":
			summaryAt = i
		case "run_command: wc -l AGENTS.md && go vet ./...":
			titleAt = i
		case "Input":
			inputAt = i
		}
	}
	if summaryAt < 0 || titleAt < 0 || inputAt < 0 || summaryAt > titleAt || titleAt > inputAt {
		t.Fatalf("expected toolSummary headline above title and input; texts: %q", texts)
	}
	if len(*notes) != 1 || (*notes)[0].Body != "Check AGENTS.md length and go vet" {
		t.Fatalf("permission notification = %+v, want toolSummary body", *notes)
	}
}

// The tool input is a titled code block whose copy button writes it.
func TestPermissionCodeBlockCopiesInput(t *testing.T) {
	app, tt := newFakeApp(t)
	current(app).Input = "/permission"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.Permission != nil })
	tt.Frame()
	if !tt.HasText("Input") || !strings.Contains(strings.Join(tt.Texts(), "\n"), `"command"`) {
		t.Fatalf("tool input is missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); !strings.Contains(got, `"command"`) {
		t.Errorf("clipboard = %q", got)
	}
}

func TestToolTitleAddsInfo(t *testing.T) {
	cases := []struct {
		title       string
		description string
		want        bool
	}{
		{"Shell: git status", "Show the working tree", true},
		{"Agent: Explore auth", "Explore auth", false},
		{"Agent: Explore the authent...", "Explore the authentication code", false},
		{"Explore auth", "Explore auth", false},
		{"", "Explore auth", false},
	}
	for _, tc := range cases {
		if got := toolTitleAddsInfo(tc.title, tc.description); got != tc.want {
			t.Errorf("toolTitleAddsInfo(%q, %q) = %v, want %v", tc.title, tc.description, got, tc.want)
		}
	}
}
