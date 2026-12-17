package ui

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
	"github.com/reed/acp-gui/internal/settings"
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

func TestAutoApproveOption(t *testing.T) {
	agyOn := &Chat{Agent: agent.LaunchSpec{ID: agent.AgyID}, AutoApprove: true}
	agyOff := &Chat{Agent: agent.LaunchSpec{ID: agent.AgyID}, AutoApprove: false}
	openCodeOn := &Chat{Agent: agent.LaunchSpec{ID: agent.OpenCodeID}, AutoApprove: true}
	openCodeOff := &Chat{Agent: agent.LaunchSpec{ID: agent.OpenCodeID}, AutoApprove: false}
	commandCodeOn := &Chat{Agent: agent.LaunchSpec{ID: agent.CommandCodeID}, AutoApprove: true}
	commandCodeOff := &Chat{Agent: agent.LaunchSpec{ID: agent.CommandCodeID}, AutoApprove: false}
	piOn := &Chat{Agent: agent.LaunchSpec{ID: agent.PiID}, AutoApprove: true}

	t.Run("prefers allow_once over allow_always", func(t *testing.T) {
		req := session.PermissionRequest{
			Options: []acp.PermissionOption{
				{OptionID: "always", Name: "Always allow", Kind: "allow_always"},
				{OptionID: "once", Name: "Allow once", Kind: "allow_once"},
				{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
			},
		}
		for _, chat := range []*Chat{agyOn, openCodeOn, commandCodeOn} {
			if got, ok := autoApproveOption(chat, req); !ok || got != "once" {
				t.Fatalf("%s autoApproveOption = (%q, %v), want (once, true)", chat.Agent.ID, got, ok)
			}
		}
	})

	t.Run("falls back to allow_always when allow_once is absent", func(t *testing.T) {
		req := session.PermissionRequest{
			Options: []acp.PermissionOption{
				{OptionID: "always", Name: "Always allow", Kind: "allow_always"},
				{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
			},
		}
		if got, ok := autoApproveOption(agyOn, req); !ok || got != "always" {
			t.Fatalf("autoApproveOption = (%q, %v), want (always, true)", got, ok)
		}
	})

	t.Run("skips when no allow option exists", func(t *testing.T) {
		req := session.PermissionRequest{
			Options: []acp.PermissionOption{
				{OptionID: "reject", Name: "Reject", Kind: "reject_once"},
			},
		}
		if got, ok := autoApproveOption(agyOn, req); ok || got != "" {
			t.Fatalf("autoApproveOption = (%q, %v), want empty/false", got, ok)
		}
	})

	t.Run("never auto-approves ask_user_question", func(t *testing.T) {
		req := session.PermissionRequest{
			ToolCall: session.ToolCall{
				Kind:     "other",
				RawInput: json.RawMessage(`{"question":"Proceed?","options":["Yes","No"]}`),
			},
			Options: []acp.PermissionOption{
				{OptionID: "option_0", Name: "Yes", Kind: "allow_once"},
				{OptionID: "option_1", Name: "No", Kind: "allow_once"},
			},
		}
		if got, ok := autoApproveOption(agyOn, req); ok || got != "" {
			t.Fatalf("autoApproveOption approved a question: (%q, %v)", got, ok)
		}
	})

	t.Run("disabled or unsupported chats never auto-approve", func(t *testing.T) {
		req := session.PermissionRequest{
			Options: []acp.PermissionOption{
				{OptionID: "once", Name: "Allow once", Kind: "allow_once"},
			},
		}
		for _, chat := range []*Chat{agyOff, openCodeOff, commandCodeOff} {
			if got, ok := autoApproveOption(chat, req); ok || got != "" {
				t.Fatalf("disabled %s auto-approved: (%q, %v)", chat.Agent.ID, got, ok)
			}
		}
		if got, ok := autoApproveOption(piOn, req); ok || got != "" {
			t.Fatalf("unsupported agent auto-approved: (%q, %v)", got, ok)
		}
	})
}

func TestAutoApproveChipForSupportedAgents(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   t.TempDir(),
		Agents: []agent.LaunchSpec{
			{ID: agent.PiID, Name: "pi"},
			{ID: agent.CommandCodeID, Name: "Command Code"},
			{ID: agent.CodexID, Name: "Codex"},
			{ID: agent.AgyID, Name: "Antigravity"},
			{ID: agent.OpenCodeID, Name: "OpenCode"},
		},
	})
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})

	// Starts on pi: the switch must not be shown.
	tt.Frame()
	if tt.HasText("Auto-approve") {
		t.Fatalf("auto-approve switch shown for pi; texts: %q", tt.Texts())
	}

	// Codex still hides it.
	current(app).Agent = app.Agents[2]
	tt.Frame()
	if tt.HasText("Auto-approve") {
		t.Fatalf("auto-approve switch shown for %s; texts: %q", app.Agents[2].ID, tt.Texts())
	}

	// Command Code shows it too, with its own remembered value.
	commandCodeChat := current(app)
	commandCodeChat.Agent = app.Agents[1]
	tt.Frame()
	if _, ok := tt.Find("Auto-approve permissions: Off"); !ok {
		t.Fatalf("auto-approve switch missing for command-code; texts: %q", tt.Texts())
	}
	if err := tt.Click("Auto-approve permissions: Off"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !commandCodeChat.AutoApprove || !app.lastSelections[agent.CommandCodeID].AutoApprove {
		t.Fatal("command-code auto-approve was not enabled or remembered")
	}

	// Antigravity shows it, off by default, aligned with composerControlHeight.
	chat := current(app)
	chat.Agent = app.Agents[3]
	chat.AutoApprove = false
	tt.Frame()
	chip, ok := tt.Find("Auto-approve permissions: Off")
	if !ok {
		t.Fatalf("auto-approve switch missing for agy; texts: %q", tt.Texts())
	}
	if chip.H != composerControlHeight {
		t.Errorf("auto-approve chip height = %v, want %v", chip.H, composerControlHeight)
	}

	// Clicking turns it on for agy only.
	if err := tt.Click("Auto-approve permissions: Off"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !current(app).AutoApprove {
		t.Fatal("clicking switch did not enable AutoApprove")
	}
	if !app.lastSelections[agent.AgyID].AutoApprove {
		t.Fatal("agy auto-approve was not remembered")
	}

	// OpenCode shows the switch too, with its own remembered value.
	chat = current(app)
	chat.Agent = app.Agents[4]
	chat.AutoApprove = false
	tt.Frame()
	if _, ok := tt.Find("Auto-approve permissions: Off"); !ok {
		t.Fatalf("auto-approve switch missing for opencode; texts: %q", tt.Texts())
	}
	if err := tt.Click("Auto-approve permissions: Off"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !chat.AutoApprove || !app.lastSelections[agent.OpenCodeID].AutoApprove {
		t.Fatal("opencode auto-approve was not enabled or remembered")
	}
	if !app.lastSelections[agent.AgyID].AutoApprove {
		t.Fatal("enabling opencode auto-approve cleared the agy selection")
	}
	if !app.lastSelections[agent.CommandCodeID].AutoApprove {
		t.Fatal("enabling opencode auto-approve cleared the command-code selection")
	}

	// Chinese UI shows localized label.
	i18n.Set(i18n.Chinese)
	tt.Frame()
	if !tt.HasText("自动确认") {
		t.Fatalf("Chinese auto-approve label missing; texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("自动确认权限：开"); !ok {
		t.Fatalf("Chinese auto-approve accessible label missing; texts: %q", tt.Texts())
	}
}

func TestAutoApproveSettlesPermissionWithoutDialog(t *testing.T) {
	for _, spec := range []agent.LaunchSpec{
		{ID: agent.AgyID, Name: "Antigravity"},
		{ID: agent.CommandCodeID, Name: "Command Code"},
	} {
		spec := spec
		t.Run(spec.ID, func(t *testing.T) {
			app, tt := newFakeApp(t)
			notes := recordNotifications(app)
			app.Agents[0].ID = spec.ID
			app.Agents[0].Name = spec.Name
			chat := current(app)
			chat.Agent = app.Agents[0]
			tt.Frame()

			// Enable auto-approve through the composer switch.
			if err := tt.Click("Auto-approve permissions: Off"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !chat.AutoApprove {
				t.Fatal("AutoApprove not enabled")
			}

			// Trigger a permission request: it must settle automatically with allow_once.
			chat.Input = "/permission"
			tt.Frame()
			if err := tt.Click("Send"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, app, tt, func() bool {
				return !chat.Streaming && lastAssistantHas(app, "permission granted")
			})
			if app.Permission != nil || app.PermissionOpen {
				t.Fatalf("permission dialog stayed open: %+v", app.Permission)
			}
			if chat.Attention {
				t.Error("auto-approved permission set attention flag")
			}
			for _, note := range *notes {
				if note.Kind == notificationPermission {
					t.Errorf("auto-approved permission sent a permission notification: %+v", note)
				}
			}

			// Turn auto-approve back off: the next permission request opens the dialog again.
			if err := tt.Click("Auto-approve permissions: On"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			chat.Input = "/permission"
			tt.Frame()
			if err := tt.Click("Send"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, app, tt, func() bool { return app.Permission != nil && app.PermissionOpen })
			tt.Frame()
			if err := tt.Click("Allow once"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, app, tt, func() bool {
				return !chat.Streaming && app.Permission == nil
			})
		})
	}
}

func TestAgyAutoApproveSettlesQueuedPermissionWhenEnabled(t *testing.T) {
	app, tt := newFakeApp(t)
	app.Agents[0].ID = agent.AgyID
	app.Agents[0].Name = "Antigravity"
	chat := current(app)
	chat.Agent = app.Agents[0]
	p := &permissionPrompt{
		Chat: chat,
		Request: session.PermissionRequest{
			ToolCall: session.ToolCall{Title: "run_command", Kind: "execute", Status: "pending"},
			Options: []acp.PermissionOption{
				{OptionID: "allow-once", Name: "Allow once", Kind: "allow_once"},
				{OptionID: "reject-once", Name: "Reject", Kind: "reject_once"},
			},
		},
		result: make(chan acp.RequestPermissionResult, 1),
	}
	app.enqueuePermission(p)
	tt.Frame()
	if app.Permission != p || !chat.Attention {
		t.Fatalf("expected queued permission before enabling auto-approve; permission=%v attention=%v", app.Permission, chat.Attention)
	}

	app.setAutoApprove(chat, true)
	tt.Frame()
	select {
	case res := <-p.result:
		if res.Outcome.Outcome != "selected" || res.Outcome.OptionID != "allow-once" {
			t.Fatalf("result = %+v, want selected allow-once", res)
		}
	default:
		t.Fatal("queued permission was not settled when auto-approve turned on")
	}
	if app.Permission != nil || app.PermissionOpen || chat.Attention {
		t.Fatalf("permission state not cleared: permission=%v open=%v attention=%v", app.Permission, app.PermissionOpen, chat.Attention)
	}
}

func TestAutoApprovePersistsAcrossRestart(t *testing.T) {
	for _, spec := range []agent.LaunchSpec{
		{ID: agent.AgyID, Name: "Antigravity"},
		{ID: agent.OpenCodeID, Name: "OpenCode"},
		{ID: agent.CommandCodeID, Name: "Command Code"},
	} {
		spec := spec
		t.Run(spec.ID, func(t *testing.T) {
			dataDir := t.TempDir()
			workspace := t.TempDir()
			newApp := func() (*App, *mui.Tester) {
				app := New(Options{
					Version:   "test",
					Workspace: workspace,
					DataDir:   dataDir,
					Agents:    []agent.LaunchSpec{spec},
				})
				tt := mui.NewTester(app.View, 1060, 760)
				t.Cleanup(func() {
					app.Shutdown()
					app.Flush()
				})
				return app, tt
			}

			_, tt := newApp()
			tt.Frame()
			if err := tt.Click("Auto-approve permissions: Off"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()

			file, err := settings.Open(filepath.Join(dataDir, "settings.json")).Load()
			if err != nil {
				t.Fatalf("Load settings: %v", err)
			}
			if !file.LastSelections[spec.ID].AutoApprove {
				t.Fatalf("settings.json did not persist %s autoApprove: %+v", spec.ID, file.LastSelections)
			}

			restarted, tt2 := newApp()
			tt2.Frame()
			if !current(restarted).AutoApprove {
				t.Fatalf("restarted %s chat did not restore AutoApprove", spec.ID)
			}
			if _, ok := tt2.Find("Auto-approve permissions: On"); !ok {
				t.Fatalf("restarted composer switch is not On; texts: %q", tt2.Texts())
			}

			// Turning it off forgets the selection cleanly.
			if err := tt2.Click("Auto-approve permissions: On"); err != nil {
				t.Fatal(err)
			}
			tt2.Frame()
			file, err = settings.Open(filepath.Join(dataDir, "settings.json")).Load()
			if err != nil {
				t.Fatalf("Load settings after turning off: %v", err)
			}
			if file.LastSelections[spec.ID].AutoApprove {
				t.Fatalf("settings.json kept autoApprove after turning off: %+v", file.LastSelections)
			}
		})
	}
}
