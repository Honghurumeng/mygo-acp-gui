package ui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/session"
)

// subagentResumeRequest is the document the delegate extension reads from the
// file next to the conversation's model-pick state. ACP gives the client no way
// to call a tool (a prompt is its only message), so the Continue button writes
// this request and the extension runs the child itself: the run stays in the
// agent's process group, its records land in the parent session, and no parent
// turn is spent.
type subagentResumeRequest struct {
	ID      string `json:"id"`
	Attempt int    `json:"attempt"`
	Title   string `json:"title,omitempty"`
	Task    string `json:"task,omitempty"`
}

// piSubagentResumePath is where one conversation's continuation requests go. It
// sits beside the state file because the extension already receives that path
// and derives this one from it.
func (a *App) piSubagentResumePath(chat *Chat) string {
	state := a.piSubagentStatePath(chat)
	if state == "" {
		return ""
	}
	return strings.TrimSuffix(state, ".json") + "-resume.json"
}

// requestSubagentContinuation asks the extension to continue the run the entry
// describes. The child keeps its pi session, so finished tool calls are not
// repeated; the attempt number puts the continued run on its own usage row.
func (a *App) requestSubagentContinuation(chat *Chat, entry session.PlanEntry) error {
	if chat == nil || !chat.live() {
		return errors.New(T("Open the conversation before continuing its subagent."))
	}
	return a.writeSubagentResumeRequest(chat, entry)
}

// writeSubagentResumeRequest writes the request the extension picks up. The
// write is atomic (temp file + rename) because the watcher polls the path and
// must never read half a document.
func (a *App) writeSubagentResumeRequest(chat *Chat, entry session.PlanEntry) error {
	path := a.piSubagentResumePath(chat)
	if path == "" {
		return errors.New(T("This conversation has no place to keep subagent sessions."))
	}
	id := strings.TrimSpace(planAgentKey(entry))
	if id == "" {
		return errors.New(T("This subagent has no id to continue."))
	}
	request := subagentResumeRequest{
		ID:      id,
		Attempt: int(max(planAgentAttempt(entry.Agent), 1)) + 1,
		Title:   planAgentTitle(entry),
	}
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".subagent-resume-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// subagentContinueButton is the detail dialog's action for continuing an
// interrupted worker. A completed run has nothing to recover, and the dialog
// has no way to type a follow-up, so it gets no button. The action needs the
// agent process that owns the delegate extension, so it stays disabled while
// the conversation is closed.
func (a *App) subagentContinueButton(c *mui.Context, chat *Chat, entry session.PlanEntry) {
	if planAgentRunning(entry) || planAgentState(entry) == "completed" {
		return
	}
	// Another agent's rows cannot be continued here: the extension, and the
	// child session it resumes, belong to pi.
	if a.piSubagentResumePath(chat) == "" {
		return
	}
	available := chat.live()
	tip := T("Continue this subagent in its saved session")
	if !available {
		tip = T("Open the conversation before continuing its subagent.")
	}
	button := quietButton(c, T("Continue subagent")).Tooltip(tip).Disabled(!available)
	if !button.Clicked() {
		return
	}
	if err := a.requestSubagentContinuation(chat, entry); err != nil {
		a.addNotice(chat, err.Error(), &session.Notice{Kind: "subagent_resume", Level: "warning"})
		return
	}
	// The continued run is a new row, so close the dialog to show it arriving.
	chat.AgentDetailOpen = false
}
