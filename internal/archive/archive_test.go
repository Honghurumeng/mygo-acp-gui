package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	store := Open(path)
	file := File{
		Version: CurrentVersion,
		Sessions: []Session{
			{
				AgentID:   "pi",
				SessionID: "s1",
				Cwd:       "/work/a",
				Title:     "Agent title",
				ShowName:  "My title",
				CreatedAt: "2026-01-01T00:00:00Z",
				UpdatedAt: "2026-01-02T00:00:00Z",
				UserTurns: []UserTurn{
					{Number: 1, SentAt: "2026-01-01T09:41:00Z", DurationMs: 83000},
					{Number: 2, SentAt: "2026-01-02T10:15:00Z"},
				},
				Usage:  &Usage{Used: 1200, Size: 10000, Cost: &Cost{Amount: 0.0012, Currency: "USD"}},
				Tokens: &Tokens{Total: 4400, Input: 2400, Output: 200, Thought: 80, CachedRead: 1800},
				Show:   true,
			},
			{AgentID: "command-code", SessionID: "s2", Cwd: "/work/b", Show: false},
		},
	}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("archive mode = %v, want 0600", info.Mode().Perm())
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Version != CurrentVersion || len(loaded.Sessions) != 2 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if got := loaded.Sessions[0]; got.ShowName != "My title" || !got.Show || got.AgentID != "pi" {
		t.Fatalf("first session = %+v", got)
	}
	if turns := loaded.Sessions[0].UserTurns; len(turns) != 2 || turns[0].Number != 1 ||
		turns[0].SentAt != "2026-01-01T09:41:00Z" || turns[0].DurationMs != 83000 ||
		turns[1].Number != 2 {
		t.Fatalf("user turns = %+v", turns)
	}
	if got := loaded.Sessions[0].Usage; got == nil || got.Used != 1200 || got.Size != 10000 ||
		got.Cost == nil || got.Cost.Amount != 0.0012 || got.Cost.Currency != "USD" {
		t.Fatalf("usage = %+v", got)
	}
	if got := loaded.Sessions[0].Tokens; got == nil || got.Total != 4400 || got.Input != 2400 ||
		got.Output != 200 || got.Thought != 80 || got.CachedRead != 1800 {
		t.Fatalf("tokens = %+v", got)
	}
	if got := loaded.Sessions[1]; got.Show || got.AgentID != "command-code" || got.Usage != nil || got.Tokens != nil {
		t.Fatalf("second session = %+v", got)
	}
}

func TestAskQuestionsRoundTripAndClean(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[{"agentId":"agy","sessionId":"s1","show":true,"askQuestions":[
		{"toolCallId":" q1 ","answers":[{"selected":[" SQLite ","SQLite",""],"other":" Custom DB "}]},
		{"toolCallId":"q2","skipped":true,"answers":[{"other":"ignored"}]},
		{"toolCallId":"q3","answers":[]},
		{"toolCallId":"q1","skipped":true},
		{"toolCallId":"","skipped":true}
	]}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	store := Open(path)
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	got := file.Sessions[0].AskQuestions
	if len(got) != 2 {
		t.Fatalf("ask questions = %+v, want two cleaned entries", got)
	}
	if got[0].ToolCallID != "q1" || got[0].Skipped || len(got[0].Answers) != 1 {
		t.Fatalf("first ask question = %+v", got[0])
	}
	if labels := got[0].Answers[0].Selected; len(labels) != 1 || labels[0] != "SQLite" {
		t.Errorf("selected labels = %+v, want one cleaned SQLite", labels)
	}
	if got[0].Answers[0].Other != "Custom DB" {
		t.Errorf("other = %q, want Custom DB", got[0].Answers[0].Other)
	}
	if got[1].ToolCallID != "q2" || !got[1].Skipped || got[1].Answers != nil {
		t.Errorf("skipped ask question = %+v", got[1])
	}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	reloaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Sessions[0].AskQuestions) != 2 ||
		reloaded.Sessions[0].AskQuestions[0].Answers[0].Other != "Custom DB" ||
		!reloaded.Sessions[0].AskQuestions[1].Skipped {
		t.Errorf("reloaded ask questions = %+v", reloaded.Sessions[0].AskQuestions)
	}
}

func TestLoadMissingFileIsEmpty(t *testing.T) {
	file, err := Open(filepath.Join(t.TempDir(), "missing.json")).Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Version != CurrentVersion || len(file.Sessions) != 0 {
		t.Fatalf("file = %+v", file)
	}
}

func TestLoadCleansUserTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[{"agentId":"pi","sessionId":"s1","userTurns":[
		{"number":1,"sentAt":" 2026-01-01T09:41:00Z ","durationMs":83000,"tps":38.2},
		{"number":0,"sentAt":"2026-01-01T09:42:00Z"},
		{"number":-2,"sentAt":"2026-01-01T09:43:00Z"},
		{"number":2},
		{"number":1,"sentAt":"2026-01-01T09:44:00Z"},
		{"number":3,"sentAt":"2026-01-01T09:45:00Z","durationMs":-5,"tps":-3}
	]}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 1 {
		t.Fatalf("sessions = %+v", file.Sessions)
	}
	turns := file.Sessions[0].UserTurns
	if len(turns) != 2 {
		t.Fatalf("user turns = %+v, want 2 valid entries", turns)
	}
	if turns[0] != (UserTurn{Number: 1, SentAt: "2026-01-01T09:41:00Z", DurationMs: 83000, TPS: 38.2}) ||
		turns[1] != (UserTurn{Number: 3, SentAt: "2026-01-01T09:45:00Z"}) {
		t.Errorf("user turns = %+v", turns)
	}
}

func TestLoadCleansUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[
		{"agentId":"pi","sessionId":"negative","usage":{"used":-5,"size":-1}},
		{"agentId":"pi","sessionId":"empty","usage":{"used":0,"size":0}},
		{"agentId":"pi","sessionId":"cost","usage":{"used":12,"size":0,"cost":{"amount":0.5}}},
		{"agentId":"pi","sessionId":"badcost","usage":{"used":12,"size":100,"cost":{"amount":-1,"currency":"USD"}}}
	]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 4 {
		t.Fatalf("sessions = %+v", file.Sessions)
	}
	if usage := file.Sessions[0].Usage; usage != nil {
		t.Errorf("negative usage was kept: %+v", usage)
	}
	if usage := file.Sessions[1].Usage; usage != nil {
		t.Errorf("empty usage was kept: %+v", usage)
	}
	if usage := file.Sessions[2].Usage; usage == nil || usage.Cost == nil || usage.Cost.Currency != "USD" {
		t.Errorf("usage cost = %+v", usage)
	}
	if usage := file.Sessions[3].Usage; usage == nil || usage.Cost != nil {
		t.Errorf("negative cost = %+v", usage)
	}
}

func TestLoadCleansTokens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[
		{"agentId":"pi","sessionId":"negative","tokens":{"total":-5,"input":-1}},
		{"agentId":"pi","sessionId":"empty","tokens":{"total":0,"input":0}},
		{"agentId":"pi","sessionId":"kept","tokens":{"total":4400,"input":2400,"output":-3,"cachedRead":1800}}
	]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 3 {
		t.Fatalf("sessions = %+v", file.Sessions)
	}
	if tokens := file.Sessions[0].Tokens; tokens != nil {
		t.Errorf("negative tokens were kept: %+v", tokens)
	}
	if tokens := file.Sessions[1].Tokens; tokens != nil {
		t.Errorf("empty tokens were kept: %+v", tokens)
	}
	if tokens := file.Sessions[2].Tokens; tokens == nil || tokens.Total != 4400 || tokens.Input != 2400 ||
		tokens.Output != 0 || tokens.CachedRead != 1800 {
		t.Errorf("tokens = %+v", tokens)
	}
}

func TestLoadDefaultsMissingShowToVisible(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[{"agentId":"pi","sessionId":"s1","title":"Old"}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 1 || !file.Sessions[0].Show {
		t.Fatalf("file = %+v", file)
	}
}

func TestLoadDropsInvalidAndDuplicateRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{
		"version": 99,
		"sessions": [
			{"agentId":"pi","sessionId":"s1"},
			{"agentId":"pi","sessionId":"s1"},
			{"agentId":"","sessionId":"orphan"},
			{"agentId":"pi","sessionId":""}
		]
	}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err == nil {
		t.Fatal("expected warnings for newer version and bad rows")
	}
	if !strings.Contains(err.Error(), "version 99") || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("warnings = %v", err)
	}
	if len(file.Sessions) != 1 {
		t.Fatalf("sessions = %+v", file.Sessions)
	}
}

func TestLoadCorruptJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path).Load(); err == nil {
		t.Fatal("corrupt archive was accepted")
	}
}

func TestNilStoreIsNoop(t *testing.T) {
	var store *Store
	if err := store.Save(File{}); err != nil {
		t.Fatal(err)
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 0 {
		t.Fatalf("file = %+v", file)
	}
}

// A delegated child run is cleaned like a user turn: an id and a token report
// are required, an id is booked once, and corrupt numbers are clamped. Passing
// the first id twice keeps the first row, matching the monotonic plan updates
// the UI writes from.
func TestCleanSubagents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[{"agentId":"pi","sessionId":"s1","subagents":[
		{"id":" gui-1 ","parentTurn":2,"model":" anthropic/claude-sonnet-4-5 ","status":" completed ",
		 "startedAt":" 2026-01-02T08:31:00Z ","durationMs":22000,
		 "tokens":{"total":100,"input":40,"output":20,"cachedRead":40}},
		{"id":"gui-1","model":"direct/other","tokens":{"total":999}},
		{"id":"","model":"orphan","tokens":{"total":10}},
		{"id":"no-tokens","model":"anthropic/claude-sonnet-4-5"},
		{"id":"zero-tokens","tokens":{"total":0,"input":0}},
		{"id":"negative","durationMs":-5,"parentTurn":-1,"tokens":{"total":-5,"input":-1}},
		{"id":"clamped","durationMs":-5,"tokens":{"total":7,"output":-3}}
	]}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 1 {
		t.Fatalf("sessions = %+v", file.Sessions)
	}
	subagents := file.Sessions[0].Subagents
	if len(subagents) != 2 {
		t.Fatalf("subagents = %+v, want the first gui-1 row and the clamped one", subagents)
	}
	first := subagents[0]
	if first.ID != "gui-1" || first.ParentTurn != 2 || first.Model != "anthropic/claude-sonnet-4-5" ||
		first.Status != "completed" || first.StartedAt != "2026-01-02T08:31:00Z" || first.DurationMs != 22000 {
		t.Errorf("first subagent = %+v", first)
	}
	if first.Tokens == nil || first.Tokens.Total != 100 || first.Tokens.Input != 40 ||
		first.Tokens.Output != 20 || first.Tokens.CachedRead != 40 {
		t.Errorf("first subagent tokens = %+v", first.Tokens)
	}
	if second := subagents[1]; second.ID != "clamped" || second.DurationMs != 0 || second.ParentTurn != 0 ||
		second.Tokens == nil || second.Tokens.Output != 0 || second.Tokens.Total != 7 {
		t.Errorf("clamped subagent = %+v", second)
	}

	// The rows survive a load/save round trip, so the usage panel keeps the
	// child run after a restart.
	saved := File{Version: CurrentVersion, Sessions: file.Sessions}
	if err := Open(path).Save(saved); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Sessions) != 1 || len(reloaded.Sessions[0].Subagents) != 2 {
		t.Fatalf("reloaded subagents = %+v", reloaded.Sessions)
	}
	got := reloaded.Sessions[0].Subagents[0]
	if got.ID != "gui-1" || got.Tokens == nil || got.Tokens.CachedRead != 40 || got.StartedAt != "2026-01-02T08:31:00Z" {
		t.Errorf("reloaded subagent = %+v", got)
	}
}

// One-off calls live at the top level because no session owns them; the reader
// keys them by their own run id, drops the rows the usage panel cannot use and
// clamps a negative duration.
func TestCleanOneOffs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	data := `{"version":1,"sessions":[],"oneOffs":[
		{"id":" oneoff-1 ","kind":" thought_summary ","agentId":" pi ","model":" command/deepseek ","startedAt":" 2026-01-02T08:31:00Z ","durationMs":1200,
		 "tokens":{"total":450,"input":447,"output":3,"thought":1}},
		{"id":"oneoff-1","kind":"title","model":"command/other","tokens":{"total":999}},
		{"id":"","kind":"thought_summary","tokens":{"total":10}},
		{"id":"no-tokens","kind":"thought_summary"},
		{"id":"zero-tokens","tokens":{"total":0,"input":0}},
		{"id":"negative","durationMs":-5,"tokens":{"total":7,"output":-3,"thought":4}}
	]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Sessions) != 0 {
		t.Fatalf("one-offs leaked into the session list: %+v", file.Sessions)
	}
	oneOffs := file.OneOffs
	if len(oneOffs) != 2 {
		t.Fatalf("oneOffs = %+v, want the first oneoff-1 row and the clamped one", oneOffs)
	}
	first := oneOffs[0]
	if first.ID != "oneoff-1" || first.Kind != "thought_summary" || first.AgentID != "pi" ||
		first.Model != "command/deepseek" || first.StartedAt != "2026-01-02T08:31:00Z" || first.DurationMs != 1200 {
		t.Errorf("first one-off = %+v", first)
	}
	if first.Tokens == nil || first.Tokens.Total != 450 || first.Tokens.Input != 447 ||
		first.Tokens.Output != 3 || first.Tokens.Thought != 1 {
		t.Errorf("first one-off tokens = %+v", first.Tokens)
	}
	if second := oneOffs[1]; second.ID != "negative" || second.DurationMs != 0 ||
		second.Tokens == nil || second.Tokens.Output != 0 || second.Tokens.Total != 7 || second.Tokens.Thought != 4 {
		t.Errorf("clamped one-off = %+v", second)
	}

	// The rows survive a load/save round trip, so the panel keeps a one-off
	// after a restart.
	if err := Open(path).Save(File{Version: CurrentVersion, Sessions: file.Sessions, OneOffs: file.OneOffs}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.OneOffs) != 2 {
		t.Fatalf("reloaded oneOffs = %+v", reloaded.OneOffs)
	}
	got := reloaded.OneOffs[0]
	if got.ID != "oneoff-1" || got.Kind != "thought_summary" || got.Tokens == nil || got.Tokens.Input != 447 {
		t.Errorf("reloaded one-off = %+v", got)
	}

	// An archive without one-offs stays valid and writes no empty list.
	plain := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(plain, []byte(`{"version":1,"sessions":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if loaded, err := Open(plain).Load(); err != nil || loaded.OneOffs != nil {
		t.Errorf("archive without one-offs = %+v, err %v", loaded.OneOffs, err)
	}
}
