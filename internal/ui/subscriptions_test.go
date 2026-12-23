package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/settings"
	"github.com/reed/acp-gui/internal/subscriptions"
)

func newSubscriptionsApp(t *testing.T) (*App, *mui.Tester) {
	t.Helper()
	app := New(Options{
		Version:   "test",
		DataDir:   t.TempDir(),
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "offline", Name: "Offline agent"}},
	})
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() { app.Shutdown(); app.Flush() })
	return app, tt
}

func subscriptionSetField(t *testing.T, tt *mui.Tester, label, value string) {
	t.Helper()
	field, ok := tt.AccessByRole(mui.RoleTextField, label)
	for step := 0; ok && (field.Offscreen || field.Bounds.H < 16) && step < 30; step++ {
		tt.Scroll(530, 380, 0, 40)
		tt.Frame()
		field, ok = tt.AccessByRole(mui.RoleTextField, label)
	}
	if !ok || field.Offscreen || field.Bounds.H < 16 {
		t.Fatalf("field %q is not reachable: %+v; texts: %q", label, field, tt.Texts())
	}
	tt.ClickAt(field.Bounds.X+6, field.Bounds.Y+field.Bounds.H/2)
	tt.Key(mui.Cmd, mui.KeyA)
	if value == "" {
		tt.Key(0, mui.KeyBackspace)
	} else {
		tt.Type(value)
	}
	tt.Frame()
}

func TestSubscriptionsPanelSavesKeysShowsUsageAndPersists(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.English)
	app, tt := newSubscriptionsApp(t)
	tt.Frame()

	var mu sync.Mutex
	type call struct{ provider, key string }
	var calls []call
	openCodeReset := time.Date(2027, 1, 11, 5, 6, 36, 0, time.UTC)
	periodEnd := time.Now().Add(20 * 24 * time.Hour).UTC().Truncate(time.Minute)
	app.fetchSubscription = func(ctx context.Context, provider, key string) (subscriptions.Snapshot, error) {
		mu.Lock()
		calls = append(calls, call{provider, key})
		mu.Unlock()
		switch provider {
		case subscriptions.ProviderOpenCodeGo:
			return subscriptions.Snapshot{
				Provider:  provider,
				FetchedAt: time.Now(),
				OpenCodeGo: &subscriptions.OpenCodeGoUsage{
					Rolling: subscriptions.Window{Status: "ok", Percent: 1, ResetsAt: openCodeReset},
					Weekly:  subscriptions.Window{Status: "rate-limited", Percent: 100, ResetsAt: openCodeReset},
					Monthly: subscriptions.Window{Status: "ok", Percent: 63, ResetsAt: openCodeReset},
				},
			}, nil
		case subscriptions.ProviderCommandCode:
			return subscriptions.Snapshot{
				Provider:  provider,
				FetchedAt: time.Now(),
				CommandCode: &subscriptions.CommandCodeUsage{
					UserName: "Reed Qu", PlanID: "individual-goat", PlanName: "GOAT", Status: "active",
					HasSub: true, PeriodFrom: periodEnd.AddDate(0, -1, 0), PeriodEnd: periodEnd,
					MonthlyRemaining: 65.945, TotalRemaining: 65.945, TotalPool: 70, Used: 4.055, UsagePercent: 5.79,
					HasCredits: true,
					FiveHour:   subscriptions.WindowLimit{Used: 1.5, Cap: 14, ResetAt: periodEnd},
					Weekly:     subscriptions.WindowLimit{Used: 4.055, Cap: 35, ResetAt: periodEnd},
					Requests:   2296,
					TokensIn:   393336976,
					TokensOut:  3354265,
					TotalCost:  4.055,
				},
			}, nil
		}
		return subscriptions.Snapshot{}, errors.New("unexpected provider")
	}

	if err := tt.Click("Subscriptions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.SubscriptionOpen || !tt.HasText("Subscriptions") {
		t.Fatalf("subscriptions panel did not open; texts: %q", tt.Texts())
	}
	for _, label := range []string{"OpenCode Go", "Command Code", "OpenCode Go API key", "Command Code API key"} {
		if !tt.HasText(label) {
			t.Errorf("panel missing %q; texts: %q", label, tt.Texts())
		}
	}

	subscriptionSetField(t, tt, "OpenCode Go API key", "  sk-go-key  ")
	if app.Subscriptions.OpenCodeGoKey != "" {
		t.Fatal("editing the draft saved the key before Save")
	}
	if err := tt.Click("Save OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.OpenCodeGoSub.HasSnapshot })
	if app.Subscriptions.OpenCodeGoKey != "sk-go-key" {
		t.Fatalf("saved OpenCode Go key = %q", app.Subscriptions.OpenCodeGoKey)
	}
	if file := loadPersistedSettings(t, app.DataDir); file.Subscriptions.OpenCodeGoKey != "sk-go-key" {
		t.Fatalf("persisted subscriptions = %+v", file.Subscriptions)
	}
	mu.Lock()
	first := append([]call(nil), calls...)
	mu.Unlock()
	if len(first) != 1 || first[0].provider != subscriptions.ProviderOpenCodeGo || first[0].key != "sk-go-key" {
		t.Fatalf("fetch calls = %+v", first)
	}
	if !tt.HasText("63% used") || !tt.HasText("Rate limited") || !tt.HasText("Rolling") || !tt.HasText("Monthly") {
		t.Fatalf("OpenCode Go usage missing; texts: %q", tt.Texts())
	}
	expectedReset := "Resets " + formatSubscriptionTime(openCodeReset)
	if !tt.HasText(expectedReset) {
		t.Fatalf("reset time %q missing; texts: %q", expectedReset, tt.Texts())
	}
	if strings.Contains(strings.Join(tt.Texts(), " "), "sk-go-key") {
		t.Fatal("saved key is shown in the panel")
	}

	// The Command Code card is below the first one; scroll it into view.
	subscriptionSetField(t, tt, "Command Code API key", "user-code-key")
	if err := tt.Click("Save Command Code key"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return app.CommandCodeSub.HasSnapshot })
	if app.Subscriptions.CommandCodeKey != "user-code-key" {
		t.Fatalf("saved Command Code key = %q", app.Subscriptions.CommandCodeKey)
	}
	if file := loadPersistedSettings(t, app.DataDir); file.Subscriptions.CommandCodeKey != "user-code-key" {
		t.Fatalf("persisted subscriptions = %+v", file.Subscriptions)
	}
	for _, text := range []string{"GOAT", "Active", "Expires", "5-hour window", "Weekly window", "2296 requests", "393.3M in · 3.4M out"} {
		if !tt.HasText(text) {
			t.Errorf("Command Code usage missing %q; texts: %q", text, tt.Texts())
		}
	}
	if !tt.HasText(formatSubscriptionTime(periodEnd)) && !tt.HasText(formatSubscriptionTime(periodEnd)+" (20 days left)") {
		// The expiry row includes the day count; check the formatted date.
		found := false
		for _, text := range tt.Texts() {
			if strings.Contains(text, formatSubscriptionTime(periodEnd)) {
				found = true
			}
		}
		if !found {
			t.Errorf("subscription expiry %q missing; texts: %q", formatSubscriptionTime(periodEnd), tt.Texts())
		}
	}

	// Reopening loads the saved keys and refreshes both providers.
	app.SubscriptionOpen = false
	app.openSubscriptions()
	waitFor(t, app, tt, func() bool {
		return !app.OpenCodeGoSub.Busy && !app.CommandCodeSub.Busy && app.OpenCodeGoSub.HasSnapshot && app.CommandCodeSub.HasSnapshot
	})
	mu.Lock()
	afterReopen := len(calls)
	mu.Unlock()
	if afterReopen != 4 {
		t.Fatalf("fetch calls after reopen = %d, want 4", afterReopen)
	}

	// Refresh uses the saved key even when the draft has unsaved edits.
	app.SubscriptionDrafts.OpenCodeGoKey = "unsaved-draft"
	tt.Frame()
	if err := tt.Click("Refresh OpenCode Go subscription"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return !app.OpenCodeGoSub.Busy })
	mu.Lock()
	last := calls[len(calls)-1]
	mu.Unlock()
	if last.provider != subscriptions.ProviderOpenCodeGo || last.key != "sk-go-key" {
		t.Fatalf("refresh used %+v, want saved key", last)
	}

	// Clearing removes the key, the draft and the cached snapshot.
	if err := tt.Click("Clear OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Subscriptions.OpenCodeGoKey != "" || app.SubscriptionDrafts.OpenCodeGoKey != "" || app.OpenCodeGoSub.HasSnapshot {
		t.Fatalf("cleared state: saved=%q draft=%q snapshot=%v", app.Subscriptions.OpenCodeGoKey, app.SubscriptionDrafts.OpenCodeGoKey, app.OpenCodeGoSub.HasSnapshot)
	}
	if file := loadPersistedSettings(t, app.DataDir); file.Subscriptions.OpenCodeGoKey != "" {
		t.Fatalf("cleared key persisted: %+v", file.Subscriptions)
	}
	data, err := os.ReadFile(filepath.Join(app.DataDir, "settings.json"))
	if err != nil || strings.Contains(string(data), "sk-go-key") {
		t.Fatalf("cleared key survived in settings.json: %v", err)
	}
	if tt.HasText("63% used") {
		t.Fatal("cleared OpenCode Go snapshot still shown")
	}
}

func TestSubscriptionsPanelRejectsInvalidKeysAndShowsErrorsInBothLanguages(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.English)
	app, tt := newSubscriptionsApp(t)
	tt.Frame()

	var mu sync.Mutex
	var keys []string
	app.fetchSubscription = func(ctx context.Context, provider, key string) (subscriptions.Snapshot, error) {
		mu.Lock()
		keys = append(keys, provider+":"+key)
		mu.Unlock()
		if provider == subscriptions.ProviderOpenCodeGo {
			return subscriptions.Snapshot{}, context.DeadlineExceeded
		}
		return subscriptions.Snapshot{}, errors.New("Command Code: HTTP 403: key rejected")
	}
	app.openSubscriptions()
	tt.Frame()

	subscriptionSetField(t, tt, "OpenCode Go API key", "bad key")
	if err := tt.Click("Save OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Subscriptions.OpenCodeGoKey != "" || !tt.HasText(T("The API key contains spaces or control characters.")) {
		t.Fatalf("invalid key saved or no notice; saved=%q texts=%q", app.Subscriptions.OpenCodeGoKey, tt.Texts())
	}

	subscriptionSetField(t, tt, "OpenCode Go API key", "go-key")
	if err := tt.Click("Save OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return strings.Contains(app.OpenCodeGoSub.Notice, "timed out") })
	if !tt.HasText("⚠ " + T("Subscription request timed out. Check the network or try again.")) {
		t.Fatalf("timeout notice missing; texts: %q", tt.Texts())
	}

	subscriptionSetField(t, tt, "Command Code API key", "code-key")
	if err := tt.Click("Save Command Code key"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return strings.Contains(app.CommandCodeSub.Notice, "HTTP 403") })
	if !tt.HasText("⚠ Command Code: HTTP 403: key rejected") {
		t.Fatalf("Command Code error missing; texts: %q", tt.Texts())
	}
	mu.Lock()
	got := append([]string(nil), keys...)
	mu.Unlock()
	for _, call := range got {
		if strings.Contains(call, "bad key") || strings.Contains(call, "go-key") && !strings.HasSuffix(call, "go-key") {
			t.Fatalf("unexpected fetch call %q", call)
		}
	}

	// Switching to Chinese updates the panel and its accessible buttons.
	app.Language = i18n.Chinese
	app.applyLanguage()
	tt.Frame()
	for _, label := range []string{"订阅", "保存 OpenCode Go Key", "刷新 OpenCode Go 订阅", "清除 Command Code Key", "到期时间"} {
		// Expires only exists when a snapshot is shown, so check accessible
		// labels and visible panel copy here.
		if label == "到期时间" {
			continue
		}
		if _, ok := tt.Access(label); !ok && !tt.HasText(label) {
			t.Errorf("Chinese panel missing %q; texts: %q", label, tt.Texts())
		}
	}
	if !tt.HasText("订阅") || !tt.HasText("填写 OpenCode Go 和 Command Code 的 Key，即可查看各自订阅的用量和过期时间。Key 保存在 settings.json（权限 0600）中，只会发送给对应的服务。") {
		t.Fatalf("Chinese panel copy missing; texts: %q", tt.Texts())
	}
	if file := loadPersistedSettings(t, app.DataDir); file.Subscriptions != (settings.Subscriptions{OpenCodeGoKey: "go-key", CommandCodeKey: "code-key"}) {
		t.Fatalf("persisted subscriptions = %+v", file.Subscriptions)
	}
}

func TestSubscriptionsPanelChineseUsageLabels(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.Chinese)
	app, tt := newSubscriptionsApp(t)
	app.Language = i18n.Chinese
	app.applyLanguage()
	reset := time.Date(2027, 1, 11, 5, 6, 36, 0, time.UTC)
	end := time.Date(2027, 1, 19, 12, 36, 8, 0, time.UTC)
	app.fetchSubscription = func(ctx context.Context, provider, key string) (subscriptions.Snapshot, error) {
		if provider == subscriptions.ProviderOpenCodeGo {
			return subscriptions.Snapshot{Provider: provider, FetchedAt: time.Now(), OpenCodeGo: &subscriptions.OpenCodeGoUsage{
				Rolling: subscriptions.Window{Status: "ok", Percent: 1, ResetsAt: reset},
				Weekly:  subscriptions.Window{Status: "rate-limited", Percent: 100, ResetsAt: reset},
				Monthly: subscriptions.Window{Status: "ok", Percent: 63, ResetsAt: reset},
			}}, nil
		}
		return subscriptions.Snapshot{Provider: provider, FetchedAt: time.Now(), CommandCode: &subscriptions.CommandCodeUsage{
			PlanName: "GOAT", Status: "active", HasSub: true, PeriodFrom: end.AddDate(0, -1, 0), PeriodEnd: end,
			MonthlyRemaining: 65.945, TotalRemaining: 65.945, TotalPool: 70, Used: 4.055, UsagePercent: 5.79,
			HasCredits: true, FiveHour: subscriptions.WindowLimit{Used: 1.5, Cap: 14, ResetAt: end},
			Weekly: subscriptions.WindowLimit{Used: 4.055, Cap: 35, ResetAt: end},
		}}, nil
	}
	app.Subscriptions = settings.Subscriptions{OpenCodeGoKey: "go-key", CommandCodeKey: "code-key"}
	app.openSubscriptions()
	tt.Frame()
	waitFor(t, app, tt, func() bool { return app.OpenCodeGoSub.HasSnapshot && app.CommandCodeSub.HasSnapshot })
	for _, text := range []string{"订阅", "滚动", "每周", "每月", "已用 63%", "已限流", "GOAT", "生效中", "到期时间", "5 小时窗口", "每周窗口", "自动续订"} {
		found := tt.HasText(text)
		if !found {
			for _, candidate := range tt.Texts() {
				if strings.Contains(candidate, text) {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("Chinese usage missing %q; texts: %q", text, tt.Texts())
		}
	}
}
