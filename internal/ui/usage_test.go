package ui

import (
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/archive"
)

func TestSessionUsageAccumulates(t *testing.T) {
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

	chat = current(app)
	if chat.Usage != nil {
		t.Errorf("context usage should be absent, got %+v", chat.Usage)
	}
	usage := chat.Tokens
	if usage.TotalTokens != 2200 || usage.InputTokens != 1200 || usage.OutputTokens != 100 ||
		usage.ThoughtTokens != 40 || usage.CachedReadTokens != 900 {
		t.Errorf("session usage = %+v", usage)
	}
	// The turn reported tokens but no context window, so the chip carries
	// the session total alone.
	if !tt.HasText("Context usage: 2.2k") {
		t.Errorf("context chip does not carry the session total; texts: %q", tt.Texts())
	}

	// The next turn adds to the same total instead of replacing it.
	chat.Input = "/turnusage again"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && current(app).Tokens.TotalTokens == 4400
	})
	usage = current(app).Tokens
	if usage.InputTokens != 2400 || usage.OutputTokens != 200 || usage.ThoughtTokens != 80 ||
		usage.CachedReadTokens != 1800 {
		t.Errorf("accumulated usage = %+v", usage)
	}
	if !tt.HasText("Context usage: 4.4k") {
		t.Errorf("accumulated session total not on the chip; texts: %q", tt.Texts())
	}

	// A turn without a usage block leaves the total and the caption alone.
	chat.Input = "plain"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：plain")
	})
	if usage := current(app).Tokens; usage == nil || usage.TotalTokens != 4400 {
		t.Errorf("total changed by a turn without usage: %+v", usage)
	}
	if !tt.HasText("Context usage: 12% · 4.4k") {
		t.Errorf("session total lost after a turn without usage; texts: %q", tt.Texts())
	}

	index := app.archiveIndex("fake", chat.Info.SessionID)
	if index < 0 {
		t.Fatalf("session was not archived: %+v", app.Archived)
	}
	archived := app.Archived[index].Tokens
	if archived == nil || archived.Total != 4400 || archived.Input != 2400 ||
		archived.Output != 200 || archived.Thought != 80 || archived.CachedRead != 1800 {
		t.Fatalf("archived tokens = %+v", archived)
	}
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	var persisted *archive.Tokens
	for i := range loaded.Sessions {
		if loaded.Sessions[i].AgentID == "fake" && loaded.Sessions[i].SessionID == chat.Info.SessionID {
			persisted = loaded.Sessions[i].Tokens
			break
		}
	}
	if persisted == nil || persisted.Total != 4400 || persisted.CachedRead != 1800 {
		t.Fatalf("persisted tokens = %+v", loaded.Sessions)
	}
}

func TestSavedSessionRestoresSessionTokens(t *testing.T) {
	app, tt := newFakeApp(t)
	index := app.archiveIndex("fake", "fake-history")
	if index < 0 {
		t.Fatal("fake history is missing from the archive")
	}
	app.Archived[index].Tokens = &archive.Tokens{
		Total: 4400, Input: 2400, Output: 200, Thought: 80, CachedRead: 1800,
	}
	app.saveArchive()

	tt.Frame()
	if err := tt.Click("Open saved session: Fake history"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		chat := app.activeChat()
		return chat != nil && chat.Connected && chat.Info.SessionID == "fake-history" && !chat.replaying
	})
	chat := app.activeChat()
	if usage := chat.Tokens; usage == nil || usage.TotalTokens != 4400 || usage.PromptTokens() != 4200 {
		t.Fatalf("restored tokens = %+v, want 4400 total / 4200 prompt", usage)
	}
	if !tt.HasText("Context usage: 4.4k") {
		t.Errorf("restored session total not on the chip; texts: %q", tt.Texts())
	}
}

func TestContextUsagePersistsInArchive(t *testing.T) {
	app, tt := newFakeApp(t)
	chat := connectTab(t, app, tt)
	sendTo(t, app, tt, chat, "remember the context")
	waitFor(t, app, tt, func() bool {
		return !chat.Streaming && chat.Usage != nil
	})

	index := app.archiveIndex("fake", chat.Info.SessionID)
	if index < 0 {
		t.Fatalf("session was not archived: %+v", app.Archived)
	}
	usage := app.Archived[index].Usage
	if usage == nil || usage.Used != 1200 || usage.Size != 10000 {
		t.Fatalf("archived usage = %+v, want 1200/10000", usage)
	}
	if usage.Cost == nil || usage.Cost.Amount != 0.0012 || usage.Cost.Currency != "USD" {
		t.Fatalf("archived cost = %+v", usage.Cost)
	}

	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	var persisted *archive.Session
	for i := range loaded.Sessions {
		if loaded.Sessions[i].AgentID == "fake" && loaded.Sessions[i].SessionID == chat.Info.SessionID {
			persisted = &loaded.Sessions[i]
			break
		}
	}
	if persisted == nil || persisted.Usage == nil || persisted.Usage.Used != 1200 ||
		persisted.Usage.Size != 10000 || persisted.Usage.Cost == nil {
		t.Fatalf("persisted usage = %+v", loaded.Sessions)
	}
}

func TestSavedSessionRestoresContextUsage(t *testing.T) {
	app, tt := newFakeApp(t)
	index := app.archiveIndex("fake", "fake-history")
	if index < 0 {
		t.Fatal("fake history is missing from the archive")
	}
	app.Archived[index].Usage = &archive.Usage{Used: 1200, Size: 10000}
	app.saveArchive()

	tt.Frame()
	if err := tt.Click("Open saved session: Fake history"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		chat := app.activeChat()
		return chat != nil && chat.Connected && chat.Info.SessionID == "fake-history" && !chat.replaying
	})
	chat := app.activeChat()
	if chat.Usage == nil || chat.Usage.Used != 1200 || chat.Usage.Size != 10000 {
		t.Fatalf("restored usage = %+v, want 1200/10000", chat.Usage)
	}
	if !tt.HasText("12%") {
		t.Errorf("restored context ring not rendered; texts: %q", tt.Texts())
	}
}

func TestTinyContextShowsLessThanOnePercent(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)

	current(app).Input = "/tinyusage hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && lastAssistantHas(app, "收到：/tinyusage hello")
	})
	if !tt.HasText("<1%") {
		t.Errorf("tiny context not shown as <1%%; texts: %q", tt.Texts())
	}
}

func TestAuthoritativeSessionTokensReplaceLocalSum(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	chat := current(app)
	chat.Input = "/sessionusage first"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool {
		tokens := current(app).Tokens
		return !current(app).Streaming && tokens != nil && tokens.TotalTokens == 4400
	})

	chat = current(app)
	usage := chat.Tokens
	if usage.InputTokens != 2400 || usage.OutputTokens != 200 || usage.CachedReadTokens != 1800 ||
		usage.TotalTokens != 4400 || usage.ThoughtTokens != 0 {
		t.Fatalf("authoritative usage = %+v", usage)
	}
	if !tt.HasText("30% · 4.4k") {
		t.Errorf("authoritative session total not on the chip; texts: %q", tt.Texts())
	}
	index := app.archiveIndex("fake", chat.Info.SessionID)
	if index < 0 {
		t.Fatalf("session was not archived: %+v", app.Archived)
	}
	if archived := app.Archived[index].Tokens; archived == nil || archived.Total != 4400 || archived.CachedRead != 1800 {
		t.Fatalf("archived authoritative tokens = %+v", archived)
	}

	// The next authoritative report replaces the total; the prompt's own
	// usage is already included and must not be added again.
	sendTo(t, app, tt, chat, "/sessionusage again")
	waitFor(t, app, tt, func() bool {
		tokens := current(app).Tokens
		return !current(app).Streaming && tokens != nil && tokens.TotalTokens == 8000
	})
	usage = current(app).Tokens
	if usage.InputTokens != 5000 || usage.OutputTokens != 400 || usage.CachedReadTokens != 2400 {
		t.Fatalf("replaced usage = %+v", usage)
	}
	if !tt.HasText("30% · 8k") {
		t.Errorf("replaced session total not on the chip; texts: %q", tt.Texts())
	}
	if archived := app.Archived[app.archiveIndex("fake", chat.Info.SessionID)].Tokens; archived == nil || archived.Total != 8000 {
		t.Fatalf("archived replaced tokens = %+v", archived)
	}
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	var persisted *archive.Tokens
	for i := range loaded.Sessions {
		if loaded.Sessions[i].AgentID == "fake" && loaded.Sessions[i].SessionID == chat.Info.SessionID {
			persisted = loaded.Sessions[i].Tokens
			break
		}
	}
	if persisted == nil || persisted.Total != 8000 || persisted.Input != 5000 {
		t.Fatalf("persisted authoritative tokens = %+v", loaded.Sessions)
	}
}

// The context chip no longer prints the counters on the composer line; they
// live in a panel that opens once the pointer rests on the chip.
func TestContextChipPanelListsCounters(t *testing.T) {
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
	tt.Frame()
	for _, gone := range []string{"1.2k in · 900 cache read · 100 out", "2.4k in · 1.8k cache read · 200 out · 80 thought"} {
		if tt.HasText(gone) {
			t.Fatalf("counters still on the composer line: %q", gone)
		}
	}
	if tt.HasText("Cache read") {
		t.Fatal("the detail panel shows before the pointer rests on the chip")
	}

	chip, ok := tt.Find("Context usage: 2.2k")
	if !ok {
		t.Fatalf("context chip missing; texts: %q", tt.Texts())
	}
	tt.Move(chip.X+chip.W/2, chip.Y+chip.H/2)
	tt.Advance(time.Second)
	if !tt.HasText("Cache read") {
		t.Fatalf("resting on the chip does not open its detail panel; texts: %q", tt.Texts())
	}
	for _, want := range []string{"Input", "Cache read", "Output", "Thought", "Session total"} {
		if !tt.HasText(want) {
			t.Errorf("panel has no %q row; texts: %q", want, tt.Texts())
		}
	}
	for _, value := range []string{"1.2k", "900", "100", "40", "2.2k"} {
		if !tt.HasText(value) {
			t.Errorf("panel has no %q value; texts: %q", value, tt.Texts())
		}
	}
	if tt.HasText("Cache write") {
		t.Error("a counter the agent never reported is listed anyway")
	}

	// The rows line up: every label starts in the same column.
	label, _ := tt.Find("Cache read")
	first, _ := tt.Find("Input")
	if label.X != first.X {
		t.Errorf("label column ragged: Input at %v, Cache read at %v", first.X, label.X)
	}

	// Leaving the chip closes the panel.
	tt.Move(5, 5)
	tt.Frame()
	if tt.HasText("Session total") {
		t.Error("the panel stays after the pointer leaves the chip")
	}
}

// The panel carries the context window and the spend too, under the counters.
func TestContextChipPanelShowsContextAndSpend(t *testing.T) {
	app, tt := newFakeApp(t)
	connect(t, app, tt)
	sendTo(t, app, tt, current(app), "remember the context")
	waitFor(t, app, tt, func() bool {
		return !current(app).Streaming && current(app).Usage != nil
	})
	tt.Frame()
	chip, ok := tt.Find("Context usage: 12%")
	if !ok {
		t.Fatalf("context chip missing; texts: %q", tt.Texts())
	}
	tt.Move(chip.X+chip.W/2, chip.Y+chip.H/2)
	tt.Advance(time.Second)
	for _, want := range []string{"Context", "1.2k / 10k (12%)", "Spend", "0.0012 USD"} {
		if !tt.HasText(want) {
			t.Errorf("panel has no %q; texts: %q", want, tt.Texts())
		}
	}
}
