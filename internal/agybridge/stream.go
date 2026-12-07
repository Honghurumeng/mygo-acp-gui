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
func ListModels(config Config) ([]string, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	normalized.Models = nil
	return (&gateway{config: normalized}).listModels(nil)
}

// listModels reads the endpoint's catalog and returns the model IDs. OpenAI
// lists GET <base>/models; Anthropic's API has no catalog call, so the panel
// suggests typing the ids there and an empty list keeps agy's built-in
// fallback.
func (b *gateway) listModels(r *http.Request) ([]string, error) {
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

// openAIModels reads GET <base>/models, following a paginated reply.
func (b *gateway) openAIModels(ctx context.Context) ([]string, error) {
	endpoint := b.config.BaseURL + "/models"
	var (
		ids    []string
		cursor string
		seen   = make(map[string]bool, 32)
	)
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
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Models []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"models"`
			HasMore    bool   `json:"has_more"`
			LastID     string `json:"last_id"`
			NextCursor string `json:"next_cursor"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("models: %w", err)
		}
		for _, model := range parsed.Data {
			addModelID(&ids, seen, model.ID)
		}
		for _, model := range parsed.Models {
			addModelID(&ids, seen, model.ID)
			addModelID(&ids, seen, strings.TrimPrefix(model.Name, "models/"))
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
	sort.Strings(ids)
	return ids, nil
}

// anthropicModels has no catalog call. A model named in the "extra variables"
// is not AB testable here, so the empty list lets agy keep its fallback models,
// which the user still has to make resolvable on the endpoint side.
func (b *gateway) anthropicModels(context.Context) ([]string, error) {
	return nil, errNoModels
}

func addModelID(ids *[]string, seen map[string]bool, id string) {
	id = strings.TrimSpace(id)
	if id == "" || seen[id] {
		return
	}
	seen[id] = true
	*ids = append(*ids, id)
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
