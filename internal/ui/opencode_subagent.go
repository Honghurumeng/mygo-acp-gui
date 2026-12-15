package ui

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

// applySubagentConfigOptions copies the model and reasoning effort a session
// reports through ACP configOptions onto one child. OpenCode's child stream
// does not carry model metadata, so a live child starts with the parent's
// selection and a hydrated child overwrites it with its own session/load
// config. A "default" effort is the absence of a pinned level and stays empty.
func applySubagentConfigOptions(sub *Subagent, options []acp.ConfigOption) {
	if sub == nil || len(options) == 0 {
		return
	}
	modelOption := acp.ModelOption(options)
	if modelOption != nil {
		if value := strings.TrimSpace(modelOption.CurrentValue); value != "" {
			sub.Model = value
		}
	}
	if thinking := acp.ThinkingOption(options); thinking != nil {
		value := strings.TrimSpace(thinking.CurrentValue)
		if strings.EqualFold(value, "default") {
			value = ""
		}
		sub.Thinking = value
	} else if modelOption != nil {
		sub.Thinking = ""
	}
}

// openCodeSubagentSpawn is the metadata of OpenCode's native `subagent` tool
// call. Its tool_call carries the prompt in rawInput; its tool_call_update
// carries the child session id in rawOutput.metadata.sessionID. The pair lets
// the GUI put the child in the Agents tray even when session/load replays a
// conversation that never streams child updates.
type openCodeSubagentSpawn struct {
	SessionID   string
	Agent       string
	Description string
	Prompt      string
}

// openCodeSubagentCall reports whether a tool call is OpenCode's native
// `subagent` spawn. Older builds omit name and use the bare tool name as the
// title, so both are accepted.
func openCodeSubagentCall(call session.ToolCall) bool {
	if strings.EqualFold(strings.TrimSpace(call.Name), "subagent") {
		return true
	}
	return strings.TrimSpace(call.Name) == "" &&
		strings.EqualFold(strings.TrimSpace(call.Title), "subagent")
}

// parseOpenCodeSubagentInput reads the prompt and labels from the spawn tool's
// rawInput. Other tools leave every field empty.
func parseOpenCodeSubagentInput(raw json.RawMessage) (agentType, description, prompt string) {
	if len(raw) == 0 {
		return "", "", ""
	}
	var input struct {
		Agent       string `json:"agent"`
		Description string `json:"description"`
		Prompt      string `json:"prompt"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return "", "", ""
	}
	return strings.TrimSpace(input.Agent), strings.TrimSpace(input.Description),
		strings.TrimSpace(input.Prompt)
}

// parseOpenCodeSubagentOutput reads the child session id from the spawn
// tool's rawOutput metadata.
func parseOpenCodeSubagentOutput(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var output struct {
		Metadata *struct {
			SessionID string `json:"sessionID"`
		} `json:"metadata"`
	}
	if json.Unmarshal(raw, &output) != nil || output.Metadata == nil {
		return ""
	}
	return strings.TrimSpace(output.Metadata.SessionID)
}

// trackOpenCodeSubagentToolCall links an OpenCode `subagent` tool call to its
// child session. During a live turn the child is already tracked from the
// child-update channel; the call adds the task and title. During replay the
// call is the only clue that a child existed, so it creates the subagent card,
// lists it in the Agents tray and starts a background replay of the child
// session for its transcript and final reply.
func (a *App) trackOpenCodeSubagentToolCall(chat *Chat, msg *Message, call session.ToolCall) {
	if chat == nil || msg == nil || chat.Agent.ID != agent.OpenCodeID {
		return
	}
	spawn := msg.subagentSpawn
	if spawn == nil {
		if !openCodeSubagentCall(call) && !strings.EqualFold(strings.TrimSpace(msg.Title), "subagent") {
			return
		}
		spawn = &openCodeSubagentSpawn{}
		msg.subagentSpawn = spawn
	}
	if len(call.RawInput) > 0 {
		agentType, description, prompt := parseOpenCodeSubagentInput(call.RawInput)
		if agentType != "" {
			spawn.Agent = agentType
		}
		if description != "" {
			spawn.Description = description
		}
		if prompt != "" {
			spawn.Prompt = prompt
		}
	}
	if childID := parseOpenCodeSubagentOutput(call.RawOutput); childID != "" {
		spawn.SessionID = childID
	}
	// OpenCode marks the spawn call as kind "think", which would draw it as a
	// quiet reasoning line. Like pi's delegate tool, it is an ordinary tool
	// call and keeps a normal expandable card.
	styleOpenCodeSubagentToolCall(msg, call)
	if spawn.SessionID == "" {
		return
	}
	sub := chat.subagent(spawn.SessionID)
	if sub == nil {
		sub = a.ensureSubagent(chat, spawn.SessionID, chat.Info.SessionID)
	}
	if sub == nil {
		return
	}
	if spawn.Prompt != "" {
		sub.Task = spawn.Prompt
	}
	if spawn.Description != "" {
		sub.Description = spawn.Description
		if strings.TrimSpace(sub.Title) == "" {
			sub.Title = spawn.Description
		}
	}
	markSubagentListed(chat, sub)
	if chat.replaying {
		a.startSubagentHydration(chat, sub)
	}
	a.refreshSubagent(chat, sub)
}

// styleOpenCodeSubagentToolCall turns OpenCode's spawn call into a regular
// tool card. While it runs, its rawInput carries the task; once it completes,
// the tool_call_update content replaces that with the launch summary.
func styleOpenCodeSubagentToolCall(msg *Message, call session.ToolCall) {
	if msg == nil {
		return
	}
	msg.ToolKind = "other"
	if strings.TrimSpace(msg.Detail) != "" {
		return
	}
	raw := strings.TrimSpace(string(call.RawInput))
	if raw == "" || raw == "null" || raw == "{}" {
		return
	}
	msg.Detail = compactJSON(call.RawInput)
}

// subagentTranscriptTimeout bounds one background child-session replay. A
// large saved subagent can take a while; the chat stays usable meanwhile.
const subagentTranscriptTimeout = 30 * time.Second

// startSubagentHydration replays a restored OpenCode child session on the
// shared agent process so its task, transcript and final reply reach the GUI.
func (a *App) startSubagentHydration(chat *Chat, sub *Subagent) {
	if chat == nil || sub == nil || sub.Hydrating || sub.Hydrated || chat.Session == nil {
		return
	}
	loader := a.loadSubagentTranscript
	if loader == nil {
		return
	}
	sub.Hydrating = true
	parent := chat.Session
	childID := sub.ID
	cwd := strings.TrimSpace(chat.replayCwd)
	if cwd == "" {
		cwd = chat.Workspace
	}
	ctx, cancel := context.WithTimeout(a.lifeCtx, subagentTranscriptTimeout)
	a.cleanup.Add(1)
	go func() {
		defer a.cleanup.Done()
		defer cancel()
		info, events, err := loader(ctx, parent, childID, cwd)
		if err != nil {
			if !a.closed.Load() {
				a.appendAgentLog(chat.Agent.ID, []byte("[subagent] transcript "+childID+": "+err.Error()+"\n"))
			}
		}
		a.Post(func() {
			if chat.subagent(childID) != sub {
				return
			}
			sub.Hydrating = false
			sub.Hydrated = true
			if err == nil {
				applySubagentConfigOptions(sub, info.ConfigOptions)
				if len(events) > 0 {
					a.applyHydratedSubagentEvents(chat, sub, events)
				}
			}
			if !subagentStateTerminal(sub.State) {
				sub.State = "completed"
			}
			a.finishSubagentMessages(sub)
			a.refreshSubagent(chat, sub)
			trackAgentStarts(chat, time.Now())
		})
	}()
}

// openCodeSubagentPrelude is the instruction OpenCode prepends to every child
// session's first user message. It is transport framing, not a task the user
// typed, so the restored child transcript drops it.
const openCodeSubagentPrelude = "You are a subagent spawned by another session.\n"

// applyHydratedSubagentEvents feeds a replayed child session's events into its
// transcript. Events already carry the child id; older adapters may omit it,
// so the id is pinned here.
func (a *App) applyHydratedSubagentEvents(chat *Chat, sub *Subagent, events []session.Event) {
	if chat == nil || sub == nil {
		return
	}
	for _, ev := range events {
		if ev.Subagent != nil {
			continue
		}
		ev.SessionID = sub.ID
		ev.ChildSession = nil
		if ev.Kind == session.UpdateUserChunk {
			ev.Text = strings.TrimPrefix(ev.Text, openCodeSubagentPrelude)
		}
		a.applySubagentEvent(chat, ev)
	}
}
