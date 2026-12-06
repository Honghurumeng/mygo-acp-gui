package ui

import (
	"strings"
	"testing"
	"unicode"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/settings"
)

func TestInsertQuickMessageTextKeepsDraftAndCaret(t *testing.T) {
	cases := []struct {
		name  string
		input string
		caret int
		text  string
		want  string
		at    int
	}{
		{"middle", "hello world", 6, "quick text", "hello quick text world", 17},
		{"start", "hello", 0, "quick", "quick hello", 6},
		{"end", "hello ", 6, "world", "hello world", 11},
		{"rune offsets", "你好世界", 2, "朋友", "你好 朋友 世界", 6},
		{"caret clamped", "hi", 99, "there", "hi there", 8},
		{"empty draft", "", 0, "hello", "hello", 5},
	}
	for _, tc := range cases {
		got, at := insertQuickMessageText(tc.input, tc.caret, tc.text)
		if got != tc.want || at != tc.at {
			t.Errorf("%s: insert = %q at %d, want %q at %d", tc.name, got, at, tc.want, tc.at)
		}
	}
}

func TestQuickMessageButtonOpensListAndInsertsAtCaret(t *testing.T) {
	app, tt := newFakeApp(t)
	app.QuickMessages = []settings.QuickMessage{
		{Title: "Greeting", Text: "quick text"},
	}
	tt.Frame()

	attach, ok := tt.Find("Attach images")
	if !ok {
		t.Fatal("attach button missing")
	}
	jump, ok := tt.Find("Jump to your message")
	if !ok {
		t.Fatal("Jump button missing")
	}
	quick, ok := tt.Find("Open quick message list")
	if !ok {
		t.Fatal("quick message button missing")
	}
	if attach.X >= jump.X || jump.X >= quick.X {
		t.Errorf("composer order = attach %v, jump %v, quick %v", attach.X, jump.X, quick.X)
	}

	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tt.Type("hello world")
	tt.Frame()
	// Select "world" backwards, leaving the active caret after "hello ".
	// The pick must go there and keep the selected text.
	for i := 0; i < 5; i++ {
		tt.Key(mui.Shift, mui.KeyLeft)
	}
	tt.Frame()

	if err := tt.Click("Open quick message list"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !current(app).QuickMessagesOpen {
		t.Fatal("quick message list did not open")
	}
	if !tt.HasText("Greeting") || !tt.HasText("quick text") {
		t.Fatalf("saved message missing from the list; texts: %q", tt.Texts())
	}
	if err := tt.Click("Insert quick message: Greeting"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chat := current(app)
	if chat.QuickMessagesOpen {
		t.Error("quick message list stayed open")
	}
	if got := chat.Input; got != "hello quick text world" {
		t.Fatalf("draft = %q, want the message inserted at the caret without deleting the selection", got)
	}
	// The caret follows the inserted text, so typing continues there.
	tt.Type("!")
	tt.Frame()
	if got := chat.Input; got != "hello quick text !world" {
		t.Fatalf("draft after typing = %q", got)
	}
}

func TestQuickMessagesSettingsAddsEditsAndDeletes(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()

	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Quick messages"); err != nil {
		t.Fatalf("quick messages category: %v; texts: %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Continue") {
		t.Fatalf("built-in quick messages missing; texts: %q", tt.Texts())
	}
	// Clear the built-ins so the new row stays inside the visible settings
	// pane; the built-in list itself is covered above.
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	app.QuickMessages = []settings.QuickMessage{}
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.Click("Quick message title"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Say hi")
	if err := tt.Click("Quick message text"); err != nil {
		t.Fatal(err)
	}
	tt.Type("hi there")
	tt.Frame()
	if err := tt.Click("Add quick message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.QuickMessages) != 1 {
		t.Fatalf("quick messages = %+v", app.QuickMessages)
	}
	if !tt.HasText("Say hi") || !tt.HasText("hi there") {
		t.Fatalf("saved message not listed; texts: %q", tt.Texts())
	}
	file := loadPersistedSettings(t, dataDir)
	if !hasQuickMessage(file.QuickMessages, "Say hi", "hi there") {
		t.Fatalf("saved message was not persisted: %+v", file.QuickMessages)
	}

	// Editing rewrites the same entry instead of adding another one.
	if err := tt.Click("Edit quick message: Say hi"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Editing a saved message") {
		t.Fatalf("edit form missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("Quick message text"); err != nil {
		t.Fatal(err)
	}
	tt.Key(mui.Cmd, mui.KeyA)
	tt.Type("hello again")
	if err := tt.Click("Save quick message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !hasQuickMessage(app.QuickMessages, "Say hi", "hello again") {
		t.Fatalf("edit did not update the message: %+v", app.QuickMessages)
	}
	if len(app.QuickMessages) != 1 {
		t.Fatalf("editing appended a message: %+v", app.QuickMessages)
	}

	if err := tt.Click("Delete quick message: Say hi"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasQuickMessage(app.QuickMessages, "Say hi", "hello again") {
		t.Fatalf("delete kept the message: %+v", app.QuickMessages)
	}
	file = loadPersistedSettings(t, dataDir)
	if hasQuickMessage(file.QuickMessages, "Say hi", "hello again") {
		t.Fatalf("delete was not persisted: %+v", file.QuickMessages)
	}
}

func TestQuickMessagesSettingsRequireTitleAndText(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Quick messages"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	before := len(app.QuickMessages)
	if err := tt.Click("Add quick message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.QuickMessages) != before {
		t.Fatalf("empty form added a message: %+v", app.QuickMessages)
	}
	if !tt.HasText("Title and message are required.") {
		t.Fatalf("validation notice missing; texts: %q", tt.Texts())
	}
}

// TestBuiltInQuickMessagesAreChinese checks the built-in prompts: the saved
// text an agent receives is Chinese, while the English UI still shows the
// English titles kept in the catalog.
func TestBuiltInQuickMessagesAreChinese(t *testing.T) {
	messages := settings.DefaultQuickMessages()
	if len(messages) != 6 {
		t.Fatalf("built-in quick messages = %d, want 6", len(messages))
	}
	for _, message := range messages {
		if !hasHan(message.Text) {
			t.Errorf("%q text is not Chinese: %q", message.Title, message.Text)
		}
		if hasHan(message.Title) {
			t.Errorf("%q is a catalog key and should stay English", message.Title)
		}
	}
	t.Cleanup(func() { i18n.Set(i18n.English) })
	i18n.Set(i18n.English)
	if got := quickMessageTitle("Continue"); got != "Continue" {
		t.Errorf("English title = %q, want the key itself", got)
	}
	i18n.Set(i18n.Chinese)
	if got := quickMessageTitle("Continue"); got != "继续" {
		t.Errorf("Chinese title = %q, want 继续", got)
	}
}

// hasHan reports whether the text carries Chinese characters.
func hasHan(text string) bool {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func hasQuickMessage(messages []settings.QuickMessage, title, text string) bool {
	for _, message := range messages {
		if message.Title == title && strings.TrimSpace(message.Text) == text {
			return true
		}
	}
	return false
}

func TestQuickMessageEditorHeightClamp(t *testing.T) {
	if got := quickMessageEditorHeight(0); got != quickMessageEditorDefaultHeight {
		t.Errorf("unset height = %v, want the built-in %v", got, quickMessageEditorDefaultHeight)
	}
	if got := quickMessageEditorHeight(10); got != quickMessageEditorMinHeight {
		t.Errorf("low height = %v, want %v", got, quickMessageEditorMinHeight)
	}
	if got := quickMessageEditorHeight(5000); got != quickMessageEditorMaxHeight {
		t.Errorf("high height = %v, want %v", got, quickMessageEditorMaxHeight)
	}
	if got := quickMessageEditorHeight(120); got != 120 {
		t.Errorf("middle height = %v, want 120", got)
	}
	for _, height := range []float32{-10, 1, 20} {
		if got := normalizeQuickMessageEditorHeight(height); got != 0 {
			t.Errorf("normalizeQuickMessageEditorHeight(%v) = %v, want 0", height, got)
		}
	}
	if got := normalizeQuickMessageEditorHeight(120); got != 120 {
		t.Errorf("persisted height = %v, want 120", got)
	}
	if got := normalizeQuickMessageEditorHeight(1000); got != quickMessageEditorMaxHeight {
		t.Errorf("tall persisted height = %v, want %v", got, quickMessageEditorMaxHeight)
	}
}

// TestQuickMessageEditorDragsHeight drags the grip above the settings message
// box: the box grows with the pointer, the grip's double click restores the
// built-in height, and the height survives a restart.
func TestQuickMessageEditorDragsHeight(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Quick messages"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	box, ok := tt.Find("Quick message text")
	if !ok {
		t.Fatalf("message box missing; texts: %q", tt.Texts())
	}
	if box.H != quickMessageEditorDefaultHeight {
		t.Fatalf("message box height = %v, want the built-in %v", box.H, quickMessageEditorDefaultHeight)
	}

	gripX, gripY := box.X+box.W/2, box.Y-3
	tt.Press(gripX, gripY)
	tt.Move(gripX, gripY+10)
	tt.Frame()
	tt.Move(gripX, gripY+60)
	tt.Frame()
	tt.Release(gripX, gripY+60)
	tt.Frame()

	if app.QuickMessageEditorHeight <= quickMessageEditorDefaultHeight+30 {
		t.Fatalf("dragging the grip down left the height at %v", app.QuickMessageEditorHeight)
	}
	grown, ok := tt.Find("Quick message text")
	if !ok {
		t.Fatalf("message box missing after the drag; texts: %q", tt.Texts())
	}
	if grown.H < box.H+30 {
		t.Fatalf("message box height = %v, want at least %v", grown.H, box.H+30)
	}
	if file := loadPersistedSettings(t, dataDir); file.QuickMessageEditorHeight != app.QuickMessageEditorHeight {
		t.Fatalf("persisted height = %v, want %v", file.QuickMessageEditorHeight, app.QuickMessageEditorHeight)
	}

	// The double click on the grip restores the built-in height.
	tt.Press(gripX, grown.Y-3)
	tt.Release(gripX, grown.Y-3)
	tt.Press(gripX, grown.Y-3)
	tt.Release(gripX, grown.Y-3)
	tt.Frame()
	if app.QuickMessageEditorHeight != quickMessageEditorDefaultHeight {
		t.Fatalf("double click left the height at %v", app.QuickMessageEditorHeight)
	}

	// A restarted app restores the dragged height.
	app.QuickMessageEditorHeight = 180
	app.persistSettings()
	restarted := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   dataDir,
		Agents:    []agent.LaunchSpec{},
	})
	t.Cleanup(func() { restarted.Shutdown(); restarted.Flush() })
	if restarted.QuickMessageEditorHeight != 180 {
		t.Fatalf("restored height = %v, want 180", restarted.QuickMessageEditorHeight)
	}
}
