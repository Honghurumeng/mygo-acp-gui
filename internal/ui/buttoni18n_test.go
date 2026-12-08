package ui

import (
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/i18n"
)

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
