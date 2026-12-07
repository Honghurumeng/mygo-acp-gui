package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/usage"
)

const (
	usageFileName = "usage.json"

	usageTabModels = "models"
	usageTabPrices = "prices"
	usageTabGroups = "groups"
)

// loadUsage opens the panel's settings file: prices, model groups and the
// display mode. The numbers themselves come from the session archive, so this
// file is small and a corrupt one only loses those settings.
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
	a.UsageTab = usageTabModels
	a.UsageRow = ""
	a.resetUsagePriceDraft()
}

// saveUsage writes the panel's prices, groups and display settings. The
// numbers live in the archive, so this file is never a second ledger.
func (a *App) saveUsage() {
	if a.usageStore == nil {
		return
	}
	if err := a.usageStore.Save(a.Usage); err != nil {
		a.UsageNotice = err.Error()
		return
	}
	// The folded rows depend on the prices, groups and merge mode. The row
	// count alone does not catch a price change, so drop the cache too.
	a.usageRowsKey = ""
	if strings.HasPrefix(a.UsageNotice, "usage:") {
		a.UsageNotice = ""
	}
}

// usageEntries folds the session archive into the panel's input: one entry per
// turn that recorded usage, with its local send day, agent and model, plus one
// per finished child run and one per finished one-off call. The archive is the
// only ledger, so this is a read, never a second copy. A child run or a one-off
// entry is marked as such, which keeps it out of the turn count while its
// tokens still fold into the row of its model.
//
// Session.Show is deliberately ignored: deleting a session in the sidebar is a
// soft delete that keeps its record, and the tokens it already burned are still
// spent. The panel therefore totals what this app actually sent, not what the
// sidebar still lists; see docs/design/usage.md.
func (a *App) usageEntries() []usage.Entry {
	entries := make([]usage.Entry, 0, len(a.Archived)+len(a.ArchivedOneOffs))
	for _, record := range a.Archived {
		for _, turn := range record.UserTurns {
			if turn.Tokens == nil || turnTokensEmpty(turn.Tokens) {
				continue
			}
			model := strings.TrimSpace(turn.Model)
			if model == "" {
				// An older row recorded tokens before the model was kept; the
				// session's own model is the best answer there is.
				model = strings.TrimSpace(record.Model)
			}
			entries = append(entries, usage.Entry{
				Date:    archiveDay(turn.SentAt),
				AgentID: record.AgentID,
				Model:   model,
				Tokens: usage.Tokens{
					Turns:       1,
					Input:       turn.Tokens.Input,
					Output:      turn.Tokens.Output,
					Thought:     turn.Tokens.Thought,
					CachedRead:  turn.Tokens.CachedRead,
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
				Date:     archiveDay(sub.StartedAt),
				AgentID:  record.AgentID,
				Model:    model,
				Subagent: true,
				Tokens: usage.Tokens{
					SubagentRuns: 1,
					Input:        sub.Tokens.Input,
					Output:       sub.Tokens.Output,
					Thought:      sub.Tokens.Thought,
					CachedRead:   sub.Tokens.CachedRead,
					CachedWrite:  sub.Tokens.CachedWrite,
				},
			})
		}
	}
	// One-off calls belong to no session: their own model is the only model to
	// book them under, so an empty one stays empty (the panel shows
	// "unknown") instead of borrowing a session's model.
	for _, off := range a.ArchivedOneOffs {
		if turnTokensEmpty(off.Tokens) {
			continue
		}
		entries = append(entries, usage.Entry{
			Date:    archiveDay(off.StartedAt),
			AgentID: off.AgentID,
			Model:   strings.TrimSpace(off.Model),
			OneOff:  true,
			Tokens: usage.Tokens{
				OneOffRuns:  1,
				Input:       off.Tokens.Input,
				Output:      off.Tokens.Output,
				Thought:     off.Tokens.Thought,
				CachedRead:  off.Tokens.CachedRead,
				CachedWrite: off.Tokens.CachedWrite,
			},
		})
	}
	return entries
}

// turnTokensEmpty reports a stored turn without a number to show.
func turnTokensEmpty(tokens *archive.Tokens) bool {
	if tokens == nil {
		return true
	}
	return tokens.Total == 0 && tokens.Input == 0 && tokens.Output == 0 && tokens.Thought == 0 &&
		tokens.CachedRead == 0 && tokens.CachedWrite == 0
}

// archiveDay is the local day an archived send time falls on. A malformed
// stamp keeps the turn out instead of putting it on today.
func archiveDay(stamp string) string {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(stamp))
	if err != nil {
		return ""
	}
	return usage.DayKey(at.Local())
}

// turnModel is the model value a finished turn ran with: the one it started
// with, or the chat's current value for a turn that began before a model was
// known. It falls back to empty, which the panel shows as "unknown".
func turnModel(chat *Chat, turn *turnState) string {
	if turn != nil && turn.model != "" {
		return turn.model
	}
	return chatUsageModel(chat)
}

// chatUsageModel is the model value the chat's current turn runs with. The
// live session's own config is authoritative; a chat that replayed history or
// whose agent changed nothing keeps the same value, and a chat without a
// model option is recorded under an empty name, which the panel shows as
// "unknown" instead of guessing.
func chatUsageModel(chat *Chat) string {
	if chat == nil {
		return ""
	}
	if option := acp.ModelOption(chat.Info.ConfigOptions); option != nil {
		return strings.TrimSpace(option.CurrentValue)
	}
	return ""
}

// usagePeriodLabel is the panel's name for one period.
func usagePeriodLabel(period string) string {
	switch usage.NormalizePeriod(period) {
	case usage.PeriodToday:
		return T("Today")
	case usage.Period7Days:
		return T("Last 7 days")
	case usage.Period30Days:
		return T("Last 30 days")
	default:
		return T("All time")
	}
}

// usageRows is the archive's turns folded into panel rows for the current
// period and merge mode. The result is cached because the panel rebuilds it
// every frame and the archive can hold thousands of turns.
func (a *App) usageRows() []usage.Bucket {
	entries := a.usageEntries()
	key := fmt.Sprintf("%s|%t|%d", usage.NormalizePeriod(a.Usage.Period), a.Usage.MergeModels, len(entries))
	if a.usageRowsKey == key && a.usageRowsCache != nil {
		return a.usageRowsCache
	}
	since := usage.Since(a.Usage.Period, time.Now())
	rows := a.Usage.Aggregate(entries, a.Usage.MergeModels, since)
	a.usageRowsCache = rows
	a.usageRowsKey = key
	return rows
}

// usageTotals sums the panel's rows: the header line's token and turn counts.
func usageTotals(rows []usage.Bucket) usage.Tokens {
	var total usage.Tokens
	for _, row := range rows {
		total.Add(row.Tokens)
	}
	return total
}

// usageDialog is the usage panel behind the sidebar's chart button. Its left
// side answers what was spent, its right side edits the model prices and the
// groups that merge models; both read the local archive only.
func (a *App) usageDialog(c *mui.Context) {
	if !a.UsageOpen {
		return
	}
	t := c.Theme()
	mui.Modal(c, &a.UsageOpen, func() {
		mui.Column(c).Gap(10).Width(880).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				mui.Text(c, T("Usage")).FontSize(18).Bold()
				mui.Spacer(c)
				for _, period := range []string{usage.PeriodToday, usage.Period7Days, usage.Period30Days, usage.PeriodAll} {
					a.usagePeriodButton(c, period)
				}
				if primaryButton(c, T("Close")).Clicked() {
					a.UsageOpen = false
				}
			})
			mui.Row(c).Gap(4).Children(func() {
				a.usageTabButton(c, usageTabModels, T("Models"))
				a.usageTabButton(c, usageTabPrices, T("Prices"))
				a.usageTabButton(c, usageTabGroups, T("Model groups"))
			})
			mui.Column(c).FillWidth().Gap(10).Children(func() {
				switch a.UsageTab {
				case usageTabPrices:
					a.usagePricesTab(c)
				case usageTabGroups:
					a.usageGroupsTab(c)
				default:
					a.usageModelsTab(c)
				}
			})
			if notice := strings.TrimSpace(a.UsageNotice); notice != "" {
				mui.Text(c, notice).FontSize(10).TextColor(t.Danger).Selectable()
			}
		})
	})
}

func (a *App) usageTabButton(c *mui.Context, id, label string) {
	t := c.Theme()
	b := buttonBase(c, label).Padding(5, 10).Role(mui.RoleTab).AccessSelected(a.UsageTab == id)
	if a.UsageTab == id {
		b.Background(t.Accent).TextColor(t.AccentText)
	}
	b.Children(func() { mui.Text(c, label).FontSize(11) })
	if b.Clicked() {
		a.UsageTab = id
		a.UsageNotice = ""
	}
}

func (a *App) usagePeriodButton(c *mui.Context, period string) {
	t := c.Theme()
	selected := usage.NormalizePeriod(a.Usage.Period) == period
	b := buttonBase(c, usagePeriodLabel(period)).Padding(4, 8).FontSize(11).
		Role(mui.RoleRadio).AccessSelected(selected)
	switch {
	case selected:
		b.Background(t.Accent).TextColor(t.AccentText)
	case b.Hovered():
		b.Background(t.SurfaceHover)
	}
	b.Children(func() { mui.Text(c, usagePeriodLabel(period)).FontSize(11) })
	if b.Clicked() && !selected {
		a.Usage.Period = period
		a.UsageRow = ""
		a.saveUsage()
	}
}

// usageModelsTab is the ledger itself: one row per merged model (or per full
// model value), a spend line, and the selected row's details and price.
func (a *App) usageModelsTab(c *mui.Context) {
	t := c.Theme()
	rows := a.usageRows()
	totals := usageTotals(rows)
	if a.UsageRow != "" && !usageRowExists(rows, a.UsageRow) {
		a.UsageRow = ""
	}

	mui.Row(c).Gap(16).AlignItems(mui.Center).Padding(10, 12).Radius(8).
		Background(t.Surface).Children(func() {
		mui.Column(c).Gap(2).Grow(1).Children(func() {
			mui.Text(c, usageSummaryLabel(totals)).FontSize(13).Bold()
			mutedText(c, usageTokenBreakdown(totals), 10)
		})
		mui.Column(c).Gap(2).AlignItems(mui.End).Children(func() {
			mui.Text(c, T("Estimated spend")).FontSize(9).TextColor(t.TextMuted)
			mui.Text(c, usageCostLabel(a.Usage.Costs(rows))).FontSize(12).Bold()
		})
	})

	mui.Row(c).Gap(10).AlignItems(mui.Center).Children(func() {
		merged := a.Usage.MergeModels
		sw := mui.Switch(c, &merged).Label(T("Merge same model names"))
		if sw.Changed() {
			a.Usage.MergeModels = merged
			a.UsageRow = ""
			a.saveUsage()
		}
		mutedText(c, T("Merged rows share one name across providers. Separate rows keep every full model value."), 10).Grow(1)
	})

	mui.Row(c).Height(430).Gap(12).Children(func() {
		mui.Column(c).Width(470).FillHeight().Gap(2).Children(func() {
			a.usageModelHeader(c)
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(1).Padding(0, 0, 0, 0).Children(func() {
					if len(rows) == 0 {
						mutedText(c, T("No token usage recorded yet. Counts appear after a finished turn."), 10).
							Padding(8, 4)
						return
					}
					for _, row := range rows {
						row := row
						a.usageModelRow(c, row)
					}
				})
			})
		})
		mui.Box(c).Width(1).FillHeight().Background(t.Border)
		mui.Column(c).Grow(1).FillHeight().Children(func() {
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(10).Children(func() {
					a.usageModelDetail(c, rows)
				})
			})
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

// usageSummaryLabel is the headline of the Models tab: the period's token
// volume and turn count, with the two singular forms so a one-turn day does
// not read as "1 turns". Delegated child runs and one-off calls are not turns,
// so they get their own tails on the line.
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

// usageTokenBreakdown is the summary's second line: the counters behind the
// total, leaving out a counter the agents never reported.
func usageTokenBreakdown(tokens usage.Tokens) string {
	var parts []string
	if tokens.Input > 0 {
		parts = append(parts, Tf("%s in", formatCount(tokens.Input)))
	}
	if tokens.CachedWrite > 0 {
		parts = append(parts, Tf("%s cache write", formatCount(tokens.CachedWrite)))
	}
	if tokens.CachedRead > 0 {
		parts = append(parts, Tf("%s cache read", formatCount(tokens.CachedRead)))
	}
	if tokens.Output > 0 {
		parts = append(parts, Tf("%s out", formatCount(tokens.Output)))
	}
	if tokens.Thought > 0 {
		parts = append(parts, Tf("%s thought", formatCount(tokens.Thought)))
	}
	return strings.Join(parts, " · ")
}

// usageCostLabel is a total per currency, or a dash while no price covers the
// rows the period shows.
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
	// Four decimals keep a fraction of a cent visible; a bigger amount reads
	// better with two.
	format := "%.2f %s"
	if amount < 0.01 {
		format = "%.4f %s"
	}
	return fmt.Sprintf(format, amount, currency)
}

// usageColumnWidth is the width of one number column of the model table.
const usageColumnWidth float32 = 74

func (a *App) usageModelHeader(c *mui.Context) {
	t := c.Theme()
	mui.Row(c).FillWidth().Gap(8).Padding(4, 8).Children(func() {
		mui.Text(c, T("Model")).FontSize(9).Bold().TextColor(t.TextMuted).Grow(1)
		for _, title := range []string{T("Tokens"), T("Input"), T("Output"), T("Cost")} {
			width := usageColumnWidth
			if title == T("Cost") {
				width = 92
			}
			mui.Text(c, title).FontSize(9).Bold().TextColor(t.TextMuted).
				Width(width).Shrink(0).TextAlign(mui.End).SingleLine()
		}
	})
}

func (a *App) usageModelRow(c *mui.Context, row usage.Bucket) {
	t := c.Theme()
	selected := a.UsageRow == row.Key
	item := mui.ButtonBase(c).FillWidth().Gap(8).Padding(5, 8).Radius(6).
		Role(mui.RoleRadio).AccessSelected(selected).Label(Tf("Usage model: %s", row.Label))
	switch {
	case selected:
		item.Background(t.Accent.Alpha(0.14))
	case item.Hovered():
		item.Background(t.SurfaceHover)
	}
	item.Children(func() {
		mui.Column(c).Gap(0).Grow(1).MinWidth(0).Children(func() {
			mui.Text(c, row.Label).FontSize(11).SingleLine()
			if len(row.Parts) > 1 {
				mutedText(c, Tf("%d models", len(row.Parts)), 9).SingleLine()
			} else if len(row.Parts) == 1 && row.Parts[0].Model != row.Label {
				mutedText(c, row.Parts[0].Model, 9).SingleLine()
			}
		})
		cost := usageCostLabel(a.Usage.CostLabel(row))
		values := []string{
			formatCount(row.Tokens.Total()),
			formatCount(row.Tokens.Input),
			formatCount(row.Tokens.Output),
			cost,
		}
		for i, value := range values {
			width := usageColumnWidth
			if i == len(values)-1 {
				width = 92
			}
			mui.Text(c, value).FontSize(10).Width(width).Shrink(0).
				TextAlign(mui.End).SingleLine()
		}
	})
	if item.Clicked() {
		switch {
		case selected:
			a.UsageRow = ""
			a.resetUsagePriceDraft()
		default:
			a.UsageRow = row.Key
			a.startUsagePriceDraft(row.PriceKey, row.PriceKey)
		}
	}
}

// usageModelDetail is the right column of the Models tab: what a merged row
// covers and the price that applies to the selected row.
func (a *App) usageModelDetail(c *mui.Context, rows []usage.Bucket) {
	t := c.Theme()
	var selected *usage.Bucket
	for i := range rows {
		if rows[i].Key == a.UsageRow {
			selected = &rows[i]
			break
		}
	}
	if selected == nil {
		mui.Column(c).Gap(6).Padding(4, 6).Children(func() {
			mui.Text(c, T("Select a model")).FontSize(12).Bold()
			mutedText(c, T("Its token counters, the full model values behind a merged row, and its price show here."), 10)
		})
		return
	}
	mui.Column(c).Gap(4).Children(func() {
		mui.Text(c, selected.Label).FontSize(13).Bold().SingleLine()
		tokens := selected.Tokens
		rows := [][2]string{
			{T("Tokens"), formatCount(tokens.Total())},
			{T("Turns"), formatCount(tokens.Turns)},
		}
		if tokens.SubagentRuns > 0 {
			rows = append(rows, [2]string{T("Subagents"), formatCount(tokens.SubagentRuns)})
		}
		if tokens.OneOffRuns > 0 {
			rows = append(rows, [2]string{T("One-off runs"), formatCount(tokens.OneOffRuns)})
		}
		if tokens.Input > 0 {
			rows = append(rows, [2]string{T("Input"), formatCount(tokens.Input)})
		}
		if tokens.CachedWrite > 0 {
			rows = append(rows, [2]string{T("Cache write"), formatCount(tokens.CachedWrite)})
		}
		if tokens.CachedRead > 0 {
			rows = append(rows, [2]string{T("Cache read"), formatCount(tokens.CachedRead)})
		}
		if tokens.Output > 0 {
			rows = append(rows, [2]string{T("Output"), formatCount(tokens.Output)})
		}
		if tokens.Thought > 0 {
			rows = append(rows, [2]string{T("Thought"), formatCount(tokens.Thought)})
		}
		for i := 0; i < len(rows); i += 2 {
			pair := rows[i:min(i+2, len(rows))]
			mui.Row(c).FillWidth().Gap(12).Children(func() {
				for _, row := range pair {
					row := row
					mui.Row(c).Gap(8).AlignItems(mui.Center).Grow(1).MinWidth(0).Children(func() {
						mutedText(c, row[0], 10).Width(76).Shrink(0).SingleLine()
						mui.Text(c, row[1]).FontSize(10).Grow(1).SingleLine()
					})
				}
				if len(pair) == 1 {
					mui.Box(c).Grow(1)
				}
			})
		}
	})

	mui.Text(c, T("Full model values")).FontSize(10).Bold().TextColor(t.TextMuted).Padding(8, 0, 0, 0)
	mui.Column(c).Gap(1).Children(func() {
		for _, part := range selected.Parts {
			part := part
			mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Children(func() {
				mui.Text(c, part.Model).FontSize(10).Grow(1).MinWidth(0).SingleLine().
					Tooltip(part.Model)
				mutedText(c, formatCount(part.Tokens.Total()), 9).Shrink(0)
			})
		}
	})
	// A merged row's members need one price each when their providers charge
	// differently; the editor below writes the row's own name.
	if len(selected.Parts) > 1 {
		mutedText(c, T("This row merges several full model values. A price saved here applies to all of them; the Prices tab prices one full value instead."), 9)
	}

	mui.Row(c).Gap(6).AlignItems(mui.Center).Padding(8, 0, 0, 0).Children(func() {
		mui.Text(c, T("Price per million tokens")).FontSize(11).Bold()
		if price := a.Usage.PriceByKey(selected.PriceKey); price != nil {
			mutedText(c, Tf("Saved: %s in · %s out", usageRate(price.Input), usageRate(price.Output)), 9)
		}
	})
	a.usagePriceForm(c, "models:"+selected.PriceKey+":"+selected.Key, selected.PriceKey, selected.Label)
}

// usageRate prints a price rate without trailing zeros.
func usageRate(rate float64) string {
	return strconv.FormatFloat(rate, 'f', -1, 64)
}

func (a *App) usagePricesTab(c *mui.Context) {
	t := c.Theme()
	prices := a.Usage.Prices
	mui.Row(c).Height(420).Gap(12).Children(func() {
		mui.Column(c).Width(420).FillHeight().Gap(4).Children(func() {
			mui.Text(c, T("Saved prices")).FontSize(12).Bold()
			mutedText(c, T("A price is saved under a full model value, a bare model name or a group name. The full value wins, then the bare name, then the group."), 9)
			if len(prices) == 0 {
				mutedText(c, T("No prices yet. Add one on the right."), 10).Padding(6, 2)
				return
			}
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(1).Children(func() {
					for i := range prices {
						price := prices[i]
						row := mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Padding(4, 6).Radius(6)
						if row.Hovered() {
							row.Background(t.Surface)
						}
						row.Children(func() {
							mui.Column(c).Gap(0).Grow(1).MinWidth(0).Children(func() {
								mui.Text(c, price.Model).FontSize(10).SingleLine()
								mutedText(c, Tf("In %s · Out %s · Cache read %s · Cache write %s · %s",
									usageRate(price.Input), usageRate(price.Output),
									usageRate(price.CachedRead), usageRate(price.CachedWrite),
									price.CleanCurrency()), 9).SingleLine()
							})
							edit := quietButton(c, T("Edit")).FontSize(9).Label(Tf("Edit price: %s", price.Model))
							if edit.Clicked() {
								a.startUsagePriceDraft(price.Model, price.Model)
							}
							remove := quietButton(c, T("Delete")).FontSize(9).TextColor(t.Danger).
								Label(Tf("Delete price: %s", price.Model))
							if remove.Clicked() {
								a.Usage.RemovePrice(price.Model)
								a.saveUsage()
								if strings.EqualFold(a.UsagePriceDraftKey, price.Model) {
									a.resetUsagePriceDraft()
									a.UsagePriceOwner = ""
								}
							}
						})
					}
				})
			})
		})
		mui.Box(c).Width(1).FillHeight().Background(t.Border)
		mui.Column(c).Grow(1).FillHeight().Children(func() {
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(8).Children(func() {
					title := T("Add a price")
					if a.UsagePriceDraftKey != "" {
						title = T("Edit a price")
					}
					mui.Text(c, title).FontSize(12).Bold()
					mutedText(c, T("Rates are per million tokens, in the currency you type. A blank rate is free."), 9)
					a.usagePriceForm(c, "prices", "", "")
				})
			})
		})
	})
}

// usagePriceForm edits one price. owner names the form instance: the Models
// tab passes the selected row, the Prices tab a constant, so switching a tab
// or a row loads that entry instead of saving into the previous one. key is
// the saved price the form starts from (empty for a new one) and model the
// name it starts with.
func (a *App) usagePriceForm(c *mui.Context, owner, key, model string) {
	t := c.Theme()
	if a.UsagePriceOwner != owner {
		a.UsagePriceOwner = owner
		a.startUsagePriceDraft(key, model)
	}
	mui.Column(c).Gap(6).Padding(8, 10).Radius(8).Background(t.Surface).Children(func() {
		mui.Row(c).Gap(6).Children(func() {
			mui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
				settingsHeading(c, T("Model"), T("A full model value (provider/model), a bare model name, or a group name."))
				input := mui.TextInput(c, &a.UsagePriceModel).Label(T("Price model")).
					Placeholder("claude-sonnet-4")
				if input.Changed() {
					a.UsagePriceModel = strings.TrimSpace(a.UsagePriceModel)
				}
			})
			mui.Column(c).Gap(2).Width(76).Shrink(0).Children(func() {
				settingsHeading(c, T("Currency"), T("The currency the rates are in. It is shown as typed and never converted."))
				mui.TextInput(c, &a.UsagePriceCurrency).Label(T("Price currency")).
					Placeholder("USD").MaxLength(8)
			})
		})
		mui.Column(c).Gap(2).Children(func() {
			settingsHeading(c, T("Rates per million tokens"), T("Input, output, cache read and cache write. A blank rate is free; reasoning tokens are billed as output."))
			mui.Row(c).Gap(6).Children(func() {
				for _, field := range []struct {
					label  string
					value  *string
					access string
				}{
					{T("Input"), &a.UsagePriceInput, T("Price input")},
					{T("Output"), &a.UsagePriceOutput, T("Price output")},
					{T("Cache read"), &a.UsagePriceRead, T("Price cache read")},
					{T("Cache write"), &a.UsagePriceWrite, T("Price cache write")},
				} {
					field := field
					mui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
						mutedText(c, field.label, 9).SingleLine()
						mui.TextInput(c, field.value).Label(field.access).Placeholder("0")
					})
				}
			})
		})
		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			if notice := strings.TrimSpace(a.UsagePriceNotice); notice != "" {
				mui.Text(c, notice).FontSize(9).TextColor(t.Danger).Selectable().Grow(1).SingleLine().
					Tooltip(notice)
			} else {
				mui.Spacer(c)
			}
			if a.UsagePriceDraftKey != "" {
				if quietButton(c, T("Delete")).FontSize(10).TextColor(t.Danger).
					Label(T("Delete this price")).Clicked() {
					a.Usage.RemovePrice(a.UsagePriceDraftKey)
					a.saveUsage()
					a.resetUsagePriceDraft()
				}
			}
			if primaryButton(c, T("Save price")).Clicked() {
				a.saveUsagePriceDraft()
			}
		})
	})
}

// startUsagePriceDraft loads the entry saved under key into the editor.
// An empty key is a new entry named after model.
func (a *App) startUsagePriceDraft(key, model string) {
	a.UsagePriceDraftKey = strings.TrimSpace(key)
	a.UsagePriceNotice = ""
	price := a.Usage.PriceByKey(a.UsagePriceDraftKey)
	if price == nil {
		a.UsagePriceModel = strings.TrimSpace(model)
		a.UsagePriceInput = ""
		a.UsagePriceOutput = ""
		a.UsagePriceRead = ""
		a.UsagePriceWrite = ""
		a.UsagePriceCurrency = "USD"
		return
	}
	a.UsagePriceModel = price.Model
	a.UsagePriceInput = usageRate(price.Input)
	a.UsagePriceOutput = usageRate(price.Output)
	a.UsagePriceRead = usageRate(price.CachedRead)
	a.UsagePriceWrite = usageRate(price.CachedWrite)
	a.UsagePriceCurrency = price.CleanCurrency()
}

func (a *App) resetUsagePriceDraft() {
	a.startUsagePriceDraft("", "")
}

// saveUsagePriceDraft validates the editor and writes the price. An empty or
// unchanged name keeps the entry it was opened with.
func (a *App) saveUsagePriceDraft() {
	name := strings.TrimSpace(a.UsagePriceModel)
	if name == "" {
		a.UsagePriceNotice = T("A price needs a model name.")
		return
	}
	rate := func(field, text string) (float64, bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return 0, true
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || value < 0 || value != value {
			a.UsagePriceNotice = Tf("%s is not a number.", field)
			return 0, false
		}
		return value, true
	}
	var price usage.Price
	var ok bool
	if price.Input, ok = rate(T("Input"), a.UsagePriceInput); !ok {
		return
	}
	if price.Output, ok = rate(T("Output"), a.UsagePriceOutput); !ok {
		return
	}
	if price.CachedRead, ok = rate(T("Cache read"), a.UsagePriceRead); !ok {
		return
	}
	if price.CachedWrite, ok = rate(T("Cache write"), a.UsagePriceWrite); !ok {
		return
	}
	price.Model = name
	price.Currency = a.UsagePriceCurrency
	if !price.Valid() {
		a.UsagePriceNotice = T("A price needs at least one rate.")
		return
	}
	if key := a.UsagePriceDraftKey; key != "" && !strings.EqualFold(key, name) {
		a.Usage.RemovePrice(key)
	}
	a.Usage.SetPrice(price)
	a.UsagePriceDraftKey = strings.TrimSpace(price.Model)
	a.UsagePriceNotice = ""
	a.saveUsage()
}

func (a *App) usageGroupsTab(c *mui.Context) {
	t := c.Theme()
	mui.Row(c).Height(420).Gap(12).Children(func() {
		mui.Column(c).Width(420).FillHeight().Gap(4).Children(func() {
			mui.Text(c, T("Model groups")).FontSize(12).Bold()
			mutedText(c, T("A group merges the models it names into one row and one price. Each entry matches the full value, the bare model name, or a prefix ending in *."), 9)
			if len(a.Usage.Groups) == 0 {
				mutedText(c, T("No groups yet. Models with the same bare name already merge."), 10).Padding(6, 2)
				return
			}
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(1).Children(func() {
					for i := range a.Usage.Groups {
						group := a.Usage.Groups[i]
						i := i
						row := mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Padding(4, 6).Radius(6)
						if row.Hovered() {
							row.Background(t.Surface)
						}
						row.Children(func() {
							mui.Column(c).Gap(0).Grow(1).MinWidth(0).Children(func() {
								mui.Text(c, group.Name).FontSize(10).SingleLine()
								mutedText(c, strings.Join(group.Models, ", "), 9).SingleLine().
									Tooltip(strings.Join(group.Models, "\n"))
							})
							edit := quietButton(c, T("Edit")).FontSize(9).Label(Tf("Edit group: %s", group.Name))
							if edit.Clicked() {
								a.UsageGroupIndex = i
								a.UsageGroupName = group.Name
								a.UsageGroupModels = strings.Join(group.Models, ", ")
								a.UsageGroupNotice = ""
							}
							remove := quietButton(c, T("Delete")).FontSize(9).TextColor(t.Danger).
								Label(Tf("Delete group: %s", group.Name))
							if remove.Clicked() {
								a.Usage.RemoveGroup(i)
								a.saveUsage()
								if a.UsageGroupIndex >= i {
									a.resetUsageGroupDraft()
								}
							}
						})
					}
				})
			})
		})
		mui.Box(c).Width(1).FillHeight().Background(t.Border)
		mui.Column(c).Grow(1).FillHeight().Children(func() {
			mui.Scroll(c).Grow(1).Children(func() {
				mui.Column(c).Gap(8).Children(func() {
					a.usageGroupForm(c)
				})
			})
		})
	})
}

func (a *App) usageGroupForm(c *mui.Context) {
	title := T("Add a group")
	if a.UsageGroupIndex >= 0 {
		title = T("Edit group")
	}
	mui.Text(c, title).FontSize(12).Bold()
	settingsHeading(c, T("Name"), T("The row and price name this group shows."))
	mui.TextInput(c, &a.UsageGroupName).Label(T("Group name")).
		Placeholder("Claude")
	settingsHeading(c, T("Models"), T("One entry per line or separated by commas. claude-* matches every model whose name starts with claude-."))
	mui.TextArea(c, &a.UsageGroupModels).Label(T("Group models")).
		Placeholder("claude-*, openrouter/anthropic/claude").
		Lines(2, 6).Height(96)
	if notice := strings.TrimSpace(a.UsageGroupNotice); notice != "" {
		mui.Text(c, notice).FontSize(9).TextColor(c.Theme().Danger)
	}
	mui.Row(c).Gap(8).Children(func() {
		label := T("Save group")
		if primaryButton(c, label).Clicked() {
			a.saveUsageGroupDraft()
		}
		if a.UsageGroupIndex >= 0 {
			if quietButton(c, T("Cancel")).FontSize(10).Clicked() {
				a.resetUsageGroupDraft()
			}
		}
	})
}

func (a *App) resetUsageGroupDraft() {
	a.UsageGroupIndex = -1
	a.UsageGroupName = ""
	a.UsageGroupModels = ""
	a.UsageGroupNotice = ""
}

func (a *App) saveUsageGroupDraft() {
	models := usage.SplitModels(a.UsageGroupModels)
	if name := strings.TrimSpace(a.UsageGroupName); name == "" {
		a.UsageGroupNotice = T("A group needs a name.")
		return
	} else if len(models) == 0 {
		a.UsageGroupNotice = T("A group needs at least one model.")
		return
	}
	a.Usage.SetGroup(a.UsageGroupIndex, usage.Group{Name: a.UsageGroupName, Models: models})
	a.UsageGroupNotice = ""
	a.resetUsageGroupDraft()
	a.UsageRow = ""
	a.saveUsage()
}

// openUsage shows the usage panel. Everything it reads is local (the session
// archive and the settings file), so it opens at once, offline and with no
// agent running.
func (a *App) openUsage() {
	if a.UsageTab == "" {
		a.UsageTab = usageTabModels
	}
	a.UsageNotice = ""
	// Both editors start on a new entry: a price that was opened from a row
	// belongs to the row selection, which is not restored.
	a.UsagePriceOwner = ""
	a.resetUsagePriceDraft()
	a.resetUsageGroupDraft()
	a.UsageOpen = true
}
