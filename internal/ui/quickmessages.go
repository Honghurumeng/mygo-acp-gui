package ui

import (
	"math"
	"strings"
	"unicode"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/settings"
)

const (
	settingsSectionQuickMessages = "quickMessages"
	quickMessagePanelWidth       = 380
	quickMessagePanelHeight      = 300
	// The settings editor's message box: as high as these many lines of its
	// 10px text by default, and as high as the user drags it within these
	// bounds. The grip above it is what changes the height.
	quickMessageEditorDefaultHeight = 62
	quickMessageEditorMinHeight     = 46
	quickMessageEditorMaxHeight     = 288
)

// quickMessageEditorHeight is the message box's height in DIPs, floored to the
// built-in height when it was never dragged.
func quickMessageEditorHeight(height float32) float32 {
	if height <= 0 {
		return quickMessageEditorDefaultHeight
	}
	return clampQuickMessageEditor(height)
}

func clampQuickMessageEditor(height float32) float32 {
	return min(max(height, quickMessageEditorMinHeight), quickMessageEditorMaxHeight)
}

// normalizeQuickMessageEditorHeight accepts a persisted height, or returns 0
// for the built-in one. The render clamps it again to the bounds above.
func normalizeQuickMessageEditorHeight(height float32) float32 {
	if height < quickMessageEditorMinHeight || math.IsNaN(float64(height)) || math.IsInf(float64(height), 0) {
		return 0
	}
	return clampQuickMessageEditor(height)
}

// quickMessageTitle translates only marked built-in titles, which are keys
// of the Chinese catalog. Custom titles always stay exactly as the user wrote
// them, even when they happen to match a catalog key.
func quickMessageTitle(message settings.QuickMessage) string {
	if message.BuiltIn {
		return T(message.Title)
	}
	return message.Title
}

// quickMessageButton is the composer's saved-prompt action. It sits right of
// Jump and opens a list; a pick is inserted at the caret where the list was
// opened, so the draft is extended instead of replaced.
func (a *App) quickMessageButton(c *mui.Context, chat *Chat, input mui.Element) {
	t := c.Theme()
	button := a.composerControl(quietButtonBase(c, T("Open quick message list")))
	button.Tooltip(T("Insert a saved quick message at the cursor, separated by blank lines"))
	button.Disabled(!chat.canType())
	button.Children(func() {
		mui.Icon(c, messagesSquareIcon).
			Size(a.composerFont(13), a.composerFont(13))
	})
	if button.Clicked() {
		chat.QuickMessagesOpen = !chat.QuickMessagesOpen
		if chat.QuickMessagesOpen {
			// Remember the active caret now: opening the list moves the
			// keyboard focus to the button, and the pick arrives in a later
			// frame. With a selection, the caret is the end the user moved
			// to; the selected text stays in place.
			_, caret := input.TextAnchorCaret()
			chat.quickMessageCaret = caret
		}
	}
	mui.PopoverBase(c, button, &chat.QuickMessagesOpen, func(panel mui.Element) {
		panel.Width(quickMessagePanelWidth).Padding(t.Space(1)).
			Radius(t.Radius+2).Background(t.Background).
			Border(1, t.Border).
			Shadow(0, 6, 20, 0, mui.RGBA(0, 0, 0, 0.18))
		mui.Column(c).Gap(2).Children(func() {
			mui.Row(c).FillWidth().Gap(6).AlignItems(mui.Center).Padding(2, 6).
				Children(func() {
					a.composerSectionLabel(c, T("Quick messages"))
					mui.Spacer(c)
					a.composerCaption(c, T("Insert at cursor"))
				})
			if len(a.QuickMessages) == 0 {
				mutedText(c, T("No quick messages yet. Add some in Settings → Quick messages."), a.composerFont(9)).
					Padding(4, 6)
				return
			}
			mui.Scroll(c).MaxHeight(quickMessagePanelHeight).Gap(1).Children(func() {
				for _, message := range a.QuickMessages {
					message := message
					title := quickMessageTitle(message)
					item := mui.ButtonBase(c).FillWidth().Gap(8).AlignItems(mui.Center).
						Justify(mui.Start).Padding(4, 8).Radius(6).
						Label(Tf("Insert quick message: %s", title))
					fill := t.Background
					switch {
					case item.Pressed():
						fill = t.SurfacePressed
					case item.Hovered():
						fill = t.Surface
					}
					item.Background(fill).TextColor(controlTextColor(t.Text, fill))
					item.Children(func() {
						mui.Text(c, truncate(title, 30)).
							FontSize(a.composerFont(10)).MaxWidth(180).Shrink(0).SingleLine()
						mutedText(c, singleLine(message.Text), a.composerFont(9)).
							TextColor(controlTextColor(t.TextMuted, fill)).
							Grow(1).MinWidth(0).Shrink(1).SingleLine().
							Tooltip(message.Text)
					})
					if item.Clicked() {
						a.insertQuickMessage(chat, message.Text)
					}
				}
			})
		})
	})
}

// insertQuickMessage adds text at the caret recorded when the list opened.
// Existing text stays in place, including a selection: the message starts at
// the caret rather than replacing what is selected. Blank lines separate it
// from surrounding text, without adding a leading separator at the start.
func (a *App) insertQuickMessage(chat *Chat, text string) {
	if chat == nil || !chat.canType() || strings.TrimSpace(text) == "" {
		return
	}
	next, caret := insertQuickMessageText(chat.Input, chat.quickMessageCaret, text)
	chat.Input = next
	chat.QuickMessagesOpen = false
	chat.focusComposer = true
	chat.composerCaret = caret
}

// insertQuickMessageText keeps the text around caret, fills blank-line
// separators, and returns the caret below the message. Existing whitespace
// counts toward each separator without being removed from the draft.
func insertQuickMessageText(input string, caret int, text string) (string, int) {
	runes := []rune(input)
	if caret < 0 || caret > len(runes) {
		caret = len(runes)
	}
	before, after := string(runes[:caret]), string(runes[caret:])
	insert := text
	if strings.TrimSpace(before) != "" {
		newlinesBefore := 0
		for i := caret - 1; i >= 0 && newlinesBefore < 2; i-- {
			if runes[i] == '\n' {
				newlinesBefore++
			} else if !unicode.IsSpace(runes[i]) {
				break
			}
		}
		insert = strings.Repeat("\n", 2-newlinesBefore) + insert
	}
	// Always leave a lower blank line, including in an empty draft. Move
	// past reused newlines too, so continued typing stays below the message.
	newlinesAfter, reusedAfter := 0, 0
	for i := caret; i < len(runes) && newlinesAfter < 2; i++ {
		if runes[i] == '\n' {
			newlinesAfter++
			reusedAfter = i - caret + 1
		} else if !unicode.IsSpace(runes[i]) {
			break
		}
	}
	insert += strings.Repeat("\n", 2-newlinesAfter)
	next := before + insert + after
	return next, caret + len([]rune(insert)) + reusedAfter
}

// quickMessageSettings is the Settings category that adds, edits and removes
// the saved prompts. Saves take effect in the composer immediately and are
// written to settings.json.
func (a *App) quickMessageSettings(c *mui.Context) {
	t := c.Theme()
	mui.Column(c).Gap(10).Children(func() {
		mui.Text(c, T("Quick messages")).FontSize(15).Bold()
		mutedText(c, T("Saved prompts the composer's message button inserts at the cursor, separated by blank lines. The title names a row in the list; the message is the text added to the draft."), 10)

		mui.Column(c).Gap(8).Padding(10, 12).Radius(8).Background(t.Surface).
			Children(func() {
				if a.QuickMessageEditing {
					mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Children(func() {
						mui.Text(c, T("Editing a saved message")).FontSize(11).Bold()
						mui.Spacer(c)
						if quietButton(c, T("Cancel")).FontSize(10).Clicked() {
							a.resetQuickMessageDraft()
						}
					})
				}
				mui.Column(c).Gap(2).Children(func() {
					settingsHeading(c, T("Title"), T("Short summary shown in the quick message list."))
					mui.TextInput(c, &a.QuickMessageTitle).
						Label(T("Quick message title")).
						Placeholder(T("Summarize the change"))
				})
				mui.Column(c).Gap(2).Children(func() {
					// The message box is the one field that needs room to write
					// a prompt, so its height is the user's: the grip above it
					// drags it taller or shorter, and the double click brings
					// back the built-in height.
					settingsHeading(c, T("Message"), T("The text inserted into the message box at the cursor. Drag the bar above the box to make it taller or shorter; double click it to reset."))
					grip := mui.Box(c).FillWidth().Height(5).Cursor(mui.CursorResizeNS).
						Role(mui.RoleNone)
					grip.Draw(func(p *mui.Painter, r mui.Rect) {
						// The same thin bar as the composer's grip: visible at rest so
						// the field reads as resizable, accent while it is used.
						color := t.Border
						if grip.Hovered() || grip.Dragging() {
							color = t.Accent
						}
						w := min(float32(40), r.W)
						p.Fill(mui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + 1, W: w, H: 2}, color, 1)
					})
					if grip.DoubleClicked() {
						a.QuickMessageEditorHeight = quickMessageEditorDefaultHeight
						a.persistSettings()
					}
					if _, dy, held := grip.Dragged(); held && dy != 0 {
						height := quickMessageEditorHeight(a.QuickMessageEditorHeight) + dy
						a.QuickMessageEditorHeight = clampQuickMessageEditor(height)
					}
					if _, _, ok := grip.DragEnded(); ok {
						a.persistSettings()
					}
					// Lines stays short so the box takes the height given here
					// instead of growing line by line.
					mui.TextAreaBase(c, &a.QuickMessageText).
						Label(T("Quick message text")).
						Placeholder(T("What should be added to the draft?")).
						Lines(2, 5).Height(quickMessageEditorHeight(a.QuickMessageEditorHeight)).
						Padding(6, 8).FontSize(10).
						Radius(t.Radius).Border(1, t.Border).
						Background(t.Background)
				})
				mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
					label := T("Add quick message")
					if a.QuickMessageEditing {
						label = T("Save quick message")
					}
					if primaryButton(c, label).Clicked() {
						a.saveQuickMessage()
					}
					caption(c, T("Saved messages are available in every conversation."))
				})
			})
		if notice := strings.TrimSpace(a.QuickMessageNotice); notice != "" {
			mui.Text(c, notice).FontSize(10).TextColor(t.Danger).Selectable()
		}

		mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, T("Saved quick messages")).FontSize(12).Bold()
			mui.Spacer(c)
			restore := quietButton(c, T("Restore built-in messages")).FontSize(9)
			restore.Tooltip(T("Restores all built-in messages without changing your custom messages."))
			if restore.Clicked() {
				a.restoreQuickMessages()
			}
		})
		if len(a.QuickMessages) == 0 {
			mutedText(c, T("No quick messages yet."), 10)
			return
		}
		mui.Column(c).Gap(1).Children(func() {
			for i, message := range a.QuickMessages {
				i, message := i, message
				row := mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).
					Padding(4, 8).Radius(6)
				if row.Hovered() {
					row.Background(t.Surface)
				}
				row.Children(func() {
					title := quickMessageTitle(message)
					mui.Text(c, truncate(title, 28)).
						FontSize(10).Bold().MaxWidth(200).Shrink(0).SingleLine()
					if message.BuiltIn {
						caption(c, T("Built-in")).FontSize(8).Padding(1, 4).
							Radius(4).Border(1, t.Border).Shrink(0).
							Tooltip(T("Built-in messages cannot be edited."))
					}
					mutedText(c, singleLine(message.Text), 9).
						Grow(1).MinWidth(0).Shrink(1).SingleLine().
						Tooltip(message.Text)
					edit := quietButton(c, T("Edit")).FontSize(9).Disabled(message.BuiltIn)
					edit.Label(Tf("Edit quick message: %s", title))
					if message.BuiltIn {
						edit.Tooltip(T("Built-in messages cannot be edited."))
					}
					if edit.Clicked() {
						a.editQuickMessage(i)
					}
					remove := dangerButton(c, T("Delete")).FontSize(9)
					remove.Label(Tf("Delete quick message: %s", title))
					if remove.Clicked() {
						a.deleteQuickMessage(i)
					}
				})
			}
		})
	})
}

func (a *App) editQuickMessage(index int) {
	if index < 0 || index >= len(a.QuickMessages) || a.QuickMessages[index].BuiltIn {
		return
	}
	message := a.QuickMessages[index]
	a.QuickMessageTitle = message.Title
	a.QuickMessageText = message.Text
	a.QuickMessageEditing = true
	a.QuickMessageEditIndex = index
	a.QuickMessageNotice = ""
}

func (a *App) resetQuickMessageDraft() {
	a.QuickMessageTitle = ""
	a.QuickMessageText = ""
	a.QuickMessageEditing = false
	a.QuickMessageEditIndex = 0
	a.QuickMessageNotice = ""
}

func (a *App) saveQuickMessage() {
	if a.QuickMessageEditing {
		index := a.QuickMessageEditIndex
		if index < 0 || index >= len(a.QuickMessages) {
			return
		}
		if a.QuickMessages[index].BuiltIn {
			a.QuickMessageNotice = "⚠ " + T("Built-in messages cannot be edited.")
			return
		}
	}
	title := strings.Join(strings.Fields(a.QuickMessageTitle), " ")
	text := strings.TrimSpace(a.QuickMessageText)
	if title == "" || text == "" {
		a.QuickMessageNotice = "⚠ " + T("Title and message are required.")
		return
	}
	message := settings.QuickMessage{Title: title, Text: text}
	if a.QuickMessageEditing {
		a.QuickMessages[a.QuickMessageEditIndex] = message
	} else {
		a.QuickMessages = append(a.QuickMessages, message)
	}
	a.resetQuickMessageDraft()
	a.persistSettings()
}

func (a *App) deleteQuickMessage(index int) {
	if index < 0 || index >= len(a.QuickMessages) {
		return
	}
	a.QuickMessages = append(a.QuickMessages[:index], a.QuickMessages[index+1:]...)
	if a.QuickMessageEditing {
		switch {
		case a.QuickMessageEditIndex == index:
			a.resetQuickMessageDraft()
		case a.QuickMessageEditIndex > index:
			a.QuickMessageEditIndex--
		}
	}
	a.persistSettings()
}

func (a *App) restoreQuickMessages() {
	builtIns := settings.DefaultQuickMessages()
	messages := make([]settings.QuickMessage, 0, len(a.QuickMessages)+len(builtIns))
	editIndex := -1
	for i, message := range a.QuickMessages {
		if message.BuiltIn {
			continue
		}
		if a.QuickMessageEditing && a.QuickMessageEditIndex == i {
			editIndex = len(messages)
		}
		messages = append(messages, message)
	}
	a.QuickMessages = append(messages, builtIns...)
	// Keep custom drafts, including an active edit whose index moved when
	// built-ins were removed. Restoring must not discard unsaved user text.
	if a.QuickMessageEditing {
		if editIndex >= 0 {
			a.QuickMessageEditIndex = editIndex
		} else {
			a.resetQuickMessageDraft()
		}
	}
	a.persistSettings()
}
