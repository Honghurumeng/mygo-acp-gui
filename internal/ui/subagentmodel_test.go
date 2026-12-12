package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/modelconfig"
	"github.com/reed/acp-gui/internal/settings"
)

// newPiApp starts an app whose only agent is pi. The chip and the state file
// only need a draft, so nothing is spawned.
func newPiApp(t *testing.T) (*App, *mui.Tester) {
	t.Helper()
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}},
	})
	// The parent runs demo/small at medium; the startup sweep cached what
	// demo/large offers, so the panel can show its levels without connecting.
	app.AgentConfigs[agent.PiID] = draftConfigOptions("demo/small", []string{"low", "medium", "high"}, "medium")
	app.AgentModelConfigs[agent.PiID] = map[string]modelconfig.Model{
		"demo/large": {ConfigOptions: draftConfigOptions("demo/large", []string{"low", "high", "xhigh"}, "high")},
	}
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	return app, tt
}

func TestSubagentModelChipPicksModelAndThinking(t *testing.T) {
	app, tt := newPiApp(t)
	chat := current(app)
	tt.Frame()
	if !tt.HasText("Subagent: inherit") {
		t.Fatalf("chip missing from the composer; texts: %q", tt.Texts())
	}

	if err := tt.Click("Subagent: inherit"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// Same columns as the parent's model panel, minus the agent column.
	for _, column := range []string{"Provider", "Model", "Thinking"} {
		if !tt.HasText(column) {
			t.Fatalf("panel misses the %s column; texts: %q", column, tt.Texts())
		}
	}
	if !tt.HasText("Inherit parent") || !tt.HasText("Inherit parent thinking") {
		t.Fatalf("panel misses the inherit rows; texts: %q", tt.Texts())
	}

	if err := tt.Click("demo/large"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chat.SubagentModel; got != "demo/large" {
		t.Fatalf("subagent model = %q, want demo/large", got)
	}
	// The thinking column follows the pinned model, not the parent's.
	if !tt.HasText("xhigh") {
		t.Fatalf("thinking levels of the pinned model missing; texts: %q", tt.Texts())
	}
	if err := tt.Click("high"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chat.SubagentThinking; got != "high" {
		t.Fatalf("subagent thinking = %q, want high", got)
	}
	if !tt.HasText("Subagent: demo/large · high") {
		t.Fatalf("chip does not show model and effort; texts: %q", tt.Texts())
	}

	// The running extension reads both picks from this file on every call.
	path := app.piSubagentStatePath(chat)
	if path == "" {
		t.Fatal("no state file for a pi conversation")
	}
	var state agent.PiSubagentState
	readState := func() {
		t.Helper()
		// Reset first: the writer omits empty fields, and Unmarshal keeps the
		// values already in the struct for absent keys.
		state = agent.PiSubagentState{}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read state file: %v", err)
		}
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatalf("state file is not JSON: %v (%s)", err, data)
		}
	}
	readState()
	if state.Model != "demo/large" || state.Thinking != "high" {
		t.Fatalf("state = %+v, want demo/large + high", state)
	}

	// The pick survives in the per-agent selection, so the next draft starts
	// from it.
	selection, ok := app.lastSelections[agent.PiID]
	if !ok || selection.SubagentModel != "demo/large" || selection.SubagentThinking != "high" {
		t.Fatalf("saved selection = %+v, want demo/large + high", selection)
	}

	// Dropping only the effort keeps the model pinned.
	if err := tt.Click("Inherit parent thinking"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if chat.SubagentThinking != "" || chat.SubagentModel != "demo/large" {
		t.Fatalf("after inheriting thinking: model %q, thinking %q", chat.SubagentModel, chat.SubagentThinking)
	}
	readState()
	if state.Model != "demo/large" || state.Thinking != "" {
		t.Fatalf("state = %+v, want the model alone", state)
	}

	// Inheriting the model resets everything and removes the file, which is
	// how the extension gets back to the parent's settings.
	if err := tt.Click("Inherit parent"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if chat.SubagentModel != "" || chat.SubagentThinking != "" {
		t.Fatalf("after inheriting: model %q, thinking %q", chat.SubagentModel, chat.SubagentThinking)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("state file survived inherit: %v", err)
	}
	if !tt.HasText("Subagent: inherit") {
		t.Fatalf("chip does not show inherit; texts: %q", tt.Texts())
	}
}

// Clicking a provider has to move the panel's selection, not just change the
// list behind it, or the column looks dead.
func TestSubagentPanelProviderClickMovesTheCheck(t *testing.T) {
	app, tt := newPiApp(t)
	chat := current(app)
	app.AgentConfigs[agent.PiID] = []acp.ConfigOption{{
		ID: "model", Name: "Model", Category: "model", Type: "select", CurrentValue: "demo/small",
		Options: []acp.ConfigOptionValue{
			{Value: "demo/small", Name: "demo/small"},
			{Value: "demo/large", Name: "demo/large"},
			{Value: "other/only", Name: "other/only"},
		},
	}}
	tt.Frame()
	if err := tt.Click("Subagent: inherit"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("demo/large") || tt.HasText("other/only") {
		t.Fatalf("model column does not start at the parent's provider; texts: %q", tt.Texts())
	}

	if err := tt.Click("other"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chat.SubagentProvider; got != "other" {
		t.Fatalf("browsed provider = %q, want other", got)
	}
	if !tt.HasText("other/only") || tt.HasText("demo/large") {
		t.Fatalf("model column did not follow the provider; texts: %q", tt.Texts())
	}
	// Nothing is pinned yet, so the chip still inherits.
	if !tt.HasText("Subagent: inherit") {
		t.Fatalf("browsing pinned a model; texts: %q", tt.Texts())
	}

	if err := tt.Click("Inherit parent"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if chat.SubagentProvider != "" {
		t.Fatalf("inherit kept the browsed provider %q", chat.SubagentProvider)
	}
	if !tt.HasText("demo/large") || tt.HasText("other/only") {
		t.Fatalf("inherit did not return to the parent's provider; texts: %q", tt.Texts())
	}
}

func TestSubagentModelChipIsPIIOnly(t *testing.T) {
	app, tt := newFakeApp(t)
	tt.Frame()
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "Subagent:") {
			t.Fatalf("a non-pi agent shows a subagent chip: %q", text)
		}
	}
	chat := current(app)
	if entry, ok := app.bindPiSubagentState(chat); ok || entry != "" {
		t.Fatalf("non-pi chat bound a pi state file: %q", entry)
	}
}

// The extension only reads the file when its process was started with the
// variable, so Connect must put the path into the agent's environment.
func TestConnectPassesSubagentStateToTheAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script agent is Unix-only")
	}
	dir := t.TempDir()
	dump := filepath.Join(dir, "env.txt")
	// /usr/bin/env is absolute because the test agent inherits only the
	// variables Connect adds, without a PATH.
	script := filepath.Join(dir, "pi-agent.sh")
	body := "#!/bin/sh\n/usr/bin/env > " + dump + "\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   dir,
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi", Command: script}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	chat.SubagentModel = "demo/large"
	path := app.piSubagentStatePath(chat)
	want := agent.PiSubagentStateEnv + "=" + path
	app.Connect()

	// The shell creates the file before `env` fills it, so wait for the entry
	// itself rather than for the file.
	var env []byte
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, err := os.ReadFile(dump)
		if err != nil {
			continue
		}
		env = data
		if strings.Contains(string(data), want+"\n") {
			break
		}
	}
	if !strings.Contains(string(env), want+"\n") {
		t.Fatalf("agent environment misses %q:\n%s", want, env)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "demo/large") {
		t.Fatalf("state file = %q, %v; want the pick", data, err)
	}
	// The same launch tells the extension where children's sessions live, so
	// an interrupted run can be continued instead of replayed.
	home := agent.PiSubagentHomeEnv + "=" + filepath.Join(dir, "subagents")
	if !strings.Contains(string(env), home+"\n") {
		t.Fatalf("agent environment misses %q:\n%s", home, env)
	}
}

// Children's pi sessions live under the app's data directory, keyed by the
// parent session. An in-memory run has nowhere to keep them, and another agent
// never loads the extension, so neither gets the variable.
func TestBindPiSubagentHome(t *testing.T) {
	dataDir := t.TempDir()
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   dataDir,
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	entry, ok := app.bindPiSubagentHome(current(app))
	if !ok {
		t.Fatal("pi conversation did not bind a child-session root")
	}
	if want := agent.PiSubagentHomeEnv + "=" + filepath.Join(dataDir, "subagents"); entry != want {
		t.Fatalf("env entry = %q, want %q", entry, want)
	}

	// An app without a data directory keeps children ephemeral (`--no-session`).
	app.DataDir = ""
	if entry, ok := app.bindPiSubagentHome(current(app)); ok || entry != "" {
		t.Fatalf("in-memory app bound a child-session root: %q", entry)
	}

	// Only pi installs the delegate extension.
	other := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: "codex", Name: "codex"}},
	})
	t.Cleanup(func() {
		other.Shutdown()
		other.Flush()
	})
	if entry, ok := other.bindPiSubagentHome(current(other)); ok || entry != "" {
		t.Fatalf("non-pi chat bound a child-session root: %q", entry)
	}
}

func TestPiSubagentStateIsPerConversation(t *testing.T) {
	app, _ := newPiApp(t)
	first := current(app)
	second := app.newChatTab()
	first.SubagentModel = "demo/large"

	entry, ok := app.bindPiSubagentState(first)
	if !ok {
		t.Fatal("pi conversation did not bind a state file")
	}
	if want := agent.PiSubagentStateEnv + "="; !strings.HasPrefix(entry, want) {
		t.Fatalf("env entry = %q, want it to start with %q", entry, want)
	}
	path := strings.TrimPrefix(entry, agent.PiSubagentStateEnv+"=")
	if path != app.piSubagentStatePath(first) {
		t.Fatalf("env path = %q, want %q", path, app.piSubagentStatePath(first))
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), "demo/large") {
		t.Fatalf("state file = %q, %v; want the pick", data, err)
	}

	// A second conversation inherits and must not see the first one's pick.
	other, ok := app.bindPiSubagentState(second)
	if !ok {
		t.Fatal("second pi conversation did not bind a state file")
	}
	if other == entry {
		t.Fatalf("both conversations share one state file: %q", entry)
	}
	otherPath := strings.TrimPrefix(other, agent.PiSubagentStateEnv+"=")
	if _, err := os.Stat(otherPath); !os.IsNotExist(err) {
		t.Fatalf("inheriting conversation has a state file: %v", err)
	}

	app.releasePiSubagentState(first)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("closed conversation left its state file: %v", err)
	}
}

// TestSubagentModelPickSurvivesRestart covers the settings round trip the
// chips rely on: the pick has to reach settings.json, not just the in-memory
// lastSelections map, or a restart quietly drops it.
func TestSubagentModelPickSurvivesRestart(t *testing.T) {
	dataDir := t.TempDir()
	workspace := t.TempDir()
	agents := []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}}
	app := New(Options{Version: "test", Workspace: workspace, DataDir: dataDir, Agents: agents})
	app.AgentConfigs[agent.PiID] = draftConfigOptions("demo/small", []string{"low", "medium", "high"}, "medium")
	app.AgentModelConfigs[agent.PiID] = map[string]modelconfig.Model{
		"demo/large": {ConfigOptions: draftConfigOptions("demo/large", []string{"low", "high", "xhigh"}, "high")},
	}
	tt := mui.NewTester(app.View, 1060, 760)
	chat := current(app)
	tt.Frame()

	if err := tt.Click("Subagent: inherit"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("demo/large"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("high"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if chat.SubagentModel != "demo/large" || chat.SubagentThinking != "high" {
		t.Fatalf("pick = %q / %q, want demo/large / high", chat.SubagentModel, chat.SubagentThinking)
	}
	app.Shutdown()
	app.Flush()

	// The file itself has to carry the two fields.
	file, err := settings.Open(filepath.Join(dataDir, "settings.json")).Load()
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	pi := file.LastSelections[agent.PiID]
	if pi.SubagentModel != "demo/large" || pi.SubagentThinking != "high" {
		t.Fatalf("settings.json lost the pick: %+v (all: %+v)", pi, file.LastSelections)
	}

	// A fresh app starts its draft from that file.
	restarted := New(Options{Version: "test", Workspace: workspace, DataDir: dataDir, Agents: agents})
	restarted.AgentConfigs[agent.PiID] = app.AgentConfigs[agent.PiID]
	restarted.AgentModelConfigs[agent.PiID] = app.AgentModelConfigs[agent.PiID]
	draft := current(restarted)
	if draft.SubagentModel != "demo/large" || draft.SubagentThinking != "high" {
		t.Fatalf("restored draft = %q / %q, want demo/large / high", draft.SubagentModel, draft.SubagentThinking)
	}

	// Inheriting again has to clear the saved pick, or the restart above
	// would bring it back.
	rt := mui.NewTester(restarted.View, 1060, 760)
	rt.Frame()
	if err := rt.Click("Subagent: demo/large · high"); err != nil {
		t.Fatal(err)
	}
	rt.Frame()
	if err := rt.Click("Inherit parent"); err != nil {
		t.Fatal(err)
	}
	rt.Frame()
	if draft.SubagentModel != "" || draft.SubagentThinking != "" {
		t.Fatalf("after inheriting: %q / %q", draft.SubagentModel, draft.SubagentThinking)
	}
	file, err = settings.Open(filepath.Join(dataDir, "settings.json")).Load()
	if err != nil {
		t.Fatalf("reload settings: %v", err)
	}
	if pi := file.LastSelections[agent.PiID]; pi.SubagentModel != "" || pi.SubagentThinking != "" {
		t.Fatalf("settings.json kept the cleared pick: %+v", pi)
	}
	restarted.Shutdown()
	restarted.Flush()
}
