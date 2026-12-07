package agybridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

type geminiForwardResult struct {
	liveBody    io.ReadCloser
	contentType string
	status      int
	frames      []json.RawMessage
	raw         []byte
	errStatus   int
	errMessage  string
	errRaw      []byte
}

// forwardGemini keeps Gemini's native wire fields. Only streaming compatibility
// changes: Always requests a complete response, while Auto relays real SSE and
// adapts endpoints that return JSON or explicitly refuse streaming.
//
// Slow upstream turns (exceeding KeepAliveInterval, below agy's 60-second
// ResponseHeaderTimeout) commit HTTP 200 and flush periodic keep-alive bytes:
// SSE comments for :streamGenerateContent and leading JSON whitespace for
// :generateContent (used by built-in tools such as search_web).
func (b *gateway) forwardGemini(w http.ResponseWriter, r *http.Request, model, action string, body []byte) {
	stream := action == streamAction
	workCtx, cancel := context.WithCancel(r.Context())
	defer cancel()

	mode := jsonKeepAlive
	if stream {
		mode = sseKeepAlive
	}
	res, committed, ok := waitWithKeepAlive(
		workCtx,
		cancel,
		w,
		b.config.KeepAliveInterval,
		mode,
		func(ctx context.Context) geminiForwardResult {
			return b.executeGeminiForward(ctx, r.URL.RawQuery, model, action, body)
		},
		func(r geminiForwardResult) {
			if r.liveBody != nil {
				_ = r.liveBody.Close()
			}
		},
	)
	if !ok {
		return
	}

	if res.liveBody != nil {
		defer res.liveBody.Close()
		if !committed {
			w.Header().Set("Content-Type", res.contentType)
			w.WriteHeader(res.status)
		}
		flusher, _ := w.(http.Flusher)
		_, _ = io.Copy(geminiFlushWriter{w, flusher}, res.liveBody)
		return
	}
	if res.errStatus != 0 {
		if committed {
			msg := res.errMessage
			if res.errRaw != nil {
				msg = nativeGeminiSafeErrorMessage(res.errStatus, res.errRaw)
			}
			if stream {
				writeCommittedSSEError(w, msg)
			} else {
				writeCommittedJSONError(w, msg)
			}
			return
		}
		if res.errRaw != nil {
			writeNativeGeminiError(w, res.errStatus, res.errRaw)
			return
		}
		writeGeminiError(w, res.errStatus, res.errMessage)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	if stream {
		writeNativeGeminiStream(w, r.Context(), res.frames, committed)
		return
	}
	// Non-streaming calls retain their original JSON bytes and content type
	// unless keep-alive already committed HTTP 200 application/json.
	if !committed {
		if res.contentType != "" {
			w.Header().Set("Content-Type", res.contentType)
		}
		w.WriteHeader(res.status)
	}
	_, _ = w.Write(res.raw)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (b *gateway) executeGeminiForward(ctx context.Context, rawQuery, model, action string, body []byte) geminiForwardResult {
	stream := action == streamAction
	upstreamAction := action
	if stream && b.config.Streaming == StreamingAlways {
		upstreamAction = generateAction
	}
	for attempt := 0; attempt < 2; attempt++ {
		query := rawQuery
		if stream && upstreamAction == generateAction {
			query = withoutGeminiSSE(query)
		}
		endpoint := b.config.BaseURL + "/models/" + model + ":" + upstreamAction
		if query != "" {
			endpoint += "?" + query
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			// Transport errors may contain the URL, including query credentials.
			return geminiForwardResult{errStatus: http.StatusBadGateway, errMessage: "could not create upstream Gemini request"}
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json")
		if upstreamAction == streamAction {
			request.Header.Set("Accept", "text/event-stream")
		}
		b.applyHeaders(request.Header)

		response, err := b.config.HTTPClient.Do(request)
		if err != nil {
			return geminiForwardResult{errStatus: http.StatusBadGateway, errMessage: "upstream Gemini request failed"}
		}
		contentType := response.Header.Get("Content-Type")
		mediaType, _, _ := mime.ParseMediaType(contentType)
		if response.StatusCode >= 200 && response.StatusCode <= 299 &&
			stream && upstreamAction == streamAction && mediaType == "text/event-stream" {
			// Do not parse/re-encode native SSE, including comments and unknown
			// fields. Flush every write, not just EOF: agy needs live events.
			return geminiForwardResult{
				liveBody:    response.Body,
				contentType: contentType,
				status:      response.StatusCode,
			}
		}

		raw, readErr := readNativeGeminiJSON(response.Body)
		response.Body.Close()
		if readErr != nil {
			status := response.StatusCode
			if status >= 200 && status <= 299 {
				status = http.StatusBadGateway
			}
			return geminiForwardResult{errStatus: status, errMessage: readErr.Error()}
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			if attempt == 0 && upstreamAction == streamAction && geminiStreamRefusal(response.StatusCode, raw) {
				upstreamAction = generateAction
				continue
			}
			return geminiForwardResult{errStatus: response.StatusCode, errRaw: raw}
		}
		frames, err := nativeGeminiFrames(raw)
		if err != nil {
			return geminiForwardResult{errStatus: http.StatusBadGateway, errMessage: err.Error()}
		}
		// Validate every frame before committing a 200, including error objects
		// hidden in a JSON array returned by streamGenerateContent.
		for _, frame := range frames {
			if status, ok := nativeGeminiErrorStatus(frame); ok {
				return geminiForwardResult{errStatus: status, errRaw: frame}
			}
		}
		if stream {
			return geminiForwardResult{frames: frames}
		}
		return geminiForwardResult{
			contentType: contentType,
			status:      response.StatusCode,
			raw:         raw,
		}
	}
	return geminiForwardResult{errStatus: http.StatusBadGateway, errMessage: "upstream Gemini request failed"}
}

// withoutGeminiSSE removes only alt=sse, leaving other query values, ordering
// and escaping intact (in particular, API keys and signed query parameters).
func withoutGeminiSSE(query string) string {
	parts := strings.Split(query, "&")
	kept := parts[:0]
	for _, part := range parts {
		key, value, _ := strings.Cut(part, "=")
		key, _ = url.QueryUnescape(key)
		value, _ = url.QueryUnescape(value)
		if key != "alt" || value != "sse" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "&")
}

// geminiStreamRefusal requires an explicit streaming hint and a supported
// fallback status. Never retry authentication, quota, server or model errors.
func geminiStreamRefusal(status int, raw []byte) bool {
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
	default:
		return false
	}
	// Inspect the message, not arbitrary metadata such as "UPSTREAM_ERROR",
	// whose spelling also contains "stream" but says nothing about support.
	message := strings.ToLower(upstreamMessage(raw))
	if !strings.Contains(message, "stream") {
		return false
	}
	refused := false
	for _, hint := range []string{"unsupported", "not supported", "not implemented", "not allowed", "not found", "unknown method", "unknown action", "unimplemented", "does not support", "doesn't support", "cannot stream", "can't stream", "no streaming"} {
		if strings.Contains(message, hint) {
			refused = true
			break
		}
	}
	if !refused {
		return false
	}
	// Use a separate reader: isStreamRefusal replaces Body while inspecting it.
	// The real response body has already been closed, even on a retry.
	return isStreamRefusal(&http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(raw))})
}

type geminiFlushWriter struct {
	writer  io.Writer
	flusher http.Flusher
}

func (w geminiFlushWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	if w.flusher != nil && n > 0 {
		w.flusher.Flush()
	}
	return n, err
}
