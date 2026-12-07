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

// defaultSSEKeepAlive is how long a streaming turn waits before committing
// HTTP 200 text/event-stream and sending periodic SSE comment keep-alives.
// agy's HTTP client enforces a 60-second ResponseHeaderTimeout and retries up
// to 8 times when it expires; 15 seconds stays well below that timeout while
// letting fast errors and live upstream SSE keep their original HTTP status
// and headers.
const defaultSSEKeepAlive = 15 * time.Second

// sseKeepAliveComment is an RFC 8895 / WHATWG SSE comment line that keeps the
// HTTP connection active without emitting a data event.
const sseKeepAliveComment = ": keep-alive\r\n\r\n"

// waitWithSSEKeepAlive runs fn in a worker goroutine while the caller remains
// the sole owner of w. When fn takes longer than interval, the caller commits
// HTTP 200 text/event-stream and flushes sseKeepAliveComment on every tick
// until fn finishes or the client disconnects.
//
// If the client disconnects or writing a keep-alive fails before fn returns,
// cancel is called to abort the upstream request and cleanup runs on the
// discarded result once fn exits.
func waitWithSSEKeepAlive[T any](
	ctx context.Context,
	cancel context.CancelFunc,
	w http.ResponseWriter,
	interval time.Duration,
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
		interval = defaultSSEKeepAlive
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
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Cache-Control", "no-cache")
				w.WriteHeader(http.StatusOK)
				committed = true
			}
			if _, err := io.WriteString(w, sseKeepAliveComment); err != nil {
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

// writeCommittedSSEError reports an error after HTTP 200 text/event-stream has
// already been committed for keep-alives. agy unmarshals SSE data lines as
// protobuf GenerateContentResponse (ignoring unknown JSON object fields such as
// "error", which would trigger silent empty-output retries). Emitting a JSON
// string token makes agy stop immediately with a visible error containing the
// message and no retry loop.
func writeCommittedSSEError(w http.ResponseWriter, message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		message = "upstream request failed"
	}
	encoded, err := json.Marshal(truncate(message, 400))
	if err != nil {
		encoded = []byte(`"upstream request failed"`)
	}
	_, _ = fmt.Fprintf(w, "data: %s\r\n\r\n", encoded)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}
