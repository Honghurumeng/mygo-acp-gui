package ui

import (
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/session"
)

// subagentPlan is one finished child run as pi reports it: the model, the
// counters, the dispatching parent turn and the duration.
func subagentPlan(status string) []session.PlanEntry {
	return []session.PlanEntry{{
		Content: "[subagent] audit docs", Status: status, Priority: "medium",
		Section: session.PlanSectionAgents,
		Agent: &session.PlanAgent{
			ID: "gui-audit", Description: "audit docs", ParentTurn: 1,
			Provider: "anthropic", Model: "claude-sonnet-4-5", Thinking: "high",
			Tokens: 4000, InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 2500,
			DurationMS: 22000,
		},
	}}
}

// A finished child run is booked into the session's subagents once, under its
// own provider/model, and never into the user turns: a replay of the same plan
// update must not book it again, and the turn ledger must not grow a row that a
// child did not run.
func TestSubagentUsageIsRecordedOnce(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)
	index := app.archiveIndex("fake", chat.Info.SessionID)
	if index < 0 {
		t.Fatalf("session was not archived: %+v", app.Archived)
	}
	sentAt := time.Now().Add(-2 * time.Minute).UTC().Truncate(time.Second)
	app.recordUserTurnSent(chat, 1, sentAt)

	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: subagentPlan("completed")})
	tt.Frame()

	record := app.Archived[app.archiveIndex("fake", chat.Info.SessionID)]
	if len(record.Subagents) != 1 {
		t.Fatalf("subagents = %+v, want one recorded run", record.Subagents)
	}
	sub := record.Subagents[0]
	if sub.ID != "gui-audit" || sub.ParentTurn != 1 || sub.Model != "anthropic/claude-sonnet-4-5" ||
		sub.Status != "completed" || sub.DurationMs != 22000 {
		t.Errorf("subagent = %+v", sub)
	}
	if sub.Tokens == nil || sub.Tokens.Total != 4000 || sub.Tokens.Input != 1000 ||
		sub.Tokens.Output != 500 || sub.Tokens.CachedRead != 2500 {
		t.Errorf("subagent tokens = %+v", sub.Tokens)
	}
	// The date is the parent turn's local send time: a plan update has no
	// absolute start, and the run was dispatched by that prompt.
	if sub.StartedAt != sentAt.Format(time.RFC3339Nano) {
		t.Errorf("startedAt = %q, want the parent turn's send time %q",
			sub.StartedAt, sentAt.Format(time.RFC3339Nano))
	}
	if at, err := time.Parse(time.RFC3339Nano, sub.StartedAt); err != nil || at.IsZero() {
		t.Errorf("startedAt %q is not a timestamp: %v", sub.StartedAt, err)
	}

	// The same plan update arrives again (a replayed session/load history, or
	// a second frame of the same terminal state): the id makes it a no-op.
	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: subagentPlan("completed")})
	tt.Frame()
	if record := app.Archived[app.archiveIndex("fake", chat.Info.SessionID)]; len(record.Subagents) != 1 {
		t.Errorf("a replayed plan update booked the run twice: %+v", record.Subagents)
	}

	// The child's usage is not a user turn, so the turn ledger stays empty.
	record = app.Archived[app.archiveIndex("fake", chat.Info.SessionID)]
	for _, turn := range record.UserTurns {
		if turn.Tokens != nil {
			t.Errorf("the child run leaked into the user turns: %+v", turn)
		}
	}

	// It reached sessions.json, and the usage panel books it under its model
	// without adding a turn.
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	var persisted *archive.SubagentTurn
	for i := range loaded.Sessions {
		if loaded.Sessions[i].AgentID != "fake" || loaded.Sessions[i].SessionID != chat.Info.SessionID {
			continue
		}
		if len(loaded.Sessions[i].Subagents) == 1 {
			persisted = &loaded.Sessions[i].Subagents[0]
		}
	}
	if persisted == nil || persisted.Model != "anthropic/claude-sonnet-4-5" || persisted.Tokens.Input != 1000 {
		t.Fatalf("persisted subagent = %+v", persisted)
	}
	rows := app.Usage.Aggregate(app.usageEntries(), true, "")
	var row *int
	for i := range rows {
		if rows[i].Label == "claude-sonnet-4-5" {
			row = &i
		}
	}
	if row == nil {
		t.Fatalf("rows = %+v, want a row for the child's model", rows)
	}
	if got := rows[*row].Tokens; got.Input != 1000 || got.Output != 500 || got.CachedRead != 2500 ||
		got.Turns != 0 || got.SubagentRuns != 1 {
		t.Errorf("row tokens = %+v, want the child's volume and no turn", got)
	}
}

// A running child has no final numbers yet, so nothing is booked until the
// terminal plan update arrives; a run the producer never gave an id cannot be
// deduplicated and is left out too.
func TestSubagentUsageSkipsRunningAndUnidentifiedRuns(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	running := subagentPlan("in_progress")
	running[0].Agent.Tokens, running[0].Agent.InputTokens = 0, 0
	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: running})
	tt.Frame()
	chat.agentStarts[planAgentKey(running[0])] = time.Now().Add(-3 * time.Second)

	finished := subagentPlan("completed")
	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: finished})
	tt.Frame()
	record := app.Archived[app.archiveIndex("fake", chat.Info.SessionID)]
	if len(record.Subagents) != 1 {
		t.Fatalf("subagents = %+v, want only the finished run", record.Subagents)
	}
	// No user turn was sent, so the start stamp is the fallback date.
	if at, err := time.Parse(time.RFC3339Nano, record.Subagents[0].StartedAt); err != nil || time.Since(at) > time.Minute {
		t.Errorf("startedAt = %q, want the local start stamp: %v", record.Subagents[0].StartedAt, err)
	}

	anonymous := subagentPlan("completed")
	anonymous[0].Agent.ID = ""
	anonymous[0].Content = "[subagent] another docs pass"
	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: anonymous})
	tt.Frame()
	if record := app.Archived[app.archiveIndex("fake", chat.Info.SessionID)]; len(record.Subagents) != 1 {
		t.Errorf("an unidentified run was booked: %+v", record.Subagents)
	}
}
