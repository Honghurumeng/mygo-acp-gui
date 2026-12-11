// The user's own row in the conversation. A prompt is the one row the user
// wrote, so it carries a copy action; the agent already has its text, and the
// images that came with it are not text to put on the clipboard. The actions
// belong to the row's look, not to the ACP session: nothing here is sent or
// stored.

package ui

import (
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
)

// userMessage draws a prompt: the text bubble, the files it names and the
// images it attached, right-aligned, followed by a copy action that appears
// while the pointer is over the prompt. The action keeps its place in the
// layout while it is hidden — transparent and out of the input chain — so the
// conversation does not move when the pointer arrives and leaves. A prompt of
// images alone has no text to copy, so it gets no action and no room for one.
func (a *App) userMessage(c *mui.Context, m *Message) {
	t := c.Theme()
	// The bubble's text is what the copy action puts on the clipboard: the
	// @ mentions are already in it, and no image bytes are.
	copyable := strings.TrimSpace(m.Text) != ""
	mui.Row(c).Children(func() {
		mui.Spacer(c)
		group := mui.Column(c).Gap(6).MaxWidth(520)
		hovered := group.Hovered()
		group.Children(func() {
			if m.Text != "" {
				mui.Text(c, m.Text).
					FontSize(a.chatBodyFont(c)).
					Selectable().
					Padding(8, 12).
					Radius(14).
					Background(t.Surface)
			}
			a.messageFiles(c, m.FileRefs)
			// The images sit above the action as well: a prompt with pictures
			// stays one block, and the copy button never splits its text from
			// what was sent with it.
			a.messageAttachments(c, m.Attachments)
			if copyable {
				a.messageCopyAction(c, m, hovered)
			}
		})
	})
}

// messageCopyAction is the quiet copy button under a prompt: its face is the
// icon alone, so it reads as an annotation on the row instead of a second
// line of text. The label and the tooltip carry the words. It copies the
// prompt's text only; attached images stay out of the clipboard, and the
// tooltip says so where there are any. The button is built even while the
// pointer is elsewhere, so its height is part of the row: hiding it is an
// opacity and input change, not a layout one.
func (a *App) messageCopyAction(c *mui.Context, m *Message, visible bool) {
	tip := T("Copy the text of this message")
	if len(m.Attachments) > 0 {
		tip = T("Copy the text of this message; the images are left out")
	}
	size := a.chatFont(13)
	mui.Row(c).AlignSelf(mui.End).Children(func() {
		b := squareIconButton(c, T("Copy message"), size).Tooltip(tip)
		copied := mui.Local(b, "copied", func() bool { return false })
		until := mui.Local(b, "until", func() time.Time { return time.Time{} })
		if *copied {
			if !c.Now().Before(*until) {
				*copied = false
			} else {
				c.After(until.Sub(c.Now()))
			}
		}
		if b.Clicked() {
			c.WriteClipboard(m.Text)
			*copied = true
			*until = c.Now().Add(2 * time.Second)
			c.After(2 * time.Second)
		}
		b.Children(func() {
			glyph := copyIcon
			if *copied {
				glyph = checkIcon
			}
			mui.Icon(c, glyph).Size(size, size).Shrink(0).AccessHidden(true)
		})
		if !visible {
			b.Opacity(0).IgnoreInput(true).AccessHidden(true)
		}
	})
}
