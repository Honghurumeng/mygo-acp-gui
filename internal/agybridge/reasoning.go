package agybridge

import (
	"encoding/json"
	"strings"
)

// reasoningField is the extension field DeepSeek-style OpenAI-compatible
// endpoints use for their thinking text. The translation library treats it as
// an unsupported extension and refuses the whole turn ("unsupported Chat
// stream delta" / "unsupported Chat response extension"), which used to end
// every answer with "translation stream is closed". The bridge therefore takes
// the field out, keeps the text and adds it back as a Gemini thought part, so
// agy shows it above the answer like its own reasoning.
const reasoningField = "reasoning_content"

// stripStreamReasoning removes reasoning_field from one Chat SSE payload and
// returns the reasoning text it carried. A payload without the field is
// returned unchanged, so the translation still sees the endpoint's own bytes.
func stripStreamReasoning(payload []byte) ([]byte, string) {
	var chunk map[string]any
	if err := json.Unmarshal(payload, &chunk); err != nil {
		return payload, ""
	}
	choices, _ := chunk["choices"].([]any)
	var thinking strings.Builder
	changed := false
	for _, raw := range choices {
		choice, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		delta, ok := choice["delta"].(map[string]any)
		if !ok {
			continue
		}
		text, ok := delta[reasoningField].(string)
		if !ok {
			continue
		}
		delete(delta, reasoningField)
		thinking.WriteString(text)
		changed = true
	}
	if !changed {
		return payload, ""
	}
	cleaned, err := json.Marshal(chunk)
	if err != nil {
		return payload, ""
	}
	return cleaned, thinking.String()
}

// stripResponseReasoning is the complete-response form of
// stripStreamReasoning: the field lives on choices[].message.
func stripResponseReasoning(raw []byte) ([]byte, string) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return raw, ""
	}
	choices, _ := body["choices"].([]any)
	var thinking strings.Builder
	changed := false
	for _, rawChoice := range choices {
		choice, ok := rawChoice.(map[string]any)
		if !ok {
			continue
		}
		message, ok := choice["message"].(map[string]any)
		if !ok {
			continue
		}
		text, ok := message[reasoningField].(string)
		if !ok {
			continue
		}
		delete(message, reasoningField)
		thinking.WriteString(text)
		changed = true
	}
	if !changed {
		return raw, ""
	}
	cleaned, err := json.Marshal(body)
	if err != nil {
		return raw, ""
	}
	return cleaned, thinking.String()
}

// prependThought adds reasoning text as the thought part agy renders above the
// answer. Gemini puts thoughts before the answer text they belong to.
func prependThought(response map[string]any, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	thought := map[string]any{"text": text, "thought": true}
	candidates, _ := response["candidates"].([]any)
	if len(candidates) == 0 {
		response["candidates"] = []any{map[string]any{
			"index":   0,
			"content": map[string]any{"role": "model", "parts": []any{thought}},
		}}
		return
	}
	for _, raw := range candidates {
		candidate, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		content, ok := candidate["content"].(map[string]any)
		if !ok {
			content = map[string]any{"role": "model"}
			candidate["content"] = content
		}
		parts, _ := content["parts"].([]any)
		content["parts"] = append([]any{thought}, parts...)
	}
}
