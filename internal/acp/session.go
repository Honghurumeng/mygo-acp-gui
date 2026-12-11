package acp

import (
	"encoding/json"
	"strings"
)

// ContentBlock is one piece of a prompt or a session update. ACP accepts
// text, image, audio, resource_link and embedded resource blocks here; the
// fields not used by a kind stay empty. Images carry base64 data, resource
// links point at a file, and embedded resources carry its text inline.
type ContentBlock struct {
	Type        string            `json:"type"`
	Text        string            `json:"text,omitempty"`
	MimeType    string            `json:"mimeType,omitempty"`
	Data        string            `json:"data,omitempty"`
	URI         string            `json:"uri,omitempty"`
	Name        string            `json:"name,omitempty"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	Size        int64             `json:"size,omitempty"`
	Resource    *ResourceContents `json:"resource,omitempty"`
}

// ResourceContents is the contents of an embedded `resource` block. ACP
// calls text contents text and binary contents blob; the GUI only embeds
// UTF-8 text and uses resource links for everything else.
type ResourceContents struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

// NewSessionParams creates a session. Cwd must be an absolute path.
type NewSessionParams struct {
	Cwd        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
}

// PromptParams sends one user turn.
type PromptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

// PromptResult is the end of a turn. StopReason is "end_turn",
// "max_tokens", "refusal", "cancelled" and similar. Usage is the optional
// per-turn token report; it is not the context window (usage_update carries
// used/size).
type PromptResult struct {
	StopReason string          `json:"stopReason"`
	Usage      json.RawMessage `json:"usage,omitempty"`
	Meta       json.RawMessage `json:"_meta,omitempty"`
}

// PromptUsage is the per-turn token report some agents return with
// session/prompt. Fields are zero when the agent does not report them.
type PromptUsage struct {
	TotalTokens       int `json:"totalTokens"`
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	ThoughtTokens     int `json:"thoughtTokens,omitempty"`
	CachedReadTokens  int `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens int `json:"cachedWriteTokens,omitempty"`
}

// SessionUsage is a session's token volume. ACP has no standard session-wide
// counter: agents that expose their own totals (pi-acp reports them in
// usage_update._meta) fill it directly; otherwise the client adds up the
// PromptUsage reports the session returned while the app watched it.
type SessionUsage struct {
	TotalTokens       int `json:"totalTokens,omitempty"`
	InputTokens       int `json:"inputTokens,omitempty"`
	OutputTokens      int `json:"outputTokens,omitempty"`
	ThoughtTokens     int `json:"thoughtTokens,omitempty"`
	CachedReadTokens  int `json:"cachedReadTokens,omitempty"`
	CachedWriteTokens int `json:"cachedWriteTokens,omitempty"`
}

// Add folds one finished turn into the session total. Agents that omit
// totalTokens get their parts added instead, matching ACP's definition of the
// total as the sum of all token types.
func (u *SessionUsage) Add(turn PromptUsage) {
	if u == nil {
		return
	}
	u.TotalTokens += turn.TotalTokens
	u.InputTokens += turn.InputTokens
	u.OutputTokens += turn.OutputTokens
	u.ThoughtTokens += turn.ThoughtTokens
	u.CachedReadTokens += turn.CachedReadTokens
	u.CachedWriteTokens += turn.CachedWriteTokens
	if turn.TotalTokens == 0 {
		u.TotalTokens += turn.InputTokens + turn.OutputTokens + turn.CachedReadTokens + turn.CachedWriteTokens
	}
}

// PromptTokens is the full prompt volume: input plus cache reads and writes.
// Agents report inputTokens without the cache counters (ACP treats them as
// separate parts of the prompt), so the sum is what pi's /session calls
// Input and what belongs next to the output count.
func (u SessionUsage) PromptTokens() int {
	return u.InputTokens + u.CachedReadTokens + u.CachedWriteTokens
}

// Tokens decodes the optional usage block. ok is false when it is absent,
// malformed, or reports no tokens at all.
func (r PromptResult) Tokens() (PromptUsage, bool) {
	if len(r.Usage) == 0 || string(r.Usage) == "null" {
		return PromptUsage{}, false
	}
	var usage PromptUsage
	if err := json.Unmarshal(r.Usage, &usage); err != nil {
		return PromptUsage{}, false
	}
	if usage.TotalTokens == 0 && usage.InputTokens == 0 && usage.OutputTokens == 0 &&
		usage.ThoughtTokens == 0 && usage.CachedReadTokens == 0 && usage.CachedWriteTokens == 0 {
		return PromptUsage{}, false
	}
	return usage, true
}

// UserEntryID decodes the private pi-acp entry id of the user message this
// prompt appended to the agent's session file. It is the durable fork point a
// turn ends at: forking at the next prompt's user message copies the branch up
// to this turn. Agents without that extension return "".
func (r PromptResult) UserEntryID() string {
	if len(r.Meta) == 0 || string(r.Meta) == "null" {
		return ""
	}
	var meta struct {
		PiAcp *struct {
			EntryID string `json:"entryId"`
		} `json:"piAcp"`
	}
	if json.Unmarshal(r.Meta, &meta) != nil || meta.PiAcp == nil {
		return ""
	}
	return strings.TrimSpace(meta.PiAcp.EntryID)
}

// CancelParams is the session/cancel notification.
type CancelParams struct {
	SessionID string `json:"sessionId"`
}

// SessionUpdateParams is the payload of session/update. Update is kept raw:
// ACP has several update kinds and adds more over time.
type SessionUpdateParams struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}
