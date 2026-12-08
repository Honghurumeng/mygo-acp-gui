package usage

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLeafAndProvider(t *testing.T) {
	cases := []struct{ model, provider, leaf string }{
		{"openrouter/anthropic/claude-sonnet-4", "openrouter", "claude-sonnet-4"},
		{"demo/small", "demo", "small"},
		{"gpt-5", "", "gpt-5"},
		{"", "", ""},
		{"openai:gpt-5", "openai", "gpt-5"},
		{"trailing/", "trailing", "trailing/"},
	}
	for _, c := range cases {
		if got := Provider(c.model); got != c.provider {
			t.Errorf("Provider(%q) = %q, want %q", c.model, got, c.provider)
		}
		if got := Leaf(c.model); got != c.leaf {
			t.Errorf("Leaf(%q) = %q, want %q", c.model, got, c.leaf)
		}
	}
}

// entry builds one archived turn for the tests.
func entry(date, agent, model string, tokens Tokens) Entry {
	return Entry{Date: date, AgentID: agent, Model: model, Tokens: tokens}
}

func TestSameBareModelMergesAcrossProviders(t *testing.T) {
	file := defaultFile()
	entries := []Entry{
		entry("2026-01-02", "pi", "openrouter/anthropic/claude-sonnet-4", Tokens{Input: 1000, Output: 100}),
		entry("2026-01-02", "pi", "direct/anthropic/claude-sonnet-4", Tokens{Input: 2000, Output: 200}),
		entry("2026-01-02", "codex", "gpt-5", Tokens{Input: 500, Output: 50}),
	}

	merged := file.Aggregate(entries, true, "")
	if len(merged) != 2 {
		t.Fatalf("merged rows = %+v, want 2", merged)
	}
	if merged[0].Label != "claude-sonnet-4" || merged[0].Tokens.Input != 3000 || merged[0].Tokens.Output != 300 {
		t.Errorf("merged row = %+v", merged[0])
	}
	if len(merged[0].Parts) != 2 {
		t.Errorf("merged row keeps %d full models, want 2", len(merged[0].Parts))
	}
	if merged[0].Parts[0].Tokens.Input != 2000 {
		t.Errorf("parts are not largest first: %+v", merged[0].Parts)
	}

	separate := file.Aggregate(entries, false, "")
	if len(separate) != 3 {
		t.Fatalf("separate rows = %+v, want 3", separate)
	}
	for _, row := range separate {
		if row.Label != row.Parts[0].Model || len(row.Parts) != 1 {
			t.Errorf("separate row %+v is not one full model value", row)
		}
	}
}

func TestGroupOverridesTheBareName(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Claude", Models: []string{"claude-*", "openrouter/z-ai/glm-4.6"}})
	entries := []Entry{
		entry("2026-01-02", "", "openrouter/anthropic/claude-sonnet-4", Tokens{Input: 10}),
		entry("2026-01-02", "", "direct/anthropic/claude-opus", Tokens{Input: 20}),
		entry("2026-01-02", "", "openrouter/z-ai/glm-4.6", Tokens{Input: 30}),
		entry("2026-01-02", "", "openai/gpt-5", Tokens{Input: 40}),
		entry("2026-01-02", "", "direct/gpt-5", Tokens{Input: 5}),
	}

	rows := file.Aggregate(entries, true, "")
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want the group plus gpt-5", rows)
	}
	var group *Bucket
	for i := range rows {
		if rows[i].Label == "Claude" {
			group = &rows[i]
		}
	}
	if group == nil {
		t.Fatalf("group row missing: %+v", rows)
	}
	if group.Tokens.Input != 60 || len(group.Parts) != 3 {
		t.Errorf("group row = %+v", group)
	}
	if group.PriceKey != "Claude" {
		t.Errorf("group price key = %q", group.PriceKey)
	}

	// Groups remain intact; only ungrouped models split by provider.
	separate := file.Aggregate(entries, false, "")
	if len(separate) != 3 {
		t.Fatalf("separate rows = %+v, want the group and two full gpt-5 values", separate)
	}
	if separate[0].Key != "group:claude" || separate[0].PriceKey != "Claude" || separate[0].Tokens != group.Tokens || len(separate[0].Parts) != 3 {
		t.Errorf("separate group row = %+v", separate[0])
	}
	for _, row := range separate[1:] {
		if len(row.Parts) != 1 || row.Label != row.Parts[0].Model || row.PriceKey != row.Label {
			t.Errorf("ungrouped separate row = %+v", row)
		}
	}
}

func TestNormalizePeriodAndSince(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.Local)
	for _, period := range []string{"month", " month ", "today", "7d", "30d", "all", " yesterday ", "", "  ", "YEAR", "Month"} {
		if got := NormalizePeriod(period); got != PeriodMonth {
			t.Errorf("NormalizePeriod(%q) = %q, want month", period, got)
		}
		if got := Since(period, now); got != "2026-05-01" {
			t.Errorf("Since(%q) = %q, want month start", period, got)
		}
	}
	for _, period := range []string{"year", " year\t\n"} {
		if got := NormalizePeriod(period); got != PeriodYear {
			t.Errorf("NormalizePeriod(%q) = %q, want year", period, got)
		}
		if got := Since(period, now); got != "2026-01-01" {
			t.Errorf("Since(%q) = %q, want year start", period, got)
		}
	}
}

func TestPricesByModelAndGroup(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Claude", Models: []string{"claude-*"}})
	file.SetPrice(Price{Model: "Claude", Input: 3, Output: 15, CachedRead: 0.3, Currency: "usd"})
	file.SetPrice(Price{Model: "gpt-5", Input: 1.25, Output: 10})
	file.SetPrice(Price{Model: "openrouter/anthropic/claude-sonnet-4", Input: 6, Output: 30})

	if price := file.PriceFor("openrouter/anthropic/claude-sonnet-4"); price == nil || price.Input != 6 {
		t.Errorf("full value should win over the group: %+v", price)
	}
	if price := file.PriceFor("direct/anthropic/claude-haiku"); price == nil || price.Input != 3 || price.Currency != "USD" {
		t.Errorf("group price = %+v", price)
	}
	if price := file.PriceFor("openai/gpt-5"); price == nil || price.Input != 1.25 {
		t.Errorf("bare model price = %+v", price)
	}
	if price := file.PriceFor("openai/gpt-5-mini"); price != nil {
		t.Errorf("unexpected price for gpt-5-mini: %+v", price)
	}

	tokens := Tokens{Input: 1_000_000, Output: 100_000, Thought: 100_000, CachedRead: 1_000_000}
	group := file.PriceByKey("Claude")
	// Thought is already inside Output, so it adds no extra output share.
	if got := group.Cost(tokens); got != 3+15*0.1+0.3 {
		t.Errorf("group cost = %v", got)
	}

	entries := []Entry{
		entry("2026-01-02", "", "direct/anthropic/claude-haiku", tokens),
		entry("2026-01-02", "", "openai/gpt-5", Tokens{Input: 1}),
	}
	rows := file.Aggregate(entries, true, "")
	costs := file.Costs(rows)
	if len(costs) != 1 || costs[0].Currency != "USD" {
		t.Fatalf("costs = %+v", costs)
	}
	// The haiku row costs the group rate; gpt-5 has its own price.
	want := group.Cost(tokens) + file.PriceByKey("gpt-5").Cost(Tokens{Input: 1})
	if math.Abs(costs[0].Amount-want) > 1e-9 {
		t.Errorf("total cost = %v, want %v", costs[0].Amount, want)
	}

	// A price whose only rate is zero is not a price.
	file.SetPrice(Price{Model: "free-model"})
	if file.PriceByKey("free-model") != nil {
		t.Error("a price without rates was saved")
	}
	if file.RemovePrice("gpt-5") != true || file.PriceByKey("gpt-5") != nil {
		t.Error("RemovePrice did not drop the price")
	}
}

// Turns of one day and model sum into one row, and a model under another
// agent keeps its own part inside that row.
func TestAggregateSumsOneDayPerModel(t *testing.T) {
	file := defaultFile()
	entries := []Entry{
		entry("2026-01-02", "pi", "demo/small", Tokens{Input: 10, Output: 1}),
		entry("2026-01-02", "pi", "demo/small", Tokens{Input: 10, Output: 1}),
		entry("2026-01-02", "pi", "demo/small", Tokens{}),
		entry("2026-01-02", "other", "demo/small", Tokens{Input: 5}),
	}
	rows := file.Aggregate(entries, true, "")
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one summed row", rows)
	}
	if rows[0].Tokens.Input != 25 || rows[0].Tokens.Output != 2 {
		t.Errorf("summed row = %+v", rows[0])
	}
	// A turn without a usage block is not a real answer and adds no turn.
	if rows[0].Tokens.Turns != 3 {
		t.Errorf("turns = %d, want the three entries passed to it", rows[0].Tokens.Turns)
	}
}

func TestSanitizeDropsBrokenSettings(t *testing.T) {
	var file File
	file.Version = 0
	file.Period = "nonsense"
	file.Prices = []Price{{Model: "a", Input: -5}, {Model: "", Input: 1}}
	file.Groups = []Group{{Name: "  "}, {Name: "Same", Models: []string{"a"}}, {Name: "same", Models: []string{"b"}}}
	if err := file.Sanitize(); err == nil {
		t.Fatal("Sanitize reported no problems")
	}
	if file.Version != CurrentVersion || file.Period != PeriodMonth {
		t.Errorf("version/period = %d/%q", file.Version, file.Period)
	}
	if len(file.Prices) != 0 {
		t.Errorf("prices = %+v, want none", file.Prices)
	}
	if len(file.Groups) != 1 || file.Groups[0].Name != "Same" {
		t.Errorf("groups = %+v", file.Groups)
	}
}

// A usage.json written before the archive became the ledger still carries
// day rows. They must not be imported on top of the archive's own rows, or
// every number would count twice.
func TestOldDayRowsAreIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	raw := []byte(`{
		"version": 1,
		"days": [{"date": "2026-01-02", "model": "demo/small", "tokens": {"input": 999}}],
		"prices": [{"model": "gpt-5", "input": 1}]
	}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Prices) != 1 || file.Prices[0].Model != "gpt-5" {
		t.Fatalf("prices = %+v", file.Prices)
	}
	if rows := file.Aggregate(nil, true, ""); len(rows) != 0 {
		t.Errorf("rows = %+v, want none: the archive is the ledger", rows)
	}
}

func TestSplitModelsAndCleanGroup(t *testing.T) {
	got := SplitModels(" claude-*\nopenrouter/anthropic/claude, claude-*,  ")
	want := []string{"claude-*", "openrouter/anthropic/claude"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("SplitModels = %v, want %v", got, want)
	}
	group := CleanGroup(Group{Name: "  My   models ", Models: []string{" a ", "", "A"}})
	if group.Name != "My models" || len(group.Models) != 1 || group.Models[0] != "a" {
		t.Errorf("CleanGroup = %+v", group)
	}
}

func TestStoreRoundTripsAndTolerateAMissingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")
	store := Open(path)
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !file.MergeModels || file.Period != PeriodMonth {
		t.Fatalf("defaults = %+v", file)
	}
	file.SetGroup(-1, Group{Name: "Claude", Models: []string{"claude"}})
	file.SetPrice(Price{Model: "Claude", Input: 2, Output: 3})
	if !file.AssignModel(" OpenRouter/Anthropic/Claude ", " claude ") || !file.AssignModel("direct/anthropic/claude", "") {
		t.Fatal("could not assign models")
	}
	file.MergeModels = false
	file.Period = PeriodYear
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Version != CurrentVersion || loaded.MergeModels || loaded.Period != PeriodYear || len(loaded.Groups) != 1 || len(loaded.Prices) != 1 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if len(loaded.ModelGroups) != 2 || loaded.ModelGroups["openrouter/anthropic/claude"] != "Claude" {
		t.Errorf("assignments = %+v", loaded.ModelGroups)
	}
	if name, ok := loaded.ModelGroups["direct/anthropic/claude"]; !ok || name != "" || loaded.GroupFor("direct/anthropic/claude") != nil {
		t.Error("explicit ungrouping did not survive the round trip")
	}
	if loaded.PriceFor("openrouter/anthropic/claude") == nil {
		t.Error("price did not survive the round trip")
	}
}

func TestStoreRejectsCorruptJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path).Load(); err == nil {
		t.Fatal("corrupt JSON loaded without an error")
	}
}

func TestAFileWithoutMergeModelsOpensMerged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	raw, err := json.Marshal(map[string]any{
		"version": 1,
		"prices":  []Price{{Model: "gpt-5", Input: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !file.MergeModels {
		t.Error("an older file did not open merged")
	}
}

func TestTokensHelpers(t *testing.T) {
	tokens := Tokens{Input: 1, Output: 2, Thought: 3, CachedRead: 4, CachedWrite: 5}
	// Thought is a detail of Output, so it is not a sixth counter in Total.
	if tokens.Total() != 12 || tokens.Prompt() != 10 {
		t.Errorf("Total/Prompt = %d/%d", tokens.Total(), tokens.Prompt())
	}
	var sum Tokens
	sum.Add(Tokens{Turns: 1, Input: 2, Output: -5})
	if sum.Turns != 1 || sum.Input != 2 || sum.Output != 0 {
		t.Errorf("Add = %+v", sum)
	}
	if !(Tokens{}).Empty() || !(Tokens{Turns: 1}).Empty() == false {
		t.Error("Empty is wrong")
	}
}

// A delegated child run adds tokens and its own run count, but it is not a
// user turn: the panel must not claim the parent spent a turn on it. Its volume
// still lands in the row of its model, and the row's price covers it.
func TestAggregateCountsSubagentRuns(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Claude", Models: []string{"claude-*"}})
	file.SetPrice(Price{Model: "Claude", Input: 3, Output: 15})
	subagent := Entry{
		Date: "2026-01-02", AgentID: "pi", Model: "openrouter/anthropic/claude-sonnet-4",
		Subagent: true,
		Tokens:   Tokens{SubagentRuns: 1, Input: 1_000_000, Output: 100_000},
	}

	// Merged: the child's tokens join the parent's turn in the same row.
	merged := file.Aggregate([]Entry{
		entry("2026-01-02", "pi", "direct/anthropic/claude-sonnet-4", Tokens{Input: 10, Output: 1}),
		subagent,
	}, true, "")
	if len(merged) != 1 {
		t.Fatalf("merged rows = %+v, want the group row alone", merged)
	}
	row := merged[0]
	if row.Label != "Claude" || row.Tokens.Input != 1_000_010 || row.Tokens.Output != 100_001 {
		t.Errorf("merged row = %+v", row)
	}
	if row.Tokens.Turns != 1 || row.Tokens.SubagentRuns != 1 {
		t.Errorf("merged turns/subagents = %d/%d, want 1/1", row.Tokens.Turns, row.Tokens.SubagentRuns)
	}
	if len(row.Parts) != 2 {
		t.Fatalf("parts = %+v, want the two full model values", row.Parts)
	}
	for _, part := range row.Parts {
		want := 0
		if part.Model == subagent.Model {
			want = 1
		}
		if part.Tokens.SubagentRuns != want || part.Tokens.Turns != 1-want {
			t.Errorf("part %+v booked the wrong kind of run", part)
		}
	}
	// The group price covers the child's tokens too.
	want := file.PriceByKey("Claude").Cost(Tokens{Input: 1_000_010, Output: 100_001})
	if costs := file.Costs(merged); len(costs) != 1 || math.Abs(costs[0].Amount-want) > 1e-9 {
		t.Errorf("costs = %+v, want %v", costs, want)
	}

	// Separate mode still honors the group. Parts keep the child's full
	// value and run count, and the group price still covers both parts.
	separate := file.Aggregate([]Entry{
		entry("2026-01-02", "pi", "direct/anthropic/claude-sonnet-4", Tokens{Input: 10}),
		subagent,
	}, false, "")
	if len(separate) != 1 || separate[0].Key != "group:claude" || separate[0].PriceKey != "Claude" {
		t.Fatalf("separate rows = %+v, want the group alone", separate)
	}
	if got := separate[0].Tokens; got.Turns != 1 || got.SubagentRuns != 1 || got.Input != 1_000_010 || got.Output != 100_000 {
		t.Errorf("separate group volume = %+v", got)
	}
	if len(separate[0].Parts) != 2 {
		t.Fatalf("separate parts = %+v", separate[0].Parts)
	}
	for _, part := range separate[0].Parts {
		if part.Model == subagent.Model && (part.Tokens.Turns != 0 || part.Tokens.SubagentRuns != 1) {
			t.Errorf("subagent part = %+v", part)
		}
	}
	if costs := file.CostLabel(separate[0]); len(costs) != 1 || math.Abs(costs[0].Amount-4.50003) > 1e-9 {
		t.Errorf("separate group costs = %+v, want 4.50003", costs)
	}

	// An entry that only reports the count still counts one run: the panel
	// sets the flag, the archive may not have booked it.
	rows := file.Aggregate([]Entry{{Date: "2026-01-02", Model: "demo/small", Subagent: true,
		Tokens: Tokens{Input: 5}}}, true, "")
	if len(rows) != 1 || rows[0].Tokens.Turns != 0 || rows[0].Tokens.SubagentRuns != 1 {
		t.Fatalf("rows = %+v, want one run and no turn", rows)
	}
}

// A one-off call is volume like a child run: it adds its tokens and one
// OneOffRun, never a Turn, and it folds into the row of its model. It can share
// that row with a child run and with a user turn without either count leaking.
func TestAggregateCountsOneOffRuns(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Claude", Models: []string{"claude-*"}})
	file.SetPrice(Price{Model: "Claude", Input: 3, Output: 15})
	oneOff := Entry{
		Date: "2026-01-02", AgentID: "pi", Model: "command/deepseek/deepseek-v4.1-flash",
		OneOff: true,
		Tokens: Tokens{OneOffRuns: 1, Input: 1_000_000, Output: 100_000, Thought: 20_000},
	}

	rows := file.Aggregate([]Entry{oneOff}, true, "")
	if len(rows) != 1 {
		t.Fatalf("rows = %+v, want one row", rows)
	}
	row := rows[0]
	if row.Tokens.Turns != 0 || row.Tokens.OneOffRuns != 1 || row.Tokens.SubagentRuns != 0 {
		t.Errorf("one-off row = %+v, want one run and no turn", row.Tokens)
	}
	if got := row.Tokens.Total(); got != 1_100_000 {
		// Output already contains Thought; the total is input + output + cache.
		t.Errorf("total = %d, want the counters summed without the thought detail", got)
	}

	// Merged: the one-off, a child run and a user turn share the model row,
	// and each keeps its own kind of count.
	merged := file.Aggregate([]Entry{
		entry("2026-01-02", "pi", "openrouter/anthropic/claude-sonnet-4", Tokens{Input: 10, Output: 1}),
		{Date: "2026-01-02", AgentID: "pi", Model: "direct/anthropic/claude-sonnet-4",
			Subagent: true, Tokens: Tokens{SubagentRuns: 1, Input: 20}},
		{Date: "2026-01-02", AgentID: "pi", Model: "direct/anthropic/claude-sonnet-4",
			OneOff: true, Tokens: Tokens{OneOffRuns: 1, Input: 30}},
	}, true, "")
	if len(merged) != 1 {
		t.Fatalf("merged rows = %+v, want the group row alone", merged)
	}
	mergedRow := merged[0]
	if mergedRow.Label != "Claude" || mergedRow.Tokens.Input != 60 {
		t.Errorf("merged row = %+v", mergedRow)
	}
	if mergedRow.Tokens.Turns != 1 || mergedRow.Tokens.SubagentRuns != 1 || mergedRow.Tokens.OneOffRuns != 1 {
		t.Errorf("merged turns/subagents/one-offs = %d/%d/%d, want 1/1/1",
			mergedRow.Tokens.Turns, mergedRow.Tokens.SubagentRuns, mergedRow.Tokens.OneOffRuns)
	}
	for _, part := range mergedRow.Parts {
		if part.Model == "openrouter/anthropic/claude-sonnet-4" {
			if part.Tokens.Turns != 1 || part.Tokens.SubagentRuns != 0 || part.Tokens.OneOffRuns != 0 {
				t.Errorf("user part %+v booked the wrong kind of run", part)
			}
			continue
		}
		// The other full value carries both the child run and the one-off
		// call; parts add up per model value, so both counts live here.
		if part.Tokens.Turns != 0 || part.Tokens.SubagentRuns != 1 || part.Tokens.OneOffRuns != 1 {
			t.Errorf("one-off part %+v booked the wrong kind of run", part)
		}
	}
	// The group price covers the one-off's tokens too, and its thought
	// counter is billed at the output rate like any other row.
	want := file.PriceByKey("Claude").Cost(Tokens{Input: 60, Output: 1})
	if costs := file.Costs(merged); len(costs) != 1 || math.Abs(costs[0].Amount-want) > 1e-9 {
		t.Errorf("costs = %+v, want %v", costs, want)
	}
	if file.PriceByKey("Claude").Cost(oneOff.Tokens) <= 0 {
		t.Error("the one-off alone has no price")
	}

	// An entry that only sets the flag still counts one run.
	flagOnly := file.Aggregate([]Entry{{Date: "2026-01-02", Model: "demo/small",
		OneOff: true, Tokens: Tokens{Input: 5}}}, true, "")
	if len(flagOnly) != 1 || flagOnly[0].Tokens.Turns != 0 || flagOnly[0].Tokens.OneOffRuns != 1 {
		t.Fatalf("rows = %+v, want one one-off run and no turn", flagOnly)
	}
}
