package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
	"github.com/reed/acp-gui/internal/settings"
)

func chatButtonsTestThemes(t *testing.T, test func(*testing.T, *mui.Theme)) {
	t.Helper()
	for _, variant := range []struct {
		family string
		dark   bool
	}{{ThemeDefault, false}, {ThemeNord, true}} {
		t.Run(fmt.Sprintf("%s/dark=%v", variant.family, variant.dark), func(t *testing.T) {
			family, _ := themeFamilyByID(variant.family)
			test(t, themePreview(family, variant.dark))
		})
	}
}

func chatButtonsTestStates(t *testing.T, tt *mui.Tester, label string, check func(buttonState, mui.Rect)) {
	t.Helper()
	r := buttonTestRect(t, tt, label)
	for _, state := range []buttonState{buttonNormal, buttonHover, buttonPressed} {
		switch state {
		case buttonNormal:
			tt.Move(0, 0)
		case buttonHover:
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
		case buttonPressed:
			tt.Press(r.X+r.W/2, r.Y+r.H/2)
		}
		tt.Frame()
		if got := buttonTestRect(t, tt, label); got != r {
			t.Fatalf("%s/state=%d changed geometry: %v -> %v", label, state, r, got)
		}
		check(state, r)
	}
	tt.CancelPress()
	tt.Move(0, 0)
	tt.Frame()
}

func chatButtonsTestColors(t *testing.T, tt *mui.Tester, r mui.Rect, colors buttonColors, host mui.Color) {
	t.Helper()
	buttonTestPixel(t, buttonTestFillPixel(tt, r), colors.fill, "control fill")
	// MyGo snaps borders to device pixels; layout bounds can be fractional.
	border := tt.Image().RGBAAt(int(r.X+r.W/2), int(math.Round(float64(r.Y))))
	buttonTestPixel(t, border, colors.outline, "1 DIP control outline")
	buttonTestRequireContrast(t, "rendered outline/host", buttonTestPixelColor(border), host, 3)
	buttonTestRequireContrast(t, "control ink/fill", colors.ink, colors.fill, 4.5)
}

func chatButtonsTestTextInk(t *testing.T, tt *mui.Tester, label string, fill mui.Color, minimum float64) {
	t.Helper()
	r := buttonTestRect(t, tt, label)
	// The shared sampler excludes an 8 DIP outline gutter. Text bounds have
	// no outline, so expand only the sampling rectangle to cover the glyphs.
	r.X, r.Y, r.W, r.H = r.X-8, r.Y-8, r.W+16, r.H+16
	if peak := buttonTestPeakInk(tt.Image(), r, fill); peak+1e-9 < minimum {
		t.Errorf("%q: rendered content contrast %.4f < %.1f", label, peak, minimum)
	}
}

func TestChatButtonsSidebarFooterStatesAndFootprint(t *testing.T) {
	chatButtonsTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app := &App{}
		settingsClicks, usageClicks := 0, 0
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Gap(2).AlignItems(mui.Start).Background(theme.Surface).Children(func() {
				app.sidebarFooterButton(c, settingsIcon, "Settings", func() { settingsClicks++ })
				app.sidebarFooterButton(c, chartColumnIcon, "Usage", func() { usageClicks++ })
				buttonBase(c, "Old footer").Padding(5, 7).Children(func() { mui.Icon(c, settingsIcon).Size(14, 14) })
			})
		}, 140, 140)
		original := buttonTestRect(t, tt, "Old footer")
		for _, label := range []string{"Settings", "Usage"} {
			chatButtonsTestStates(t, tt, label, func(state buttonState, r mui.Rect) {
				if r.W != 28 || r.H != 24 || r.W != original.W || r.H != original.H {
					t.Errorf("%s footprint %v, original %v; want 28 × 24", label, r, original)
				}
				colors := quietButtonColors(theme, theme.Surface, state, false)
				chatButtonsTestColors(t, tt, r, colors, theme.Surface)
				if peak := buttonTestPeakInk(tt.Image(), r, colors.fill); peak < 4.5 {
					t.Errorf("%s icon does not inherit readable ink: %.4f", label, peak)
				}
			})
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
		}
		if settingsClicks != 1 || usageClicks != 1 {
			t.Fatalf("footer callbacks: settings=%d usage=%d", settingsClicks, usageClicks)
		}
	})
}

func TestChatButtonsConversationMenuCompositeAndDanger(t *testing.T) {
	chatButtonsTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		for _, state := range []chatRowState{chatRowSelected, chatRowFinished} {
			t.Run(fmt.Sprintf("row=%d", state), func(t *testing.T) {
				chat := &Chat{Title: "Contrast conversation", Connecting: true, Unread: state == chatRowFinished}
				app := &App{Chats: []*Chat{chat}}
				tt := mui.NewTester(func(c *mui.Context) {
					c.SetTheme(theme)
					mui.Column(c).Fill().Padding(16).Background(theme.Surface).Children(func() {
						app.conversationRow(c, chat)
					})
				}, 360, 240)
				label := "Conversation actions for Contrast conversation"
				host := chatRowBackground(theme, state).Over(theme.Surface)
				chatButtonsTestStates(t, tt, label, func(s buttonState, r mui.Rect) {
					colors := quietButtonColorsOn(theme, host, theme.Surface, s, false)
					buttonTestPixel(t, buttonTestFillPixel(tt, r), colors.fill, "menu fill over sidebar Surface")
					// The compact ellipsis's curved edge has no fully covered top
					// pixel; the wider danger action below checks rendered outlines.
					buttonTestRequireContrast(t, "menu outline/host", colors.outline, host, 3)
					buttonTestRequireContrast(t, "menu ink/fill", colors.ink, colors.fill, 4.5)
				})
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				chatButtonsTestStates(t, tt, "Force stop", func(s buttonState, r mui.Rect) {
					chatButtonsTestColors(t, tt, r, dangerButtonColors(theme, theme.Background, s, false), theme.Background)
				})
				if err := tt.Click("Force stop"); err != nil {
					t.Fatal(err)
				}
				if !app.ForceStopOpen || app.ForceStopChat != chat || chat.MenuOpen {
					t.Fatal("danger action no longer opens the existing confirmation")
				}
			})
		}
	})
}

// Exercise the real sidebar, not a fixture that paints the menu's nominal
// tint as its container. conversationRow's menu is a sibling of the tinted
// conversation button; the pixels outside its outline are sidebar Surface.
func TestChatButtonsConversationMenuActualSidebarBoundary(t *testing.T) {
	previous := i18n.Language()
	i18n.Set(i18n.English)
	t.Cleanup(func() { i18n.Set(previous) })
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			for _, hc := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/dark=%v/high-contrast=%v", family.id, dark, hc), func(t *testing.T) {
					theme := themePreview(family, dark)
					applyPreferences(theme, mui.Preferences{HighContrast: hc}, false)
					app := &App{Workspaces: []string{"/workspace"}, injectedAgents: true}
					for index, title := range []string{"Selected", "Finished", "Idle"} {
						app.Chats = append(app.Chats, &Chat{ID: index + 1, Workspace: "/workspace", Title: title,
							Agent: agent.LaunchSpec{ID: agent.PiID}, Unread: title == "Finished"})
					}
					tt := mui.NewTesterWith(func(c *mui.Context) {
						c.SetTheme(theme)
						mui.Row(c).Fill().Children(func() { app.sidebar(c) })
					}, 900, 380, mui.TesterOptions{Preferences: mui.Preferences{HighContrast: hc}})
					var normalFills []mui.Color
					for _, title := range []string{"Selected", "Finished", "Idle"} {
						var lastFill mui.Color
						chatButtonsTestStates(t, tt, "Conversation actions for "+title, func(state buttonState, r mui.Rect) {
							img := tt.Image()
							// Sample the vertical midpoint and its actual adjacent exterior,
							// avoiding ellipsis glyphs. Continuous corners can still slightly
							// antialias this compact edge; its rendered exterior contrast,
							// not an assumed nominal tint, is the boundary under review.
							x := int(math.Round(float64(r.X + r.W)))
							y := int(r.Y + r.H/2)
							outside := img.RGBAAt(x+1, y)
							outline := img.RGBAAt(x-1, y)
							fill := buttonTestPixelColor(img.RGBAAt(int(r.X+2), y))
							buttonTestPixel(t, outside, theme.Surface, "actual menu exterior is sidebar Surface")
							minimum := 3.0
							if hc {
								minimum = 3.5
							}
							label := fmt.Sprintf("%s/state=%d", title, state)
							buttonTestRequireContrast(t, label+"/actual outline-exterior", buttonTestPixelColor(outline), buttonTestPixelColor(outside), minimum)
							if state == buttonNormal {
								normalFills = append(normalFills, fill)
								if fill == buttonTestPixelColor(outside) {
									t.Errorf("%s: normal menu has no light fill", label)
								}
							} else if delta := max(absButtonByte(fill.R, lastFill.R), absButtonByte(fill.G, lastFill.G), absButtonByte(fill.B, lastFill.B)); delta < 4 {
								t.Errorf("%s: actual state fill changed by only %d levels: %v -> %v", label, delta, lastFill, fill)
							}
							lastFill = fill
						})
					}
					if normalFills[0] == normalFills[2] || normalFills[1] == normalFills[2] {
						t.Error("selected/finished menu lost the row's persistent tint")
					}
					const selected = "Conversation actions for Selected"
					for step := 0; step < 16 && !tt.Focused(selected); step++ {
						tt.Key(0, mui.KeyTab)
					}
					if !tt.Focused(selected) {
						t.Fatal("keyboard cannot reach the actual sidebar menu")
					}
					r := buttonTestRect(t, tt, selected)
					x, y := int(math.Round(float64(r.X+r.W))), int(r.Y+r.H/2)
					img := tt.Image()
					outside := img.RGBAAt(x+5, y)
					buttonTestPixel(t, outside, theme.Surface, "actual exterior beyond keyboard ring")
					buttonTestRequireContrast(t, "actual sidebar keyboard focus", buttonTestPixelColor(img.RGBAAt(x+2, y)), buttonTestPixelColor(outside), 3)
					tt.SetWindowActive(false)
					buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+2), y), normalFills[0], "inactive menu keeps its selected tint")
					if buttonTestRect(t, tt, selected) != r {
						t.Error("keyboard/inactive sidebar menu changed geometry")
					}
				})
			}
		}
	}
}

func TestChatButtonsAutoApproveStatesAndSwitch(t *testing.T) {
	chatButtonsTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app := &App{}
		chat := &Chat{Agent: agent.LaunchSpec{ID: agent.AgyID}}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Gap(8).AlignItems(mui.Start).Background(theme.Surface).Children(func() {
				app.autoApproveChip(c, chat)
				app.composerControl(buttonBase(c, "Old auto-approve").Padding(3, 7).Gap(3)).Children(func() {
					mui.Box(c).Size(20, 11)
					mui.Text(c, "Auto-approve").FontSize(9).SingleLine().Shrink(0)
				})
			})
		}, 260, 140)
		original := buttonTestRect(t, tt, "Old auto-approve")
		for _, on := range []bool{false, true} {
			chat.AutoApprove = on
			tt.Frame()
			label := "Auto-approve permissions: Off"
			if on {
				label = "Auto-approve permissions: On"
			}
			chatButtonsTestStates(t, tt, label, func(state buttonState, r mui.Rect) {
				colors := quietButtonColors(theme, theme.Surface, state, false)
				if on {
					colors = accentButtonColors(theme, theme.Surface, state, false)
				}
				chatButtonsTestColors(t, tt, r, colors, theme.Surface)
				// A 9 DIP glyph may have no fully covered pixels when repaired
				// ink is near 4.5. The switch track below samples that ink exactly.
				chatButtonsTestTextInk(t, tt, "Auto-approve", colors.fill, 3)
				if r.W != original.W || r.H != original.H || r.H != composerControlHeight {
					t.Errorf("switch footprint %v, original %v", r, original)
				}
				left, right := colors.fill, colors.ink.Over(colors.fill)
				if on {
					left, right = right, left
				}
				img := tt.Image()
				buttonTestPixel(t, img.RGBAAt(int(r.X+12), int(r.Y+r.H/2)), left, "left thumb/track")
				buttonTestPixel(t, img.RGBAAt(int(r.X+22), int(r.Y+r.H/2)), right, "right thumb/track")
				if info, ok := tt.AccessByRole(mui.RoleSwitch, label); !ok || info.Checked != on {
					t.Errorf("switch semantics: %+v, found=%v; want checked=%v", info, ok, on)
				}
			})
		}
		if err := tt.Click("Auto-approve permissions: On"); err != nil {
			t.Fatal(err)
		}
		if chat.AutoApprove {
			t.Fatal("click did not turn auto-approve off")
		}
		tt.Key(0, mui.KeySpace)
		if !chat.AutoApprove || !app.lastSelections[agent.AgyID].AutoApprove {
			t.Fatal("Space did not turn auto-approve on through the existing setter")
		}
		tt.SetWindowActive(false)
		tt.Move(0, 0)
		tt.Frame()
		r := buttonTestRect(t, tt, "Auto-approve permissions: On")
		chatButtonsTestColors(t, tt, r, accentButtonColors(theme, theme.Surface, buttonNormal, false), theme.Surface)
		chat.taskActive = true
		tt.Frame()
		_ = tt.Click("Auto-approve permissions: On")
		tt.Key(0, mui.KeySpace)
		if info, ok := tt.AccessByRole(mui.RoleSwitch, "Auto-approve permissions: On"); !ok || !info.Disabled || !info.Checked || !chat.AutoApprove {
			t.Fatal("task-owned switch lost its disabled/checked state or accepted input")
		}
	})
}

func TestChatButtonsQuestionWrapContrastAndClick(t *testing.T) {
	chatButtonsTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		const label = "Retry with the local patch and verify that the globally installed CLI still works after restarting the app"
		const description = "Apply the local patch, restart the application to verify the change, and keep the patch synchronized with future CLI upgrades. Preserve the existing workspace and conversation while checking the complete result."
		input, err := json.Marshal(askQuestionInput{Question: "Which approach should we use?", Options: []string{label, "Keep the current setup"}})
		if err != nil {
			t.Fatal(err)
		}
		chat := &Chat{}
		prompt := &permissionPrompt{
			Chat: chat, result: make(chan acp.RequestPermissionResult, 1),
			Request: session.PermissionRequest{
				ToolCall: session.ToolCall{Kind: "other", RawInput: input},
				Options: []acp.PermissionOption{
					{OptionID: "option_0", Name: label + ": " + description, Kind: "allow_once"},
					{OptionID: "option_1", Name: "Keep the current setup", Kind: "allow_once"},
				},
			},
		}
		app := &App{Chats: []*Chat{chat}, Permission: prompt, PermissionOpen: true}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Children(func() { app.questionPanel(c, chat) })
		}, 420, 460)
		short := buttonTestRect(t, tt, "Keep the current setup")
		chatButtonsTestStates(t, tt, label, func(state buttonState, r mui.Rect) {
			colors := quietButtonColors(theme, theme.Surface, state, false)
			chatButtonsTestColors(t, tt, r, colors, theme.Surface)
			chatButtonsTestTextInk(t, tt, description, colors.fill, 4.5)
			detail := buttonTestRect(t, tt, description)
			if detail.H < 20 || r.H <= short.H || detail.X < r.X || detail.X+detail.W > r.X+r.W || detail.Y+detail.H > r.Y+r.H {
				t.Errorf("long answer no longer wraps within its clickable row: detail=%v row=%v short=%v", detail, r, short)
			}
		})
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		select {
		case result := <-prompt.result:
			if result != acp.SelectedPermission("option_0") || app.Permission != nil || app.PermissionOpen {
				t.Fatalf("question result/state: %+v, prompt=%v open=%v", result, app.Permission, app.PermissionOpen)
			}
		default:
			t.Fatal("long answer did not return its original option id")
		}
	})
}

func TestChatButtonsChineseLongAnswerAtFontScales(t *testing.T) {
	previous := i18n.Language()
	i18n.Set(i18n.Chinese)
	t.Cleanup(func() { i18n.Set(previous) })
	chatButtonsTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		for _, scale := range []int{80, 100, 150} {
			t.Run(fmt.Sprintf("font=%d%%", scale), func(t *testing.T) {
				const label = "应用本地补丁，并在重新启动应用后验证全局安装的 CLI 仍然正常工作，同时保留当前工作区和对话"
				const detail = "为保证兼容性，请检查本地适配器、权限确认、重试和取消操作，保留原有模型设置，并在将来升级命令行工具后同步验证补丁。"
				input, err := json.Marshal(askQuestionInput{Question: "请选择下一步方案", Options: []string{label, "保持当前设置"}})
				if err != nil {
					t.Fatal(err)
				}
				chat := &Chat{}
				prompt := &permissionPrompt{Chat: chat, result: make(chan acp.RequestPermissionResult, 1),
					Request: session.PermissionRequest{ToolCall: session.ToolCall{Kind: "other", RawInput: input},
						Options: []acp.PermissionOption{{OptionID: "option_0", Name: label + ": " + detail, Kind: "allow_once"},
							{OptionID: "option_1", Name: "保持当前设置", Kind: "allow_once"}}}}
				app := &App{Chats: []*Chat{chat}, Permission: prompt, PermissionOpen: true, Fonts: settings.Fonts{Composer: scale}}
				tt := mui.NewTester(func(c *mui.Context) {
					c.SetTheme(theme)
					mui.Column(c).Fill().Padding(16).Children(func() { app.questionPanel(c, chat) })
				}, 420, 460)
				short := buttonTestRect(t, tt, "保持当前设置")
				chatButtonsTestStates(t, tt, label, func(_ buttonState, r mui.Rect) {
					text := buttonTestRect(t, tt, detail)
					if r.H <= short.H || text.H < app.composerFont(9)*2 || text.X < r.X || text.X+text.W > r.X+r.W || text.Y+text.H > r.Y+r.H {
						t.Errorf("Chinese answer no longer wraps within its button: detail=%v row=%v short=%v", text, r, short)
					}
				})
				if !tt.HasText(label) || !tt.HasText(detail) {
					t.Fatal("styling changed the agent-provided Chinese answer text")
				}
			})
		}
	})
}

func TestChatButtonsInheritedChipInkAndLightweightList(t *testing.T) {
	chatButtonsTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		// Explicit muted child colors must not bypass the chip's safe ink.
		theme.TextMuted = theme.Surface
		app := &App{}
		chat := &Chat{Agent: agent.LaunchSpec{ID: agent.PiID}, Info: session.Info{ConfigOptions: draftConfigOptions("demo/small", []string{"medium"}, "medium")}}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Gap(8).AlignItems(mui.Start).Background(theme.Surface).Children(func() {
				app.modelChip(c, chat)
				app.subagentModelChip(c, chat)
				input := mui.TextAreaBase(c, &chat.Input).Height(24)
				app.quickMessageButton(c, chat, input)
				app.modelItem(c, "List choice", false, false).Label("Model list row")
			})
		}, 360, 260)
		chatButtonsTestStates(t, tt, "Agent and model: demo/small · medium", func(state buttonState, _ mui.Rect) {
			chatButtonsTestTextInk(t, tt, "· medium", quietButtonColors(theme, theme.Background, state, false).fill, 4.5)
		})
		chatButtonsTestStates(t, tt, "Subagent model: inherit", func(state buttonState, _ mui.Rect) {
			chatButtonsTestTextInk(t, tt, "Subagent: inherit", quietButtonColors(theme, theme.Background, state, false).fill, 4.5)
		})
		chatButtonsTestStates(t, tt, "Open quick message list", func(state buttonState, r mui.Rect) {
			colors := quietButtonColors(theme, theme.Background, state, false)
			if peak := buttonTestPeakInk(tt.Image(), r, colors.fill); peak < 4.5 {
				t.Errorf("quick-message icon bypasses inherited ink: %.4f", peak)
			}
		})
		chatButtonsTestStates(t, tt, "Model list row", func(state buttonState, r mui.Rect) {
			fill := []mui.Color{theme.Background, theme.Surface, theme.SurfacePressed}[state]
			buttonTestPixel(t, buttonTestFillPixel(tt, r), fill, "lightweight list state")
			buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+r.W/2), int(r.Y)), fill, "list still has no outline")
		})
	})
}
