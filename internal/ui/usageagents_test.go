package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/usage"
)

func assertUsageAgentRow(t *testing.T, tt *mui.Tester, id string, tokens usage.Tokens, cost string) {
	t.Helper()
	name := usageAgentName(id)
	label := Tf("Usage agent: %s", name)
	row, ok := tt.AccessByRole(mui.RoleGroup, label)
	if !ok || row.Description != usageSummaryLabel(tokens) {
		t.Fatalf("agent %q = %+v, want summary %q", id, row, usageSummaryLabel(tokens))
	}
	texts := tt.Texts()
	index := slices.Index(texts, label)
	want := []string{label, name, formatCount(tokens.Total()), formatCount(tokens.Input), formatCount(tokens.Output), cost}
	if index < 0 || len(texts)-index < len(want) || !slices.Equal(texts[index:index+len(want)], want) {
		t.Fatalf("agent %q does not show its own token/input/output/cost columns; want %q, texts: %q", id, want, texts)
	}
}

func TestUsageAgentUsageIncludesModelsOutsideTopTen(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	var turns []usageTurn
	for i := 1; i <= 12; i++ {
		id := agent.PiID
		if i == 1 {
			id = agent.CodexID // This agent's only model is below the top ten.
		}
		turns = append(turns, usageTurn{agent: id, model: fmt.Sprintf("provider/model-%02d", i), input: i * 1_000_000})
	}
	app.Usage.SetPrice(usage.Price{Model: "provider/model-01", Input: 1})
	seedUsageTurns(t, app, turns...)
	usageOpened(t, app, tt)
	if tt.HasText("Usage model: model-01") || !tt.HasText("Showing top 10 of 12 models.") {
		t.Fatal("model list did not retain the top-ten limit")
	}
	assertUsageAgentRow(t, tt, agent.PiID, usage.Tokens{Turns: 11, Input: 77_000_000}, "—")
	assertUsageAgentRow(t, tt, agent.CodexID, usage.Tokens{Turns: 1, Input: 1_000_000}, "1.00 USD")

	texts := tt.Texts()
	lastModel := slices.Index(texts, "Usage model: model-03")
	agents := slices.Index(texts, "Agent usage")
	pi := slices.Index(texts, "Usage agent: pi")
	codex := slices.Index(texts, "Usage agent: Codex")
	if lastModel < 0 || agents <= lastModel || pi <= agents || codex <= pi {
		t.Fatalf("agent usage is not below the model list, largest first; texts: %q", texts)
	}
	first, ok := tt.Find("Usage model: model-12")
	if !ok {
		t.Fatal("first model row is missing")
	}
	tt.Scroll(first.X+30, first.Y+first.H/2, 0, 10000)
	tt.Frame()
	for _, name := range []string{"pi", "Codex"} {
		row, ok := tt.AccessByRole(mui.RoleGroup, "Usage agent: "+name)
		if !ok || row.Offscreen || row.Bounds.W <= 0 || row.Bounds.H <= 0 || row.Bounds.Y+row.Bounds.H > 760 {
			t.Fatalf("agent %q is unreachable after scrolling: %+v", name, row)
		}
	}
	writeUsagePreview(t, tt, "top-ten-agents")
}

func TestUsageAgentUsageTracksDayAndMonth(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	now := time.Now()
	otherDay := 1
	if otherDay == now.Day() {
		otherDay = 2
	}
	other := time.Date(now.Year(), now.Month(), otherDay, 12, 0, 0, 0, now.Location())
	otherMonth := time.January
	if otherMonth == now.Month() {
		otherMonth = time.February
	}
	older := time.Date(now.Year(), otherMonth, 1, 12, 0, 0, 0, now.Location())
	app.Usage.SetGroup(-1, usage.Group{Name: "Family", Models: []string{"shared", "child"}})
	app.Usage.SetPrice(usage.Price{Model: "Family", Input: 2, Output: 4, CachedRead: 1})
	app.Usage.SetPrice(usage.Price{Model: "provider/shared", Input: 3})
	seedUsageTurns(t, app,
		usageTurn{agent: agent.PiID, session: "pi-today", at: now, model: "provider/shared", input: 1_000_000, output: 100_000, cachedRead: 100_000},
		usageTurn{agent: agent.CodexID, session: "codex-today", at: now, model: "provider/shared", input: 2_000_000},
		usageTurn{agent: agent.CodexID, session: "codex-other-day", at: other, model: "provider/child", input: 1_000_000},
		usageTurn{agent: agent.PiID, session: "pi-other-month", at: older, model: "provider/child", input: 1_000_000},
		usageTurn{agent: agent.AgyID, session: "previous-year", at: now.AddDate(-1, 0, 0), model: "provider/shared", input: 100_000_000},
	)
	parent := &app.Archived[app.archiveIndex(agent.PiID, "pi-today")]
	parent.Show = false // Hidden sessions still contribute their spent tokens.
	parent.Subagents = []archive.SubagentTurn{{ID: "child", ParentTurn: 1, Status: "completed", StartedAt: now.Format(time.RFC3339Nano), Model: "provider/child",
		Tokens: &archive.Tokens{Total: 600_000, Input: 500_000, Output: 100_000}}}
	app.ArchivedOneOffs = []archive.OneOff{{ID: "one-off", Kind: "thought_summary", AgentID: agent.PiID, StartedAt: now.Format(time.RFC3339Nano), Model: "provider/child",
		Tokens: &archive.Tokens{Total: 600_000, Input: 500_000, Output: 100_000}}}
	app.saveArchive()
	usageOpened(t, app, tt)
	piTokens := usage.Tokens{Turns: 1, SubagentRuns: 1, OneOffRuns: 1, Input: 2_000_000, Output: 300_000, CachedRead: 100_000}
	assertUsageAgentRow(t, tt, agent.PiID, piTokens, "5.80 USD")
	assertUsageAgentRow(t, tt, agent.CodexID, usage.Tokens{Turns: 1, Input: 2_000_000}, "6.00 USD")
	if tt.HasText("Usage agent: Antigravity") {
		t.Fatal("previous-year usage leaked into the selected day")
	}

	usageHoverPoint(t, app, tt, usage.DayKey(other))
	assertUsageAgentRow(t, tt, agent.CodexID, usage.Tokens{Turns: 1, Input: 1_000_000}, "2.00 USD")
	if tt.HasText("Usage agent: pi") {
		t.Fatal("hover retained the previous day's agent")
	}
	tt.Move(5, 5)
	tt.Frame()
	assertUsageAgentRow(t, tt, agent.CodexID, usage.Tokens{Turns: 1, Input: 1_000_000}, "2.00 USD")

	if err := tt.Click("This year"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	usageHoverPoint(t, app, tt, now.Format("2006-01"))
	assertUsageAgentRow(t, tt, agent.PiID, piTokens, "5.80 USD")
	assertUsageAgentRow(t, tt, agent.CodexID, usage.Tokens{Turns: 2, Input: 3_000_000}, "8.00 USD")
	usageHoverPoint(t, app, tt, older.Format("2006-01"))
	assertUsageAgentRow(t, tt, agent.PiID, usage.Tokens{Turns: 1, Input: 1_000_000}, "2.00 USD")
	if tt.HasText("Usage agent: Codex") {
		t.Fatal("monthly hover retained an agent from the previous month")
	}

	emptyMonth := 1
	for time.Month(emptyMonth) == now.Month() || time.Month(emptyMonth) == otherMonth {
		emptyMonth++
	}
	usageHoverPoint(t, app, tt, fmt.Sprintf("%04d-%02d", now.Year(), emptyMonth))
	if !tt.HasText("No agent usage recorded for this month.") || tt.HasText("Usage agent: pi") {
		t.Fatal("empty month did not clear the agent list")
	}
}

func TestUsageAgentUsageDirectAPIsDoNotCountAsPi(t *testing.T) {
	app, tt := newOneOffSettingsApp(t)
	seedUsageTurns(t, app, usageTurn{agent: agent.PiID, model: "pi/model", input: 100, output: 10})
	stamp := time.Now().Format(time.RFC3339Nano)
	app.ArchivedOneOffs = []archive.OneOff{
		{ID: "legacy-pi", AgentID: agent.PiID, Model: "old/model", StartedAt: stamp,
			Tokens: &archive.Tokens{Total: 22, Input: 20, Output: 2}},
		{ID: "native-openai", AgentID: oneOffUsageAgentID, Model: "openai/vendor/model", StartedAt: stamp,
			Tokens: &archive.Tokens{Total: 44, Input: 40, Output: 4}},
		{ID: "native-anthropic", AgentID: oneOffUsageAgentID, Model: "anthropic/model", StartedAt: stamp,
			Tokens: &archive.Tokens{Total: 55, Input: 50, Output: 5}},
	}
	app.saveArchive()
	usageOpened(t, app, tt)
	assertUsageAgentRow(t, tt, agent.PiID, usage.Tokens{Turns: 1, OneOffRuns: 1, Input: 120, Output: 12}, "—")
	assertUsageAgentRow(t, tt, oneOffUsageAgentID, usage.Tokens{OneOffRuns: 2, Input: 90, Output: 9}, "—")
}

func TestUsageAgentUsageLocalizedNamesAndEmptyStates(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app := New(Options{Version: "test", DataDir: t.TempDir(), Workspace: t.TempDir(),
				Agents: []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}}})
			app.Language = language
			app.applyLanguage()
			t.Cleanup(func() { app.Shutdown(); app.Flush(); i18n.Set(i18n.English) })
			for id, want := range map[string]string{
				" pi ": "pi", agent.CommandCodeID: "Command Code", agent.CodexID: "Codex",
				agent.OpenCodeID: "OpenCode", agent.AgyID: "Antigravity", " custom ": "custom", " ": T("Unknown"),
				oneOffUsageAgentID: T("One-off tasks"),
			} {
				if got := usageAgentName(id); got != want {
					t.Errorf("usageAgentName(%q) = %q, want %q", id, got, want)
				}
			}
			tt := mui.NewTester(app.View, 1060, 760)
			app.openUsage()
			tt.Frame()
			group, ok := tt.AccessByRole(mui.RoleGroup, T("Agent usage"))
			if !ok || group.Description != T("Includes turns, subagents and one-off calls attributed to each agent.") {
				t.Fatalf("agent usage group is missing its localized label/description: %+v", group)
			}
			if !tt.HasText(T("No agent usage recorded for this day.")) {
				t.Fatal("empty day has no localized agent usage explanation")
			}
			if language == i18n.Chinese && tt.HasText("Agent usage") {
				t.Fatal("agent section kept the English heading")
			}
			if err := tt.Click(T("This year")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(T("No agent usage recorded for this month.")) {
				t.Fatal("empty month has no localized agent usage explanation")
			}
			for _, info := range tt.AccessAll() {
				if info.Role == mui.RoleGroup && strings.HasPrefix(info.Name, strings.TrimSuffix(T("Usage agent: %s"), "%s")) {
					t.Fatalf("empty period has an agent usage row: %+v", info)
				}
			}
		})
	}
}
