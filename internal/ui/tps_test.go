package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/session"
)

func TestFormatTPS(t *testing.T) {
	if got := formatTPS(42.16); got != "⚡ 42.2 tok/s" {
		t.Errorf("formatTPS(42.16) = %q", got)
	}
	for _, value := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if got := formatTPS(value); got != "" {
			t.Errorf("formatTPS(%v) = %q, want empty", value, got)
		}
	}
}

func TestApplyPiStatusUpdatesLiveTurnAndIgnoresOtherKeys(t *testing.T) {
	app := &App{}
	chat := &Chat{
		Agent:     agent.LaunchSpec{ID: agent.PiID},
		Info:      session.Info{SessionID: "s1"},
		Streaming: true,
		turn:      &turnState{number: 1, startedAt: time.Now()},
	}

	app.applyPiStatus(chat, &session.Status{
		Key:  "tps",
		Text: `{"state":"running","tps":99.9,"tokens":1,"elapsedMs":1000}`,
	})
	if chat.turn.tps != 0 {
		t.Fatalf("foreign tps key was applied: %v", chat.turn.tps)
	}

	app.applyPiStatus(chat, &session.Status{
		Key:  agent.PiTPSStatusKey,
		Text: `{"state":"running","tps":38.2,"tokens":1200,"elapsedMs":3100}`,
	})
	if chat.turn.tps != 38.2 {
		t.Fatalf("live tps = %v, want 38.2", chat.turn.tps)
	}

	app.applyPiStatus(chat, &session.Status{Key: agent.PiTPSStatusKey, Text: "not json"})
	if chat.turn.tps != 38.2 {
		t.Errorf("malformed status changed tps to %v", chat.turn.tps)
	}
	app.applyPiStatus(chat, &session.Status{Key: agent.PiTPSStatusKey})
	if chat.turn.tps != 0 {
		t.Errorf("cleared status left tps = %v", chat.turn.tps)
	}
}

func TestSettledPiStatusStampsTookRowAndArchive(t *testing.T) {
	app := &App{Archived: []archive.Session{{
		AgentID:   agent.PiID,
		SessionID: "s1",
		UserTurns: []archive.UserTurn{{Number: 1, SentAt: "2026-01-01T00:00:00Z"}},
	}}}
	summary := &Message{ID: 1, Role: RoleTurn, Elapsed: 10 * time.Second, Done: true}
	chat := &Chat{
		Agent:     agent.LaunchSpec{ID: agent.PiID},
		Info:      session.Info{SessionID: "s1"},
		Streaming: false,
		turn:      &turnState{number: 1, summary: summary},
	}

	app.applyPiStatus(chat, &session.Status{
		Key:  agent.PiTPSStatusKey,
		Text: `{"state":"settled","tps":42.1,"tokens":2300,"elapsedMs":5400}`,
	})
	if summary.TPS != 42.1 || chat.turn.tps != 42.1 {
		t.Fatalf("settled tps = %v / %v, want 42.1", summary.TPS, chat.turn.tps)
	}
	if got := app.Archived[0].UserTurns[0].TPS; got != 42.1 {
		t.Errorf("archived tps = %v, want 42.1", got)
	}
	label, tooltip := turnSummaryText(summary, time.Now())
	if label != "Took 10s · ⚡ 42.1 tok/s" {
		t.Errorf("label = %q", label)
	}
	if tooltip != T("Runtime of this turn")+" · ⚡ 42.1 tok/s" {
		t.Errorf("tooltip = %q", tooltip)
	}
}

func TestTurnTimerShowsTokensPerSecond(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "fake", Name: "fake-agent"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	tt := mui.NewTester(app.View, 1060, 760)
	tt.Frame()

	chat.Streaming = true
	chat.turn = &turnState{startedAt: tt.Now().Add(-12 * time.Second), tps: 38.2}
	tt.Frame()
	if !tt.HasText("⚡ 38.2 tok/s") {
		t.Fatalf("timer does not show the token speed; texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("Working 12s"); !ok {
		t.Fatalf("base timer label is missing; texts: %q", tt.Texts())
	}

	chat.turn.tps = 0
	tt.Frame()
	if tt.HasText("tok/s") {
		t.Errorf("speed stayed after being cleared; texts: %q", tt.Texts())
	}
}

func TestReplayRestoresTokensPerSecond(t *testing.T) {
	app, chat, s := replayTestApp(t)
	app.Archived = []archive.Session{{
		AgentID:   "fake",
		SessionID: "s",
		UserTurns: []archive.UserTurn{{Number: 1, SentAt: "2026-01-01T00:00:00Z", DurationMs: 10_000, TPS: 38.2}},
	}}
	app.applyUpdate(chat, replayEvent(s, session.UpdateUserChunk, "prompt", "r1", time.Time{}))
	app.applyUpdate(chat, replayEvent(s, session.UpdateMessageChunk, "answer", "r2", time.Time{}))
	app.finishReplay(chat)

	var summary *Message
	for _, message := range chat.Messages {
		if message.Role == RoleTurn {
			summary = message
		}
	}
	if summary == nil || summary.TPS != 38.2 {
		t.Fatalf("replayed turn summary = %+v, want tps 38.2", summary)
	}
	if label, _ := turnSummaryText(summary, time.Now()); !strings.Contains(label, "⚡ 38.2 tok/s") {
		t.Errorf("replayed label = %q", label)
	}
}
