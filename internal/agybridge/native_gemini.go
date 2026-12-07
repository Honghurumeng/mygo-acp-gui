package agybridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxNativeGeminiBytes bounds complete JSON replies, including array-form
// stream replies. Read one extra byte so a valid prefix cannot hide truncation.
const maxNativeGeminiBytes = 32 << 20

func readNativeGeminiJSON(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxNativeGeminiBytes+1))
	if err != nil {
		// Do not include transport URLs or response snippets in diagnostics.
		return nil, errors.New("could not read complete upstream Gemini JSON")
	}
	if len(raw) > maxNativeGeminiBytes {
		return nil, errors.New("upstream Gemini JSON exceeds 32 MiB")
	}
	return raw, nil
}

// nativeGeminiFrames validates the entire document before any SSE is written.
// RawMessage preserves every native field and number, including fields unknown
// to this bridge; streamFrames is deliberately not used for native responses.
func nativeGeminiFrames(raw []byte) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	var frames []json.RawMessage
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &frames); err != nil {
			return nil, errors.New("upstream Gemini response is not complete valid JSON")
		}
	} else {
		frames = []json.RawMessage{trimmed}
	}
	if len(frames) == 0 {
		return nil, errors.New("upstream Gemini JSON contains no response objects")
	}
	for _, frame := range frames {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(frame, &object); err != nil || object == nil {
			return nil, errors.New("upstream Gemini response must contain complete JSON objects")
		}
	}
	return frames, nil
}

func nativeGeminiErrorStatus(frame []byte) (int, bool) {
	var object map[string]json.RawMessage
	if json.Unmarshal(frame, &object) != nil {
		return 0, false
	}
	errorJSON, ok := object["error"]
	if !ok || bytes.Equal(bytes.TrimSpace(errorJSON), []byte("null")) {
		return 0, false
	}
	var detail struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(errorJSON, &detail) == nil && detail.Code >= 400 && detail.Code <= 599 {
		return detail.Code, true
	}
	return http.StatusBadGateway, true
}

// writeNativeGeminiError preserves native error details (including status and
// structured details), but never reports an HTTP200 error object as success.
func writeNativeGeminiError(w http.ResponseWriter, status int, raw []byte) {
	if _, ok := nativeGeminiErrorStatus(raw); ok {
		var object map[string]json.RawMessage
		_ = json.Unmarshal(raw, &object)
		var detail map[string]json.RawMessage
		if json.Unmarshal(object["error"], &detail) == nil && detail != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(raw)
			return
		}
	}
	// Non-native errors (HTML, plain text, etc.) are not safe diagnostics: they
	// may echo query credentials or authentication headers from the request.
	writeGeminiError(w, status, fmt.Sprintf("upstream Gemini returned HTTP %d", status))
}

// nativeGeminiSafeErrorMessage builds a single-line diagnostic for post-200
// SSE error reporting, matching writeNativeGeminiError's redaction rule: only
// structured Gemini error messages are echoed, never HTML or raw transport text.
func nativeGeminiSafeErrorMessage(status int, raw []byte) string {
	if _, ok := nativeGeminiErrorStatus(raw); ok {
		var object struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &object) == nil && object.Error != nil {
			if msg := strings.TrimSpace(object.Error.Message); msg != "" {
				return fmt.Sprintf("upstream Gemini error (HTTP %d): %s", status, truncate(msg, 400))
			}
		}
	}
	return fmt.Sprintf("upstream Gemini returned HTTP %d", status)
}

func writeNativeGeminiStream(w http.ResponseWriter, ctx context.Context, frames []json.RawMessage, committed bool) {
	if !committed {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
	}
	flusher, _ := w.(http.Flusher)
	for _, frame := range frames {
		if ctx.Err() != nil {
			return
		}
		// Compact only whitespace so pretty-printed JSON occupies one SSE data
		// line. No decoding/re-encoding of values or metadata takes place.
		var compact bytes.Buffer
		if err := json.Compact(&compact, frame); err != nil {
			return // nativeGeminiFrames already validated this frame.
		}
		if _, err := fmt.Fprintf(w, "data: %s\r\n\r\n", compact.Bytes()); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}
