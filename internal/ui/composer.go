package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
)

const (
	defaultComposerHeight = 148
	minComposerHeight     = 120
	maxComposerHeight     = 340
	commandPanelWidth     = 520
	// composerBlink is MyGo's caret blink interval. The composer keeps
	// asking for a frame each blink: MyGo stops scheduling them 30s after
	// the last change, and the caret can then freeze in its hidden phase.
	composerBlink = 530 * time.Millisecond
)

// composer draws the draggable input card and its row of session controls.
func (a *App) composer(c *mui.Context) {
	chat := a.activeChat()
	if chat == nil {
		return
	}
	t := c.Theme()
	a.questionInputFocused = false
	c.Key("composer")
	stack := mui.Column(c).Padding(0, 16, 12, 16)
	stack.Children(func() {
		a.questionPanel(c, chat)
		a.planPanel(c, chat)
		a.mentionPalette(c, chat)
		a.attachmentPicker(c, chat)

		c.Key("composer-card")
		card := mui.Column(c).Gap(6).Padding(4, 8, 8, 8).Radius(12).
			Background(t.Surface).Border(1, t.Border).
			Height(chat.composerHeight())
		card.Children(func() {
			grip := mui.Box(c).FillWidth().Height(5).Cursor(mui.CursorResizeNS)
			grip.Draw(func(p *mui.Painter, r mui.Rect) {
				color := t.Border
				if grip.Hovered() {
					color = t.Accent
				}
				w := min(float32(40), r.W)
				p.Fill(mui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + 1, W: w, H: 2}, color, 1)
			})
			if _, dy, held := grip.Dragged(); held && dy != 0 {
				chat.ComposerHeight = clampComposer(chat.ComposerHeight - dy)
			}

			c.Key("composer-input")
			input := mui.TextAreaBase(c, &chat.Input).
				Placeholder(T("Message")).
				Label(T("Message")).
				Lines(1, 20).
				Grow(1).
				Padding(2, 2).
				FontSize(a.composerBodyFont(c)).
				Disabled(!chat.canType())
			if chat.focusComposer {
				input.Focus()
				chat.focusComposer = false
				if chat.composerCaret >= 0 {
					input.SetTextSelection(chat.composerCaret, chat.composerCaret)
					chat.composerCaret = -1
				}
			}
			input.OnPaste(func(text string) bool {
				// A screenshot arrives with no text. Text pastes keep the
				// editor's normal behavior and never turn into attachments.
				if strings.TrimSpace(text) != "" {
					return false
				}
				return a.pasteClipboardImage(chat)
			})
			input.OnChange(func() {
				_, caret := input.TextSelection()
				a.syncMention(chat, caret)
			})
			input.OnTextKey(func(k mui.TextKey) bool {
				if chat.MentionOpen {
					switch k.Key {
					case mui.KeyEscape:
						chat.MentionOpen = false
						return true
					case mui.KeyUp, mui.KeyDown:
						matches := chat.mentionMatches()
						if len(matches) > 0 {
							if k.Key == mui.KeyUp {
								chat.MentionIndex--
								if chat.MentionIndex < 0 {
									chat.MentionIndex = len(matches) - 1
								}
							} else {
								chat.MentionIndex = (chat.MentionIndex + 1) % len(matches)
							}
							return true
						}
					case mui.KeyTab:
						if matches := chat.mentionMatches(); len(matches) > 0 && chat.MentionIndex < len(matches) {
							a.acceptMention(chat, matches[chat.MentionIndex])
							k.SetText(chat.Input)
							return true
						}
					case mui.KeyEnter:
						if k.Mods == 0 {
							if matches := chat.mentionMatches(); len(matches) > 0 && chat.MentionIndex < len(matches) {
								a.acceptMention(chat, matches[chat.MentionIndex])
								k.SetText(chat.Input)
								return true
							}
						}
					}
				}
				if k.Key == mui.KeyEnter && k.Mods == 0 {
					chat.Input = k.Text()
					if a.send() {
						k.SetText("")
					}
					return true
				}
				return false
			})

			a.composerActions(c, chat, input)

			// A press on a chip, the grip, the card's padding, one of its
			// popovers or a panel above it gives the keyboard focus to what
			// was pressed, and the caret leaves the input. Give it back, so
			// using the composer's controls never breaks typing.
			if chat.canType() && stack.PressedInside() && !input.Focused() && !a.questionInputFocused {
				input.Focus()
			}
			if input.Focused() {
				c.After(composerBlink)
			}
		})
	})
}

func (c *Chat) composerHeight() float32 {
	if c == nil || c.ComposerHeight <= 0 {
		return defaultComposerHeight
	}
	return clampComposer(c.ComposerHeight)
}

func clampComposer(v float32) float32 {
	if v < minComposerHeight {
		return minComposerHeight
	}
	if v > maxComposerHeight {
		return maxComposerHeight
	}
	return v
}

const (
	// composerActionGap is the spacing inside and between the action rows.
	composerActionGap = 6
	// composerActionRowInset is the horizontal room the composer's own
	// padding, the card's border and the card's padding take around the
	// action rows: 16*2 + 1*2 + 8*2.
	composerActionRowInset = 2*16 + 2*1 + 2*8
)

// composerActionItem is one control of the right-hand group with the width
// it needs on the action row and the code that builds it.
type composerActionItem struct {
	width float32
	build func()
}

// composerActions lays out the action rows: the left controls grow from the
// left edge, the right controls are anchored to the right edge and grow
// leftward. Only when the parts that fit have filled one row do the remaining
// right-hand controls move to a new row, right-aligned.
func (a *App) composerActions(c *mui.Context, chat *Chat, input mui.Element) {
	items := a.composerRightActionItems(c, chat)
	leftW := composerGroupWidths(a.composerLeftWidths(c, chat))
	avail := a.composerActionRowWidth(c) - leftW - 2*composerActionGap

	// Take as many trailing items from the right group as fit beside the
	// left group, keeping the rightmost controls (the button) on the first
	// row when possible.
	start := len(items)
	suffixW := float32(0)
	for i := len(items) - 1; i >= 0; i-- {
		needed := items[i].width
		if start < len(items) {
			needed += composerActionGap + suffixW
		}
		if needed > avail {
			break
		}
		suffixW = needed
		start = i
	}

	leftGroup := func() { a.composerLeftGroup(c, chat, input) }
	mui.Row(c).Gap(composerActionGap).AlignItems(mui.Center).Children(func() {
		mui.Row(c).Gap(composerActionGap).AlignItems(mui.Center).Shrink(0).Children(leftGroup)
		if start < len(items) {
			mui.Spacer(c)
			mui.Row(c).Gap(composerActionGap).AlignItems(mui.Center).Shrink(0).Children(func() {
				for _, item := range items[start:] {
					item.build()
				}
			})
		}
	})
	if start > 0 {
		mui.Row(c).Gap(composerActionGap).AlignItems(mui.Center).Wrap().Justify(mui.End).Children(func() {
			for _, item := range items[:start] {
				item.build()
			}
		})
	}
}

func (a *App) composerLeftGroup(c *mui.Context, chat *Chat, input mui.Element) {
	attach := a.composerControl(signButton(c, T("Attach images"), true, a.composerFont(14))).Tooltip(T("Attach or paste images"))
	attach.Disabled(!chat.canAttach())
	if attach.Clicked() {
		a.chooseImages()
	}

	a.jumpButton(c, chat)
	a.quickMessageButton(c, chat, input)

	a.gitBranchChip(c, chat)

	a.modeChip(c, chat)
	a.autoApproveChip(c, chat)
}

// composerActionRowWidth is the width the controls get inside the composer
// card: the window minus the side columns and the composer/card insets.
func (a *App) composerActionRowWidth(c *mui.Context) float32 {
	windowW, _ := c.Size()
	width := windowW - rightRailWidth - composerActionRowInset
	if a.SidebarOpen {
		width -= a.sidebarPaneWidth(windowW)
	}
	if a.GitPanelOpen {
		width -= a.rightPaneWidth(windowW)
	}
	return width
}

func (a *App) composerTextWidth(c *mui.Context, text string, size float32, weight int) float32 {
	w, _ := c.MeasureText(0, mui.Span{Text: text, Size: size, Weight: weight})
	return w
}

func composerGroupWidths(widths []float32) float32 {
	if len(widths) == 0 {
		return 0
	}
	total := composerActionGap * float32(len(widths)-1)
	for _, width := range widths {
		total += width
	}
	return total
}

// composerLeftWidths mirrors the controls composerLeftGroup builds. A chip
// is its horizontal padding and border (16 for chipBase) plus its content; a
// text button is 12 (padding and border) plus its text; the attach and quick
// message buttons are their square icon plus the same 12.
func (a *App) composerLeftWidths(c *mui.Context, chat *Chat) []float32 {
	size9, size10 := a.composerFont(9), a.composerFont(10)
	widths := []float32{
		a.composerFont(14) + 12,
		a.composerTextWidth(c, T("Jump"), size10, 0) + 12,
		a.composerFont(13) + 12,
	}
	if text, _, ok := composerBranchText(chat); ok {
		widths = append(widths, a.composerTextWidth(c, text, size9, 0)+16)
	}
	if mode, ok := a.composerModeLabel(chat); ok {
		widths = append(widths, a.composerTextWidth(c, mode, size9, 0)+16)
	}
	if autoApproveSupported(chat.Agent.ID) {
		widths = append(widths, a.composerFont(20)+3+a.composerTextWidth(c, T("Auto-approve"), size9, 0)+14)
	}
	return widths
}

// composerRightActionItems mirrors the right-hand controls in visual order.
// The trailing items are the ones that stay on the first row.
func (a *App) composerRightActionItems(c *mui.Context, chat *Chat) []composerActionItem {
	size9, size10 := a.composerFont(9), a.composerFont(10)
	var items []composerActionItem
	if label, hasRing, ok := composerUsageLabel(chat); ok {
		width := a.composerTextWidth(c, label, size9, 0) + 16
		if hasRing {
			width += 14 + 3
		}
		items = append(items, composerActionItem{
			width: width,
			build: func() { a.usageChip(c, chat) },
		})
	}
	if chat.Agent.ID == agent.PiID {
		text := Tf("Subagent: %s", a.subagentSelectionLabel(chat))
		items = append(items, composerActionItem{
			width: a.composerTextWidth(c, text, size9, 0) + 16,
			build: func() { a.subagentModelChip(c, chat) },
		})
	}
	model, thinking := a.composerModelFields(chat)
	modelWidth := a.composerTextWidth(c, model, size9, 0) + 16
	if agentIcon(chat.Agent.ID) != nil && agentIconName(chat.Agent.ID) != "" {
		modelWidth += 11 + 3
	}
	if thinking != "" {
		modelWidth += 3 + a.composerTextWidth(c, "· "+thinking, size9, 0)
	}
	items = append(items, composerActionItem{
		width: modelWidth,
		build: func() { a.modelChip(c, chat) },
	})
	label := T("Send")
	if chat.Streaming {
		label = T("Stop")
	}
	items = append(items, composerActionItem{
		width: a.composerTextWidth(c, label, size10, 700) + 12,
		build: func() { a.sendButton(c, chat) },
	})
	return items
}

func (a *App) modeChip(c *mui.Context, chat *Chat) {
	modes, currentID := a.chatModes(chat)
	current, ok := a.composerModeLabel(chat)
	if !ok {
		return
	}
	chip := a.composerControl(chipBase(c)).Label(Tf("Session mode: %s", current))
	chip.Children(func() {
		mui.Text(c, current).FontSize(a.composerFont(9)).SingleLine()
	})
	chip.Tooltip(T("Session mode"))
	chip.Disabled(chat.ConfigBusy != "" || chat.Connecting || chat.Streaming || chat.Busy != "" || (chat.Session != nil && chat.Info.SessionID == ""))
	if chip.Clicked() {
		chat.ModeOpen = !chat.ModeOpen
	}
	mui.Popover(c, chip, &chat.ModeOpen, func() {
		mui.Column(c).Width(170).Gap(1).Children(func() {
			for _, mode := range modes {
				mode := mode
				item := mui.ButtonBase(c).FillWidth().Padding(4, 8).Radius(6)
				t := c.Theme()
				fill := t.Background
				switch {
				case item.Pressed():
					fill = t.SurfacePressed
				case item.Hovered():
					fill = t.SurfaceHover
				case mode.ID == currentID:
					fill = t.Surface
				}
				item.Background(fill).TextColor(controlTextColor(t.Text, fill))
				item.Children(func() {
					mui.Text(c, modeLabel(mode)).FontSize(a.composerFont(11)).SingleLine()
				})
				if mode.Description != "" {
					item.Tooltip(mode.Description)
				}
				if item.Clicked() && mode.ID != currentID {
					a.setMode(mode.ID)
					chat.ModeOpen = false
				}
			}
		})
	})
}

// chatModes returns the live session's modes, or the discovery cache while
// the chat is still a draft. A draft pick is applied on top so the chip shows
// what Connect will send.
func (a *App) chatModes(chat *Chat) ([]acp.Mode, string) {
	if chat == nil {
		return nil, ""
	}
	if chat.Session != nil {
		return chat.Info.Modes, chat.Info.CurrentModeID
	}
	modes := chat.Info.Modes
	current := chat.Info.CurrentModeID
	if !chat.sleeping() {
		if cached := a.AgentModes[chat.Agent.ID]; len(cached.Modes) > 0 {
			modes = cached.Modes
			current = cached.CurrentModeID
		}
	}
	if chat.PendingMode != "" {
		for _, mode := range modes {
			if mode.ID == chat.PendingMode {
				current = chat.PendingMode
				break
			}
		}
	}
	return modes, current
}

func modeLabel(mode acp.Mode) string {
	if mode.Name != "" {
		return mode.Name
	}
	return mode.ID
}

// composerModeLabel is the text the session mode chip shows, and false when
// the agent offers no modes.
func (a *App) composerModeLabel(chat *Chat) (string, bool) {
	modes, currentID := a.chatModes(chat)
	if len(modes) == 0 {
		return "", false
	}
	for _, mode := range modes {
		if mode.ID == currentID {
			return modeLabel(mode), true
		}
	}
	return modeLabel(modes[0]), true
}

// autoApproveChip draws a compact toggle switch in the composer for agents
// that send permission requests over ACP without a session mode that already
// grants everything. Other agents never prompt here, so only they show it.
func (a *App) autoApproveChip(c *mui.Context, chat *Chat) {
	if chat == nil || !autoApproveSupported(chat.Agent.ID) {
		return
	}
	t := c.Theme()
	on := chat.AutoApprove
	state := T("Off")
	if on {
		state = T("On")
	}
	chip := a.composerControl(chipBase(c).Padding(2, 6)).Shrink(0).
		Label(Tf("Auto-approve permissions: %s", state)).Role(mui.RoleSwitch).Checked(on)
	colors := quietButtonColors(t, t.Surface, buttonStateOf(chip), c.Preferences().HighContrast)
	if on {
		// This is a persistent switch, so keep its selected accent even
		// while the window is inactive, with the same safe ink as choices.
		colors = accentButtonColors(t, t.Surface, buttonStateOf(chip), c.Preferences().HighContrast)
	}
	styleButtonColors(chip, colors)
	chip.Children(func() {
		track := mui.Box(c).Size(a.composerFont(20), a.composerFont(11)).Shrink(0)
		track.Draw(func(p *mui.Painter, r mui.Rect) {
			// Both thumb positions remain legible on the chip's actual fill.
			drawMiniSwitch(p, r, on, colors.ink, colors.ink, colors.fill, colors.fill)
		})
		mui.Text(c, T("Auto-approve")).FontSize(a.composerFont(9)).SingleLine().Shrink(0)
	})
	chip.Tooltip(T("Automatically approve permission requests"))
	if chip.Clicked() {
		a.setAutoApprove(chat, !chat.AutoApprove)
	}
}

func drawMiniSwitch(p *mui.Painter, r mui.Rect, on bool, offTrack, onTrack, offThumb, onThumb mui.Color) {
	radius := r.H / 2
	trackColor, thumbColor := offTrack, offThumb
	if on {
		trackColor, thumbColor = onTrack, onThumb
	}
	p.Fill(r, trackColor, radius)
	pad := max(float32(1.5), r.H*0.14)
	knob := r.H - 2*pad
	if knob < 2 {
		return
	}
	x := r.X + pad
	if on {
		x = r.X + r.W - pad - knob
	}
	p.Fill(mui.Rect{X: x, Y: r.Y + pad, W: knob, H: knob}, thumbColor, knob/2)
}

func (a *App) modelChip(c *mui.Context, chat *Chat) {
	model, thinking := a.composerModelFields(chat)
	chipName := model
	if thinking != "" {
		chipName += " · " + thinking
	}
	chip := a.composerControl(chipBase(c)).Shrink(0).Label(Tf("Agent and model: %s", chipName))
	chip.Children(func() {
		// The mark sits inside the chip, so it cannot make the action row
		// taller than composerControlHeight.
		agentBadge(c, chat.Agent.ID, 11)
		mui.Text(c, model).FontSize(a.composerFont(9)).SingleLine().Shrink(0)
		if thinking != "" {
			mui.Text(c, "· "+thinking).FontSize(a.composerFont(9)).SingleLine().Shrink(0)
		}
	})
	chip.Tooltip(T("Agent, provider, model and thinking"))
	if chip.Clicked() {
		chat.ModelOpen = !chat.ModelOpen
		if chat.ModelOpen {
			// The startup probe may predate a login or model change. Re-read
			// the agent's own model list so the provider column only shows
			// currently advertised models (throttled in probeAgentConfig).
			a.refreshAgentConfig(chat)
		}
	}
	mui.PopoverBase(c, chip, &chat.ModelOpen, func(panel mui.Element) {
		chipPanel(c, chip, panel)
		a.modelPanel(c, chat)
	})
}

// composerModelFields is the model and thinking text the model chip shows.
func (a *App) composerModelFields(chat *Chat) (model, thinking string) {
	options := a.chatConfigOptions(chat)
	if option := modelOptionOf(options); option != nil {
		model = configChoiceName(option, option.CurrentValue)
	}
	if model == "" {
		if chat.Session != nil {
			model = T("Model")
		} else {
			model = chat.agentName()
		}
	}
	if option := thinkingOptionOf(options); option != nil {
		thinking = configChoiceName(option, option.CurrentValue)
	}
	if model == "" {
		model = T("Agent")
	}
	return model, thinking
}

// chipPanel styles a composer chip's popover as Popover does, then lines its
// right edge up with the chip's: a wide provider/model list grows to the left,
// away from Send.
func chipPanel(c *mui.Context, chip, panel mui.Element) {
	t := c.Theme()
	panel.AttachTo(chip, mui.AnchorBottomEnd, mui.AnchorTopEnd).
		MinWidth(chip.Bounds().W).
		Margin(t.Space(1), 0, 0, 0).
		Padding(t.Space(1)).
		Radius(t.Radius+2).
		Background(t.Background).
		Border(1, t.Border).
		Shadow(0, 6, 20, 0, mui.RGBA(0, 0, 0, 0.18))
}

func (a *App) modelPanel(c *mui.Context, chat *Chat) {
	options := a.chatConfigOptions(chat)
	option := modelOptionOf(options)
	thinking := thinkingOptionOf(options)
	// Some agents (Antigravity) report the session mode both as `modes` and
	// as a `mode` config option. The composer chip is the canonical control,
	// so drop the duplicate select from the Thinking column.
	extras := extraConfigOptionsOf(options)
	if modes, _ := a.chatModes(chat); len(modes) > 0 {
		extras = withoutModeOptions(extras)
	}
	locked := chat.ConfigBusy != "" || chat.Connecting || chat.Streaming || chat.Busy != ""
	configLocked := locked

	mui.Row(c).Height(252).Gap(1).Children(func() {
		a.modelColumn(c, T("Agent"), func(inner *mui.Context) {
			if len(a.Agents) == 0 {
				a.composerCaption(inner, T("No agents"))
				return
			}
			agentLocked := chat.Connecting || chat.Session != nil || chat.sleeping()
			for i, spec := range a.Agents {
				i, spec := i, spec
				selected := spec.ID == chat.Agent.ID
				item := a.modelItem(inner, spec.Name, selected, agentLocked)
				if item.Clicked() {
					chat.Agent = spec
					a.AgentIndex = i
					a.preferredAgentID = spec.ID
					chat.WorkspaceError = ""
					chat.ConnectError = ""
					// Model, thinking and mode belong to the previous agent;
					// offer this agent's last selection instead.
					chat.clearDraftConfig()
					a.restoreSelection(chat)
					a.probeAgentConfig(spec, false)
					a.persistSettings()
				}
			}
		})

		a.modelColumn(c, T("Provider"), func(inner *mui.Context) {
			providers := modelProviders(option)
			if chat.Session == nil && a.agentConfigBusy[chat.Agent.ID] {
				a.composerCaption(inner, T("Refreshing providers…"))
			}
			if len(providers) == 0 {
				label := T("Connect first")
				if chat.Session == nil {
					label = T("No options yet")
				}
				a.composerCaption(inner, label)
				return
			}
			current := chat.currentProvider(options)
			if !containsString(providers, current) {
				current = providers[0]
				chat.ModelProvider = current
			}
			for _, provider := range providers {
				provider := provider
				item := a.modelItem(inner, provider, provider == current, false)
				if item.Clicked() && provider != current {
					chat.ModelProvider = provider
				}
			}
		})

		a.modelColumn(c, T("Model"), func(inner *mui.Context) {
			if option == nil {
				label := T("No model option")
				if chat.Session == nil {
					label = T("No options yet")
				}
				a.composerCaption(inner, label)
				return
			}
			provider := chat.currentProvider(options)
			choices := modelChoices(option, provider)
			if len(choices) == 0 {
				a.composerCaption(inner, T("No models"))
				return
			}
			for _, choice := range choices {
				choice := choice
				selected := choice.Value == option.CurrentValue
				item := a.modelItem(inner, configChoiceName(option, choice.Value), selected, configLocked)
				if item.Clicked() && !selected {
					chat.ModelProvider = providerOf(choice.Value)
					if chat.ModelProvider == "" {
						chat.ModelProvider = provider
					}
					a.setConfigOption(option.ID, choice.Value)
				}
			}
		})

		a.modelColumn(c, T("Thinking"), func(inner *mui.Context) {
			if thinking == nil || len(thinking.Options) == 0 {
				label := T("No thinking options")
				if thinking == nil && chat.Session == nil {
					label = T("No options yet")
				} else if thinking != nil && chat.Session == nil {
					label = T("Connect to load levels")
					if a.agentConfigBusy[chat.Agent.ID] {
						label = T("Loading levels…")
					}
				}
				a.composerCaption(inner, label)
			} else {
				for _, choice := range thinking.Options {
					choice := choice
					selected := choice.Value == thinking.CurrentValue
					item := a.modelItem(inner, configChoiceName(thinking, choice.Value), selected, configLocked)
					if item.Clicked() && !selected {
						a.setConfigOption(thinking.ID, choice.Value)
					}
				}
			}
			for _, extra := range extras {
				extra := extra
				a.composerSectionLabel(inner, configOptionLabel(extra)).Padding(6, 4, 0, 4)
				for _, choice := range extra.Options {
					choice := choice
					selected := choice.Value == extra.CurrentValue
					item := a.modelItem(inner, configChoiceName(&extra, choice.Value), selected, configLocked)
					if item.Clicked() && !selected {
						a.setConfigOption(extra.ID, choice.Value)
					}
				}
			}
		})
	})
}

// withoutModeOptions drops config options that duplicate the session mode
// chip. Agents that expose ACP modes may also repeat them as a `mode` select;
// the chip is where the user changes them, so the panel hides the copy.
func withoutModeOptions(options []acp.ConfigOption) []acp.ConfigOption {
	out := make([]acp.ConfigOption, 0, len(options))
	for _, option := range options {
		if strings.EqualFold(option.ID, "mode") || strings.EqualFold(option.Category, "mode") {
			continue
		}
		out = append(out, option)
	}
	return out
}

// modelColumn is one column of the model panel. Its width follows its
// widest label, so the panel grows and shrinks with the agent's lists
// instead of reserving fixed space for short names.
func (a *App) modelColumn(c *mui.Context, title string, build func(*mui.Context)) {
	mui.Column(c).FillHeight().Gap(2).Padding(4, 4, 6, 4).Children(func() {
		a.composerSectionLabel(c, title).Padding(0, 4)
		mui.Scroll(c).Grow(1).Gap(1).Children(func() { build(c) })
	})
}

func (a *App) modelItem(c *mui.Context, label string, selected, disabled bool) mui.Element {
	t := c.Theme()
	item := mui.ButtonBase(c).FillWidth().Gap(4).Padding(3, 6).Radius(6).Justify(mui.Start).Disabled(disabled)
	fill := t.Background
	switch {
	case item.Pressed():
		fill = t.SurfacePressed
	case selected:
		fill = t.SurfaceHover
	case item.Hovered():
		fill = t.Surface
	}
	item.Background(fill).TextColor(controlTextColor(t.Text, fill))
	item.Children(func() {
		// The column is as wide as its content, so a long model name shows
		// in full instead of being cut with an ellipsis.
		mui.Text(c, label).FontSize(a.composerFont(10)).SingleLine()
		if selected {
			mui.Text(c, "✓").FontSize(a.composerFont(9)).TextColor(controlTextColor(t.Accent, fill))
		}
	})
	return item
}

// usageChip is the context ring, its share of the window and the session's
// token total: `2% · 3.2M`. The counters behind that number are not on the
// composer line any more; the chip's detail panel lists them while the
// pointer rests on it. An agent that reports session tokens without a
// context window still gets the chip, with the total alone and no ring.
func (a *App) usageChip(c *mui.Context, chat *Chat) {
	label, hasRing, ok := composerUsageLabel(chat)
	if !ok {
		return
	}
	t := c.Theme()
	pct, _ := usagePercent(chat.Usage)
	chip := a.composerControl(chipBase(c).Padding(3, 7)).Label(Tf("Context usage: %s", label))
	chip.Children(func() {
		if hasRing {
			ring := mui.Box(c).Size(14, 14)
			ring.Draw(func(p *mui.Painter, r mui.Rect) {
				drawUsageRing(p, r, pct, t.Border, t.Accent)
			})
		}
		mui.Text(c, label).FontSize(a.composerFont(9))
	})
	rows := usageDetailRows(chat)
	chip.Description(usageDetailLabel(rows))
	a.usageDetail(c, chip, rows)
}

// composerUsageLabel is the context chip's text, whether it carries the
// context ring, and false when the chat has neither usage nor tokens.
func composerUsageLabel(chat *Chat) (label string, hasRing, ok bool) {
	total := sessionTokenTotal(chat.Tokens)
	if chat.Usage == nil && total == "" {
		return "", false, false
	}
	label = total
	if chat.Usage != nil {
		pct, known := usagePercent(chat.Usage)
		percent := "—"
		if known {
			percent = fmt.Sprintf("%d%%", pct)
			// A 1M-token window with a short conversation rounds to 0%,
			// which looks like no context at all. Mark the non-zero sliver.
			if pct == 0 && chat.Usage.Used > 0 {
				percent = "<1%"
			}
		}
		label = percent
		if total != "" {
			label += " · " + total
		}
	}
	return label, chat.Usage != nil, true
}

// sessionTokenTotal is the session's total token count for the context chip,
// or empty when no report carried one.
func sessionTokenTotal(usage *acp.SessionUsage) string {
	total := sessionUsageTotal(usage)
	if total <= 0 {
		return ""
	}
	return formatCount(total)
}

// usageDetailRows lists the detail panel one row per counter, always in the
// same order: input, cache write, cache read, output, the context window and
// the spend. A counter the agent never reported is left out instead of shown
// as a zero, so the panel only carries numbers that mean something.
func usageDetailRows(chat *Chat) [][2]string {
	rows := make([][2]string, 0, 7)
	if usage := chat.Tokens; usage != nil {
		if usage.InputTokens > 0 {
			rows = append(rows, [2]string{T("Input"), formatCount(usage.InputTokens)})
		}
		if usage.CachedWriteTokens > 0 {
			rows = append(rows, [2]string{T("Cache write"), formatCount(usage.CachedWriteTokens)})
		}
		if usage.CachedReadTokens > 0 {
			rows = append(rows, [2]string{T("Cache read"), formatCount(usage.CachedReadTokens)})
		}
		if usage.OutputTokens > 0 {
			rows = append(rows, [2]string{T("Output"), formatCount(usage.OutputTokens)})
		}
		if usage.ThoughtTokens > 0 {
			rows = append(rows, [2]string{T("Thought"), formatCount(usage.ThoughtTokens)})
		}
		if total := sessionUsageTotal(usage); total > 0 {
			rows = append(rows, [2]string{T("Session total"), formatCount(total)})
		}
	}
	if usage := chat.Usage; usage != nil {
		rows = append(rows, [2]string{T("Context"), contextDetailValue(usage)})
		if cost := usage.Cost; cost != nil && cost.Amount > 0 {
			rows = append(rows, [2]string{T("Spend"), formatMoney(cost)})
		}
	}
	return rows
}

// contextDetailValue is a usage report as `20.4k / 1M (2%)`, and just the
// used count when the agent reported no window size.
func contextDetailValue(usage *acp.Usage) string {
	value := formatCount(usage.Used)
	if usage.Size <= 0 {
		return value
	}
	value += " / " + formatCount(usage.Size)
	pct, _ := usagePercent(usage)
	if pct == 0 && usage.Used > 0 {
		return value + " (<1%)"
	}
	return value + fmt.Sprintf(" (%d%%)", pct)
}

// usageDetailLabel is the chip's accessible description: the panel's rows on
// one line, with the chip's own title in front.
func usageDetailLabel(rows [][2]string) string {
	parts := make([]string, 0, len(rows))
	for _, row := range rows {
		parts = append(parts, row[0]+" "+row[1])
	}
	return Tf("Context usage: %s", strings.Join(parts, " · "))
}

// usageDetail shows the counters in a panel above the chip once the pointer
// rests on it, as a tooltip with a look of its own: the labels and the
// values line up in a column, which a one-line tip wrapping at the window
// edge cannot. The panel takes no input, so it never steals a press from the
// composer, and the chip's description carries the same lines for assistive
// technology.
func (a *App) usageDetail(c *mui.Context, chip mui.Element, rows [][2]string) {
	if len(rows) == 0 {
		return
	}
	labelWidth := a.usageLabelWidth(c, rows)
	mui.TooltipBase(c, chip, func(panel mui.Element) {
		t := c.Theme()
		panel.Padding(8, 10).Gap(3).Radius(t.Radius+2).
			Background(t.Background).Border(1, t.Border).
			Shadow(0, 6, 20, 0, mui.RGBA(0, 0, 0, 0.18)).
			AttachTo(chip, mui.AnchorTopEnd, mui.AnchorBottomEnd).
			MarginBottom(t.Space(1))
		panel.Children(func() {
			for _, row := range rows {
				mui.Row(c).FillWidth().Gap(10).AlignItems(mui.Center).Children(func() {
					mutedText(c, row[0], a.composerFont(9)).Width(labelWidth).Shrink(0).SingleLine()
					mui.Text(c, row[1]).FontSize(a.composerFont(9)).Grow(1).SingleLine()
				})
			}
		})
	})
}

// usageLabelWidth is the label column of the detail panel, measured from the
// widest label so a larger composer font widens it with the text.
func (a *App) usageLabelWidth(c *mui.Context, rows [][2]string) float32 {
	var width float32
	for _, row := range rows {
		w, _ := c.MeasureText(0, mui.Span{Text: row[0], Size: a.composerFont(9)})
		width = max(width, w)
	}
	return width + 2
}

func usagePercent(usage *acp.Usage) (int, bool) {
	if usage == nil || usage.Size <= 0 {
		return 0, false
	}
	pct := int(math.Round(float64(usage.Used) / float64(usage.Size) * 100))
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	return pct, true
}

func drawUsageRing(p *mui.Painter, r mui.Rect, percent int, track, fill mui.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	radius := min(r.W, r.H)/2 - 1.5
	p.StrokePath((&mui.Path{}).Circle(cx, cy, radius), 2, track)
	if percent <= 0 {
		return
	}
	steps := max(4, percent)
	path := &mui.Path{}
	for i := 0; i <= steps; i++ {
		angle := -math.Pi/2 + 2*math.Pi*float64(percent)/100*float64(i)/float64(steps)
		x := cx + radius*float32(math.Cos(angle))
		y := cy + radius*float32(math.Sin(angle))
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	p.StrokePath(path, 2, fill)
}

func (a *App) sendButton(c *mui.Context, chat *Chat) {
	var (
		button   mui.Element
		disabled bool
	)
	if chat.Streaming {
		button = a.composerControl(dangerButton(c, T("Stop")))
		disabled = chat.Cancelling
	} else {
		button = a.composerControl(primaryButton(c, T("Send")))
		disabled = !chat.canSend() || !chat.hasPrompt()
	}
	button.FontSize(a.composerFont(10)).Bold().Disabled(disabled)
	if button.Clicked() {
		if chat.Streaming {
			a.stop()
		} else {
			a.send()
		}
	}
}

// commandOpen reports whether the slash-command list should be shown above
// the composer.
func (a *App) commandOpen(chat *Chat) bool {
	if chat == nil || !chat.canType() || len(chat.Commands) == 0 {
		return false
	}
	if !strings.HasPrefix(chat.Input, "/") {
		return false
	}
	return !strings.ContainsAny(chat.Input[1:], " \t\n")
}

func (a *App) commandPalette(c *mui.Context, chat *Chat) {
	t := c.Theme()
	query := strings.ToLower(strings.TrimPrefix(chat.Input, "/"))
	var matches []acp.AvailableCommand
	for _, command := range chat.Commands {
		if query == "" || strings.HasPrefix(strings.ToLower(command.Name), query) {
			matches = append(matches, command)
		}
	}
	if len(matches) == 0 {
		return
	}
	mui.Row(c).Padding(0, 16, 6, 16).Children(func() {
		mui.Column(c).Width(commandPanelWidth).MaxHeight(300).Gap(2).Padding(4).
			Radius(10).Background(t.Background).Border(1, t.Border).
			Children(func() {
				mui.Scroll(c).MaxHeight(280).Gap(1).Children(func() {
					for _, command := range matches {
						command := command
						item := mui.ButtonBase(c).FillWidth().Gap(8).Padding(4, 8).Radius(6)
						item.Children(func() {
							mui.Text(c, "/"+command.Name).FontSize(a.composerFont(11)).Bold().Shrink(0)
							if command.Description != "" {
								mutedText(c, truncate(command.Description, 90), a.composerFont(9)).Grow(1).SingleLine()
							} else {
								mui.Spacer(c)
							}
							if command.Input != nil && command.Input.Hint != "" {
								mutedText(c, command.Input.Hint, a.composerFont(9))
							}
						})
						if item.Clicked() {
							acceptCommand(chat, command)
						}
					}
				})
			})
	})
}

func acceptCommand(chat *Chat, command acp.AvailableCommand) {
	chat.Input = "/" + command.Name
	if command.Input != nil {
		chat.Input += " "
	}
}

// chatConfigOptions returns the config options to draw: the live session's
// while connected, otherwise the discovery cache of the chat's agent. A draft
// model pick uses the per-model cache, because ACP reports thinking levels
// only for the session's current model. Draft picks are applied on top so the
// panel shows what Connect will send.
func (a *App) chatConfigOptions(chat *Chat) []acp.ConfigOption {
	if chat == nil {
		return nil
	}
	if chat.Session != nil {
		return chat.Info.ConfigOptions
	}
	cached := a.AgentConfigs[chat.Agent.ID]
	if chat.sleeping() || len(cached) == 0 {
		// A sleeping chat still has a real session, so its own last config is
		// authoritative; the agent cache may belong to another chat.
		cached = chat.Info.ConfigOptions
	}
	if len(cached) == 0 {
		return chat.Info.ConfigOptions
	}
	model := acp.ModelOption(cached)
	modelValue := ""
	if model != nil {
		modelValue = model.CurrentValue
		if pending, ok := chat.PendingConfig[model.ID]; ok && configHasChoice(*model, pending) {
			modelValue = pending
		}
	}
	// The discovery cache belongs to one model. A draft pick for another
	// model must not keep its thinking tiers: use the cached snapshot for the
	// picked model when the startup sweep already read it, and hide the
	// levels otherwise.
	staleThinking := model != nil && modelValue != "" && modelValue != model.CurrentValue
	if len(chat.PendingConfig) == 0 && !staleThinking {
		return cached
	}
	out := copyConfigOptions(cached)
	if staleThinking {
		if snapshot := a.modelConfigOptions(chat.Agent.ID, modelValue); len(snapshot) > 0 {
			out = configOptionsForModel(snapshot, cached, modelValue)
		} else if thinking := acp.ThinkingOption(out); thinking != nil {
			thinking.CurrentValue = ""
			thinking.Options = nil
		}
	}
	for i := range out {
		if value, ok := chat.PendingConfig[out[i].ID]; ok && configHasChoice(out[i], value) {
			out[i].CurrentValue = value
		}
	}
	return out
}

func configHasChoice(option acp.ConfigOption, value string) bool {
	for _, choice := range option.Options {
		if choice.Value == value {
			return true
		}
	}
	return false
}

// modelOptionOf is the config option that selects the model.
func modelOptionOf(options []acp.ConfigOption) *acp.ConfigOption {
	return acp.ModelOption(options)
}

// thinkingOptionOf is the config option that selects reasoning effort.
func thinkingOptionOf(options []acp.ConfigOption) *acp.ConfigOption {
	return acp.ThinkingOption(options)
}

func extraConfigOptionsOf(options []acp.ConfigOption) []acp.ConfigOption {
	model := modelOptionOf(options)
	thinking := thinkingOptionOf(options)
	var extras []acp.ConfigOption
	for _, option := range options {
		if len(option.Options) == 0 || (option.Type != "" && option.Type != "select") {
			continue
		}
		if model != nil && option.ID == model.ID {
			continue
		}
		if thinking != nil && option.ID == thinking.ID {
			continue
		}
		extras = append(extras, option)
	}
	return extras
}

func (c *Chat) currentProvider(options []acp.ConfigOption) string {
	if c == nil {
		return ""
	}
	if c.ModelProvider != "" {
		return c.ModelProvider
	}
	option := modelOptionOf(options)
	if option == nil {
		return ""
	}
	return providerOf(option.CurrentValue)
}

func modelProviders(option *acp.ConfigOption) []string {
	if option == nil {
		return nil
	}
	var providers []string
	for _, choice := range option.Options {
		provider := providerOf(choice.Value)
		if provider == "" {
			provider = "Models"
		}
		if !containsString(providers, provider) {
			providers = append(providers, provider)
		}
	}
	return providers
}

func modelChoices(option *acp.ConfigOption, provider string) []acp.ConfigOptionValue {
	if option == nil {
		return nil
	}
	var choices []acp.ConfigOptionValue
	for _, choice := range option.Options {
		valueProvider := providerOf(choice.Value)
		if valueProvider == "" {
			valueProvider = "Models"
		}
		if provider == "" || valueProvider == provider {
			choices = append(choices, choice)
		}
	}
	return choices
}

func providerOf(value string) string {
	if idx := strings.IndexAny(value, "/:"); idx > 0 {
		return value[:idx]
	}
	return ""
}

// configChoiceName is the label of one choice. pi-acp names its thought_level
// choices "Thinking: high", which repeats the column the client draws them in
// and the chip that already reads "model · high"; the redundant prefix is
// stripped here so pi lines up with the agents that send a bare "High". An
// option that carries nothing but the prefix falls back to the raw value.
func configChoiceName(option *acp.ConfigOption, value string) string {
	if option == nil {
		return value
	}
	for _, choice := range option.Options {
		if choice.Value == value {
			name := firstNonEmpty(choice.Name, choice.Value)
			if acp.IsThinkingOption(*option) {
				name = thinkingChoiceLabel(name, value)
			}
			return name
		}
	}
	return value
}

// thinkingChoiceLabel drops the "Thinking:" / "Thinking " prefix an agent put
// in front of a reasoning level. Only a real separator counts, so a level that
// happens to start with the same letters is kept as is. A label that carries
// nothing but the prefix falls back to the value it names.
func thinkingChoiceLabel(name, value string) string {
	const prefix = "thinking"
	trimmed := strings.TrimSpace(name)
	if len(trimmed) <= len(prefix) || !strings.EqualFold(trimmed[:len(prefix)], prefix) {
		return name
	}
	rest := trimmed[len(prefix):]
	if rest[0] != ':' && rest[0] != ' ' {
		return name
	}
	rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
	if rest == "" {
		return value
	}
	return rest
}

func configOptionLabel(option acp.ConfigOption) string {
	return firstNonEmpty(option.Name, option.ID)
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// canAttach reports whether images can be added to the draft.
func (c *Chat) canAttach() bool {
	if c == nil || c.Closed || c.Connecting || c.Busy != "" {
		return false
	}
	if c.Session == nil {
		return true
	}
	return c.Info.AgentCapabilities.PromptCapabilities.Image &&
		c.Info.SessionID != ""
}

// canType reports whether the composer accepts text. Drafts type before
// their first connect; sending connects and then submits.
func (c *Chat) canType() bool {
	return c != nil && !c.Closed && !c.Connecting && c.Busy == ""
}

func (c *Chat) canSend() bool {
	if c == nil || c.Closed || c.Connecting || c.Streaming || c.Busy != "" || c.ConfigBusy != "" {
		return false
	}
	if c.Session == nil {
		return c.Agent.ID != ""
	}
	return c.Info.SessionID != ""
}

func (c *Chat) hasPrompt() bool {
	return c != nil && (strings.TrimSpace(c.Input) != "" || len(c.Attachments) > 0)
}
