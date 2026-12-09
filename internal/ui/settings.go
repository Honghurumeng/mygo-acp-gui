package ui

import (
	"fmt"
	"strings"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/feishu"
)

const (
	settingsSectionLanguage      = "language"
	settingsSectionAppearance    = "appearance"
	settingsSectionFonts         = "fonts"
	settingsSectionNotifications = "notifications"
	settingsSectionOneOff        = "oneOff"
)

func (a *App) openSettings() {
	if a.SettingsSection == "" {
		a.SettingsSection = settingsSectionNotifications
	}
	a.NotificationTestNotice = ""
	a.WebhookNotice = ""
	a.resetQuickMessageDraft()
	a.loadOneOffDraft()
	a.loadAgyProviderDraft()
	a.SettingsOpen = true
}

// settingsDialog is the general settings panel: a category list on the left
// and the selected category's settings on the right.
func (a *App) settingsDialog(c *mui.Context) {
	if !a.SettingsOpen {
		return
	}
	t := c.Theme()
	mui.Modal(c, &a.SettingsOpen, func() {
		mui.Column(c).Gap(12).Width(720).Children(func() {
			mui.Text(c, T("Settings")).FontSize(18).Bold()
			mui.Row(c).Height(390).Clip().Radius(10).Border(1, t.Border).Children(func() {
				mui.Column(c).Width(176).FillHeight().Gap(2).Padding(8).
					Background(t.Surface).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).
					Children(func() {
						a.settingsCategory(c, settingsSectionLanguage, T("Language"))
						a.settingsCategory(c, settingsSectionAppearance, T("Appearance"))
						a.settingsCategory(c, settingsSectionFonts, T("Fonts"))
						a.settingsCategory(c, settingsSectionNotifications, T("Notifications"))
						a.settingsCategory(c, settingsSectionOneOff, T("One-off tasks"))
						a.settingsCategory(c, settingsSectionQuickMessages, T("Quick messages"))
						a.settingsCategory(c, settingsSectionAgyProvider, T("Antigravity provider"))
					})
				mui.Column(c).Grow(1).FillHeight().Children(func() {
					// The appearance list keeps growing with the theme catalog,
					// so the whole pane scrolls and every row stays reachable.
					mui.Scroll(c).Grow(1).Padding(18).Children(func() {
						switch a.SettingsSection {
						case settingsSectionLanguage:
							a.languageSettings(c)
						case settingsSectionAppearance:
							a.appearanceSettings(c)
						case settingsSectionFonts:
							a.fontSettings(c)
						case settingsSectionNotifications:
							a.notificationSettings(c)
						case settingsSectionOneOff:
							a.oneOffSettings(c)
						case settingsSectionQuickMessages:
							a.quickMessageSettings(c)
						case settingsSectionAgyProvider:
							a.agyProviderSettings(c)
						}
					})
				})
			})
			mui.Row(c).Gap(8).Justify(mui.End).Children(func() {
				if primaryButton(c, T("Close")).Clicked() {
					a.SettingsOpen = false
				}
			})
		})
	})
}

func (a *App) settingsCategory(c *mui.Context, id, label string) {
	t := c.Theme()
	item := mui.ButtonBase(c).FillWidth().Padding(7, 10).Radius(8).Label(label)
	switch {
	case a.SettingsSection == id:
		item.Background(t.Accent).TextColor(controlTextColor(t.AccentText, t.Accent.Over(t.Surface)))
	case item.Pressed():
		item.Background(t.SurfacePressed)
	case item.Hovered():
		item.Background(t.SurfaceHover)
	}
	item.Children(func() {
		mui.Text(c, label).FontSize(11).SingleLine()
	})
	if item.Clicked() && a.SettingsSection != id {
		a.SettingsSection = id
		a.NotificationTestNotice = ""
		a.WebhookNotice = ""
	}
}

func (a *App) appearanceSettings(c *mui.Context) {
	dark := a.effectiveDark(c)
	mui.Column(c).Gap(8).Children(func() {
		mui.Text(c, T("Appearance")).FontSize(15).Bold()
		mutedText(c, T("System follows the desktop. Theme picks the colors used in light and dark."), 10)
		mui.Row(c).Gap(6).Children(func() {
			a.appearanceChoice(c, AppearanceSystem, T("System"))
			a.appearanceChoice(c, AppearanceLight, T("Light"))
			a.appearanceChoice(c, AppearanceDark, T("Dark"))
		})
		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			mui.Text(c, T("Theme")).FontSize(12).Bold()
			caption(c, T("Previewed in the current appearance"))
		})
		mui.Column(c).Gap(3).Children(func() {
			for _, family := range themeFamilies {
				a.themeChoice(c, family, dark)
			}
		})
	})
}

// fontSettings scales four regions independently. A percentage keeps every
// region's internal hierarchy (titles, rows and captions) and its existing
// layout intact while making the change easy to read in the settings file.
func (a *App) fontSettings(c *mui.Context) {
	mui.Column(c).Gap(8).Children(func() {
		mui.Text(c, T("Fonts")).FontSize(15).Bold()
		mutedText(c, T("Scale text in each area from 80% to 150%. Changes apply immediately and are saved."), 10)
		a.fontScaleRow(c, T("Workspace list"),
			T("Groups, conversations and saved sessions in the sidebar."),
			&a.Fonts.WorkspaceList)
		a.fontScaleRow(c, T("Conversation"),
			T("Messages, tool calls, Markdown and subagent task/result details."),
			&a.Fonts.Chat)
		a.fontScaleRow(c, T("Input box"),
			T("The message box, its chips and its menus."),
			&a.Fonts.Composer)
		a.fontScaleRow(c, T("Git panel"),
			T("Changes, history, commit details and the diff card."),
			&a.Fonts.Git)
		if quietButton(c, T("Reset font sizes")).FontSize(10).Clicked() {
			a.Fonts = defaultFontScales()
			a.persistSettings()
		}
	})
}

func (a *App) fontScaleRow(c *mui.Context, title, note string, value *int) {
	t := c.Theme()
	*value = normalizeFontScale(*value)
	mui.Row(c).Gap(10).AlignItems(mui.Center).Padding(8, 12).Radius(8).
		Background(t.Surface).Children(func() {
		mui.Column(c).Gap(2).Grow(1).Children(func() {
			mui.Text(c, title).FontSize(12)
			mutedText(c, note, 10)
		})
		smaller := signButton(c, Tf("Decrease %s font size", title), false, 11)
		smaller.Disabled(*value <= minFontScale)
		if smaller.Clicked() && *value > minFontScale {
			*value = normalizeFontScale(*value - fontScaleStep)
			a.persistSettings()
		}
		mui.Text(c, fmt.Sprintf("%d%%", *value)).FontSize(11).
			Width(42).TextAlign(mui.Center).Shrink(0)
		larger := signButton(c, Tf("Increase %s font size", title), true, 11)
		larger.Disabled(*value >= maxFontScale)
		if larger.Clicked() && *value < maxFontScale {
			*value = normalizeFontScale(*value + fontScaleStep)
			a.persistSettings()
		}
	})
}

func (a *App) appearanceChoice(c *mui.Context, value, label string) {
	selected := normalizeAppearance(a.Appearance) == value
	choice := choiceButton(c, label, selected).FontSize(11).Role(mui.RoleRadio).AccessSelected(selected)
	if choice.Clicked() {
		a.setAppearance(value)
	}
}

func (a *App) themeChoice(c *mui.Context, family themeFamily, dark bool) {
	t := c.Theme()
	selected := normalizeTheme(a.Theme) == family.id
	row := mui.ButtonBase(c).FillWidth().Gap(8).Padding(4, 6).Radius(6).
		Role(mui.RoleRadio).Label(Tf("Theme: %s", family.name)).AccessSelected(selected)
	fill := t.Background
	switch {
	case selected:
		fill = t.Accent.Alpha(0.14).Over(t.Background)
	case row.Pressed():
		fill = t.SurfacePressed.Over(t.Background)
	case row.Hovered():
		fill = t.SurfaceHover.Over(t.Background)
	}
	row.Background(fill).TextColor(controlTextColor(t.Text, fill))
	row.Children(func() {
		preview := themePreview(family, dark)
		mui.Row(c).Gap(3).Shrink(0).Children(func() {
			themeSwatch(c, preview.Background, preview.Border)
			themeSwatch(c, preview.Surface, preview.Border)
			themeSwatch(c, preview.Accent, preview.Accent)
			themeSwatch(c, preview.Text, preview.Text)
		})
		mui.Column(c).Gap(0).Grow(1).MinWidth(0).Children(func() {
			mui.Row(c).Gap(5).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T(family.name)).FontSize(11).Bold()
				if selected {
					mui.Text(c, "✓").FontSize(9).TextColor(controlTextColor(t.Accent, fill))
				}
			})
			mutedText(c, T(family.note), 9).TextColor(controlTextColor(t.TextMuted, fill)).SingleLine()
		})
	})
	if row.Clicked() {
		a.setTheme(family.id)
	}
}

func themeSwatch(c *mui.Context, fill, border mui.Color) {
	mui.Box(c).Size(12, 12).Radius(3).Background(fill).Border(1, border)
}

func (a *App) notificationSettings(c *mui.Context) {
	t := c.Theme()
	mui.Column(c).Gap(12).Children(func() {
		mui.Text(c, T("Notifications")).FontSize(15).Bold()
		mutedText(c, T("Choose when ACP GUI asks for attention outside the window."), 11)
		mui.Row(c).Gap(16).AlignItems(mui.Center).Padding(10, 12).Radius(8).
			Background(t.Surface).Children(func() {
			mui.Column(c).Gap(3).Grow(1).Children(func() {
				mui.Text(c, T("System notifications")).FontSize(12)
				mutedText(c, T("Notify on permission requests and finished turns while the window is closed, unfocused, or showing another conversation."), 10)
			})
			sw := mui.Switch(c, &a.NotificationsEnabled).Label(T("Toggle system notifications"))
			if sw.Changed() {
				a.NotificationTestNotice = ""
				a.persistSettings()
			}
		})
		mui.Row(c).Gap(16).AlignItems(mui.Center).Padding(10, 12).Radius(8).
			Background(t.Surface).Children(func() {
			mui.Column(c).Gap(3).Grow(1).Children(func() {
				mui.Text(c, T("Dock badge")).FontSize(12)
				mutedText(c, T("Show the number of conversations waiting for a permission answer or that finished while you were elsewhere. On the Dock (macOS) or launcher (Linux)."), 10)
			})
			sw := mui.Switch(c, &a.DockBadgeEnabled).Label(T("Toggle Dock badge"))
			if sw.Changed() {
				a.NotificationTestNotice = ""
				a.persistSettings()
				a.updateDockBadge()
			}
		})
		mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
			test := quietButton(c, T("Send test notification")).FontSize(11)
			test.Disabled(!a.NotificationsEnabled)
			if test.Clicked() {
				a.sendTestNotification()
			}
			if !a.NotificationsEnabled {
				caption(c, T("Turn on system notifications to test."))
			}
		})
		if notice := strings.TrimSpace(a.NotificationTestNotice); notice != "" {
			mutedText(c, notice, 10).Selectable()
		}
		a.webhookSettings(c)
	})
}

// webhookSettings posts the notification events into a Feishu (Lark) group
// through a custom bot. It is a second channel next to the desktop
// notification: the message reaches another device, so it is sent even while
// the window is in front, and a delivery failure is a notice here instead of
// an error in the conversation.
func (a *App) webhookSettings(c *mui.Context) {
	t := c.Theme()
	mui.Text(c, T("Feishu webhook")).FontSize(15).Bold()
	mutedText(c, T("Post notifications to a Feishu group through a custom bot. The message reaches another device, so it is sent even while the window is in front."), 11)

	mui.Row(c).Gap(16).AlignItems(mui.Center).Padding(10, 12).Radius(8).
		Background(t.Surface).Children(func() {
		mui.Column(c).Gap(3).Grow(1).Children(func() {
			mui.Text(c, T("Post to Feishu")).FontSize(12)
			mutedText(c, T("Add a custom bot to the group, then paste the webhook address its settings show."), 10)
		})
		sw := mui.Switch(c, &a.Webhook.Enabled).Label(T("Toggle Feishu webhook"))
		if sw.Changed() {
			a.WebhookNotice = ""
			a.persistSettings()
		}
	})

	settingsHeading(c, T("Webhook address"), T("The incoming webhook a Feishu custom bot shows: group settings → Group bots → Add bot, then copy the address. Only the https address of a Feishu custom bot is accepted."))
	input := mui.TextInput(c, &a.Webhook.FeishuURL).
		Label(T("Webhook address")).
		Placeholder("https://open.feishu.cn/open-apis/bot/v2/hook/…")
	if input.Changed() {
		a.Webhook.FeishuURL = strings.TrimSpace(a.Webhook.FeishuURL)
		a.WebhookNotice = ""
		a.persistSettings()
	}
	if address := strings.TrimSpace(a.Webhook.FeishuURL); address != "" {
		if err := feishu.ValidateWebhook(address); err != nil {
			mui.Text(c, "⚠ "+T("That is not the webhook address of a Feishu custom bot.")).
				FontSize(10).TextColor(t.Danger).Selectable()
		}
	}

	settingsHeading(c, T("Signature secret"), T("Only needed when the bot turns on 签名校验. Every post is signed with the timestamp and the secret; the secret is stored in settings.json (mode 0600) like the address."))
	secret := mui.TextInput(c, &a.Webhook.Secret).
		Label(T("Signature secret")).
		Placeholder(T("Optional, only with 签名校验")).
		Password()
	if secret.Changed() {
		a.Webhook.Secret = strings.TrimSpace(a.Webhook.Secret)
		a.WebhookNotice = ""
		a.persistSettings()
	}

	mui.Row(c).Gap(14).AlignItems(mui.Center).Children(func() {
		mui.Text(c, T("Events")).FontSize(11).Bold()
		permission := !a.Webhook.SkipPermission
		if mui.Checkbox(c, &permission, T("Permission requests")).Changed() {
			a.Webhook.SkipPermission = !permission
			a.WebhookNotice = ""
			a.persistSettings()
		}
		finished := !a.Webhook.SkipFinished
		if mui.Checkbox(c, &finished, T("Finished turns")).Changed() {
			a.Webhook.SkipFinished = !finished
			a.WebhookNotice = ""
			a.persistSettings()
		}
	})

	mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
		test := quietButton(c, T("Send test message")).FontSize(11)
		test.Disabled(!a.Webhook.Enabled)
		if test.Clicked() {
			a.sendTestWebhook()
		}
		if !a.Webhook.Enabled {
			caption(c, T("Turn on the Feishu webhook to test."))
		}
	})
	if notice := strings.TrimSpace(a.WebhookNotice); notice != "" {
		if strings.HasPrefix(notice, "⚠") {
			mui.Text(c, notice).FontSize(10).TextColor(t.Danger).Selectable()
		} else {
			mutedText(c, notice, 10).Selectable()
		}
	}
}

// settingsHeading is the small heading above one input or selection. Its
// explanation lives in the tip of the question mark, so the form reads as
// labelled controls instead of a paragraph under every field.
func settingsHeading(c *mui.Context, title, note string) {
	t := c.Theme()
	mui.Row(c).Gap(4).AlignItems(mui.Center).Children(func() {
		mui.Text(c, title).FontSize(12).Bold()
		help := mui.ButtonBase(c).Size(14, 14).Center().Radius(7).
			Label(Tf("Explain %s", title))
		// Headings occur on both Background and Surface settings rows.
		// At 14 DIP the circular 1 DIP outline has no fully covered edge
		// pixels; a small contrast margin keeps its rendered boundary at
		// 3:1 (3.5 in high contrast) without enlarging the existing control.
		colors := quietButtonColors(t, t.Background, buttonStateOf(help), c.Preferences().HighContrast)
		colors.outline = controlContrastColor(t.Border, controlBoundaryContrast(c.Preferences().HighContrast)+0.3,
			colors.fill, t.Background, t.Surface, t.SurfaceHover)
		styleButtonColors(help, colors)
		help.Children(func() {
			mui.Text(c, "?").FontSize(9).Bold()
		})
		help.Tooltip(note)
	})
}
