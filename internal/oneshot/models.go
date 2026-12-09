package oneshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const DefaultModelsTimeout = 20 * time.Second

const (
	maxModelPages   = 32
	maxModelEntries = 10000
	maxModelCursor  = 4096
)

// ListModels explicitly reads the configured endpoint's native catalog. It
// needs no model, does not select one, and returns no partial list on failure.
// Gemini exposes only generateContent models when capabilities are supplied.
func ListModels(ctx context.Context, config Config) ([]string, error) {
	if err := config.ValidateModelList(); err != nil {
		return nil, err
	}
	config = config.Normalize()
	protocol := config.EffectiveProtocol()
	endpoint, err := modelsEndpointURL(config)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultModelsTimeout)
	defer cancel()
	cursorKey := ""
	switch protocol {
	case ProtocolAnthropic:
		cursorKey = "after_id"
	case ProtocolGemini:
		cursorKey = "pageToken"
	}
	cursors := map[string]bool{}
	if cursor := endpoint.Query().Get(cursorKey); cursorKey != "" && cursor != "" {
		cursors[cursor] = true
	}
	ids := map[string]bool{}
	totalBytes, totalEntries := 0, 0
	for page := 0; page < maxModelPages; page++ {
		body, status, err := requestJSON(ctx, config, http.MethodGet, endpoint, nil, maxResponseBytes-totalBytes)
		if err != nil {
			return nil, err
		}
		totalBytes += len(body)
		models, cursor, entries, err := decodeModelPage(protocol, body)
		if err != nil {
			return nil, responseError(protocol, status, err.Error(), config.APIKey)
		}
		totalEntries += entries
		if totalEntries > maxModelEntries {
			return nil, responseError(protocol, status, "model list exceeds the 10000 entry limit", config.APIKey)
		}
		for _, id := range models {
			ids[id] = true
		}
		if err := contextError(ctx, protocol, status); err != nil {
			return nil, err
		}
		if cursor == "" {
			models := make([]string, 0, len(ids))
			for id := range ids {
				models = append(models, id)
			}
			slices.Sort(models)
			return models, nil
		}
		if len(cursor) > maxModelCursor || !utf8.ValidString(cursor) || hasControl(cursor) || cursors[cursor] {
			return nil, responseError(protocol, status, "invalid or repeated model-list pagination cursor", config.APIKey)
		}
		cursors[cursor] = true
		endpoint.RawQuery = modelCursorQuery(endpoint.RawQuery, cursorKey, cursor)
	}
	return nil, fmt.Errorf("one-off %s model list exceeds the %d page limit", protocol, maxModelPages)
}

// Complete generation endpoints and catalog URLs are accepted as well as API
// roots. Work with decoded and escaped prefixes together, never path.Join;
// proxy routes, explicit versions and the original query remain untouched.
func modelsEndpointURL(config Config) (*url.URL, error) {
	u, err := safeBaseURL(config.BaseURL)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(u.Path, "/models") {
		return u, nil
	}
	root := u.Path
	switch config.EffectiveProtocol() {
	case ProtocolOpenAI:
		root = strings.TrimSuffix(root, "/chat/completions")
	case ProtocolAnthropic:
		root = strings.TrimSuffix(root, "/messages")
	case ProtocolGemini:
		if strings.HasSuffix(root, ":generateContent") {
			route := "/models/" + geminiModelPath(config.Model) + ":generateContent"
			if config.Model != "" && strings.HasSuffix(root, route) {
				root = strings.TrimSuffix(root, route)
			} else if index := strings.LastIndex(root, "/models/"); index >= 0 {
				root = root[:index]
			} else {
				return nil, ErrInvalidURL
			}
		}
	default:
		return nil, ErrUnsupportedProtocol
	}
	u.RawPath = escapedPathPrefix(u.EscapedPath(), len(root)) + "/models"
	u.Path = root + "/models"
	return u, nil
}

func escapedPathPrefix(path string, decodedBytes int) string {
	i := 0
	for n := 0; n < decodedBytes && i < len(path); n++ {
		if path[i] == '%' {
			i += 3
		} else {
			i++
		}
	}
	return path[:i]
}

// Replace only the native pagination key. Re-encoding the whole query would
// reorder or change user-supplied proxy/authentication parameters.
func modelCursorQuery(query, key, cursor string) string {
	parts := []string{}
	if query != "" {
		for _, part := range strings.Split(query, "&") {
			name, _, _ := strings.Cut(part, "=")
			decoded, _ := url.QueryUnescape(name)
			if decoded != key {
				parts = append(parts, part)
			}
		}
	}
	parts = append(parts, key+"="+url.QueryEscape(cursor))
	return strings.Join(parts, "&")
}

func decodeModelPage(protocol Protocol, body []byte) ([]string, string, int, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' || !utf8.Valid(body) {
		return nil, "", 0, errors.New("model list is not a valid JSON object")
	}
	var envelope struct {
		Error         json.RawMessage `json:"error"`
		Type          string          `json:"type"`
		Data          json.RawMessage `json:"data"`
		Models        json.RawMessage `json:"models"`
		HasMore       bool            `json:"has_more"`
		LastID        string          `json:"last_id"`
		NextPageToken string          `json:"nextPageToken"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return nil, "", 0, errors.New("malformed model-list response")
	}
	if nonNull(envelope.Error) || envelope.Type == "error" {
		diagnostic := errorDiagnostic(body)
		if diagnostic == "" {
			diagnostic = "upstream returned an error envelope"
		}
		return nil, "", 0, fmt.Errorf("upstream error: %s", diagnostic)
	}
	raw := envelope.Data
	if protocol == ProtocolGemini {
		raw = envelope.Models
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, "", 0, errors.New("model-list response is missing its native array")
	}
	var models []struct {
		ID                         string   `json:"id"`
		Name                       string   `json:"name"`
		SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	}
	if json.Unmarshal(raw, &models) != nil {
		return nil, "", 0, errors.New("malformed model-list entries")
	}
	ids := make([]string, 0, len(models))
	for _, model := range models {
		id := model.ID
		if protocol == ProtocolGemini {
			if len(model.SupportedGenerationMethods) > 0 && !slices.Contains(model.SupportedGenerationMethods, "generateContent") {
				continue
			}
			id = model.Name
		}
		if !utf8.ValidString(id) || hasControl(id) {
			continue
		}
		id = strings.TrimSpace(id)
		if protocol == ProtocolGemini {
			id = strings.TrimPrefix(id, "models/")
		}
		if id != "" && safeModel(id) {
			ids = append(ids, id)
		}
	}
	cursor := ""
	switch protocol {
	case ProtocolAnthropic:
		if envelope.HasMore {
			cursor = envelope.LastID
			if cursor == "" {
				return nil, "", 0, errors.New("model-list pagination is missing last_id")
			}
		}
	case ProtocolGemini:
		cursor = envelope.NextPageToken
	}
	return ids, cursor, len(models), nil
}
