package ui

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/session"
)

// elicitationForm is an Antigravity ask_question prompt received through ACP
// elicitation/create. The agent supplies a form schema: q1/q2 are the
// questions with oneOf (single select) or array items anyOf (multi select)
// choices, and qN_other is the optional free-form answer ("Other").
type elicitationForm struct {
	Questions []elicitationQuestion
}

type elicitationQuestion struct {
	ID         string
	Question   string
	Options    []askQuestionOption
	Multiple   bool
	OtherID    string
	OtherTitle string
}

type elicitationAnswer struct {
	Selected map[string]bool
	Other    string
}

type elicitationSchema struct {
	Type       string                         `json:"type"`
	Properties map[string]elicitationProperty `json:"properties"`
}

type elicitationProperty struct {
	Type        string               `json:"type"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	OneOf       []elicitationChoice  `json:"oneOf"`
	AnyOf       []elicitationChoice  `json:"anyOf"`
	Enum        []json.RawMessage    `json:"enum"`
	Items       *elicitationProperty `json:"items"`
}

type elicitationChoice struct {
	Const json.RawMessage `json:"const"`
	Title string          `json:"title"`
}

// parseElicitationQuestion decodes the subset of ACP form elicitation that
// asks multiple-choice questions with an optional free-form companion field.
// Any other schema stays on the generic fallback panel instead of being
// answered by accident.
func parseElicitationQuestion(req *session.ElicitationRequest) (elicitationForm, bool) {
	if req == nil {
		return elicitationForm{}, false
	}
	if mode := strings.TrimSpace(req.Mode); mode != "" && mode != "form" {
		return elicitationForm{}, false
	}
	var schema elicitationSchema
	if err := json.Unmarshal(req.RequestedSchema, &schema); err != nil || len(schema.Properties) == 0 {
		return elicitationForm{}, false
	}
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		names = append(names, name)
	}
	sort.SliceStable(names, func(i, j int) bool {
		ni, iNumeric := elicitationPropertyNumber(names[i])
		nj, jNumeric := elicitationPropertyNumber(names[j])
		switch {
		case iNumeric && jNumeric:
			return ni < nj
		case iNumeric != jNumeric:
			return iNumeric
		default:
			return names[i] < names[j]
		}
	})
	var form elicitationForm
	for _, name := range names {
		if strings.HasSuffix(name, "_other") {
			continue
		}
		prop := schema.Properties[name]
		multiple := false
		choicesProp := prop
		if prop.Type == "array" {
			if prop.Items == nil {
				continue
			}
			multiple = true
			choicesProp = *prop.Items
		}
		options := elicitationOptions(choicesProp)
		if len(options) == 0 {
			continue
		}
		question := strings.TrimSpace(prop.Title)
		if question == "" {
			question = strings.TrimSpace(prop.Description)
		}
		if question == "" {
			question = name
		}
		out := elicitationQuestion{
			ID:       name,
			Question: question,
			Options:  options,
			Multiple: multiple,
		}
		otherKey := name + "_other"
		if other, ok := schema.Properties[otherKey]; ok && (other.Type == "" || other.Type == "string") {
			out.OtherID = otherKey
			out.OtherTitle = strings.TrimSpace(other.Title)
		}
		form.Questions = append(form.Questions, out)
	}
	return form, len(form.Questions) > 0
}

// elicitationPropertyNumber reads the n of q<n> so questions stay in the
// agent's emitted order; other schema names sort alphabetically after them.
func elicitationPropertyNumber(name string) (int, bool) {
	if len(name) < 2 || name[0] != 'q' {
		return 0, false
	}
	n, err := strconv.Atoi(name[1:])
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// elicitationOptions flattens oneOf, anyOf or enum choices into display rows.
// The option id is the schema const, which is what the agent expects back.
func elicitationOptions(prop elicitationProperty) []askQuestionOption {
	choices := append(append(append([]elicitationChoice{}, prop.OneOf...), prop.AnyOf...), enumChoices(prop.Enum)...)
	seen := make(map[string]bool, len(choices))
	out := make([]askQuestionOption, 0, len(choices))
	for _, choice := range choices {
		value := elicitationConstString(choice.Const)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		label := strings.TrimSpace(choice.Title)
		if label == "" {
			label = value
		}
		out = append(out, askQuestionOption{OptionID: value, Label: label})
	}
	return out
}

func enumChoices(values []json.RawMessage) []elicitationChoice {
	out := make([]elicitationChoice, 0, len(values))
	for _, value := range values {
		out = append(out, elicitationChoice{Const: value})
	}
	return out
}

func elicitationConstString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return ""
	}
	switch v := value.(type) {
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return fmt.Sprint(v)
	}
}

// elicitationPanel draws one ACP form question above the composer. Unlike the
// Command Code ask_user_question panel, these questions may be multi-select,
// come in batches, and always offer the agent's "Other" free-form field.
func (a *App) elicitationPanel(c *mui.Context, p *permissionPrompt) {
	form, ok := parseElicitationQuestion(p.Elicitation)
	if !ok {
		a.elicitationFallbackPanel(c, p)
		return
	}
	answers := p.elicitationAnswers(len(form.Questions))
	t := c.Theme()
	c.Key("question-panel")
	mui.Column(c).Padding(0, 16, 8, 16).Children(func() {
		mui.Column(c).FillWidth().Gap(8).Padding(10, 12).Radius(12).
			Background(t.Surface).Border(1, t.Border).Children(func() {
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T("Agent question")).FontSize(a.composerFont(9)).Bold().TextColor(t.Accent)
				if len(form.Questions) > 1 {
					mui.Row(c).Padding(1, 6).Radius(4).Background(t.Background).Children(func() {
						mutedText(c, Tf("%d questions", len(form.Questions)), a.composerFont(9))
					})
				}
				mui.Spacer(c)
				mutedText(c, T("Waiting for your answer…"), a.composerFont(9))
			})
			for index := range form.Questions {
				a.elicitationQuestion(c, form, index, answers)
			}
			complete := elicitationComplete(form, answers)
			mui.Row(c).Gap(8).AlignItems(mui.Center).Wrap().Children(func() {
				hint := T("Pick an option or type your own answer; skip lets the agent decide.")
				if !complete {
					hint = T("Answer every question to send, or skip.")
				}
				mutedText(c, hint, a.composerFont(9)).Grow(1)
				if quietButton(c, T("Skip")).FontSize(a.composerFont(10)).Clicked() {
					a.skipElicitationQuestion(p)
					return
				}
				send := primaryButton(c, T("Send answer")).FontSize(a.composerFont(10))
				send.Disabled(!complete)
				if send.Clicked() && complete {
					a.answerElicitationQuestion(p, form, answers)
				}
			})
		})
	})
}

func (a *App) elicitationQuestion(c *mui.Context, form elicitationForm, index int, answers []elicitationAnswer) {
	q := form.Questions[index]
	draft := &answers[index]
	if draft.Selected == nil {
		draft.Selected = make(map[string]bool)
	}
	title := q.Question
	if len(form.Questions) > 1 {
		title = fmt.Sprintf("%d. %s", index+1, title)
	}
	mui.Text(c, title).FontSize(a.composerFont(12))
	if q.Multiple {
		mutedText(c, T("Select all that apply."), a.composerFont(9))
	}
	mui.Column(c).Gap(4).Children(func() {
		for _, option := range q.Options {
			option := option
			a.elicitationOption(c, q, draft, option)
		}
	})
	if q.OtherID == "" {
		return
	}
	label := strings.TrimSpace(q.OtherTitle)
	if label == "" || strings.EqualFold(label, "Other") {
		label = T("Other")
	}
	mutedText(c, label, a.composerFont(9))
	input := mui.TextInput(c, &draft.Other).
		Label(Tf("Other: %s", q.Question)).
		Placeholder(T("Type your own answer…")).
		FontSize(a.composerFont(11))
	input.OnChange(func() {
		if !q.Multiple && strings.TrimSpace(draft.Other) != "" {
			for key := range draft.Selected {
				delete(draft.Selected, key)
			}
		}
	})
	if input.Focused() {
		a.questionInputFocused = true
	}
	if input.Submitted() && elicitationComplete(form, answers) {
		if p := a.Permission; p != nil && p.Elicitation != nil {
			a.answerElicitationQuestion(p, form, answers)
		}
	}
}

// elicitationOption is one selectable answer row. Single-select questions
// use radio semantics; multi-select questions toggle check boxes.
func (a *App) elicitationOption(c *mui.Context, q elicitationQuestion, draft *elicitationAnswer, option askQuestionOption) {
	t := c.Theme()
	selected := draft.Selected[option.OptionID]
	button := mui.ButtonBase(c).FillWidth().AlignItems(mui.Start).Padding(7, 10).Radius(8).Label(option.Label)
	if selected {
		styleButtonColors(button, accentButtonColors(t, t.Surface, buttonStateOf(button), c.Preferences().HighContrast))
	} else {
		styleQuietButton(c, button, t.Surface)
	}
	if q.Multiple {
		button.Role(mui.RoleCheckBox).Checked(selected)
	} else {
		button.Role(mui.RoleRadio).AccessSelected(selected)
	}
	button.Children(func() {
		mui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			mui.Text(c, option.Label).FontSize(a.composerFont(11)).Bold()
			if option.Description != "" {
				mui.Text(c, option.Description).FontSize(a.composerFont(9))
			}
		})
	})
	if !button.Clicked() {
		return
	}
	if q.Multiple {
		draft.Selected[option.OptionID] = !selected
		return
	}
	if selected {
		delete(draft.Selected, option.OptionID)
		return
	}
	draft.Selected = map[string]bool{option.OptionID: true}
	draft.Other = ""
}

// elicitationFallbackPanel keeps an unrecognized form answerable: it shows the
// agent's message and lets the user skip it instead of leaving the turn stuck.
func (a *App) elicitationFallbackPanel(c *mui.Context, p *permissionPrompt) {
	t := c.Theme()
	message := ""
	if p.Elicitation != nil {
		message = strings.TrimSpace(p.Elicitation.Message)
	}
	if message == "" {
		message = T("The agent is waiting for an answer.")
	}
	c.Key("question-panel")
	mui.Column(c).Padding(0, 16, 8, 16).Children(func() {
		mui.Column(c).FillWidth().Gap(8).Padding(10, 12).Radius(12).
			Background(t.Surface).Border(1, t.Border).Children(func() {
			mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T("Agent question")).FontSize(a.composerFont(9)).Bold().TextColor(t.Accent)
				mui.Spacer(c)
				mutedText(c, T("Waiting for your answer…"), a.composerFont(9))
			})
			mui.Text(c, message).FontSize(a.composerFont(12))
			mui.Row(c).Gap(8).AlignItems(mui.Center).Wrap().Children(func() {
				mutedText(c, T("This question form is not supported. Skip to let the agent continue."), a.composerFont(9)).Grow(1)
				if quietButton(c, T("Skip")).FontSize(a.composerFont(10)).Clicked() {
					a.skipElicitationQuestion(p)
				}
			})
		})
	})
}

func elicitationComplete(form elicitationForm, answers []elicitationAnswer) bool {
	if len(answers) != len(form.Questions) {
		return false
	}
	for index, q := range form.Questions {
		answer := answers[index]
		if strings.TrimSpace(answer.Other) != "" {
			continue
		}
		answered := false
		for _, option := range q.Options {
			if answer.Selected[option.OptionID] {
				answered = true
				break
			}
		}
		if !answered {
			return false
		}
	}
	return true
}

func elicitAnswer(form elicitationForm, answers []elicitationAnswer) acp.ElicitationResult {
	content := make(map[string]any, len(form.Questions))
	for index, q := range form.Questions {
		if index >= len(answers) {
			break
		}
		answer := answers[index]
		selected := make([]string, 0, len(q.Options))
		for _, option := range q.Options {
			if answer.Selected[option.OptionID] {
				selected = append(selected, option.OptionID)
			}
		}
		if q.Multiple {
			if len(selected) > 0 {
				content[q.ID] = selected
			}
		} else if len(selected) > 0 {
			content[q.ID] = selected[0]
		}
		if q.OtherID != "" {
			if other := strings.TrimSpace(answer.Other); other != "" {
				content[q.OtherID] = other
			}
		}
	}
	return acp.AcceptElicitation(content)
}

// elicitationReplies converts the form selections into the labels the user
// saw, plus any custom Other text, for the ask_question tool card and archive.
func elicitationReplies(form elicitationForm, answers []elicitationAnswer) []ToolQuestionReply {
	replies := make([]ToolQuestionReply, 0, len(form.Questions))
	for index, q := range form.Questions {
		reply := ToolQuestionReply{}
		if index < len(answers) {
			answer := answers[index]
			for _, option := range q.Options {
				if answer.Selected[option.OptionID] {
					reply.Selected = append(reply.Selected, option.Label)
				}
			}
			reply.Other = strings.TrimSpace(answer.Other)
		}
		replies = append(replies, reply)
	}
	return replies
}

// answerElicitationQuestion updates the live ask_question tool card and the
// local archive with the labels the user picked before answering the agent.
func (a *App) answerElicitationQuestion(p *permissionPrompt, form elicitationForm, answers []elicitationAnswer) {
	if p == nil {
		return
	}
	a.recordAskQuestionAnswer(p, &ToolQuestionAnswer{Replies: elicitationReplies(form, answers)})
	a.finishElicitation(p, elicitAnswer(form, answers))
}

// skipElicitationQuestion records that the user skipped the question and
// answers the agent with cancel.
func (a *App) skipElicitationQuestion(p *permissionPrompt) {
	if p == nil {
		return
	}
	a.recordAskQuestionAnswer(p, &ToolQuestionAnswer{Skipped: true})
	a.finishElicitation(p, acp.CancelledElicitation())
}

func (a *App) recordAskQuestionAnswer(p *permissionPrompt, answer *ToolQuestionAnswer) {
	if p == nil || p.Elicitation == nil || p.Chat == nil || answer == nil {
		return
	}
	toolCallID := strings.TrimSpace(p.Elicitation.ToolCallID)
	if toolCallID == "" {
		return
	}
	for i := len(p.Chat.Messages) - 1; i >= 0; i-- {
		message := p.Chat.Messages[i]
		if message != nil && message.Role == RoleTool && message.ToolCallID == toolCallID {
			message.ToolQuestionAnswer = answer
			break
		}
	}
	a.rememberAskQuestionReply(p.Chat, toolCallID, answer)
}
