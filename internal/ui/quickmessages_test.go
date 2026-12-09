package ui

import (
	"slices"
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
		{"middle", "hello world", 6, "quick text", "hello \n\nquick text\n\nworld", 20},
		{"start", "hello", 0, "quick", "quick\n\nhello", 7},
		{"end", "hello ", 6, "world", "hello \n\nworld\n\n", 15},
		{"rune offsets", "你好世界", 2, "朋友", "你好\n\n朋友\n\n世界", 8},
		{"caret clamped", "hi", 99, "there", "hi\n\nthere\n\n", 11},
		{"negative caret", "hi", -1, "there", "hi\n\nthere\n\n", 11},
		{"empty draft", "", 0, "hello", "hello\n\n", 7},
		{"newline before", "hello\nworld", 6, "quick", "hello\n\nquick\n\nworld", 14},
		{"blank line before", "hello\n\nworld", 7, "quick", "hello\n\nquick\n\nworld", 14},
		{"newline after", "hello\nworld", 5, "quick", "hello\n\nquick\n\nworld", 14},
		{"blank line after", "hello\n\nworld", 5, "quick", "hello\n\nquick\n\nworld", 14},
		{"between newlines", "hello\n\nworld", 6, "quick", "hello\n\nquick\n\nworld", 14},
		{"blank lines on both sides", "hello\n\n\n\nworld", 7, "quick", "hello\n\nquick\n\nworld", 14},
		{"start with newline", "\nhello", 0, "quick", "quick\n\nhello", 7},
		{"start with blank line", "\n\nhello", 0, "quick", "quick\n\nhello", 7},
		{"keep extra blank lines", "\n\n\nhello", 0, "quick", "quick\n\n\nhello", 7},
		{"whitespace blank line before", "hello\n \nworld", 8, "quick", "hello\n \nquick\n\nworld", 15},
		{"whitespace blank line after", "hello\n \nworld", 5, "quick", "hello\n\nquick\n \nworld", 15},
		{"whitespace-only prefix", "  ", 2, "quick", "  quick\n\n", 9},
		{"multiline message", "ab", 1, "one\ntwo", "a\n\none\ntwo\n\nb", 12},
		{"CRLF before", "hello\r\nworld", 7, "quick", "hello\r\n\nquick\n\nworld", 15},
		{"CRLF after", "hello\r\nworld", 5, "quick", "hello\n\nquick\n\r\nworld", 15},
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
	if got := chat.Input; got != "hello \n\nquick text\n\nworld" {
		t.Fatalf("draft = %q, want the message separated by blank lines without deleting the selection", got)
	}
	// The caret follows the lower blank line, so typing stays separate.
	tt.Type("!")
	tt.Frame()
	if got := chat.Input; got != "hello \n\nquick text\n\n!world" {
		t.Fatalf("draft after typing = %q", got)
	}
}

func TestQuickMessageButtonInsertsAtStartWithoutLeadingBlankLines(t *testing.T) {
	app, tt := newFakeApp(t)
	app.QuickMessages = []settings.QuickMessage{{Title: "Greeting", Text: "quick text"}}
	tt.Frame()
	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tt.Type("question")
	for range "question" {
		tt.Key(0, mui.KeyLeft)
	}
	tt.Frame()
	if err := tt.Click("Open quick message list"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chat := current(app)
	if chat.quickMessageCaret != 0 {
		t.Fatalf("insertion caret = %d, want 0", chat.quickMessageCaret)
	}
	if err := tt.Click("Insert quick message: Greeting"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chat.Input; got != "quick text\n\nquestion" {
		t.Fatalf("draft = %q, want no leading blank lines", got)
	}
	tt.Type("!")
	tt.Frame()
	if got := chat.Input; got != "quick text\n\n!question" {
		t.Fatalf("draft after typing = %q", got)
	}
}

func TestQuickMessageInsertionKeepsConsecutiveMessagesSeparated(t *testing.T) {
	input, caret := insertQuickMessageText("", 0, "first")
	input, caret = insertQuickMessageText(input, caret, "second")
	if input != "first\n\nsecond\n\n" || caret != len([]rune(input)) {
		t.Fatalf("consecutive insertion = %q at %d", input, caret)
	}
	input, caret = insertQuickMessageText(input, 0, "intro")
	if input != "intro\n\nfirst\n\nsecond\n\n" || caret != 7 {
		t.Fatalf("insertion at start = %q at %d", input, caret)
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
	if len(app.QuickMessages) != 1 || app.QuickMessages[0].BuiltIn {
		t.Fatalf("quick messages should contain one editable custom message: %+v", app.QuickMessages)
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

func TestQuickMessagesSettingsMarksBuiltInsAndDisablesEditing(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	app.QuickMessages = settings.DefaultQuickMessages()[:1]
	app.openSettings()
	app.SettingsSection = settingsSectionQuickMessages
	tt.Frame()
	if !tt.HasText("Built-in") {
		t.Fatalf("built-in marker missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("Edit quick message: Continue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.QuickMessageEditing || app.QuickMessageTitle != "" || app.QuickMessageText != "" {
		t.Fatal("a disabled built-in edit button opened the editor")
	}
	// Built-ins are read-only, not undeletable.
	if err := tt.Click("Delete quick message: Continue"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.QuickMessages) != 0 || len(loadPersistedSettings(t, dataDir).QuickMessages) != 0 {
		t.Fatal("deleting a built-in did not persist the empty list")
	}
}

func TestBuiltInQuickMessagesRejectEditingAndSaving(t *testing.T) {
	builtIns := settings.DefaultQuickMessages()
	for i, message := range builtIns {
		t.Run(message.Title, func(t *testing.T) {
			app := &App{
				QuickMessages:     slices.Clone(builtIns),
				QuickMessageTitle: "Custom draft",
				QuickMessageText:  "Keep my draft.",
			}
			app.editQuickMessage(i)
			if app.QuickMessageEditing || app.QuickMessageTitle != "Custom draft" || app.QuickMessageText != "Keep my draft." {
				t.Fatal("editing a built-in should leave the custom draft alone")
			}
			// The save path must also reject a stale or forged built-in edit.
			app.QuickMessageEditing = true
			app.QuickMessageEditIndex = i
			app.saveQuickMessage()
			if !slices.Equal(app.QuickMessages, builtIns) {
				t.Fatalf("saving overwrote a built-in: %+v", app.QuickMessages)
			}
			if !strings.Contains(app.QuickMessageNotice, "Built-in messages cannot be edited.") {
				t.Fatalf("read-only notice = %q", app.QuickMessageNotice)
			}
		})
	}
}

func TestRestoreQuickMessagesKeepsCustomMessages(t *testing.T) {
	builtIns := settings.DefaultQuickMessages()
	custom := settings.QuickMessage{Title: "My prompt", Text: "Keep this prompt."}
	customCopy := builtIns[0]
	customCopy.BuiltIn = false
	retired := settings.QuickMessage{Title: "Retired", Text: "Old built-in text.", BuiltIn: true}
	cases := []struct {
		name     string
		messages []settings.QuickMessage
		custom   []settings.QuickMessage
	}{
		{"nil list", nil, nil},
		{"empty list", []settings.QuickMessage{}, nil},
		{"all built-ins", builtIns, nil},
		{"some deleted built-ins", []settings.QuickMessage{builtIns[1], builtIns[4]}, nil},
		{"only custom", []settings.QuickMessage{custom, customCopy}, []settings.QuickMessage{custom, customCopy}},
		{"interleaved and duplicate built-ins", []settings.QuickMessage{
			builtIns[0], custom, retired, builtIns[2], customCopy, builtIns[0],
		}, []settings.QuickMessage{custom, customCopy}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := &App{QuickMessages: slices.Clone(tc.messages)}
			want := append(slices.Clone(tc.custom), settings.DefaultQuickMessages()...)
			app.restoreQuickMessages()
			if !slices.Equal(app.QuickMessages, want) {
				t.Fatalf("restored messages = %+v, want %+v", app.QuickMessages, want)
			}
			app.restoreQuickMessages()
			if !slices.Equal(app.QuickMessages, want) {
				t.Fatalf("repeated restore changed the list: %+v", app.QuickMessages)
			}
		})
	}
}

func TestQuickMessagesSettingsRestorePreservesCustomMessagesAndDraft(t *testing.T) {
	dataDir := t.TempDir()
	workspace := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, workspace)
	builtIns := settings.DefaultQuickMessages()
	custom := settings.QuickMessage{Title: "My prompt", Text: "Keep this prompt."}
	customCopy := builtIns[0]
	customCopy.BuiltIn = false
	app.QuickMessages = []settings.QuickMessage{builtIns[1], custom, builtIns[3], customCopy}
	app.openSettings()
	app.SettingsSection = settingsSectionQuickMessages
	app.QuickMessageTitle = "Unsaved title"
	app.QuickMessageText = "Unsaved custom text."
	tt.Frame()
	if err := tt.Click("Restore built-in messages"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := append([]settings.QuickMessage{custom, customCopy}, builtIns...)
	if !slices.Equal(app.QuickMessages, want) {
		t.Fatalf("restore changed custom messages: %+v", app.QuickMessages)
	}
	if app.QuickMessageTitle != "Unsaved title" || app.QuickMessageText != "Unsaved custom text." {
		t.Fatal("restore discarded an unsaved custom draft")
	}
	if got := loadPersistedSettings(t, dataDir).QuickMessages; !slices.Equal(got, want) {
		t.Fatalf("restore did not persist markers and custom messages: %+v", got)
	}
	restarted, _ := newSettingsApp(t, dataDir, workspace)
	if !slices.Equal(restarted.QuickMessages, want) {
		t.Fatalf("restored messages changed after restart: %+v", restarted.QuickMessages)
	}
}

func TestRestoreQuickMessagesKeepsCustomEditAtNewIndex(t *testing.T) {
	builtIns := settings.DefaultQuickMessages()
	first := settings.QuickMessage{Title: "First", Text: "First prompt."}
	second := settings.QuickMessage{Title: "Second", Text: "Second prompt."}
	app := &App{QuickMessages: []settings.QuickMessage{builtIns[0], first, builtIns[1], second}}
	app.editQuickMessage(3)
	app.QuickMessageTitle = "Edited second"
	app.QuickMessageText = "My unsaved edit."
	app.restoreQuickMessages()
	if !app.QuickMessageEditing || app.QuickMessageEditIndex != 1 ||
		app.QuickMessageTitle != "Edited second" || app.QuickMessageText != "My unsaved edit." {
		t.Fatal("restore did not preserve and reindex the custom edit")
	}
	app.saveQuickMessage()
	want := append([]settings.QuickMessage{
		first, {Title: "Edited second", Text: "My unsaved edit."},
	}, builtIns...)
	if !slices.Equal(app.QuickMessages, want) {
		t.Fatalf("save after restore edited the wrong message: %+v", app.QuickMessages)
	}
}

// TestBuiltInQuickMessagesAreChinese checks the built-in prompts: the saved
// text an agent receives is Chinese, while the English UI still shows the
// English titles kept in the catalog.
func TestBuiltInQuickMessagesAreChinese(t *testing.T) {
	messages := settings.DefaultQuickMessages()
	if len(messages) != 7 {
		t.Fatalf("built-in quick messages = %d, want 7", len(messages))
	}
	for _, message := range messages {
		if !message.BuiltIn {
			t.Errorf("%q is missing the built-in marker", message.Title)
		}
		if !hasHan(message.Text) {
			t.Errorf("%q text is not Chinese: %q", message.Title, message.Text)
		}
		if hasHan(message.Title) {
			t.Errorf("%q is a catalog key and should stay English", message.Title)
		}
	}
	t.Cleanup(func() { i18n.Set(i18n.English) })
	i18n.Set(i18n.English)
	for _, message := range messages {
		if got := quickMessageTitle(message); got != message.Title {
			t.Errorf("English title = %q, want the key %q", got, message.Title)
		}
	}
	i18n.Set(i18n.Chinese)
	chineseTitles := map[string]string{
		"Continue":       "继续",
		"Summarize":      "总结",
		"Explain":        "解释",
		"Review":         "审查",
		"Write tests":    "写测试",
		"Fix tests":      "修测试",
		"Assistant mode": "助理模式",
	}
	for _, message := range messages {
		if got, want := quickMessageTitle(message), chineseTitles[message.Title]; got != want {
			t.Errorf("Chinese title for %q = %q, want %q", message.Title, got, want)
		}
	}
	for _, title := range []string{"Continue", "Assistant mode", "助理模式", "Settings", "我的提示"} {
		if got := quickMessageTitle(settings.QuickMessage{Title: title}); got != title {
			t.Errorf("custom title = %q, want the unchanged %q", got, title)
		}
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
