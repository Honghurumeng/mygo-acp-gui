package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/subscriptions"
)

// subscriptionKeyDrafts holds the not-yet-saved inputs of the subscription
// settings panel. Saved keys live in settings.json.
type subscriptionKeyDrafts struct {
	OpenCodeGo  string
	CommandCode string
}

// subscriptionState is one saved key's transient panel state. The key itself
// is persisted in settings.json; its usage snapshot and notices live in memory
// only.
type subscriptionState struct {
	Busy        bool
	HasSnapshot bool
	Snapshot    subscriptions.Snapshot
	Notice      string
	Version     uint64
	Cancel      context.CancelFunc
}

var subscriptionProviders = []string{subscriptions.ProviderOpenCodeGo, subscriptions.ProviderCommandCode}

func subscriptionStateID(provider, key string) string {
	return provider + "\x00" + key
}

func (a *App) subscriptionStateFor(provider, key string) *subscriptionState {
	if a.SubscriptionStates == nil {
		a.SubscriptionStates = make(map[string]*subscriptionState)
	}
	id := subscriptionStateID(provider, key)
	state := a.SubscriptionStates[id]
	if state == nil {
		state = &subscriptionState{}
		a.SubscriptionStates[id] = state
	}
	return state
}

func (a *App) subscriptionKeys(provider string) []string {
	saved := a.Subscriptions.Normalize()
	if provider == subscriptions.ProviderOpenCodeGo {
		return saved.OpenCodeGoKeys
	}
	return saved.CommandCodeKeys
}

func (a *App) setSubscriptionKeys(provider string, keys []string) {
	if provider == subscriptions.ProviderOpenCodeGo {
		a.Subscriptions.OpenCodeGoKeys = keys
	} else {
		a.Subscriptions.CommandCodeKeys = keys
	}
	a.Subscriptions = a.Subscriptions.Normalize()
}

func (a *App) subscriptionKeyDraftFor(provider string) *string {
	if provider == subscriptions.ProviderOpenCodeGo {
		return &a.SubscriptionKeyDrafts.OpenCodeGo
	}
	return &a.SubscriptionKeyDrafts.CommandCode
}

func (a *App) openSubscriptions() {
	a.SubscriptionOpen = true
	a.SubscriptionSettingsOpen = false
	a.SubscriptionNotice = ""
	a.SubscriptionKeyDrafts = subscriptionKeyDrafts{}
	a.pruneSubscriptionStates()
	for _, provider := range subscriptionProviders {
		for _, key := range a.subscriptionKeys(provider) {
			a.refreshSubscription(provider, key)
		}
	}
}

func (a *App) openSubscriptionSettings() {
	a.SubscriptionSettingsOpen = true
	a.SubscriptionNotice = ""
	a.SubscriptionKeyDrafts = subscriptionKeyDrafts{}
}

// pruneSubscriptionStates cancels and drops states whose key is no longer
// configured, so removing or replacing a key never leaves an orphan request.
func (a *App) pruneSubscriptionStates() {
	valid := make(map[string]bool)
	for _, provider := range subscriptionProviders {
		for _, key := range a.subscriptionKeys(provider) {
			valid[subscriptionStateID(provider, key)] = true
		}
	}
	for id, state := range a.SubscriptionStates {
		if valid[id] {
			continue
		}
		state.Version++
		if state.Cancel != nil {
			state.Cancel()
			state.Cancel = nil
		}
		delete(a.SubscriptionStates, id)
	}
}

func (a *App) forgetSubscriptionState(provider, key string) {
	id := subscriptionStateID(provider, key)
	state := a.SubscriptionStates[id]
	if state == nil {
		return
	}
	state.Version++
	if state.Cancel != nil {
		state.Cancel()
		state.Cancel = nil
	}
	delete(a.SubscriptionStates, id)
}

func (a *App) addSubscriptionKey(provider string) {
	a.SubscriptionNotice = ""
	draft := a.subscriptionKeyDraftFor(provider)
	key, err := subscriptions.ValidateKey(*draft)
	if err != nil {
		if errors.Is(err, subscriptions.ErrMissingKey) {
			a.SubscriptionNotice = "⚠ " + T("Enter an API key first.")
		} else {
			a.SubscriptionNotice = "⚠ " + T("The API key contains spaces or control characters.")
		}
		return
	}
	keys := a.subscriptionKeys(provider)
	if slices.Contains(keys, key) {
		a.SubscriptionNotice = "⚠ " + T("This key is already configured.")
		return
	}
	next := append(slices.Clone(keys), key)
	old := slices.Clone(keys)
	a.setSubscriptionKeys(provider, next)
	if err := a.persistSettings(); err != nil {
		a.setSubscriptionKeys(provider, old)
		a.SubscriptionNotice = "⚠ " + Tf("Could not save subscription settings: %s", err.Error())
		return
	}
	*draft = ""
	a.SubscriptionNotice = T("Key added.")
	a.refreshSubscription(provider, key)
}

func (a *App) removeSubscriptionKey(provider string, index int) {
	keys := a.subscriptionKeys(provider)
	if index < 0 || index >= len(keys) {
		return
	}
	key := keys[index]
	old := slices.Clone(keys)
	next := append(slices.Clone(keys[:index]), keys[index+1:]...)
	a.setSubscriptionKeys(provider, next)
	if err := a.persistSettings(); err != nil {
		a.setSubscriptionKeys(provider, old)
		a.SubscriptionNotice = "⚠ " + Tf("Could not save subscription settings: %s", err.Error())
		return
	}
	a.forgetSubscriptionState(provider, key)
	a.SubscriptionNotice = T("Key removed.")
}

func (a *App) refreshAllSubscriptions() {
	for _, provider := range subscriptionProviders {
		for _, key := range a.subscriptionKeys(provider) {
			a.refreshSubscription(provider, key)
		}
	}
}

func (a *App) refreshSubscription(provider, key string) {
	if a == nil || a.closed.Load() {
		return
	}
	state := a.subscriptionStateFor(provider, key)
	if _, err := subscriptions.ValidateKey(key); err != nil {
		if !errors.Is(err, subscriptions.ErrMissingKey) {
			state.Notice = "⚠ " + T("The API key contains spaces or control characters.")
		}
		return
	}
	state.Version++
	version := state.Version
	if state.Cancel != nil {
		state.Cancel()
	}
	state.Busy = true
	state.Notice = ""
	ctx, cancel := context.WithTimeout(a.lifeCtx, subscriptions.DefaultTimeout)
	state.Cancel = cancel
	fetch := a.fetchSubscription
	if fetch == nil {
		fetch = subscriptions.Fetch
	}
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()
		snapshot, err := fetch(ctx, provider, key)
		a.Post(func() {
			if a.closed.Load() || version != state.Version {
				return
			}
			state.Busy = false
			state.Cancel = nil
			if err != nil {
				state.Notice = "⚠ " + subscriptionErrorText(err)
				return
			}
			state.Snapshot = snapshot
			state.HasSnapshot = true
			state.Notice = ""
		})
	}()
}

func subscriptionErrorText(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return T("Subscription request timed out. Check the network or try again.")
	case errors.Is(err, context.Canceled):
		return T("Subscription request was canceled.")
	case errors.Is(err, subscriptions.ErrMissingKey):
		return T("Enter and save an API key first.")
	case subscriptions.InvalidKey(err):
		return T("The API key contains spaces or control characters.")
	default:
		return err.Error()
	}
}

func (a *App) subscriptionsDialog(c *mui.Context) {
	if a.SubscriptionSettingsOpen {
		a.subscriptionSettingsDialog(c)
		return
	}
	if !a.SubscriptionOpen {
		return
	}
	width, height := c.Size()
	t := c.Theme()
	c.Key("subscriptions")
	mui.Modal(c, &a.SubscriptionOpen, func() {
		mui.Column(c).Gap(10).Width(min(float32(760), width-80)).
			Height(min(float32(640), height-96)).Children(func() {
			hasKeys := len(a.Subscriptions.Normalize().OpenCodeGoKeys) > 0 ||
				len(a.Subscriptions.Normalize().CommandCodeKeys) > 0
			mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
				mui.Text(c, T("Subscriptions")).FontSize(18).Bold().Grow(1)
				refresh := quietButton(c, T("Refresh")).Label(T("Refresh subscriptions"))
				refresh.Disabled(!hasKeys)
				if refresh.Clicked() {
					a.refreshAllSubscriptions()
				}
				settings := quietButtonBase(c, T("Subscription settings")).Gap(4)
				settings.Children(func() {
					mui.Icon(c, settingsIcon).Size(13, 13)
					mui.Text(c, T("Settings")).FontSize(11)
				})
				if settings.Clicked() {
					a.openSubscriptionSettings()
				}
				if primaryButton(c, T("Close")).Clicked() {
					a.SubscriptionOpen = false
				}
			})
			mutedText(c, T("Configure one or more OpenCode Go and Command Code API keys in subscription settings to view each subscription's usage and expiration. Each key is queried separately. Keys are stored in settings.json (mode 0600) and sent only to the matching provider."), 10)
			mui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				mui.Column(c).Gap(12).FillWidth().Children(func() {
					a.subscriptionProviderSection(c, subscriptions.ProviderOpenCodeGo, "OpenCode Go",
						T("Shows the rolling, weekly and monthly usage windows with their reset times."))
					a.subscriptionProviderSection(c, subscriptions.ProviderCommandCode, "Command Code",
						T("Shows the subscription plan, credits used, 5-hour and weekly limits, and the period end."))
				})
			})
			if notice := strings.TrimSpace(a.SettingsWarning); notice != "" {
				mui.Text(c, Tf("Settings: %s", truncate(notice, 120))).FontSize(9).
					TextColor(t.Warning).Tooltip(notice).Shrink(0)
			}
		})
	})
}

func (a *App) subscriptionProviderSection(c *mui.Context, provider, title, description string) {
	keys := a.subscriptionKeys(provider)
	mui.Column(c).Key("subscription-provider:" + provider).Gap(8).FillWidth().Children(func() {
		mui.Text(c, title).FontSize(13).Bold()
		mutedText(c, description, 10)
		if len(keys) == 0 {
			mutedText(c, T("No keys configured. Use Settings to add keys."), 10)
			return
		}
		for i, key := range keys {
			a.subscriptionCard(c, provider, title, i, key)
		}
	})
}

func (a *App) subscriptionCard(c *mui.Context, provider, title string, index int, key string) {
	state := a.subscriptionStateFor(provider, key)
	mui.Column(c).Key(fmt.Sprintf("subscription:%s:%d", provider, index)).Gap(8).FillWidth().Padding(12).
		Radius(10).Border(1, c.Theme().Border).Background(c.Theme().Surface).Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, title).FontSize(13).Bold()
			mutedText(c, Tf("Key %d", index+1), 10)
			if mask := maskSubscriptionKey(key); mask != "" {
				mutedText(c, mask, 9)
			}
			mui.Spacer(c)
			if state.Busy {
				mui.Spinner(c)
				mutedText(c, T("Checking subscription…"), 10)
			}
		})
		if notice := strings.TrimSpace(state.Notice); notice != "" {
			mui.Text(c, notice).FontSize(10).TextColor(c.Theme().Danger).Selectable()
		}
		if state.HasSnapshot {
			switch provider {
			case subscriptions.ProviderOpenCodeGo:
				if state.Snapshot.OpenCodeGo != nil {
					a.openCodeGoUsageView(c, *state.Snapshot.OpenCodeGo)
				}
			case subscriptions.ProviderCommandCode:
				if state.Snapshot.CommandCode != nil {
					a.commandCodeUsageView(c, *state.Snapshot.CommandCode)
				}
			}
			if !state.Snapshot.FetchedAt.IsZero() {
				mutedText(c, Tf("Fetched %s", formatSubscriptionTime(state.Snapshot.FetchedAt)), 9)
			}
		}
	})
}

func (a *App) subscriptionSettingsDialog(c *mui.Context) {
	width, height := c.Size()
	t := c.Theme()
	c.Key("subscription-settings")
	mui.Modal(c, &a.SubscriptionSettingsOpen, func() {
		mui.Column(c).Gap(10).Width(min(float32(760), width-80)).
			Height(min(float32(640), height-96)).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
				mui.Text(c, T("Subscription settings")).FontSize(18).Bold().Grow(1)
				if quietButton(c, T("Back to subscriptions")).FontSize(11).Clicked() {
					a.SubscriptionSettingsOpen = false
				}
				if primaryButton(c, T("Close")).Clicked() {
					a.SubscriptionSettingsOpen = false
					a.SubscriptionOpen = false
				}
			})
			mutedText(c, T("Add one or more API keys for each provider. Each key is queried and shown separately, so multiple subscriptions with the same plan stay apart. Keys are stored in settings.json (mode 0600) and sent only to the matching provider."), 10)
			mui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				mui.Column(c).Gap(12).FillWidth().Children(func() {
					a.subscriptionKeyEditor(c, subscriptions.ProviderOpenCodeGo, "OpenCode Go",
						T("OpenCode Go API key"),
						T("API key from OpenCode Console"),
						T("The key is stored in settings.json (mode 0600), used only for this usage query and sent only to opencode.ai."))
					a.subscriptionKeyEditor(c, subscriptions.ProviderCommandCode, "Command Code",
						T("Command Code API key"),
						T("API key from Command Code"),
						T("The key is stored in settings.json (mode 0600), used only for this usage query and sent only to api.commandcode.ai."))
				})
			})
			if notice := strings.TrimSpace(a.SubscriptionNotice); notice != "" {
				text := mutedText(c, notice, 10).Selectable()
				if strings.HasPrefix(notice, "⚠") {
					text.TextColor(t.Danger)
				}
			}
		})
	})
}

func (a *App) subscriptionKeyEditor(c *mui.Context, provider, title, keyLabel, placeholder, help string) {
	t := c.Theme()
	keys := a.subscriptionKeys(provider)
	mui.Column(c).Key("subscription-settings:"+provider).Gap(8).FillWidth().Padding(12).
		Radius(10).Border(1, t.Border).Background(t.Surface).Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, title).FontSize(14).Bold().Grow(1)
		})
		settingsHeading(c, keyLabel, help)
		if len(keys) == 0 {
			mutedText(c, T("No keys configured."), 10)
		} else {
			// A remove mutates the saved slice; iterate a snapshot so later
			// rows keep their keys during this build.
			for i, key := range slices.Clone(keys) {
				i, key := i, key
				mui.Row(c).Key(fmt.Sprintf("subscription-key:%s:%d", provider, i)).
					FillWidth().Gap(8).AlignItems(mui.Center).Padding(5, 7).Radius(7).
					Background(t.Background).Children(func() {
					mui.Text(c, Tf("Key %d", i+1)).FontSize(11).Bold().Width(56).Shrink(0)
					mui.Text(c, maskSubscriptionKey(key)).FontSize(10).Grow(1).MinWidth(0).SingleLine()
					remove := dangerButton(c, T("Remove")).FontSize(9)
					remove.Label(Tf("Remove %s key %d", title, i+1))
					if remove.Clicked() {
						a.removeSubscriptionKey(provider, i)
					}
				})
			}
		}
		draft := a.subscriptionKeyDraftFor(provider)
		mui.Row(c).Gap(8).AlignItems(mui.Center).FillWidth().Children(func() {
			input := mui.TextInput(c, draft).
				Label(keyLabel).
				Placeholder(placeholder).
				Password()
			if input.Changed() {
				a.SubscriptionNotice = ""
			}
			add := quietButton(c, T("Add key"))
			add.Label(Tf("Add %s key", title))
			add.Disabled(strings.TrimSpace(*draft) == "")
			if input.Submitted() || add.Clicked() {
				a.addSubscriptionKey(provider)
			}
		})
	})
}

func maskSubscriptionKey(key string) string {
	runes := []rune(strings.TrimSpace(key))
	if len(runes) == 0 {
		return ""
	}
	if len(runes) <= 8 {
		return "••••"
	}
	return "••••" + string(runes[len(runes)-4:])
}

func (a *App) openCodeGoUsageView(c *mui.Context, usage subscriptions.OpenCodeGoUsage) {
	mui.Column(c).Gap(6).FillWidth().Padding(8, 10).Radius(8).
		Background(c.Theme().Background).Children(func() {
		for _, row := range []struct {
			label string
			w     subscriptions.Window
		}{
			{T("Rolling"), usage.Rolling},
			{T("Weekly"), usage.Weekly},
			{T("Monthly"), usage.Monthly},
		} {
			a.subscriptionWindowRow(c, row.label, row.w)
		}
	})
}

func (a *App) subscriptionWindowRow(c *mui.Context, label string, window subscriptions.Window) {
	t := c.Theme()
	limited := strings.EqualFold(window.Status, "rate-limited") || strings.EqualFold(window.Status, "limited")
	percent := clampSubscriptionPercent(window.Percent)
	tone := subscriptionTone(t, percent, limited)
	status := Tf("%.0f%% used", percent)
	if limited {
		status = T("Rate limited")
	}
	mui.Column(c).Gap(3).FillWidth().Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, label).FontSize(11).Bold().Width(78).Shrink(0)
			mui.Text(c, status).FontSize(10).TextColor(tone)
			mui.Spacer(c)
			mutedText(c, Tf("Resets %s", formatSubscriptionTime(window.ResetsAt)), 10)
		})
		subscriptionMeter(c, percent, tone)
	})
}

func (a *App) commandCodeUsageView(c *mui.Context, usage subscriptions.CommandCodeUsage) {
	t := c.Theme()
	mui.Column(c).Gap(8).FillWidth().Padding(8, 10).Radius(8).
		Background(t.Background).Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			if usage.PlanName != "" {
				mui.Text(c, usage.PlanName).FontSize(12).Bold().TextColor(t.Accent)
			}
			if usage.UserName != "" {
				mutedText(c, usage.UserName, 10)
			}
			mui.Spacer(c)
			status := subscriptionStatusLabel(usage.Status)
			if usage.HasSub {
				renewal := T("Renews automatically")
				if usage.CancelEnd {
					renewal = T("Cancels at period end")
				}
				if status == "" {
					status = renewal
				} else {
					status += " · " + renewal
				}
			}
			if status != "" {
				mutedText(c, status, 10)
			}
		})
		if usage.FiveHour.Cap > 0 || usage.FiveHour.Used > 0 {
			a.commandCodeLimitRow(c, T("5-hour window"), usage.FiveHour)
		}
		if usage.Weekly.Cap > 0 || usage.Weekly.Used > 0 {
			a.commandCodeLimitRow(c, T("Weekly window"), usage.Weekly)
		}
		if usage.HasCredits && usage.TotalPool > 0 {
			percent := clampSubscriptionPercent(usage.UsagePercent)
			detail := fmt.Sprintf("%s / %s", formatSubscriptionUSD(usage.Used), formatSubscriptionUSD(usage.TotalPool))
			tooltip := Tf("Used %s · Monthly %s · Purchased %s · Free %s",
				formatSubscriptionUSD(usage.Used),
				formatSubscriptionUSD(usage.MonthlyRemaining),
				formatSubscriptionUSD(usage.PurchasedRemaining),
				formatSubscriptionUSD(usage.FreeRemaining))
			reset := ""
			if usage.HasSub && !usage.PeriodEnd.IsZero() {
				reset = Tf("Resets %s", formatSubscriptionResetWithDays(usage.PeriodEnd))
			}
			a.commandCodeUsageRow(c, T("Monthly"), percent, detail, reset, usage.UsagePercent >= 100, tooltip)
		}
		if !usage.HasSub {
			mutedText(c, T("No active subscription found for this key."), 10)
		}
		if usage.Requests > 0 || usage.TokensIn > 0 || usage.TokensOut > 0 {
			var parts []string
			if usage.Requests > 0 {
				parts = append(parts, Tf("%d requests", usage.Requests))
			}
			if usage.TokensIn > 0 || usage.TokensOut > 0 {
				parts = append(parts, Tf("%s in · %s out",
					formatCount(int(usage.TokensIn)), formatCount(int(usage.TokensOut))))
			}
			mutedText(c, strings.Join(parts, " · "), 10)
		}
	})
}

func (a *App) commandCodeLimitRow(c *mui.Context, label string, limit subscriptions.WindowLimit) {
	percent := 0.0
	if limit.Cap > 0 {
		percent = clampSubscriptionPercent(limit.Used / limit.Cap * 100)
	}
	exceeded := limit.Exceeded || (limit.Cap > 0 && limit.Used >= limit.Cap)
	detail := fmt.Sprintf("%s / %s", formatSubscriptionUSD(limit.Used), formatSubscriptionUSD(limit.Cap))
	reset := ""
	if !limit.ResetAt.IsZero() {
		reset = Tf("Resets %s", formatSubscriptionTime(limit.ResetAt))
	}
	a.commandCodeUsageRow(c, label, percent, detail, reset, exceeded, "")
}

// commandCodeUsageRow matches the compact OpenCode Go window row: label,
// colored percentage, dollar detail, reset time and one thin meter.
func (a *App) commandCodeUsageRow(c *mui.Context, label string, percent float64, detail, reset string, limited bool, tooltip string) {
	t := c.Theme()
	percent = clampSubscriptionPercent(percent)
	tone := subscriptionTone(t, percent, limited)
	mui.Column(c).Gap(3).FillWidth().Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, label).FontSize(11).Bold().Width(100).Shrink(0)
			mui.Text(c, Tf("%.0f%% used", percent)).FontSize(10).TextColor(tone)
			if detail != "" {
				text := mutedText(c, detail, 10)
				if tooltip != "" {
					text.Tooltip(tooltip)
				}
			}
			mui.Spacer(c)
			if reset != "" {
				mutedText(c, reset, 10)
			}
		})
		subscriptionMeter(c, percent, tone)
	})
}

func formatSubscriptionResetWithDays(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	text := formatSubscriptionTime(at)
	days := int(math.Ceil(time.Until(at).Hours() / 24))
	if days >= 0 {
		return Tf("%s (%d days left)", text, days)
	}
	return Tf("%s (expired)", text)
}

func subscriptionMeter(c *mui.Context, percent float64, tone mui.Color) {
	t := c.Theme()
	percent = clampSubscriptionPercent(percent)
	mui.Box(c).FillWidth().Height(6).Shrink(0).AccessHidden(true).
		Draw(func(p *mui.Painter, r mui.Rect) {
			p.Fill(r, t.Border.Alpha(0.65), 3)
			if percent > 0 {
				p.Fill(mui.Rect{X: r.X, Y: r.Y, W: r.W * float32(percent/100), H: r.H}, tone, 3)
			}
		})
}

func clampSubscriptionPercent(percent float64) float64 {
	if math.IsNaN(percent) || percent < 0 {
		return 0
	}
	if percent > 100 {
		return 100
	}
	return percent
}

// subscriptionTone colors by remaining allowance, not by the amount already
// used: 6% used is healthy (green), while 6% remaining is nearly exhausted
// (red). The Command Code windowLimits.limited flag only says that rolling
// limits are configured, so it must not be treated as rate limiting.
func subscriptionTone(t *mui.Theme, usedPercent float64, limited bool) mui.Color {
	remaining := 100 - clampSubscriptionPercent(usedPercent)
	switch {
	case limited || remaining <= 10:
		return t.Danger
	case remaining <= 25:
		return t.Warning
	default:
		return t.Success
	}
}

func subscriptionStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		return T("Active")
	case "trialing":
		return T("Trialing")
	case "past_due":
		return T("Past due")
	case "canceled":
		return T("Canceled")
	case "incomplete":
		return T("Incomplete")
	case "unpaid":
		return T("Unpaid")
	default:
		return strings.TrimSpace(status)
	}
}

func formatSubscriptionTime(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return at.Local().Format("2006-01-02 15:04")
}

func formatSubscriptionUSD(amount float64) string {
	if amount > 0 && amount < 0.01 {
		return fmt.Sprintf("$%.4f", amount)
	}
	return fmt.Sprintf("$%.2f", amount)
}
