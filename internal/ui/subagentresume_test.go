package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mui "github.com/egoist/mygo/ui"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

// The request document is the GUI -> extension contract: the id selects the
// child, and the attempt number keeps the continued run on its own usage row.
func TestSubagentResumeRequestDocument(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	entry := session.PlanEntry{
		Content: "[subagent] audit docs", Status: "failed",
		Agent: &session.PlanAgent{ID: "gui-abc.r2", ParentTurn: 3},
	}
	path := app.piSubagentResumePath(chat)
	if path == "" {
		t.Fatal("pi conversation has no resume path")
	}
	if err := app.writeSubagentResumeRequest(chat, entry); err != nil {
		t.Fatalf("write request: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	var request subagentResumeRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatalf("decode request %q: %v", data, err)
	}
	if want := (subagentResumeRequest{ID: "gui-abc.r2", Attempt: 3, Title: "audit docs"}); request != want {
		t.Fatalf("request = %+v, want %+v", request, want)
	}
	// The atomic write must not leave a temp file beside the request.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".subagent-resume-") {
			t.Errorf("leftover temp file %q", entry.Name())
		}
	}
}

// A first run carries no attempt suffix, so its continuation is run 2.
func TestSubagentResumeAttemptStartsAtTwo(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	entry := session.PlanEntry{
		Content: "[subagent] audit docs", Status: "failed",
		Agent: &session.PlanAgent{ID: "gui-abc"},
	}
	if err := app.writeSubagentResumeRequest(chat, entry); err != nil {
		t.Fatalf("write request: %v", err)
	}
	data, err := os.ReadFile(app.piSubagentResumePath(chat))
	if err != nil {
		t.Fatal(err)
	}
	var request subagentResumeRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	if request.Attempt != 2 || request.ID != "gui-abc" {
		t.Fatalf("request = %+v, want id gui-abc and attempt 2", request)
	}
}

// The extension runs inside the agent process, so a closed conversation has
// nowhere to deliver the request; it must be refused rather than queued.
func TestSubagentResumeNeedsALiveConversation(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	chat := current(app)
	entry := session.PlanEntry{
		Content: "[subagent] audit docs", Status: "failed",
		Agent: &session.PlanAgent{ID: "gui-abc"},
	}
	if err := app.requestSubagentContinuation(chat, entry); err == nil {
		t.Fatal("a closed conversation accepted a continuation")
	}
	chat.Connecting = true
	if err := app.requestSubagentContinuation(chat, entry); err != nil {
		t.Fatalf("live conversation refused a continuation: %v", err)
	}
	if _, err := os.Stat(app.piSubagentResumePath(chat)); err != nil {
		t.Fatalf("request file: %v", err)
	}
}

// The dialog offers the action only where it helps: an interrupted worker in a
// live conversation. Clicking it writes the request and closes the dialog so
// the continued row is visible.
func TestSubagentDetailContinueButton(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   t.TempDir(),
		Agents:    []agent.LaunchSpec{{ID: agent.PiID, Name: "pi"}},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt := mui.NewTester(app.View, 1060, 900)
	chat := current(app)
	entry := session.PlanEntry{
		Content: "[subagent] audit docs (failed)", Status: "failed", Section: session.PlanSectionAgents,
		Agent: &session.PlanAgent{ID: "gui-abc", Task: "Audit the docs.", Error: "boom"},
	}
	chat.Plan = []session.PlanEntry{entry}
	chat.AgentDetailKey = planAgentKey(entry)
	chat.AgentDetailOpen = true
	chat.Connecting = true
	tt.Frame()
	if !tt.HasText("Continue subagent") {
		t.Fatalf("failed run misses the continue action; texts: %q", tt.Texts())
	}
	if err := tt.Click("Continue subagent"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if chat.AgentDetailOpen {
		t.Fatal("dialog stayed open after requesting a continuation")
	}
	data, err := os.ReadFile(app.piSubagentResumePath(chat))
	if err != nil {
		t.Fatalf("request file: %v", err)
	}
	var request subagentResumeRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	if want := (subagentResumeRequest{ID: "gui-abc", Attempt: 2, Title: "audit docs"}); request != want {
		t.Fatalf("request = %+v, want %+v", request, want)
	}

	// A completed run has nothing to recover and gets no action.
	chat.Plan[0].Status = "completed"
	chat.Plan[0].Content = "[subagent] audit docs"
	chat.Plan[0].Agent.Error = ""
	chat.AgentDetailKey = planAgentKey(chat.Plan[0])
	chat.AgentDetailOpen = true
	tt.Frame()
	if tt.HasText("Continue subagent") {
		t.Fatal("completed run shows the continue action")
	}
}
