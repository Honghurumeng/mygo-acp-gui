package acp

import (
	"encoding/json"
	"testing"
)

func TestPromptResultTokens(t *testing.T) {
	tests := []struct {
		name  string
		usage string
		ok    bool
		want  PromptUsage
	}{
		{
			name:  "absent",
			usage: "",
			ok:    false,
		},
		{
			name:  "null",
			usage: "null",
			ok:    false,
		},
		{
			name:  "malformed",
			usage: `"not an object"`,
			ok:    false,
		},
		{
			name:  "zero",
			usage: `{"totalTokens":0,"inputTokens":0,"outputTokens":0}`,
			ok:    false,
		},
		{
			name:  "tokens",
			usage: `{"totalTokens":1300,"inputTokens":1200,"outputTokens":100,"thoughtTokens":40,"cachedReadTokens":900}`,
			ok:    true,
			want:  PromptUsage{TotalTokens: 1300, InputTokens: 1200, OutputTokens: 100, ThoughtTokens: 40, CachedReadTokens: 900},
		},
		{
			name:  "total only",
			usage: `{"totalTokens":42}`,
			ok:    true,
			want:  PromptUsage{TotalTokens: 42},
		},
		{
			name:  "cache only",
			usage: `{"cachedReadTokens":900}`,
			ok:    true,
			want:  PromptUsage{CachedReadTokens: 900},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := PromptResult{}
			if test.usage != "" {
				result.Usage = json.RawMessage(test.usage)
			}
			got, ok := result.Tokens()
			if ok != test.ok {
				t.Fatalf("ok = %t, want %t", ok, test.ok)
			}
			if got != test.want {
				t.Errorf("usage = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestSessionUsageAddsTurns(t *testing.T) {
	var total SessionUsage
	total.Add(PromptUsage{TotalTokens: 2200, InputTokens: 1200, OutputTokens: 100, ThoughtTokens: 40, CachedReadTokens: 900})
	total.Add(PromptUsage{TotalTokens: 2200, InputTokens: 1200, OutputTokens: 100, ThoughtTokens: 40, CachedReadTokens: 900})
	if total.TotalTokens != 4400 || total.InputTokens != 2400 || total.OutputTokens != 200 ||
		total.ThoughtTokens != 80 || total.CachedReadTokens != 1800 {
		t.Fatalf("total = %+v", total)
	}
	if got := total.PromptTokens(); got != 4200 {
		t.Fatalf("PromptTokens = %d, want 4200", got)
	}

	// A turn without totalTokens falls back to the sum of its parts.
	var parts SessionUsage
	parts.Add(PromptUsage{InputTokens: 10, OutputTokens: 5, CachedReadTokens: 3})
	if parts.TotalTokens != 18 {
		t.Fatalf("fallback total = %+v", parts)
	}
}

func TestUsageSessionTokens(t *testing.T) {
	tests := []struct {
		name  string
		meta  string
		ok    bool
		total int
	}{
		{name: "absent"},
		{name: "malformed", meta: `"nope"`},
		{name: "empty", meta: `{"piAcp":{"sessionTokens":{"totalTokens":0}}}`},
		{
			name:  "pi totals",
			meta:  `{"piAcp":{"sessionTokens":{"totalTokens":4400,"inputTokens":2400,"outputTokens":200,"cachedReadTokens":1800}}}`,
			ok:    true,
			total: 4400,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			usage := Usage{Meta: json.RawMessage(test.meta)}
			got, ok := usage.SessionTokens()
			if ok != test.ok {
				t.Fatalf("ok = %t, want %t", ok, test.ok)
			}
			if test.ok && (got == nil || got.TotalTokens != test.total || got.PromptTokens() != 4200) {
				t.Errorf("tokens = %+v", got)
			}
		})
	}
}
