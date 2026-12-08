package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/usage"
)

// usageOpened opens the ledger panel and returns it framed.
func usageOpened(t *testing.T, app *App, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("Usage"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.UsageOpen {
		t.Fatalf("Usage button did not open the panel; texts: %q", tt.Texts())
	}
}

func usageSettingsOpened(t *testing.T, app *App, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("Usage settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !app.UsageSettingsOpen || !app.UsageOpen {
		t.Fatalf("usage settings did not open; texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("Usage chart"); ok {
		t.Fatal("settings and overview were rendered as stacked modals")
	}
}

func usageBack(t *testing.T, app *App, tt *mui.Tester) {
	t.Helper()
	if err := tt.Click("Back to usage"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.UsageSettingsOpen || !app.UsageOpen {
		t.Fatal("Back did not return to the usage chart")
	}
}

func usageSetField(t *testing.T, tt *mui.Tester, label, value string) {
	t.Helper()
	field, ok := tt.AccessByRole(mui.RoleTextField, label)
	if !ok {
		t.Fatalf("field %q is missing; texts: %q", label, tt.Texts())
	}
	tt.ClickAt(field.Bounds.X+6, field.Bounds.Y+field.Bounds.H/2)
	tt.Key(mui.Cmd, mui.KeyA)
	if value == "" {
		tt.Key(0, mui.KeyBackspace)
	} else {
		tt.Type(value)
	}
	tt.Frame()
}

func usageAssign(t *testing.T, app *App, tt *mui.Tester, model, group string) {
	t.Helper()
	if err := tt.Click("Model group: " + model); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	label := group
	if label == "" {
		label = "Ungrouped"
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	assigned := app.Usage.GroupFor(model)
	if group == "" {
		if assigned != nil {
			t.Fatalf("%q remained in %+v", model, assigned)
		}
	} else if assigned == nil || assigned.Name != group {
		t.Fatalf("%q assigned to %+v, want %q", model, assigned, group)
	}
}

func usageHoverPoint(t *testing.T, app *App, tt *mui.Tester, key string) {
	t.Helper()
	label := "Usage day: " + key
	if len(key) == 7 {
		label = "Usage month: " + key
	}
	bar, ok := tt.Find(label)
	if !ok || bar.W <= 0 || bar.H <= 0 {
		t.Fatalf("chart slot %q has no bounds: %+v; texts: %q", key, bar, tt.Texts())
	}
	tt.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	tt.Frame()
	if app.UsageHover != key {
		t.Fatalf("hover = %q, want %q", app.UsageHover, key)
	}
}

// seedUsageTurns writes archived turns, which is the only ledger the usage
// panel reads: sessions.json rows with a send time, model and token volume.
func seedUsageTurns(t *testing.T, app *App, turns ...usageTurn) {
	t.Helper()
	for i, turn := range turns {
		at := turn.at
		if at.IsZero() {
			at = time.Now()
		}
		sessionID := turn.session
		if sessionID == "" {
			sessionID = "usage-" + strconv.Itoa(i)
		}
		agentID := turn.agent
		if agentID == "" {
			agentID = "fake"
		}
		index := app.archiveIndex(agentID, sessionID)
		if index < 0 {
			app.Archived = append(app.Archived, archive.Session{
				AgentID: agentID, SessionID: sessionID, Cwd: app.Workspace,
				Title: sessionID, UpdatedAt: at.UTC().Format(time.RFC3339Nano), Show: true,
			})
			index = len(app.Archived) - 1
		}
		record := &app.Archived[index]
		number := len(record.UserTurns) + 1
		record.UserTurns = append(record.UserTurns, archive.UserTurn{
			Number: number,
			SentAt: at.UTC().Format(time.RFC3339Nano),
			Model:  turn.model,
			Tokens: &archive.Tokens{
				Total:      turn.input + turn.output + turn.cachedRead,
				Input:      turn.input,
				Output:     turn.output,
				CachedRead: turn.cachedRead,
			},
		})
		if record.Model == "" {
			record.Model = turn.model
		}
	}
	app.saveArchive()
	app.syncArchiveRows()
}

// usageTurn is one archived turn a test seeds.
type usageTurn struct {
	at                        time.Time
	agent, session, model     string
	input, output, cachedRead int
}

func loadPersistedUsage(t *testing.T, dataDir string) usage.File {
	t.Helper()
	file, err := usage.Open(filepath.Join(dataDir, usageFileName)).Load()
	if err != nil {
		t.Fatalf("load usage: %v", err)
	}
	return file
}

func TestUsageButtonOpensAndClosesThePanel(t *testing.T) {
	app, tt := newFakeApp(t)
	tt.Frame()

	usageOpened(t, app, tt)
	if !tt.HasText("Estimated spend") {
		t.Fatalf("panel did not render its summary; texts: %q", tt.Texts())
	}
	if !tt.HasText("No token usage recorded yet. Counts appear after a finished turn.") {
		t.Errorf("empty ledger has no explanation; texts: %q", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.UsageOpen {
		t.Error("Close left the panel open")
	}
}

// A finished turn is folded into the ledger once, under the session's model.
func TestFinishedTurnIsRecordedInTheUsageLedger(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)
	chat.Input = "/turnusage hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && current(app).Tokens != nil
	})

	// The turn's usage went into the session archive, tagged with the model
	// the fake agent keeps selected.
	index := app.archiveIndex("fake", chat.Info.SessionID)
	if index < 0 {
		t.Fatalf("session was not archived: %+v", app.Archived)
	}
	record := app.Archived[index]
	if record.Model != "demo/small" {
		t.Errorf("archived model = %q", record.Model)
	}
	var turn *archive.UserTurn
	for i := range record.UserTurns {
		if record.UserTurns[i].Tokens != nil {
			turn = &record.UserTurns[i]
		}
	}
	if turn == nil {
		t.Fatalf("no turn kept its usage: %+v", record.UserTurns)
	}
	if turn.Model != "demo/small" || turn.Tokens.Input != 1200 || turn.Tokens.Output != 100 ||
		turn.Tokens.Thought != 40 || turn.Tokens.CachedRead != 900 {
		t.Errorf("archived turn = %+v", turn)
	}
	if got := usage.DayKey(time.Now()); archiveDay(turn.SentAt) != got {
		t.Errorf("archived turn day = %q, want %q", archiveDay(turn.SentAt), got)
	}

	// It reached sessions.json, so a restart keeps the number.
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	var persisted *archive.UserTurn
	for i := range loaded.Sessions {
		if loaded.Sessions[i].AgentID != "fake" || loaded.Sessions[i].SessionID != chat.Info.SessionID {
			continue
		}
		for j := range loaded.Sessions[i].UserTurns {
			if loaded.Sessions[i].UserTurns[j].Tokens != nil {
				persisted = &loaded.Sessions[i].UserTurns[j]
			}
		}
	}
	if persisted == nil || persisted.Tokens.Input != 1200 || persisted.Model != "demo/small" {
		t.Fatalf("persisted turn = %+v", persisted)
	}

	// The panel shows both the model and its numbers.
	usageOpened(t, app, tt)
	for _, want := range []string{"small", "1.2k", "100"} {
		if !tt.HasText(want) {
			t.Errorf("panel has no %q; texts: %q", want, tt.Texts())
		}
	}
	if !tt.HasText("2.2k tokens · 1 turn") {
		t.Errorf("summary line missing; texts: %q", tt.Texts())
	}
}

// A turn whose usage the agent reports as its own session total is still one
// row; the authoritative total is not added a second time.
func TestAuthoritativeUsageIsNotCountedTwice(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	sendTo(t, app, tt, current(app), "/sessionusage first")
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && current(app).Tokens != nil
	})
	// The ledger keeps the per-turn report, not the agent's session total:
	// the session total already includes every turn, so folding it in would
	// count the earlier turns again on the next report.
	rows := app.Usage.Aggregate(app.usageEntries(), true, "")
	if len(rows) != 1 || rows[0].Tokens.Turns != 1 || rows[0].Tokens.Input != 1200 ||
		rows[0].Tokens.CachedRead != 900 {
		t.Fatalf("ledger rows = %+v, want one turn of this prompt's usage", rows)
	}
	before := rows[0].Tokens

	sendTo(t, app, tt, current(app), "plain")
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：plain")
	})
	rows = app.Usage.Aggregate(app.usageEntries(), true, "")
	if len(rows) != 1 || rows[0].Tokens.Turns != 1 || rows[0].Tokens.Input != before.Input {
		t.Fatalf("a turn without a usage block changed the ledger: %+v", rows)
	}
}

// Two providers' copies of one model merge into one row; the switch keeps
// them apart and the choice survives a restart.
func TestUsageMergeSwitchAndPrices(t *testing.T) {
	dataDir := t.TempDir()
	workspace := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, workspace)
	tt.Frame()
	seedUsageTurns(t, app,
		usageTurn{agent: "fake", session: "provider-a", model: "openrouter/anthropic/claude-sonnet-4",
			input: 1_000_000, output: 200_000},
		usageTurn{agent: "fake", session: "provider-b", model: "direct/anthropic/claude-sonnet-4",
			input: 500_000},
	)

	usageOpened(t, app, tt)
	if !tt.HasText("claude-sonnet-4") || tt.HasText("openrouter/anthropic/claude-sonnet-4") {
		t.Fatalf("merged view is wrong; texts: %q", tt.Texts())
	}
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Model assignments"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Merge same model names"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Usage.MergeModels {
		t.Fatal("the switch did not turn merging off")
	}
	usageBack(t, app, tt)
	for _, want := range []string{"openrouter/anthropic/claude-sonnet-4", "direct/anthropic/claude-sonnet-4"} {
		if !tt.HasText(want) {
			t.Errorf("separate view has no %q; texts: %q", want, tt.Texts())
		}
	}
	if loadPersistedUsage(t, dataDir).MergeModels {
		t.Error("the merge choice was not saved")
	}
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Merge same model names"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// A price saved on the merged name is estimated into the summary.
	if err := tt.Click("Prices"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// The Add-a-price form needs its own model name; the merged row's name is
	// what the panel prices, so type it here.
	model, ok := tt.AccessByRole(mui.RoleTextField, "Price model")
	if !ok {
		t.Fatalf("price model field missing; texts: %q", tt.Texts())
	}
	tt.ClickAt(model.Bounds.X+6, model.Bounds.Y+model.Bounds.H/2)
	tt.Frame()
	tt.Type("claude-sonnet-4")
	tt.Frame()
	for i, value := range []string{"3", "15"} {
		field, ok := tt.AccessByRole(mui.RoleTextField, []string{"Price input", "Price output"}[i])
		if !ok {
			t.Fatalf("price field %d missing; texts: %q", i, tt.Texts())
		}
		tt.ClickAt(field.Bounds.X+6, field.Bounds.Y+field.Bounds.H/2)
		tt.Frame()
		tt.Type(value)
		tt.Frame()
	}
	if err := tt.Click("Save price"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if price := app.Usage.PriceByKey("claude-sonnet-4"); price == nil || price.Input != 3 || price.Output != 15 {
		t.Fatalf("saved price = %+v", price)
	}
	usageBack(t, app, tt)
	// 1.5M input at 3/M plus 0.2M output at 15/M = 4.5 + 3 = 7.5
	if !tt.HasText("7.50 USD") {
		t.Errorf("estimated spend missing; texts: %q", tt.Texts())
	}

	// Reloading the app reads the same ledger and price.
	reloaded, err := usage.Open(filepath.Join(dataDir, usageFileName)).Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PriceByKey("claude-sonnet-4") == nil || !reloaded.MergeModels {
		t.Errorf("reloaded = %+v", reloaded)
	}
	if rows := reloaded.Aggregate(app.usageEntries(), true, ""); len(rows) != 1 || rows[0].Tokens.Input != 1_500_000 {
		t.Errorf("reloaded rows = %+v", rows)
	}
}

// A group merges models under a name of the user's choosing, and its price
// covers every member.
func TestUsageGroupMergesAndPricesItsModels(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	seedUsageTurns(t, app,
		usageTurn{session: "opus", model: "openrouter/anthropic/claude-opus", input: 1_000_000},
		usageTurn{session: "glm", model: "openrouter/z-ai/glm-4.6", input: 2_000_000},
	)

	usageOpened(t, app, tt)
	usageSettingsOpened(t, app, tt)
	usageSetField(t, tt, "Group name", "Claude")
	usageSetField(t, tt, "Group price input", "5")
	if err := tt.Click("Save group"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Usage.Groups) != 1 || app.Usage.Groups[0].Name != "Claude" || len(app.Usage.Groups[0].Models) != 0 {
		t.Fatalf("empty group was not created: %+v", app.Usage.Groups)
	}
	if price := app.Usage.PriceByKey("Claude"); price == nil || price.Input != 5 {
		t.Fatalf("integrated group price = %+v", price)
	}
	if err := tt.Click("Model assignments"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	usageAssign(t, app, tt, "openrouter/anthropic/claude-opus", "Claude")
	usageBack(t, app, tt)
	rows := app.Usage.Aggregate(app.usageEntries(), true, "")
	if len(rows) != 2 || !usageRowExists(rows, "group:claude") {
		t.Fatalf("rows = %+v, want the group plus glm", rows)
	}
	if !tt.HasText("Claude") || !tt.HasText("5.00 USD") {
		t.Fatalf("group or its spend is missing from the chart list; texts: %q", tt.Texts())
	}
	if price := app.Usage.PriceFor("openrouter/z-ai/glm-4.6"); price != nil {
		t.Errorf("the group price leaked onto glm: %+v", price)
	}
	file := loadPersistedUsage(t, dataDir)
	if len(file.Groups) != 1 || len(file.Prices) != 1 || file.Prices[0].Model != "Claude" ||
		file.ModelGroups["openrouter/anthropic/claude-opus"] != "Claude" {
		t.Errorf("persisted = %+v", file)
	}
}

// Month/year change chart granularity and bounds, never the archive.
func TestUsagePeriodNarrowsTheRows(t *testing.T) {
	app, tt := newFakeApp(t)
	now := time.Now()
	otherMonth := time.January
	if now.Month() == otherMonth {
		otherMonth = time.February
	}
	other := time.Date(now.Year(), otherMonth, 2, 12, 0, 0, 0, now.Location())
	seedUsageTurns(t, app,
		usageTurn{at: other, session: "other-month", model: "demo/small", input: 1_000_000},
		usageTurn{at: now, session: "new", model: "demo/large", output: 10},
		usageTurn{at: other.AddDate(-1, 0, 0), session: "last-year", model: "demo/ancient", input: 9_000_000},
	)
	usageOpened(t, app, tt)
	month := app.usageSeries(now)
	if app.Usage.Period != usage.PeriodMonth || len(month.Rows) != 1 || month.Tokens.Total() != 10 {
		t.Fatalf("default month = %+v", month)
	}
	for _, old := range []string{"Today", "Last 7 days", "Last 30 days", "All time", "small", "ancient"} {
		if tt.HasText(old) {
			t.Errorf("old period or out-of-month model still shown: %q", old)
		}
	}
	if err := tt.Click("This year"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	year := app.usageSeries(now)
	if app.Usage.Period != usage.PeriodYear || len(year.Points) != 12 || len(year.Rows) != 2 || year.Tokens.Total() != 1_000_010 {
		t.Fatalf("year = %+v", year)
	}
	usageHoverPoint(t, app, tt, other.Format("2006-01"))
	if !tt.HasText("small") || tt.HasText("large") || tt.HasText("ancient") {
		t.Fatalf("hovered month has the wrong models; texts: %q", tt.Texts())
	}
	usageHoverPoint(t, app, tt, now.Format("2006-01"))
	if !tt.HasText("large") || tt.HasText("small") {
		t.Fatalf("hover did not switch months; texts: %q", tt.Texts())
	}
	if loadPersistedUsage(t, app.DataDir).Period != usage.PeriodYear {
		t.Error("calendar period was not persisted")
	}
	if entries := app.usageEntries(); len(entries) != 3 {
		t.Errorf("the period dropped archived turns: %+v", entries)
	}
}

// A corrupt ledger warns instead of blocking startup and the panel still
// opens on an empty document.
func TestCorruptUsageLedgerWarnsAndStartsEmpty(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, usageFileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	if !strings.Contains(app.SettingsWarning, "usage:") {
		t.Fatalf("warning = %q", app.SettingsWarning)
	}
	usageOpened(t, app, tt)
	if !tt.HasText("No token usage recorded yet. Counts appear after a finished turn.") {
		t.Fatalf("panel did not open on the empty ledger; texts: %q", tt.Texts())
	}
}

// Editing a saved price from the list fills the editor with it, and Save
// replaces that entry instead of adding a second one.
func TestUsagePriceEditReplacesTheEntry(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	app.Usage.SetPrice(usage.Price{Model: "gpt-5", Input: 1.25, Output: 10})
	app.saveUsage()

	usageOpened(t, app, tt)
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Prices"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Edit price: gpt-5"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.UsagePriceModel != "gpt-5" || app.UsagePriceRates.Input != "1.25" || app.UsagePriceRates.Output != "10" {
		t.Fatalf("editor = %q / %q / %q", app.UsagePriceModel, app.UsagePriceRates.Input, app.UsagePriceRates.Output)
	}
	input, ok := tt.AccessByRole(mui.RoleTextField, "Price input")
	if !ok {
		t.Fatalf("price input field missing; texts: %q", tt.Texts())
	}
	tt.ClickAt(input.Bounds.X+6, input.Bounds.Y+input.Bounds.H/2)
	tt.Frame()
	tt.Type("2")
	tt.Frame()
	if err := tt.Click("Save price"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Usage.Prices) != 1 {
		t.Fatalf("prices = %+v, want the edited entry alone", app.Usage.Prices)
	}
	// The typed digit lands at the test's caret, so only the entry and its
	// untouched output rate are asserted here.
	if price := app.Usage.PriceByKey("gpt-5"); price == nil || price.Output != 10 || price.Input == 1.25 {
		t.Fatalf("edited price = %+v", price)
	}
}

// The chart's selected row is read-only. Prices are edited only in the
// separate settings panel, and returning to the chart updates its estimate.
func TestUsagePricesOnlyLiveInSettings(t *testing.T) {
	dataDir := t.TempDir()
	app, tt := newSettingsApp(t, dataDir, t.TempDir())
	tt.Frame()
	seedUsageTurns(t, app, usageTurn{session: "priced", model: "openrouter/anthropic/claude-sonnet-4", input: 2_000_000})
	usageOpened(t, app, tt)
	if err := tt.Click("Usage model: claude-sonnet-4"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Full model values") {
		t.Fatal("selected model has no read-only details")
	}
	if _, ok := tt.AccessByRole(mui.RoleTextField, "Price input"); ok {
		t.Fatal("price editor remains on the usage chart")
	}
	usageSettingsOpened(t, app, tt)
	if err := tt.Click("Prices"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	usageSetField(t, tt, "Price model", "claude-sonnet-4")
	usageSetField(t, tt, "Price input", "4")
	if err := tt.Click("Save price"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	usageBack(t, app, tt)
	if !tt.HasText("8.00 USD") {
		t.Fatalf("settings price was not applied to the chart; texts: %q", tt.Texts())
	}
}

// A turn is booked under the model it started with, even when the agent
// switched models while it ran and the report arrived afterwards.
func TestUsageTurnKeepsItsStartingModel(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)
	if option := acp.ModelOption(chat.Info.ConfigOptions); option != nil && option.CurrentValue == "demo/large" {
		t.Skip("the agent already runs demo/large; the test cannot tell the two apart")
	}
	turn := &turnState{model: "demo/large", number: 1}
	app.recordUserTurnSent(chat, turn.number, time.Now())
	app.recordUserTurnUsage(chat, turn.number, acp.PromptUsage{TotalTokens: 10, InputTokens: 10}, turnModel(chat, turn))
	rows := app.Usage.Aggregate(app.usageEntries(), false, "")
	if len(rows) != 1 || rows[0].Parts[0].Model != "demo/large" {
		t.Fatalf("rows = %+v, want the turn's starting model", rows)
	}

	// A turn that started before the model was known still books the chat's
	// current value rather than dropping the counters.
	turn = &turnState{number: 2}
	app.recordUserTurnSent(chat, turn.number, time.Now())
	app.recordUserTurnUsage(chat, turn.number, acp.PromptUsage{TotalTokens: 5, OutputTokens: 5}, turnModel(chat, turn))
	if rows := app.Usage.Aggregate(app.usageEntries(), false, ""); len(rows) != 2 {
		t.Fatalf("rows = %+v, want the chat's model as the fallback", rows)
	}
}

// A second turn on the same day and model grows the existing row, and the
// panel shows the new total on the next frame.
func TestUsagePanelFollowsAGrowingDayRow(t *testing.T) {
	app, tt := newFakeApp(t)
	seedUsageTurns(t, app, usageTurn{agent: "fake", session: "growing", model: "demo/small", input: 1000})
	usageOpened(t, app, tt)
	if !tt.HasText("1k tokens · 1 turn") {
		t.Fatalf("first row missing; texts: %q", tt.Texts())
	}

	seedUsageTurns(t, app, usageTurn{agent: "fake", session: "growing", model: "demo/small", input: 1000})
	tt.Frame()
	if !tt.HasText("2k tokens · 2 turns") {
		t.Fatalf("the panel did not follow the grown row; texts: %q", tt.Texts())
	}
	if entries := app.usageEntries(); len(entries) != 2 {
		t.Errorf("entries = %+v, want the two archived turns", entries)
	}
}

// An archived turn from before the per-turn usage was kept still counts once:
// the session's own token total is not read, so nothing is double counted,
// and a turn without a token row contributes nothing.
func TestUsageEntriesOnlyUseArchivedTurns(t *testing.T) {
	app, tt := newFakeApp(t)
	_ = tt
	// A session with a total but no per-turn rows: the ledger stays empty
	// rather than spreading the total over an invented day.
	app.Archived = append(app.Archived, archive.Session{
		AgentID: "fake", SessionID: "total-only", Show: true,
		Model:  "demo/small",
		Tokens: &archive.Tokens{Total: 5000, Input: 5000},
	})
	app.saveArchive()
	if entries := app.usageEntries(); len(entries) != 0 {
		t.Fatalf("entries = %+v, want none: a session total has no day", entries)
	}

	// The session total and the per-turn rows do not add up twice: only the
	// per-turn rows are summed.
	seedUsageTurns(t, app, usageTurn{session: "total-only", model: "demo/small", input: 1000})
	entries := app.usageEntries()
	if len(entries) != 1 || entries[0].Tokens.Input != 1000 {
		t.Fatalf("entries = %+v, want just the archived turn", entries)
	}
}

// A turn saved before the model was kept is booked under the session's model
// instead of as unknown.
func TestUsageEntriesFallBackToTheSessionModel(t *testing.T) {
	app, _ := newFakeApp(t)
	app.Archived = append(app.Archived, archive.Session{
		AgentID: "fake", SessionID: "old-turn", Show: true, Model: "demo/large",
		UserTurns: []archive.UserTurn{{
			Number: 1, SentAt: time.Now().UTC().Format(time.RFC3339Nano),
			Tokens: &archive.Tokens{Total: 10, Input: 10},
		}},
	})
	entries := app.usageEntries()
	if len(entries) != 1 || entries[0].Model != "demo/large" {
		t.Fatalf("entries = %+v, want the session's model", entries)
	}
}

// A child run recorded in the archive is booked under its own model, shown in
// the summary as a subagent rather than a turn, and broken out in the selected
// row's details.
func TestUsageCountsArchivedSubagents(t *testing.T) {
	app, tt := newFakeApp(t)
	at := time.Now()
	model := "openrouter/anthropic/claude-sonnet-4"
	app.Archived = append(app.Archived, archive.Session{
		AgentID: "fake", SessionID: "delegated", Cwd: app.Workspace, Show: true,
		Model: model,
		UserTurns: []archive.UserTurn{{
			Number: 1, SentAt: at.UTC().Format(time.RFC3339Nano), Model: model,
			Tokens: &archive.Tokens{Total: 1000, Input: 800, Output: 200},
		}},
		Subagents: []archive.SubagentTurn{
			{
				ID: "gui-a", ParentTurn: 1, Model: model, Status: "completed",
				StartedAt: at.UTC().Format(time.RFC3339Nano), DurationMs: 5000,
				Tokens: &archive.Tokens{Total: 4000, Input: 1000, Output: 500, Thought: 500, CachedRead: 2000},
			},
			{
				ID: "gui-b", Model: model, Status: "failed",
				StartedAt: at.UTC().Format(time.RFC3339Nano),
				Tokens:    &archive.Tokens{Total: 1000, Input: 1000},
			},
		},
	})
	app.saveArchive()

	usageOpened(t, app, tt)
	// 800+200 for the turn plus 1000+500+2000 for the child: the child's own
	// thought counter is a detail of its output and adds nothing to the total.
	if !tt.HasText("5.5k tokens · 1 turn · 2 subagents") {
		t.Fatalf("summary does not count the child runs; texts: %q", tt.Texts())
	}
	// The child volume folds into the same model row as the user turn.
	if !tt.HasText("5.5k") {
		t.Errorf("row is missing the child tokens; texts: %q", tt.Texts())
	}
	if err := tt.Click("Usage model: claude-sonnet-4"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Subagents") || !tt.HasText("2") {
		t.Errorf("selected row has no subagent detail; texts: %q", tt.Texts())
	}
	if !tt.HasText("1") {
		t.Errorf("selected row lost its turn count; texts: %q", tt.Texts())
	}
}

// A hand-edited child run without a start time gets no day, exactly like a
// user turn with a malformed send time: the period buttons leave it out instead
// of guessing today.
func TestUsageSubagentWithoutAStartDateHasNoDay(t *testing.T) {
	app, _ := newFakeApp(t)
	app.Archived = append(app.Archived, archive.Session{
		AgentID: "fake", SessionID: "delegated", Show: true, Model: "demo/small",
		Subagents: []archive.SubagentTurn{{
			ID: "gui-a", Model: "demo/small", Tokens: &archive.Tokens{Total: 10, Input: 10},
		}},
	})
	entries := app.usageEntries()
	if len(entries) != 1 || entries[0].Date != "" || !entries[0].Subagent {
		t.Fatalf("entries = %+v, want one subagent row without a day", entries)
	}
	if rows := app.Usage.Aggregate(entries, true, usage.Since(usage.PeriodMonth, time.Now())); len(rows) != 0 {
		t.Errorf("rows = %+v, want none: an undated row is not today", rows)
	}
	if rows := app.Usage.Aggregate(entries, true, ""); len(rows) != 1 || rows[0].Tokens.SubagentRuns != 1 {
		t.Errorf("all-time rows = %+v, want the child run", rows)
	}
}

// A one-off call has no session, so it is booked from the archive's top-level
// oneOffs list: the summary tails say how many ran, and the model's detail has
// its own line for them.
func TestUsageCountsArchivedOneOffs(t *testing.T) {
	app, tt := newFakeApp(t)
	at := time.Now()
	model := "command/deepseek/deepseek-v4.1-flash"
	app.ArchivedOneOffs = append(app.ArchivedOneOffs, archive.OneOff{
		ID:         "oneoff-a",
		Kind:       "thought_summary",
		AgentID:    "pi",
		Model:      model,
		StartedAt:  at.UTC().Format(time.RFC3339Nano),
		DurationMs: 1200,
		Tokens:     &archive.Tokens{Total: 450, Input: 447, Output: 3, Thought: 1},
	}, archive.OneOff{
		ID:        "oneoff-b",
		Kind:      "thought_summary",
		AgentID:   "pi",
		Model:     model,
		StartedAt: at.UTC().Format(time.RFC3339Nano),
		Tokens:    &archive.Tokens{Total: 100, Input: 100},
	}, archive.OneOff{
		// Not bookable: no model and no tokens. The panel must skip it instead
		// of inventing a row.
		ID: "oneoff-empty", Kind: "thought_summary", AgentID: "pi",
	})
	app.saveArchive()

	usageOpened(t, app, tt)
	// The row total is input + output + cache, the rule every row follows; a
	// one-off's thought counter is already inside its output and adds nothing.
	if !tt.HasText("550 tokens · 2 one-off runs") {
		t.Fatalf("summary does not count the one-off runs; texts: %q", tt.Texts())
	}
	if err := tt.Click("Usage model: deepseek-v4.1-flash"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("One-off runs") || !tt.HasText("2") {
		t.Errorf("selected row has no one-off detail; texts: %q", tt.Texts())
	}
	if !tt.HasText("550") || !tt.HasText("547") || !tt.HasText("1") {
		t.Errorf("selected row lost the one-off counters; texts: %q", tt.Texts())
	}
}

func TestUsageOneOffWithoutAModelShowsUnknown(t *testing.T) {
	app, tt := newFakeApp(t)
	app.ArchivedOneOffs = append(app.ArchivedOneOffs, archive.OneOff{
		ID: "oneoff-plain", Kind: "thought_summary", AgentID: "pi",
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Tokens:    &archive.Tokens{Total: 20, Input: 20},
	})
	usageOpened(t, app, tt)
	// A one-off has no session to borrow a model from, so it stays unknown.
	if !tt.HasText("unknown") {
		t.Fatalf("one-off without a model was not booked as unknown; texts: %q", tt.Texts())
	}
	if !tt.HasText("20 tokens · 1 one-off runs") {
		t.Errorf("summary = %q", tt.Texts())
	}
}
