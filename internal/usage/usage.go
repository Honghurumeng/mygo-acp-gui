// Package usage answers the usage panel: it folds the per-turn usage the
// session archive already keeps into rows per model, and stores the user's
// model prices and model groups.
//
// There is one ledger, and it is the archive. sessions.json records, for every
// turn this app saw, the local send time and the usage that turn reported
// (archive.UserTurn.Tokens/Model), one row per delegated child run that
// finished (archive.SubagentTurn) and one row per one-off call that ran outside
// every session (archive.OneOff). This package only sums those rows: it never
// talks to an agent and keeps no second copy of the numbers, so the panel shows
// exactly what the session history holds, offline and after a restart.
//
// Models are stored by their full ACP value ("openrouter/anthropic/claude")
// because that is what the agent reports. The same model behind several
// provider prefixes is merged by its bare name (the last path segment, with
// colon tags intact) unless the user grouped it under a name of their own.
// Groups always stay together; ungrouped models can also show their full
// values separately.
package usage

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// CurrentVersion is the schema version this build uses. Older files migrate to it.
const CurrentVersion = 2

// DateLayout is the day key used in the ledger and the panel's periods.
const DateLayout = "2006-01-02"

// The panel's calendar periods.
const (
	PeriodMonth = "month"
	PeriodYear  = "year"
)

// DayKey is the local day a time falls on.
func DayKey(t time.Time) string {
	return t.Format(DateLayout)
}

// NormalizePeriod accepts month and year; older or unknown values migrate to month.
func NormalizePeriod(period string) string {
	switch strings.TrimSpace(period) {
	case PeriodYear:
		return PeriodYear
	default:
		return PeriodMonth
	}
}

// Since is the first local day of the current calendar month or year.
// Series also applies the period's upper bound and validates archive dates.
func Since(period string, now time.Time) string {
	return DayKey(periodDate(period, now))
}

// periodDate represents local calendar components in UTC, not a local instant.
// Civil keys must not change when a zone skips midnight at a period boundary.
func periodDate(period string, now time.Time) time.Time {
	month := now.Month()
	if NormalizePeriod(period) == PeriodYear {
		month = time.January
	}
	return time.Date(now.Year(), month, 1, 0, 0, 0, 0, time.UTC)
}

func localDateStart(date time.Time, loc *time.Location) time.Time {
	year, month, day := date.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, loc)
	if DayKey(start) != DayKey(date) {
		// time.Date may choose the pre-transition offset for a nonexistent
		// midnight. The zone boundary is the first valid time of that day.
		_, next := start.ZoneBounds()
		if !next.IsZero() && DayKey(next.In(loc)) == DayKey(date) {
			return next.In(loc)
		}
	}
	return start
}

// Tokens is one turn's or one row's token volume. Input excludes the cache
// counters, matching ACP's per-turn Usage fields; Thought is the reasoning
// volume where the agent counted it. SubagentRuns counts the delegated child
// runs folded into these numbers: a child is not a user turn, so it is booked
// here instead of in Turns. OneOffRuns does the same for one-off calls that ran
// outside every session, such as a thinking-block summary.
//
// Thought is a detail, not an extra counter: the agents this app talks to count
// reasoning inside Output (pi sets `reasoning` next to an `output` it is already
// part of, ACP's draft Usage has no separate reasoning budget, and codex-acp
// maps `reasoningOutputTokens` out of `outputTokens`). Adding it again would
// double-book both the token total and the output-priced share of the cost, so
// Total and Cost use Output alone.
type Tokens struct {
	Turns        int `json:"turns,omitempty"`
	SubagentRuns int `json:"subagentRuns,omitempty"`
	OneOffRuns   int `json:"oneOffRuns,omitempty"`
	Input        int `json:"input,omitempty"`
	Output       int `json:"output,omitempty"`
	Thought      int `json:"thought,omitempty"`
	CachedRead   int `json:"cachedRead,omitempty"`
	CachedWrite  int `json:"cachedWrite,omitempty"`
}

// Total is every counter added: what one row's token column shows. Thought is
// left out because it is already inside Output.
func (t Tokens) Total() int {
	return t.Input + t.Output + t.CachedRead + t.CachedWrite
}

// Prompt is the input side of a turn: input plus cache reads and writes.
func (t Tokens) Prompt() int {
	return t.Input + t.CachedRead + t.CachedWrite
}

// Empty reports a volume with nothing to show. A turn that reported only
// zeros is dropped instead of stored as a real answer.
func (t Tokens) Empty() bool {
	return t.Total() == 0 && t.Turns == 0
}

// withTurn counts an entry as one turn. Each entry is one archived prompt, so
// the count comes from the rows, not from a caller-filled field.
func withTurn(t Tokens) Tokens {
	if t.Turns == 0 {
		t.Turns = 1
	}
	return t
}

// Add folds another volume into t.
func (t *Tokens) Add(other Tokens) {
	if t == nil {
		return
	}
	t.Turns += max(other.Turns, 0)
	t.SubagentRuns += max(other.SubagentRuns, 0)
	t.OneOffRuns += max(other.OneOffRuns, 0)
	t.Input += max(other.Input, 0)
	t.Output += max(other.Output, 0)
	t.Thought += max(other.Thought, 0)
	t.CachedRead += max(other.CachedRead, 0)
	t.CachedWrite += max(other.CachedWrite, 0)
}

// clean clamps a hand-edited or corrupt volume to zero.
func (t Tokens) clean() Tokens {
	return Tokens{
		Turns:        max(t.Turns, 0),
		SubagentRuns: max(t.SubagentRuns, 0),
		OneOffRuns:   max(t.OneOffRuns, 0),
		Input:        max(t.Input, 0),
		Output:       max(t.Output, 0),
		Thought:      max(t.Thought, 0),
		CachedRead:   max(t.CachedRead, 0),
		CachedWrite:  max(t.CachedWrite, 0),
	}
}

// Entry is one archived turn, as the panel sums it: the local day it was sent,
// the agent and model it ran with, and what it reported. The archive holds the
// same data (archive.UserTurn); this type is the package's input so it needs no
// dependency on the archive.
type Entry struct {
	Date    string
	AgentID string
	Model   string
	// Subagent marks a delegated child run instead of a user turn. It adds no
	// Turn, only SubagentRuns; its tokens are still booked under Model and
	// priced like any other volume.
	Subagent bool
	// OneOff marks a one-off task run (a thinking-block summary) instead of a
	// user turn. Like Subagent it adds OneOffRuns and no Turn, and its tokens
	// are booked under Model.
	OneOff bool
	Tokens Tokens
}

// Price is what one million tokens of a model cost, in the currency the user
// typed. An empty field is a free counter; the price is still useful for the
// counters that are filled in.
type Price struct {
	Model       string  `json:"model"`
	Input       float64 `json:"input,omitempty"`
	Output      float64 `json:"output,omitempty"`
	CachedRead  float64 `json:"cachedRead,omitempty"`
	CachedWrite float64 `json:"cachedWrite,omitempty"`
	Currency    string  `json:"currency,omitempty"`
}

// Cost is the price of a token volume. Output is priced alone: reasoning tokens
// are billed as output, and the agents this app reads already counted them
// there, so adding Thought would charge that share twice.
func (p Price) Cost(t Tokens) float64 {
	return (float64(t.Input)*p.Input +
		float64(t.CachedRead)*p.CachedRead +
		float64(t.CachedWrite)*p.CachedWrite +
		float64(t.Output)*p.Output) / 1_000_000
}

// Valid reports a named price with finite, nonnegative rates and at least one
// positive rate.
func (p Price) Valid() bool {
	if strings.TrimSpace(p.Model) == "" {
		return false
	}
	hasRate := false
	for _, rate := range [...]float64{p.Input, p.Output, p.CachedRead, p.CachedWrite} {
		if rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
			return false
		}
		hasRate = hasRate || rate > 0
	}
	return hasRate
}

func (p Price) clean() Price {
	clean := func(v float64) float64 {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		return v
	}
	currency := strings.ToUpper(strings.TrimSpace(p.Currency))
	if currency == "" {
		currency = "USD"
	}
	return Price{
		Model:       strings.TrimSpace(p.Model),
		Input:       clean(p.Input),
		Output:      clean(p.Output),
		CachedRead:  clean(p.CachedRead),
		CachedWrite: clean(p.CachedWrite),
		Currency:    currency,
	}
}

// Group is a user-chosen name for models that should share one row.
//
// A model matches a token when the token is the full value, the bare model
// name (including tags), a slash-delimited path tail, or a prefix ending in *
// (for example "claude-*"). Matching ignores case.
type Group struct {
	Name   string   `json:"name"`
	Models []string `json:"models"`
}

// File is the on-disk document: the panel's prices, groups and display mode.
// The numbers themselves live in the session archive; this file holds only
// what the user set.
type File struct {
	Version int `json:"version"`
	// Prices are keyed by the name in Model: a full model value, a bare model
	// name, or a group name. A full value wins over the group, which wins
	// over the bare name, so a provider can be priced on its own.
	Prices []Price `json:"prices,omitempty"`
	// Groups merge models under names of the user's choosing in either mode.
	Groups []Group `json:"groups,omitempty"`
	// ModelGroups explicitly assigns full model values to groups. Keys are
	// trimmed and lowercased; an empty value keeps a model ungrouped even if
	// a legacy Groups.Models pattern matches it.
	ModelGroups map[string]string `json:"modelGroups,omitempty"`
	// MergeModels controls only ungrouped models: bare names when true, full
	// values when false. It defaults to true for a file predating the field.
	MergeModels bool `json:"mergeModels"`
	// Period is the panel's last selected period.
	Period string `json:"period,omitempty"`
}

// defaultFile is the document a missing file decodes to.
func defaultFile() File {
	return File{Version: CurrentVersion, MergeModels: true, Period: PeriodMonth}
}

// Provider is the first supplier path segment. Slashes take precedence over
// colons: only values without a slash use the first colon as a legacy provider
// separator. An empty supplier segment returns "".
func Provider(model string) string {
	model = strings.TrimSpace(model)
	idx := strings.IndexByte(model, '/')
	if idx < 0 {
		idx = strings.IndexByte(model, ':')
	}
	if idx > 0 {
		return model[:idx]
	}
	return ""
}

// Leaf is the complete model ID, including colon tags. Slash-qualified values
// drop everything through the last slash; otherwise the first colon is the
// legacy provider separator ("openai:gpt-5"). A bare "model:tag" is ambiguous
// and follows that same colon-only rule. An empty suffix keeps the trimmed value.
func Leaf(model string) string {
	model = strings.TrimSpace(model)
	idx := strings.LastIndexByte(model, '/')
	if idx < 0 {
		idx = strings.IndexByte(model, ':')
	}
	if idx >= 0 && idx+1 < len(model) {
		return model[idx+1:]
	}
	return model
}

// matches reports whether model belongs to a group token.
func matches(model, token string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	token = strings.ToLower(strings.TrimSpace(token))
	if model == "" || token == "" {
		return false
	}
	leaf := Leaf(model)
	if strings.HasSuffix(token, "*") {
		prefix := strings.TrimSuffix(token, "*")
		return strings.HasPrefix(model, prefix) || strings.HasPrefix(leaf, prefix)
	}
	if model == token || leaf == token {
		return true
	}
	// A token may carry a slash-delimited path tail: "anthropic/claude" matches
	// "openrouter/anthropic/claude". Colons inside the model ID are not boundaries;
	// colon-only provider values already matched their complete leaf above.
	return strings.HasSuffix(model, "/"+token)
}

// GroupIndex finds a group name case-insensitively, or returns -1.
func (f File) GroupIndex(name string) int {
	name = singleLine(name)
	if name == "" {
		return -1
	}
	for i := range f.Groups {
		if strings.EqualFold(singleLine(f.Groups[i].Name), name) {
			return i
		}
	}
	return -1
}

func modelKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

// modelAssignment also tolerates unsanitized callers. A canonical key wins
// over aliases; otherwise the lexicographically first raw key wins, just as
// in Sanitize. The usual normalized lookup is constant-time.
func (f File) modelAssignment(model string) (string, bool) {
	key := modelKey(model)
	if key == "" {
		return "", false
	}
	if name, ok := f.ModelGroups[key]; ok {
		return name, true
	}
	var first, name string
	found := false
	for raw, group := range f.ModelGroups {
		if modelKey(raw) == key && (!found || raw < first) {
			first, name, found = raw, group, true
		}
	}
	return name, found
}

// GroupFor resolves an explicit assignment first, then the first legacy
// pattern match. An empty or dangling explicit assignment means ungrouped;
// it never falls back to a wildcard.
func (f File) GroupFor(model string) *Group {
	if name, assigned := f.modelAssignment(model); assigned {
		if index := f.GroupIndex(name); index >= 0 {
			return &f.Groups[index]
		}
		return nil
	}
	for i := range f.Groups {
		if singleLine(f.Groups[i].Name) == "" {
			continue
		}
		for _, token := range f.Groups[i].Models {
			if matches(model, token) {
				return &f.Groups[i]
			}
		}
	}
	return nil
}

// AssignModel records an assignment for one full model value, not its leaf or
// a pattern. An empty destination explicitly ungroups it. Invalid input or
// an unknown group leaves the file unchanged.
func (f *File) AssignModel(model, groupName string) bool {
	if f == nil {
		return false
	}
	key := modelKey(model)
	if key == "" {
		return false
	}
	name := singleLine(groupName)
	if name != "" {
		index := f.GroupIndex(name)
		if index < 0 {
			return false
		}
		name = singleLine(f.Groups[index].Name)
	}
	if f.ModelGroups == nil {
		f.ModelGroups = make(map[string]string)
	}
	// Remove noncanonical aliases too, so a reassignment cannot be undone
	// by later sanitation of a hand-edited map.
	for raw := range f.ModelGroups {
		if modelKey(raw) == key {
			delete(f.ModelGroups, raw)
		}
	}
	f.ModelGroups[key] = name
	return true
}

// PriceKey is the name a price typed for model is saved under: its group's
// name when it belongs to one, otherwise its bare model name with tags intact.
func (f File) PriceKey(model string) string {
	if group := f.GroupFor(model); group != nil {
		return group.Name
	}
	return Leaf(model)
}

// PriceByKey finds a price by its exact saved name.
func (f File) PriceByKey(key string) *Price {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	for i := range f.Prices {
		if strings.EqualFold(strings.TrimSpace(f.Prices[i].Model), key) {
			price := f.Prices[i]
			return &price
		}
	}
	return nil
}

// PriceFor is the price that applies to a full model value: its own price
// first, then its group's, then its intact bare model name's. Saved price keys
// are matched literally, not parsed again as model values.
func (f File) PriceFor(model string) *Price {
	if price := f.PriceByKey(model); price != nil {
		return price
	}
	if key := f.PriceKey(model); key != "" && !strings.EqualFold(key, model) {
		if price := f.PriceByKey(key); price != nil {
			return price
		}
	}
	bare := Leaf(model)
	if bare != "" && !strings.EqualFold(bare, model) {
		return f.PriceByKey(bare)
	}
	return nil
}

// Costs is the estimated spend of the given rows, one entry per currency.
// Every full model value in a row is priced on its own, so a merged row whose
// providers charge differently still adds up right.
func (f File) Costs(buckets []Bucket) []Cost {
	totals := make(map[string]float64, 2)
	for _, bucket := range buckets {
		for currency, amount := range f.costsOf(bucket) {
			totals[currency] += amount
		}
	}
	return costsFrom(totals)
}

// costsOf is one row's spend per currency.
func (f File) costsOf(bucket Bucket) map[string]float64 {
	totals := make(map[string]float64, 2)
	for _, part := range bucket.Parts {
		price := f.PriceFor(part.Model)
		if price == nil || !price.Valid() {
			continue
		}
		totals[price.CleanCurrency()] += price.Cost(part.Tokens)
	}
	return totals
}

// CostLabel is the row's spend as the panel prints it, one amount per
// currency. An empty result means no price covers the row.
func (f File) CostLabel(bucket Bucket) []Cost {
	return costsFrom(f.costsOf(bucket))
}

// CleanCurrency is the price's currency with the default filled in.
func (p Price) CleanCurrency() string {
	if currency := strings.ToUpper(strings.TrimSpace(p.Currency)); currency != "" {
		return currency
	}
	return "USD"
}

// Cost is one currency's spend.
type Cost struct {
	Amount   float64
	Currency string
}

func costsFrom(totals map[string]float64) []Cost {
	costs := make([]Cost, 0, len(totals))
	for currency, amount := range totals {
		if amount <= 0 {
			continue
		}
		costs = append(costs, Cost{Amount: amount, Currency: currency})
	}
	sort.Slice(costs, func(i, j int) bool { return costs[i].Currency < costs[j].Currency })
	return costs
}

// Part is one full model value inside a row, with the volume it burned.
type Part struct {
	Model  string `json:"model"`
	Tokens Tokens `json:"tokens"`
}

// Bucket is one row of the panel: a merged model name, or a full model value
// when the panel shows providers separately.
type Bucket struct {
	// Label is the row's text: a group name, a bare model name or the full
	// model value.
	Label string
	// Key is the row's identity for selection.
	Key string
	// PriceKey is the name a price typed on this row is saved under.
	PriceKey string
	Tokens   Tokens
	// Parts lists the full model values the row covers, largest first.
	Parts []Part
}

// Aggregate folds archived turns into rows, always honoring custom groups.
// merge controls only ungrouped models: bare names when true, full values
// otherwise. since is the oldest day to keep, empty for all. Use Series for
// validated dates and both bounds of a calendar period.
func (f File) Aggregate(entries []Entry, merge bool, since string) []Bucket {
	buckets := make(map[string]*Bucket, len(entries))
	var order []string
	parts := make(map[string]map[string]int) // bucket key -> model index in Parts
	for _, day := range entries {
		if day.Tokens.Empty() {
			continue
		}
		if since != "" && day.Date < since {
			continue
		}
		model := strings.TrimSpace(day.Model)
		if model == "" {
			model = "unknown"
		}
		label, key := model, "full:"+strings.ToLower(model)
		priceKey := model
		if group := f.GroupFor(model); group != nil {
			label, key = group.Name, "group:"+strings.ToLower(group.Name)
			priceKey = group.Name
		} else if merge {
			label, key = Leaf(model), "model:"+strings.ToLower(Leaf(model))
			priceKey = label
		}
		bucket := buckets[key]
		if bucket == nil {
			bucket = &Bucket{Label: label, Key: key, PriceKey: priceKey}
			buckets[key] = bucket
			order = append(order, key)
			parts[key] = make(map[string]int)
		}
		// A child run is volume, not a turn: it grows the counters and the
		// subagent count, never Turns. A one-off call is the same shape for
		// OneOffRuns. Everything else stays as it was, so either kind's tokens
		// land in the same row as the parent's model of that name.
		volume := day.Tokens
		switch {
		case day.Subagent:
			volume.Turns = 0
			if volume.SubagentRuns == 0 {
				volume.SubagentRuns = 1
			}
		case day.OneOff:
			volume.Turns = 0
			if volume.OneOffRuns == 0 {
				volume.OneOffRuns = 1
			}
		default:
			volume = withTurn(volume)
		}
		bucket.Tokens.Add(volume)
		if idx, ok := parts[key][model]; ok {
			bucket.Parts[idx].Tokens.Add(volume)
		} else {
			parts[key][model] = len(bucket.Parts)
			bucket.Parts = append(bucket.Parts, Part{Model: model, Tokens: volume})
		}
	}
	rows := make([]Bucket, 0, len(order))
	for _, key := range order {
		bucket := buckets[key]
		sort.SliceStable(bucket.Parts, func(i, j int) bool {
			if bucket.Parts[i].Tokens.Total() != bucket.Parts[j].Tokens.Total() {
				return bucket.Parts[i].Tokens.Total() > bucket.Parts[j].Tokens.Total()
			}
			return bucket.Parts[i].Model < bucket.Parts[j].Model
		})
		rows = append(rows, *bucket)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Tokens.Total() != rows[j].Tokens.Total() {
			return rows[i].Tokens.Total() > rows[j].Tokens.Total()
		}
		if rows[i].Label != rows[j].Label {
			return strings.ToLower(rows[i].Label) < strings.ToLower(rows[j].Label)
		}
		return rows[i].Key < rows[j].Key
	})
	return rows
}

// SetPrice adds or replaces the price saved under p.Model.
func (f *File) SetPrice(price Price) {
	price = price.clean()
	if !price.Valid() {
		return
	}
	for i := range f.Prices {
		if strings.EqualFold(strings.TrimSpace(f.Prices[i].Model), price.Model) {
			f.Prices[i] = price
			return
		}
	}
	f.Prices = append(f.Prices, price)
}

// RemovePrice drops the price saved under key, reporting whether one went.
func (f *File) RemovePrice(key string) bool {
	for i := range f.Prices {
		if strings.EqualFold(strings.TrimSpace(f.Prices[i].Model), strings.TrimSpace(key)) {
			f.Prices = append(f.Prices[:i], f.Prices[i+1:]...)
			return true
		}
	}
	return false
}

// SetGroup adds a named group (possibly empty), or replaces the group at a
// valid index. Renaming migrates explicit memberships and its exact price key.
// Empty or duplicate names leave the file unchanged.
func (f *File) SetGroup(index int, group Group) {
	if f == nil {
		return
	}
	group = CleanGroup(group)
	if group.Name == "" {
		return
	}
	if existing := f.GroupIndex(group.Name); existing >= 0 && existing != index {
		return
	}
	if index >= 0 && index < len(f.Groups) {
		oldName := singleLine(f.Groups[index].Name)
		f.Groups[index] = group
		if oldName != "" {
			for model, name := range f.ModelGroups {
				if strings.EqualFold(singleLine(name), oldName) {
					f.ModelGroups[model] = group.Name
				}
			}
			if price := f.PriceByKey(oldName); price != nil {
				for f.RemovePrice(oldName) {
				}
				price.Model = group.Name
				// Prices share a key namespace with full model values. If the
				// destination already has a price, preserve it rather than
				// overwrite a potentially unrelated model's rate.
				if f.PriceByKey(group.Name) == nil {
					f.SetPrice(*price)
				}
			}
		}
		return
	}
	f.Groups = append(f.Groups, group)
}

// RemoveGroup drops a group and only its exact price key. Its explicitly
// assigned models remain explicitly ungrouped, overriding other patterns.
func (f *File) RemoveGroup(index int) bool {
	if f == nil || index < 0 || index >= len(f.Groups) {
		return false
	}
	name := singleLine(f.Groups[index].Name)
	f.Groups = append(f.Groups[:index], f.Groups[index+1:]...)
	if name != "" {
		for model, groupName := range f.ModelGroups {
			if strings.EqualFold(singleLine(groupName), name) {
				f.ModelGroups[model] = ""
			}
		}
		for f.RemovePrice(name) {
		}
	}
	return true
}

// CleanGroup trims a group's name and tokens and drops empty tokens.
func CleanGroup(group Group) Group {
	out := Group{Name: singleLine(group.Name)}
	seen := make(map[string]bool, len(group.Models))
	for _, token := range group.Models {
		token = singleLine(token)
		if token == "" {
			continue
		}
		key := strings.ToLower(token)
		if seen[key] {
			continue
		}
		seen[key] = true
		out.Models = append(out.Models, token)
	}
	return out
}

// SplitModels reads the group editor's text: tokens separated by commas or
// new lines.
func SplitModels(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	})
	return CleanGroup(Group{Models: fields}).Models
}

func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// Sanitize clamps and deduplicates the document, dropping rows it cannot
// keep. It reports what it dropped so the caller can warn instead of failing
// startup.
func (f *File) Sanitize() error {
	var problems []error
	if f.Version < CurrentVersion {
		f.Version = CurrentVersion
	}
	f.Period = NormalizePeriod(f.Period)

	prices := make([]Price, 0, len(f.Prices))
	seenPrices := make(map[string]int, len(f.Prices))
	for _, price := range f.Prices {
		price = price.clean()
		if !price.Valid() {
			continue
		}
		key := strings.ToLower(price.Model)
		if at, ok := seenPrices[key]; ok {
			prices[at] = price
			continue
		}
		seenPrices[key] = len(prices)
		prices = append(prices, price)
	}
	sort.SliceStable(prices, func(i, j int) bool {
		return strings.ToLower(prices[i].Model) < strings.ToLower(prices[j].Model)
	})
	if len(prices) == 0 {
		prices = nil
	}
	f.Prices = prices

	groups := make([]Group, 0, len(f.Groups))
	for _, group := range f.Groups {
		group = CleanGroup(group)
		if group.Name == "" {
			problems = append(problems, errors.New("usage: ignoring a model group without a name"))
			continue
		}
		duplicate := false
		for _, existing := range groups {
			if strings.EqualFold(existing.Name, group.Name) {
				duplicate = true
				break
			}
		}
		if duplicate {
			problems = append(problems, fmt.Errorf("usage: ignoring duplicate model group %q", group.Name))
			continue
		}
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		groups = nil
	}
	f.Groups = groups

	// Sorting makes case/whitespace collisions independent of map iteration.
	// Prefer an already canonical key, then the first raw key lexically.
	keys := make([]string, 0, len(f.ModelGroups))
	for key := range f.ModelGroups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	assignments := make(map[string]string, len(keys))
	for _, raw := range keys {
		key := modelKey(raw)
		if key == "" {
			problems = append(problems, errors.New("usage: ignoring a model assignment without a model"))
			continue
		}
		_, duplicate := assignments[key]
		_, canonical := f.ModelGroups[key]
		if duplicate || (raw != key && canonical) {
			problems = append(problems, fmt.Errorf("usage: ignoring duplicate model assignment %q", raw))
			continue
		}
		name := singleLine(f.ModelGroups[raw])
		if name != "" {
			if index := f.GroupIndex(name); index >= 0 {
				name = f.Groups[index].Name
			} else {
				problems = append(problems, fmt.Errorf("usage: model %q refers to unknown group %q; leaving it ungrouped", key, name))
				name = ""
			}
		}
		assignments[key] = name
	}
	if len(assignments) == 0 {
		assignments = nil
	}
	f.ModelGroups = assignments
	return errors.Join(problems...)
}

// Store reads and writes one usage file. A nil Store or an empty path is a
// no-op, which keeps tests and portable runs free of side effects.
type Store struct {
	mu   sync.Mutex
	path string
}

// Open returns a store for path. The file is not read until Load.
func Open(path string) *Store {
	return &Store{path: strings.TrimSpace(path)}
}

// Path is the file location, empty when persistence is off.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load reads the document. A missing file is not an error: it returns an
// empty ledger with the defaults. A corrupt file also returns an empty
// document plus an error, so the caller can warn and start over.
func (s *Store) Load() (File, error) {
	file := defaultFile()
	if s == nil || s.path == "" {
		return file, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return file, nil
		}
		return file, fmt.Errorf("usage: read %s: %w", s.path, err)
	}
	return decode(data)
}

// rawFile separates the fields whose absence has a meaning (merge defaults
// on) from the ones Sanitize already fixes.
type rawFile struct {
	Version     int               `json:"version"`
	Days        json.RawMessage   `json:"days"`
	Prices      []Price           `json:"prices"`
	Groups      []Group           `json:"groups"`
	ModelGroups map[string]string `json:"modelGroups"`
	MergeModels *bool             `json:"mergeModels"`
	Period      string            `json:"period"`
}

func decode(data []byte) (File, error) {
	file := defaultFile()
	var raw rawFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return file, fmt.Errorf("usage: invalid JSON: %w", err)
	}
	file.Version = raw.Version
	// A file from before the archive became the ledger may still carry a
	// "days" list. Those rows are left alone: the archive replays the same
	// usage, and importing both would count it twice.
	_ = raw.Days
	file.Prices = raw.Prices
	file.Groups = raw.Groups
	file.ModelGroups = raw.ModelGroups
	file.MergeModels = raw.MergeModels == nil || *raw.MergeModels
	file.Period = NormalizePeriod(raw.Period)
	problem := file.Sanitize()
	if raw.Version > CurrentVersion {
		problem = errors.Join(problem,
			fmt.Errorf("usage: version %d is newer than %d; unknown fields are ignored", raw.Version, CurrentVersion))
	}
	return file, problem
}

// Save writes the document atomically. Parent directories are created as
// needed and the file is mode 0600 because it records model usage and prices.
func (s *Store) Save(file File) error {
	if s == nil || s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Sanitize upgrades older schemas but retains newer version numbers, so
	// subsequent loads still warn that this build cannot preserve unknown fields.
	// Sanitize drops hand-edited rows; the caller shows its warning when it
	// comes from Load, so a warning the user already saw is not repeated by
	// a write.
	_ = file.Sanitize()
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("usage: encode: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("usage: create data directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".usage-*.json")
	if err != nil {
		return fmt.Errorf("usage: create temporary file: %w", err)
	}
	name := tmp.Name()
	remove := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		remove()
		return fmt.Errorf("usage: write temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		remove()
		return fmt.Errorf("usage: sync temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("usage: close temporary file: %w", err)
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("usage: chmod temporary file: %w", err)
	}
	if err := os.Rename(name, s.path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("usage: replace %s: %w", s.path, err)
	}
	return nil
}
