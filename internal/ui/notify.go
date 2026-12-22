package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/feishu"
)

// desktopNotification is one notification event. Keeping it apart from
// mygo.NotificationOptions lets tests capture what the app would show
// without starting the desktop backend; the Feishu webhook reuses it, so the
// two channels always describe the same event.
type desktopNotification struct {
	ID       string
	Title    string
	Subtitle string
	Body     string
	// Prompt is the user message that started this turn. The webhook card
	// shows the request instead of the answer preview: on a phone, the one
	// line worth reading is what was asked. An empty Prompt keeps Body, which
	// is also what the desktop banner previews.
	Prompt string
	Group  string
	// Kind is what happened. The webhook uses it to color the card and to
	// apply the permission/finished switches.
	Kind notificationKind
	// Detail is the one-line context under the webhook card: agent and
	// workspace. announce fills it in from the chat.
	Detail string
}

// notificationKind is the event behind one notification.
type notificationKind int

const (
	// notificationTurn is a finished turn or a whole finished task.
	notificationTurn notificationKind = iota
	// notificationPermission is a request the agent is waiting on.
	notificationPermission
	// notificationFailure is a turn or task that failed.
	notificationFailure
	// notificationTest is the settings panel's test message.
	notificationTest
)

// canNotify reports whether an event in chat deserves a system notification:
// only when the user cannot already see it in the app, either because the
// window is closed or unfocused, or because another chat is on screen. The
// permission dialog and the sidebar's finished-turn marker cover the rest.
func (a *App) canNotify(chat *Chat) bool {
	if a == nil || !a.NotificationsEnabled || chat == nil || chat.Closed || a.closed.Load() || chat.replaying {
		return false
	}
	if chat != a.activeChat() {
		return true
	}
	win := a.window()
	return win == nil || !win.IsFocused()
}

// announce delivers n to every channel that wants it. The desktop
// notification follows canNotify, so it stays quiet while the user is looking
// at the conversation; the Feishu webhook posts regardless of focus, because
// the message is meant for a phone or another machine.
func (a *App) announce(chat *Chat, n desktopNotification) {
	if n.Detail == "" {
		n.Detail = notificationDetail(chat)
	}
	if a.canNotify(chat) {
		a.notifyDesktop(n)
	}
	a.postWebhook(n)
}

// notificationDetail names the agent and workspace of a conversation for the
// webhook card's footer. The path is cut to its last element: the message
// reaches another device, which has no use for the full local path.
func notificationDetail(chat *Chat) string {
	if chat == nil {
		return ""
	}
	var parts []string
	if name := strings.TrimSpace(chat.Agent.Name); name != "" {
		parts = append(parts, name)
	}
	if workspace := strings.TrimRight(strings.TrimSpace(chat.Workspace), "/"); workspace != "" {
		if base := filepath.Base(workspace); base != "." && base != "/" {
			parts = append(parts, base)
		}
	}
	return strings.Join(parts, " · ")
}

// notifyDesktop shows n on the desktop. A nil notify func uses MyGo, which
// needs a packaged app; with no window ever created (tests) there is no app
// to notify. Delivery runs off the UI thread because Show may wait for the
// system's permission answer.
func (a *App) notifyDesktop(n desktopNotification) {
	if n.Title == "" {
		return
	}
	if a.notify != nil {
		a.notify(n)
		return
	}
	if a.updateWin == nil {
		return
	}
	go func() {
		if a.closed.Load() || !mygo.NotificationsSupported() {
			return
		}
		_ = mygo.NewNotification(mygo.NotificationOptions{
			ID:       n.ID,
			Title:    n.Title,
			Subtitle: n.Subtitle,
			Body:     n.Body,
			Group:    n.Group,
		}).Show()
	}()
}

// sendTestNotification shows a notification from the settings panel, so the
// user can check the system permission without waiting for a real event.
func (a *App) sendTestNotification() {
	if !a.NotificationsEnabled {
		a.NotificationTestNotice = T("Turn on system notifications first.")
		return
	}
	if a.notify == nil && !mygo.NotificationsSupported() {
		a.NotificationTestNotice = T("System notifications are not supported on this system.")
		return
	}
	a.NotificationTestNotice = T("Test notification sent. If no banner appears, check the system notification settings for ACP GUI.")
	a.notifyDesktop(desktopNotification{
		ID:       "acp-gui:test",
		Title:    "ACP GUI",
		Subtitle: T("Test notification"),
		Body:     T("System notifications are working."),
		Group:    "acp-gui:test",
	})
}

// webhookAddress is the address to post n to and whether the webhook wants it
// at all: a webhook that is off, an event the user switched off, and an
// address that does not validate all mean no.
func (a *App) webhookAddress(n desktopNotification) (string, bool) {
	if a == nil || !a.Webhook.Enabled {
		return "", false
	}
	if n.Kind == notificationPermission && a.Webhook.SkipPermission {
		return "", false
	}
	if n.Kind != notificationPermission && a.Webhook.SkipFinished {
		return "", false
	}
	address := strings.TrimSpace(a.Webhook.FeishuURL)
	if err := feishu.ValidateWebhook(address); err != nil {
		return "", false
	}
	return address, true
}

// postWebhook posts n as one Feishu card. Delivery runs off the UI thread and
// never blocks a turn; a failure lands in the settings panel's notice instead
// of interrupting the conversation.
func (a *App) postWebhook(n desktopNotification) {
	address, ok := a.webhookAddress(n)
	if !ok {
		return
	}
	a.deliverWebhook(address, n, nil)
}

// deliverWebhook posts n to address. An injected transport (tests) runs
// inline so a test sees the result without polling; the real one runs in a
// goroutine bounded by PostTimeout and reports through done on the UI thread.
// A nil done leaves the outcome to the panel's notice.
func (a *App) deliverWebhook(address string, n desktopNotification, done func(error)) {
	secret := strings.TrimSpace(a.Webhook.Secret)
	message := webhookMessage(n)
	send := func() error {
		if a.webhookSend != nil {
			return a.webhookSend(address, secret, message)
		}
		ctx, cancel := context.WithTimeout(a.lifeCtx, feishu.PostTimeout)
		defer cancel()
		return feishu.Send(ctx, nil, address, secret, message)
	}
	report := func(err error) {
		a.Post(func() {
			if done != nil {
				done(err)
				return
			}
			if err != nil {
				a.WebhookNotice = webhookFailure(err)
			}
		})
	}
	if a.webhookSend != nil {
		report(send())
		return
	}
	go func() {
		if a.closed.Load() {
			return
		}
		report(send())
	}()
}

// sendTestWebhook posts a test message, so the user can check the bot without
// waiting for a real event. The outcome shows under the panel's button.
func (a *App) sendTestWebhook() {
	if !a.Webhook.Enabled {
		a.WebhookNotice = T("Turn on the Feishu webhook first.")
		return
	}
	address := strings.TrimSpace(a.Webhook.FeishuURL)
	if err := feishu.ValidateWebhook(address); err != nil {
		a.WebhookNotice = "⚠ " + T("Paste the https webhook address of a Feishu custom bot first.")
		return
	}
	a.WebhookNotice = T("Sending test message…")
	a.deliverWebhook(address, desktopNotification{
		Title:    "ACP GUI",
		Subtitle: T("Test notification"),
		Body:     T("The Feishu webhook is working."),
		Kind:     notificationTest,
	}, func(err error) {
		if err != nil {
			a.WebhookNotice = webhookFailure(err)
			return
		}
		a.WebhookNotice = T("Test message sent. Check the group the bot posts in.")
	})
}

// webhookFailure is the notice under the panel's webhook controls.
func webhookFailure(err error) string {
	return "⚠ " + Tf("Feishu webhook failed: %s", singleLine(err.Error()))
}

// webhookMessage renders one notification as a Feishu card: the event in a
// colored header, the conversation below it, the body, and a footer with the
// agent, workspace and time.
func webhookMessage(n desktopNotification) feishu.Message {
	body := n.Body
	if prompt := singleLine(n.Prompt); prompt != "" {
		body = prompt
	}
	card := feishu.NoticeCard(
		singleLine(n.Title),
		singleLine(n.Subtitle),
		singleLine(body),
		webhookFooter(n),
		webhookTemplate(n.Kind),
	)
	return feishu.Message{Card: &card}
}

// webhookTemplate is the header color of one card: green for a turn that
// finished, red for a failure, orange for a permission request and blue for
// the panel's test message.
func webhookTemplate(kind notificationKind) string {
	switch kind {
	case notificationPermission:
		return "orange"
	case notificationFailure:
		return "red"
	case notificationTest:
		return "blue"
	default:
		return "green"
	}
}

// webhookFooter is the grey line under the body: who and where the event
// belongs to, and when it was sent.
func webhookFooter(n desktopNotification) string {
	parts := make([]string, 0, 2)
	if detail := singleLine(n.Detail); detail != "" {
		parts = append(parts, detail)
	}
	return strings.Join(append(parts, time.Now().Format("15:04")), " · ")
}

// notifyPermission asks for attention when a permission request arrives: the
// desktop notification only while the user cannot see the chat, the Feishu
// webhook whenever it is on. Reusing the chat's ID replaces an older desktop
// notification from the same chat instead of stacking them.
func (a *App) notifyPermission(p *permissionPrompt) {
	if p == nil {
		return
	}
	title := T("Permission needed")
	body := ""
	if p.Elicitation != nil {
		title = T("Agent question")
		if form, ok := parseElicitationQuestion(p.Elicitation); ok && len(form.Questions) > 0 {
			body = form.Questions[0].Question
		}
		if body == "" {
			body = strings.TrimSpace(p.Elicitation.Message)
		}
	} else {
		body = toolDescription(p.Request.ToolCall.RawInput)
		if body == "" {
			body = strings.TrimSpace(p.Request.ToolCall.Title)
		}
	}
	if body == "" {
		body = T("The agent wants to use a tool.")
	}
	key := notificationChatKey(p.Chat)
	a.announce(p.Chat, desktopNotification{
		ID:       "acp-gui:permission:" + key,
		Title:    title,
		Subtitle: p.Chat.name(),
		Body:     body,
		Group:    "acp-gui:" + key,
		Kind:     notificationPermission,
	})
}

// notifyTurnFinished announces a completed turn outside the app. A turn the
// user cancelled themselves is not news, so it stays silent.
func (a *App) notifyTurnFinished(chat *Chat, elapsed time.Duration, stopReason string, err error) {
	if stopReason == "cancelled" || errors.Is(err, acp.ErrClosed) {
		return
	}
	title := T("Task complete")
	kind := notificationTurn
	body := notificationSummary(chat)
	switch {
	case err != nil:
		title = T("Task failed")
		kind = notificationFailure
		body = singleLine(err.Error())
	case body == "" && elapsed > 0:
		body = Tf("Finished in %s", formatElapsed(elapsed))
	case body == "":
		body = T("The agent finished the turn.")
	}
	body = truncate(body, 240)
	// The webhook card quotes the request rather than the answer. A failed
	// turn keeps the error as its body: that is the reason for the red card.
	prompt := ""
	if err == nil {
		prompt = truncate(notificationPrompt(chat), 240)
	}
	key := notificationChatKey(chat)
	a.announce(chat, desktopNotification{
		ID:       "acp-gui:turn:" + key,
		Title:    title,
		Subtitle: chat.name(),
		Body:     body,
		Prompt:   prompt,
		Group:    "acp-gui:" + key,
		Kind:     kind,
	})
}

// notificationSummary is the end of the agent's answer, flattened to one
// line: the notification preview should say what the turn produced.
func notificationSummary(chat *Chat) string {
	if chat == nil {
		return ""
	}
	for i := len(chat.Messages) - 1; i >= 0; i-- {
		message := chat.Messages[i]
		if message == nil || message.Role != RoleAssistant || message.SubagentID != "" {
			continue
		}
		if text := strings.TrimSpace(message.Text); text != "" {
			return singleLine(text)
		}
	}
	return ""
}

// notificationPrompt is the user message that started this turn, flattened to
// one line: the webhook card says what was asked instead of repeating the tail
// of the answer. A prompt that carried images says how many.
func notificationPrompt(chat *Chat) string {
	if chat == nil {
		return ""
	}
	history := chat.userHistory()
	if len(history) == 0 {
		return ""
	}
	return jumpEntryText(history[len(history)-1].msg)
}

// notificationChatKey identifies a conversation for grouping and replacing
// notifications. The ACP session ID makes it stable while the app runs.
func notificationChatKey(chat *Chat) string {
	if chat == nil {
		return "app"
	}
	if id := strings.TrimSpace(chat.Info.SessionID); id != "" {
		return fmt.Sprintf("%s:%s", chat.Agent.ID, id)
	}
	return fmt.Sprintf("chat-%d", chat.ID)
}
