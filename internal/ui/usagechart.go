package ui

import (
	"hash/fnv"
	"strconv"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/reed/acp-gui/internal/usage"
)

// A stable series order makes a group's color and stack position agree on
// every day/month. Every model is included, even those outside the hover
// table's top ten. This geometry is rebuilt only with the calendar series.
type usageChartData struct {
	Rows   []usage.Bucket
	Stacks [][]chart.Segment
	Peak   int
}

func buildUsageChartData(series usage.Series) usageChartData {
	data := usageChartData{Rows: series.Rows}
	indices := make(map[string]int, len(series.Rows))
	values := make([][]float64, len(series.Rows))
	for i, row := range series.Rows {
		indices[row.Key] = i
		values[i] = make([]float64, len(series.Points))
	}
	for i, point := range series.Points {
		data.Peak = max(data.Peak, point.Tokens.Total())
		for _, row := range point.Rows {
			values[indices[row.Key]][i] = float64(row.Tokens.Total())
		}
	}
	data.Stacks = chart.Stack(values, chart.StackStandard)
	return data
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
	labels := make([]string, len(series.Points))
	for i, point := range series.Points {
		labels[i] = strconv.Itoa(point.Start.Day())
		if series.Period == usage.PeriodYear {
			labels[i] = point.Start.Format(TS("1月", "Jan"))
		}
	}
	x := chart.NewBand(labels...).Padding(0.24, 0.12)
	xs := make([]float32, len(labels))
	for i := range xs {
		xs[i] = x.At(i)
	}
	// A tiny/empty period still has distinct integer ticks and no fake bars.
	y := chart.NewLinear(0, float64(max(4, data.Peak))).Nice(4)
	y.Format = func(value float64) string { return formatCount(int(value)) }
	ticks := y.Ticks(4)
	bottom := x.Ticks()
	width, _ := c.Size()
	if series.Period == usage.PeriodMonth && width < 800 {
		// Keep every day/hit target, but avoid colliding axis labels when narrow.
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
	plotLabel := T("Token usage by day")
	if series.Period == usage.PeriodYear {
		plotLabel = T("Token usage by month")
	}
	chart.Plot(c, chart.Axes{
		Left: ticks, Bottom: bottom,
		Label: func(_ chart.Side, tick chart.Tick) {
			mutedText(c, tick.Label, 9).NoWrap()
		},
	}, func(area mui.Element) {
		area.Label(T("Usage chart")).Role(mui.RoleGroup).Cursor(mui.CursorPointer)
		chart.Select(c, area, &a.UsageChartIndex, xs, func(i int) string {
			point := series.Points[i]
			return usagePointTitle(point, series.Period) + ": " + usageSummaryLabel(point.Tokens)
		})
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
			// The whole column is a named hit target, including zero-usage
			// dates and the space above a small bar. Draw only real tokens.
			bar := chart.Rect(c, x.Band(i), chart.Span{Lo: 0, Hi: 1}).
				Label(usageBarLabel(point, series.Period)).Role(mui.RoleGroup).
				Value(usageSummaryLabel(point.Tokens))
			if a.UsageHover == point.Key {
				bar.Background(t.Accent.Alpha(0.08)).Radius(3)
			}
			bar.Draw(func(p *mui.Painter, r mui.Rect) {
				for s, stack := range data.Stacks {
					segment := stack[i]
					if segment.Hi <= segment.Lo {
						continue
					}
					hi, lo := y.At(segment.Hi), y.At(segment.Lo)
					p.Fill(mui.Rect{X: r.X, Y: chart.Y(r, hi), W: r.W, H: (hi - lo) * r.H}, inks[s], 0)
				}
			})
		}
	}).FillWidth().Height(height).Shrink(0).Gap(8).Padding(6, 4, 4, 4).
		Label(plotLabel).Description(T("Each color represents a model or a model group."))
}
