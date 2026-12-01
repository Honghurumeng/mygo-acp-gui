package ui

import (
	"testing"

	"github.com/reed/acp-gui/internal/session"
)

func TestPlanPanelSplitsAgents(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdatePlan,
		Plan: []session.PlanEntry{
			{Content: "Inspect the request", Status: "in_progress", Priority: "high", Section: session.PlanSectionPlan},
			{
				Content: "[Explore] find auth", Status: "completed", Priority: "medium",
				Section: session.PlanSectionAgents,
				Agent:   &session.PlanAgent{Result: "found 3 files", DurationMS: 2300},
			},
			{
				Content: "[Plan] write fix (failed)", Status: "completed", Priority: "medium",
				Section: session.PlanSectionAgents,
				Agent:   &session.PlanAgent{Error: "boom", DurationMS: 1200},
			},
		},
	})
	tt.Frame()

	if !chat.PlanOpen || !chat.AgentsOpen {
		t.Fatalf("plan=%v agents=%v, want both sections open", chat.PlanOpen, chat.AgentsOpen)
	}
	for _, want := range []string{
		"Inspect the request",
		"Agents",
		"Result: found 3 files",
		"Error: boom",
		"2.3s",
		"1.2s",
	} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}

	// A plan without agents closes the agents section and leaves the plan.
	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdatePlan,
		Plan: []session.PlanEntry{
			{Content: "Only the plan", Status: "pending", Priority: "low", Section: session.PlanSectionPlan},
		},
	})
	tt.Frame()
	if chat.AgentsOpen {
		t.Error("agents section stayed open after the fleet disappeared")
	}
	if tt.HasText("Error: boom") || tt.HasText("Result: found 3 files") {
		t.Errorf("stale agent preview still rendered; texts: %q", tt.Texts())
	}
	if !tt.HasText("Only the plan") {
		t.Errorf("plan entry missing; texts: %q", tt.Texts())
	}
}
