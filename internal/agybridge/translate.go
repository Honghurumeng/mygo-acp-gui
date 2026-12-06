package agybridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	translation "github.com/Token-360/llm-protocol-translator"
)

const (
	// generateAction and streamAction are the Gemini generation methods agy
	// uses. The CLI only calls the streaming one.
	generateAction = "generateContent"
	streamAction   = "streamGenerateContent"

	// maxRequestBytes bounds one turn's request. agy's own turn with all its
	// tools is around 40 KB; a conversation that grew to megabytes is not a
	// shape the bridge should forward.
	maxRequestBytes = 32 << 20

	// maxModelBytes bounds a model-list reply.
	maxModelBytes = 4 << 20

	// maxToolRoundTrips bounds how often the bridge lets one turn return a
	// function call it already returned. A model that keeps asking for the
	// same tool starves the CLI: agy reuses the answer and asks again, so the
	// bridge answers the repetition with text instead.
	maxToolRoundTrips = 3
)

// upstreamTurn translates one Gemini turn, calls the endpoint and translates
// the answer back. A nil response with a nil error means the endpoint refused
// to stream, so the caller retries without the streaming flag.
func (b *gateway) upstreamTurn(r *http.Request, model string, body []byte, stream bool, effort string) (map[string]any, error) {
	ctx := r.Context()
	target := b.targetProtocol()
	request := translation.RequestOptions{Model: model, Stream: &stream, DropUnsupportedParameters: true}

	// agy pairs a function call with its result by name and position, while an
	// OpenAI or Anthropic endpoint pairs them by id. Stamp the ids on the
	// Gemini body first: their value is derived from the call itself, so the
	// same call keeps its id when the CLI replays the conversation.
	body, err := b.stampToolCallIDs(body)
	if err != nil {
		return nil, err
	}
	requestBody, err := translation.TranslateRequestWithOptions(translation.GenerateContent, target, json.RawMessage(body), request)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	requestBody, err = applyReasoningLevel(requestBody, b.config.Protocol, effort)
	if err != nil {
		return nil, err
	}
	if b.config.Tools == ToolDrop {
		requestBody, err = dropTools(requestBody)
		if err != nil {
			return nil, err
		}
	}

	httpRequest, err := b.newUpstreamRequest(ctx, requestBody, stream)
	if err != nil {
		return nil, err
	}
	response, err := b.config.HTTPClient.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("upstream: %w", err)
	}
	defer response.Body.Close()

	if stream && isStreamRefusal(response) {
		// The endpoint does not implement the streaming call; the caller
		// retries with a complete request.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<16))
		return nil, nil
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
		return nil, fmt.Errorf("upstream %d: %s", response.StatusCode, upstreamMessage(raw))
	}

	if !stream {
		raw, err := io.ReadAll(io.LimitReader(response.Body, maxRequestBytes))
		if err != nil {
			return nil, fmt.Errorf("upstream: %w", err)
		}
		// A provider's thinking text is an extension the translation refuses;
		// the bridge carries it as a Gemini thought instead.
		raw, thinking := stripResponseReasoning(raw)
		translated, err := translation.TranslateResponseWithOptions(translation.GenerateContent, target, raw,
			translation.ResponseOptions{Model: model, ID: responseID(model)})
		if err != nil {
			return nil, fmt.Errorf("response: %w", err)
		}
		var out map[string]any
		if err := json.Unmarshal(translated, &out); err != nil {
			return nil, fmt.Errorf("response: %w", err)
		}
		prependThought(out, thinking)
		return b.breakToolLoop(out), nil
	}

	translated, err := b.translateStream(ctx, response.Body, model)
	if err != nil {
		return nil, err
	}
	return b.breakToolLoop(translated), nil
}

// translateStream folds the endpoint's stream into one complete Gemini
// response. agy waits for a body it can read while it streams, so the caller
// replays the result as frames: a bridge that has to reset on a tool loop or
// fall back to a complete call cannot emit frames it might have to take back.
func (b *gateway) translateStream(ctx context.Context, body io.Reader, model string) (map[string]any, error) {
	target := b.targetProtocol()
	translation, err := translation.NewStreamTranslator(translation.GenerateContent, target, model, responseID(model))
	if err != nil {
		return nil, fmt.Errorf("stream: %w", err)
	}
	thinking, err := pumpStream(ctx, body, translation)
	if err != nil {
		return nil, err
	}
	raw, err := translation.ResponseJSON()
	if err != nil {
		return nil, fmt.Errorf("stream: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("stream: %w", err)
	}
	prependThought(out, thinking)
	return out, nil
}

// pumpStream feeds every SSE payload of the endpoint's reply to the
// translation and returns the reasoning text it carried. A malformed frame is
// skipped: an endpoint that appends a comment or a keep-alive must not fail the
// turn. A frame the translation rejects is a real failure: keeping the loop
// silent there used to turn one unsupported extension into "translation stream
// is closed" for the whole answer.
func pumpStream(ctx context.Context, body io.Reader, translation *translation.StreamTranslator) (string, error) {
	reader := newSSEReader(body)
	var thinking strings.Builder
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		payload, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("stream: %w", err)
		}
		if len(bytes.TrimSpace(payload)) == 0 {
			continue
		}
		payload, reasoning := stripStreamReasoning(payload)
		thinking.WriteString(reasoning)
		if _, err := translation.Push(payload); err != nil {
			return "", fmt.Errorf("stream frame: %w", err)
		}
	}
	if _, err := translation.Finish(); err != nil {
		return "", fmt.Errorf("stream: %w", err)
	}
	return thinking.String(), nil
}

// targetProtocol maps the bridge's protocol to the translation library's.
func (b *gateway) targetProtocol() translation.Protocol {
	if b.config.Protocol == ProtocolAnthropic {
		return translation.Messages
	}
	return translation.ChatCompletions
}

// newUpstreamRequest builds the call for the configured endpoint.
func (b *gateway) newUpstreamRequest(ctx context.Context, body []byte, stream bool) (*http.Request, error) {
	endpoint := b.config.BaseURL + "/chat/completions"
	if b.targetProtocol() == translation.Messages {
		endpoint = b.config.BaseURL + "/messages"
	}
	if stream {
		// The translation sets the body's stream flag; keep the URL stable.
		endpoint = strings.TrimSpace(endpoint)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("upstream: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if stream {
		request.Header.Set("Accept", "text/event-stream")
	}
	// Claude requires an explicit version header; the encoder does not add it
	// because the transport is the caller's business.
	request.Header.Set("anthropic-version", "2023-06-01")
	b.applyHeaders(request.Header)
	return request, nil
}

// isStreamRefusal reports whether a failed stream request means "this endpoint
// has no streaming call". A 400/404/405/501 on a stream request is the shape
// those endpoints use; a real error (auth, quota, bad model) keeps its status
// so the message reaches the user.
func isStreamRefusal(response *http.Response) bool {
	if response.StatusCode < 400 {
		return false
	}
	switch response.StatusCode {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusNotAcceptable, http.StatusNotImplemented:
	default:
		return false
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	response.Body = io.NopCloser(bytes.NewReader(raw))
	text := strings.ToLower(string(raw))
	for _, hint := range []string{"stream", "not supported", "unsupported", "not implemented", "invalid_request"} {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}

// upstreamMessage extracts a readable message from a failed reply.
func upstreamMessage(raw []byte) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &parsed); err == nil {
		if parsed.Error.Message != "" {
			return truncate(parsed.Error.Message, 400)
		}
		if parsed.Message != "" {
			return truncate(parsed.Message, 400)
		}
	}
	return truncate(strings.TrimSpace(string(raw)), 400)
}

// dropTools removes the tool declarations from a translated request.
func dropTools(body []byte) ([]byte, error) {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	delete(parsed, "tools")
	delete(parsed, "tool_choice")
	cleaned, err := json.Marshal(parsed)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	return cleaned, nil
}

// breakToolLoop rewrites an answer that asks for a tool the same turn already
// asked for. The CLI answers the same function call with the same result and
// keeps every round trip in the conversation, so an endpoint that ignores the
// tool result grows one turn into thousands of messages (see docs/design/agy.md).
// Replacing the repetition with text ends the turn with something the user can
// read instead of a runaway process.
func (b *gateway) breakToolLoop(response map[string]any) map[string]any {
	calls := functionCalls(response)
	if len(calls) <= maxToolRoundTrips {
		return response
	}
	seen := make(map[string]int, len(calls))
	var repeated []string
	for _, call := range calls {
		key := call.name + "\x00" + call.arguments
		seen[key]++
		if seen[key] > 1 && !containsString(repeated, call.name) {
			repeated = append(repeated, call.name)
		}
	}
	if len(repeated) == 0 {
		return response
	}
	sort.Strings(repeated)
	notice := fmt.Sprintf("The endpoint kept requesting the same tool (%s) without making progress, so this turn stopped to avoid a loop. Give the user a short answer instead.", strings.Join(repeated, ", "))
	replaceCandidates(response, notice)
	return response
}

type functionCall struct {
	name      string
	arguments string
}

// functionCalls reads the function calls of a complete Gemini response.
func functionCalls(response map[string]any) []functionCall {
	candidates, _ := response["candidates"].([]any)
	calls := make([]functionCall, 0, 4)
	for _, raw := range candidates {
		candidate, _ := raw.(map[string]any)
		content, _ := candidate["content"].(map[string]any)
		parts, _ := content["parts"].([]any)
		for _, rawPart := range parts {
			part, _ := rawPart.(map[string]any)
			call, ok := part["functionCall"].(map[string]any)
			if !ok {
				continue
			}
			name, _ := call["name"].(string)
			arguments, _ := json.Marshal(call["args"])
			calls = append(calls, functionCall{name: name, arguments: string(arguments)})
		}
	}
	return calls
}

// replaceCandidates replaces every candidate's parts with one text part.
func replaceCandidates(response map[string]any, text string) {
	candidates, _ := response["candidates"].([]any)
	if len(candidates) == 0 {
		response["candidates"] = []any{map[string]any{
			"index":   0,
			"content": map[string]any{"role": "model", "parts": []any{map[string]any{"text": text}}},
		}}
		return
	}
	for _, raw := range candidates {
		candidate, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		candidate["content"] = map[string]any{"role": "model", "parts": []any{map[string]any{"text": text}}}
		if candidate["finishReason"] == nil {
			candidate["finishReason"] = "STOP"
		}
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

// responseID builds a stable ID for one answer.
func responseID(model string) string {
	return "agybridge-" + sanitizeID(model) + "-" + fmt.Sprint(time.Now().UnixNano())
}

func sanitizeID(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "model"
	}
	return truncate(b.String(), 60)
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "…"
}
