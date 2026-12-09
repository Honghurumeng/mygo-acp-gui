package oneshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A response must be one complete JSON object, not JSONL, SSE or a different
// API's envelope. Content-Type is not required: local endpoints sometimes omit
// it, but the body must still satisfy the selected native response format.
func decodeNativeResponse(protocol Protocol, body []byte) (Result, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return Result{}, errors.New("empty response body")
	}
	if body[0] != '{' {
		return Result{}, errors.New("response is not a valid JSON object")
	}
	if !utf8.Valid(body) {
		return Result{}, errors.New("malformed JSON response")
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
		Type  string          `json:"type"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return Result{}, errors.New("malformed JSON response")
	}
	if nonNull(envelope.Error) || envelope.Type == "error" {
		diagnostic := errorDiagnostic(body)
		if diagnostic == "" {
			diagnostic = "upstream returned an error envelope"
		}
		return Result{}, fmt.Errorf("upstream error: %s", diagnostic)
	}
	switch protocol {
	case ProtocolOpenAI:
		return decodeOpenAI(body)
	case ProtocolAnthropic:
		return decodeAnthropic(body)
	case ProtocolGemini:
		return decodeGemini(body)
	default:
		return Result{}, ErrUnsupportedProtocol
	}
}

func nonNull(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

type openAIUsage struct {
	PromptTokens     *tokenCount `json:"prompt_tokens"`
	CompletionTokens *tokenCount `json:"completion_tokens"`
	TotalTokens      *tokenCount `json:"total_tokens"`
	PromptDetails    struct {
		CachedTokens *tokenCount `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		ReasoningTokens *tokenCount `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func decodeOpenAI(body []byte) (Result, error) {
	var response struct {
		Model   string      `json:"model"`
		Usage   openAIUsage `json:"usage"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
				Refusal string          `json:"refusal"`
				// reasoning_content and tool_calls are deliberately not read.
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &response) != nil {
		return Result{}, errors.New("malformed Chat Completions response")
	}
	if len(response.Choices) == 0 {
		return Result{}, errors.New("response contained no answer choice")
	}
	// Only the first native choice/candidate is the answer. Never concatenate
	// alternatives or skip a refused/thought-only first choice for a later one.
	choice := response.Choices[0]
	if choice.Message.Role != "" && choice.Message.Role != "assistant" {
		return Result{}, errors.New("response choice is not an assistant message")
	}
	if strings.TrimSpace(choice.Message.Refusal) != "" || blockedReason(choice.FinishReason) {
		return Result{}, errors.New("answer was blocked or refused")
	}
	text, err := openAIText(choice.Message.Content)
	if err != nil {
		return Result{}, err
	}
	usage := response.Usage
	tokens := Tokens{
		Input:      subtractCount(count(usage.PromptTokens), count(usage.PromptDetails.CachedTokens)),
		Output:     count(usage.CompletionTokens), // Includes reasoning_tokens already.
		Thought:    count(usage.CompletionDetails.ReasoningTokens),
		CachedRead: count(usage.PromptDetails.CachedTokens),
	}
	return answerResult(text, response.Model, withTotal(tokens, usage.TotalTokens))
}

func openAIText(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if !nonNull(raw) {
		return "", nil
	}
	if raw[0] == '"' {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return "", errors.New("malformed Chat Completions content")
		}
		return text, nil
	}
	var parts []struct {
		Type string          `json:"type"`
		Text json.RawMessage `json:"text"`
	}
	if raw[0] != '[' || json.Unmarshal(raw, &parts) != nil {
		return "", errors.New("malformed Chat Completions content")
	}
	var text strings.Builder
	for _, part := range parts {
		switch part.Type {
		case "refusal":
			return "", errors.New("answer was refused")
		case "text":
			value, ok := nativeText(part.Text)
			if !ok {
				return "", errors.New("malformed Chat Completions text part")
			}
			text.WriteString(value)
		}
	}
	return text.String(), nil
}

// Required text fields must really be strings, not absent or JSON null (which
// encoding/json otherwise accepts into a string). Non-text blocks are ignored.
func nativeText(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return "", false
	}
	return text, true
}

type anthropicUsage struct {
	InputTokens       *tokenCount `json:"input_tokens"`
	OutputTokens      *tokenCount `json:"output_tokens"`
	CacheReadTokens   *tokenCount `json:"cache_read_input_tokens"`
	CacheCreateTokens *tokenCount `json:"cache_creation_input_tokens"`
	TotalTokens       *tokenCount `json:"total_tokens"` // Optional; native Messages usually omits it.
}

func decodeAnthropic(body []byte) (Result, error) {
	var response struct {
		Model      string         `json:"model"`
		Role       string         `json:"role"`
		StopReason string         `json:"stop_reason"`
		Usage      anthropicUsage `json:"usage"`
		Content    []struct {
			Type string          `json:"type"`
			Text json.RawMessage `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(body, &response) != nil {
		return Result{}, errors.New("malformed Messages response")
	}
	if response.Role != "" && response.Role != "assistant" {
		return Result{}, errors.New("response is not an assistant message")
	}
	if blockedReason(response.StopReason) {
		return Result{}, errors.New("answer was blocked or refused")
	}
	var text strings.Builder
	for _, part := range response.Content {
		if part.Type == "refusal" {
			return Result{}, errors.New("answer was refused")
		}
		if part.Type == "text" {
			value, ok := nativeText(part.Text)
			if !ok {
				return Result{}, errors.New("malformed Messages text block")
			}
			text.WriteString(value)
		}
		// thinking, redacted_thinking, tool_use and tool_result are not text.
	}
	usage := response.Usage
	tokens := Tokens{
		Input:       count(usage.InputTokens), // Already excludes cache reads/writes.
		Output:      count(usage.OutputTokens),
		CachedRead:  count(usage.CacheReadTokens),
		CachedWrite: count(usage.CacheCreateTokens),
	}
	return answerResult(text.String(), response.Model, withTotal(tokens, usage.TotalTokens))
}

type geminiUsage struct {
	PromptTokens    *tokenCount `json:"promptTokenCount"`
	CandidateTokens *tokenCount `json:"candidatesTokenCount"`
	ThoughtTokens   *tokenCount `json:"thoughtsTokenCount"`
	CachedTokens    *tokenCount `json:"cachedContentTokenCount"`
	TotalTokens     *tokenCount `json:"totalTokenCount"`
}

type safetyRating struct {
	Blocked bool `json:"blocked"`
}

func decodeGemini(body []byte) (Result, error) {
	var response struct {
		ModelVersion   string      `json:"modelVersion"`
		Usage          geminiUsage `json:"usageMetadata"`
		PromptFeedback struct {
			BlockReason        string         `json:"blockReason"`
			BlockReasonMessage string         `json:"blockReasonMessage"`
			SafetyRatings      []safetyRating `json:"safetyRatings"`
		} `json:"promptFeedback"`
		Candidates []struct {
			FinishReason  string         `json:"finishReason"`
			FinishMessage string         `json:"finishMessage"`
			SafetyRatings []safetyRating `json:"safetyRatings"`
			Content       struct {
				Role  string `json:"role"`
				Parts []struct {
					Text    json.RawMessage `json:"text"`
					Thought bool            `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if json.Unmarshal(body, &response) != nil {
		return Result{}, errors.New("malformed generateContent response")
	}
	feedback := response.PromptFeedback
	if (feedback.BlockReason != "" && feedback.BlockReason != "BLOCK_REASON_UNSPECIFIED") || anyBlocked(feedback.SafetyRatings) {
		return Result{}, fmt.Errorf("prompt was blocked: %s %s", feedback.BlockReason, feedback.BlockReasonMessage)
	}
	if len(response.Candidates) == 0 {
		return Result{}, errors.New("response contained no answer candidate")
	}
	candidate := response.Candidates[0]
	reason := strings.ToUpper(strings.TrimSpace(candidate.FinishReason))
	if (reason != "" && reason != "STOP" && reason != "MAX_TOKENS") || anyBlocked(candidate.SafetyRatings) {
		return Result{}, fmt.Errorf("answer was blocked or did not complete: %s %s", candidate.FinishReason, candidate.FinishMessage)
	}
	if candidate.Content.Role != "" && candidate.Content.Role != "model" {
		return Result{}, errors.New("response candidate is not a model message")
	}
	var text strings.Builder
	for _, part := range candidate.Content.Parts {
		if part.Thought || len(part.Text) == 0 {
			continue
		}
		value, ok := nativeText(part.Text)
		if !ok {
			return Result{}, errors.New("malformed generateContent text part")
		}
		text.WriteString(value)
	}
	usage := response.Usage
	tokens := Tokens{
		Input:      subtractCount(count(usage.PromptTokens), count(usage.CachedTokens)),
		Output:     addCounts(count(usage.CandidateTokens), count(usage.ThoughtTokens)),
		Thought:    count(usage.ThoughtTokens),
		CachedRead: count(usage.CachedTokens),
	}
	return answerResult(text.String(), response.ModelVersion, withTotal(tokens, usage.TotalTokens))
}

func blockedReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "content_filter", "refusal", "blocked", "safety", "error", "aborted":
		return true
	default:
		return false
	}
}

func anyBlocked(ratings []safetyRating) bool {
	for _, rating := range ratings {
		if rating.Blocked {
			return true
		}
	}
	return false
}

func answerResult(text, model string, tokens Tokens) (Result, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{}, errors.New("response contained no answer text")
	}
	return Result{Text: text, Model: strings.TrimSpace(model), Tokens: tokens}, nil
}

const maxTokenCount = int(^uint(0) >> 1)

// Native usage counters are integer JSON numbers, not numeric strings. Clamp
// negatives and overflow rather than letting invalid accounting become negative.
// A pointer distinguishes an absent/null total from an explicit (even zero) total.
type tokenCount int

func (c *tokenCount) UnmarshalJSON(raw []byte) error {
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		if !errors.Is(err, strconv.ErrRange) {
			return errors.New("invalid token count")
		}
		if len(raw) > 0 && raw[0] == '-' {
			*c = 0
		} else {
			*c = tokenCount(maxTokenCount)
		}
		return nil
	}
	if n < 0 {
		n = 0
	}
	if n > int64(maxTokenCount) {
		n = int64(maxTokenCount)
	}
	*c = tokenCount(n)
	return nil
}

func count(value *tokenCount) int {
	if value == nil {
		return 0
	}
	return int(*value)
}

func subtractCount(total, cached int) int {
	if cached >= total {
		return 0
	}
	return total - cached
}

func addCounts(values ...int) int {
	total := 0
	for _, value := range values {
		if value > maxTokenCount-total {
			return maxTokenCount
		}
		total += value
	}
	return total
}

func withTotal(tokens Tokens, reported *tokenCount) Tokens {
	if reported != nil {
		tokens.Total = count(reported)
	} else {
		tokens.Total = addCounts(tokens.Input, tokens.Output, tokens.CachedRead, tokens.CachedWrite)
	}
	return tokens
}

func responseError(protocol Protocol, status int, diagnostic, key string) error {
	return fmt.Errorf("one-off %s HTTP %d: %s", protocol, status, safeDiagnostic(diagnostic, key))
}

// Only diagnostics use error envelopes; they never convert an answer format.
func errorDiagnostic(body []byte) string {
	body = bytes.TrimSpace(body)
	var fields map[string]json.RawMessage
	if len(body) > 0 && body[0] == '{' && json.Unmarshal(body, &fields) == nil {
		if nonNull(fields["error"]) {
			if message := errorMessage(fields["error"]); message != "" {
				return message
			}
		}
		for _, name := range []string{"message", "detail"} {
			var message string
			if json.Unmarshal(fields[name], &message) == nil && strings.TrimSpace(message) != "" {
				return message
			}
		}
		return ""
	}
	var message string
	if json.Unmarshal(body, &message) == nil {
		return message
	}
	return string(body)
}

func errorMessage(raw json.RawMessage) string {
	var message string
	if json.Unmarshal(raw, &message) == nil {
		return message
	}
	var object struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Status  string `json:"status"`
	}
	if json.Unmarshal(raw, &object) == nil {
		if object.Message != "" {
			return object.Message
		}
		if object.Status != "" {
			return object.Status
		}
		if object.Type != "error" {
			return object.Type
		}
	}
	return ""
}

func safeDiagnostic(message, key string) string {
	if key != "" {
		encoded, _ := json.Marshal(key)
		ascii := strconv.QuoteToASCII(key)
		variants := []string{key, string(encoded[1 : len(encoded)-1]), ascii[1 : len(ascii)-1],
			url.QueryEscape(key), url.PathEscape(key), html.EscapeString(key)}
		seen := make(map[string]bool, len(variants))
		var replacements []string
		for _, variant := range variants {
			if variant != "" && !seen[variant] {
				replacements = append(replacements, variant, "[redacted]")
				seen[variant] = true
			}
		}
		// Redact before truncation so a key crossing the cap is not partially shown.
		message = strings.NewReplacer(replacements...).Replace(message)
	}
	message = strings.ToValidUTF8(message, "\uFFFD")
	message = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, message)
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > maxErrorDiagnostic {
		message = message[:maxErrorDiagnostic-3]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
		message += "..."
	}
	return message
}
