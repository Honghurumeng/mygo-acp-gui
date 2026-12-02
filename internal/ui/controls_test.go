package ui

import (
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

func TestFormatSessionUsage(t *testing.T) {
	cases := []struct {
		name  string
		usage *acp.SessionUsage
		want  string
	}{
		{"nil", nil, ""},
		{"total only", &acp.SessionUsage{TotalTokens: 42}, "session 42 tokens"},
		{"input and output", &acp.SessionUsage{InputTokens: 1200, OutputTokens: 100}, "session 1.2k in · 100 out"},
		{
			"cache read separate",
			&acp.SessionUsage{InputTokens: 1200, CachedReadTokens: 900, OutputTokens: 100},
			"session 1.2k in · 900 cache read · 100 out",
		},
		{
			"cache write and thought",
			&acp.SessionUsage{InputTokens: 1200, CachedReadTokens: 900, CachedWriteTokens: 20, OutputTokens: 100, ThoughtTokens: 40},
			"session 1.2k in · 900 cache read · 20 cache write · 100 out · 40 thought",
		},
		{
			"cache only",
			&acp.SessionUsage{CachedReadTokens: 900},
			"session 0 in · 900 cache read · 0 out",
		},
	}
	for _, tc := range cases {
		if got := formatSessionUsage(tc.usage); got != tc.want {
			t.Errorf("%s: format = %q, want %q", tc.name, got, tc.want)
		}
	}
}
