package ui

import (
	"fmt"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/git"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/usage"
)

func panelsButtonTestThemes(t *testing.T, test func(*testing.T, *mui.Theme)) {
	t.Helper()
	previous := i18n.Language()
	i18n.Set(i18n.English)
	t.Cleanup(func() { i18n.Set(previous) })
	chatButtonsTestThemes(t, test)
}

func panelsButtonTestChoice(t *testing.T, tt *mui.Tester, label string, role mui.Role, selected bool) {
	t.Helper()
	info, ok := tt.AccessByRole(role, label)
	// MyGo exposes radio choice as Checked, tab choice as Selected.
	checked, chosen := selected && role == mui.RoleRadio, selected && role == mui.RoleTab
	if !ok || info.Name != label || info.Checked != checked || info.Selected != chosen || info.Mixed {
		t.Fatalf("%q choice: %+v, found=%v; want checked=%v selected=%v", label, info, ok, checked, chosen)
	}
}

func TestPanelsButtonStyleChoicesStatesAndFootprints(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app := &App{Appearance: AppearanceLight, Language: i18n.English, UsageTab: usageTabGroups}
		app.Usage.Period = usage.PeriodMonth
		fixtures := []struct {
			label    string
			selected bool
			role     mui.Role
			py, px   float32 // original padding, before the 1 DIP outline
			build    func(*mui.Context)
		}{
			{"Light", true, mui.RoleRadio, 4, 6, func(c *mui.Context) { app.appearanceChoice(c, AppearanceLight, "Light") }},
			{"Dark", false, mui.RoleRadio, 4, 6, func(c *mui.Context) { app.appearanceChoice(c, AppearanceDark, "Dark") }},
			{"English", true, mui.RoleRadio, 4, 6, func(c *mui.Context) { app.languageChoice(c, i18n.English, "English") }},
			{"简体中文", false, mui.RoleRadio, 4, 6, func(c *mui.Context) { app.languageChoice(c, i18n.Chinese, "简体中文") }},
			{"Gemini compatible", true, mui.RoleRadio, 4, 6, func(c *mui.Context) {
				app.agyProviderChoice(c, "protocol", string(agyprovider.ProtocolGemini), "Gemini compatible")
			}},
			{"OpenAI compatible", false, mui.RoleRadio, 4, 6, func(c *mui.Context) {
				app.agyProviderChoice(c, "protocol", string(agyprovider.ProtocolOpenAI), "OpenAI compatible")
			}},
			{"This month", true, mui.RoleRadio, 4, 8, func(c *mui.Context) { app.usagePeriodButton(c, usage.PeriodMonth) }},
			{"This year", false, mui.RoleRadio, 4, 8, func(c *mui.Context) { app.usagePeriodButton(c, usage.PeriodYear) }},
			{"Model groups", true, mui.RoleTab, 5, 10, func(c *mui.Context) { app.usageTabButton(c, usageTabGroups, "Model groups") }},
			{"Model assignments", false, mui.RoleTab, 5, 10, func(c *mui.Context) { app.usageTabButton(c, usageTabAssignments, "Model assignments") }},
		}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Gap(6).AlignItems(mui.Start).Background(theme.Background).Children(func() {
				for _, fixture := range fixtures {
					mui.Row(c).Key(fixture.label).Gap(12).AlignItems(mui.Center).Children(func() {
						fixture.build(c)
						buttonBase(c, "Original "+fixture.label).Padding(fixture.py, fixture.px).Children(func() {
							mui.Text(c, fixture.label).FontSize(11)
						})
					})
				}
			})
		}, 520, 460)
		for _, active := range []bool{true, false} {
			tt.SetWindowActive(active)
			for _, fixture := range fixtures {
				chatButtonsTestStates(t, tt, fixture.label, func(state buttonState, r mui.Rect) {
					colors := quietButtonColors(theme, theme.Background, state, false)
					if fixture.selected {
						colors = accentButtonColors(theme, theme.Background, state, false)
					}
					chatButtonsTestColors(t, tt, r, colors, theme.Background)
					if peak := buttonTestPeakInk(tt.Image(), r, colors.fill); peak < 3 {
						t.Errorf("%s: small-label ink contrast %.4f < 3", fixture.label, peak)
					}
					original := buttonTestRect(t, tt, "Original "+fixture.label)
					if r.W != original.W || r.H != original.H {
						t.Errorf("%s/active=%v: footprint %v, original %v", fixture.label, active, r, original)
					}
					panelsButtonTestChoice(t, tt, fixture.label, fixture.role, fixture.selected)
				})
			}
		}
		app.UsageHover, app.UsageChartIndex, app.UsageRow = "old", 4, "old"
		for _, action := range []struct {
			label, previous string
			role            mui.Role
			changed         func() bool
		}{
			{"Dark", "Light", mui.RoleRadio, func() bool { return app.Appearance == AppearanceDark }},
			{"OpenAI compatible", "Gemini compatible", mui.RoleRadio, func() bool { return app.AgyProviderDraft.Protocol == agyprovider.ProtocolOpenAI }},
			{"This year", "This month", mui.RoleRadio, func() bool {
				return app.Usage.Period == usage.PeriodYear && app.UsageHover == "" && app.UsageChartIndex == -1 && app.UsageRow == ""
			}},
			{"Model assignments", "Model groups", mui.RoleTab, func() bool { return app.UsageTab == usageTabAssignments }},
			{"简体中文", "English", mui.RoleRadio, func() bool { return app.Language == i18n.Chinese }},
		} {
			if err := tt.Click(action.label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !action.changed() {
				t.Fatalf("%s did not preserve its setter", action.label)
			}
			panelsButtonTestChoice(t, tt, action.label, action.role, true)
			panelsButtonTestChoice(t, tt, action.previous, action.role, false)
		}
		if err := tt.Click("English"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	})
}

func TestPanelsButtonStyleSettingsActions(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		for _, scene := range []string{"notifications", "one-off", "provider models"} {
			t.Run(scene, func(t *testing.T) {
				app := &App{NotificationsEnabled: true}
				app.Webhook.Enabled = true
				app.OneOff = testOneOffConfig()
				app.loadOneOffDraft()
				app.AgyProviderDraft.ModelEntries = []agyprovider.ModelEntry{{ID: "vendor/model"}}
				labels := []string{"Send test notification", "Send test message"}
				if scene == "one-off" {
					labels = []string{"Fetch models", "Test API", "Save one-off settings", "Clear configuration"}
				} else if scene == "provider models" {
					labels = []string{"Remove vendor/model from the model list"}
				}
				tt := mui.NewTester(func(c *mui.Context) {
					c.SetTheme(theme)
					mui.Column(c).Fill().Padding(16).Background(theme.Background).Children(func() {
						switch scene {
						case "notifications":
							app.notificationSettings(c)
						case "one-off":
							app.oneOffSettings(c)
						default:
							app.agyProviderModelList(c)
						}
					})
				}, 760, 850)
				for _, label := range labels {
					chatButtonsTestStates(t, tt, label, func(state buttonState, r mui.Rect) {
						colors := quietButtonColors(theme, theme.Background, state, false)
						if scene == "provider models" {
							colors = dangerButtonColors(theme, theme.Background, state, false)
						} else if scene == "one-off" && label == "Save one-off settings" {
							colors = accentButtonColors(theme, theme.Background, state, false)
						}
						chatButtonsTestColors(t, tt, r, colors, theme.Background)
					})
				}
				if scene != "notifications" {
					if err := tt.Click(labels[len(labels)-1]); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if scene == "one-off" && app.OneOff.Model != "" || scene == "provider models" && len(app.AgyProviderDraft.ModelEntries) != 0 {
						t.Fatal("reset/remove no longer updates the original draft")
					}
				}
			})
		}
	})
}

func TestPanelsButtonStyleSettingsHelpActualHost(t *testing.T) {
	previous := i18n.Language()
	i18n.Set(i18n.English)
	t.Cleanup(func() { i18n.Set(previous) })
	for _, family := range themeFamilies {
		for _, dark := range []bool{false, true} {
			for _, hc := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/dark=%v/high-contrast=%v", family.id, dark, hc), func(t *testing.T) {
					theme := themePreview(family, dark)
					applyPreferences(theme, mui.Preferences{HighContrast: hc}, false)
					app := &App{SettingsOpen: true, SettingsSection: settingsSectionAgyProvider}
					tt := mui.NewTesterWith(func(c *mui.Context) {
						c.SetTheme(theme)
						app.settingsDialog(c)
					}, 900, 720, mui.TesterOptions{Preferences: mui.Preferences{HighContrast: hc}})
					for _, fixture := range []struct {
						label string
						host  mui.Color
					}{{"Explain Custom provider", theme.Surface}, {"Explain Protocol", theme.Background}} {
						chatButtonsTestStates(t, tt, fixture.label, func(state buttonState, r mui.Rect) {
							x, y := int(math.Round(float64(r.X+r.W))), int(r.Y+r.H/2)
							img := tt.Image()
							outside := img.RGBAAt(x+1, y)
							buttonTestPixel(t, outside, fixture.host, "help's actual settings host")
							minimum := 3.0
							if hc {
								minimum = 3.5
							}
							buttonTestRequireContrast(t, fmt.Sprintf("%s/state=%d/actual boundary", fixture.label, state), buttonTestPixelColor(img.RGBAAt(x-1, y)), buttonTestPixelColor(outside), minimum)
							if r.W != 14 || r.H != 14 {
								t.Errorf("help footprint changed: %v, want 14 × 14", r)
							}
						})
					}
				})
			}
		}
	}
}

func TestPanelsButtonStyleViewerModes(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app, state := &App{}, &viewerCardState{}
		mode, calls := viewerView, 0
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Background(theme.Background).Children(func() {
				app.viewerHeader(c, viewerSpec{
					Title: "example.txt", Modes: []viewerMode{viewerDiff, viewerView, viewerEdit}, Mode: mode,
					Save: func(string) {}, OnMode: func(next viewerMode) { mode, calls = next, calls+1 },
				}, state)
				mui.Row(c).Gap(8).Children(func() {
					for _, m := range []viewerMode{viewerDiff, viewerView, viewerEdit} {
						buttonBase(c, "Original "+viewerModeLabel(m)).Children(func() { mui.Text(c, viewerModeLabel(m)).FontSize(9) })
					}
				})
			})
		}, 620, 170)
		for _, active := range []bool{true, false} {
			tt.SetWindowActive(active)
			for _, m := range []viewerMode{viewerDiff, viewerView, viewerEdit} {
				label := viewerModeAction(m)
				chatButtonsTestStates(t, tt, label, func(s buttonState, r mui.Rect) {
					colors := quietButtonColors(theme, theme.Background, s, false)
					if mode == m {
						colors = accentButtonColors(theme, theme.Background, s, false)
					}
					chatButtonsTestColors(t, tt, r, colors, theme.Background)
					chatButtonsTestTextInk(t, tt, viewerModeLabel(m), colors.fill, 3)
					original := buttonTestRect(t, tt, "Original "+viewerModeLabel(m))
					if r.W != original.W || r.H != original.H {
						t.Errorf("%s footprint %v, original %v", label, r, original)
					}
					panelsButtonTestChoice(t, tt, label, mui.RoleTab, mode == m)
				})
			}
		}
		for i, next := range []viewerMode{viewerView, viewerEdit, viewerDiff, viewerView} {
			if err := tt.Click(viewerModeAction(next)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if mode != next || calls != i { // clicking the initial selected tab is a no-op
				t.Fatalf("viewer click %d: mode=%v calls=%d", i, mode, calls)
			}
			for _, m := range []viewerMode{viewerDiff, viewerView, viewerEdit} {
				panelsButtonTestChoice(t, tt, viewerModeAction(m), mui.RoleTab, m == mode)
			}
		}
	})
}

func TestPanelsButtonStyleFilesIconsAndSingleDisabledDim(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app, disabled, clicks := &App{}, false, 0
		// A full-coverage currentColor probe makes opacity measurable without
		// confusing a tiny SVG stroke's antialiasing with another disabled dim.
		probe := mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 14 14"><path fill="currentColor" d="M0 0H14V14H0Z"/></svg>`))
		icons := []struct {
			label string
			icon  *mui.SVG
		}{{"New file", filePlusIcon}, {"New folder", folderPlusIcon}, {"Refresh files", refreshIcon}, {"Files ink probe", probe}}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Row(c).Fill().Padding(16).Gap(8).AlignItems(mui.Start).Background(theme.Surface).Children(func() {
				for _, icon := range icons {
					if app.fileIconButton(c, icon.icon, icon.label, disabled) {
						clicks++
					}
				}
			})
		}, 200, 90)
		for _, icon := range icons {
			chatButtonsTestStates(t, tt, icon.label, func(s buttonState, r mui.Rect) {
				colors := quietButtonColors(theme, theme.Surface, s, false)
				buttonTestPixel(t, buttonTestFillPixel(tt, r), colors.fill, "Files fill")
				// Continuous 8 DIP corners on a 22 DIP button antialias even
				// the edge midpoint. Check the rendered boundary and its 1 DIP
				// extent, rather than calling partial coverage the nominal ink.
				border := tt.Image().RGBAAt(int(r.X+r.W/2), int(math.Round(float64(r.Y))))
				buttonTestRequireContrast(t, "Files rendered outline/host", buttonTestPixelColor(border), theme.Surface, 3)
				buttonTestRequireContrast(t, "Files nominal outline/host", colors.outline, theme.Surface, 3)
				buttonTestRequireContrast(t, "Files ink/fill", colors.ink, colors.fill, 4.5)
				buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+r.W/2), int(math.Round(float64(r.Y)))-1), theme.Surface, "Files outside 1 DIP border")
				if r.W != 22 || r.H != 22 {
					t.Errorf("%s footprint %v, want 22 × 22", icon.label, r)
				}
				if icon.icon == probe {
					ink := colors.ink.Over(colors.fill)
					buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+11), int(r.Y+11)), ink, "Files inherited ink")
					// A centered 14 DIP icon in a 22 DIP button has a 4 DIP
					// gutter on every side, regardless of the inherited padding.
					for _, offset := range []int{3, 4, 17, 18} {
						want := ink
						if offset == 3 || offset == 18 {
							want = colors.fill
						}
						buttonTestPixel(t, tt.Image().RGBAAt(int(r.X)+offset, int(r.Y+11)), want, "Files centered icon horizontal gutter")
						buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+11), int(r.Y)+offset), want, "Files centered icon vertical gutter")
					}
				}
			})
		}
		if err := tt.Click("New file"); err != nil {
			t.Fatal(err)
		}
		tt.Move(0, 0)
		r := buttonTestRect(t, tt, "Files ink probe")
		disabled = true
		tt.Frame()
		colors := quietButtonColors(theme, theme.Surface, buttonNormal, false)
		fill := colors.fill.Alpha(0.5).Over(theme.Surface)
		buttonTestPixel(t, buttonTestFillPixel(tt, r), fill, "Files one disabled fill dim")
		buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+11), int(r.Y+11)), colors.ink.Alpha(0.5).Over(fill), "Files one disabled icon dim, not two")
		for _, icon := range icons {
			if info, ok := tt.Access(icon.label); !ok || !info.Disabled {
				t.Errorf("disabled Files action %q: %+v, found=%v", icon.label, info, ok)
			}
			_ = tt.Click(icon.label)
		}
		if clicks != 1 || buttonTestRect(t, tt, "Files ink probe") != r {
			t.Fatal("disabled Files controls accepted input or changed their footprint")
		}
	})
}

func TestPanelsButtonStyleGitHeaderFitsItsExistingRow(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app := &App{Git: gitPanelState{Checked: true, Available: true, RepoRoot: "/workspace", Branch: "main"}}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Row(c).Fill().Padding(16).Children(func() {
				mui.Column(c).Width(300).FillHeight().Background(theme.Surface).Label("Git panel fixture").Children(func() { app.gitPanelHeader(c) })
			})
		}, 400, 220)
		panel := buttonTestRect(t, tt, "Git panel fixture")
		for _, active := range []bool{true, false} {
			tt.SetWindowActive(active)
			chatButtonsTestStates(t, tt, "Switch Git branch", func(s buttonState, r mui.Rect) {
				chatButtonsTestColors(t, tt, r, quietButtonColors(theme, theme.Surface, s, false), theme.Surface)
				if panel.W != 300 || r.X < panel.X+12 || r.X+r.W > panel.X+288 || r.Y+r.H > panel.Y+54 {
					t.Errorf("branch entry %v no longer fits the existing 54 DIP header of %v", r, panel)
				}
			})
		}
		r := buttonTestRect(t, tt, "Switch Git branch")
		app.Git.BranchPicker.Open = true
		tt.Frame()
		// The narrower popover's shadow overlaps the entry's middle. Sample
		// its far-right straight edge to check the persistent open highlight.
		colors := quietButtonColors(theme, theme.Surface, buttonHover, false)
		x, y := int(r.X+r.W-8), int(math.Round(float64(r.Y)))
		buttonTestPixel(t, tt.Image().RGBAAt(x, y+2), colors.fill, "open branch entry fill")
		buttonTestPixel(t, tt.Image().RGBAAt(x, y), colors.outline, "open branch entry outline")
		if err := tt.Click("Switch Git branch"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if app.Git.BranchPicker.Open || buttonTestRect(t, tt, "Switch Git branch") != r {
			t.Fatal("branch entry lost the existing close action or resized")
		}
	})
}

func TestPanelsButtonStyleBranchCarryAndLightweightRows(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		theme.Warning = theme.Surface // force a repair of the explicit warning ink
		app := &App{}
		state := &branchPickerState{Open: true, Err: "Cannot switch branch", SwitchTarget: "feature", SwitchFailed: "feature",
			Branches: []git.Branch{{Name: "main", Current: true, Upstream: "origin/main"}, {Name: "feature"}}}
		var calls []struct {
			name  string
			carry bool
		}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).AlignItems(mui.Start).Background(theme.Background).Children(func() {
				anchor := buttonBase(c, "Branches anchor").Width(180).Height(24)
				app.branchPopover(c, anchor, state, "main", func(size float32) float32 { return size * 1.5 }, false, func(name string, carry bool) {
					calls = append(calls, struct {
						name  string
						carry bool
					}{name, carry})
				})
			})
		}, 500, 800)
		carryLabel := "Stash local changes and switch to feature"
		chatButtonsTestStates(t, tt, carryLabel, func(s buttonState, r mui.Rect) {
			colors := quietButtonColors(theme, theme.Background, s, false)
			colors.ink = controlTextColor(theme.Warning, colors.fill)
			chatButtonsTestColors(t, tt, r, colors, theme.Background)
			chatButtonsTestTextInk(t, tt, "Stash & switch", colors.fill, 3)
		})
		for _, label := range []string{"Current branch main", "Switch to branch feature"} {
			chatButtonsTestStates(t, tt, label, func(s buttonState, r mui.Rect) {
				fill := theme.Background
				if s == buttonPressed {
					fill = theme.SurfacePressed
				} else if s == buttonHover || label == "Current branch main" {
					fill = theme.SurfaceHover
				}
				buttonTestPixel(t, buttonTestFillPixel(tt, r), fill, "lightweight branch row fill")
				buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+r.W/2), int(math.Round(float64(r.Y)))), fill, "branch row still has no outline")
			})
		}
		for _, label := range []string{carryLabel, "Switch to branch feature", "Current branch main"} {
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if len(calls) != 2 || calls[0].name != "feature" || !calls[0].carry || calls[1].name != "feature" || calls[1].carry || state.Open {
			t.Fatalf("branch actions changed: calls=%+v open=%v", calls, state.Open)
		}
	})
}

func TestPanelsButtonStyleJumpStatesFootprintAndPosition(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		app, chat := &App{}, &Chat{list: mui.ListState{FollowEnd: true}}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Box(c).Fill().Background(theme.Background).Children(func() {
				mui.List(c, &chat.list, 60, func(i int) { mui.Text(c, fmt.Sprintf("Message %d", i)).Height(30) }).Fill()
				app.jumpToLatestButton(c, chat)
				buttonBase(c, "Original Jump").Padding(5, 11).Radius(14).Border(1, theme.Border).
					Absolute().Left(8).Top(8).Children(func() { mui.Text(c, "↓ Latest").FontSize(app.chatFont(10)) })
			})
		}, 400, 360)
		tt.Frame()
		if !chat.list.AtEnd() {
			t.Fatal("list did not start following its end")
		}
		tt.Scroll(200, 140, 0, -180)
		tt.Frame()
		original := buttonTestRect(t, tt, "Original Jump")
		for _, active := range []bool{true, false} {
			tt.SetWindowActive(active)
			chatButtonsTestStates(t, tt, "Jump to latest", func(s buttonState, r mui.Rect) {
				chatButtonsTestColors(t, tt, r, quietButtonColors(theme, theme.Background, s, false), theme.Background)
				if r.W != original.W || r.H != original.H || r.X+r.W/2 != 200 || r.Y+r.H != 346 {
					t.Errorf("Jump footprint/absolute position changed: %v, original footprint %v", r, original)
				}
			})
		}
		if err := tt.Click("Jump to latest"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, visible := tt.Find("Jump to latest"); visible || !chat.list.AtEnd() {
			t.Fatal("Jump no longer calls ScrollToEnd and disappears")
		}
	})
}

func TestPanelsButtonStyleLightweightSelectedInk(t *testing.T) {
	panelsButtonTestThemes(t, func(t *testing.T, theme *mui.Theme) {
		theme.AccentText, theme.TextMuted = theme.Accent, theme.Background
		family, _ := themeFamilyByID(ThemeNord)
		app := &App{SettingsSection: settingsSectionAppearance, Theme: ThemeNord, UsageRow: "model:sample", UsageGroupIndex: 0}
		app.Usage.Groups = []usage.Group{{Name: "Test group"}}
		tt := mui.NewTester(func(c *mui.Context) {
			c.SetTheme(theme)
			mui.Column(c).Fill().Padding(16).Gap(8).Background(theme.Background).Children(func() {
				mui.Column(c).Width(176).Background(theme.Surface).Children(func() { app.settingsCategory(c, settingsSectionAppearance, "Appearance") })
				app.themeChoice(c, family, theme.Dark)
				app.usageModelRow(c, usage.Bucket{Key: "model:sample", Label: "Model row", Parts: []usage.Part{{}, {}}})
				mui.Box(c).Height(300).Children(func() { app.usageGroupsTab(c) })
			})
		}, 840, 650)
		for _, fixture := range []struct {
			label, text string
			fill        mui.Color
		}{
			{"Appearance", "Appearance", theme.Accent},
			{"Theme: Nord", T(family.note), theme.Accent.Alpha(0.14).Over(theme.Background)},
			{"Usage model: Model row", "2 models", theme.Accent.Alpha(0.14).Over(theme.Background)},
			{"Edit group: Test group", "0 assigned models", theme.Accent.Alpha(0.12).Over(theme.Background)},
		} {
			chatButtonsTestStates(t, tt, fixture.label, func(_ buttonState, r mui.Rect) {
				buttonTestPixel(t, buttonTestFillPixel(tt, r), fixture.fill, "selected lightweight fill")
				buttonTestPixel(t, tt.Image().RGBAAt(int(r.X+r.W/2), int(math.Round(float64(r.Y)))), fixture.fill, "selected list still has no outline")
				chatButtonsTestTextInk(t, tt, fixture.text, fixture.fill, 3)
			})
		}
	})
}
