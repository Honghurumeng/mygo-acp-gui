package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/acp"
)

func TestFormatElapsed(t *testing.T) {
	cases := []struct {
		elapsed time.Duration
		want    string
	}{
		{0, ""},
		{-time.Second, ""},
		{500 * time.Millisecond, "0.5s"},
		{3240 * time.Millisecond, "3.2s"},
		{9960 * time.Millisecond, "10s"},
		{12 * time.Second, "12s"},
		{59600 * time.Millisecond, "1m 00s"},
		{83 * time.Second, "1m 23s"},
		{time.Hour + 2*time.Minute + 5*time.Second, "1h 02m"},
	}
	for _, tc := range cases {
		if got := formatElapsed(tc.elapsed); got != tc.want {
			t.Errorf("%v: format = %q, want %q", tc.elapsed, got, tc.want)
		}
	}
}

// The detail panel always lists its counters in one order, and leaves out the
// ones the agent never reported instead of printing zeros.
func TestUsageDetailRows(t *testing.T) {
	chat := &Chat{
		Tokens: &acp.SessionUsage{
			TotalTokens: 4400, InputTokens: 2400, CachedReadTokens: 1800,
			CachedWriteTokens: 20, OutputTokens: 200, ThoughtTokens: 40,
		},
		Usage: &acp.Usage{Used: 1200, Size: 10000, Cost: &acp.Cost{Amount: 0.0012, Currency: "USD"}},
	}
	want := [][2]string{
		{"Input", "2.4k"},
		{"Cache write", "20"},
		{"Cache read", "1.8k"},
		{"Output", "200"},
		{"Thought", "40"},
		{"Session total", "4.4k"},
		{"Context", "1.2k / 10k (12%)"},
		{"Spend", "0.0012 USD"},
	}
	if got := usageDetailRows(chat); !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}

	// A bare total from the agent still fills the chip and the total row;
	// the missing counters leave no rows of zeros.
	chat = &Chat{Tokens: &acp.SessionUsage{TotalTokens: 8000}}
	want = [][2]string{{"Session total", "8k"}}
	if got := usageDetailRows(chat); !slices.Equal(got, want) {
		t.Errorf("total-only rows = %v, want %v", got, want)
	}

	// Context without a window size keeps the used count alone.
	chat = &Chat{Usage: &acp.Usage{Used: 900}}
	want = [][2]string{{"Context", "900"}}
	if got := usageDetailRows(chat); !slices.Equal(got, want) {
		t.Errorf("window-less rows = %v, want %v", got, want)
	}
}
