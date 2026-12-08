package usage

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

func assertSeriesTotals(t *testing.T, series Series) {
	t.Helper()
	var rows, points Tokens
	for _, row := range series.Rows {
		rows.Add(row.Tokens)
		var parts Tokens
		for _, part := range row.Parts {
			parts.Add(part.Tokens)
		}
		if parts != row.Tokens {
			t.Errorf("row %q parts = %+v, row = %+v", row.Key, parts, row.Tokens)
		}
	}
	for i, point := range series.Points {
		var volume Tokens
		for j, row := range point.Rows {
			volume.Add(row.Tokens)
			if j > 0 && point.Rows[j-1].Tokens.Total() < row.Tokens.Total() {
				t.Errorf("point %q rows are not largest first", point.Key)
			}
		}
		if volume != point.Tokens {
			t.Errorf("point %q rows = %+v, tokens = %+v", point.Key, volume, point.Tokens)
		}
		points.Add(point.Tokens)
		if i > 0 && (series.Points[i-1].Key >= point.Key || !series.Points[i-1].Start.Before(point.Start)) {
			t.Errorf("points %q and %q are not chronological", series.Points[i-1].Key, point.Key)
		}
	}
	if rows != series.Tokens || points != series.Tokens {
		t.Errorf("series totals: rows %+v, points %+v, series %+v", rows, points, series.Tokens)
	}
	for i := 1; i < len(series.Rows); i++ {
		if series.Rows[i-1].Tokens.Total() < series.Rows[i].Tokens.Total() {
			t.Error("period rows are not largest first")
		}
	}
}

func TestSeriesMonthLengthsAndEmptySlots(t *testing.T) {
	loc := time.FixedZone("local", 5*3600+1800)
	cases := []struct {
		name  string
		year  int
		month time.Month
		days  int
	}{
		{"January", 2026, time.January, 31},
		{"ordinary February", 2026, time.February, 28},
		{"leap February", 2024, time.February, 29},
		{"century February", 2100, time.February, 28},
		{"leap century February", 2000, time.February, 29},
		{"April", 2026, time.April, 30},
		{"December", 2026, time.December, 31},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			now := time.Date(c.year, c.month, 15, 14, 35, 0, 0, loc)
			series := defaultFile().Series(nil, PeriodMonth, now)
			start := time.Date(c.year, c.month, 1, 0, 0, 0, 0, loc)
			if series.Period != PeriodMonth || !series.Start.Equal(start) || series.Start.Location() != loc {
				t.Fatalf("period/start = %q/%v, want month/%v", series.Period, series.Start, start)
			}
			if len(series.Points) != c.days || len(series.Rows) != 0 || series.Tokens != (Tokens{}) {
				t.Fatalf("empty series = %+v, want %d empty days", series, c.days)
			}
			for i, point := range series.Points {
				key := fmt.Sprintf("%04d-%02d-%02d", c.year, c.month, i+1)
				if point.Key != key || !point.Start.Equal(start.AddDate(0, 0, i)) || point.Start.Location() != loc {
					t.Errorf("point %d = %+v, want local day %s", i, point, key)
				}
				if len(point.Rows) != 0 || point.Tokens != (Tokens{}) {
					t.Errorf("empty point %q has usage: %+v", point.Key, point)
				}
			}
			assertSeriesTotals(t, series)
		})
	}
}

func TestSeriesMonthFiltersCanonicalDatesAndCalendarBounds(t *testing.T) {
	now := time.Date(2024, time.February, 15, 9, 0, 0, 0, time.FixedZone("east", 14*3600))
	valid := []Entry{
		entry("2024-02-01", "pi", "demo/small", Tokens{Input: 10}),
		entry("2024-02-15", "pi", "demo/small", Tokens{Input: 20}),
		entry("2024-02-15", "codex", "demo/small", Tokens{Input: 5}),
		entry("2024-02-29", "pi", "demo/small", Tokens{Input: 30}), // Future day still in the full month.
		entry("2024-02-10", "pi", "demo/small", Tokens{}),
	}
	entries := append([]Entry(nil), valid...)
	for _, date := range []string{
		"2024-01-31", "2024-03-01", "2023-02-15", "2025-02-15",
		"", " ", "2024-02-00", "2024-02-30", "2024-02-31", "2023-02-29",
		"2024-00-01", "2024-13-01", "2024-2-01", "2024-02-1", "2024-02-001",
		" 2024-02-01", "2024-02-01 ", "2024-02-29\n", "2024-02-01T00:00:00Z",
	} {
		entries = append(entries, entry(date, "pi", "demo/small", Tokens{Input: 10_000}))
	}
	before := append([]Entry(nil), entries...)
	file := defaultFile()
	series := file.Series(entries, "30d", now) // Legacy selections migrate to calendar month.
	if series.Period != PeriodMonth || len(series.Points) != 29 {
		t.Fatalf("period/points = %q/%d", series.Period, len(series.Points))
	}
	if series.Tokens != (Tokens{Turns: 4, Input: 65}) || !reflect.DeepEqual(series.Rows, file.Aggregate(valid, true, "")) {
		t.Errorf("period rows/tokens = %+v/%+v", series.Rows, series.Tokens)
	}
	for i, point := range series.Points {
		want := Tokens{}
		switch i {
		case 0:
			want = Tokens{Turns: 1, Input: 10}
		case 14:
			want = Tokens{Turns: 2, Input: 25}
		case 28:
			want = Tokens{Turns: 1, Input: 30}
		}
		if point.Tokens != want || (want == (Tokens{}) && len(point.Rows) != 0) {
			t.Errorf("point %q = %+v, want %+v", point.Key, point.Tokens, want)
		}
	}
	if !reflect.DeepEqual(entries, before) {
		t.Error("Series changed archive entries")
	}
	assertSeriesTotals(t, series)
}

func TestSeriesYearMonthlyPointsAndBoundaries(t *testing.T) {
	loc := time.FixedZone("local", -7*3600)
	now := time.Date(2026, time.January, 3, 12, 0, 0, 0, loc)
	entries := []Entry{
		entry("2026-01-01", "", "demo/small", Tokens{Input: 1}),
		entry("2026-01-31", "", "demo/small", Tokens{Input: 2}),
		entry("2026-02-01", "", "demo/small", Tokens{Input: 3}),
		entry("2026-11-30", "", "demo/small", Tokens{Input: 4}),
		entry("2026-12-31", "", "demo/small", Tokens{Input: 5}), // Future month is included.
	}
	valid := append([]Entry(nil), entries...)
	for _, date := range []string{"2025-12-31", "2027-01-01", "2026-02-29", "2026-12-32", "2026-01-1", ""} {
		entries = append(entries, entry(date, "", "demo/small", Tokens{Input: 1000}))
	}
	file := defaultFile()
	series := file.Series(entries, " year ", now)
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, loc)
	if series.Period != PeriodYear || !series.Start.Equal(start) || len(series.Points) != 12 {
		t.Fatalf("year series = %+v", series)
	}
	if series.Tokens != (Tokens{Turns: 5, Input: 15}) || !reflect.DeepEqual(series.Rows, file.Aggregate(valid, true, "")) {
		t.Errorf("year rows/tokens = %+v/%+v", series.Rows, series.Tokens)
	}
	for i, point := range series.Points {
		if point.Key != fmt.Sprintf("2026-%02d", i+1) || !point.Start.Equal(start.AddDate(0, i, 0)) || point.Start.Location() != loc {
			t.Errorf("monthly point %d = %+v", i, point)
		}
		want := Tokens{}
		switch i {
		case 0:
			want = Tokens{Turns: 2, Input: 3}
		case 1:
			want = Tokens{Turns: 1, Input: 3}
		case 10:
			want = Tokens{Turns: 1, Input: 4}
		case 11:
			want = Tokens{Turns: 1, Input: 5}
		}
		if point.Tokens != want || (want == (Tokens{}) && len(point.Rows) != 0) {
			t.Errorf("monthly point %q = %+v, want %+v", point.Key, point.Tokens, want)
		}
	}
	assertSeriesTotals(t, series)
}

func TestSeriesUsesLocalCalendarAtUTCBoundaries(t *testing.T) {
	west := time.FixedZone("west", -8*3600)
	east := time.FixedZone("east", 14*3600)
	cases := []struct {
		name       string
		now        time.Time
		monthStart string
		monthEnd   string
		yearStart  string
		yearEnd    string
	}{
		{"previous year", time.Date(2026, 1, 1, 0, 30, 0, 0, time.UTC).In(west), "2025-12-01", "2025-12-31", "2025-01-01", "2025-12-31"},
		{"next year", time.Date(2025, 12, 31, 23, 30, 0, 0, time.UTC).In(east), "2026-01-01", "2026-01-31", "2026-01-01", "2026-12-31"},
		{"previous month", time.Date(2026, 4, 1, 1, 0, 0, 0, time.UTC).In(west), "2026-03-01", "2026-03-31", "2026-01-01", "2026-12-31"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, period := range []string{PeriodMonth, PeriodYear} {
				first, last := c.monthStart, c.monthEnd
				if period == PeriodYear {
					first, last = c.yearStart, c.yearEnd
				}
				start, err := time.ParseInLocation(DateLayout, first, c.now.Location())
				if err != nil {
					t.Fatal(err)
				}
				end, err := time.ParseInLocation(DateLayout, last, c.now.Location())
				if err != nil {
					t.Fatal(err)
				}
				entries := []Entry{
					entry(first, "", "demo/small", Tokens{Input: 10}),
					entry(last, "", "demo/small", Tokens{Input: 20}),
					entry(DayKey(start.AddDate(0, 0, -1)), "", "demo/small", Tokens{Input: 1000}),
					entry(DayKey(end.AddDate(0, 0, 1)), "", "demo/small", Tokens{Input: 1000}),
				}
				series := defaultFile().Series(entries, period, c.now)
				if Since(period, c.now) != first || !series.Start.Equal(start) || series.Start.Location() != c.now.Location() {
					t.Errorf("%s local start = %v, Since = %q, want %s", period, series.Start, Since(period, c.now), first)
				}
				if series.Tokens != (Tokens{Turns: 2, Input: 30}) {
					t.Errorf("%s tokens = %+v, want only local period boundaries", period, series.Tokens)
				}
				assertSeriesTotals(t, series)
			}
		})
	}
}

func TestSeriesUsesDateArithmeticAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		month      time.Month
		days       int
		transition int
		hours      int
	}{
		{time.March, 31, 8, 23},
		{time.November, 30, 1, 25},
	} {
		t.Run(c.month.String(), func(t *testing.T) {
			now := time.Date(2026, c.month, 15, 12, 0, 0, 0, loc)
			series := defaultFile().Series(nil, PeriodMonth, now)
			if len(series.Points) != c.days {
				t.Fatalf("points = %d, want %d", len(series.Points), c.days)
			}
			for i, point := range series.Points {
				want := time.Date(2026, c.month, i+1, 0, 0, 0, 0, loc)
				if !point.Start.Equal(want) || point.Start.Hour() != 0 || point.Key != DayKey(want) || point.Start.Location() != loc {
					t.Errorf("day %d = %+v, want local midnight %v", i+1, point, want)
				}
			}
			delta := series.Points[c.transition].Start.Sub(series.Points[c.transition-1].Start)
			if delta != time.Duration(c.hours)*time.Hour {
				t.Errorf("DST day length = %v, want %dh", delta, c.hours)
			}
			assertSeriesTotals(t, series)
		})
	}
	series := defaultFile().Series(nil, PeriodYear, time.Date(2026, 3, 15, 12, 0, 0, 0, loc))
	for i, point := range series.Points {
		want := time.Date(2026, time.Month(i+1), 1, 0, 0, 0, 0, loc)
		if !point.Start.Equal(want) || point.Start.Location() != loc || point.Key != want.Format("2006-01") {
			t.Errorf("month %d = %+v, want %v", i+1, point, want)
		}
	}
	if got := series.Points[3].Start.Sub(series.Points[2].Start); got != 31*24*time.Hour-time.Hour {
		t.Errorf("March length = %v, want 31 calendar days minus DST hour", got)
	}
	if got := series.Points[11].Start.Sub(series.Points[10].Start); got != 30*24*time.Hour+time.Hour {
		t.Errorf("November length = %v, want 30 calendar days plus DST hour", got)
	}
	assertSeriesTotals(t, series)
}

func TestSeriesGroupedTotalsAndRunKinds(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Family", Models: []string{"beta-*"}})
	if !file.AssignModel("provider/alpha", "family") {
		t.Fatal("could not assign alpha to Family")
	}
	file.SetPrice(Price{Model: "Family", Input: 2, Output: 3, CachedRead: 0.1, CachedWrite: 0.5})
	entries := []Entry{
		entry("2026-03-01", "pi", "provider/alpha", Tokens{Input: 10, Output: 8, Thought: 5, CachedRead: 2, CachedWrite: 1}),
		{Date: "2026-03-01", Model: "direct/beta-small", Subagent: true, Tokens: Tokens{Turns: 99, Input: 20, Output: 10, Thought: 8, CachedRead: 3}},
		{Date: "2026-03-02", Model: "provider/alpha", OneOff: true, Tokens: Tokens{Turns: 99, Input: 30, Output: 15, Thought: 15, CachedWrite: 4}},
		{Date: "2026-03-02", Model: "route/beta-small", Subagent: true, Tokens: Tokens{SubagentRuns: 2, Input: 7}},
		entry("2026-03-03", "pi", "left/gamma", Tokens{Input: 9, Output: 1, Thought: 1}),
		{Date: "2026-03-03", Model: "right/gamma", OneOff: true, Tokens: Tokens{Input: 11, Output: 2, Thought: 2}},
		entry("2026-03-04", "pi", "provider/alpha", Tokens{}),
		entry("2026-03-32", "pi", "provider/alpha", Tokens{Input: 1000}),
		entry("2027-03-01", "pi", "provider/alpha", Tokens{Input: 1000}),
	}
	valid := entries[:len(entries)-2]
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	groupVolume := Tokens{Turns: 1, SubagentRuns: 3, OneOffRuns: 1, Input: 67, Output: 33, Thought: 28, CachedRead: 5, CachedWrite: 5}
	want := Tokens{Turns: 2, SubagentRuns: 3, OneOffRuns: 2, Input: 87, Output: 36, Thought: 31, CachedRead: 5, CachedWrite: 5}
	for _, merge := range []bool{false, true} {
		file.MergeModels = merge
		for _, period := range []string{PeriodMonth, PeriodYear} {
			t.Run(fmt.Sprintf("%s/merge=%t", period, merge), func(t *testing.T) {
				series := file.Series(entries, period, now)
				rowCount := 3
				if merge {
					rowCount = 2
				}
				if len(series.Rows) != rowCount || series.Tokens != want || series.Tokens.Total() != 133 {
					t.Fatalf("series rows/tokens = %+v/%+v", series.Rows, series.Tokens)
				}
				group := series.Rows[0]
				if group.Key != "group:family" || group.Label != "Family" || group.PriceKey != "Family" || group.Tokens != groupVolume || len(group.Parts) != 3 {
					t.Errorf("group row = %+v", group)
				}
				if costs := file.CostLabel(group); len(costs) != 1 || math.Abs(costs[0].Amount-0.000236) > 1e-12 {
					t.Errorf("group costs = %+v, want output/thought priced only once", costs)
				}
				if !reflect.DeepEqual(series.Rows, file.Aggregate(valid, merge, "")) {
					t.Error("period aggregation differs from Aggregate")
				}
				if period == PeriodMonth {
					if series.Points[0].Tokens != (Tokens{Turns: 1, SubagentRuns: 1, Input: 30, Output: 18, Thought: 13, CachedRead: 5, CachedWrite: 1}) {
						t.Errorf("first day = %+v", series.Points[0].Tokens)
					}
					if series.Points[1].Tokens != (Tokens{SubagentRuns: 2, OneOffRuns: 1, Input: 37, Output: 15, Thought: 15, CachedWrite: 4}) {
						t.Errorf("second day = %+v", series.Points[1].Tokens)
					}
					if series.Points[2].Tokens.Total() != 23 {
						t.Errorf("ungrouped day = %+v", series.Points[2].Tokens)
					}
				} else if !reflect.DeepEqual(series.Points[2].Rows, series.Rows) {
					t.Error("March's monthly rows do not contain the full period usage")
				}
				assertSeriesTotals(t, series)
			})
		}
	}
}

func TestSeriesKeepsAllRowsBeyondTen(t *testing.T) {
	file := defaultFile()
	var entries []Entry
	for i := 1; i <= 25; i++ {
		entries = append(entries, entry("2026-01-02", "", fmt.Sprintf("provider/model-%02d", i), Tokens{Input: i}))
	}
	for _, merge := range []bool{true, false} {
		file.MergeModels = merge
		for _, period := range []string{PeriodMonth, PeriodYear} {
			series := file.Series(entries, period, time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC))
			index := 1
			if period == PeriodYear {
				index = 0
			}
			if len(series.Rows) != 25 || len(series.Points[index].Rows) != 25 || series.Tokens != (Tokens{Turns: 25, Input: 325}) {
				t.Fatalf("%s merge=%t truncated data: rows=%d point rows=%d tokens=%+v", period, merge, len(series.Rows), len(series.Points[index].Rows), series.Tokens)
			}
			for i, row := range series.Rows {
				if row.Tokens.Input != 25-i {
					t.Errorf("%s row %d is not sorted largest first: %+v", period, i, row)
				}
			}
			var topTen Tokens
			for _, row := range series.Rows[:10] {
				topTen.Add(row.Tokens)
			}
			if topTen.Total() >= series.Tokens.Total() {
				t.Error("period total lost the models beyond the rendered top ten")
			}
			assertSeriesTotals(t, series)
		}
	}
}
