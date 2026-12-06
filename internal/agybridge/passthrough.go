package agybridge

import (
	"bytes"
	"io"
	"net/http"
)

// forwardGemini relays one turn to a Gemini-compatible endpoint unchanged. It
// exists for the settings panel's local model list: agy keeps using its own
// protocol, and only the model catalog comes from the app.
func (b *gateway) forwardGemini(w http.ResponseWriter, r *http.Request, model, action string, body []byte) {
	endpoint := b.config.BaseURL + "/models/" + model + ":" + action
	if query := r.URL.RawQuery; query != "" {
		endpoint += "?" + query
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, err.Error())
		return
	}
	request.Header.Set("Content-Type", "application/json")
	if action == streamAction {
		request.Header.Set("Accept", "text/event-stream")
	} else {
		request.Header.Set("Accept", "application/json")
	}
	b.applyHeaders(request.Header)

	response, err := b.config.HTTPClient.Do(request)
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
		writeGeminiError(w, response.StatusCode, upstreamMessage(raw))
		return
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(response.StatusCode)
	// Stream the body through as it arrives, so a Gemini endpoint's own SSE
	// keeps its timing instead of being buffered by the bridge.
	if _, err := io.Copy(w, response.Body); err != nil {
		return
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}
