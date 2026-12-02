package ui

import (
	"testing"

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
	if !tt.HasText("session 1.2k in · 900 cache read · 100 out · 40 thought") {
		t.Errorf("session usage not rendered; texts: %q", tt.Texts())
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
	if !tt.HasText("session 2.4k in · 1.8k cache read · 200 out · 80 thought") {
		t.Errorf("accumulated usage not rendered; texts: %q", tt.Texts())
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
	if !tt.HasText("session 2.4k in · 1.8k cache read · 200 out · 80 thought") {
		t.Errorf("caption lost after a turn without usage; texts: %q", tt.Texts())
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
	if !tt.HasText("session 2.4k in · 1.8k cache read · 200 out · 80 thought") {
		t.Errorf("restored caption not rendered; texts: %q", tt.Texts())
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
	if !tt.HasText("session 2.4k in · 1.8k cache read · 200 out") {
		t.Errorf("authoritative caption not rendered; texts: %q", tt.Texts())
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
	if !tt.HasText("session 5k in · 2.4k cache read · 400 out") {
		t.Errorf("replaced caption not rendered; texts: %q", tt.Texts())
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
