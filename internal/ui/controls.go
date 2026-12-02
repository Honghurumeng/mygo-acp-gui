package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/reed/acp-gui/internal/acp"
)

func formatCount(n int) string {
	switch {
	case n >= 1_000_000:
		return trimFloat(float64(n)/1_000_000) + "M"
	case n >= 1_000:
		return trimFloat(float64(n)/1_000) + "k"
	default:
		return strconv.Itoa(n)
	}
}

func trimFloat(v float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 1, 64), "0"), ".")
}

// formatElapsed is the compact runtime of one turn. Sub-minute turns keep one
// decimal below ten seconds, longer turns use minutes and hours so the
// caption stays short even for an all-day task.
func formatElapsed(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	d = d.Round(100 * time.Millisecond)
	if d < 10*time.Second {
		return trimFloat(d.Seconds()) + "s"
	}
	total := int(d.Round(time.Second) / time.Second)
	switch {
	case total < 60:
		return strconv.Itoa(total) + "s"
	case total < 3600:
		return fmt.Sprintf("%dm %02ds", total/60, total%60)
	default:
		minutes := int(d.Round(time.Minute) / time.Minute)
		return fmt.Sprintf("%dh %02dm", minutes/60, minutes%60)
	}
}

// formatSessionUsage is the composer caption for the session's token volume,
// whether the agent reported it or the app summed prompt usage. Input and
// cache reads are separate counters: "in" is the uncached prompt tokens and
// "cache read" the part served from cache, so the two do not double count.
// Their sum (plus cache writes) is what pi's /session calls Input.
func formatSessionUsage(usage *acp.SessionUsage) string {
	if usage == nil {
		return ""
	}
	if usage.InputTokens == 0 && usage.CachedReadTokens == 0 && usage.CachedWriteTokens == 0 && usage.OutputTokens == 0 {
		if usage.TotalTokens > 0 {
			return Tf("session %s tokens", formatCount(usage.TotalTokens))
		}
		return ""
	}
	parts := []string{Tf("session %s in", formatCount(usage.InputTokens))}
	if usage.CachedReadTokens > 0 {
		parts = append(parts, Tf("%s cache read", formatCount(usage.CachedReadTokens)))
	}
	if usage.CachedWriteTokens > 0 {
		parts = append(parts, Tf("%s cache write", formatCount(usage.CachedWriteTokens)))
	}
	parts = append(parts, Tf("%s out", formatCount(usage.OutputTokens)))
	if usage.ThoughtTokens > 0 {
		parts = append(parts, Tf("%s thought", formatCount(usage.ThoughtTokens)))
	}
	return strings.Join(parts, " · ")
}

// sessionUsageTooltip shows the full session total. pi reports it from the
// agent's own session stats; other agents only have the app's local sum, so
// the tooltip does not claim a source.
func sessionUsageTooltip(usage *acp.SessionUsage) string {
	if usage == nil || usage.TotalTokens <= 0 {
		return ""
	}
	return Tf("Session total %s tokens", formatCount(usage.TotalTokens))
}

func formatMoney(cost *acp.Cost) string {
	if cost == nil {
		return ""
	}
	return fmt.Sprintf("%.4f %s", cost.Amount, cost.Currency)
}
