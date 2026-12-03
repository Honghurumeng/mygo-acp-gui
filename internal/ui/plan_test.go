package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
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
				Agent: &session.PlanAgent{
					ID: "gui-1", Description: "find auth", Task: "Inspect the auth flow.",
					Result: "found 3 files", DurationMS: 2300,
				},
			},
			{
				Content: "[Plan] write fix (failed)", Status: "completed", Priority: "medium",
				Section: session.PlanSectionAgents,
				Agent:   &session.PlanAgent{ID: "gui-2", Description: "write fix", Error: "boom", DurationMS: 1200},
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
		"Completed",
		"Failed",
		"2.3s",
		"1.2s",
	} {
		if !tt.HasText(want) {
			t.Errorf("missing %q; texts: %q", want, tt.Texts())
		}
	}
	// The row keeps the status only; the result and error live in the dialog.
	for _, hidden := range []string{"Result: found 3 files", "Error: boom", "found 3 files", "Inspect the auth flow."} {
		if tt.HasText(hidden) {
			t.Errorf("agent row leaked %q; texts: %q", hidden, tt.Texts())
		}
	}

	if err := tt.Click("Open the task and result for [Explore] find auth"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		"Task sent to the subagent",
		"Inspect the auth flow.",
		"Result returned by the subagent",
		"found 3 files",
	} {
		if !tt.HasText(want) {
			t.Errorf("detail dialog missing %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.Click("Open the task and result for [Plan] write fix"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"Result returned by the subagent", "Error", "boom"} {
		if !tt.HasText(want) {
			t.Errorf("failed detail dialog missing %q; texts: %q", want, tt.Texts())
		}
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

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

func TestAgentDetailDialogFollowsPlanUpdates(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdatePlan,
		Plan: []session.PlanEntry{{
			Content: "[subagent] audit docs", Status: "in_progress", Priority: "medium",
			Section: session.PlanSectionAgents,
			Agent:   &session.PlanAgent{ID: "gui-audit", Description: "audit docs", Task: "Audit the docs."},
		}},
	})
	tt.Frame()
	if err := tt.Click("Open the task and result for audit docs"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("The subagent is still running.") {
		t.Fatalf("running dialog has no pending result; texts: %q", tt.Texts())
	}

	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdatePlan,
		Plan: []session.PlanEntry{{
			Content: "[subagent] audit docs", Status: "completed", Priority: "medium",
			Section: session.PlanSectionAgents,
			Agent: &session.PlanAgent{
				ID: "gui-audit", Description: "audit docs", Task: "Audit the docs.",
				Result: "All links resolve.", DurationMS: 22000,
			},
		}},
	})
	tt.Frame()
	if !tt.HasText("All links resolve.") {
		t.Errorf("dialog did not follow the plan update; texts: %q", tt.Texts())
	}
	if tt.HasText("The subagent is still running.") {
		t.Errorf("completed dialog still shows the running placeholder; texts: %q", tt.Texts())
	}
	if !tt.HasText("22s") {
		t.Errorf("completed dialog lost the runtime; texts: %q", tt.Texts())
	}
}

func TestPlanAgentStateKeepsCancellationDistinctFromFailure(t *testing.T) {
	cases := []struct {
		name   string
		entry  session.PlanEntry
		state  string
		title  string
		status string
	}{
		{
			name: "failed suffix",
			entry: session.PlanEntry{
				Content: "[subagent] audit (failed)", Status: "completed",
				Agent: &session.PlanAgent{Error: "boom"},
			},
			state: "failed", title: "audit", status: T("Failed"),
		},
		{
			name: "aborted suffix wins over the error preview",
			entry: session.PlanEntry{
				Content: "[subagent] audit (aborted)", Status: "completed",
				Agent: &session.PlanAgent{Error: "The subagent was cancelled."},
			},
			state: "aborted", title: "audit", status: T("Cancelled"),
		},
		{
			name: "stopped suffix",
			entry: session.PlanEntry{
				Content: "[subagent] audit (stopped)", Status: "completed",
				Agent: &session.PlanAgent{Error: "stopped"},
			},
			state: "stopped", title: "audit", status: T("Stopped"),
		},
		{
			name:  "running",
			entry: session.PlanEntry{Content: "[subagent] audit", Status: "in_progress"},
			state: "in_progress", title: "audit", status: T("Running"),
		},
		{
			// pi-subagents' own types say which kind of worker ran, so the row
			// keeps them; only the generic delegate tag is dropped.
			name:  "typed worker keeps its type",
			entry: session.PlanEntry{Content: "[Explore] find auth", Status: "completed"},
			state: "completed", title: "[Explore] find auth", status: T("Completed"),
		},
		{
			name:  "title without a type tag",
			entry: session.PlanEntry{Content: "audit docs", Status: "completed"},
			state: "completed", title: "audit docs", status: T("Completed"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := planAgentState(tc.entry); got != tc.state {
				t.Errorf("state = %q, want %q", got, tc.state)
			}
			if got := planAgentTitle(tc.entry); got != tc.title {
				t.Errorf("title = %q, want %q", got, tc.title)
			}
			if got := planAgentStatusLabel(tc.entry); got != tc.status {
				t.Errorf("status = %q, want %q", got, tc.status)
			}
		})
	}
}

func TestAgentSectionIsANarrowTrayAboveTheComposer(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdatePlan,
		Plan: []session.PlanEntry{{
			Content: "[subagent] audit docs", Status: "in_progress", Priority: "medium",
			Section: session.PlanSectionAgents,
			Agent:   &session.PlanAgent{ID: "gui-audit", Description: "audit docs", Task: "Audit the docs."},
		}},
	})
	tt.Frame()

	tray, ok := tt.AccessByRole(mui.RoleGroup, T("Subagent list"))
	if !ok {
		t.Fatalf("agent tray has no accessible group; texts: %q", tt.Texts())
	}
	input, ok := tt.AccessByRole(mui.RoleTextField, T("Message"))
	if !ok {
		t.Fatalf("composer input not found; texts: %q", tt.Texts())
	}
	if tray.Bounds.W <= 0 || tray.Bounds.H <= 0 {
		t.Fatalf("agent tray has no visible bounds: %+v", tray.Bounds)
	}
	if tray.Bounds.W >= input.Bounds.W {
		t.Errorf("agent tray width %v, want narrower than the input %v", tray.Bounds.W, input.Bounds.W)
	}
	if tray.Bounds.Y+tray.Bounds.H > input.Bounds.Y {
		t.Errorf("agent tray %+v overlaps the input %+v; it should sit above it", tray.Bounds, input.Bounds)
	}
	trayCenter := tray.Bounds.X + tray.Bounds.W/2
	inputCenter := input.Bounds.X + input.Bounds.W/2
	if math.Abs(float64(trayCenter-inputCenter)) > 2 {
		t.Errorf("agent tray center %v, input center %v: want the tray centered on the input", trayCenter, inputCenter)
	}
}

// agentPlan builds n finished workers for the Agents tray.
func agentPlan(n int) []session.PlanEntry {
	entries := make([]session.PlanEntry, 0, n)
	for i := 0; i < n; i++ {
		title := fmt.Sprintf("worker %02d", i)
		entries = append(entries, session.PlanEntry{
			Content: "[subagent] " + title, Status: "completed", Priority: "medium",
			Section: session.PlanSectionAgents,
			Agent:   &session.PlanAgent{ID: fmt.Sprintf("gui-%02d", i), Description: title, DurationMS: 1200},
		})
	}
	return entries
}

// A long fleet scrolls inside a capped tray. The tray hangs off the composer
// with Shrink(0), so an uncapped list grows until the conversation is squeezed
// out of the window and the last rows cannot be reached.
func TestAgentsTrayCapsItsHeightAndScrolls(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: agentPlan(2)})
	tt.Frame()
	if chat.agentsScroll.MaxY > 0 {
		t.Errorf("two workers overflow the tray: %+v", chat.agentsScroll)
	}

	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan, Plan: agentPlan(24)})
	tt.Frame()
	if chat.agentsScroll.MaxY <= 0 {
		t.Fatalf("24 workers do not overflow the tray: %+v", chat.agentsScroll)
	}

	tray, ok := tt.AccessByRole(mui.RoleGroup, T("Subagent list"))
	if !ok {
		t.Fatalf("agent tray has no accessible group; texts: %q", tt.Texts())
	}
	// The cap allows for the tray's padding and the Agents header above the
	// rows, so compare against the cap plus that chrome rather than the cap.
	chrome := float32(48)
	if limit := agentListMaxHeight(760) + chrome; tray.Bounds.H > limit {
		t.Errorf("tray height %v, want at most %v", tray.Bounds.H, limit)
	}

	first, ok := tt.Find("worker 00")
	if !ok {
		t.Fatalf("first worker row missing; texts: %q", tt.Texts())
	}
	tt.Scroll(first.X+40, first.Y+2, 0, 4000)
	tt.Frame()
	scrolled, ok := tt.Find("worker 00")
	if !ok {
		t.Fatalf("first worker row disappeared after scrolling; texts: %q", tt.Texts())
	}
	if scrolled.Y >= first.Y {
		t.Errorf("wheel over the tray did not scroll the rows: before %+v after %+v", first, scrolled)
	}
	if chat.agentsScroll.Y < chat.agentsScroll.MaxY-1 {
		t.Errorf("list scrolled to %v, want the end %v", chat.agentsScroll.Y, chat.agentsScroll.MaxY)
	}
	last, ok := tt.Find("worker 23")
	if !ok {
		t.Fatalf("last worker row missing; texts: %q", tt.Texts())
	}
	if last.Y < 0 || last.Y+last.H > 760 {
		t.Errorf("last worker row %+v is outside the window after scrolling", last)
	}
}

// The tray's height budget shrinks with the window and never collapses to a
// single row or grows past the cap.
func TestAgentListMaxHeight(t *testing.T) {
	for _, tc := range []struct {
		window, want float32
	}{
		{window: 300, want: 84},
		{window: 1000, want: agentListHeightCap},
		{window: 4000, want: agentListHeightCap},
	} {
		if got := agentListMaxHeight(tc.window); got != tc.want {
			t.Errorf("agentListMaxHeight(%v) = %v, want %v", tc.window, got, tc.want)
		}
	}
	if got := agentListMaxHeight(200); got < 72 {
		t.Errorf("agentListMaxHeight(200) = %v, want at least two rows", got)
	}
}

// The Agents row shows the child's own provider, model and reasoning effort
// beside its status, so a fleet of workers on different models is readable
// without opening each card.
func TestAgentRowShowsProviderModelAndThinking(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdatePlan,
		Plan: []session.PlanEntry{{
			Content: "[subagent] audit docs", Status: "completed", Priority: "medium",
			Section: session.PlanSectionAgents,
			Agent: &session.PlanAgent{
				ID: "gui-audit", Description: "audit docs", DurationMS: 22000,
				Provider: "anthropic", Model: "claude-sonnet-4-5", Thinking: "high",
			},
		}},
	})
	tt.Frame()
	for _, want := range []string{"22s", T("Thinking") + " high", "anthropic/claude-sonnet-4-5"} {
		if !tt.HasText(want) {
			t.Errorf("row is missing %q; texts: %q", want, tt.Texts())
		}
	}
}

// A running row counts up on its own clock: the plan update carries no start
// time, so the tray stamps it when the worker starts and repaints itself until
// the producer reports the final duration.
func TestAgentRowCountsUpWhileRunning(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)

	running := session.PlanEntry{
		Content: "[subagent] audit docs", Status: "in_progress", Priority: "medium",
		Section: session.PlanSectionAgents,
		Agent: &session.PlanAgent{
			ID: "gui-audit", Description: "audit docs",
			Provider: "anthropic", Model: "claude-sonnet-4-5", Thinking: "high",
		},
	}
	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan,
		Plan: []session.PlanEntry{running}})
	tt.Frame()

	key := planAgentKey(running)
	if started := chat.agentStarts[key]; started.IsZero() {
		t.Fatalf("running row was never stamped: %+v", chat.agentStarts)
	}
	// Rewrite the stamp on the tester's clock so the label is deterministic,
	// then advance time without any plan update: the row alone asked for the
	// frame that moves it.
	chat.agentStarts[key] = tt.Now().Add(-3 * time.Second)
	tt.Frame()
	if !tt.HasText("3s") {
		t.Fatalf("live runtime is missing; texts: %q", tt.Texts())
	}
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("4s") {
		t.Errorf("live runtime did not count up; texts: %q", tt.Texts())
	}

	done := running
	done.Status = "completed"
	done.Agent = &session.PlanAgent{
		ID: "gui-audit", Description: "audit docs", DurationMS: 9000,
		Provider: "anthropic", Model: "claude-sonnet-4-5", Thinking: "high",
	}
	app.applyUpdate(chat, session.Event{Session: chat.Session, Kind: session.UpdatePlan,
		Plan: []session.PlanEntry{done}})
	tt.Frame()
	if !tt.HasText("9s") || tt.HasText("10s") {
		t.Errorf("final duration did not replace the clock; texts: %q", tt.Texts())
	}
	if len(chat.agentStarts) != 0 {
		t.Errorf("finished worker kept its clock: %+v", chat.agentStarts)
	}
}

// trackAgentStarts stamps only rows that are running, keeps the first stamp
// across plan updates, and forgets rows that finished or left the fleet.
func TestTrackAgentStarts(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	chat := &Chat{Plan: []session.PlanEntry{
		{Content: "queued", Status: "pending", Section: session.PlanSectionAgents,
			Agent: &session.PlanAgent{ID: "queued"}},
		{Content: "running", Status: "in_progress", Section: session.PlanSectionAgents,
			Agent: &session.PlanAgent{ID: "running"}},
	}}
	trackAgentStarts(chat, now)
	if _, ok := chat.agentStarts["queued"]; ok {
		t.Errorf("queued worker was stamped: %+v", chat.agentStarts)
	}
	if started := chat.agentStarts["running"]; !started.Equal(now) {
		t.Fatalf("running worker stamp = %v, want %v", started, now)
	}

	// A later update keeps the original start, so the clock does not restart.
	trackAgentStarts(chat, now.Add(5*time.Second))
	if started := chat.agentStarts["running"]; !started.Equal(now) {
		t.Errorf("stamp restarted at %v, want %v", started, now)
	}

	chat.Plan = []session.PlanEntry{{Content: "running (failed)", Status: "completed",
		Section: session.PlanSectionAgents, Agent: &session.PlanAgent{ID: "running", Error: "boom"}}}
	trackAgentStarts(chat, now.Add(10*time.Second))
	if len(chat.agentStarts) != 0 {
		t.Errorf("finished worker kept its clock: %+v", chat.agentStarts)
	}
}

func TestPlanAgentModelLabel(t *testing.T) {
	for _, tc := range []struct{ provider, model, want string }{
		{"anthropic", "claude-sonnet-4-5", "anthropic/claude-sonnet-4-5"},
		{"anthropic", "anthropic/claude-sonnet-4-5", "anthropic/claude-sonnet-4-5"},
		{"", "gpt-5", "gpt-5"},
		{"openai", "", "openai"},
		{"", "", ""},
	} {
		got := planAgentModelLabel(session.PlanAgent{Provider: tc.provider, Model: tc.model})
		if got != tc.want {
			t.Errorf("planAgentModelLabel(%q, %q) = %q, want %q", tc.provider, tc.model, got, tc.want)
		}
	}
}

// The meta tail keeps its order under a narrow tray: the runtime and the
// effort stay, the model is the segment that gets truncated last.
func TestPlanAgentMetaOrder(t *testing.T) {
	entry := session.PlanEntry{
		Content: "[subagent] audit", Status: "in_progress",
		Agent: &session.PlanAgent{ID: "a", Provider: "anthropic", Model: "claude-sonnet-4-5", Thinking: "high"},
	}
	want := "3s · " + T("Thinking") + " high · anthropic/claude-sonnet-4-5"
	if got := planAgentMeta(3*time.Second, entry); got != want {
		t.Errorf("meta = %q, want %q", got, want)
	}
	if got := planAgentMeta(0, session.PlanEntry{Status: "pending"}); got != "" {
		t.Errorf("meta for a queued worker = %q, want empty", got)
	}
}
