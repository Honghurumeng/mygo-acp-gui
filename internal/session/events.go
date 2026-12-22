package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/reed/acp-gui/internal/acp"
)

// Well-known session/update kinds. Unknown kinds are delivered with their
// raw payload instead of being dropped.
const (
	UpdateMessageChunk   = "agent_message_chunk"
	UpdateUserChunk      = "user_message_chunk"
	UpdateThoughtChunk   = "agent_thought_chunk"
	UpdateToolCall       = "tool_call"
	UpdateToolCallDone   = "tool_call_update"
	UpdatePlan           = "plan"
	UpdateConfigOption   = "config_option_update"
	UpdateCurrentMode    = "current_mode_update"
	UpdateCommands       = "available_commands_update"
	UpdateSessionInfo    = "session_info_update"
	UpdateUsage          = "usage_update"
	UpdateSubagent       = "subagent_update"
	UpdateSessionMessage = "session_message"
	// Legacy codex-acp revisions used two separate child notifications.
	// They are normalized into UpdateSubagent so the UI has one path.
	UpdateSubagentSpawned = "subagent_spawned"
	UpdateSubagentState   = "subagent_state_update"
)

// ChildUpdateMethod is OpenCode's private extension notification. It carries
// one child-session event (or a status change) outside session/update, so the
// parent conversation is not polluted with child rows. The client must
// advertise acp.MetaOpenCodeChildSessionUpdates to receive it.
const ChildUpdateMethod = "opencode/session/child_update"

// Event is one parsed agent -> client update. Unknown kinds remain raw.
type Event struct {
	Session        *Session
	SessionID      string
	Kind           string
	Text           string
	ToolCall       *ToolCall
	Plan           []PlanEntry
	ConfigOptions  []acp.ConfigOption
	CurrentModeID  string
	Commands       []acp.AvailableCommand
	Title          string
	Usage          *acp.Usage
	Subagent       *SubagentUpdate
	SessionMessage *SessionMessage
	// MessageID identifies the assistant message a content chunk belongs to.
	// Chunks of one message share it even when tool calls or another message's
	// chunks arrive between them. Agents that do not send it leave it empty.
	MessageID string
	// ChildSession marks an update that belongs to a child session. OpenCode
	// either multiplexes child tool calls onto the parent envelope (_meta
	// marker) or sends every child update as a private extension notification;
	// Live tells the UI that the child can still report its own status.
	ChildSession *ChildSession
	// StartupInfo marks the synthetic pi-acp startup prelude. It is not part
	// of the model's answer and should be shown separately or dropped.
	StartupInfo bool
	// Notice marks adapter status text (retry, compaction, queue, extension
	// notification) that must not be appended to the assistant message.
	Notice *Notice
	// Status is a transient extension status forwarded through pi-acp's
	// private _meta.piAcp.status field (ctx.ui.setStatus). Empty Text clears
	// the key. The GUI only consumes its own extension's key.
	Status *Status
	// Replay identifies one persisted message during session/load. Chunks of
	// the same message share Key; a different Key starts a new row even when
	// the previous persisted message produced no visible chunk (for example a
	// failed turn with empty content). Timestamp is the agent's send time.
	Replay *Replay
	// EntryID is the agent session file's stable id of the user message this
	// update belongs to (pi-acp only). Live prompts get it from the prompt
	// result; replayed history carries it on the user chunks. It lets the UI
	// name a turn by the agent's own entry instead of by counting rows.
	EntryID string
	// Rekey marks a private session switch: the ACP session id in SessionID is
	// stale and Rekey holds the one that replaced it.
	Rekey *Rekey
	// Content holds the message chunk's blocks. Text is their concatenated
	// text; images and resource blocks are kept so replay can render them
	// instead of dropping everything but text.
	Content []acp.ContentBlock
	Update  json.RawMessage
}

// SubagentUpdate describes one agent-managed child session. SessionID is the
// child's ACP session id (not the envelope's parent id). Pointer fields keep
// string metadata optional; the Known flags keep non-string fields optional.
type SubagentUpdate struct {
	SessionID   string
	Title       *string
	Description *string
	State       string
	StopReason  string
	StateKnown  bool
	CWD         string
	CWDKnown    bool
	CanCancel   bool
	CancelKnown bool
	// Live is set when the update came from the child-session channel, which
	// also reports the child's terminal status. The parent prompt result no
	// longer means the child has finished.
	Live bool
	// Error is the failure payload a terminal child status can carry (OpenCode
	// sends it with `failed` statuses).
	Error string
}

// ChildSession identifies a child session that owns an update multiplexed
// onto the parent session's stream or delivered on OpenCode's child-update
// channel. Adapters that send a child envelope and child session id directly
// (codex-acp, pi-acp) do not need this.
type ChildSession struct {
	ID       string
	ParentID string
	Title    string
	Depth    int
	// Live marks the child-update channel. Such children outlive the parent
	// prompt result and report their own terminal status.
	Live bool
}

// SessionMessage is one inter-session message routed by the agent. Events are
// emitted for both sender and recipient views; the UI uses the recipient view
// so the two representations do not create duplicate rows.
type SessionMessage struct {
	MessageID          string
	SenderSessionID    string
	RecipientSessionID string
	SenderMessageID    string
	RecipientMessageID string
}

// Notice is adapter-generated status text carried on an agent message chunk.
type Notice struct {
	Kind  string
	Level string
}

// Status is one transient ctx.ui.setStatus entry forwarded by pi-acp. Key is
// the extension-provided status slot and Text is its display payload; an
// empty Text means the extension cleared the key.
type Status struct {
	Key  string
	Text string
}

// Replay is the per-message metadata pi-acp attaches to session/load chunks.
type Replay struct {
	Key       string
	Timestamp time.Time
}

// Rekey is pi-acp's private session switch. The agent process and the ACP
// connection stay; the pi session file behind the ACP session id changes, so
// the same tab continues as the new session (pi's own `/fork` and `/clone`
// behave the same way in the terminal). Kind is `new`, `fork` or `clone`.
type Rekey struct {
	Kind              string
	SessionID         string
	PreviousSessionID string
	SessionFile       string
}

// ToolCall is the common shape of tool_call and tool_call_update.
type ToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name,omitempty"`
	Title      string          `json:"title"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Content    json.RawMessage `json:"content,omitempty"`
	Locations  json.RawMessage `json:"locations,omitempty"`
	RawInput   json.RawMessage `json:"rawInput,omitempty"`
	RawOutput  json.RawMessage `json:"rawOutput,omitempty"`
}

// Plan sections pi-acp puts in _meta. ACP plans are a flat list, so the
// adapter tags each entry to keep the cribsheet plan apart from the
// pi-subagents fleet it folds into the same update.
const (
	PlanSectionPlan   = "plan"
	PlanSectionAgents = "agents"
)

// PlanEntry is one item of a plan update.
type PlanEntry struct {
	Content  string          `json:"content"`
	Status   string          `json:"status"`
	Priority string          `json:"priority"`
	Meta     json.RawMessage `json:"_meta,omitempty"`

	// Section and Agent are decoded from Meta when the update arrives, so
	// the view can split the sections without parsing JSON every frame.
	Section string     `json:"-"`
	Agent   *PlanAgent `json:"-"`
}

// PlanAgent is the detail pi-acp carries for one pi-subagents task. Task is
// the prompt sent to the child, when the producer records it; older entries
// and pi-subagents' own records may only have Description.
type PlanAgent struct {
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	Task        string `json:"task,omitempty"`
	Result      string `json:"result,omitempty"`
	Error       string `json:"error,omitempty"`
	DurationMS  int64  `json:"durationMs,omitempty"`
	// Provider, Model and Thinking are which model the child ran with and at
	// what reasoning effort. The built-in delegate extension records them; pi
	// subagents and older producers leave them empty.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
	// Tokens is the child's total token count and the counters behind it. The
	// Agents row prints the total and breaks the rest down in a tooltip; pi
	// subagents and older producers leave them zero. ParentTurn is the parent
	// chat turn (user prompt count) that dispatched the worker.
	Tokens           int64 `json:"tokens,omitempty"`
	InputTokens      int64 `json:"inputTokens,omitempty"`
	OutputTokens     int64 `json:"outputTokens,omitempty"`
	ThoughtTokens    int64 `json:"thoughtTokens,omitempty"`
	CacheReadTokens  int64 `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64 `json:"cacheWriteTokens,omitempty"`
	ParentTurn       int64 `json:"parentTurn,omitempty"`
}

// IsAgent reports whether the entry belongs to the subagent fleet section.
func (e PlanEntry) IsAgent() bool { return e.Section == PlanSectionAgents }

// decodeMeta reads the pi-acp section and subagent preview from _meta. Other
// agents' _meta is left alone: unknown shapes keep the entry in the plan
// section and never fail the update.
func (e *PlanEntry) decodeMeta() {
	e.Section, e.Agent = "", nil
	if len(e.Meta) == 0 {
		return
	}
	var meta struct {
		PiAcp *struct {
			Section  string     `json:"section"`
			Subagent *PlanAgent `json:"subagent"`
		} `json:"piAcp"`
	}
	if json.Unmarshal(e.Meta, &meta) != nil || meta.PiAcp == nil {
		return
	}
	e.Section = strings.TrimSpace(meta.PiAcp.Section)
	e.Agent = meta.PiAcp.Subagent
}

// Info is the result of initialize plus new/load.
type Info struct {
	SessionID         string
	ProtocolVersion   int
	AgentInfo         *acp.Implementation
	AuthMethods       []acp.AuthMethod
	ConfigOptions     []acp.ConfigOption
	Models            *acp.ModelState
	Modes             []acp.Mode
	CurrentModeID     string
	AgentCapabilities acp.AgentCapabilities
	Title             string
}

// ConfigOption returns the named option, or nil.
func (i Info) ConfigOption(id string) *acp.ConfigOption {
	for idx := range i.ConfigOptions {
		if i.ConfigOptions[idx].ID == id {
			return &i.ConfigOptions[idx]
		}
	}
	return nil
}

// CurrentModelOption is the model config option, if the agent exposes one.
func (i Info) CurrentModelOption() *acp.ConfigOption {
	return i.ConfigOption("model")
}

// PermissionRequest is an agent request for the user to approve a tool.
type PermissionRequest struct {
	Session   *Session
	SessionID string
	ToolCall  ToolCall
	Options   []acp.PermissionOption
}

// ElicitationRequest is an agent's elicitation/create form request, used by
// Antigravity's ask_question tool for multiple-choice questions and free-form
// "Other" answers. RequestedSchema stays raw; the UI parses it into questions.
type ElicitationRequest struct {
	Session         *Session
	SessionID       string
	ToolCallID      string
	Mode            string
	Message         string
	RequestedSchema json.RawMessage
}

// Exit reports that the agent process ended.
type Exit struct {
	Session  *Session
	Err      error
	Stderr   string
	Expected bool
}

// AuthRequiredError means initialize succeeded but session/new needs a
// login. AuthMethods are the agent's instructions.
type AuthRequiredError struct {
	Methods []acp.AuthMethod
	Err     error
}

func (e *AuthRequiredError) Error() string {
	if e == nil {
		return ""
	}
	names := make([]string, 0, len(e.Methods))
	for _, m := range e.Methods {
		if m.Name != "" {
			names = append(names, m.Name)
		} else if m.ID != "" {
			names = append(names, m.ID)
		}
	}
	if len(names) > 0 {
		return fmt.Sprintf("authentication required (%s): %v", strings.Join(names, ", "), e.Err)
	}
	return "authentication required: " + e.Err.Error()
}

func (e *AuthRequiredError) Unwrap() error { return e.Err }

// IsAuthRequired reports whether err is an authentication handshake error.
func IsAuthRequired(err error) bool {
	var target *AuthRequiredError
	return errors.As(err, &target)
}

func parseEvent(s *Session, params json.RawMessage) *Event {
	var envelope acp.SessionUpdateParams
	if err := json.Unmarshal(params, &envelope); err != nil {
		return nil
	}
	update := envelope.Update
	if len(update) == 0 {
		// Some older adapters put the update at the top level.
		update = params
	}
	return parseUpdate(s, envelope.SessionID, update)
}

// parseUpdate parses one sessionUpdate payload that belongs to sessionID.
// parseEvent wraps it for session/update envelopes; the OpenCode child
// notification handler calls it directly for a named child session.
func parseUpdate(s *Session, sessionID string, update json.RawMessage) *Event {
	var head struct {
		Kind string `json:"sessionUpdate"`
	}
	if err := json.Unmarshal(update, &head); err != nil || head.Kind == "" {
		return nil
	}
	ev := &Event{
		Session:   s,
		SessionID: sessionID,
		Kind:      head.Kind,
		Update:    cloneRaw(update),
	}
	var meta struct {
		Meta *struct {
			PiAcp *struct {
				StartupInfo bool   `json:"startupInfo"`
				EntryID     string `json:"entryId"`
				Notice      *struct {
					Kind  string `json:"kind"`
					Level string `json:"level"`
				} `json:"notice"`
				Notify *struct {
					Level string `json:"level"`
				} `json:"notify"`
				Status *struct {
					Key  string  `json:"key"`
					Text *string `json:"text"`
				} `json:"status"`
				Replay *struct {
					Key       string          `json:"key"`
					Timestamp json.RawMessage `json:"timestamp"`
				} `json:"replay"`
				Rekey *struct {
					Kind              string `json:"kind"`
					SessionID         string `json:"sessionId"`
					PreviousSessionID string `json:"previousSessionId"`
					SessionFile       string `json:"sessionFile"`
				} `json:"rekey"`
			} `json:"piAcp"`
		} `json:"_meta"`
	}
	if json.Unmarshal(update, &meta) == nil && meta.Meta != nil && meta.Meta.PiAcp != nil {
		pi := meta.Meta.PiAcp
		ev.StartupInfo = pi.StartupInfo
		ev.EntryID = strings.TrimSpace(pi.EntryID)
		if pi.Notice != nil {
			ev.Notice = &Notice{Kind: pi.Notice.Kind, Level: pi.Notice.Level}
		} else if pi.Notify != nil {
			ev.Notice = &Notice{Kind: "extension", Level: pi.Notify.Level}
		}
		if pi.Status != nil && strings.TrimSpace(pi.Status.Key) != "" {
			status := &Status{Key: strings.TrimSpace(pi.Status.Key)}
			if pi.Status.Text != nil {
				status.Text = *pi.Status.Text
			}
			ev.Status = status
		}
		if pi.Rekey != nil && strings.TrimSpace(pi.Rekey.SessionID) != "" {
			ev.Rekey = &Rekey{
				Kind:              strings.TrimSpace(pi.Rekey.Kind),
				SessionID:         strings.TrimSpace(pi.Rekey.SessionID),
				PreviousSessionID: strings.TrimSpace(pi.Rekey.PreviousSessionID),
				SessionFile:       strings.TrimSpace(pi.Rekey.SessionFile),
			}
		}
		if pi.Replay != nil {
			ev.Replay = &Replay{Key: strings.TrimSpace(pi.Replay.Key)}
			if at, ok := replayTimestamp(pi.Replay.Timestamp); ok {
				ev.Replay.Timestamp = at
			}
		}
	}
	switch head.Kind {
	case UpdateMessageChunk, UpdateUserChunk, UpdateThoughtChunk:
		var chunk struct {
			MessageID string `json:"messageId"`
		}
		if json.Unmarshal(update, &chunk) == nil {
			ev.MessageID = strings.TrimSpace(chunk.MessageID)
		}
		ev.Content = contentBlocks(update)
		ev.Text = blocksText(ev.Content)
	case UpdateToolCall, UpdateToolCallDone:
		var call ToolCall
		if err := json.Unmarshal(update, &call); err == nil {
			ev.ToolCall = &call
		}
		ev.ChildSession = childSessionMeta(update)
	case UpdatePlan:
		var plan struct {
			Entries []PlanEntry `json:"entries"`
		}
		if err := json.Unmarshal(update, &plan); err == nil {
			for i := range plan.Entries {
				plan.Entries[i].decodeMeta()
			}
			ev.Plan = plan.Entries
		}
	case UpdateConfigOption:
		var payload struct {
			ConfigOptions []acp.ConfigOption `json:"configOptions"`
		}
		if err := json.Unmarshal(update, &payload); err == nil {
			ev.ConfigOptions = payload.ConfigOptions
		}
	case UpdateCurrentMode:
		var payload struct {
			CurrentModeID string `json:"currentModeId"`
		}
		if err := json.Unmarshal(update, &payload); err == nil {
			ev.CurrentModeID = payload.CurrentModeID
		}
	case UpdateCommands:
		var payload struct {
			AvailableCommands []acp.AvailableCommand `json:"availableCommands"`
		}
		if err := json.Unmarshal(update, &payload); err == nil {
			ev.Commands = payload.AvailableCommands
		}
	case UpdateSessionInfo:
		var payload struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal(update, &payload); err == nil {
			ev.Title = payload.Title
		}
	case UpdateUsage:
		var payload acp.Usage
		if err := json.Unmarshal(update, &payload); err == nil {
			ev.Usage = &payload
		}
	case UpdateSubagent:
		ev.Subagent = parseSubagentUpdate(update)
	case UpdateSubagentSpawned:
		var payload struct {
			SubagentSessionID string `json:"subagentSessionId"`
			Name              string `json:"name"`
			Task              string `json:"task"`
		}
		if err := json.Unmarshal(update, &payload); err == nil && payload.SubagentSessionID != "" {
			title, description := payload.Name, payload.Task
			ev.Subagent = &SubagentUpdate{
				SessionID:   payload.SubagentSessionID,
				Title:       &title,
				Description: &description,
				State:       "running",
				StateKnown:  true,
			}
		}
	case UpdateSubagentState:
		var payload struct {
			SubagentSessionID string `json:"subagentSessionId"`
			State             string `json:"state"`
		}
		if err := json.Unmarshal(update, &payload); err == nil && payload.SubagentSessionID != "" {
			ev.Subagent = &SubagentUpdate{
				SessionID:  payload.SubagentSessionID,
				State:      payload.State,
				StateKnown: true,
			}
		}
	case UpdateSessionMessage:
		var payload struct {
			MessageID          string `json:"messageId"`
			SenderSessionID    string `json:"senderSessionId"`
			RecipientSessionID string `json:"recipientSessionId"`
			SenderMessageID    string `json:"senderMessageId"`
			RecipientMessageID string `json:"recipientMessageId"`
		}
		if err := json.Unmarshal(update, &payload); err == nil && payload.MessageID != "" {
			ev.SessionMessage = &SessionMessage{
				MessageID:          payload.MessageID,
				SenderSessionID:    payload.SenderSessionID,
				RecipientSessionID: payload.RecipientSessionID,
				SenderMessageID:    payload.SenderMessageID,
				RecipientMessageID: payload.RecipientMessageID,
			}
			ev.Content = contentBlocks(update)
			ev.Text = blocksText(ev.Content)
		}
	}
	return ev
}

// childSessionMeta reads OpenCode's private marker for a tool call that
// belongs to a child session but arrives on the parent's envelope:
// "_meta":{"opencode/child-session":{"id":"...","parentID":"...",...}}.
// Other agents leave it nil.
func childSessionMeta(raw json.RawMessage) *ChildSession {
	var payload struct {
		Meta *struct {
			Child *struct {
				ID       string `json:"id"`
				ParentID string `json:"parentID"`
				Title    string `json:"title"`
				Depth    int    `json:"depth"`
			} `json:"opencode/child-session"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil ||
		payload.Meta == nil || payload.Meta.Child == nil {
		return nil
	}
	child := payload.Meta.Child
	id := strings.TrimSpace(child.ID)
	if id == "" {
		return nil
	}
	return &ChildSession{
		ID:       id,
		ParentID: strings.TrimSpace(child.ParentID),
		Title:    strings.TrimSpace(child.Title),
		Depth:    child.Depth,
	}
}

// parseChildUpdate reads one OpenCode child-update extension notification:
//
//	{"rootSessionId":"...","childSessionId":"...","parentSessionId":"...",
//	 "depth":1,"title":"...","type":"status","status":"running"}
//	{"...","type":"update","update":{...one sessionUpdate...}}
//
// A status event becomes a normal SubagentUpdate so the UI has one state
// path. An update event is parsed as if it arrived on the child's own
// envelope; ChildSession keeps the child identity even for chunk kinds that
// carry no _meta of their own.
func parseChildUpdate(s *Session, raw json.RawMessage) *Event {
	var payload struct {
		RootSessionID   string          `json:"rootSessionId"`
		ChildSessionID  string          `json:"childSessionId"`
		ParentSessionID string          `json:"parentSessionId"`
		Depth           int             `json:"depth"`
		Title           string          `json:"title"`
		Type            string          `json:"type"`
		Status          string          `json:"status"`
		Error           json.RawMessage `json:"error"`
		Update          json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	childID := strings.TrimSpace(payload.ChildSessionID)
	rootID := strings.TrimSpace(payload.RootSessionID)
	if childID == "" || rootID == "" {
		return nil
	}
	parentID := strings.TrimSpace(payload.ParentSessionID)
	if parentID == "" {
		parentID = rootID
	}
	child := &ChildSession{
		ID:       childID,
		ParentID: parentID,
		Title:    strings.TrimSpace(payload.Title),
		Depth:    payload.Depth,
		Live:     true,
	}
	switch strings.ToLower(strings.TrimSpace(payload.Type)) {
	case "status":
		state := childUpdateState(payload.Status)
		if state == "" {
			return nil
		}
		update := &SubagentUpdate{
			SessionID:  childID,
			State:      state,
			StateKnown: true,
			Live:       true,
			Error:      subagentErrorMessage(payload.Error),
		}
		if title := child.Title; title != "" {
			update.Title = &title
		}
		return &Event{
			Session: s,
			// The status names a child, but the parent envelope is the root
			// session; the UI uses it as the new subagent's ParentID.
			SessionID:    rootID,
			ChildSession: child,
			Subagent:     update,
		}
	case "update":
		if len(payload.Update) == 0 {
			return nil
		}
		ev := parseUpdate(s, childID, payload.Update)
		if ev == nil {
			return nil
		}
		ev.ChildSession = child
		return ev
	default:
		return nil
	}
}

// subagentErrorMessage reads the message out of OpenCode's child failure
// payload. It accepts a bare string, a `{message}` object or the raw JSON as
// a last resort so a failed child always explains itself in the detail dialog.
func subagentErrorMessage(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var payload struct {
		Message string `json:"message"`
		Error   string `json:"error"`
		Data    *struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) == nil {
		if message := strings.TrimSpace(payload.Message); message != "" {
			return message
		}
		if message := strings.TrimSpace(payload.Error); message != "" {
			return message
		}
		if payload.Data != nil {
			if message := strings.TrimSpace(payload.Data.Message); message != "" {
				return message
			}
		}
	}
	return strings.TrimSpace(string(raw))
}

// childUpdateState maps OpenCode's lifecycle words onto the state names the
// subagent card already understands.
func childUpdateState(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "created":
		return "starting"
	case "running":
		return "running"
	case "completed":
		return "completed"
	case "interrupted":
		return "cancelled"
	case "failed":
		return "failed"
	case "":
		return ""
	default:
		return strings.TrimSpace(status)
	}
}

func parseSubagentUpdate(raw json.RawMessage) *SubagentUpdate {
	var payload struct {
		SessionID    string          `json:"sessionId"`
		Title        *string         `json:"title"`
		Description  *string         `json:"description"`
		State        json.RawMessage `json:"state"`
		CWD          string          `json:"cwd"`
		Capabilities json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.SessionID == "" {
		return nil
	}
	update := &SubagentUpdate{
		SessionID:   payload.SessionID,
		Title:       payload.Title,
		Description: payload.Description,
		CWD:         payload.CWD,
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		if value, ok := fields["cwd"]; ok && string(value) != "null" {
			update.CWDKnown = true
		}
	}
	if len(payload.State) > 0 && string(payload.State) != "null" {
		update.StateKnown = true
		if err := json.Unmarshal(payload.State, &update.State); err != nil {
			var state struct {
				State      string `json:"state"`
				StopReason string `json:"stopReason"`
			}
			if json.Unmarshal(payload.State, &state) == nil {
				update.State = state.State
				update.StopReason = state.StopReason
			}
		}
	}
	if len(payload.Capabilities) > 0 && string(payload.Capabilities) != "null" {
		update.CancelKnown = true
		var capabilities struct {
			Cancel json.RawMessage `json:"cancel"`
		}
		if json.Unmarshal(payload.Capabilities, &capabilities) == nil && len(capabilities.Cancel) > 0 && string(capabilities.Cancel) != "null" {
			update.CanCancel = true
		}
	}
	return update
}

func contentBlocks(raw json.RawMessage) []acp.ContentBlock {
	var update struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &update); err != nil || len(update.Content) == 0 {
		return nil
	}
	// A string is non-standard but harmless to accept.
	var text string
	if json.Unmarshal(update.Content, &text) == nil {
		return []acp.ContentBlock{{Type: "text", Text: text}}
	}
	var blocks []acp.ContentBlock
	if json.Unmarshal(update.Content, &blocks) == nil {
		for i := range blocks {
			if blocks[i].Type == "" {
				blocks[i].Type = "text"
			}
		}
		return blocks
	}
	var block acp.ContentBlock
	if json.Unmarshal(update.Content, &block) == nil {
		if block.Type == "" {
			block.Type = "text"
		}
		return []acp.ContentBlock{block}
	}
	return nil
}

func blocksText(blocks []acp.ContentBlock) string {
	var text strings.Builder
	for _, block := range blocks {
		if block.Type == "" || block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return text.String()
}

// replayTimestamp accepts the millisecond number pi-acp sends for a persisted
// message. An RFC3339 string is tolerated for forward compatibility.
func replayTimestamp(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 {
		return time.Time{}, false
	}
	var ms int64
	if json.Unmarshal(raw, &ms) == nil && ms > 0 {
		return time.UnixMilli(ms), true
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(text)); err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}

func parseToolCall(raw json.RawMessage) ToolCall {
	var call ToolCall
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &call)
	}
	return call
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}
