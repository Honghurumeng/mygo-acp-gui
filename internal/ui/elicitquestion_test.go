package ui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

const agyTwoQuestionSchema = `{
  "type":"object",
  "properties":{
    "q1":{"type":"string","title":"Which database should we use?","oneOf":[
      {"const":"1","title":"(Recommended) PostgreSQL"},
      {"const":"2","title":"SQLite"},
      {"const":"3","title":"MySQL"}
    ]},
    "q1_other":{"type":"string","title":"Other","description":"Optional free-form answer to: Which database should we use?"},
    "q2":{"type":"array","title":"Which features do you need?","items":{"anyOf":[
      {"const":"1","title":"Auth"},
      {"const":"2","title":"Search"},
      {"const":"3","title":"Cache"}
    ]}},
    "q2_other":{"type":"string","title":"Other","description":"Optional free-form answer to: Which features do you need?"}
  }
}`

func TestParseElicitationQuestionMatchesAgySchema(t *testing.T) {
	req := &session.ElicitationRequest{
		Mode:            "form",
		Message:         "The agent has 2 questions.",
		RequestedSchema: json.RawMessage(agyTwoQuestionSchema),
	}
	form, ok := parseElicitationQuestion(req)
	if !ok {
		t.Fatal("agy ask_question schema was not recognized")
	}
	if len(form.Questions) != 2 {
		t.Fatalf("questions = %+v", form.Questions)
	}
	first, second := form.Questions[0], form.Questions[1]
	if first.ID != "q1" || first.Question != "Which database should we use?" ||
		first.Multiple || first.OtherID != "q1_other" {
		t.Errorf("first question = %+v", first)
	}
	if len(first.Options) != 3 || first.Options[1].OptionID != "2" || first.Options[1].Label != "SQLite" {
		t.Errorf("first options = %+v", first.Options)
	}
	if second.ID != "q2" || second.Question != "Which features do you need?" ||
		!second.Multiple || second.OtherID != "q2_other" {
		t.Errorf("second question = %+v", second)
	}
	if len(second.Options) != 3 || second.Options[2].OptionID != "3" || second.Options[2].Label != "Cache" {
		t.Errorf("second options = %+v", second.Options)
	}
}

func TestParseElicitationQuestionRejectsOtherForms(t *testing.T) {
	base := &session.ElicitationRequest{Mode: "form", RequestedSchema: json.RawMessage(agyTwoQuestionSchema)}
	if _, ok := parseElicitationQuestion(nil); ok {
		t.Error("nil elicitation was parsed")
	}
	url := *base
	url.Mode = "url"
	if _, ok := parseElicitationQuestion(&url); ok {
		t.Error("url elicitation was parsed as a question form")
	}
	bad := *base
	bad.RequestedSchema = json.RawMessage(`{"type":"object","properties":{"q1":{"type":"string","title":"Free text"}}}`)
	if _, ok := parseElicitationQuestion(&bad); ok {
		t.Error("schema without choices was parsed as a multiple-choice form")
	}
	onlyOther := *base
	onlyOther.RequestedSchema = json.RawMessage(`{"type":"object","properties":{"q1_other":{"type":"string","title":"Other"}}}`)
	if _, ok := parseElicitationQuestion(&onlyOther); ok {
		t.Error("schema with only an Other field was parsed")
	}
	broken := *base
	broken.RequestedSchema = json.RawMessage(`not json`)
	if _, ok := parseElicitationQuestion(&broken); ok {
		t.Error("invalid schema JSON was parsed")
	}
}

func openFakeElicitation(t *testing.T, prompt string) (*App, *mui.Tester, *Chat) {
	t.Helper()
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)
	chat.Input = prompt
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.Permission != nil && app.PermissionOpen })
	tt.Frame()
	return app, tt, chat
}

func askQuestionToolMessage(chat *Chat) *Message {
	for i := len(chat.Messages) - 1; i >= 0; i-- {
		message := chat.Messages[i]
		if message != nil && message.Role == RoleTool && len(message.ToolQuestions) > 0 {
			return message
		}
	}
	return nil
}

func TestElicitationPanelAnswersSelectedOption(t *testing.T) {
	app, tt, chat := openFakeElicitation(t, "/agy-question")
	for _, want := range []string{
		"Agent question",
		"Which database should we use?",
		"(Recommended) PostgreSQL",
		"SQLite",
		"MySQL",
		"Send answer",
		"Skip",
	} {
		if !tt.HasText(want) {
			t.Errorf("question panel is missing %q; texts: %q", want, tt.Texts())
		}
	}
	if tt.HasText("Permission required") || strings.Contains(strings.Join(tt.Texts(), "\n"), `"questions"`) {
		t.Errorf("question still shows the permission dialog or transport JSON; texts: %q", tt.Texts())
	}
	if info, ok := tt.AccessByRole(mui.RoleButton, "Send answer"); !ok || !info.Disabled {
		t.Fatalf("Send answer before choosing = %+v, found=%v; want disabled", info, ok)
	}
	if err := tt.Click("SQLite"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if info, ok := tt.AccessByRole(mui.RoleRadio, "SQLite"); !ok || !info.Checked {
		t.Fatalf("SQLite radio = %+v, found=%v; want checked", info, ok)
	}
	if info, ok := tt.AccessByRole(mui.RoleButton, "Send answer"); !ok || info.Disabled {
		t.Fatalf("Send answer after choosing = %+v, found=%v; want enabled", info, ok)
	}
	if err := tt.Click("Send answer"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission == nil && !chat.Streaming && lastAssistantHas(app, "answer: A1: SQLite")
	})
}

func TestElicitationPanelCustomAnswerAndFocus(t *testing.T) {
	app, tt, chat := openFakeElicitation(t, "/agy-question")
	label := "Other: Which database should we use?"
	field, ok := tt.AccessByRole(mui.RoleTextField, label)
	if !ok || field.Bounds.H < 16 {
		t.Fatalf("Other input = %+v, found=%v; texts: %q", field, ok, tt.Texts())
	}
	tt.ClickAt(field.Bounds.X+8, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	if !tt.Focused(label) {
		t.Fatalf("Other input did not take focus; texts: %q", tt.Texts())
	}
	tt.Type("Custom DB")
	tt.Frame()
	if !tt.Focused(label) {
		t.Fatal("typing in Other returned focus to the composer")
	}
	if err := tt.Click("Send answer"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission == nil && !chat.Streaming && lastAssistantHas(app, "answer: A1: Custom DB")
	})
	toolMessage := askQuestionToolMessage(chat)
	if toolMessage == nil || toolMessage.ToolQuestionAnswer == nil || toolMessage.ToolQuestionAnswer.Skipped {
		t.Fatalf("ask_question tool message has no custom answer: %+v", toolMessage)
	}
	if len(toolMessage.ToolQuestions) != 1 || toolMessage.ToolQuestions[0].Question != "Which database should we use?" {
		t.Fatalf("tool questions = %+v", toolMessage.ToolQuestions)
	}
	replies := toolMessage.ToolQuestionAnswer.Replies
	if len(replies) != 1 || len(replies[0].Selected) != 0 || replies[0].Other != "Custom DB" {
		t.Fatalf("tool replies = %+v, want Other Custom DB", replies)
	}
	index := app.archiveIndex(chat.Agent.ID, chat.Info.SessionID)
	if index < 0 || len(app.Archived[index].AskQuestions) != 1 {
		t.Fatalf("archived ask questions = %+v (index %d)", app.Archived, index)
	}
	record := app.Archived[index].AskQuestions[0]
	if record.ToolCallID != toolMessage.ToolCallID || record.Skipped || len(record.Answers) != 1 ||
		record.Answers[0].Other != "Custom DB" {
		t.Errorf("archived answer = %+v", record)
	}
}

func TestElicitationPanelMultiSelectAndMultipleQuestions(t *testing.T) {
	app, tt, chat := openFakeElicitation(t, "/agy-question-multi")
	for _, want := range []string{
		"2 questions",
		"1. Which database should we use?",
		"2. Which features do you need?",
		"Select all that apply.",
	} {
		if !tt.HasText(want) {
			t.Errorf("question panel is missing %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("MySQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	firstLabel := "Other: Which database should we use?"
	field, ok := tt.AccessByRole(mui.RoleTextField, firstLabel)
	if !ok {
		t.Fatal("first Other input not found")
	}
	tt.ClickAt(field.Bounds.X+8, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	tt.Type("Custom override")
	tt.Frame()
	if info, ok := tt.AccessByRole(mui.RoleRadio, "MySQL"); !ok || info.Checked {
		t.Fatalf("typing into single-select Other did not clear MySQL: %+v", info)
	}
	for _, choice := range []string{"Auth", "Cache"} {
		if err := tt.Click(choice); err != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	for _, choice := range []string{"Auth", "Cache"} {
		if info, ok := tt.AccessByRole(mui.RoleCheckBox, choice); !ok || !info.Checked {
			t.Fatalf("%s checkbox = %+v, found=%v; want checked", choice, info, ok)
		}
	}
	secondLabel := "Other: Which features do you need?"
	field, ok = tt.AccessByRole(mui.RoleTextField, secondLabel)
	if !ok {
		t.Fatal("second Other input not found")
	}
	tt.ClickAt(field.Bounds.X+8, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	tt.Type("Extra")
	tt.Frame()
	if err := tt.Click("Send answer"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission == nil && !chat.Streaming &&
			lastAssistantHas(app, "answer: A1: Custom override | A2: Auth, Cache, Extra")
	})
	toolMessage := askQuestionToolMessage(chat)
	if toolMessage == nil || toolMessage.ToolQuestionAnswer == nil {
		t.Fatalf("ask_question tool message has no answer: %+v", toolMessage)
	}
	replies := toolMessage.ToolQuestionAnswer.Replies
	if len(replies) != 2 || replies[0].Other != "Custom override" || len(replies[0].Selected) != 0 ||
		!slices.Equal(replies[1].Selected, []string{"Auth", "Cache"}) || replies[1].Other != "Extra" {
		t.Fatalf("tool replies = %+v", replies)
	}
	index := app.archiveIndex(chat.Agent.ID, chat.Info.SessionID)
	if index < 0 || len(app.Archived[index].AskQuestions) != 1 {
		t.Fatalf("archived ask questions missing: %+v", app.Archived)
	}
	record := app.Archived[index].AskQuestions[0]
	if len(record.Answers) != 2 || record.Answers[0].Other != "Custom override" ||
		!slices.Equal(record.Answers[1].Selected, []string{"Auth", "Cache"}) || record.Answers[1].Other != "Extra" {
		t.Errorf("archived answers = %+v", record.Answers)
	}
}

func TestElicitationPanelSkip(t *testing.T) {
	app, tt, chat := openFakeElicitation(t, "/agy-question")
	if err := tt.Click("Skip"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission == nil && !chat.Streaming && lastAssistantHas(app, "Question skipped")
	})
	toolMessage := askQuestionToolMessage(chat)
	if toolMessage == nil || toolMessage.ToolQuestionAnswer == nil || !toolMessage.ToolQuestionAnswer.Skipped {
		t.Fatalf("ask_question tool message is not marked skipped: %+v", toolMessage)
	}
	index := app.archiveIndex(chat.Agent.ID, chat.Info.SessionID)
	if index < 0 || len(app.Archived[index].AskQuestions) != 1 || !app.Archived[index].AskQuestions[0].Skipped {
		t.Errorf("skipped answer not archived: %+v", app.Archived)
	}
}

func TestElicitationPanelNeverAutoApproved(t *testing.T) {
	app, tt := newFakeApp(t)
	app.Agents[0].ID = agent.AgyID
	app.Agents[0].Name = "Antigravity"
	chat := current(app)
	chat.Agent = app.Agents[0]
	connect(t, app, tt)
	app.setAutoApprove(chat, true)
	if !chat.AutoApprove {
		t.Fatal("auto-approve did not turn on")
	}
	tt.Frame()
	chat.Input = "/agy-question"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.Permission != nil && app.PermissionOpen })
	tt.Frame()
	if app.Permission.Elicitation == nil {
		t.Fatal("permission prompt is not an elicitation")
	}
	field, ok := tt.AccessByRole(mui.RoleTextField, "Other: Which database should we use?")
	if !ok {
		t.Fatal("Other input not found with auto-approve enabled")
	}
	tt.ClickAt(field.Bounds.X+8, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	tt.Type("Custom DB")
	tt.Frame()
	if err := tt.Click("Send answer"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return app.Permission == nil && !chat.Streaming && lastAssistantHas(app, "answer: A1: Custom DB")
	})
}

func TestElicitationPanelNotificationTitle(t *testing.T) {
	app, tt := newFakeApp(t)
	notes := recordNotifications(app)
	connect(t, app, tt)
	chat := current(app)
	chat.Input = "/agy-question"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.Permission != nil && app.PermissionOpen })
	tt.Frame()
	if len(*notes) == 0 {
		t.Fatal("question request sent no notification")
	}
	note := (*notes)[0]
	if note.Title != "Agent question" || note.Body != "Which database should we use?" {
		t.Errorf("notification = %+v, want Agent question with the first question", note)
	}
	if note.Kind != notificationPermission {
		t.Errorf("notification kind = %v, want permission", note.Kind)
	}
	if err := tt.Click("Skip"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.Permission == nil && !chat.Streaming })
}

func TestElicitationPanelLayout(t *testing.T) {
	const longQuestion = "Which deployment strategy should we use for the globally installed command line application?"
	const longOption = "Apply the local patch and keep the globally installed CLI synchronized with every future upgrade"
	schema := `{"type":"object","properties":{
		"q1":{"type":"string","title":` + `"` + longQuestion + `"` + `,"oneOf":[
			{"const":"1","title":"` + longOption + `"},
			{"const":"2","title":"Keep the current setup"}
		]},
		"q1_other":{"type":"string","title":"Other","description":"Optional free-form answer"}
	}}`
	chat := &Chat{}
	p := &permissionPrompt{
		Chat:         chat,
		Elicitation:  &session.ElicitationRequest{Mode: "form", RequestedSchema: json.RawMessage(schema)},
		elicitResult: make(chan acp.ElicitationResult, 1),
	}
	app := &App{Chats: []*Chat{chat}, Permission: p, PermissionOpen: true}
	tt := mui.NewTester(func(c *mui.Context) {
		mui.Column(c).Fill().Padding(16).Children(func() { app.questionPanel(c, chat) })
	}, 420, 520)
	question, ok := tt.Find(longQuestion)
	if !ok {
		t.Fatalf("question text not found; texts: %q", tt.Texts())
	}
	if question.H < 20 {
		t.Errorf("long question did not wrap: %+v", question)
	}
	option, ok := tt.Find(longOption)
	if !ok {
		t.Fatalf("long option not found; texts: %q", tt.Texts())
	}
	if option.H < 20 || option.X+option.W > 420 {
		t.Errorf("long option did not wrap inside the panel: %+v", option)
	}
	field, ok := tt.AccessByRole(mui.RoleTextField, "Other: "+longQuestion)
	if !ok || field.Bounds.X < 0 || field.Bounds.X+field.Bounds.W > 420 {
		t.Errorf("Other input is missing or overflows the panel: %+v, found=%v", field, ok)
	}
}
