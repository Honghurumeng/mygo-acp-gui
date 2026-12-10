package ui

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/usage"
)

func TestUsageHoverShowsTopTenModels(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	now := time.Now()
	var turns []usageTurn
	for i := 1; i <= 12; i++ {
		turns = append(turns, usageTurn{at: now, model: fmt.Sprintf("provider/model-%02d", i), input: i * 1000})
	}
	otherDay := 1
	if otherDay == now.Day() {
		otherDay = 2
	}
	other := time.Date(now.Year(), now.Month(), otherDay, 12, 0, 0, 0, now.Location())
	turns = append(turns, usageTurn{at: other, model: "provider/other-day", input: 300})
	seedUsageTurns(t, app, turns...)
	usageOpened(t, app, tt)
	series := app.usageSeries(now)
	point := series.Points[now.Day()-1]
	if len(point.Rows) != 12 || point.Tokens.Total() != 78_000 || len(app.usageChartCache.Rows) != 13 || series.Tokens.Total() != 78_300 {
		t.Fatalf("top-N truncated the chart data: point %+v, series %+v", point, series)
	}
	count := 0
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "Usage model: ") {
			count++
		}
	}
	if count != 10 || !tt.HasText("Showing top 10 of 12 models.") {
		t.Fatalf("hover list has %d rows, not ten; texts: %q", count, tt.Texts())
	}
	for i := 1; i <= 12; i++ {
		label := fmt.Sprintf("Usage model: model-%02d", i)
		if tt.HasText(label) != (i >= 3) {
			t.Errorf("top-ten membership is wrong for %q", label)
		}
	}
	if err := tt.Click("Usage model: model-12"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("provider/model-12") || !tt.HasText("Full model values") {
		t.Fatal("moving from the bar to its row lost the selection")
	}
	usageHoverPoint(t, app, tt, usage.DayKey(other))
	if app.UsageRow != "" || !tt.HasText("Usage model: other-day") || tt.HasText("Usage model: model-12") {
		t.Fatalf("hover did not change the day and clear its details; texts: %q", tt.Texts())
	}
	emptyDay := 1
	for emptyDay == otherDay || emptyDay == now.Day() {
		emptyDay++
	}
	empty := time.Date(now.Year(), now.Month(), emptyDay, 12, 0, 0, 0, now.Location())
	usageHoverPoint(t, app, tt, usage.DayKey(empty))
	if !tt.HasText("No usage recorded for this day.") || tt.HasText("Usage model: other-day") {
		t.Fatalf("empty slot kept the previous day's models; texts: %q", tt.Texts())
	}
	// The details below remain inspectable after the pointer leaves the plot.
	tt.Move(5, 5)
	tt.Frame()
	if app.UsageHover != usage.DayKey(empty) {
		t.Fatal("leaving the plot cleared its last inspected day")
	}
}

func TestUsageChartStacksIncludeEveryModel(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	file := usage.File{MergeModels: true}
	file.SetGroup(-1, usage.Group{Name: "Family"})
	file.AssignModel("provider/model-01", "Family")
	file.AssignModel("provider/model-02", "Family")
	var entries []usage.Entry
	for i := 1; i <= 24; i++ {
		model := fmt.Sprintf("provider/model-%02d", i)
		entries = append(entries, usage.Entry{Date: "2026-03-01", Model: model,
			Tokens: usage.Tokens{Input: i, Output: 2 * i, Thought: i}})
		file.SetPrice(usage.Price{Model: model, Input: 1, Output: 2})
	}
	entries = append(entries, usage.Entry{Date: "2026-03-02", Model: "provider/model-01", Tokens: usage.Tokens{Input: 100}})
	series := file.Series(entries, usage.PeriodMonth, now)
	data := buildUsageChartData(file, series)
	if len(data.Rows) != 23 || len(data.Stacks) != 23 || data.Peak != 900 || len(data.Costs) != 1 || len(data.Costs[0].Stacks) != 23 {
		t.Fatalf("chart geometry truncated token or cost series: %+v", data)
	}
	if cost := data.Costs[0]; cost.Currency != "USD" || math.Abs(cost.Peak-0.0015) > 1e-9 {
		t.Fatalf("cost peak = %+v, want 0.0015 USD", cost)
	}
	for i, point := range series.Points {
		var total float64
		for s, stack := range data.Stacks {
			segment := stack[i]
			if segment.Lo != total || segment.Hi < segment.Lo {
				t.Errorf("day %d series %d does not form a continuous stack: %+v", i, s, segment)
			}
			total = segment.Hi
		}
		if total != float64(point.Tokens.Total()) {
			t.Errorf("day %d stack = %v, want %d", i, total, point.Tokens.Total())
		}
		total = 0
		for s, stack := range data.Costs[0].Stacks {
			segment := stack[i]
			if segment.Lo != total || segment.Hi < segment.Lo {
				t.Errorf("day %d cost series %d does not form a continuous stack: %+v", i, s, segment)
			}
			total = segment.Hi
		}
		var want float64
		if costs := file.Costs(point.Rows); len(costs) > 0 {
			want = costs[0].Amount
		}
		if math.Abs(total-want) > 1e-9 {
			t.Errorf("day %d cost stack = %v, want %v", i, total, want)
		}
	}
}

func TestUsageSeriesCacheFollowsCorrectionsSettingsAndCalendar(t *testing.T) {
	now := time.Date(2026, 4, 10, 12, 0, 0, 0, time.Local)
	app := &App{Usage: usage.File{Period: usage.PeriodMonth, MergeModels: true}, Archived: []archive.Session{{
		AgentID: "pi", SessionID: "corrected", UserTurns: []archive.UserTurn{{
			Number: 1, SentAt: now.Format(time.RFC3339Nano), Model: "provider/original",
			Tokens: &archive.Tokens{Total: 1000, Input: 1000},
		}},
	}}}
	if got := app.usageSeries(now).Tokens.Input; got != 1000 {
		t.Fatalf("initial input = %d", got)
	}
	app.usageRecordedModels()
	turn := &app.Archived[0].UserTurns[0]
	turn.Model = "provider/corrected"
	turn.Tokens = &archive.Tokens{Total: 2000, Input: 2000}
	app.saveArchive() // nil store still invalidates; the row count stayed one.
	if got := app.usageSeries(now); got.Tokens.Input != 2000 || got.Rows[0].Label != "corrected" {
		t.Fatalf("correction did not invalidate the cache: %+v", got)
	}
	if models := app.usageRecordedModels(); len(models) != 1 || models[0].Label != "provider/corrected" {
		t.Fatalf("recorded model cache retained the old full value: %+v", models)
	}
	app.Usage.SetGroup(-1, usage.Group{Name: "Family"})
	app.Usage.AssignModel("provider/corrected", "Family")
	app.saveUsage() // nil usage store must not keep the old grouping.
	if got := app.usageSeries(now); got.Rows[0].Label != "Family" || got.Tokens.Input != 2000 {
		t.Fatalf("memory-only settings did not refresh the chart: %+v", got)
	}
	// A failed write must not keep stale in-memory chart geometry either.
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.usageStore = usage.Open(filepath.Join(blocked, usageFileName))
	app.Usage.AssignModel("provider/corrected", "")
	app.saveUsage()
	if app.UsageNotice == "" || app.usageSeries(now).Rows[0].Label != "corrected" {
		t.Fatal("a settings write failure left stale chart rows or lost its warning")
	}
	nextMonth := app.usageSeries(now.AddDate(0, 1, 0))
	if len(nextMonth.Points) != 31 || nextMonth.Tokens.Total() != 0 || nextMonth.Points[0].Key != "2026-05-01" {
		t.Fatalf("local month boundary kept April's cache: %+v", nextMonth)
	}
	app.Usage.Period = usage.PeriodYear
	if year := app.usageSeries(now); len(year.Points) != 12 || year.Tokens.Input != 2000 {
		t.Fatalf("year did not rebuild from the archive: %+v", year)
	}
	if nextYear := app.usageSeries(now.AddDate(1, 0, 0)); nextYear.Tokens.Total() != 0 || nextYear.Points[0].Key != "2027-01" {
		t.Fatalf("year boundary kept the old year: %+v", nextYear)
	}
}

// Optional previews: ACP_USAGE_PREVIEW_DIR=/tmp/usage-previews go test
// ./internal/ui -run TestUsageChartsFitTheWindow -count=1.
func TestUsageChartsFitTheWindow(t *testing.T) {
	for _, test := range []struct {
		name                 string
		width, height        float32
		appearance, language string
	}{
		{"light-en", 1060, 760, AppearanceLight, i18n.English},
		{"dark-en", 960, 680, AppearanceDark, i18n.English},
		{"dark-zh", 1060, 760, AppearanceDark, i18n.Chinese},
		{"narrow-en", 760, 600, AppearanceLight, i18n.English},
		{"narrow-zh", 760, 600, AppearanceLight, i18n.Chinese},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := New(Options{Version: "test", DataDir: t.TempDir(), Workspace: t.TempDir(),
				Agents: []agent.LaunchSpec{{ID: "pi", Name: "pi"}}})
			app.Appearance = test.appearance
			app.Language = test.language
			app.applyLanguage()
			t.Cleanup(func() { app.Shutdown(); app.Flush(); i18n.Set(i18n.English) })
			tt := mui.NewTester(app.View, int(test.width), int(test.height))
			now := time.Now()
			start := time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, now.Location())
			app.Usage.SetGroup(-1, usage.Group{Name: "Claude", Models: []string{"claude-*"}})
			app.Usage.SetPrice(usage.Price{Model: "Claude", Input: 3, Output: 15, CachedRead: 0.3})
			app.Usage.SetPrice(usage.Price{Model: "gpt-5", Input: 1, Output: 5})
			app.Usage.SetPrice(usage.Price{Model: "glm-4.6", Input: 0.5, Output: 1})
			var turns []usageTurn
			for day := 1; day <= now.Day(); day++ {
				for i, model := range []string{"anthropic/claude-sonnet", "openai/gpt-5", "z-ai/glm-4.6"} {
					turns = append(turns, usageTurn{at: start.AddDate(0, 0, day-1),
						model: model, input: (day%5 + 1) * (i + 1) * 10000, output: (i + 1) * 1500})
				}
			}
			seedUsageTurns(t, app, turns...)
			app.openUsage()
			tt.Frame()
			check := func(label string) {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > test.width+1 || r.Y+r.H > test.height+1 {
					t.Fatalf("%q lies outside the window: %+v", label, r)
				}
			}
			check(T("Usage chart"))
			check(T("Tokens (left)"))
			check(T("Estimated spend (right)"))
			check(T("Top 10 models"))
			check(Tf("Usage model: %s", "Claude"))
			check(T("Close"))
			writeUsagePreview(t, tt, test.name+"-month")
			if err := tt.Click(T("This year")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			check(T("Usage chart"))
			writeUsagePreview(t, tt, test.name+"-year")
			app.openUsageSettings()
			app.startUsageGroupDraft(0)
			tt.Frame()
			check(T("Group name"))
			check(T("Group price input"))
			check(T("Save group"))
			writeUsagePreview(t, tt, test.name+"-settings")
		})
	}
}

func writeUsagePreview(t *testing.T, tt *mui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ACP_USAGE_PREVIEW_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, tt.Image()); err != nil {
		t.Fatal(err)
	}
}
