package agybridge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// reasoningFor is the effort the settings panel forces on this model's turns.
// An empty result leaves the request to agy and the endpoint, which is what a
// model with no configured value gets.
func (b *gateway) reasoningFor(model string) string {
	return b.config.Reasoning[model]
}

func applyReasoningLevel(body []byte, protocol Protocol, effort string) ([]byte, error) {
	if effort == "" {
		return body, nil
	}
	var parsed map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	if parsed == nil {
		return nil, fmt.Errorf("request: expected JSON object")
	}
	switch protocol {
	case ProtocolGemini:
		config := reasoningObject(parsed, "generationConfig")
		thinking := reasoningObject(config, "thinkingConfig")
		delete(thinking, "thinkingLevel")
		delete(thinking, "thinkingBudget")
		if strings.EqualFold(effort, "off") {
			effort = "0"
		}
		if budget, err := strconv.ParseInt(effort, 10, 32); err == nil {
			thinking["thinkingBudget"] = budget
			if budget == 0 {
				thinking["includeThoughts"] = false
			}
		} else {
			thinking["thinkingLevel"] = strings.ToUpper(effort)
		}
	case ProtocolAnthropic:
		output, _ := parsed["output_config"].(map[string]any)
		if effort == "off" {
			parsed["thinking"] = map[string]any{"type": "disabled"}
			delete(output, "effort")
			if len(output) == 0 {
				delete(parsed, "output_config")
			}
		} else {
			thinking := reasoningObject(parsed, "thinking")
			thinking["type"] = "adaptive"
			delete(thinking, "budget_tokens")
			reasoningObject(parsed, "output_config")["effort"] = effort
		}
	case ProtocolOpenAI:
		delete(parsed, "reasoning")
		parsed["reasoning_effort"] = effort
	}
	return json.Marshal(parsed)
}

func reasoningObject(body map[string]any, key string) map[string]any {
	if object, ok := body[key].(map[string]any); ok {
		return object
	}
	object := make(map[string]any)
	body[key] = object
	return object
}
