package ui

import (
	"hash/fnv"
	"strconv"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/reed/acp-gui/internal/usage"
)

// Both bars share a stable model order and colors on every day/month. Every
// model is included, even those outside the hover table's top ten. Spend is
// stacked separately per currency: unlike tokens, currencies cannot be added.
// This geometry is rebuilt only with the calendar series or price settings.
type usageChartData struct {
	Rows   []usage.Bucket
	Stacks [][]chart.Segment
	Peak   int
	Costs  []usageChartCostData
}

type usageChartCostData struct {
	Currency string
	Stacks   [][]chart.Segment
	Totals   []float64
	Peak     float64
}

type usageChartHoverGuard struct {
	blocked bool
	x, y    float32
}

func buildUsageChartData(file usage.File, series usage.Series) usageChartData {
	data := usageChartData{Rows: series.Rows}
	indices := make(map[string]int, len(series.Rows))
	matrix := func() [][]float64 {
		values := make([][]float64, len(series.Rows))
		for i := range values {
			values[i] = make([]float64, len(series.Points))
		}
		return values
	}
	values := matrix()
	for i, row := range series.Rows {
		indices[row.Key] = i
	}
	currencies := file.Costs(series.Rows) // Sorted, positive spend only.
	costIndices := make(map[string]int, len(currencies))
	costValues := make([][][]float64, len(currencies))
	for i, cost := range currencies {
		costIndices[cost.Currency] = i
		costValues[i] = matrix()
		data.Costs = append(data.Costs, usageChartCostData{Currency: cost.Currency})
	}
	for i, point := range series.Points {
		data.Peak = max(data.Peak, point.Tokens.Total())
		for _, row := range point.Rows {
			s := indices[row.Key]
			values[s][i] = float64(row.Tokens.Total())
			// Price every full model part, preserving full-value overrides,
			// group prices and bare-name fallback even in a merged row.
			for _, cost := range file.CostLabel(row) {
				costValues[costIndices[cost.Currency]][s][i] = cost.Amount
			}
		}
	}
	data.Stacks = chart.Stack(values, chart.StackStandard)
	for i := range data.Costs {
		cost := &data.Costs[i]
		cost.Stacks = chart.Stack(costValues[i], chart.StackStandard)
		cost.Totals = make([]float64, len(series.Points))
		for j, segment := range cost.Stacks[len(cost.Stacks)-1] {
			cost.Totals[j] = segment.Hi
			cost.Peak = max(cost.Peak, segment.Hi)
		}
	}
	return data
}

func (data usageChartData) pointCosts(index int) []usage.Cost {
	var costs []usage.Cost
	for _, cost := range data.Costs {
		if amount := cost.Totals[index]; amount > 0 {
			costs = append(costs, usage.Cost{Amount: amount, Currency: cost.Currency})
		}
	}
	return costs
}

// Keep the selected currency while it exists in this period, otherwise prefer
// USD, then the first currency. This is view state, not a conversion or setting.
func (a *App) usageChartCost() usageChartCostData {
	costs := a.usageChartCache.Costs
	for _, cost := range costs {
		if cost.Currency == a.UsageChartCurrency {
			return cost
		}
	}
	if len(costs) == 0 {
		a.UsageChartCurrency = ""
		return usageChartCostData{}
	}
	selected := costs[0]
	for _, cost := range costs {
		if cost.Currency == "USD" {
			selected = cost
			break
		}
	}
	a.UsageChartCurrency = selected.Currency
	return selected
}

func usagePointSummary(point usage.Point, costs []usage.Cost) string {
	return usageSummaryLabel(point.Tokens) + " · " + Tf("Estimated spend: %s", usageCostLabel(costs))
}

func usageSeriesTitle(series usage.Series) string {
	if series.Period == usage.PeriodYear {
		return series.Start.Format(TS("2006年", "2006")) + " · " + T("Monthly usage")
	}
	return series.Start.Format(TS("2006年1月", "January 2006")) + " · " + T("Daily usage")
}

func usagePointTitle(point usage.Point, period string) string {
	if period == usage.PeriodYear {
		return point.Start.Format(TS("2006年1月", "January 2006"))
	}
	return point.Start.Format(TS("2006年1月2日", "Jan 2, 2006"))
}

func usageBarLabel(point usage.Point, period string) string {
	if period == usage.PeriodYear {
		return Tf("Usage month: %s", point.Key)
	}
	return Tf("Usage day: %s", point.Key)
}

// Colors come from the active theme rather than a separate chart palette.
// Keyed colors stay the same when ranking changes or month/year is switched.
func usageModelInk(t *mui.Theme, key string) mui.Color {
	inks := []mui.Color{
		t.Accent, t.Success, t.Warning, t.Danger,
		t.Accent.MixOklab(t.Success, 0.5), t.Accent.MixOklab(t.Warning, 0.5),
		t.Accent.MixOklab(t.Danger, 0.5), t.Success.MixOklab(t.Warning, 0.5),
		t.Success.MixOklab(t.Danger, 0.5), t.Warning.MixOklab(t.Danger, 0.5),
		t.Accent.MixOklab(t.TextMuted, 0.35), t.Success.MixOklab(t.TextMuted, 0.35),
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(key))
	return inks[int(hash.Sum32())%len(inks)]
}

func (a *App) usageChart(c *mui.Context, series *usage.Series, height float32) {
	t := c.Theme()
	data := a.usageChartCache
	a.usageChartCost() // Normalize the currency before building its selector.
	mui.Column(c).FillWidth().Height(height).Shrink(0).Gap(6).Children(func() {
		currencyBusy := false
		mui.Row(c).FillWidth().Gap(6).AlignItems(mui.Center).Shrink(0).Padding(0, 4).Children(func() {
			mutedText(c, T("Tokens (left)"), 10).NoWrap()
			mui.Spacer(c)
			mutedText(c, T("Estimated spend (right)"), 10).NoWrap()
			if len(data.Costs) > 1 {
				currencyBusy = a.usageChartCurrencySelect(c)
			} else if a.UsageChartCurrency != "" {
				mutedText(c, a.UsageChartCurrency, 10).NoWrap()
			}
		})
		cost := a.usageChartCost()
		labels := make([]string, len(series.Points))
		for i, point := range series.Points {
			labels[i] = strconv.Itoa(point.Start.Day())
			if series.Period == usage.PeriodYear {
				labels[i] = point.Start.Format(TS("1月", "Jan"))
			}
		}
		x := chart.NewBand(labels...).Padding(0.2, 0.1)
		xs := make([]float32, len(labels))
		for i := range xs {
			xs[i] = x.At(i)
		}
		// Independent axes keep spend visible even below one cent. Empty
		// periods still have valid ticks, but never get artificial bars.
		y := chart.NewLinear(0, float64(max(4, data.Peak))).Nice(4)
		y.Format = func(value float64) string { return formatCount(int(value)) }
		costPeak := cost.Peak
		if costPeak <= 0 {
			costPeak = 1
		}
		costY := chart.NewLinear(0, costPeak).Nice(4)
		ticks := y.Ticks(4)
		bottom := x.Ticks()
		width, _ := c.Size()
		if series.Period == usage.PeriodMonth && width < 800 {
			// Keep every day/hit target, but avoid colliding labels when narrow.
			bottom = nil
			for i, tick := range x.Ticks() {
				if i%2 == 0 || i == len(labels)-1 {
					bottom = append(bottom, tick)
				}
			}
		}
		inks := make([]mui.Color, len(data.Rows))
		for i, row := range data.Rows {
			inks[i] = usageModelInk(t, row.Key)
		}
		plotLabel := T("Token usage and estimated spend by day")
		if series.Period == usage.PeriodYear {
			plotLabel = T("Token usage and estimated spend by month")
		}
		chart.Plot(c, chart.Axes{
			Left: ticks, Right: costY.Ticks(4), Bottom: bottom,
			Label: func(_ chart.Side, tick chart.Tick) {
				mutedText(c, tick.Label, 9).NoWrap()
			},
		}, func(area mui.Element) {
			area.Label(T("Usage chart")).Role(mui.RoleGroup).Cursor(mui.CursorPointer)
			// Select tracks geometric pointer coordinates, even underneath a
			// popup. Ignore those choices until the pointer moves after closing
			// the currency menu; its closing click must not select a new date.
			guard := mui.Local(area, "currency-hover", func() usageChartHoverGuard { return usageChartHoverGuard{} })
			px, py, over := area.PointerPosition()
			released := false
			if currencyBusy {
				guard.blocked, guard.x, guard.y = true, px, py
			} else if guard.blocked && (px != guard.x || py != guard.y) {
				guard.blocked, released = false, true
			}
			describe := func(i int) string {
				point := series.Points[i]
				return usagePointTitle(point, series.Period) + ": " + usagePointSummary(point, data.pointCosts(i))
			}
			previousIndex := a.UsageChartIndex
			if released && over && area.Bounds().W > 0 {
				// Select already remembered the suppressed x. Recompute on the
				// first real move, even a vertical one at that same x; then let
				// Select handle keyboard navigation with its usual precedence.
				a.UsageChartIndex = chart.Nearest(xs, px/area.Bounds().W)
			}
			chart.Select(c, area, &a.UsageChartIndex, xs, describe)
			if guard.blocked && !area.Focused() {
				a.UsageChartIndex = previousIndex
				if index := usagePointIndex(series, a.UsageHover); index >= 0 {
					area.Value(describe(index))
				}
			}
			if index := a.UsageChartIndex; index >= 0 && a.UsageHover != series.Points[index].Key {
				a.UsageHover = series.Points[index].Key
				a.UsageRow = ""
			}
			area.Draw(func(p *mui.Painter, r mui.Rect) {
				for _, tick := range ticks {
					p.Line(r.X, chart.Y(r, tick.At), r.X+r.W, chart.Y(r, tick.At), 1, t.Border.Alpha(0.65))
				}
			})
			for i, point := range series.Points {
				c.Key(point.Key)
				// The entire pair is one selectable date, including empty slots
				// and the space above small bars. Each half has its own value.
				bar := chart.Rect(c, x.Band(i), chart.Span{Lo: 0, Hi: 1}).
					Label(usageBarLabel(point, series.Period)).Role(mui.RoleGroup).
					Value(usagePointSummary(point, data.pointCosts(i)))
				if a.UsageHover == point.Key {
					bar.Background(t.Accent.Alpha(0.08)).Radius(3)
				}
				bar.Children(func() {
					title := usagePointTitle(point, series.Period)
					usageStackBar(c, chart.Span{Lo: 0, Hi: 0.44}, Tf("Token usage: %s", title),
						usageSummaryLabel(point.Tokens), data.Stacks, i, y, inks)
					costLabel := "—"
					if len(cost.Totals) > i && cost.Totals[i] > 0 {
						costLabel = formatUsageMoney(cost.Totals[i], cost.Currency)
					}
					usageStackBar(c, chart.Span{Lo: 0.56, Hi: 1}, Tf("Estimated spend: %s", title),
						costLabel, cost.Stacks, i, costY, inks)
				})
			}
		}).FillWidth().Grow(1).MinHeight(0).Gap(8).Padding(6, 4, 4, 4).
			Label(plotLabel).Description(T("Left bars show tokens; right bars show estimated spend. Each color represents a model or a model group. The two axes use independent scales."))
	})
}

func usageStackBar(c *mui.Context, x chart.Span, label, value string, stacks [][]chart.Segment, index int, y chart.Linear, inks []mui.Color) {
	chart.Rect(c, x, chart.Span{Lo: 0, Hi: 1}).Label(label).Role(mui.RoleGroup).Value(value).
		Draw(func(p *mui.Painter, r mui.Rect) {
			for s, stack := range stacks {
				segment := stack[index]
				if segment.Hi <= segment.Lo {
					continue
				}
				hi, lo := y.At(segment.Hi), y.At(segment.Lo)
				p.Fill(mui.Rect{X: r.X, Y: chart.Y(r, hi), W: r.W, H: (hi - lo) * r.H}, inks[s], 0)
			}
		})
}

func (a *App) usageChartCurrencySelect(c *mui.Context) bool {
	t := c.Theme()
	sel := mui.SelectBase(c, &a.UsageChartCurrency)
	wasOpen := sel.Open()
	sel.Trigger.Width(76).Shrink(0).Gap(4).Padding(2, 6).Radius(5).
		Background(t.Surface).Border(1, t.Border).Label(T("Cost currency")).
		Tooltip(T("Show estimated spend in this currency without conversion.")).Children(func() {
		mui.Text(c, a.UsageChartCurrency).FontSize(10).Grow(1).SingleLine()
		expandArrow(c, true, 10)
	})
	sel.Popup(func(panel mui.Element) {
		panel.Width(96).Padding(4).Radius(8).Background(t.Background).Border(1, t.Border)
		mui.Scroll(c).MaxHeight(180).Children(func() {
			mui.Column(c).FillWidth().Gap(1).Children(func() {
				for _, cost := range a.usageChartCache.Costs {
					item := sel.Item(cost.Currency).Padding(5, 8).Radius(5).Label(cost.Currency)
					if item.Highlighted() {
						item.Background(t.SurfaceHover)
					}
					item.Children(func() { mui.Text(c, cost.Currency).FontSize(10).SingleLine() })
				}
			})
		})
	})
	return wasOpen || sel.Open() || sel.Trigger.Changed()
}
