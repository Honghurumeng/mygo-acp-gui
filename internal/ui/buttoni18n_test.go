package ui

import (
	"fmt"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/i18n"
)

func TestFileIconButtonTranslationsAndActions(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	fixtures := []struct {
		key, chinese string
		icon         *mui.SVG
	}{
		{"New file", "新建文件", filePlusIcon},
		{"New folder", "新建文件夹", folderPlusIcon},
		{"Refresh files", "刷新文件", refreshIcon},
	}
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			i18n.Set(language)
			app, disabled := &App{}, false
			clicks := make([]int, len(fixtures))
			tt := mui.NewTester(func(c *mui.Context) {
				mui.Row(c).Padding(16).Gap(4).Children(func() {
					for i, fixture := range fixtures {
						if app.fileIconButton(c, fixture.icon, T(fixture.key), disabled) {
							clicks[i]++
						}
					}
				})
			}, 160, 70)
			for _, disabledState := range []bool{false, true} {
				disabled = disabledState
				tt.Frame()
				for i, fixture := range fixtures {
					label := fixture.key
					if language == i18n.Chinese {
						label = fixture.chinese
					}
					info, ok := tt.AccessByRole(mui.RoleButton, label)
					if !ok || info.Name != label || info.Disabled != disabled {
						t.Fatalf("translated Files action %q: %+v, found=%v", label, info, ok)
					}
					if r := buttonTestRect(t, tt, label); r.W != 22 || r.H != 22 {
						t.Errorf("translated Files action %q footprint %v, want 22 × 22", label, r)
					}
					if err := tt.Click(label); err != nil && !disabled {
						t.Fatal(err)
					}
					if clicks[i] != 1 {
						t.Errorf("translated Files action %q callback fired %d times, want 1", label, clicks[i])
					}
				}
			}
		})
	}
}

func TestGitHeaderBranchHeightAndTranslations(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		for _, scale := range []int{minFontScale, 100, maxFontScale} {
			t.Run(fmt.Sprintf("%s/%d", language, scale), func(t *testing.T) {
				i18n.Set(language)
				app := &App{Git: gitPanelState{Checked: true, Available: true, RepoRoot: "/workspace", Branch: "main"}}
				app.Fonts.Git = scale
				tt := mui.NewTester(func(c *mui.Context) {
					mui.Column(c).Fill().Children(func() {
						app.gitPanelHeader(c)
						mui.Box(c).Height(8).Label("Git header bottom")
					})
				}, 300, 160)
				label := "Switch Git branch"
				if language == i18n.Chinese {
					label = "切换 Git 分支"
				}
				if info, ok := tt.AccessByRole(mui.RoleButton, label); !ok || info.Name != label {
					t.Fatalf("translated branch action %q: %+v, found=%v", label, info, ok)
				}
				button := buttonTestRect(t, tt, label)
				line, _ := app.gitHeaderLine()
				text := buttonTestRect(t, tt, line)
				if math.Abs(float64(button.H-text.H-8)) > 0.1 {
					t.Errorf("branch button height %.1f, text %.1f; want 3 DIP padding plus 1 DIP border on each side", button.H, text.H)
				}
				if math.Abs(float64(text.Y-button.Y-4)) > 0.1 {
					t.Errorf("branch text is not vertically centered: button %v, text %v", button, text)
				}
				title := buttonTestRect(t, tt, "Git")
				bottom := buttonTestRect(t, tt, "Git header bottom")
				if title.Y+title.H > button.Y || button.Y+button.H > bottom.Y-8 {
					t.Errorf("enlarged branch button does not fit the header: title %v, button %v, body %v", title, button, bottom)
				}
				app.Git.BranchPicker.Open = true
				tt.Frame()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if app.Git.BranchPicker.Open || buttonTestRect(t, tt, label) != button {
					t.Fatal("translated branch button did not close the picker or changed its geometry")
				}
			})
		}
	}
}

// Styling must not replace translated visible text or accessible action names.
func TestButtonStyleTranslationsAndActions(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			i18n.Set(language)
			labels := []string{"Cancel", "Send", "Stop", "Dark", "Settings", "Copy", "Light", "Explain Custom provider"}
			if language == i18n.Chinese {
				labels = []string{"取消", "发送", "停止", "深色", "设置", "复制", "浅色", "解释 自定义供应商"}
			}
			cancelled, dark := 0, true
			tt := mui.NewTester(func(c *mui.Context) {
				mui.Column(c).Padding(16).Gap(8).AlignItems(mui.Start).Children(func() {
					if quietButton(c, T("Cancel")).Clicked() {
						cancelled++
					}
					primaryButton(c, T("Send"))
					dangerButton(c, T("Stop"))
					if choiceButton(c, T("Dark"), dark).Role(mui.RoleRadio).AccessSelected(dark).Clicked() {
						dark = true
					}
					if choiceButton(c, T("Light"), !dark).Role(mui.RoleRadio).AccessSelected(!dark).Clicked() {
						dark = false
					}
					choiceButton(c, T("View"), true).Role(mui.RoleTab).AccessSelected(true)
					b := buttonBase(c, T("Settings"))
					styleQuietButton(c, b, c.Theme().Background).Children(func() {
						mui.Icon(c, settingsIcon).Size(14, 14)
					})
					copyButton(c, "translated copy action")
					settingsHeading(c, T("Custom provider"), T("Using pi's default model"))
				})
			}, 240, 360)
			// MyGo AccessSelected delegates to Checked. Radios report Checked
			// (aria-checked); only tabs/tree/list roles map it to Selected.
			checkChoices := func() {
				t.Helper()
				for index, want := range map[int]bool{3: dark, 6: !dark} {
					info, ok := tt.AccessByRole(mui.RoleRadio, labels[index])
					if !ok || info.Name != labels[index] || info.Checked != want || info.Selected || info.Mixed {
						t.Fatalf("translated radio %q: %+v, found=%v; want checked=%v", labels[index], info, ok, want)
					}
				}
				if info, ok := tt.AccessByRole(mui.RoleTab, T("View")); !ok || !info.Selected || info.Checked {
					t.Fatalf("translated selected tab: %+v, found=%v", info, ok)
				}
			}
			checkChoices()
			for index, label := range labels {
				if _, ok := tt.Access(label); !ok {
					t.Errorf("translated accessible action %q missing", label)
				}
				if index != 4 && index != 7 && !tt.HasText(label) {
					t.Errorf("translated visible label %q missing", label)
				}
			}
			if !tt.HasText("?") || !tt.HasText(T("Custom provider")) {
				t.Fatal("help styling replaced its existing visible heading or question mark")
			}
			if err := tt.Click(labels[0]); err != nil {
				t.Fatal(err)
			}
			if cancelled != 1 {
				t.Fatalf("translated Cancel callback fired %d times", cancelled)
			}
			if err := tt.Click(labels[5]); err != nil {
				t.Fatal(err)
			}
			if tt.Clipboard() != "translated copy action" {
				t.Fatal("translated Copy action did not preserve clipboard behavior")
			}
			for _, index := range []int{6, 3} {
				if err := tt.Click(labels[index]); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if dark != (index == 3) {
					t.Fatal("translated radio click did not change the choice")
				}
				checkChoices()
			}
			tt.SetWindowActive(false)
			checkChoices()
		})
	}
}
