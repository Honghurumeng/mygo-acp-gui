package usage

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func assertAgentTotals(t *testing.T, agents []AgentBucket, want Tokens) {
	t.Helper()
	var total Tokens
	seen := make(map[string]bool, len(agents))
	for i, agent := range agents {
		if seen[agent.AgentID] || strings.TrimSpace(agent.AgentID) != agent.AgentID {
			t.Errorf("duplicate or untrimmed agent ID %q", agent.AgentID)
		}
		seen[agent.AgentID] = true
		total.Add(agent.Tokens)
		var models Tokens
		for _, row := range agent.Models {
			models.Add(row.Tokens)
			var parts Tokens
			for _, part := range row.Parts {
				parts.Add(part.Tokens)
			}
			if parts != row.Tokens {
				t.Errorf("agent %q model %q parts = %+v, row = %+v", agent.AgentID, row.Key, parts, row.Tokens)
			}
		}
		if models != agent.Tokens {
			t.Errorf("agent %q models = %+v, tokens = %+v", agent.AgentID, models, agent.Tokens)
		}
		if i > 0 {
			prev := agents[i-1]
			if prev.Tokens.Total() < agent.Tokens.Total() || (prev.Tokens.Total() == agent.Tokens.Total() && prev.AgentID >= agent.AgentID) {
				t.Errorf("agents %q and %q are not ordered by total descending, then ID", prev.AgentID, agent.AgentID)
			}
		}
	}
	if total != want {
		t.Errorf("agent totals = %+v, want %+v", total, want)
	}
}

func assertAgentParts(t *testing.T, agent AgentBucket, want map[string]Tokens) {
	t.Helper()
	got := make(map[string]Tokens)
	for _, row := range agent.Models {
		for _, part := range row.Parts {
			if _, exists := got[part.Model]; exists {
				t.Errorf("agent %q repeats full model part %q", agent.AgentID, part.Model)
			}
			got[part.Model] = part.Tokens
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("agent %q full model parts = %+v, want %+v", agent.AgentID, got, want)
	}
}

func assertAgentCosts(t *testing.T, got, want []Cost) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("costs = %+v, want %+v", got, want)
		return
	}
	for i, cost := range got {
		if cost.Currency != want[i].Currency || math.IsNaN(cost.Amount) || math.Abs(cost.Amount-want[i].Amount) > 1e-9 {
			t.Errorf("cost %d = %+v, want %+v", i, cost, want[i])
		}
	}
}

func TestAggregateAgentsPartitionsUsageAndRunKinds(t *testing.T) {
	entries := []Entry{
		entry("2026-03-01", " \tpi\n", " provider/shared:tag ", Tokens{Input: 10, Output: 4, Thought: 3, CachedRead: 2, CachedWrite: 1}),
		entry("2026-03-01", "codex", "provider/shared:tag", Tokens{Turns: 2, Input: 8, Output: 3, Thought: 2, CachedRead: 2, CachedWrite: 1}),
		{Date: "2026-03-01", AgentID: "pi", Model: "provider/shared:tag", Subagent: true,
			Tokens: Tokens{Turns: 99, Input: 20, Output: 6, Thought: 5, CachedRead: 3}},
		{Date: "2026-03-01", AgentID: "pi ", Model: "provider/other", OneOff: true,
			Tokens: Tokens{Turns: 99, Input: 7, Output: 3, Thought: 2, CachedWrite: 2}},
		{Date: "2026-03-01", AgentID: "pi", Model: "provider/other", Subagent: true, Tokens: Tokens{SubagentRuns: 2, Input: 5}},
		{Date: "2026-03-01", AgentID: "pi", Model: "provider/other", OneOff: true, Tokens: Tokens{OneOffRuns: 3, Output: 2, Thought: 1}},
		entry("2026-03-01", "", "provider/shared:tag", Tokens{Input: 4}),
		entry("2026-03-01", "\u2003 \t\n", "provider/other", Tokens{Output: 2, Thought: 1}),
		entry("2026-03-01", "pi", "provider/empty", Tokens{}),
		entry("2026-03-01", "empty-only", "provider/empty", Tokens{}),
	}
	before := append([]Entry(nil), entries...)
	want := []struct {
		id     string
		tokens Tokens
		parts  map[string]Tokens
	}{
		{"pi", Tokens{Turns: 1, SubagentRuns: 3, OneOffRuns: 4, Input: 42, Output: 15, Thought: 11, CachedRead: 5, CachedWrite: 3}, map[string]Tokens{
			"provider/shared:tag": {Turns: 1, SubagentRuns: 1, Input: 30, Output: 10, Thought: 8, CachedRead: 5, CachedWrite: 1},
			"provider/other":      {SubagentRuns: 2, OneOffRuns: 4, Input: 12, Output: 5, Thought: 3, CachedWrite: 2},
		}},
		{"codex", Tokens{Turns: 2, Input: 8, Output: 3, Thought: 2, CachedRead: 2, CachedWrite: 1}, map[string]Tokens{
			"provider/shared:tag": {Turns: 2, Input: 8, Output: 3, Thought: 2, CachedRead: 2, CachedWrite: 1},
		}},
		{"", Tokens{Turns: 2, Input: 4, Output: 2, Thought: 1}, map[string]Tokens{
			"provider/shared:tag": {Turns: 1, Input: 4},
			"provider/other":      {Turns: 1, Output: 2, Thought: 1},
		}},
	}
	for _, merge := range []bool{false, true} {
		t.Run(fmt.Sprintf("merge=%t", merge), func(t *testing.T) {
			file := defaultFile()
			file.MergeModels = merge
			agents := file.AggregateAgents(entries)
			if len(agents) != len(want) {
				t.Fatalf("agents = %+v, want %d (including unknown, excluding empty-only)", agents, len(want))
			}
			for i, agent := range agents {
				if agent.AgentID != want[i].id || agent.Tokens != want[i].tokens || len(agent.Models) != len(want[i].parts) {
					t.Errorf("agent %d = %+v, want ID %q and tokens %+v", i, agent, want[i].id, want[i].tokens)
				}
				assertAgentParts(t, agent, want[i].parts)
			}
			assertAgentTotals(t, agents, Tokens{Turns: 5, SubagentRuns: 3, OneOffRuns: 4, Input: 54, Output: 20, Thought: 14, CachedRead: 7, CachedWrite: 4})
			if !reflect.DeepEqual(entries, before) {
				t.Error("AggregateAgents changed archive entries")
			}
		})
	}
}

func TestAggregateAgentsEmptyUsage(t *testing.T) {
	cases := []struct {
		name    string
		entries []Entry
		want    Tokens
	}{
		{"nil", nil, Tokens{}},
		{"empty slice", []Entry{}, Tokens{}},
		{"zero tokens", []Entry{entry("", "pi", "provider/small", Tokens{})}, Tokens{}},
		// Empty follows Tokens.Empty: details/run counts alone have no volume,
		// but a previously booked user turn is retained even with zero tokens.
		{"details and run counts only", []Entry{
			entry("", "pi", "provider/small", Tokens{Thought: 5}),
			{AgentID: "pi", Model: "provider/small", Subagent: true, Tokens: Tokens{SubagentRuns: 2}},
			{AgentID: "pi", Model: "provider/small", OneOff: true, Tokens: Tokens{OneOffRuns: 3}},
		}, Tokens{}},
		{"precounted user turn", []Entry{entry("", "pi", "provider/small", Tokens{Turns: 2})}, Tokens{Turns: 2}},
		{"cache-only volume", []Entry{entry("", "pi", "provider/small", Tokens{CachedRead: 2, CachedWrite: 3})}, Tokens{Turns: 1, CachedRead: 2, CachedWrite: 3}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			agents := defaultFile().AggregateAgents(c.entries)
			if c.want == (Tokens{}) {
				if len(agents) != 0 {
					t.Fatalf("empty usage produced agents: %+v", agents)
				}
			} else if len(agents) != 1 || agents[0].AgentID != "pi" || agents[0].Tokens != c.want {
				t.Fatalf("agents = %+v, want pi with %+v", agents, c.want)
			}
			assertAgentTotals(t, agents, c.want)
		})
	}
}

func TestAggregateAgentsOrdersByTotalThenID(t *testing.T) {
	entries := []Entry{
		entry("", "z", "provider/small", Tokens{Input: 2, Output: 2, Thought: 2, CachedRead: 3, CachedWrite: 3}),
		entry("", "a", "provider/small", Tokens{Input: 10}),
		entry("", "", "provider/small", Tokens{Output: 10, Thought: 10}),
		entry("", "A", "provider/small", Tokens{CachedWrite: 10}),
		entry("", "largest", "provider/small", Tokens{Input: 4, CachedRead: 4, CachedWrite: 4}),
		entry("", "small", "provider/small", Tokens{Output: 2, Thought: 2}),
		entry("", "turns-only", "provider/small", Tokens{Turns: 99}),
	}
	want := []string{"largest", "", "A", "a", "z", "small", "turns-only"}
	// Vary encounter order and repeat map-backed aggregation: ties must not
	// depend on either order, and neither Thought nor Turns changes the rank.
	for shift := range entries {
		rotated := append([]Entry(nil), entries[shift:]...)
		rotated = append(rotated, entries[:shift]...)
		before := append([]Entry(nil), rotated...)
		for repeat := 0; repeat < 3; repeat++ {
			agents := defaultFile().AggregateAgents(rotated)
			ids := make([]string, len(agents))
			for i, agent := range agents {
				ids[i] = agent.AgentID
			}
			if !reflect.DeepEqual(ids, want) {
				t.Errorf("rotation %d repeat %d IDs = %q, want %q", shift, repeat, ids, want)
			}
			assertAgentTotals(t, agents, Tokens{Turns: 105, Input: 16, Output: 14, Thought: 14, CachedRead: 7, CachedWrite: 17})
			if !reflect.DeepEqual(rotated, before) {
				t.Error("AggregateAgents reordered or changed input entries")
			}
		}
	}
}

func TestAggregateAgentsGroupingPreservesTotalsAndParts(t *testing.T) {
	models := []string{"first/shared:tag", "second/shared:tag", "first/beta-small", "first/manual", "first/beta-exempt"}
	var entries []Entry
	for i, model := range models {
		entries = append(entries,
			entry("2026-03-01", "pi", model, Tokens{Input: 10 * (i + 1)}),
			entry("2026-03-01", "codex", model, Tokens{Input: i + 1}))
	}
	before := append([]Entry(nil), entries...)
	groups := []Group{{Name: "Family", Models: []string{"SHARED:TAG", "beta-*"}}, {Name: "Custom"}}
	legacy := map[string]string{
		"first/shared:tag": "Family", "second/shared:tag": "Family", "first/beta-small": "Family", "first/beta-exempt": "Family",
	}
	explicit := map[string]string{
		"first/shared:tag": "Custom", "second/shared:tag": "Family", "first/beta-small": "Family", "first/manual": "Family",
	}
	cases := []struct {
		name             string
		groups           []Group
		assignments      map[string]string
		wantGroups       map[string]string
		merged, separate int
	}{
		{"no groups", nil, nil, nil, 4, 5},
		{"legacy wildcard and bare ID", groups, nil, legacy, 2, 2},
		{"explicit assignments and ungrouping", groups, map[string]string{
			" First/SHARED:TAG ": " custom ", "first/manual": "FAMILY", "first/beta-exempt": "",
		}, explicit, 3, 3},
		{"dangling assignment suppresses wildcard", groups, map[string]string{
			"first/shared:tag": "Custom", "first/manual": "Family", "first/beta-exempt": "Deleted",
		}, explicit, 3, 3},
	}
	wantAgents := map[string]Tokens{"pi": {Turns: 5, Input: 150}, "codex": {Turns: 5, Input: 15}}
	for _, c := range cases {
		for _, merge := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/merge=%t", c.name, merge), func(t *testing.T) {
				file := File{MergeModels: merge, Groups: c.groups, ModelGroups: c.assignments}
				agents := file.AggregateAgents(entries)
				if len(agents) != 2 {
					t.Fatalf("agents = %+v, want pi and codex", agents)
				}
				rowCount := c.separate
				if merge {
					rowCount = c.merged
				}
				for _, agent := range agents {
					want, ok := wantAgents[agent.AgentID]
					if !ok || agent.Tokens != want || len(agent.Models) != rowCount {
						t.Errorf("agent = %+v, want %+v and %d model rows", agent, want, rowCount)
					}
					factor := 1
					if agent.AgentID == "pi" {
						factor = 10
					}
					parts := make(map[string]Tokens, len(models))
					for i, model := range models {
						parts[model] = Tokens{Turns: 1, Input: factor * (i + 1)}
					}
					assertAgentParts(t, agent, parts)
					for _, row := range agent.Models {
						for _, part := range row.Parts {
							label, prefix := part.Model, "full:"
							if merge {
								label, prefix = Leaf(part.Model), "model:"
							}
							if group := c.wantGroups[part.Model]; group != "" {
								label, prefix = group, "group:"
							}
							if row.Label != label || row.PriceKey != label || row.Key != prefix+strings.ToLower(label) {
								t.Errorf("agent %q part %q is in wrong model/group row: %+v", agent.AgentID, part.Model, row)
							}
						}
					}
				}
				assertAgentTotals(t, agents, Tokens{Turns: 10, Input: 165})
				if !reflect.DeepEqual(entries, before) {
					t.Error("grouped AggregateAgents changed archive entries")
				}
			})
		}
	}
}

func TestAggregateAgentsCostsPreservePricePriorityAndCurrencies(t *testing.T) {
	models := []string{"full/family:tag", "route/family:tag", "full/plain:tag", "route/plain:tag", "route/unpriced"}
	var entries []Entry
	for _, agent := range []struct {
		id    string
		scale int
	}{{"pi", 1}, {"codex", 2}} {
		for _, model := range models {
			entries = append(entries, entry("2026-03-02", agent.id, model, Tokens{
				Input: agent.scale * 1_000_000, Output: agent.scale * 100_000, Thought: agent.scale * 100_000,
				CachedRead: agent.scale * 1_000_000, CachedWrite: agent.scale * 1_000_000,
			}))
		}
	}
	prices := []Price{
		{Model: "full/family:tag", Input: 7, Output: 11, CachedRead: 0.5, CachedWrite: 2, Currency: " eur "},
		{Model: "Family", Input: 2, Output: 3, CachedRead: 0.1, CachedWrite: 0.5},
		{Model: "family:tag", Input: 1, Output: 5, CachedRead: 0.2, CachedWrite: 0.4, Currency: "cny"},
		// An exact full price replaces the whole bare price, including its
		// zero output/cache rates; missing fields must not inherit a rate.
		{Model: "full/plain:tag", Input: 9, Currency: " CNY "},
		{Model: "plain:tag", Input: 3, Output: 2, CachedRead: 0.5, CachedWrite: 0.2, Currency: "usd"},
	}
	cases := []struct {
		name   string
		remove []string
		want   []Cost // One agent's unit volume; codex has twice pi's volume.
	}{
		{"full overrides group and bare", nil, []Cost{{Amount: 9, Currency: "CNY"}, {Amount: 10.6, Currency: "EUR"}, {Amount: 6.8, Currency: "USD"}}},
		{"group overrides bare", []string{"full/family:tag"}, []Cost{{Amount: 9, Currency: "CNY"}, {Amount: 9.7, Currency: "USD"}}},
		{"missing group falls back to bare", []string{"Family"}, []Cost{{Amount: 11.1, Currency: "CNY"}, {Amount: 10.6, Currency: "EUR"}, {Amount: 3.9, Currency: "USD"}}},
		{"missing full and group fall back to bare", []string{"full/family:tag", "Family"}, []Cost{{Amount: 13.2, Currency: "CNY"}, {Amount: 3.9, Currency: "USD"}}},
		{"only bare prices", []string{"full/family:tag", "Family", "full/plain:tag"}, []Cost{{Amount: 4.2, Currency: "CNY"}, {Amount: 7.8, Currency: "USD"}}},
	}
	for _, c := range cases {
		for _, merge := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/merge=%t", c.name, merge), func(t *testing.T) {
				file := defaultFile()
				file.MergeModels = merge
				file.SetGroup(-1, Group{Name: "Family", Models: []string{"family:*"}})
				for _, price := range prices {
					file.SetPrice(price)
				}
				for _, key := range c.remove {
					if !file.RemovePrice(key) {
						t.Fatalf("could not remove price %q", key)
					}
				}
				agents := file.AggregateAgents(entries)
				if len(agents) != 2 {
					t.Fatalf("agents = %+v, want pi and codex", agents)
				}
				combined := make(map[string]float64)
				for _, agent := range agents {
					scale := 1
					if agent.AgentID == "codex" {
						scale = 2
					} else if agent.AgentID != "pi" {
						t.Errorf("unexpected agent %q", agent.AgentID)
					}
					wantVolume := Tokens{Turns: 5, Input: scale * 5_000_000, Output: scale * 500_000, Thought: scale * 500_000, CachedRead: scale * 5_000_000, CachedWrite: scale * 5_000_000}
					if agent.Tokens != wantVolume {
						t.Errorf("agent %q tokens = %+v, want %+v (including unpriced model)", agent.AgentID, agent.Tokens, wantVolume)
					}
					wantCosts := make([]Cost, len(c.want))
					for i, cost := range c.want {
						wantCosts[i] = Cost{Amount: float64(scale) * cost.Amount, Currency: cost.Currency}
					}
					costs := file.Costs(agent.Models)
					assertAgentCosts(t, costs, wantCosts)
					for _, cost := range costs {
						combined[cost.Currency] += cost.Amount
					}
				}
				rows := file.Aggregate(entries, merge, "")
				wholeCosts := file.Costs(rows)
				wantCosts := make([]Cost, len(c.want))
				for i, cost := range c.want {
					wantCosts[i] = Cost{Amount: 3 * cost.Amount, Currency: cost.Currency}
				}
				assertAgentCosts(t, wholeCosts, wantCosts)
				if len(combined) != len(wholeCosts) {
					t.Errorf("agent currencies = %+v, whole bucket costs = %+v", combined, wholeCosts)
				}
				for _, cost := range wholeCosts {
					if amount, ok := combined[cost.Currency]; !ok || math.Abs(amount-cost.Amount) > 1e-9 {
						t.Errorf("combined agents' %s cost = %g, whole model bucket = %g", cost.Currency, amount, cost.Amount)
					}
				}
				assertAgentTotals(t, agents, Tokens{Turns: 10, Input: 15_000_000, Output: 1_500_000, Thought: 1_500_000, CachedRead: 15_000_000, CachedWrite: 15_000_000})
			})
		}
	}
}

func TestSeriesAgentsFollowValidatedCalendarBuckets(t *testing.T) {
	now := time.Date(2024, time.February, 15, 9, 0, 0, 0, time.FixedZone("east", 14*3600))
	valid := []Entry{
		entry("2024-01-31", "pi", "full/shared:tag", Tokens{Input: 1}),
		entry("2024-02-01", " \tpi ", "full/shared:tag", Tokens{Input: 10, Output: 4, Thought: 3, CachedRead: 2, CachedWrite: 1}),
		{Date: "2024-02-15", AgentID: "pi", Model: "full/shared:tag", Subagent: true, Tokens: Tokens{Turns: 99, Input: 20, Output: 6, Thought: 5, CachedRead: 3}},
		entry("2024-02-15", "codex", "full/shared:tag", Tokens{Input: 5, Output: 1, Thought: 1}),
		entry("2024-02-15", "\t", "route/shared:tag", Tokens{Input: 2}),
		{Date: "2024-02-16", AgentID: "pi ", Model: "full/other", OneOff: true, Tokens: Tokens{Turns: 99, Input: 7, Output: 3, Thought: 2, CachedWrite: 2}},
		entry("2024-02-29", "pi", "route/shared:tag", Tokens{Input: 30}), // Future leap day.
		entry("2024-03-01", "codex", "full/shared:tag", Tokens{Input: 100}),
		{Date: "2024-12-31", Model: "full/other", OneOff: true, Tokens: Tokens{Input: 200, Output: 10, Thought: 5}}, // Future month, unknown agent.
		entry("2024-02-10", "empty-only", "route/empty", Tokens{}),
	}
	entries := append([]Entry(nil), valid...)
	for _, date := range []string{
		"", " ", "2023-12-31", "2025-01-01", "2023-02-29", "2024-02-00", "2024-02-30", "2024-02-31",
		"2024-00-01", "2024-13-01", "2024-2-15", "2024-02-1", "2024-02-001",
		" 2024-02-15", "2024-02-15 ", "2024-02-29\n", "2024-02-01T00:00:00Z",
	} {
		entries = append(entries, entry(date, "excluded", "route/excluded", Tokens{Input: 10_000}))
	}
	before := append([]Entry(nil), entries...)
	cases := []struct {
		period string
		points int
		want   map[string]map[string]Tokens
		tokens Tokens
	}{
		{PeriodMonth, 29, map[string]map[string]Tokens{
			"2024-02-01": {"pi": {Turns: 1, Input: 10, Output: 4, Thought: 3, CachedRead: 2, CachedWrite: 1}},
			"2024-02-15": {
				"pi":    {SubagentRuns: 1, Input: 20, Output: 6, Thought: 5, CachedRead: 3},
				"codex": {Turns: 1, Input: 5, Output: 1, Thought: 1},
				"":      {Turns: 1, Input: 2},
			},
			"2024-02-16": {"pi": {OneOffRuns: 1, Input: 7, Output: 3, Thought: 2, CachedWrite: 2}},
			"2024-02-29": {"pi": {Turns: 1, Input: 30}},
		}, Tokens{Turns: 4, SubagentRuns: 1, OneOffRuns: 1, Input: 74, Output: 14, Thought: 11, CachedRead: 5, CachedWrite: 3}},
		{PeriodYear, 12, map[string]map[string]Tokens{
			"2024-01": {"pi": {Turns: 1, Input: 1}},
			"2024-02": {
				"pi":    {Turns: 2, SubagentRuns: 1, OneOffRuns: 1, Input: 67, Output: 13, Thought: 10, CachedRead: 5, CachedWrite: 3},
				"codex": {Turns: 1, Input: 5, Output: 1, Thought: 1},
				"":      {Turns: 1, Input: 2},
			},
			"2024-03": {"codex": {Turns: 1, Input: 100}},
			"2024-12": {"": {OneOffRuns: 1, Input: 200, Output: 10, Thought: 5}},
		}, Tokens{Turns: 6, SubagentRuns: 1, OneOffRuns: 2, Input: 375, Output: 24, Thought: 16, CachedRead: 5, CachedWrite: 3}},
	}
	for _, c := range cases {
		for _, merge := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/merge=%t", c.period, merge), func(t *testing.T) {
				file := defaultFile()
				file.MergeModels = merge
				file.SetGroup(-1, Group{Name: "Family", Models: []string{"other"}})
				series := file.Series(entries, c.period, now)
				if len(series.Points) != c.points || series.Tokens != c.tokens {
					t.Fatalf("series points/tokens = %d/%+v, want %d/%+v", len(series.Points), series.Tokens, c.points, c.tokens)
				}
				for _, point := range series.Points {
					want := c.want[point.Key]
					if len(point.Agents) != len(want) {
						t.Errorf("point %q agents = %+v, want %+v", point.Key, point.Agents, want)
					}
					var volume Tokens
					for _, tokens := range want {
						volume.Add(tokens)
					}
					if point.Tokens != volume || (len(want) == 0 && len(point.Rows) != 0) {
						t.Errorf("point %q rows/tokens = %+v/%+v, want %+v (empty future slots included)", point.Key, point.Rows, point.Tokens, volume)
					}
					for _, agent := range point.Agents {
						if tokens, ok := want[agent.AgentID]; !ok || agent.Tokens != tokens {
							t.Errorf("point %q agent %q tokens = %+v, want %+v", point.Key, agent.AgentID, agent.Tokens, tokens)
						}
						var kept []Entry
						for _, e := range valid {
							key := e.Date
							if c.period == PeriodYear {
								key = key[:7] // Fixtures are already canonical dates.
							}
							if key == point.Key && strings.TrimSpace(e.AgentID) == agent.AgentID {
								kept = append(kept, e)
							}
						}
						if !reflect.DeepEqual(agent.Models, file.Aggregate(kept, merge, "")) {
							t.Errorf("point %q agent %q models do not match only its validated slot entries: %+v", point.Key, agent.AgentID, agent.Models)
						}
					}
					assertAgentTotals(t, point.Agents, point.Tokens)
				}
				assertSeriesTotals(t, series)
				if !reflect.DeepEqual(entries, before) {
					t.Error("Series changed archive entries")
				}
			})
		}
	}
}

func TestSeriesAgentsKeepAllModelsAndAgentsBeyondTen(t *testing.T) {
	const count = 25
	var entries []Entry
	for agent := 1; agent <= count; agent++ {
		for model := 1; model <= count; model++ {
			entries = append(entries, entry("2026-01-02", fmt.Sprintf("agent-%02d", agent), fmt.Sprintf("provider/model-%02d", model), Tokens{Input: model}))
		}
	}
	for _, period := range []string{PeriodMonth, PeriodYear} {
		for _, merge := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/merge=%t", period, merge), func(t *testing.T) {
				file := defaultFile()
				file.MergeModels = merge
				series := file.Series(entries, period, time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC))
				index := 1
				if period == PeriodYear {
					index = 0
				}
				point := series.Points[index]
				if len(series.Rows) != count || len(point.Rows) != count || len(point.Agents) != count || series.Tokens != (Tokens{Turns: 625, Input: 8125}) {
					t.Fatalf("truncated series: rows=%d, point rows=%d, agents=%d, tokens=%+v", len(series.Rows), len(point.Rows), len(point.Agents), series.Tokens)
				}
				for i, agent := range point.Agents {
					if agent.AgentID != fmt.Sprintf("agent-%02d", i+1) || agent.Tokens != (Tokens{Turns: 25, Input: 325}) || len(agent.Models) != count {
						t.Fatalf("agent %d lost models, mixed agents or broke tie ordering: %+v", i, agent)
					}
					for j, row := range agent.Models {
						if row.Tokens != (Tokens{Turns: 1, Input: count - j}) || len(row.Parts) != 1 || row.Parts[0].Model != fmt.Sprintf("provider/model-%02d", count-j) {
							t.Errorf("agent %q model %d lost its full model/volume: %+v", agent.AgentID, j, row)
						}
					}
					if topTen := sumRows(agent.Models[:10]); topTen.Total() >= agent.Tokens.Total() {
						t.Errorf("agent %q total covers only the top ten models", agent.AgentID)
					}
				}
				var topAgents Tokens
				for _, agent := range point.Agents[:10] {
					topAgents.Add(agent.Tokens)
				}
				if topModels := sumRows(point.Rows[:10]); topModels.Total() >= point.Tokens.Total() || topAgents.Total() >= point.Tokens.Total() {
					t.Error("point total covers only the top ten models or agents")
				}
				for _, p := range series.Points {
					assertAgentTotals(t, p.Agents, p.Tokens)
				}
				assertSeriesTotals(t, series)
			})
		}
	}
}
