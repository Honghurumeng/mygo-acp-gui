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
		{" gpt-5 \t", "", "gpt-5"},
		{"", "", ""},
		{" \t\n", "", ""},
		{"openai:gpt-5", "openai", "gpt-5"},
		{" openai:gpt-5 \t", "openai", "gpt-5"},
		{"amazon-bedrock/amazon.nova-lite-v1:0", "amazon-bedrock", "amazon.nova-lite-v1:0"},
		{"amazon-bedrock/amazon.nova-pro-v1:0", "amazon-bedrock", "amazon.nova-pro-v1:0"},
		{"openrouter/vendor/model:free", "openrouter", "model:free"},
		{"router:region/vendor/model:custom:tag", "router:region", "model:custom:tag"},
		{"provider:model:custom:tag", "provider", "model:custom:tag"},
		// Without a slash, the first colon is always the legacy provider separator.
		{"model:tag", "model", "tag"},
		{"provider:model:", "provider", "model:"},
		{"/model:tag", "", "model:tag"},
		{":model:tag", "", "model:tag"},
		{"provider//model:tag", "provider", "model:tag"},
		{"trailing/", "trailing", "trailing/"},
		{"trailing:", "trailing", "trailing:"},
		{"trailing:model:/", "trailing:model:", "trailing:model:/"},
		{"provider//", "provider", "provider//"},
		{"/", "", "/"},
		{":", "", ":"},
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

func TestTaggedModelGroupMatching(t *testing.T) {
	for _, c := range []struct {
		model, token string
		want         bool
	}{
		{"amazon-bedrock/amazon.nova-lite-v1:0", "amazon.nova-lite-v1:0", true},
		{"amazon-bedrock/amazon.nova-pro-v1:0", "amazon.nova-lite-v1:0", false},
		{"amazon-bedrock/amazon.nova-lite-v1:0", "0", false},
		{"amazon-bedrock/amazon.nova-lite-v1:0", "amazon.nova-lite-v1", false},
		{"openrouter/vendor/model-a:free", "vendor/model-a:free", true},
		{"openrouter/vendor/model-a:free", " MODEL-A:FREE ", true},
		{"openrouter/vendor/model-a:free", "free", false},
		{"openrouter/vendor/model-a:free", "free*", false},
		{"openrouter/vendor/model-a:free", "model-a", false},
		{"openrouter/vendor/model-a:free", "model-a:*", true},
		{"openrouter/vendor/model-a:free", "vendor/model-a:*", false},
		{"openrouter/vendor/model-a:free", "vendor/model-a", false},
		{"router:region/vendor/model:tag", "region/vendor/model:tag", false},
		{"router:region/vendor/model:tag", "vendor/model:tag", true},
		{"provider:model:custom:tag", "model:custom:tag", true},
		{"provider:model:custom:tag", "custom:tag", false},
		{"provider:model:custom:tag", "tag", false},
		{"provider:model:custom:tag", "model:*", true},
		{"provider:model:custom:tag", "provider:*", true},
		{"openai:gpt-5", "gpt-5", true},
		{"openai:gpt-5", "openai:gpt-5", true},
		{"router:anthropic:claude", "anthropic:claude", true},
		{"router:anthropic:claude", "claude", false},
		{"model:tag", "tag", true}, // The documented colon-only ambiguity.
		{"provider/model:tag", "", false},
		{"", "tag", false},
	} {
		file := File{Groups: []Group{{Name: "Tagged", Models: []string{c.token}}}}
		if got := file.GroupFor(c.model) != nil; got != c.want {
			t.Errorf("group match(%q, %q) = %t, want %t", c.model, c.token, got, c.want)
		}
	}
}

func TestTaggedModelsMergeOnlyForTheSameID(t *testing.T) {
	cases := []struct {
		name   string
		models []string
		want   map[string]int
	}{
		{"different models with the same tag", []string{"provider/model-a:tag", "provider/model-b:tag"}, map[string]int{"model-a:tag": 1, "model-b:tag": 1}},
		{"different tags", []string{"provider/model-a:tag", "provider/model-a:other"}, map[string]int{"model-a:tag": 1, "model-a:other": 1}},
		{"tagged and untagged", []string{"provider/model-a:tag", "provider/model-a"}, map[string]int{"model-a:tag": 1, "model-a": 1}},
		{"same tagged ID across providers", []string{"first/vendor/model-a:custom:tag", "second/model-a:custom:tag", "third:model-a:custom:tag"}, map[string]int{"model-a:custom:tag": 3}},
		{"OpenRouter free models remain distinct", []string{"openrouter/vendor/model-a:free", "openrouter/vendor/model-b:free"}, map[string]int{"model-a:free": 1, "model-b:free": 1}},
		{"same free ID across providers", []string{"openrouter/vendor/model-a:free", "direct/model-a:free"}, map[string]int{"model-a:free": 2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := defaultFile()
			var entries []Entry
			for _, model := range c.models {
				entries = append(entries, entry("2026-01-02", "pi", model, Tokens{Input: 1}))
			}
			rows := file.Aggregate(entries, file.MergeModels, "")
			if len(rows) != len(c.want) {
				t.Fatalf("merged rows = %+v, want %v", rows, c.want)
			}
			for _, row := range rows {
				count, ok := c.want[row.Label]
				if !ok || row.Tokens != (Tokens{Turns: count, Input: count}) || len(row.Parts) != count {
					t.Errorf("merged row = %+v, want %v", row, c.want)
				}
				if row.PriceKey != row.Label || row.Key != "model:"+strings.ToLower(row.Label) {
					t.Errorf("merged row lost its tagged identity: %+v", row)
				}
			}
			separate := file.Aggregate(entries, false, "")
			if len(separate) != len(c.models) {
				t.Fatalf("separate rows = %+v, want %d", separate, len(c.models))
			}
			for _, row := range separate {
				if len(row.Parts) != 1 || row.Label != row.Parts[0].Model || row.PriceKey != row.Label || row.Key != "full:"+strings.ToLower(row.Label) {
					t.Errorf("separate row lost its full identity: %+v", row)
				}
			}
		})
	}
}

func TestTaggedModelPricePriority(t *testing.T) {
	file := defaultFile()
	file.SetGroup(-1, Group{Name: "Tagged", Models: []string{"model:custom:tag"}})
	for _, price := range []Price{
		{Model: "model:custom:tag", Input: 1, Output: 2},
		{Model: "first/model:custom:tag", Input: 7},
		{Model: "colon:model:custom:tag", Input: 9},
		{Model: "Tagged", Input: 3, Output: 4},
		{Model: "model", Input: 50},
		{Model: "tag", Input: 100},
		{Model: "custom:tag", Input: 200},
		{Model: "model:free", Input: 1.5},
		{Model: "free", Input: 300},
		{Model: "gpt-5", Input: 2},
		{Model: "plain-model", Input: 5},
	} {
		file.SetPrice(price)
	}
	for _, c := range []struct {
		model, key, price string
		input, output     float64
	}{
		{" First/MODEL:custom:tag ", "Tagged", "first/model:custom:tag", 7, 0},
		{"second/vendor/model:custom:tag", "Tagged", "Tagged", 3, 4},
		{"colon:model:custom:tag", "Tagged", "colon:model:custom:tag", 9, 0},
		{"model:custom:tag", "Tagged", "model:custom:tag", 1, 2},
		{"openrouter/vendor/model:free", "model:free", "model:free", 1.5, 0},
		// Price keys are literal: an exact raw value wins even for ambiguous input.
		{"model:free", "free", "model:free", 1.5, 0},
		{"openai:gpt-5", "gpt-5", "gpt-5", 2, 0},
		{"plain-model", "plain-model", "plain-model", 5, 0},
		{"first/other:custom:tag", "other:custom:tag", "", 0, 0},
		{"first/model:other", "model:other", "", 0, 0},
		{"first/model", "model", "model", 50, 0},
		{"", "", "", 0, 0},
		{" \t", "", "", 0, 0},
	} {
		if got := file.PriceKey(c.model); got != c.key {
			t.Errorf("PriceKey(%q) = %q, want %q", c.model, got, c.key)
		}
		price := file.PriceFor(c.model)
		if c.price == "" {
			if price != nil {
				t.Errorf("PriceFor(%q) = %+v, want no price", c.model, price)
			}
		} else if price == nil || price.Model != c.price || price.Input != c.input || price.Output != c.output {
			t.Errorf("PriceFor(%q) = %+v, want %q with input/output %g/%g", c.model, price, c.price, c.input, c.output)
		}
	}
	if !file.RemovePrice("Tagged") {
		t.Fatal("group price was not removed")
	}
	for _, model := range []string{"second/vendor/model:custom:tag", "second:model:custom:tag"} {
		if price := file.PriceFor(model); price == nil || price.Model != "model:custom:tag" || price.Input != 1 || price.Output != 2 {
			t.Errorf("PriceFor(%q) without a group price = %+v, want the intact bare-name price", model, price)
		}
		if file.PriceKey(model) != "Tagged" {
			t.Error("removing a group price changed the model's group price key")
		}
	}
	file.RemovePrice("first/model:custom:tag")
	if price := file.PriceFor("first/model:custom:tag"); price == nil || price.Model != "model:custom:tag" {
		t.Errorf("full price removal did not fall back to the tagged bare name: %+v", price)
	}
}

func TestNovaTaggedModelsUseBarePrices(t *testing.T) {
	const lite = "amazon-bedrock/amazon.nova-lite-v1:0"
	const pro = "amazon-bedrock/amazon.nova-pro-v1:0"
	file := defaultFile()
	file.SetPrice(Price{Model: "amazon.nova-lite-v1:0", Input: 1})
	file.SetPrice(Price{Model: "amazon.nova-pro-v1:0", Input: 3})
	file.SetPrice(Price{Model: "0", Input: 99}) // A shared tag must never supply the rate.
	entries := []Entry{
		entry("2026-12-08", "pi", lite, Tokens{Input: 1_000_000}),
		entry("2026-12-08", "pi", pro, Tokens{Input: 1_000_000}),
	}
	for _, mode := range []struct {
		name  string
		merge bool
	}{{"merged", true}, {"separate", false}} {
		t.Run(mode.name, func(t *testing.T) {
			rows := file.Aggregate(entries, mode.merge, "")
			if len(rows) != 2 {
				t.Fatalf("rows = %+v, want two distinct tagged models", rows)
			}
			for _, row := range rows {
				if len(row.Parts) != 1 || row.Tokens != (Tokens{Turns: 1, Input: 1_000_000}) {
					t.Fatalf("row = %+v, want one million input tokens for one full model", row)
				}
				label := row.Parts[0].Model
				if mode.merge {
					label = Leaf(label)
				}
				if row.Label != label || row.PriceKey != label {
					t.Errorf("row lost its tagged label/price key: %+v", row)
				}
				want := 1.0
				if row.Parts[0].Model == pro {
					want = 3
				} else if row.Parts[0].Model != lite {
					t.Errorf("unexpected model: %+v", row.Parts[0])
				}
				if costs := file.CostLabel(row); len(costs) != 1 || costs[0] != (Cost{Amount: want, Currency: "USD"}) {
					t.Errorf("row costs = %+v, want %g USD", costs, want)
				}
			}
			if costs := file.Costs(rows); len(costs) != 1 || costs[0] != (Cost{Amount: 4, Currency: "USD"}) {
				t.Errorf("total costs = %+v, want 4 USD", costs)
			}
		})
	}

	// Each part of a merged tagged row still resolves its own full/bare rate.
	file.SetPrice(Price{Model: lite, Input: 2})
	entries = append(entries, entry("2026-12-08", "pi", "proxy/amazon.nova-lite-v1:0", Tokens{Input: 1_000_000}))
	rows := file.Aggregate(entries, true, "")
	if len(rows) != 2 || rows[0].Label != "amazon.nova-lite-v1:0" || rows[0].Tokens.Input != 2_000_000 || len(rows[0].Parts) != 2 {
		t.Fatalf("full-price override changed merged identities: %+v", rows)
	}
	if costs := file.CostLabel(rows[0]); len(costs) != 1 || costs[0] != (Cost{Amount: 3, Currency: "USD"}) {
		t.Errorf("merged lite costs = %+v, want 2 USD full price + 1 USD bare price", costs)
	}
	if costs := file.Costs(rows); len(costs) != 1 || costs[0] != (Cost{Amount: 6, Currency: "USD"}) {
		t.Errorf("total costs with a provider override = %+v, want 6 USD", costs)
	}
}
