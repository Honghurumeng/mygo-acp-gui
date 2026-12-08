package usage

import "time"

// Series is one complete local calendar period, including empty chart slots.
// Rows and Tokens cover every model in the period, not just a rendered top N.
type Series struct {
	Period string
	Start  time.Time
	Points []Point
	Rows   []Bucket
	Tokens Tokens
}

// Point is one local day in a month series or one local month in a year series.
// Key is YYYY-MM-DD for a day and YYYY-MM for a month. Rows and Agents both
// cover every entry in this validated slot, independently of a rendered top N.
type Point struct {
	Key    string
	Start  time.Time
	Rows   []Bucket
	Agents []AgentBucket
	Tokens Tokens
}

// Series folds only canonical archive dates in the full current calendar
// month or year. It includes future slots in that period and never invents a
// date for an undated entry. All grouping and run-count rules come from
// Aggregate; there is no separate ledger or top-N truncation.
func (f File) Series(entries []Entry, period string, now time.Time) Series {
	period = NormalizePeriod(period)
	dateStart := periodDate(period, now)
	count := 12
	if period == PeriodMonth {
		count = dateStart.AddDate(0, 1, -1).Day()
	}
	series := Series{
		Period: period, Start: localDateStart(dateStart, now.Location()),
		Points: make([]Point, count),
	}
	for i := range series.Points {
		date := dateStart.AddDate(0, i, 0)
		key := date.Format("2006-01")
		if period == PeriodMonth {
			// Use civil dates for arithmetic and keys: some zones skip
			// midnight, so adding days to a local instant can drift.
			date = dateStart.AddDate(0, 0, i)
			key = DayKey(date)
		}
		series.Points[i] = Point{Key: key, Start: localDateStart(date, now.Location())}
	}

	kept := make([]Entry, 0, len(entries))
	byPoint := make([][]Entry, count)
	for _, entry := range entries {
		// Archive keys are civil dates, not UTC instants. Parse without
		// converting to local time, which could move them to another day.
		date, err := time.Parse(DateLayout, entry.Date)
		if err != nil || DayKey(date) != entry.Date || date.Year() != now.Year() {
			continue
		}
		index := int(date.Month()) - 1
		if period == PeriodMonth {
			if date.Month() != now.Month() {
				continue
			}
			index = date.Day() - 1
		}
		kept = append(kept, entry)
		byPoint[index] = append(byPoint[index], entry)
	}

	for i := range series.Points {
		point := &series.Points[i]
		point.Rows = f.Aggregate(byPoint[i], f.MergeModels, "")
		point.Agents = f.AggregateAgents(byPoint[i])
		point.Tokens = sumRows(point.Rows)
	}
	series.Rows = f.Aggregate(kept, f.MergeModels, "")
	series.Tokens = sumRows(series.Rows)
	return series
}

func sumRows(rows []Bucket) Tokens {
	var tokens Tokens
	for _, row := range rows {
		tokens.Add(row.Tokens)
	}
	return tokens
}
