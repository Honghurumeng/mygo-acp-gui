package usage

import (
	"sort"
	"strings"
)

// AgentBucket is one agent's share of a calendar slot. Models keeps the
// underlying model/group rows so prices still apply to each full model value.
type AgentBucket struct {
	AgentID string
	Tokens  Tokens
	Models  []Bucket
}

// AggregateAgents partitions the same entries as the model list by agent.
// Callers pass the calendar slot's validated entries; no date is invented for
// missing timestamps, and an empty AgentID stays unknown rather than guessed.
func (f File) AggregateAgents(entries []Entry) []AgentBucket {
	byAgent := make(map[string][]Entry)
	for _, entry := range entries {
		if entry.Tokens.Empty() {
			continue
		}
		id := strings.TrimSpace(entry.AgentID)
		byAgent[id] = append(byAgent[id], entry)
	}
	rows := make([]AgentBucket, 0, len(byAgent))
	for id, entries := range byAgent {
		models := f.Aggregate(entries, f.MergeModels, "")
		rows = append(rows, AgentBucket{AgentID: id, Tokens: sumRows(models), Models: models})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Tokens.Total() != rows[j].Tokens.Total() {
			return rows[i].Tokens.Total() > rows[j].Tokens.Total()
		}
		return rows[i].AgentID < rows[j].AgentID
	})
	return rows
}
