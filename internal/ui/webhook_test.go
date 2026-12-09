package ui

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/feishu"
	"github.com/reed/acp-gui/internal/settings"
)

const testWebhookURL = "https://open.feishu.cn/open-apis/bot/v2/hook/00000000-1111-2222-3333-444444444444"

// webhookRecord collects the messages the app would post.
type webhookRecord struct {
	mu        sync.Mutex
	addresses []string
	secrets   []string
	messages  []feishu.Message
	err       error
}

func recordWebhooks(app *App) *webhookRecord {
	rec := &webhookRecord{}
	app.webhookSend = func(address, secret string, message feishu.Message) error {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		rec.addresses = append(rec.addresses, address)
		rec.secrets = append(rec.secrets, secret)
		rec.messages = append(rec.messages, message)
		return rec.err
	}
	return rec
}

func (r *webhookRecord) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.messages)
}

// last returns the message posted last, for assertions about one event.
func (r *webhookRecord) last(t *testing.T) (string, feishu.Card) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.messages) == 0 {
		t.Fatal("no webhook message was posted")
	}
	message := r.messages[len(r.messages)-1]
	if message.Card == nil {
		t.Fatalf("message = %+v, want a card", message)
	}
	return r.addresses[len(r.addresses)-1], *message.Card
}

func (r *webhookRecord) lastSecret() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.secrets) == 0 {
		return ""
	}
	return r.secrets[len(r.secrets)-1]
}

func enableWebhook(app *App) {
	app.Webhook = settings.Webhook{Enabled: true, FeishuURL: testWebhookURL}
}

// cardBody is the body paragraph of a card, empty when it has none.
func cardBody(card feishu.Card) string {
	for _, element := range card.Elements {
		if element.Tag == "div" && element.Text != nil {
			return element.Text.Content
		}
	}
	return ""
}

// cardFooter is the note line of a card, empty when it has none.
func cardFooter(card feishu.Card) string {
	for _, element := range card.Elements {
		if element.Tag == "note" && len(element.Elements) > 0 {
			return element.Elements[0].Content
		}
	}
	return ""
}

func TestFinishedTurnPostsToFeishuWebhook(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	connect(t, app, tt)

	current(app).Input = "hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：hello")
	})

	address, card := rec.last(t)
	if address != testWebhookURL {
		t.Errorf("address = %q", address)
	}
	if card.Header.Title.Content != "Task complete" || card.Header.Template != "green" {
		t.Errorf("header = %+v, want a green Task complete card", card.Header)
	}
	if card.Header.Subtitle.Content != current(app).name() {
		t.Errorf("subtitle = %q, want %q", card.Header.Subtitle.Content, current(app).name())
	}
	if body := cardBody(card); body != "hello" {
		t.Errorf("body = %q, want the user's message", body)
	}
	if footer := cardFooter(card); !strings.Contains(footer, "fake-agent") {
		t.Errorf("footer = %q, missing the agent", footer)
	}
}

// The card quotes the prompt on one line, while the desktop banner still
// previews the answer: on a phone the useful line is what was asked, on the
// desktop the answer is the part the user has not seen yet.
func TestWebhookCardQuotesThePrompt(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	notes := recordNotifications(app)
	enableWebhook(app)
	connect(t, app, tt)

	current(app).Input = "fix\nthe failing test"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：fix")
	})

	_, card := rec.last(t)
	if body := cardBody(card); body != "fix the failing test" {
		t.Errorf("body = %q, want the prompt on one line", body)
	}
	if len(*notes) != 1 {
		t.Fatalf("desktop notifications = %+v, want one finished turn", *notes)
	}
	if body := (*notes)[0].Body; !strings.Contains(body, "收到：fix") {
		t.Errorf("desktop body = %q, want the answer preview", body)
	}
}

// The webhook is a second channel: the desktop switch does not gate it.
func TestWebhookPostsWithoutDesktopNotifications(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	app.NotificationsEnabled = false
	connect(t, app, tt)

	current(app).Input = "hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：hello")
	})

	if rec.count() != 1 {
		t.Fatalf("webhook messages = %d, want one finished turn", rec.count())
	}
}

func TestWebhookFailureCardIsRed(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	tt.Frame()

	app.postWebhook(desktopNotification{
		Title:    "Task failed",
		Subtitle: "chat",
		Body:     "agent exited unexpectedly",
		Kind:     notificationFailure,
	})

	_, card := rec.last(t)
	if card.Header.Template != "red" || card.Header.Title.Content != "Task failed" {
		t.Errorf("header = %+v, want a red failure card", card.Header)
	}
}

func TestWebhookSignsWithTheConfiguredSecret(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	app.Webhook.Secret = " s3cret "
	tt.Frame()

	app.postWebhook(desktopNotification{Title: "Task complete", Kind: notificationTurn})
	if got := rec.lastSecret(); got != "s3cret" {
		t.Fatalf("secret = %q, want the trimmed secret", got)
	}
}

func TestWebhookPermissionEventCanBeSkipped(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	app.Webhook.SkipPermission = true
	connect(t, app, tt)

	current(app).Input = "/permission"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.Permission != nil })

	if rec.count() != 0 {
		t.Fatalf("webhook messages = %d, want none for a skipped event", rec.count())
	}
}

func TestWebhookPostsPermissionRequests(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	app.Webhook.SkipFinished = true
	connect(t, app, tt)

	current(app).Input = "/permission"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return rec.count() > 0 })

	_, card := rec.last(t)
	if card.Header.Title.Content != "Permission needed" || card.Header.Template != "orange" {
		t.Errorf("header = %+v, want an orange permission card", card.Header)
	}
	if body := cardBody(card); !strings.Contains(body, "Echo a fake tool command") {
		t.Errorf("body = %q, missing the tool description", body)
	}
}

func TestWebhookSkipsInvalidAddress(t *testing.T) {
	app, _ := newFakeApp(t)
	rec := recordWebhooks(app)
	app.Webhook = settings.Webhook{Enabled: true, FeishuURL: "https://example.com/chat/abc"}
	app.postWebhook(desktopNotification{Title: "Task complete"})
	if rec.count() != 0 {
		t.Fatalf("webhook messages = %d, want none for an invalid address", rec.count())
	}
	if address, ok := app.webhookAddress(desktopNotification{}); ok || address != "" {
		t.Errorf("webhookAddress = %q/%v, want no address", address, ok)
	}
}

func TestWebhookTestButtonReportsTheResult(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	rec := recordWebhooks(app)
	enableWebhook(app)
	app.openSettings()
	tt.Frame()
	tt.Scroll(650, 400, 0, 700)
	tt.Frame()

	if err := tt.Click("Send test message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	app.Flush()
	tt.Frame()
	if rec.count() != 1 {
		t.Fatalf("webhook messages = %d, want one test message", rec.count())
	}
	_, card := rec.last(t)
	if card.Header.Title.Content != "ACP GUI" || card.Header.Template != "blue" {
		t.Errorf("header = %+v, want a blue test card", card.Header)
	}
	if !strings.Contains(app.WebhookNotice, "Test message sent") {
		t.Errorf("notice = %q, want a success message", app.WebhookNotice)
	}

	rec.mu.Lock()
	rec.err = errors.New("code 19021: sign match fail")
	rec.mu.Unlock()
	if err := tt.Click("Send test message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	app.Flush()
	tt.Frame()
	if !strings.HasPrefix(app.WebhookNotice, "⚠") || !strings.Contains(app.WebhookNotice, "19021") {
		t.Errorf("notice = %q, want the delivery error", app.WebhookNotice)
	}
}

func TestWebhookSettingsPersist(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	app.openSettings()
	tt.Frame()
	if !tt.HasText("Feishu webhook") || !tt.HasText("Send test message") {
		t.Fatalf("webhook settings not shown; texts: %q", tt.Texts())
	}

	if err := tt.Click("Toggle Feishu webhook"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Webhook.Enabled {
		t.Fatal("switch did not turn the Feishu webhook on")
	}
	app.Webhook.FeishuURL = " " + testWebhookURL + " "
	app.Webhook.Secret = " s3cret "
	tt.Frame()
	if err := tt.Click("Toggle Feishu webhook"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Webhook.Enabled {
		t.Fatal("switch did not turn the Feishu webhook off")
	}
	if err := tt.Click("Toggle Feishu webhook"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	file := loadPersistedSettings(t, dataDir)
	if !file.Webhook.Enabled || file.Webhook.FeishuURL != testWebhookURL || file.Webhook.Secret != "s3cret" {
		t.Fatalf("persisted webhook = %+v, want the trimmed address and secret", file.Webhook)
	}

	restarted := New(Options{
		Version:   "test",
		Workspace: app.Workspace,
		DataDir:   dataDir,
		Agents:    app.Agents,
	})
	t.Cleanup(func() {
		restarted.Shutdown()
		restarted.Flush()
	})
	if !restarted.Webhook.Enabled || restarted.Webhook.FeishuURL != testWebhookURL || restarted.Webhook.Secret != "s3cret" {
		t.Fatalf("restored webhook = %+v", restarted.Webhook)
	}
}

func TestWebhookSettingsWarnAboutBadAddress(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	tt.Frame()
	app.openSettings()
	app.Webhook = settings.Webhook{Enabled: true, FeishuURL: "https://example.com/group/1"}
	tt.Frame()
	tt.Scroll(650, 400, 0, 700)
	tt.Frame()

	if !tt.HasText("That is not the webhook address of a Feishu custom bot.") {
		t.Fatalf("warning not shown; texts: %q", tt.Texts())
	}
	app.sendTestWebhook()
	tt.Frame()
	if !strings.Contains(app.WebhookNotice, "Paste the https webhook address") {
		t.Errorf("notice = %q, want the address hint", app.WebhookNotice)
	}
}

func TestWebhookEventsTogglePersists(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	app.openSettings()
	app.Webhook = settings.Webhook{Enabled: true, FeishuURL: testWebhookURL}
	tt.Frame()
	tt.Scroll(650, 400, 0, 700)
	tt.Frame()

	if err := tt.Click("Permission requests"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.Webhook.SkipPermission || app.Webhook.SkipFinished {
		t.Fatalf("skip flags = %+v, want permission only", app.Webhook)
	}
	file := loadPersistedSettings(t, dataDir)
	if !file.Webhook.SkipPermission {
		t.Fatalf("persisted webhook = %+v, want skipPermission", file.Webhook)
	}
}

// Typing the address and the secret in the panel saves them without a
// separate Save button.
func TestWebhookFieldsTypingIsSaved(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	app.openSettings()
	tt.Frame()
	tt.Scroll(650, 400, 0, 700)
	tt.Frame()

	field, ok := tt.AccessByRole(mui.RoleTextField, "Webhook address")
	if !ok {
		t.Fatalf("webhook address field not found; texts: %q", tt.Texts())
	}
	tt.ClickAt(field.Bounds.X+6, field.Bounds.Y+field.Bounds.H/2)
	tt.Frame()
	tt.Type(testWebhookURL)
	tt.Frame()
	if app.Webhook.FeishuURL != testWebhookURL {
		t.Fatalf("field = %q, want %q", app.Webhook.FeishuURL, testWebhookURL)
	}

	secret, ok := tt.AccessByRole(mui.RoleTextField, "Signature secret")
	if !ok {
		t.Fatalf("signature secret field not found; texts: %q", tt.Texts())
	}
	tt.ClickAt(secret.Bounds.X+6, secret.Bounds.Y+secret.Bounds.H/2)
	tt.Frame()
	tt.Type("s3cret")
	tt.Frame()
	if app.Webhook.Secret != "s3cret" {
		t.Fatalf("secret = %q", app.Webhook.Secret)
	}

	file := loadPersistedSettings(t, dataDir)
	if file.Webhook.FeishuURL != testWebhookURL || file.Webhook.Secret != "s3cret" {
		t.Fatalf("persisted = %+v", file.Webhook)
	}
}

func TestCancelledTurnDoesNotPostToWebhook(t *testing.T) {
	app, tt := newFakeApp(t)
	rec := recordWebhooks(app)
	enableWebhook(app)
	connect(t, app, tt)

	current(app).Input = "/slow cancel me"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return current(app).Streaming })
	if err := tt.Click("Stop"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && current(app).LastStop == "cancelled"
	})

	if rec.count() != 0 {
		t.Fatalf("webhook messages = %d, want none for a cancelled turn", rec.count())
	}
}

// The footer carries the agent, the workspace and the send time.
func TestWebhookFooterNamesTheConversation(t *testing.T) {
	footer := webhookFooter(desktopNotification{Detail: "pi · repo"})
	if !strings.HasPrefix(footer, "pi · repo · ") {
		t.Fatalf("footer = %q", footer)
	}
	if _, err := time.Parse("15:04", strings.TrimPrefix(footer, "pi · repo · ")); err != nil {
		t.Fatalf("footer time = %q: %v", footer, err)
	}
}
