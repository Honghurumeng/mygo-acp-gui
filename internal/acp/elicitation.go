package acp

import "encoding/json"

// MethodElicitationCreate is the ACP request an agent sends when it needs a
// structured answer from the user. The GUI advertises only form elicitation:
// the agent supplies a JSON schema and the client returns the submitted form
// values. Antigravity's ask_question tool uses it for its multiple-choice
// questions and free-form "Other" answers.
const MethodElicitationCreate = "elicitation/create"

// Elicitation result actions.
const (
	ElicitationAccept  = "accept"
	ElicitationDecline = "decline"
	ElicitationCancel  = "cancel"
)

// ElicitationCapabilities advertises the elicitation modes a client supports.
type ElicitationCapabilities struct {
	Form *ElicitationFormCapabilities `json:"form,omitempty"`
}

// ElicitationFormCapabilities marks form elicitation support. It has no
// fields in ACP; the empty object is the capability.
type ElicitationFormCapabilities struct{}

// ElicitationParams is the payload of elicitation/create.
type ElicitationParams struct {
	SessionID       string          `json:"sessionId"`
	ToolCallID      string          `json:"toolCallId,omitempty"`
	Mode            string          `json:"mode"`
	Message         string          `json:"message,omitempty"`
	RequestedSchema json.RawMessage `json:"requestedSchema,omitempty"`
}

// ElicitationResult is the response to elicitation/create. Content carries
// the form values when Action is accept; it is omitted for decline/cancel.
type ElicitationResult struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// AcceptElicitation returns the form values to the agent.
func AcceptElicitation(content map[string]any) ElicitationResult {
	return ElicitationResult{Action: ElicitationAccept, Content: content}
}

// CancelledElicitation tells the agent the user skipped the request.
func CancelledElicitation() ElicitationResult {
	return ElicitationResult{Action: ElicitationCancel}
}

// DeclinedElicitation tells the agent the user declined to answer.
func DeclinedElicitation() ElicitationResult {
	return ElicitationResult{Action: ElicitationDecline}
}
