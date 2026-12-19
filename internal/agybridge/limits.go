package agybridge

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// limitsFor returns the configured token limits for a model. The zero value
// leaves agy's own defaults in place.
func (b *gateway) limitsFor(model string) ModelLimits {
	return b.config.Limits[model]
}

// applyMaxOutputTokens replaces generationConfig.maxOutputTokens with the
// configured value for a model. It is applied before protocol translation, so
// OpenAI receives max_tokens and Anthropic receives the equivalent Messages
// field through the normal translator. An empty limit returns the request
// untouched.
func applyMaxOutputTokens(body []byte, maxOutputTokens int) ([]byte, error) {
	if maxOutputTokens <= 0 {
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
	config := reasoningObject(parsed, "generationConfig")
	config["maxOutputTokens"] = maxOutputTokens
	return json.Marshal(parsed)
}

// curatedModels expands the edited id list with the configured limits, in the
// user's order, for the gateway model catalog agy reads.
func (b *gateway) curatedModels() []ModelInfo {
	models := make([]ModelInfo, 0, len(b.config.Models))
	for _, id := range b.config.Models {
		limits := b.config.Limits[id]
		models = append(models, ModelInfo{
			ID:              id,
			ContextWindow:   limits.ContextWindow,
			MaxOutputTokens: limits.MaxOutputTokens,
		})
	}
	return models
}
