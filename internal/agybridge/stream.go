package agybridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// ListModels reads the endpoint's catalog for the settings panel, so the user
// can start from what the endpoint serves and then edit the list. It uses the
// same code path the bridge uses when it has no curated list. It needs no
// listener: the settings panel calls the endpoint once, with its own timeout.
func ListModels(config Config) ([]ModelInfo, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	normalized.Models = nil
	return (&gateway{config: normalized}).listModels(nil)
}

// listModels reads the endpoint's catalog and returns the model IDs together
// with any token limits the catalog reports. OpenAI lists GET <base>/models;
// Anthropic's API has no catalog call, so the panel suggests typing the ids
// there and an empty list keeps agy's built-in fallback.
func (b *gateway) listModels(r *http.Request) ([]ModelInfo, error) {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	switch b.config.Protocol {
	case ProtocolAnthropic:
		return b.anthropicModels(ctx)
	default:
		return b.openAIModels(ctx)
	}
}

// catalogModel is one entry of a GET <base>/models response. Gemini uses
// inputTokenLimit/outputTokenLimit; OpenAI-compatible catalogs commonly expose
// context_length or context_window and max_completion_tokens, including inside
// top_provider. Zero means the field was absent.
type catalogModel struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	InputTokenLimit     int    `json:"inputTokenLimit"`
	OutputTokenLimit    int    `json:"outputTokenLimit"`
	ContextWindow       int    `json:"context_window"`
	ContextLength       int    `json:"context_length"`
	MaxOutputTokens     int    `json:"max_output_tokens"`
	MaxCompletionTokens int    `json:"max_completion_tokens"`
	TopProvider         *struct {
		MaxCompletionTokens int `json:"max_completion_tokens"`
	} `json:"top_provider"`
}

func (m catalogModel) info() ModelInfo {
	maxOutput := m.OutputTokenLimit
	if maxOutput <= 0 {
		maxOutput = m.MaxOutputTokens
	}
	if maxOutput <= 0 {
		maxOutput = m.MaxCompletionTokens
	}
	if maxOutput <= 0 && m.TopProvider != nil {
		maxOutput = m.TopProvider.MaxCompletionTokens
	}
	contextWindow := m.InputTokenLimit
	if contextWindow <= 0 {
		contextWindow = m.ContextWindow
	}
	if contextWindow <= 0 {
		contextWindow = m.ContextLength
	}
	if contextWindow < 0 {
		contextWindow = 0
	}
	if maxOutput < 0 {
		maxOutput = 0
	}
	return ModelInfo{ContextWindow: contextWindow, MaxOutputTokens: maxOutput}
}

// openAIModels reads GET <base>/models, following a paginated reply.
func (b *gateway) openAIModels(ctx context.Context) ([]ModelInfo, error) {
	endpoint := b.config.BaseURL + "/models"
	var (
		models []ModelInfo
		index  = make(map[string]int, 32)
		cursor string
	)
	// add merges duplicate ids from data/models (or a paginated repeat) while
	// keeping the first order; a later non-zero limit fills a missing one.
	add := func(id string, info ModelInfo) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if i, ok := index[id]; ok {
			if models[i].ContextWindow == 0 && info.ContextWindow > 0 {
				models[i].ContextWindow = info.ContextWindow
			}
			if models[i].MaxOutputTokens == 0 && info.MaxOutputTokens > 0 {
				models[i].MaxOutputTokens = info.MaxOutputTokens
			}
			return
		}
		info.ID = id
		index[id] = len(models)
		models = append(models, info)
	}
	for page := 0; page < maxModelPages; page++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Accept", "application/json")
		b.applyHeaders(request.Header)
		response, err := b.config.HTTPClient.Do(request)
		if err != nil {
			return nil, err
		}
		raw, _ := io.ReadAll(io.LimitReader(response.Body, maxModelBytes))
		response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode > 299 {
			return nil, fmt.Errorf("models: upstream %d: %s", response.StatusCode, upstreamMessage(raw))
		}
		var parsed struct {
			Data       []catalogModel `json:"data"`
			Models     []catalogModel `json:"models"`
			HasMore    bool           `json:"has_more"`
			LastID     string         `json:"last_id"`
			NextCursor string         `json:"next_cursor"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("models: %w", err)
		}
		for _, model := range parsed.Data {
			id := model.ID
			if strings.TrimSpace(id) == "" {
				id = strings.TrimPrefix(strings.TrimSpace(model.Name), "models/")
			}
			add(id, model.info())
		}
		for _, model := range parsed.Models {
			info := model.info()
			add(model.ID, info)
			if name := strings.TrimPrefix(strings.TrimSpace(model.Name), "models/"); name != model.ID {
				add(name, info)
			}
		}
		next := strings.TrimSpace(parsed.NextCursor)
		if next == "" && parsed.HasMore {
			next = strings.TrimSpace(parsed.LastID)
		}
		if next == "" || next == cursor {
			break
		}
		cursor = next
		parsedURL, err := http.NewRequest(http.MethodGet, endpoint, nil)
		if err != nil {
			break
		}
		query := parsedURL.URL.Query()
		query.Set("after", next)
		parsedURL.URL.RawQuery = query.Encode()
		endpoint = parsedURL.URL.String()
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models, nil
}

// anthropicModels has no catalog call. A model named in the "extra variables"
// is not AB testable here, so the empty list lets agy keep its fallback models,
// which the user still has to make resolvable on the endpoint side.
func (b *gateway) anthropicModels(context.Context) ([]ModelInfo, error) {
	return nil, errNoModels
}

// sseReader reads one SSE event's data payload at a time. It accepts CRLF and
// LF line endings and joins a multi-line data field, which is all the bridge
// needs from the endpoints it forwards.
type sseReader struct {
	reader *bufio.Reader
}

func newSSEReader(body io.Reader) *sseReader {
	return &sseReader{reader: bufio.NewReaderSize(body, 64<<10)}
}

// Next returns the data payload of the next event, or io.EOF.
func (s *sseReader) Next() ([]byte, error) {
	var data bytes.Buffer
	for {
		line, err := s.reader.ReadBytes('\n')
		trimmed := bytes.TrimRight(line, "\r\n")
		if len(trimmed) == 0 {
			if data.Len() > 0 {
				return data.Bytes(), nil
			}
			if errors.Is(err, io.EOF) {
				return nil, io.EOF
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		if payload, ok := bytes.CutPrefix(trimmed, []byte("data:")); ok {
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.Write(bytes.TrimPrefix(payload, []byte(" ")))
		}
		if errors.Is(err, io.EOF) {
			if data.Len() > 0 {
				return data.Bytes(), nil
			}
			return nil, io.EOF
		}
		if err != nil {
			return nil, err
		}
	}
}

// writeGeminiStream replays one complete Gemini response as a Gemini SSE
// stream. Text is split into frames so the CLI shows the answer grow instead of
// waiting for the whole turn, and function calls go in their own frame, which
// the CLI needs before it can start the tool.
func writeGeminiStream(w http.ResponseWriter, response map[string]any, committed bool) {
	flusher, _ := w.(http.Flusher)
	if !committed {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
	}
	write := func(frame map[string]any) bool {
		body, err := json.Marshal(frame)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\r\n\r\n", body); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	base := streamBase(response)
	for _, frame := range streamFrames(response, base) {
		if !write(frame) {
			return
		}
	}
}
