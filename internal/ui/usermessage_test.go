package ui

import (
	"image"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
)

// newUserMessageApp shows one prompt and returns the tester over it.
func newUserMessageApp(t *testing.T, message *Message) (*App, *mui.Tester) {
	t.Helper()
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := app.activeChat()
	message.ID = app.nextID()
	chat.Messages = append(chat.Messages, message)
	tt.Frame()
	return app, tt
}

// The copy action waits for the pointer: without hover it takes no input, so
// its box is there but a click cannot land on it; over the prompt it copies
// the prompt's text as the agent received it. Its face is the icon alone:
// the label and the tooltip carry the words an icon cannot.
func TestUserMessageCopyFollowsThePointer(t *testing.T) {
	_, tt := newUserMessageApp(t, &Message{Role: RoleUser, Text: "copy this prompt", Done: true})

	if err := tt.Click("Copy message"); err == nil {
		t.Fatal("the copy action took a click before the pointer came over the prompt")
	}
	tt.Frame()

	prompt, ok := tt.Find("copy this prompt")
	if !ok {
		t.Fatalf("the prompt is missing; texts: %q", tt.Texts())
	}
	tt.Move(prompt.X+prompt.W/2, prompt.Y+prompt.H/2)
	tt.Frame()

	// Showing the action must not move the prompt: its place is reserved
	// while the action is hidden.
	after, ok := tt.Find("copy this prompt")
	if !ok {
		t.Fatal("the prompt disappeared on hover")
	}
	if after != prompt {
		t.Errorf("the prompt moved on hover: %v, was %v", after, prompt)
	}

	if _, ok := tt.Find("Copy"); ok {
		t.Fatalf("the copy action shows text beside its icon; texts: %q", tt.Texts())
	}

	// The face is the icon alone, so the box is a square: the text padding
	// would otherwise make it wider than tall.
	copyRect := buttonTestRect(t, tt, T("Copy message"))
	if copyRect.W != copyRect.H {
		t.Errorf("the copy action is %v, want a square", copyRect)
	}

	if err := tt.Click("Copy message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "copy this prompt" {
		t.Errorf("clipboard = %q, want the prompt text", got)
	}
}

// A prompt with pictures stays one block: the copy action sits under them,
// and it copies the text only — the pictures are not text the clipboard can
// take, so the tooltip says they stay out.
func TestUserMessageCopyWithAttachments(t *testing.T) {
	bitmap := mui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 120, 80)))
	_, tt := newUserMessageApp(t, &Message{
		Role: RoleUser,
		Text: "what is in this picture?",
		Done: true,
		Attachments: []Attachment{
			{Name: "shot.png", MimeType: "image/png", Bitmap: bitmap},
		},
	})

	imageRect, ok := tt.Find("View message image")
	if !ok {
		t.Fatalf("the attachment is missing; texts: %q", tt.Texts())
	}
	tt.Move(imageRect.X+imageRect.W/2, imageRect.Y+imageRect.H/2)
	tt.Frame()

	copyRect, ok := tt.Find("Copy message")
	if !ok {
		t.Fatal("the copy action is missing")
	}
	if copyRect.Y < imageRect.Y+imageRect.H {
		t.Errorf("the copy action at %v is not under the attachment at %v", copyRect, imageRect)
	}

	if err := tt.Click("Copy message"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "what is in this picture?" {
		t.Errorf("clipboard = %q, want the prompt text only", got)
	}
}

// An image-only prompt has no text to copy, so it carries no copy action at
// all; the pictures and their preview stay as they were.
func TestUserMessageWithoutTextHasNoCopy(t *testing.T) {
	bitmap := mui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 120, 80)))
	_, tt := newUserMessageApp(t, &Message{
		Role: RoleUser,
		Done: true,
		Attachments: []Attachment{
			{Name: "shot.png", MimeType: "image/png", Bitmap: bitmap},
		},
	})

	imageRect, ok := tt.Find("View message image")
	if !ok {
		t.Fatalf("the attachment is missing; texts: %q", tt.Texts())
	}
	tt.Move(imageRect.X+imageRect.W/2, imageRect.Y+imageRect.H/2)
	tt.Frame()
	if _, ok := tt.Find("Copy message"); ok {
		t.Fatalf("an image-only prompt shows a copy action; texts: %q", tt.Texts())
	}
}
