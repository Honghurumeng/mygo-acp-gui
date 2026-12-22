package acp

import (
	"encoding/json"
	"strings"
)

// ProtocolVersion is the ACP protocol version this client speaks.
const ProtocolVersion = 1

// Implementation identifies a client or an agent in initialize.
type Implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

// FileSystemCapabilities mirrors ACP's fs client capabilities.
type FileSystemCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

// SubagentCapabilities declares that the client can receive child-session
// updates for an agent-managed subagent. Standard ACP v1 only requires the
// presence of the object; fields may be added by later protocol revisions.
type SubagentCapabilities struct{}

// MetaOpenCodeChildSessionUpdates is OpenCode's private initialize flag. A
// client that sets it in clientCapabilities._meta receives the complete
// child-session stream (text, tools and status) as
// opencode/session/child_update extension notifications; without it OpenCode
// only forwards the child's first tool calls on the parent envelope.
const MetaOpenCodeChildSessionUpdates = "opencode/child-session-updates"

// ClientCapabilities is sent in initialize. The GUI deliberately advertises
// no filesystem or terminal access: agents work in the workspace themselves
// and the client only renders updates and asks the user about permissions.
// Meta carries private extension flags; agents that do not know a key ignore
// it.
type ClientCapabilities struct {
	Fs          FileSystemCapabilities   `json:"fs"`
	Terminal    bool                     `json:"terminal"`
	Subagents   *SubagentCapabilities    `json:"subagents,omitempty"`
	Elicitation *ElicitationCapabilities `json:"elicitation,omitempty"`
	Meta        map[string]any           `json:"_meta,omitempty"`
}

// DefaultClientCapabilities returns the fixed capabilities of this client.
func DefaultClientCapabilities() ClientCapabilities {
	return ClientCapabilities{
		Fs: FileSystemCapabilities{
			ReadTextFile:  false,
			WriteTextFile: false,
		},
		Terminal:    false,
		Subagents:   &SubagentCapabilities{},
		Elicitation: &ElicitationCapabilities{Form: &ElicitationFormCapabilities{}},
		Meta: map[string]any{
			MetaOpenCodeChildSessionUpdates: true,
		},
	}
}

// InitializeParams is the request sent to an agent on connect.
type InitializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
	ClientInfo         *Implementation    `json:"clientInfo,omitempty"`
}

// AuthMethod is an agent-provided way to authenticate (e.g. pi's terminal
// login). Args are the arguments of the login command.
type AuthMethod struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Type        string            `json:"type,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
}

// InitializeResult is the agent's initialize response. Unknown fields are
// ignored so newer adapters do not break the client.
type InitializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentInfo         *Implementation   `json:"agentInfo,omitempty"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities,omitempty"`
	AuthMethods       []AuthMethod      `json:"authMethods,omitempty"`
}

// PromptCapabilities says which prompt content kinds the agent accepts.
type PromptCapabilities struct {
	Audio           bool `json:"audio"`
	Image           bool `json:"image"`
	EmbeddedContext bool `json:"embeddedContext"`
}

// MCPCapabilities says which MCP transports the agent supports.
type MCPCapabilities struct {
	HTTP bool `json:"http"`
	SSE  bool `json:"sse"`
}

// SessionCapabilities marks optional session methods. A present field (even
// an empty object) means the agent supports it.
type SessionCapabilities struct {
	List      json.RawMessage `json:"list,omitempty"`
	Close     json.RawMessage `json:"close,omitempty"`
	Subagents json.RawMessage `json:"subagents,omitempty"`
}

// AgentCapabilities is the initialize capability block. Meta keeps the
// adapter-specific announcements ACP has no field for: pi-acp lists its
// private session control methods there, which is how the client knows a
// fork at a turn is available without guessing from the agent id.
type AgentCapabilities struct {
	LoadSession         bool                `json:"loadSession"`
	PromptCapabilities  PromptCapabilities  `json:"promptCapabilities"`
	MCPCapabilities     MCPCapabilities     `json:"mcpCapabilities"`
	SessionCapabilities SessionCapabilities `json:"sessionCapabilities"`
	Meta                json.RawMessage     `json:"_meta,omitempty"`
}

// PiSessionControl reports whether the agent announced one of pi-acp's
// private session control methods, named by its short form (`fork`, `clone`,
// `new`, `fork-messages`). Those methods are pi-acp's own extension, not ACP:
// an agent that does not announce them answers -32601.
func (c AgentCapabilities) PiSessionControl(method string) bool {
	method = strings.TrimSpace(method)
	if method == "" || len(c.Meta) == 0 {
		return false
	}
	var meta struct {
		PiAcp *struct {
			Methods []string `json:"sessionControl"`
		} `json:"piAcp"`
	}
	if json.Unmarshal(c.Meta, &meta) != nil || meta.PiAcp == nil {
		return false
	}
	for _, name := range meta.PiAcp.Methods {
		// The announcement carries the method as the client calls it, so
		// `piAcp/session/fork` is the same control as `fork`.
		if short := strings.TrimPrefix(strings.TrimSpace(name), piSessionControlNamespace); short == method {
			return true
		}
	}
	return false
}

// piSessionControlNamespace is the private namespace pi-acp's session control
// methods live in.
const piSessionControlNamespace = "piAcp/session/"
