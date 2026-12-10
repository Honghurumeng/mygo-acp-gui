package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/usage"
)

const (
	usageFileName  = "usage.json"
	usageTopModels = 10
)

// loadUsage opens only the panel's settings. The archive remains the only
// ledger, so a corrupt usage.json cannot lose or duplicate token counts.
func (a *App) loadUsage(dataDir string) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir != "" {
		a.usageStore = usage.Open(filepath.Join(dataDir, usageFileName))
	}
	file, err := a.usageStore.Load()
	if err != nil {
		a.SettingsWarning = strings.TrimSpace(strings.Join([]string{a.SettingsWarning, err.Error()}, "\n"))
	}
	a.Usage = file
	a.UsageTab = usageTabGroups
	a.UsageChartIndex = -1
	a.resetUsageGroupDraft()
}

// invalidateUsage is also called before archive/settings writes: edits must
// update the chart even in memory-only runs or when persistence fails.
func (a *App) invalidateUsage() {
	a.usageSeriesKey = ""
	a.usageModelsCache = nil
}

func (a *App) saveUsage() {
	a.invalidateUsage()
	if a.usageStore == nil {
		return
	}
	if err := a.usageStore.Save(a.Usage); err != nil {
		a.UsageNotice = err.Error()
		return
	}
	if strings.HasPrefix(a.UsageNotice, "usage:") {
		a.UsageNotice = ""
	}
}

// usageEntries reads one row per archived user turn, finished child run and
// one-off call. Child and one-off tokens count under their own models, but
// never increase the number of user turns. Session totals are not read.
//
// Session.Show is deliberately ignored: hiding a session cannot refund its
// tokens. Malformed timestamps get no day rather than being booked today.
func (a *App) usageEntries() []usage.Entry {
	entries := make([]usage.Entry, 0, len(a.Archived)+len(a.ArchivedOneOffs))
	for _, record := range a.Archived {
		for _, turn := range record.UserTurns {
			if turn.Tokens == nil || turnTokensEmpty(turn.Tokens) {
				continue
			}
			model := strings.TrimSpace(turn.Model)
			if model == "" {
				// Older turns did not keep their model; the session's is the
				// best available fallback, not its cumulative token total.
				model = strings.TrimSpace(record.Model)
			}
			entries = append(entries, usage.Entry{
				Date: archiveDay(turn.SentAt), AgentID: record.AgentID, Model: model,
				Tokens: usage.Tokens{
					Turns: 1, Input: turn.Tokens.Input, Output: turn.Tokens.Output,
					Thought: turn.Tokens.Thought, CachedRead: turn.Tokens.CachedRead,
					CachedWrite: turn.Tokens.CachedWrite,
				},
			})
		}
		for _, sub := range record.Subagents {
			if turnTokensEmpty(sub.Tokens) {
				continue
			}
			model := strings.TrimSpace(sub.Model)
			if model == "" {
				model = strings.TrimSpace(record.Model)
			}
			entries = append(entries, usage.Entry{
				Date: archiveDay(sub.StartedAt), AgentID: record.AgentID, Model: model, Subagent: true,
				Tokens: usage.Tokens{
					SubagentRuns: 1, Input: sub.Tokens.Input, Output: sub.Tokens.Output,
					Thought: sub.Tokens.Thought, CachedRead: sub.Tokens.CachedRead,
					CachedWrite: sub.Tokens.CachedWrite,
				},
			})
		}
	}
	// A one-off belongs to no session. An absent model stays unknown rather
	// than borrowing an unrelated session's model.
	for _, off := range a.ArchivedOneOffs {
		if turnTokensEmpty(off.Tokens) {
			continue
		}
		entries = append(entries, usage.Entry{
			Date: archiveDay(off.StartedAt), AgentID: off.AgentID, Model: strings.TrimSpace(off.Model), OneOff: true,
			Tokens: usage.Tokens{
				OneOffRuns: 1, Input: off.Tokens.Input, Output: off.Tokens.Output,
				Thought: off.Tokens.Thought, CachedRead: off.Tokens.CachedRead,
				CachedWrite: off.Tokens.CachedWrite,
			},
		})
	}
	return entries
}

func turnTokensEmpty(tokens *archive.Tokens) bool {
	if tokens == nil {
		return true
	}
	return tokens.Total == 0 && tokens.Input == 0 && tokens.Output == 0 && tokens.Thought == 0 &&
		tokens.CachedRead == 0 && tokens.CachedWrite == 0
}

func archiveDay(stamp string) string {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(stamp))
	if err != nil {
		return ""
	}
	return usage.DayKey(at.Local())
}

func turnModel(chat *Chat, turn *turnState) string {
	if turn != nil && turn.model != "" {
		return turn.model
	}
	return chatUsageModel(chat)
}

// The live session's own model config is authoritative. An agent without a
// model option is recorded as unknown instead of guessing.
func chatUsageModel(chat *Chat) string {
	if chat == nil {
		return ""
	}
	if option := acp.ModelOption(chat.Info.ConfigOptions); option != nil {
		return strings.TrimSpace(option.CurrentValue)
	}
	return ""
}

// The civil period boundary is part of the cache key, so a panel left open
// across a month/year boundary cannot keep the previous period's numbers.
// Archive and settings mutations explicitly invalidate the cache, including
// changes to an existing turn that leave the entry count unchanged.
func (a *App) usageSeries(now time.Time) *usage.Series {
	period := usage.NormalizePeriod(a.Usage.Period)
	key := fmt.Sprintf("%s|%s|%t", period, usage.Since(period, now), a.Usage.MergeModels)
	if a.usageSeriesKey != key {
		a.usageSeriesCache = a.Usage.Series(a.usageEntries(), period, now)
		a.usageChartCache = buildUsageChartData(a.Usage, a.usageSeriesCache)
		a.usageSeriesKey = key
	}
	return &a.usageSeriesCache
}

// The assignment picker lists full model values from all recorded usage,
// independent of the chart period and custom groups (Aggregate still honors
// groups with merge=false, so it must use an empty settings document).
func (a *App) usageRecordedModels() []usage.Bucket {
	if a.usageModelsCache == nil {
		a.usageModelsCache = (usage.File{}).Aggregate(a.usageEntries(), false, "")
	}
	return a.usageModelsCache
}

func usagePeriodLabel(period string) string {
	if usage.NormalizePeriod(period) == usage.PeriodYear {
		return T("This year")
	}
	return T("This month")
}

// The overview has no editors: its settings open a separate modal, replacing
// this one until Back/Escape closes it. Only one modal is built at a time.
func (a *App) usageDialog(c *mui.Context) {
	if a.UsageSettingsOpen {
		a.usageSettingsDialog(c)
		return
	}
	if !a.UsageOpen {
		return
	}
	width, height := c.Size()
	c.Key("usage-overview")
	mui.Modal(c, &a.UsageOpen, func() {
		mui.Column(c).Gap(10).Width(min(float32(880), width-80)).
			Height(min(float32(650), height-96)).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
				mui.Text(c, T("Usage")).FontSize(18).Bold().Grow(1)
				a.usagePeriodButton(c, usage.PeriodMonth)
				a.usagePeriodButton(c, usage.PeriodYear)
				settings := quietButtonBase(c, T("Usage settings")).Gap(4)
				settings.Children(func() {
					mui.Icon(c, settingsIcon).Size(13, 13)
					mui.Text(c, T("Settings")).FontSize(11)
				})
				if settings.Clicked() {
					a.openUsageSettings()
				}
				if primaryButton(c, T("Close")).Clicked() {
					a.UsageOpen = false
				}
			})
			now := time.Now()
			series := a.usageSeries(now)
			a.usageSummary(c, series)
			mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
				mui.Text(c, usageSeriesTitle(*series)).FontSize(12).Bold()
				mui.Spacer(c)
				mutedText(c, T("Hover a bar to see its top 10 models and agent usage."), 10)
			})
			// Keep the last hovered slot selected so the pointer can move
			// down to inspect its rows. Before a hover, show today/this month.
			a.usageActivePoint(series, now)
			c.Key("usage-chart:" + series.Period)
			a.usageChart(c, series, min(float32(220), height*0.29))
			a.usageHoverModels(c, series, now)
			if notice := strings.TrimSpace(a.UsageNotice); notice != "" {
				mui.Text(c, notice).FontSize(10).TextColor(c.Theme().Danger).Selectable()
			}
		})
	})
}

func (a *App) usagePeriodButton(c *mui.Context, period string) {
	selected := usage.NormalizePeriod(a.Usage.Period) == period
	// Subtract the new outline from the old padding to keep the footprint.
	b := choiceButton(c, usagePeriodLabel(period), selected).Padding(3, 7).FontSize(11).
		Role(mui.RoleRadio).AccessSelected(selected)
	if b.Clicked() && !selected {
		a.Usage.Period = period
		a.UsageHover = ""
		a.UsageChartIndex = -1
		a.UsageRow = ""
		a.saveUsage()
	}
}

func (a *App) usageSummary(c *mui.Context, series *usage.Series) {
	t := c.Theme()
	mui.Row(c).Gap(16).AlignItems(mui.Center).Padding(10, 12).Radius(8).
		Background(t.Surface).Shrink(0).Children(func() {
		mui.Column(c).Gap(2).Grow(1).Children(func() {
			mui.Text(c, usageSummaryLabel(series.Tokens)).FontSize(13).Bold()
			if breakdown := usageTokenBreakdown(series.Tokens); breakdown != "" {
				mutedText(c, breakdown, 10)
			}
		})
		mui.Column(c).Gap(2).AlignItems(mui.End).Shrink(0).Children(func() {
			mutedText(c, T("Estimated spend"), 9)
			mui.Text(c, usageCostLabel(a.Usage.Costs(series.Rows))).FontSize(12).Bold()
		})
	})
}

func (a *App) usageActivePoint(series *usage.Series, now time.Time) *usage.Point {
	index := usagePointIndex(series, a.UsageHover)
	if index < 0 {
		key := usage.DayKey(now)
		if series.Period == usage.PeriodYear {
			key = now.Format("2006-01")
		}
		index = usagePointIndex(series, key)
		if index < 0 {
			index = 0
		}
		a.UsageHover = series.Points[index].Key
		a.UsageRow = ""
	}
	return &series.Points[index]
}

func usagePointIndex(series *usage.Series, key string) int {
	for i := range series.Points {
		if series.Points[i].Key == key {
			return i
		}
	}
	return -1
}

// Only the model list is truncated: agent rows, chart stacks, period totals,
// selected slot totals and estimated spend always include every model.
func (a *App) usageHoverModels(c *mui.Context, series *usage.Series, now time.Time) {
	point := a.usageActivePoint(series, now)
	rows := point.Rows[:min(usageTopModels, len(point.Rows))]
	if !usageRowExists(rows, a.UsageRow) {
		a.UsageRow = ""
	}
	mui.Row(c).Gap(8).AlignItems(mui.Center).Shrink(0).Children(func() {
		mui.Text(c, usagePointTitle(*point, series.Period)).FontSize(12).Bold()
		mutedText(c, T("Top 10 models"), 10)
		mui.Spacer(c)
		mutedText(c, usageSummaryLabel(point.Tokens), 10)
		costLabel := usageCostLabel(a.usageChartCache.pointCosts(usagePointIndex(series, point.Key)))
		mutedText(c, costLabel, 10).MaxWidth(180).SingleLine().Tooltip(Tf("Estimated spend: %s", costLabel))
	})
	mui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		mui.Column(c).Gap(1).FillWidth().Children(func() {
			a.usageTableHeader(c, T("Model"))
			if len(rows) == 0 {
				message := T("No usage recorded for this day.")
				if series.Period == usage.PeriodYear {
					message = T("No usage recorded for this month.")
				}
				if len(series.Rows) == 0 {
					message = T("No token usage recorded yet. Counts appear after a finished turn.")
				}
				mutedText(c, message, 10).Padding(12, 8)
			}
			for _, row := range rows {
				mui.Column(c).Key(row.Key).FillWidth().Children(func() {
					a.usageModelRow(c, row)
					if a.UsageRow == row.Key {
						a.usageModelDetail(c, row)
					}
				})
			}
			if len(point.Rows) > usageTopModels {
				mutedText(c, Tf("Showing top %d of %d models.", usageTopModels, len(point.Rows)), 9).Padding(6, 8)
			}
			a.usageAgents(c, point.Agents, series.Period)
		})
	})
}

func usageRowExists(rows []usage.Bucket, key string) bool {
	for _, row := range rows {
		if row.Key == key {
			return true
		}
	}
	return false
}

const usageColumnWidth float32 = 82

func (a *App) usageTableHeader(c *mui.Context, title string) {
	mui.Row(c).FillWidth().Gap(8).Padding(4, 8).Shrink(0).Children(func() {
		mutedText(c, title, 9).Bold().Grow(1)
		for i, title := range []string{T("Tokens"), T("Input"), T("Output"), T("Cost")} {
			width := usageColumnWidth
			if i == 3 {
				width = 105
			}
			mutedText(c, title, 9).Bold().Width(width).Shrink(0).TextAlign(mui.End).SingleLine()
		}
	})
}

func (a *App) usageModelRow(c *mui.Context, row usage.Bucket) {
	t := c.Theme()
	selected := a.UsageRow == row.Key
	item := mui.ButtonBase(c).FillWidth().Gap(8).Padding(5, 8).Radius(6).
		Label(Tf("Usage model: %s", row.Label)).Expanded(selected)
	fill := t.Background
	switch {
	case selected:
		fill = t.Accent.Alpha(0.14).Over(t.Background)
	case item.Pressed():
		fill = t.SurfacePressed.Over(t.Background)
	case item.Hovered():
		fill = t.SurfaceHover.Over(t.Background)
	}
	item.Background(fill).TextColor(controlTextColor(t.Text, fill))
	item.Children(func() {
		mui.Box(c).Size(8, 8).Radius(2).Shrink(0).AlignSelf(mui.Center).
			Background(usageModelInk(t, row.Key)).AccessHidden(true)
		mui.Row(c).Gap(6).Grow(1).MinWidth(0).AlignItems(mui.Center).Children(func() {
			mui.Text(c, row.Label).FontSize(11).Grow(1).MinWidth(0).SingleLine()
			if len(row.Parts) > 1 {
				mutedText(c, Tf("%d models", len(row.Parts)), 9).TextColor(controlTextColor(t.TextMuted, fill)).Shrink(0)
			}
		})
		usageTableValues(c, row.Tokens, a.Usage.CostLabel(row))
	})
	if item.Clicked() {
		a.UsageRow = row.Key
		if selected {
			a.UsageRow = ""
		}
	}
}

func usageTableValues(c *mui.Context, tokens usage.Tokens, costs []usage.Cost) {
	values := []string{formatCount(tokens.Total()), formatCount(tokens.Input),
		formatCount(tokens.Output), usageCostLabel(costs)}
	for i, value := range values {
		width := usageColumnWidth
		if i == 3 {
			width = 105
		}
		text := mui.Text(c, value).FontSize(10).Width(width).Shrink(0).TextAlign(mui.End).SingleLine()
		if i == 0 {
			text.Tooltip(usageSummaryLabel(tokens) + "\n" + usageTokenBreakdown(tokens))
		} else if i == 3 {
			text.Tooltip(value)
		}
	}
}

func (a *App) usageAgents(c *mui.Context, agents []usage.AgentBucket, period string) {
	mui.Column(c).Key("usage-agents").FillWidth().Gap(2).Padding(12, 0, 0, 0).
		Label(T("Agent usage")).Role(mui.RoleGroup).
		Description(T("Includes turns, subagents and one-off calls attributed to each agent.")).Children(func() {
		mui.Text(c, T("Agent usage")).FontSize(12).Bold()
		a.usageTableHeader(c, T("Agent"))
		if len(agents) == 0 {
			message := T("No agent usage recorded for this day.")
			if period == usage.PeriodYear {
				message = T("No agent usage recorded for this month.")
			}
			mutedText(c, message, 10).Padding(12, 8)
		}
		for _, row := range agents {
			name := usageAgentName(row.AgentID)
			mui.Row(c).Key("usage-agent:"+row.AgentID).FillWidth().Gap(8).Padding(5, 8).
				Label(Tf("Usage agent: %s", name)).Role(mui.RoleGroup).
				Description(usageSummaryLabel(row.Tokens)).Children(func() {
				mui.Row(c).Gap(6).Grow(1).MinWidth(0).AlignItems(mui.Center).Children(func() {
					if icon := agentIcon(row.AgentID); icon != nil {
						mui.Icon(c, icon).Size(13, 13).Shrink(0).TextColor(c.Theme().TextMuted).AccessHidden(true)
					}
					mui.Text(c, name).FontSize(11).Grow(1).MinWidth(0).SingleLine().Tooltip(name)
				})
				usageTableValues(c, row.Tokens, a.Usage.Costs(row.Models))
			})
		}
	})
}

func usageAgentName(id string) string {
	if strings.TrimSpace(id) == oneOffUsageAgentID {
		return T("One-off tasks")
	}
	if name := agentIconName(id); name != "" {
		return name
	}
	if id = strings.TrimSpace(id); id != "" {
		return id
	}
	return T("Unknown")
}

// A row can disclose counters and original model values, but cannot edit
// prices. All editors now live in Usage settings.
func (a *App) usageModelDetail(c *mui.Context, row usage.Bucket) {
	tokens := row.Tokens
	fields := [][2]string{{T("Tokens"), formatCount(tokens.Total())}, {T("Turns"), formatCount(tokens.Turns)}}
	for _, field := range []struct {
		label string
		count int
	}{
		{T("Subagents"), tokens.SubagentRuns}, {T("One-off runs"), tokens.OneOffRuns},
		{T("Input"), tokens.Input}, {T("Cache write"), tokens.CachedWrite},
		{T("Cache read"), tokens.CachedRead}, {T("Output"), tokens.Output}, {T("Thought"), tokens.Thought},
	} {
		if field.count > 0 {
			fields = append(fields, [2]string{field.label, formatCount(field.count)})
		}
	}
	mui.Column(c).Gap(6).FillWidth().Padding(8, 12).Radius(6).Background(c.Theme().Surface).Children(func() {
		mui.Row(c).Gap(16).Wrap().Children(func() {
			for _, field := range fields {
				mui.Row(c).Gap(6).Children(func() {
					mutedText(c, field[0], 10)
					mui.Text(c, field[1]).FontSize(10)
				})
			}
		})
		mutedText(c, T("Full model values"), 9).Bold()
		for _, part := range row.Parts {
			mui.Row(c).Gap(8).FillWidth().Children(func() {
				mui.Text(c, part.Model).FontSize(10).Grow(1).MinWidth(0).SingleLine().Tooltip(part.Model)
				mutedText(c, formatCount(part.Tokens.Total()), 9).Shrink(0)
			})
		}
	})
}

func usageSummaryLabel(tokens usage.Tokens) string {
	count := formatCount(tokens.Total())
	var label string
	switch tokens.Turns {
	case 1:
		label = Tf("%s tokens · 1 turn", count)
	case 0:
		label = Tf("%s tokens", count)
	default:
		label = Tf("%s tokens · %s turns", count, formatCount(tokens.Turns))
	}
	if tokens.SubagentRuns > 0 {
		label += " · " + Tf("%s subagents", formatCount(tokens.SubagentRuns))
	}
	if tokens.OneOffRuns > 0 {
		label += " · " + Tf("%s one-off runs", formatCount(tokens.OneOffRuns))
	}
	return label
}

func usageTokenBreakdown(tokens usage.Tokens) string {
	var parts []string
	for _, field := range []struct {
		format string
		count  int
	}{
		{"%s in", tokens.Input}, {"%s cache write", tokens.CachedWrite},
		{"%s cache read", tokens.CachedRead}, {"%s out", tokens.Output}, {"%s thought", tokens.Thought},
	} {
		if field.count > 0 {
			parts = append(parts, Tf(field.format, formatCount(field.count)))
		}
	}
	return strings.Join(parts, " · ")
}

func usageCostLabel(costs []usage.Cost) string {
	if len(costs) == 0 {
		return "—"
	}
	parts := make([]string, 0, len(costs))
	for _, cost := range costs {
		parts = append(parts, formatUsageMoney(cost.Amount, cost.Currency))
	}
	return strings.Join(parts, " + ")
}

func formatUsageMoney(amount float64, currency string) string {
	format := "%.2f %s"
	if amount < 0.01 {
		format = "%.4f %s"
	}
	return fmt.Sprintf(format, amount, currency)
}

func (a *App) openUsage() {
	a.Usage.Period = usage.NormalizePeriod(a.Usage.Period)
	a.UsageNotice = ""
	a.UsageHover = ""
	a.UsageChartIndex = -1
	a.UsageRow = ""
	a.UsageSettingsOpen = false
	a.invalidateUsage()
	a.UsageOpen = true
}
