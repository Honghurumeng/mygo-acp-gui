package ui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/subscriptions"
)

// subscriptionState is one provider's transient panel state. Only the key is
// persisted (in settings.json); usage snapshots and notices live in memory.
type subscriptionState struct {
	Busy        bool
	HasSnapshot bool
	Snapshot    subscriptions.Snapshot
	Notice      string
	Version     uint64
	Cancel      context.CancelFunc
}

func (a *App) subscriptionStateFor(provider string) *subscriptionState {
	if provider == subscriptions.ProviderOpenCodeGo {
		return &a.OpenCodeGoSub
	}
	return &a.CommandCodeSub
}

func (a *App) subscriptionDraftFor(provider string) *string {
	if provider == subscriptions.ProviderOpenCodeGo {
		return &a.SubscriptionDrafts.OpenCodeGoKey
	}
	return &a.SubscriptionDrafts.CommandCodeKey
}

func (a *App) subscriptionSavedKey(provider string) string {
	saved := a.Subscriptions.Normalize()
	if provider == subscriptions.ProviderOpenCodeGo {
		return saved.OpenCodeGoKey
	}
	return saved.CommandCodeKey
}

func (a *App) setSubscriptionSavedKey(provider, key string) {
	if provider == subscriptions.ProviderOpenCodeGo {
		a.Subscriptions.OpenCodeGoKey = key
	} else {
		a.Subscriptions.CommandCodeKey = key
	}
	a.Subscriptions = a.Subscriptions.Normalize()
}

func (a *App) openSubscriptions() {
	a.SubscriptionDrafts = a.Subscriptions.Normalize()
	a.SubscriptionOpen = true
	for _, provider := range []string{subscriptions.ProviderOpenCodeGo, subscriptions.ProviderCommandCode} {
		state := a.subscriptionStateFor(provider)
		state.Notice = ""
		if a.subscriptionSavedKey(provider) == "" {
			// Clear a previous key's result so a reopened empty card never
			// shows an old provider's numbers.
			state.Version++
			if state.Cancel != nil {
				state.Cancel()
				state.Cancel = nil
			}
			state.Busy = false
			state.HasSnapshot = false
			state.Snapshot = subscriptions.Snapshot{}
			continue
		}
		a.refreshSubscription(provider)
	}
}

func (a *App) saveSubscriptionKey(provider string) {
	state := a.subscriptionStateFor(provider)
	draft, err := subscriptions.ValidateKey(*a.subscriptionDraftFor(provider))
	if err != nil {
		if errors.Is(err, subscriptions.ErrMissingKey) {
			a.clearSubscriptionKey(provider)
			return
		}
		state.Notice = "⚠ " + T("The API key contains spaces or control characters.")
		return
	}
	old := a.subscriptionSavedKey(provider)
	if old != draft {
		state.Version++
		if state.Cancel != nil {
			state.Cancel()
			state.Cancel = nil
		}
		state.Busy = false
		state.HasSnapshot = false
		state.Snapshot = subscriptions.Snapshot{}
	}
	a.setSubscriptionSavedKey(provider, draft)
	*a.subscriptionDraftFor(provider) = draft
	if err := a.persistSettings(); err != nil {
		a.setSubscriptionSavedKey(provider, old)
		state.Notice = "⚠ " + Tf("Could not save subscription settings: %s", err.Error())
		return
	}
	state.Notice = ""
	a.refreshSubscription(provider)
}

func (a *App) clearSubscriptionKey(provider string) {
	state := a.subscriptionStateFor(provider)
	old := a.subscriptionSavedKey(provider)
	state.Version++
	if state.Cancel != nil {
		state.Cancel()
		state.Cancel = nil
	}
	state.Busy = false
	state.HasSnapshot = false
	state.Snapshot = subscriptions.Snapshot{}
	state.Notice = ""
	a.setSubscriptionSavedKey(provider, "")
	*a.subscriptionDraftFor(provider) = ""
	if err := a.persistSettings(); err != nil {
		a.setSubscriptionSavedKey(provider, old)
		*a.subscriptionDraftFor(provider) = old
		state.Notice = "⚠ " + Tf("Could not save subscription settings: %s", err.Error())
		return
	}
	if old != "" {
		state.Notice = T("Key cleared.")
	}
}

func (a *App) refreshSubscription(provider string) {
	if a == nil || a.closed.Load() {
		return
	}
	state := a.subscriptionStateFor(provider)
	key, err := subscriptions.ValidateKey(a.subscriptionSavedKey(provider))
	if err != nil {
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
	if !a.SubscriptionOpen {
		return
	}
	width, height := c.Size()
	t := c.Theme()
	c.Key("subscriptions")
	mui.Modal(c, &a.SubscriptionOpen, func() {
		mui.Column(c).Gap(10).Width(min(float32(760), width-80)).
			Height(min(float32(640), height-96)).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
				mui.Text(c, T("Subscriptions")).FontSize(18).Bold().Grow(1)
				if primaryButton(c, T("Close")).Clicked() {
					a.SubscriptionOpen = false
				}
			})
			mutedText(c, T("Enter an OpenCode Go key and a Command Code key to view each subscription's usage and expiration. Keys are stored in settings.json (mode 0600) and sent only to the matching provider."), 10)
			mui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				mui.Column(c).Gap(12).FillWidth().Children(func() {
					a.subscriptionCard(c, subscriptions.ProviderOpenCodeGo, "OpenCode Go",
						T("OpenCode Go API key"),
						T("API key from OpenCode Console"),
						T("The key is stored in settings.json (mode 0600), used only for this usage query and sent only to opencode.ai."),
						T("Shows the rolling, weekly and monthly usage windows with their reset times."))
					a.subscriptionCard(c, subscriptions.ProviderCommandCode, "Command Code",
						T("Command Code API key"),
						T("API key from Command Code"),
						T("The key is stored in settings.json (mode 0600), used only for this usage query and sent only to api.commandcode.ai."),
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

func (a *App) subscriptionCard(c *mui.Context, provider, title, keyLabel, placeholder, help, description string) {
	t := c.Theme()
	state := a.subscriptionStateFor(provider)
	mui.Column(c).Key("subscription:"+provider).Gap(8).FillWidth().Padding(12).
		Radius(10).Border(1, t.Border).Background(t.Surface).Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, title).FontSize(14).Bold().Grow(1)
			if a.subscriptionSavedKey(provider) != "" {
				mutedText(c, T("Key saved"), 9)
			} else {
				mutedText(c, T("No key configured"), 9)
			}
		})
		mutedText(c, description, 10)
		mui.Column(c).Gap(4).Children(func() {
			settingsHeading(c, keyLabel, help)
			mui.TextInput(c, a.subscriptionDraftFor(provider)).
				Label(keyLabel).
				Placeholder(placeholder).
				Password()
		})
		mui.Row(c).Gap(8).Wrap().AlignItems(mui.Center).Children(func() {
			save := primaryButton(c, T("Save key")).Label(Tf("Save %s key", title))
			if save.Clicked() {
				a.saveSubscriptionKey(provider)
			}
			refresh := quietButton(c, T("Refresh")).Label(Tf("Refresh %s subscription", title))
			refresh.Disabled(state.Busy || a.subscriptionSavedKey(provider) == "")
			if refresh.Clicked() {
				a.refreshSubscription(provider)
			}
			clear := quietButton(c, T("Clear key")).Label(Tf("Clear %s key", title))
			clear.Disabled(a.subscriptionSavedKey(provider) == "")
			if clear.Clicked() {
				a.clearSubscriptionKey(provider)
			}
			if state.Busy {
				mui.Spinner(c)
				mutedText(c, T("Checking subscription…"), 10)
			}
		})
		if notice := strings.TrimSpace(state.Notice); notice != "" {
			text := mutedText(c, notice, 10).Selectable()
			if strings.HasPrefix(notice, "⚠") {
				text.TextColor(t.Danger)
			}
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
			if usage.Status != "" {
				mutedText(c, subscriptionStatusLabel(usage.Status), 10)
			}
		})
		if usage.HasCredits && usage.TotalPool > 0 {
			percent := clampSubscriptionPercent(usage.UsagePercent)
			tone := subscriptionTone(t, percent, usage.WindowLimited || usage.UsagePercent >= 100)
			mui.Column(c).Gap(3).FillWidth().Children(func() {
				mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
					mui.Text(c, Tf("%.0f%% used", percent)).FontSize(11).Bold().TextColor(tone)
					mui.Spacer(c)
					mutedText(c, Tf("%s of %s remaining", formatSubscriptionUSD(usage.TotalRemaining), formatSubscriptionUSD(usage.TotalPool)), 10)
				})
				subscriptionMeter(c, percent, tone)
				mutedText(c, Tf("Used %s · Monthly %s · Purchased %s · Free %s",
					formatSubscriptionUSD(usage.Used),
					formatSubscriptionUSD(usage.MonthlyRemaining),
					formatSubscriptionUSD(usage.PurchasedRemaining),
					formatSubscriptionUSD(usage.FreeRemaining)), 9)
			})
		}
		if usage.HasSub {
			expires := formatSubscriptionTime(usage.PeriodEnd)
			if !usage.PeriodEnd.IsZero() {
				days := int(math.Ceil(time.Until(usage.PeriodEnd).Hours() / 24))
				if days >= 0 {
					expires = Tf("%s (%d days left)", expires, days)
				} else {
					expires = Tf("%s (expired)", expires)
				}
			}
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T("Expires")).FontSize(11).Bold().Width(78).Shrink(0)
				mui.Text(c, expires).FontSize(11).Grow(1)
				if usage.CancelEnd {
					mutedText(c, T("Cancels at period end"), 9)
				}
			})
			mutedText(c, Tf("Current period: %s → %s",
				formatSubscriptionTime(usage.PeriodFrom),
				formatSubscriptionTime(usage.PeriodEnd)), 9)
			if !usage.CancelEnd {
				mutedText(c, T("Renews automatically"), 9)
			}
		} else {
			mutedText(c, T("No active subscription found for this key."), 10)
		}
		if usage.FiveHour.Cap > 0 || usage.FiveHour.Used > 0 {
			a.commandCodeLimitRow(c, T("5-hour window"), usage.FiveHour)
		}
		if usage.Weekly.Cap > 0 || usage.Weekly.Used > 0 {
			a.commandCodeLimitRow(c, T("Weekly window"), usage.Weekly)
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
	t := c.Theme()
	percent := 0.0
	if limit.Cap > 0 {
		percent = clampSubscriptionPercent(limit.Used / limit.Cap * 100)
	}
	exceeded := limit.Exceeded || (limit.Cap > 0 && limit.Used >= limit.Cap)
	tone := subscriptionTone(t, percent, exceeded)
	mui.Column(c).Gap(3).FillWidth().Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			mui.Text(c, label).FontSize(11).Bold().Width(100).Shrink(0)
			mui.Text(c, fmt.Sprintf("%s / %s", formatSubscriptionUSD(limit.Used), formatSubscriptionUSD(limit.Cap))).
				FontSize(10).TextColor(tone)
			mui.Spacer(c)
			if !limit.ResetAt.IsZero() {
				mutedText(c, Tf("Resets %s", formatSubscriptionTime(limit.ResetAt)), 10)
			}
		})
		subscriptionMeter(c, percent, tone)
	})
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

func subscriptionTone(t *mui.Theme, percent float64, limited bool) mui.Color {
	switch {
	case limited || percent >= 95:
		return t.Danger
	case percent >= 75:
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
