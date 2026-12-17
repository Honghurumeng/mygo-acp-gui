package ui

import (
	"strings"
	"testing"
	"time"
)

// TestTurnSummaryText checks the caption that closes a turn: the runtime, then
// the clock time it ended. A turn whose end time is unknown (an old archive
// record, or replay without a recorded send time) keeps the runtime alone
// instead of guessing a stamp.
func TestTurnSummaryText(t *testing.T) {
	now := time.Date(2026, 2, 13, 14, 40, 0, 0, time.Local)
	done := time.Date(2026, 2, 13, 14, 32, 27, 0, time.Local)

	label, tooltip := turnSummaryText(&Message{Elapsed: 83 * time.Second, DoneAt: done}, now)
	if want := "Took 1m 23s · 14:32"; label != want {
		t.Errorf("label = %q, want %q", label, want)
	}
	if want := "2026-02-13 14:31:04 – 2026-02-13 14:32:27"; !strings.Contains(tooltip, want) {
		t.Errorf("tooltip = %q, want the full range %q", tooltip, want)
	}

	label, tooltip = turnSummaryText(&Message{Elapsed: 83 * time.Second}, now)
	if label != "Took 1m 23s" {
		t.Errorf("label without a clock time = %q", label)
	}
	if tooltip != T("Runtime of this turn") {
		t.Errorf("tooltip without a clock time = %q", tooltip)
	}

	// Replayed history from another year keeps the date, like the jump list.
	old := time.Date(2025, 11, 12, 9, 41, 0, 0, time.Local)
	label, _ = turnSummaryText(&Message{Elapsed: 10 * time.Second, DoneAt: old}, now)
	if want := "Took 10s · " + old.Format(TS("2006年1月2日 15:04", "Jan 2, 2006 15:04")); label != want {
		t.Errorf("label for another year = %q, want %q", label, want)
	}

	// A reported output speed sits between the runtime and the clock time.
	label, tooltip = turnSummaryText(&Message{Elapsed: 83 * time.Second, DoneAt: done, TPS: 42.1}, now)
	if want := "Took 1m 23s · ⚡ 42.1 tok/s · 14:32"; label != want {
		t.Errorf("label with tps = %q, want %q", label, want)
	}
	if !strings.Contains(tooltip, "⚡ 42.1 tok/s") {
		t.Errorf("tooltip with tps = %q", tooltip)
	}
}
