package agybridge

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// forwardGemini keeps Gemini's native wire fields. Only streaming compatibility
// changes: Always requests a complete response, while Auto relays real SSE and
// adapts endpoints that return JSON or explicitly refuse streaming.
func (b *gateway) forwardGemini(w http.ResponseWriter, r *http.Request, model, action string, body []byte) {
	stream := action == streamAction
	upstreamAction := action
	if stream && b.config.Streaming == StreamingAlways {
		upstreamAction = generateAction
	}
	for attempt := 0; attempt < 2; attempt++ {
		query := r.URL.RawQuery
		if stream && upstreamAction == generateAction {
			query = withoutGeminiSSE(query)
		}
		endpoint := b.config.BaseURL + "/models/" + model + ":" + upstreamAction
		if query != "" {
			endpoint += "?" + query
		}
		request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			// Transport errors may contain the URL, including query credentials.
			writeGeminiError(w, http.StatusBadGateway, "could not create upstream Gemini request")
			return
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json")
		if upstreamAction == streamAction {
			request.Header.Set("Accept", "text/event-stream")
		}
		b.applyHeaders(request.Header)

		response, err := b.config.HTTPClient.Do(request)
		if err != nil {
			writeGeminiError(w, http.StatusBadGateway, "upstream Gemini request failed")
			return
		}
		contentType := response.Header.Get("Content-Type")
		mediaType, _, _ := mime.ParseMediaType(contentType)
		if response.StatusCode >= 200 && response.StatusCode <= 299 &&
			stream && upstreamAction == streamAction && mediaType == "text/event-stream" {
			// Do not parse/re-encode native SSE, including comments and unknown
			// fields. Flush every write, not just EOF: agy needs live events.
			defer response.Body.Close()
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(response.StatusCode)
			flusher, _ := w.(http.Flusher)
			_, _ = io.Copy(geminiFlushWriter{w, flusher}, response.Body)
			return
		}

		raw, readErr := readNativeGeminiJSON(response.Body)
		response.Body.Close()
		if readErr != nil {
			status := response.StatusCode
			if status >= 200 && status <= 299 {
				status = http.StatusBadGateway
			}
			writeGeminiError(w, status, readErr.Error())
			return
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			if attempt == 0 && upstreamAction == streamAction && geminiStreamRefusal(response.StatusCode, raw) {
				upstreamAction = generateAction
				continue
			}
			writeNativeGeminiError(w, response.StatusCode, raw)
			return
		}
		frames, err := nativeGeminiFrames(raw)
		if err != nil {
			writeGeminiError(w, http.StatusBadGateway, err.Error())
			return
		}
		// Validate every frame before committing a 200, including error objects
		// hidden in a JSON array returned by streamGenerateContent.
		for _, frame := range frames {
			if status, ok := nativeGeminiErrorStatus(frame); ok {
				writeNativeGeminiError(w, status, frame)
				return
			}
		}
		if r.Context().Err() != nil {
			return
		}
		if stream {
			writeNativeGeminiStream(w, r.Context(), frames)
			return
		}
		// Non-streaming calls retain their original JSON bytes and content type.
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(raw)
		return
	}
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
