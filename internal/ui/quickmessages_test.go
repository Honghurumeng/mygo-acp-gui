package ui

import (
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"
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

func hasQuickMessage(messages []settings.QuickMessage, title, text string) bool {
	for _, message := range messages {
		if message.Title == title && strings.TrimSpace(message.Text) == text {
			return true
		}
	}
	return false
}
