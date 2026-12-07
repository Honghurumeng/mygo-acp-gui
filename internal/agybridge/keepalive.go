package agybridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// defaultKeepAlive is how long a slow turn waits before committing HTTP 200
// and sending periodic keep-alive bytes. agy's HTTP client enforces a 60-second
// ResponseHeaderTimeout on both :streamGenerateContent and :generateContent
// (used by tools such as search_web); 15 seconds stays well below that timeout
// while letting fast responses, errors, and live upstream SSE keep their
// original HTTP status and headers.
const defaultKeepAlive = 15 * time.Second

// keepAliveMode selects the wire format used to keep an HTTP response active
// while waiting for a slow upstream.
type keepAliveMode struct {
	contentType string
	chunk       string
}

var (
	// sseKeepAlive flushes RFC 8895 / WHATWG SSE comment lines on streaming
	// responses without emitting a data event.
	sseKeepAlive = keepAliveMode{
		contentType: "text/event-stream",
		chunk:       ": keep-alive\r\n\r\n",
	}
	// jsonKeepAlive flushes RFC 8259 leading whitespace bytes before the JSON
	// response body on non-streaming :generateContent calls.
	jsonKeepAlive = keepAliveMode{
		contentType: "application/json",
		chunk:       " ",
	}
)

// waitWithKeepAlive runs fn in a worker goroutine while the caller remains the
// sole owner of w. When fn takes longer than interval, the caller commits HTTP
// 200 with mode.contentType and flushes mode.chunk on every tick until fn
// finishes or the client disconnects.
//
// If the client disconnects or writing a keep-alive fails before fn returns,
// cancel is called to abort the upstream request and cleanup runs on the
// discarded result once fn exits.
func waitWithKeepAlive[T any](
	ctx context.Context,
	cancel context.CancelFunc,
	w http.ResponseWriter,
	interval time.Duration,
	mode keepAliveMode,
	fn func(context.Context) T,
	cleanup func(T),
) (result T, committed bool, ok bool) {
	done := make(chan T)
	abandoned := make(chan struct{})
	go func() {
		res := fn(ctx)
		select {
		case done <- res:
		case <-abandoned:
			if cleanup != nil {
				cleanup(res)
			}
		}
	}()

	if interval <= 0 {
		interval = defaultKeepAlive
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	flusher, _ := w.(http.Flusher)

	for {
		select {
		case res := <-done:
			return res, committed, true
		case <-ctx.Done():
			cancel()
			close(abandoned)
			return result, committed, false
		case <-ticker.C:
			if !committed {
				w.Header().Set("Content-Type", mode.contentType)
				w.Header().Set("Cache-Control", "no-cache")
				w.WriteHeader(http.StatusOK)
				committed = true
			}
			if _, err := io.WriteString(w, mode.chunk); err != nil {
				cancel()
				close(abandoned)
				return result, committed, false
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func encodeCommittedError(message string) []byte {
	message = strings.TrimSpace(message)
	if message == "" {
		message = "upstream request failed"
	}
	encoded, err := json.Marshal(truncate(message, 400))
	if err != nil {
		return []byte(`"upstream request failed"`)
	}
	return encoded
}

// writeCommittedSSEError reports an error after HTTP 200 text/event-stream has
// already been committed for keep-alives. agy unmarshals SSE data lines as
// protobuf GenerateContentResponse (ignoring unknown JSON object fields such as
// "error", which would trigger silent empty-output retries). Emitting a JSON
// string token makes agy stop immediately with a visible error containing the
// message and no retry loop.
func writeCommittedSSEError(w http.ResponseWriter, message string) {
	_, _ = fmt.Fprintf(w, "data: %s\r\n\r\n", encodeCommittedError(message))
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

// writeCommittedJSONError reports an error after HTTP 200 application/json has
// already been committed with leading whitespace keep-alives. Emitting a JSON
// string token makes agy's protojson GenerateContentResponse decoder fail
// immediately with the message instead of silently discarding an unknown
// {"error":...} object field.
func writeCommittedJSONError(w http.ResponseWriter, message string) {
	_, _ = w.Write(encodeCommittedError(message))
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}
