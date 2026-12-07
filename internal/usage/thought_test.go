package usage

import "testing"

// The agents this app reads count reasoning inside output: pi reports
// `reasoning` next to an `output` it is already part of, and codex-acp maps
// `reasoningOutputTokens` out of `outputTokens`. Treating Thought as a sixth
// counter would show a bigger number than the agent's own total and charge the
// output share twice.
func TestThoughtIsADetailOfOutput(t *testing.T) {
	// A real pi one-off call: input 447, output 3, reasoning 1, totalTokens 450,
	// cost.total 0.00006885.
	tokens := Tokens{Input: 447, Output: 3, Thought: 1}
	if got := tokens.Total(); got != 450 {
		t.Errorf("Total() = %d, want pi's own totalTokens 450", got)
	}
	price := Price{Model: "deepseek-v4.1-flash", Input: 0.15, Output: 0.60}
	if got, want := price.Cost(tokens), (447*0.15+3*0.60)/1_000_000; got-want > 1e-12 || want-got > 1e-12 {
		t.Errorf("Cost() = %v, want %v (thought billed once, inside output)", got, want)
	}

	// A stored volume carries the same rule: the thought counter is on the row
	// for the detail line but never moves the total.
	stored := Tokens{Input: 1000, Output: 200, Thought: 200, CachedRead: 300, CachedWrite: 400}
	if got := stored.Total(); got != 1900 {
		t.Errorf("Total() = %d, want input+output+cache only", got)
	}
}

// Aggregating keeps the detail intact: every counter is folded, so the panel can
// still show the thought share, while the row's total stays the agent's own.
func TestAggregateKeepsThoughtAsADetail(t *testing.T) {
	file := File{MergeModels: true}
	rows := file.Aggregate([]Entry{{
		Date: "2026-01-02", Model: "demo/large",
		Tokens: Tokens{Turns: 1, Input: 1000, Output: 200, Thought: 150},
	}}, true, "")
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if got := rows[0].Tokens; got.Thought != 150 || got.Total() != 1200 {
		t.Errorf("row = %+v, want thought 150 kept as a detail and total 1200", got)
	}
}
