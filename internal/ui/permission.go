package ui

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

type permissionPrompt struct {
	Chat    *Chat
	Request session.PermissionRequest
	// Elicitation is set instead of Request when this prompt answers an ACP
	// elicitation/create (Antigravity ask_question). Both kinds share one
	// queue so background chats, attention markers and cancellation behave
	// the same.
	Elicitation  *session.ElicitationRequest
	result       chan acp.RequestPermissionResult
	elicitResult chan acp.ElicitationResult
	once         sync.Once
	// elicitAnswers holds the in-progress form values, UI thread only.
	elicitAnswers []elicitationAnswer
}

func (p *permissionPrompt) respond(result acp.RequestPermissionResult) {
	p.once.Do(func() {
		if p.result != nil {
			p.result <- result
		}
	})
}

func (p *permissionPrompt) respondElicitation(result acp.ElicitationResult) {
	p.once.Do(func() {
		if p.elicitResult != nil {
			p.elicitResult <- result
		}
	})
}

func (p *permissionPrompt) cancel() {
	p.once.Do(func() {
		if p.Elicitation != nil {
			if p.elicitResult != nil {
				p.elicitResult <- acp.CancelledElicitation()
			}
			return
		}
		if p.result != nil {
			p.result <- acp.CancelledPermission()
		}
	})
}

func (p *permissionPrompt) session() *session.Session {
	if p == nil {
		return nil
	}
	if p.Elicitation != nil {
		return p.Elicitation.Session
	}
	return p.Request.Session
}

func (p *permissionPrompt) elicitationAnswers(count int) []elicitationAnswer {
	if len(p.elicitAnswers) != count {
		p.elicitAnswers = make([]elicitationAnswer, count)
	}
	for i := range p.elicitAnswers {
		if p.elicitAnswers[i].Selected == nil {
			p.elicitAnswers[i].Selected = make(map[string]bool)
		}
	}
	return p.elicitAnswers
}

// askPermission blocks the ACP request goroutine until the user answers in
// the dialog or the session closes. Prompts from background chats are shown
// too: the chat's own process is blocked either way.
func (a *App) askPermission(chat *Chat, ctx context.Context, req session.PermissionRequest) (acp.RequestPermissionResult, error) {
	p := &permissionPrompt{
		Chat:    chat,
		Request: req,
		result:  make(chan acp.RequestPermissionResult, 1),
	}
	a.Post(func() {
		if a.closed.Load() || chat == nil || chat.Closed || chat.Session != req.Session {
			p.cancel()
			return
		}
		if req.SessionID != "" && chat.Info.SessionID != "" && req.SessionID != chat.Info.SessionID {
			// The permission request and the preceding subagent_update travel
			// on different goroutines. Materialize the child here so a fast
			// request cannot be cancelled before the announcement reaches the
			// UI thread.
			a.ensureSubagent(chat, req.SessionID, chat.Info.SessionID)
		}
		if optionID, ok := autoApproveOption(chat, req); ok {
			p.respond(acp.SelectedPermission(optionID))
			return
		}
		a.enqueuePermission(p)
	})

	select {
	case result := <-p.result:
		a.Post(func() {
			a.removePermission(p)
		})
		return result, nil
	case <-ctx.Done():
		p.cancel()
		a.Post(func() {
			a.removePermission(p)
		})
		return acp.CancelledPermission(), nil
	}
}

// askElicitation blocks an elicitation/create request until the user answers
// or skips in the composer's question panel. It shares the permission queue
// so background conversations and attention/dock/notification handling stay
// identical to permission prompts.
func (a *App) askElicitation(chat *Chat, ctx context.Context, req session.ElicitationRequest) (acp.ElicitationResult, error) {
	p := &permissionPrompt{
		Chat:         chat,
		Elicitation:  &req,
		elicitResult: make(chan acp.ElicitationResult, 1),
	}
	a.Post(func() {
		if a.closed.Load() || chat == nil || chat.Closed || chat.Session != req.Session {
			p.cancel()
			return
		}
		if req.SessionID != "" && chat.Info.SessionID != "" && req.SessionID != chat.Info.SessionID {
			a.ensureSubagent(chat, req.SessionID, chat.Info.SessionID)
		}
		a.enqueuePermission(p)
	})
	select {
	case result := <-p.elicitResult:
		a.Post(func() {
			a.removePermission(p)
		})
		return result, nil
	case <-ctx.Done():
		p.cancel()
		a.Post(func() {
			a.removePermission(p)
		})
		return acp.CancelledElicitation(), nil
	}
}

func (a *App) enqueuePermission(p *permissionPrompt) {
	if p == nil {
		return
	}
	a.permissionQueue = append(a.permissionQueue, p)
	if p.Chat != nil {
		p.Chat.Attention = true
	}
	a.showNextPermission()
	a.updateDockBadge()
	a.notifyPermission(p)
}

// removePermission takes a prompt out of the queue after its request ended,
// as when the session closes while the dialog is open.
func (a *App) removePermission(p *permissionPrompt) {
	if p == nil {
		return
	}
	a.permissionQueue = removePrompt(a.permissionQueue, p)
	if a.Permission == p {
		a.Permission = nil
		a.PermissionOpen = false
	}
	a.refreshAttention(p.Chat)
	a.showNextPermission()
}

// showNextPermission shows only a prompt owned by the active chat. Requests
// from other chats stay queued, with their sidebar marker, until the user
// selects that chat. Leaving a chat hides its dialog again without answering.
func (a *App) showNextPermission() {
	active := a.activeChat()
	if active != nil && active.Closed {
		active = nil
	}
	if a.Permission != nil {
		if a.Permission.Chat == active {
			return
		}
		// Keep the visible prompt pending; switching back reveals it again.
		a.permissionQueue = append([]*permissionPrompt{a.Permission}, a.permissionQueue...)
		a.Permission = nil
		a.PermissionOpen = false
	}
	for i := 0; i < len(a.permissionQueue); {
		p := a.permissionQueue[i]
		if p.Chat == nil || p.Chat.Closed || p.Chat.Session != p.session() {
			a.permissionQueue = append(a.permissionQueue[:i], a.permissionQueue[i+1:]...)
			p.cancel()
			a.refreshAttention(p.Chat)
			continue
		}
		if active == nil || p.Chat != active {
			i++
			continue
		}
		a.permissionQueue = append(a.permissionQueue[:i], a.permissionQueue[i+1:]...)
		a.Permission = p
		a.PermissionOpen = true
		a.refreshAttention(p.Chat)
		return
	}
	a.Permission = nil
	a.PermissionOpen = false
}

func (a *App) finishPermission(p *permissionPrompt, result acp.RequestPermissionResult) {
	if p == nil {
		return
	}
	p.respond(result)
	a.removePermission(p)
}

func (a *App) finishElicitation(p *permissionPrompt, result acp.ElicitationResult) {
	if p == nil {
		return
	}
	p.respondElicitation(result)
	a.removePermission(p)
}

func removePrompt(prompts []*permissionPrompt, target *permissionPrompt) []*permissionPrompt {
	out := prompts[:0]
	for _, p := range prompts {
		if p != target {
			out = append(out, p)
		}
	}
	return out
}

// cancelPermissionsFor settles every prompt owned by chat, for example when
// the chat is closed or starts a new conversation.
func (a *App) cancelPermissionsFor(chat *Chat) {
	if chat == nil {
		return
	}
	var pending []*permissionPrompt
	kept := a.permissionQueue[:0]
	for _, p := range a.permissionQueue {
		if p.Chat == chat {
			pending = append(pending, p)
		} else {
			kept = append(kept, p)
		}
	}
	a.permissionQueue = kept
	if a.Permission != nil && a.Permission.Chat == chat {
		pending = append(pending, a.Permission)
		a.Permission = nil
		a.PermissionOpen = false
	}
	for _, p := range pending {
		p.cancel()
	}
	a.refreshAttention(chat)
	a.showNextPermission()
}

func (a *App) refreshAttention(chat *Chat) {
	if chat == nil {
		return
	}
	defer a.updateDockBadge()
	for _, p := range a.permissionQueue {
		if p.Chat == chat {
			chat.Attention = true
			return
		}
	}
	if a.Permission != nil && a.Permission.Chat == chat {
		chat.Attention = true
		return
	}
	chat.Attention = false
}

func (a *App) permissionDialog(c *mui.Context) {
	if !a.PermissionOpen || a.Permission == nil {
		return
	}
	p := a.Permission
	if p.Elicitation != nil {
		// ACP form questions use the inline panel above the composer.
		return
	}
	req := p.Request
	if _, ok := parseAskQuestion(req); ok {
		// ask_user_question has its own inline panel above the composer.
		return
	}

	permissionModal(c, T("Permission required"), func() {
		if p.Chat != nil {
			mutedText(c, Tf("Chat: %s", p.Chat.name()), 11)
			if sub := p.Chat.subagent(req.SessionID); sub != nil {
				mutedText(c, Tf("Subagent: %s", subagentName(sub)), 11)
			}
		}
		title := req.ToolCall.Title
		description := toolDescription(req.ToolCall.RawInput)
		if description != "" {
			// The description says what the call does; the title often
			// repeats the raw command, so it stays a muted subtitle.
			mui.Text(c, description).FontSize(14)
			if toolTitleAddsInfo(title, description) {
				mutedText(c, title, 11)
			}
		} else {
			if title == "" {
				title = T("The agent wants to use a tool.")
			}
			mui.Text(c, title).FontSize(14)
		}
		if req.ToolCall.Kind != "" || req.ToolCall.Status != "" {
			mutedText(c, strings.TrimSpace(req.ToolCall.Kind+" · "+req.ToolCall.Status), 11)
		}
		if detail := compactJSON(req.ToolCall.RawInput); detail != "" {
			codeBlock(c, "json", detail, T("Input"))
		}
		mutedText(c, T("Choose what the agent may do."), 12)

		mui.Row(c).Gap(8).Wrap().Justify(mui.End).Children(func() {
			for _, option := range req.Options {
				label := option.Name
				if label == "" {
					label = option.OptionID
				}
				var button mui.Element
				switch {
				case strings.Contains(option.Kind, "allow"):
					button = primaryButton(c, label)
				case strings.Contains(option.Kind, "reject"):
					button = dangerButton(c, label)
				default:
					button = quietButton(c, label)
				}
				if button.Clicked() {
					a.finishPermission(p, acp.SelectedPermission(option.OptionID))
					return
				}
			}
			if quietButton(c, T("Cancel")).Clicked() {
				a.finishPermission(p, acp.CancelledPermission())
			}
		})
	})
}

// permissionModal shows content over a dim until one of its buttons settles
// the request. MyGo's DialogBase marks itself dismissed on a backdrop click
// or Escape; open is local to one frame here, so those presses are swallowed
// instead of rejecting the ACP request.
func permissionModal(c *mui.Context, title string, content func()) {
	t := c.Theme()
	open := true
	mui.DialogBase(c, &open, func(backdrop, panel mui.Element) {
		arrive(backdrop.Background(shade(0.4)), mui.Pose{Fade: 1})
		panel.FillWidth().MaxWidth(t.Space(110)).Padding(t.Space(5)).Radius(t.Radius*1.5).
			Background(t.Background).Shadow(0, 12, 32, 0, shade(0.24))
		arrive(panel, mui.Pose{Scale: 0.95, Fade: 1})
		mui.Column(c).FillWidth().Gap(t.Space(3)).Children(func() {
			mui.Text(c, title).Bold().FontSize(t.Rem(1.1))
			content()
		})
	})
}

// toolDescription returns the agent's short explanation of a tool call.
// Command Code puts it in rawInput.description for shell-like tools, and
// Antigravity (agy) puts it in rawInput.toolSummary.
func toolDescription(raw json.RawMessage) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ""
	}
	for _, key := range []string{"toolSummary", "description"} {
		value, ok := fields[key]
		if !ok {
			continue
		}
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			continue
		}
		if text = strings.TrimSpace(text); text != "" {
			return text
		}
	}
	return ""
}

// toolTitleAddsInfo reports whether the title still carries information once
// the description is the headline. Titles like "Agent: <description>" only
// repeat it, while "Shell: <command>" stays useful.
func toolTitleAddsInfo(title, description string) bool {
	if title == "" || title == description {
		return false
	}
	if _, detail, ok := strings.Cut(title, ": "); ok {
		detail = strings.TrimSuffix(detail, "...")
		if detail != "" && strings.HasPrefix(description, detail) {
			return false
		}
	}
	return true
}

// autoApproveSupported reports whether an agent's composer offers the
// client-side auto-approve switch. Antigravity, OpenCode and Command Code
// send permission requests over ACP and keep the switch answer purely on the
// client, so turning it off restores prompts immediately.
func autoApproveSupported(agentID string) bool {
	return agentID == agent.AgyID || agentID == agent.OpenCodeID || agentID == agent.CommandCodeID
}

// autoApproveOption returns the permission option to pick automatically when
// a supported chat has auto-approve enabled. User questions are never
// auto-approved, and allow_once wins over allow_always so turning the switch
// off restores prompts immediately instead of leaving an agent-side permanent
// allow rule.
func autoApproveOption(chat *Chat, req session.PermissionRequest) (string, bool) {
	if chat == nil || !autoApproveSupported(chat.Agent.ID) || !chat.AutoApprove {
		return "", false
	}
	if _, isQuestion := parseAskQuestion(req); isQuestion {
		return "", false
	}
	fallback := ""
	for _, option := range req.Options {
		if option.OptionID == "" {
			continue
		}
		kind := strings.ToLower(option.Kind)
		switch {
		case kind == "allow_once":
			return option.OptionID, true
		case fallback == "" && strings.Contains(kind, "allow"):
			fallback = option.OptionID
		}
	}
	if fallback != "" {
		return fallback, true
	}
	return "", false
}

// setAutoApprove updates a supported chat's auto-approve switch, remembers
// the choice for future drafts of the same agent and immediately settles any
// queued permission prompts owned by that chat.
func (a *App) setAutoApprove(chat *Chat, on bool) {
	if chat == nil || !autoApproveSupported(chat.Agent.ID) || chat.AutoApprove == on {
		return
	}
	chat.AutoApprove = on
	a.rememberSelection(chat)
	if on {
		a.autoApprovePendingPermissions(chat)
	}
}

func (a *App) autoApprovePendingPermissions(chat *Chat) {
	if chat == nil {
		return
	}
	type approval struct {
		prompt   *permissionPrompt
		optionID string
	}
	var approved []approval
	kept := a.permissionQueue[:0]
	for _, p := range a.permissionQueue {
		if p.Chat == chat && p.Elicitation == nil {
			if optionID, ok := autoApproveOption(chat, p.Request); ok {
				approved = append(approved, approval{prompt: p, optionID: optionID})
				continue
			}
		}
		kept = append(kept, p)
	}
	a.permissionQueue = kept
	if a.Permission != nil && a.Permission.Chat == chat && a.Permission.Elicitation == nil {
		if optionID, ok := autoApproveOption(chat, a.Permission.Request); ok {
			approved = append(approved, approval{prompt: a.Permission, optionID: optionID})
			a.Permission = nil
			a.PermissionOpen = false
		}
	}
	for _, item := range approved {
		item.prompt.respond(acp.SelectedPermission(item.optionID))
	}
	if len(approved) > 0 {
		a.refreshAttention(chat)
		a.showNextPermission()
	}
}
