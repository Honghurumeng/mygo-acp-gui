package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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

func testSubscriptionState(t *testing.T, app *App, provider, key string) *subscriptionState {
	t.Helper()
	state := app.SubscriptionStates[subscriptionStateID(provider, key)]
	if state == nil {
		t.Fatalf("missing subscription state for %s; states: %+v", provider, app.SubscriptionStates)
	}
	return state
}

func openSubscriptionSettings(t *testing.T, app *App, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("Subscription settings"); err != nil {
		if err2 := tt.Click("订阅设置"); err2 != nil {
			t.Fatal(err)
		}
	}
	tt.Frame()
	if !app.SubscriptionSettingsOpen || !app.SubscriptionOpen {
		t.Fatalf("subscription settings did not open; texts: %q", tt.Texts())
	}
}

func backToSubscriptions(t *testing.T, app *App, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("Back to subscriptions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.SubscriptionSettingsOpen || !app.SubscriptionOpen {
		t.Fatal("Back did not return to subscriptions")
	}
}

func TestSubscriptionsPanelAddsMultipleKeysShowsUsageAndPersists(t *testing.T) {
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
			monthly := 63.0
			if key == "sk-go-two" {
				monthly = 12
			}
			return subscriptions.Snapshot{
				Provider:  provider,
				FetchedAt: time.Now(),
				OpenCodeGo: &subscriptions.OpenCodeGoUsage{
					Rolling: subscriptions.Window{Status: "ok", Percent: 1, ResetsAt: openCodeReset},
					Weekly:  subscriptions.Window{Status: "rate-limited", Percent: 100, ResetsAt: openCodeReset},
					Monthly: subscriptions.Window{Status: "ok", Percent: monthly, ResetsAt: openCodeReset},
				},
			}, nil
		case subscriptions.ProviderCommandCode:
			name := "Reed One"
			used := 4.055
			if key == "user-code-two" {
				name = "Reed Two"
				used = 14
			}
			return subscriptions.Snapshot{
				Provider:  provider,
				FetchedAt: time.Now(),
				CommandCode: &subscriptions.CommandCodeUsage{
					UserName: name, PlanID: "individual-goat", PlanName: "GOAT", Status: "active",
					HasSub: true, PeriodFrom: periodEnd.AddDate(0, -1, 0), PeriodEnd: periodEnd,
					MonthlyRemaining: 70 - used, TotalRemaining: 70 - used, TotalPool: 70, Used: used, UsagePercent: used / 70 * 100,
					HasCredits: true,
					FiveHour:   subscriptions.WindowLimit{Used: 1.5, Cap: 14, ResetAt: periodEnd},
					Weekly:     subscriptions.WindowLimit{Used: 4.055, Cap: 35, ResetAt: periodEnd},
					Requests:   2296,
					TokensIn:   393336976,
					TokensOut:  3354265,
					TotalCost:  used,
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
	if _, ok := tt.AccessByRole(mui.RoleTextField, "OpenCode Go API key"); ok {
		t.Fatal("key inputs belong in the separate subscription settings panel")
	}
	for _, label := range []string{"OpenCode Go", "Command Code", "Subscription settings", "Refresh subscriptions"} {
		if _, ok := tt.Access(label); !ok && !tt.HasText(label) {
			t.Errorf("panel missing %q; texts: %q", label, tt.Texts())
		}
	}

	openSubscriptionSettings(t, app, tt)
	for _, label := range []string{"OpenCode Go API key", "Command Code API key"} {
		if !tt.HasText(label) {
			t.Errorf("settings missing %q; texts: %q", label, tt.Texts())
		}
	}

	// Adding a key stores the trimmed value after Add, not while typing.
	subscriptionSetField(t, tt, "OpenCode Go API key", "  sk-go-one  ")
	if len(app.Subscriptions.OpenCodeGoKeys) != 0 {
		t.Fatal("editing the draft saved the key before Add")
	}
	if err := tt.Click("Add OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return testSubscriptionState(t, app, subscriptions.ProviderOpenCodeGo, "sk-go-one").HasSnapshot
	})
	if !reflect.DeepEqual(app.Subscriptions.OpenCodeGoKeys, []string{"sk-go-one"}) {
		t.Fatalf("saved OpenCode Go keys = %+v", app.Subscriptions.OpenCodeGoKeys)
	}
	if file := loadPersistedSettings(t, app.DataDir); !reflect.DeepEqual(file.Subscriptions.OpenCodeGoKeys, []string{"sk-go-one"}) {
		t.Fatalf("persisted subscriptions = %+v", file.Subscriptions)
	}
	if !tt.HasText("Key added.") {
		t.Fatalf("add notice missing; texts: %q", tt.Texts())
	}

	subscriptionSetField(t, tt, "OpenCode Go API key", "sk-go-two")
	if err := tt.Click("Add OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return testSubscriptionState(t, app, subscriptions.ProviderOpenCodeGo, "sk-go-two").HasSnapshot
	})

	// Two different Command Code keys may hold the same plan; both stay visible.
	subscriptionSetField(t, tt, "Command Code API key", "user-code-one")
	if err := tt.Click("Add Command Code key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return testSubscriptionState(t, app, subscriptions.ProviderCommandCode, "user-code-one").HasSnapshot
	})
	subscriptionSetField(t, tt, "Command Code API key", "user-code-two")
	if err := tt.Click("Add Command Code key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return testSubscriptionState(t, app, subscriptions.ProviderCommandCode, "user-code-two").HasSnapshot
	})

	wantSaved := settings.Subscriptions{
		OpenCodeGoKeys:  []string{"sk-go-one", "sk-go-two"},
		CommandCodeKeys: []string{"user-code-one", "user-code-two"},
	}
	if !reflect.DeepEqual(app.Subscriptions, wantSaved) {
		t.Fatalf("saved subscriptions = %+v, want %+v", app.Subscriptions, wantSaved)
	}
	if file := loadPersistedSettings(t, app.DataDir); !reflect.DeepEqual(file.Subscriptions, wantSaved) {
		t.Fatalf("persisted subscriptions = %+v, want %+v", file.Subscriptions, wantSaved)
	}
	mu.Lock()
	gotCalls := append([]call(nil), calls...)
	mu.Unlock()
	if len(gotCalls) != 4 {
		t.Fatalf("fetch calls = %+v, want one per added key", gotCalls)
	}

	backToSubscriptions(t, app, tt)
	if !tt.HasText("63% used") || !tt.HasText("Rate limited") || !tt.HasText("Rolling") || !tt.HasText("Monthly") {
		t.Fatalf("first OpenCode Go usage missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("12% used") {
		t.Fatalf("second OpenCode Go usage missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("Reed One") || !tt.HasText("Reed Two") || !tt.HasText("GOAT") {
		t.Fatalf("two same-plan Command Code accounts missing; texts: %q", tt.Texts())
	}
	for _, text := range []string{"Monthly", "5-hour window", "Weekly window", "2296 requests", "393.3M in · 3.4M out", "Active · Renews automatically"} {
		if !tt.HasText(text) {
			t.Errorf("Command Code usage missing %q; texts: %q", text, tt.Texts())
		}
	}
	foundPeriodReset := false
	for _, text := range tt.Texts() {
		if strings.Contains(text, formatSubscriptionTime(periodEnd)) && strings.Contains(text, "days left") {
			foundPeriodReset = true
			break
		}
	}
	if !foundPeriodReset {
		t.Fatalf("Command Code monthly reset with days left missing; texts: %q", tt.Texts())
	}
	allTexts := strings.Join(tt.Texts(), " ")
	for _, key := range []string{"sk-go-one", "sk-go-two", "user-code-one", "user-code-two"} {
		if strings.Contains(allTexts, key) {
			t.Fatalf("full key %q is shown in the panel; texts: %q", key, tt.Texts())
		}
	}

	// Reopening refreshes every saved key separately.
	app.SubscriptionOpen = false
	app.SubscriptionSettingsOpen = false
	app.openSubscriptions()
	waitFor(t, app, tt, func() bool {
		for _, provider := range subscriptionProviders {
			for _, key := range app.subscriptionKeys(provider) {
				state := app.SubscriptionStates[subscriptionStateID(provider, key)]
				if state == nil || state.Busy || !state.HasSnapshot {
					return false
				}
			}
		}
		return true
	})
	mu.Lock()
	afterReopen := len(calls)
	mu.Unlock()
	if afterReopen != 8 {
		t.Fatalf("fetch calls after reopen = %d, want 8", afterReopen)
	}

	// Refresh subscriptions refreshes every saved key with its stored value.
	tt.Frame()
	if err := tt.Click("Refresh subscriptions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		for _, provider := range subscriptionProviders {
			for _, key := range app.subscriptionKeys(provider) {
				if app.SubscriptionStates[subscriptionStateID(provider, key)].Busy {
					return false
				}
			}
		}
		return true
	})
	mu.Lock()
	afterRefresh := append([]call(nil), calls...)
	mu.Unlock()
	if len(afterRefresh) != 12 {
		t.Fatalf("fetch calls after refresh = %d, want 12", len(afterRefresh))
	}

	// Removing one key drops only that key, its cached snapshot and its state.
	openSubscriptionSettings(t, app, tt)
	if err := tt.Click("Remove OpenCode Go key 1"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !reflect.DeepEqual(app.Subscriptions.OpenCodeGoKeys, []string{"sk-go-two"}) {
		t.Fatalf("keys after removal = %+v", app.Subscriptions.OpenCodeGoKeys)
	}
	if app.SubscriptionStates[subscriptionStateID(subscriptions.ProviderOpenCodeGo, "sk-go-one")] != nil {
		t.Fatal("removed key kept its transient state")
	}
	if file := loadPersistedSettings(t, app.DataDir); !reflect.DeepEqual(file.Subscriptions.OpenCodeGoKeys, []string{"sk-go-two"}) {
		t.Fatalf("persisted keys after removal = %+v", file.Subscriptions.OpenCodeGoKeys)
	}
	data, err := os.ReadFile(filepath.Join(app.DataDir, "settings.json"))
	if err != nil || strings.Contains(string(data), "sk-go-one") {
		t.Fatalf("removed key survived in settings.json: %v", err)
	}
	backToSubscriptions(t, app, tt)
	if tt.HasText("63% used") {
		t.Fatal("removed OpenCode Go snapshot still shown")
	}
	if !tt.HasText("12% used") {
		t.Fatal("remaining OpenCode Go snapshot disappeared")
	}
}

func TestSubscriptionsSettingsRejectsInvalidDuplicateAndShowsErrors(t *testing.T) {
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
	openSubscriptionSettings(t, app, tt)

	subscriptionSetField(t, tt, "OpenCode Go API key", "bad key")
	if err := tt.Click("Add OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Subscriptions.OpenCodeGoKeys) != 0 || !tt.HasText("⚠ "+T("The API key contains spaces or control characters.")) {
		t.Fatalf("invalid key saved or no notice; keys=%v texts=%q", app.Subscriptions.OpenCodeGoKeys, tt.Texts())
	}

	subscriptionSetField(t, tt, "OpenCode Go API key", "go-key")
	if err := tt.Click("Add OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return strings.Contains(testSubscriptionState(t, app, subscriptions.ProviderOpenCodeGo, "go-key").Notice, "timed out")
	})

	// The same key cannot be added twice to the same provider.
	subscriptionSetField(t, tt, "OpenCode Go API key", "go-key")
	if err := tt.Click("Add OpenCode Go key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !reflect.DeepEqual(app.Subscriptions.OpenCodeGoKeys, []string{"go-key"}) || !tt.HasText("⚠ "+T("This key is already configured.")) {
		t.Fatalf("duplicate key accepted; keys=%v texts=%q", app.Subscriptions.OpenCodeGoKeys, tt.Texts())
	}

	subscriptionSetField(t, tt, "Command Code API key", "code-key")
	if err := tt.Click("Add Command Code key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return strings.Contains(testSubscriptionState(t, app, subscriptions.ProviderCommandCode, "code-key").Notice, "HTTP 403")
	})
	backToSubscriptions(t, app, tt)
	if !tt.HasText("⚠ " + T("Subscription request timed out. Check the network or try again.")) {
		t.Fatalf("timeout notice missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("⚠ Command Code: HTTP 403: key rejected") {
		t.Fatalf("Command Code error missing; texts: %q", tt.Texts())
	}
	mu.Lock()
	got := append([]string(nil), keys...)
	mu.Unlock()
	for _, call := range got {
		if strings.Contains(call, "bad key") {
			t.Fatalf("invalid key reached fetch: %q", call)
		}
	}

	// Switching to Chinese updates the panel and its accessible buttons.
	app.Language = i18n.Chinese
	app.applyLanguage()
	tt.Frame()
	for _, label := range []string{"订阅", "订阅设置", "刷新订阅"} {
		if _, ok := tt.Access(label); !ok && !tt.HasText(label) {
			t.Errorf("Chinese panel missing %q; texts: %q", label, tt.Texts())
		}
	}
	openSubscriptionSettings(t, app, tt)
	for _, label := range []string{"订阅设置", "返回订阅", "添加 OpenCode Go Key", "移除 OpenCode Go Key 1"} {
		if _, ok := tt.Access(label); !ok && !tt.HasText(label) {
			t.Errorf("Chinese settings missing %q; texts: %q", label, tt.Texts())
		}
	}
	if !tt.HasText("为每个服务添加一个或多个 API Key。每个 Key 会分别查询并单独显示，因此同一套餐的多个订阅会分开保留。Key 保存在 settings.json（权限 0600）中，只会发送给对应的服务。") {
		t.Fatalf("Chinese settings copy missing; texts: %q", tt.Texts())
	}
	if file := loadPersistedSettings(t, app.DataDir); !reflect.DeepEqual(file.Subscriptions, settings.Subscriptions{
		OpenCodeGoKeys:  []string{"go-key"},
		CommandCodeKeys: []string{"code-key"},
	}) {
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
	app.Subscriptions = settings.Subscriptions{
		OpenCodeGoKeys:  []string{"go-key"},
		CommandCodeKeys: []string{"code-key"},
	}
	app.openSubscriptions()
	tt.Frame()
	waitFor(t, app, tt, func() bool {
		return testSubscriptionState(t, app, subscriptions.ProviderOpenCodeGo, "go-key").HasSnapshot &&
			testSubscriptionState(t, app, subscriptions.ProviderCommandCode, "code-key").HasSnapshot
	})
	for _, text := range []string{"订阅", "滚动", "每周", "每月", "已用 63%", "已限流", "GOAT", "生效中", "5 小时窗口", "每周窗口", "自动续订", "重置"} {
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

func TestSubscriptionToneColorsByRemainingAllowance(t *testing.T) {
	theme := mui.LightTheme()
	if got := subscriptionTone(theme, 6, false); got != theme.Success {
		t.Fatalf("6%% used tone = %+v, want Success (red only near the limit)", got)
	}
	if got := subscriptionTone(theme, 94, false); got != theme.Danger {
		t.Fatalf("6%% remaining tone = %+v, want Danger", got)
	}
	if got := subscriptionTone(theme, 50, false); got != theme.Success {
		t.Fatalf("50%% used tone = %+v, want Success", got)
	}
	if got := subscriptionTone(theme, 80, false); got != theme.Warning {
		t.Fatalf("20%% remaining tone = %+v, want Warning", got)
	}
	if got := subscriptionTone(theme, 6, true); got != theme.Danger {
		t.Fatalf("rate-limited tone = %+v, want Danger", got)
	}
}

// The header rows mix text and icon buttons; a smaller label font made the
// Settings and Back buttons shorter and lower than Refresh/Close beside them.
func TestSubscriptionsHeaderButtonsShareHeightAndBaseline(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	i18n.Set(i18n.English)
	app, tt := newSubscriptionsApp(t)
	for _, panel := range []struct {
		name  string
		open  func()
		title string
	}{
		{"subscriptions", app.openSubscriptions, "Subscription settings"},
		{"subscription settings", app.openSubscriptionSettings, "Back to subscriptions"},
	} {
		t.Run(panel.name, func(t *testing.T) {
			panel.open()
			tt.Frame()
			first, ok := tt.Access(panel.title)
			if !ok {
				t.Fatalf("%s button missing; texts: %q", panel.title, tt.Texts())
			}
			for _, label := range []string{"Close"} {
				close, ok := tt.Access(label)
				if !ok {
					t.Fatalf("%s button missing; texts: %q", label, tt.Texts())
				}
				if first.Bounds.H != close.Bounds.H || first.Bounds.Y != close.Bounds.Y {
					t.Errorf("%s (%v) does not line up with %s (%v)", panel.title, first.Bounds, label, close.Bounds)
				}
			}
			app.SubscriptionOpen = false
			app.SubscriptionSettingsOpen = false
			tt.Frame()
		})
	}
}
