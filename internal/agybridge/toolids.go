package agybridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// stampToolCallIDs gives every function call and its result an explicit id on
// the Gemini body, before the translation runs.
//
// Gemini's wire format lets both sides carry an `id`, but the CLI leaves it out
// and pairs a function call with its result by name and position. An OpenAI or
// Anthropic endpoint pairs them by id, and the translation library falls back to
// a request-scoped id when the Gemini side has none, so a conversation the CLI
// replays in a different order (or with a missing block) would pair the wrong
// result with the wrong call. Writing a content-derived id makes the pairing
// explicit and stable across turns.
func (b *gateway) stampToolCallIDs(body []byte) ([]byte, error) {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	contents, _ := parsed["contents"].([]any)
	if len(contents) == 0 {
		return body, nil
	}
	pending := make(map[string][]string, 4)
	changed := false
	for _, rawContent := range contents {
		content, ok := rawContent.(map[string]any)
		if !ok {
			continue
		}
		parts, _ := content["parts"].([]any)
		for _, rawPart := range parts {
			part, ok := rawPart.(map[string]any)
			if !ok {
				continue
			}
			if call, ok := part["functionCall"].(map[string]any); ok {
				name, _ := call["name"].(string)
				id, _ := call["id"].(string)
				if id == "" {
					id = toolCallID(name, call["args"])
					call["id"] = id
					changed = true
				}
				if name != "" {
					pending[name] = append(pending[name], id)
				}
				continue
			}
			if result, ok := part["functionResponse"].(map[string]any); ok {
				name, _ := result["name"].(string)
				if id, _ := result["id"].(string); id == "" && len(pending[name]) > 0 {
					result["id"] = pending[name][0]
					pending[name] = pending[name][1:]
					changed = true
				}
			}
		}
	}
	if !changed {
		return body, nil
	}
	stamped, err := json.Marshal(parsed)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	return stamped, nil
}

// toolCallID derives a stable id from a function call's name and arguments, so
// the same call keeps its id when the CLI replays the conversation.
func toolCallID(name string, arguments any) string {
	encoded, _ := json.Marshal(arguments)
	digest := sha256.Sum256(append([]byte(name+"\x00"), encoded...))
	return "agycall_" + hex.EncodeToString(digest[:12])
}
