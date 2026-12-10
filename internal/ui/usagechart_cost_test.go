package ui

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/usage"
)

func TestUsageChartCostStacksUsePricesAndCurrencies(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	file := usage.File{}
	file.SetGroup(-1, usage.Group{Name: "Family"})
	for _, model := range []string{"a/shared", "b/shared", "c/shared"} {
		file.AssignModel(model, "Family")
	}
	file.SetPrice(usage.Price{Model: "Family", Input: 2, Output: 5, CachedRead: 0.5, CachedWrite: 3})
	file.SetPrice(usage.Price{Model: "a/shared", Input: 3, Output: 7, CachedRead: 1, CachedWrite: 4})
	file.SetPrice(usage.Price{Model: "shared", Input: 99, Currency: "EUR"}) // Group price wins over bare name.
	file.SetPrice(usage.Price{Model: "c/shared", Input: 4, Currency: "EUR"})
	file.SetPrice(usage.Price{Model: "loose", Input: 1.5, Currency: "JPY"})
	file.SetPrice(usage.Price{Model: "zero", Input: 10}) // No output rate: this model's spend is zero.
	entries := []usage.Entry{
		{Date: "2026-03-01", Model: "a/shared", Tokens: usage.Tokens{
			Input: 1_000_000, Output: 200_000, Thought: 100_000, CachedRead: 100_000, CachedWrite: 100_000}},
		{Date: "2026-03-01", Model: "b/shared", Subagent: true, Tokens: usage.Tokens{
			Input: 1_000_000, Output: 100_000, Thought: 100_000, CachedRead: 500_000, CachedWrite: 100_000}},
		{Date: "2026-03-01", Model: "c/shared", OneOff: true, Tokens: usage.Tokens{Input: 2_000_000}},
		{Date: "2026-03-01", Model: "other/loose", Tokens: usage.Tokens{Input: 1_000_000}},
		{Date: "2026-03-01", Model: "other/no-price", Tokens: usage.Tokens{Input: 4_000_000}},
		{Date: "2026-03-01", Model: "other/zero", Tokens: usage.Tokens{Output: 1_000_000}},
		{Date: "2026-03-02", Model: "b/shared", Tokens: usage.Tokens{Input: 2_000_000}},
	}
	for _, period := range []string{usage.PeriodMonth, usage.PeriodYear} {
		for _, merge := range []bool{false, true} {
			file.MergeModels = merge
			series := file.Series(entries, period, now)
			data := buildUsageChartData(file, series)
			if len(data.Costs) != 3 || data.Costs[0].Currency != "EUR" || data.Costs[1].Currency != "JPY" || data.Costs[2].Currency != "USD" {
				t.Fatalf("cost series are not separate/sorted currencies: %+v", data.Costs)
			}
			index := 0
			usd := 7.95 // Full-value price 4.90 + group price 3.05, thought not billed again.
			if period == usage.PeriodYear {
				index, usd = 2, 11.95
			}
			if got := data.pointCosts(index); len(got) != 3 || got[0].Amount != 8 || got[1].Amount != 1.5 || math.Abs(got[2].Amount-usd) > 1e-9 {
				t.Fatalf("%s merge=%v costs = %+v, want EUR 8, JPY 1.5, USD %v", period, merge, got, usd)
			}
			for _, cost := range data.Costs {
				if len(cost.Stacks) != len(data.Rows) || len(cost.Totals) != len(series.Points) {
					t.Fatalf("cost geometry has a different model/calendar shape: %+v", cost)
				}
				var peak float64
				for i, point := range series.Points {
					var total float64
					for s, stack := range cost.Stacks {
						segment := stack[i]
						if segment.Lo != total || segment.Hi < segment.Lo {
							t.Fatalf("%s point %d model %d has a discontinuous cost stack: %+v", cost.Currency, i, s, segment)
						}
						var want float64
						for _, row := range point.Rows {
							if row.Key != data.Rows[s].Key {
								continue
							}
							for _, amount := range file.CostLabel(row) {
								if amount.Currency == cost.Currency {
									want = amount.Amount
								}
							}
						}
						if math.Abs(segment.Hi-segment.Lo-want) > 1e-9 {
							t.Errorf("%s point %d model %s spend = %v, want %v", cost.Currency, i, data.Rows[s].Key, segment.Hi-segment.Lo, want)
						}
						total = segment.Hi
					}
					if cost.Totals[i] != total {
						t.Fatalf("%s point %d total = %v, stack = %v", cost.Currency, i, cost.Totals[i], total)
					}
					peak = max(peak, total)
				}
				if cost.Peak != peak {
					t.Fatalf("%s peak = %v, want %v", cost.Currency, cost.Peak, peak)
				}
			}
		}
	}
}

func TestUsageChartCostCacheFollowsPriceAndLedgerChanges(t *testing.T) {
	now := time.Date(2026, 4, 10, 12, 0, 0, 0, time.Local)
	app := &App{Archived: []archive.Session{{AgentID: "pi", SessionID: "priced", UserTurns: []archive.UserTurn{{
		Number: 1, SentAt: now.Format(time.RFC3339Nano), Model: "provider/shared",
		Tokens: &archive.Tokens{Total: 1_000_000, Input: 1_000_000},
	}}}}}
	app.Usage.SetGroup(-1, usage.Group{Name: "Family"})
	app.Usage.AssignModel("provider/shared", "Family")
	check := func(amount float64, currency string) {
		t.Helper()
		app.usageSeries(now)
		cost := app.usageChartCost()
		if amount == 0 {
			if len(app.usageChartCache.Costs) != 0 || len(cost.Stacks) != 0 || app.UsageChartCurrency != "" {
				t.Fatalf("unpriced usage kept stale spend: %+v", cost)
			}
			return
		}
		if cost.Currency != currency || cost.Totals[now.Day()-1] != amount || cost.Peak != amount {
			t.Fatalf("cached spend = %+v, want %v %s", cost, amount, currency)
		}
	}
	app.Usage.SetPrice(usage.Price{Model: "Family", Input: 2})
	check(2, "USD")
	app.Usage.SetPrice(usage.Price{Model: "Family", Input: 3})
	app.saveUsage() // A nil store must still invalidate price geometry.
	check(3, "USD")
	app.Usage.SetPrice(usage.Price{Model: "provider/shared", Input: 4, Currency: "EUR"})
	app.saveUsage()
	check(4, "EUR") // The previous USD selection no longer exists.
	app.Archived[0].UserTurns[0].Tokens = &archive.Tokens{Total: 2_000_000, Input: 2_000_000}
	app.saveArchive() // Same entry count, corrected volume.
	check(8, "EUR")
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.usageStore = usage.Open(filepath.Join(blocked, usageFileName))
	app.Usage.RemovePrice("provider/shared")
	app.saveUsage()
	if app.UsageNotice == "" {
		t.Fatal("failed settings write lost its warning")
	}
	check(6, "USD") // A failed write must not retain the old currency/price.
	app.Usage.RemovePrice("Family")
	app.saveUsage()
	check(0, "")
	if app.usageSeries(now).Tokens.Total() != 2_000_000 {
		t.Fatal("editing prices changed token totals")
	}
}

func TestUsageChartPairsHaveIndependentValuesAndScales(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app := New(Options{Version: "test", DataDir: t.TempDir(), Workspace: t.TempDir(),
				Agents: []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}}})
			app.Appearance = AppearanceLight
			app.Language = language
			app.applyLanguage()
			t.Cleanup(func() { app.Shutdown(); app.Flush(); i18n.Set(i18n.English) })
			var theme *mui.Theme
			tt := mui.NewTester(func(c *mui.Context) { app.View(c); theme = c.Theme() }, 1060, 760)
			now := time.Now()
			start := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, now.Location())
			otherMonth := time.January
			if otherMonth == now.Month() {
				otherMonth = time.February
			}
			other := time.Date(now.Year(), otherMonth, 1, 12, 0, 0, 0, now.Location())
			app.Usage.SetPrice(usage.Price{Model: "expensive", Input: 0.5})
			app.Usage.SetPrice(usage.Price{Model: "cheap", Input: 0.005})
			seedUsageTurns(t, app,
				usageTurn{at: start, model: "provider/expensive", input: 10_000},
				usageTurn{at: start.AddDate(0, 0, 1), model: "provider/cheap", input: 100_000},
				usageTurn{at: start.AddDate(0, 0, 2), model: "provider/unpriced", input: 50_000},
				usageTurn{at: other, model: "provider/cheap", input: 200_000},
			)
			app.openUsage()
			for _, period := range []string{usage.PeriodMonth, usage.PeriodYear} {
				app.Usage.Period = period
				app.saveUsage()
				tt.Frame()
				if !tt.HasText(T("Tokens (left)")) || !tt.HasText(T("Estimated spend (right)")) || tt.HasText(T("Cost currency")) {
					t.Fatalf("single-currency chart lost its localized legend or has an unnecessary picker: %q", tt.Texts())
				}
				series := app.usageSeries(now)
				cost := app.usageChartCost()
				tokenY := chart.NewLinear(0, float64(max(4, app.usageChartCache.Peak))).Nice(4)
				costY := chart.NewLinear(0, cost.Peak).Nice(4)
				for i, point := range series.Points {
					title := usagePointTitle(point, period)
					tokens, tokenOK := tt.AccessByRole(mui.RoleGroup, Tf("Token usage: %s", title))
					spend, spendOK := tt.AccessByRole(mui.RoleGroup, Tf("Estimated spend: %s", title))
					pair, pairOK := tt.AccessByRole(mui.RoleGroup, usageBarLabel(point, period))
					if !tokenOK || !spendOK || !pairOK || tokens.Bounds.W <= 0 || tokens.Bounds.H <= 0 || tokens.Bounds.X+tokens.Bounds.W >= spend.Bounds.X || math.Abs(float64(tokens.Bounds.W-spend.Bounds.W)) > 0.01 {
						t.Fatalf("%s does not have a left token/right cost pair: tokens %+v, spend %+v, pair %+v", point.Key, tokens, spend, pair)
					}
					costLabel := "—"
					if cost.Totals[i] > 0 {
						costLabel = formatUsageMoney(cost.Totals[i], cost.Currency)
					}
					if tokens.Value != usageSummaryLabel(point.Tokens) || spend.Value != costLabel || pair.Value != usagePointSummary(point, app.usageChartCache.pointCosts(i)) {
						t.Fatalf("%s pair has incorrect token/cost values: tokens %+v, spend %+v, pair %+v", point.Key, tokens, spend, pair)
					}
					// Inspect painted heights, not just full-height hit targets.
					for _, metric := range []struct {
						bounds mui.Rect
						want   float32
					}{{tokens.Bounds, tokenY.At(float64(point.Tokens.Total()))}, {spend.Bounds, costY.At(cost.Totals[i])}} {
						got := usageChartPaintedHeight(tt, metric.bounds, theme, app.usageChartCache.Rows)
						if math.Abs(float64(got-metric.want*metric.bounds.H)) > 2 {
							t.Errorf("%s painted height = %v, want %v (independent scale)", point.Key, got, metric.want*metric.bounds.H)
						}
					}
					if len(point.Rows) > 0 {
						for _, half := range []mui.Rect{tokens.Bounds, spend.Bounds} {
							tt.Move(half.X+half.W/2, half.Y+half.H/2)
							tt.Frame()
							if app.UsageHover != point.Key || !tt.HasText(costLabel) {
								t.Fatalf("hovering either half did not select %s and show its spend", point.Key)
							}
						}
					}
				}
				plot, ok := tt.Find(T("Usage chart"))
				if !ok {
					t.Fatal("chart disappeared")
				}
				for _, tick := range costY.Ticks(4) {
					bounds, ok := tt.Find(tick.Label)
					if !ok || bounds.X < plot.X+plot.W || bounds.X+bounds.W > 1060 {
						t.Fatalf("fractional cost tick %q is missing from the right axis: %+v", tick.Label, bounds)
					}
				}
			}
		})
	}
}

func usageChartPaintedHeight(tt *mui.Tester, r mui.Rect, theme *mui.Theme, rows []usage.Bucket) float32 {
	img := tt.Image()
	x := int(r.X + r.W/2)
	for y := int(math.Ceil(float64(r.Y))); y < int(r.Y+r.H); y++ {
		pixel := img.RGBAAt(x, y)
		for _, row := range rows {
			ink := usageModelInk(theme, row.Key)
			if absButtonByte(pixel.R, ink.R) <= 1 && absButtonByte(pixel.G, ink.G) <= 1 && absButtonByte(pixel.B, ink.B) <= 1 {
				return r.Y + r.H - float32(y)
			}
		}
	}
	return 0
}

func TestUsageChartCurrencyPopupReleasesHoverOnVerticalMove(t *testing.T) {
	app := New(Options{Version: "test", DataDir: t.TempDir(), Workspace: t.TempDir(),
		Agents: []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}}})
	app.Language = i18n.English
	app.applyLanguage()
	t.Cleanup(func() { app.Shutdown(); app.Flush(); i18n.Set(i18n.English) })
	tt := mui.NewTester(app.View, 1060, 760)
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, now.Location())
	app.Usage.SetPrice(usage.Price{Model: "a/shared", Input: 1})
	app.Usage.SetPrice(usage.Price{Model: "b/shared", Input: 2, Currency: "EUR"})
	seedUsageTurns(t, app,
		usageTurn{at: start, model: "a/shared", input: 1_000_000},
		usageTurn{at: start, model: "b/shared", input: 1_000_000},
	)
	app.openUsage()
	app.UsageHover = usage.DayKey(start)
	tt.Frame()
	series := app.usageSeries(now)
	last := series.Points[len(series.Points)-1]
	bar, ok := tt.Find(usageBarLabel(last, usage.PeriodMonth))
	if !ok {
		t.Fatal("last date has no hit target")
	}
	if err := tt.Click("Cost currency"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	option, ok := tt.Find("EUR")
	x, y := bar.X+bar.W/2, option.Y+option.H/2
	if !ok || x <= option.X || x >= option.X+option.W {
		t.Fatalf("currency option does not overlap the last chart date: %+v, %+v", option, bar)
	}
	tt.ClickAt(x, y)
	tt.Frame()
	if app.UsageChartCurrency != "EUR" || app.UsageHover != usage.DayKey(start) {
		t.Fatal("currency popup changed the selected date before the pointer moved")
	}
	// The x is exactly the same as the suppressed click; only y changes.
	tt.Move(x, y+5)
	tt.Frame()
	if app.UsageHover != last.Key {
		t.Fatalf("first vertical move after the popup kept hover at %q, want %q", app.UsageHover, last.Key)
	}
}

func TestUsageChartCurrencySwitchIsLocalizedAndDoesNotConvert(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app := New(Options{Version: "test", DataDir: t.TempDir(), Workspace: t.TempDir(),
				Agents: []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}}})
			app.Language = language
			app.applyLanguage()
			t.Cleanup(func() { app.Shutdown(); app.Flush(); i18n.Set(i18n.English) })
			tt := mui.NewTester(app.View, 1060, 760)
			app.Usage.SetPrice(usage.Price{Model: "a/shared", Input: 1})
			app.Usage.SetPrice(usage.Price{Model: "b/shared", Input: 2, Currency: "EUR"})
			app.saveUsage()
			now := time.Now()
			seedUsageTurns(t, app,
				usageTurn{at: now, model: "a/shared", input: 1_000_000},
				usageTurn{at: now, model: "b/shared", input: 1_000_000},
			)
			before, err := os.ReadFile(app.archive.Path())
			if err != nil {
				t.Fatal(err)
			}
			app.openUsage()
			tt.Frame()
			point := app.usageSeries(now).Points[now.Day()-1]
			spendLabel := Tf("Estimated spend: %s", usagePointTitle(point, usage.PeriodMonth))
			check := func(currency, value string) {
				t.Helper()
				spend, ok := tt.AccessByRole(mui.RoleGroup, spendLabel)
				if !ok || app.UsageChartCurrency != currency || spend.Value != value || !tt.HasText("2.00 EUR + 1.00 USD") {
					t.Fatalf("cost bar converted/combined currencies or lost the full summary: %+v; texts %q", spend, tt.Texts())
				}
			}
			check("USD", "1.00 USD")
			if err := tt.Click(Tf("Usage model: %s", "shared")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			cache := &app.usageChartCache.Costs[0].Stacks[0][0]
			if err := tt.Click(T("Cost currency")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click("EUR"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			check("EUR", "2.00 EUR")
			picker, ok := tt.AccessByRole(mui.RolePopUpButton, T("Cost currency"))
			if !ok || picker.Value != "EUR" || picker.Description != T("Show estimated spend in this currency without conversion.") || picker.Expanded {
				t.Fatalf("currency picker has incorrect localized accessibility state: %+v", picker)
			}
			if app.UsageRow == "" || app.UsageHover != point.Key || cache != &app.usageChartCache.Costs[0].Stacks[0][0] {
				t.Fatalf("currency selection changed view state: row=%q hover=%q want=%q rebuilt=%v", app.UsageRow, app.UsageHover, point.Key, cache != &app.usageChartCache.Costs[0].Stacks[0][0])
			}
			if err := tt.Click(T("Cost currency")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Key(0, mui.KeyEnd)
			tt.Key(0, mui.KeyEnter)
			tt.Frame()
			check("USD", "1.00 USD")
			after, err := os.ReadFile(app.archive.Path())
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("switching the displayed currency changed the archive ledger")
			}
			writeUsagePreview(t, tt, "dual-currency-"+language)
			// The popup guard must release on the next real chart movement,
			// and must not interfere with chart keyboard navigation.
			otherIndex := 0
			if now.Day() == 1 {
				otherIndex = 1
			}
			other := app.usageSeries(now).Points[otherIndex]
			bar, ok := tt.Find(Tf("Token usage: %s", usagePointTitle(other, usage.PeriodMonth)))
			if !ok {
				t.Fatal("other date has no token hit target")
			}
			tt.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
			tt.Frame()
			if app.UsageHover != other.Key || app.UsageRow != "" {
				t.Fatal("currency popup left chart hover blocked")
			}
			if err := tt.Click(T("Usage chart")); err != nil {
				t.Fatal(err)
			}
			tt.Key(0, mui.KeyHome)
			tt.Frame()
			first := app.usageSeries(now).Points[0]
			if app.UsageHover != first.Key {
				t.Fatal("chart Home no longer selects the first date")
			}
			tt.Key(0, mui.KeyRight)
			tt.Frame()
			if app.UsageHover != app.usageSeries(now).Points[1].Key {
				t.Fatal("chart arrows no longer move by date")
			}
		})
	}
}
