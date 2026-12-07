package agybridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGeminiSlowNonStreamingKeepAlivePreventsHeaderTimeout(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, nativeGeminiReply)
	}))
	t.Cleanup(endpoint.Close)

	server := startBridge(t, Config{
		Protocol:          ProtocolGemini,
		Streaming:         StreamingAlways,
		BaseURL:           endpoint.URL,
		KeepAliveInterval: 25 * time.Millisecond,
	})

	// Simulate agy's ResponseHeaderTimeout: much shorter than the upstream turn.
	client := &http.Client{
		Transport: &http.Transport{ResponseHeaderTimeout: 150 * time.Millisecond},
		Timeout:   5 * time.Second,
	}
	response, err := client.Post(server.URL+"/models/m:"+streamAction+"?alt=sse", "application/json", strings.NewReader(geminiTurn("hi")))
	if err != nil {
		close(release)
		t.Fatalf("client timed out awaiting headers despite keep-alives: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		close(release)
		t.Fatalf("status=%d content-type=%q", response.StatusCode, response.Header.Get("Content-Type"))
	}

	// Read at least two keep-alive comments while upstream is still blocked,
	// proving headers and keep-alives flush live before upstream finishes.
	buf := bufio.NewReader(response.Body)
	for i := 0; i < 2; i++ {
		line, err := buf.ReadString('\n')
		if err != nil {
			close(release)
			t.Fatalf("read keepalive %d: %v", i, err)
		}
		if line != ": keep-alive\r\n" {
			close(release)
			t.Fatalf("keepalive %d = %q, want comment", i, line)
		}
		blank, err := buf.ReadString('\n')
		if err != nil || blank != "\r\n" {
			close(release)
			t.Fatalf("keepalive %d separator = %q err=%v", i, blank, err)
		}
	}

	close(release)

	reader := newSSEReader(buf)
	payload, err := reader.Next()
	if err != nil {
		t.Fatalf("read payload after keepalive: %v", err)
	}
	if string(payload) != compactNativeJSON(t, nativeGeminiReply) {
		t.Fatalf("native frame changed after keepalive: %s", payload)
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatalf("unexpected trailing frame: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", calls.Load())
	}
}

func TestGeminiSlowAutoLiveSSEContinuesAfterKeepAlive(t *testing.T) {
	const ssePayload = `{"candidates":[{"content":{"role":"model","parts":[{"text":"live after keepalive"}]},"finishReason":"STOP","index":0}]}`
	release := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: %s\r\n\r\n", ssePayload)
	}))
	t.Cleanup(endpoint.Close)

	server := startBridge(t, Config{
		Protocol:          ProtocolGemini,
		Streaming:         StreamingAuto,
		BaseURL:           endpoint.URL,
		KeepAliveInterval: 25 * time.Millisecond,
	})

	client := &http.Client{
		Transport: &http.Transport{ResponseHeaderTimeout: 150 * time.Millisecond},
		Timeout:   5 * time.Second,
	}
	response, err := client.Post(server.URL+"/models/m:"+streamAction+"?alt=sse", "application/json", strings.NewReader("{}"))
	if err != nil {
		close(release)
		t.Fatalf("client timed out awaiting headers: %v", err)
	}
	defer response.Body.Close()

	buf := bufio.NewReader(response.Body)
	line, err := buf.ReadString('\n')
	if err != nil || line != ": keep-alive\r\n" {
		close(release)
		t.Fatalf("expected keep-alive comment, got %q err=%v", line, err)
	}
	close(release)

	reader := newSSEReader(buf)
	payload, err := reader.Next()
	if err != nil || string(payload) != ssePayload {
		t.Fatalf("payload = %q err=%v", payload, err)
	}
}

func TestTranslatedSlowTurnKeepAlivePreventsHeaderTimeout(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolOpenAI, ProtocolAnthropic} {
		t.Run(string(protocol), func(t *testing.T) {
			var calls atomic.Int32
			release := make(chan struct{})
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if protocol == ProtocolAnthropic {
					_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"slow anthropic ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":3}}`)
					return
				}
				_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"slow openai ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":3,"total_tokens":6}}`)
			}))
			t.Cleanup(endpoint.Close)

			server := startBridge(t, Config{
				Protocol:          protocol,
				Streaming:         StreamingAlways,
				BaseURL:           endpoint.URL,
				KeepAliveInterval: 25 * time.Millisecond,
			})

			client := &http.Client{
				Transport: &http.Transport{ResponseHeaderTimeout: 150 * time.Millisecond},
				Timeout:   5 * time.Second,
			}
			response, err := client.Post(server.URL+"/models/m:"+streamAction+"?alt=sse", "application/json", strings.NewReader(geminiTurn("hi")))
			if err != nil {
				close(release)
				t.Fatalf("client timed out awaiting headers: %v", err)
			}
			defer response.Body.Close()

			buf := bufio.NewReader(response.Body)
			line, err := buf.ReadString('\n')
			if err != nil || line != ": keep-alive\r\n" {
				close(release)
				t.Fatalf("keepalive = %q err=%v", line, err)
			}
			close(release)

			frames := readStream(t, buf)
			var text strings.Builder
			for _, frame := range frames {
				candidates, _ := frame["candidates"].([]any)
				for _, raw := range candidates {
					candidate, _ := raw.(map[string]any)
					content, _ := candidate["content"].(map[string]any)
					parts, _ := content["parts"].([]any)
					for _, rawPart := range parts {
						part, _ := rawPart.(map[string]any)
						if value, ok := part["text"].(string); ok {
							text.WriteString(value)
						}
					}
				}
			}
			if !strings.Contains(text.String(), "ok") {
				t.Fatalf("text = %q", text.String())
			}
			if calls.Load() != 1 {
				t.Fatalf("upstream calls = %d, want 1", calls.Load())
			}
		})
	}
}

func TestKeepAlivePostCommitErrorsAreSafeJSONStrings(t *testing.T) {
	for _, tc := range []struct {
		name        string
		protocol    Protocol
		status      int
		body        string
		wantContain string
		wantAbsent  string
	}{
		{
			name:        "gemini structured error",
			protocol:    ProtocolGemini,
			status:      http.StatusServiceUnavailable,
			body:        `{"error":{"code":503,"message":"overloaded\nline2","status":"UNAVAILABLE"}}`,
			wantContain: "upstream Gemini error (HTTP 503): overloaded",
		},
		{
			name:        "gemini html error redacted",
			protocol:    ProtocolGemini,
			status:      http.StatusBadGateway,
			body:        `<html>502 Bad Gateway key=query-secret Authorization: Bearer secret</html>`,
			wantContain: "upstream Gemini returned HTTP 502",
			wantAbsent:  "secret",
		},
		{
			name:        "openai error",
			protocol:    ProtocolOpenAI,
			status:      http.StatusTooManyRequests,
			body:        `{"error":{"message":"rate limited"}}`,
			wantContain: "rate limited",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(endpoint.Close)

			server := startBridge(t, Config{
				Protocol:          tc.protocol,
				Streaming:         StreamingAlways,
				BaseURL:           endpoint.URL,
				KeepAliveInterval: 20 * time.Millisecond,
			})

			response, err := http.Post(server.URL+"/models/m:"+streamAction+"?alt=sse&key=query-secret", "application/json", strings.NewReader(geminiTurn("hi")))
			if err != nil {
				close(release)
				t.Fatal(err)
			}
			defer response.Body.Close()

			buf := bufio.NewReader(response.Body)
			line, err := buf.ReadString('\n')
			if err != nil || line != ": keep-alive\r\n" {
				close(release)
				t.Fatalf("expected keep-alive first, got %q err=%v", line, err)
			}
			close(release)

			reader := newSSEReader(buf)
			payload, err := reader.Next()
			if err != nil {
				t.Fatalf("read post-commit error event: %v", err)
			}
			// Must be a single JSON string (not a JSON object, which agy's
			// protojson parser silently ignores as an empty response).
			var message string
			if err := json.Unmarshal(payload, &message); err != nil {
				t.Fatalf("post-commit error payload is not a JSON string: %q (%v)", payload, err)
			}
			if !strings.Contains(message, tc.wantContain) {
				t.Errorf("error message = %q, want substring %q", message, tc.wantContain)
			}
			if tc.wantAbsent != "" && strings.Contains(message, tc.wantAbsent) {
				t.Errorf("error message leaked %q: %q", tc.wantAbsent, message)
			}
		})
	}
}

func TestKeepAliveCancellationAbortsUpstream(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	t.Cleanup(endpoint.Close)

	server := startBridge(t, Config{
		Protocol:          ProtocolGemini,
		Streaming:         StreamingAlways,
		BaseURL:           endpoint.URL,
		KeepAliveInterval: 20 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/models/m:"+streamAction+"?alt=sse", strings.NewReader("{}"))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	// Wait until keep-alive headers have been flushed and upstream is running.
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream never started")
	}
	buf := bufio.NewReader(response.Body)
	if line, err := buf.ReadString('\n'); err != nil || line != ": keep-alive\r\n" {
		t.Fatalf("keepalive = %q err=%v", line, err)
	}

	cancel()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream was not canceled after client disconnect")
	}
}

func TestNonStreamingInboundCallUsesJSONWhitespaceKeepAlive(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, nativeGeminiReply)
	}))
	t.Cleanup(endpoint.Close)

	server := startBridge(t, Config{
		Protocol:          ProtocolGemini,
		Streaming:         StreamingAuto,
		BaseURL:           endpoint.URL,
		KeepAliveInterval: 25 * time.Millisecond,
	})

	client := &http.Client{
		Transport: &http.Transport{ResponseHeaderTimeout: 150 * time.Millisecond},
		Timeout:   5 * time.Second,
	}
	response, err := client.Post(server.URL+"/models/m:"+generateAction, "application/json", strings.NewReader(geminiTurn("search")))
	if err != nil {
		close(release)
		t.Fatalf("client timed out awaiting headers despite JSON keep-alive: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/json" {
		close(release)
		t.Fatalf("status=%d content-type=%q", response.StatusCode, response.Header.Get("Content-Type"))
	}

	// Read at least two leading JSON whitespace bytes while upstream is still
	// blocked, proving headers and keep-alive bytes flush live and never SSE.
	buf := bufio.NewReader(response.Body)
	for i := 0; i < 2; i++ {
		b, err := buf.ReadByte()
		if err != nil {
			close(release)
			t.Fatalf("read JSON keep-alive byte %d: %v", i, err)
		}
		if b != ' ' {
			close(release)
			t.Fatalf("keep-alive byte %d = %q, want space", i, b)
		}
	}

	close(release)

	rest, err := io.ReadAll(buf)
	if err != nil {
		t.Fatalf("read JSON payload after keep-alive: %v", err)
	}
	if strings.TrimLeft(string(rest), " ") != nativeGeminiReply {
		t.Fatalf("native JSON altered after keep-alive: %q", rest)
	}
	var parsed map[string]any
	if err := json.Unmarshal(append([]byte("  "), rest...), &parsed); err != nil {
		t.Fatalf("full response with leading whitespace is not valid JSON: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", calls.Load())
	}
}

func TestTranslatedNonStreamingInboundCallUsesJSONWhitespaceKeepAlive(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolOpenAI, ProtocolAnthropic} {
		t.Run(string(protocol), func(t *testing.T) {
			var calls atomic.Int32
			release := make(chan struct{})
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if protocol == ProtocolAnthropic {
					_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"slow anthropic json ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":3}}`)
					return
				}
				_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"slow openai json ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":3,"total_tokens":6}}`)
			}))
			t.Cleanup(endpoint.Close)

			server := startBridge(t, Config{
				Protocol:          protocol,
				Streaming:         StreamingAuto,
				BaseURL:           endpoint.URL,
				KeepAliveInterval: 25 * time.Millisecond,
			})

			client := &http.Client{
				Transport: &http.Transport{ResponseHeaderTimeout: 150 * time.Millisecond},
				Timeout:   5 * time.Second,
			}
			response, err := client.Post(server.URL+"/models/m:"+generateAction, "application/json", strings.NewReader(geminiTurn("search")))
			if err != nil {
				close(release)
				t.Fatalf("client timed out awaiting headers: %v", err)
			}
			defer response.Body.Close()

			if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/json" {
				close(release)
				t.Fatalf("status=%d content-type=%q", response.StatusCode, response.Header.Get("Content-Type"))
			}

			buf := bufio.NewReader(response.Body)
			b, err := buf.ReadByte()
			if err != nil || b != ' ' {
				close(release)
				t.Fatalf("expected leading space keep-alive, got %q err=%v", b, err)
			}
			close(release)

			rest, err := io.ReadAll(buf)
			if err != nil {
				t.Fatalf("read translated JSON payload: %v", err)
			}
			var parsed map[string]any
			if err := json.Unmarshal(append([]byte(" "), rest...), &parsed); err != nil {
				t.Fatalf("invalid translated JSON after keep-alive: %v (%q)", err, rest)
			}
			candidates, _ := parsed["candidates"].([]any)
			if len(candidates) == 0 || !strings.Contains(string(rest), "json ok") {
				t.Fatalf("unexpected translated payload: %s", rest)
			}
			if calls.Load() != 1 {
				t.Fatalf("upstream calls = %d, want 1", calls.Load())
			}
		})
	}
}

func TestNonStreamingFastInboundCallPreservesOriginalHeadersAndBytes(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, nativeGeminiReply)
	}))
	t.Cleanup(endpoint.Close)

	server := startBridge(t, Config{
		Protocol:          ProtocolGemini,
		Streaming:         StreamingAlways,
		BaseURL:           endpoint.URL,
		KeepAliveInterval: 500 * time.Millisecond,
	})

	response, err := http.Post(server.URL+"/models/m:"+generateAction, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/json; charset=utf-8" || string(raw) != nativeGeminiReply {
		t.Fatalf("fast non-streaming response altered: status=%d ct=%q err=%v", response.StatusCode, response.Header.Get("Content-Type"), err)
	}
}

func TestNonStreamingPostCommitErrorsAreSafeJSONStrings(t *testing.T) {
	for _, tc := range []struct {
		name        string
		protocol    Protocol
		status      int
		body        string
		wantContain string
		wantAbsent  string
	}{
		{
			name:        "gemini structured error",
			protocol:    ProtocolGemini,
			status:      http.StatusServiceUnavailable,
			body:        `{"error":{"code":503,"message":"overloaded\nline2","status":"UNAVAILABLE"}}`,
			wantContain: "upstream Gemini error (HTTP 503): overloaded",
		},
		{
			name:        "gemini html error redacted",
			protocol:    ProtocolGemini,
			status:      http.StatusBadGateway,
			body:        `<html>502 Bad Gateway key=query-secret Authorization: Bearer secret</html>`,
			wantContain: "upstream Gemini returned HTTP 502",
			wantAbsent:  "secret",
		},
		{
			name:        "openai error",
			protocol:    ProtocolOpenAI,
			status:      http.StatusTooManyRequests,
			body:        `{"error":{"message":"rate limited"}}`,
			wantContain: "rate limited",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(endpoint.Close)

			server := startBridge(t, Config{
				Protocol:          tc.protocol,
				Streaming:         StreamingAuto,
				BaseURL:           endpoint.URL,
				KeepAliveInterval: 20 * time.Millisecond,
			})

			response, err := http.Post(server.URL+"/models/m:"+generateAction+"?key=query-secret", "application/json", strings.NewReader(geminiTurn("search")))
			if err != nil {
				close(release)
				t.Fatal(err)
			}
			defer response.Body.Close()

			buf := bufio.NewReader(response.Body)
			b, err := buf.ReadByte()
			if err != nil || b != ' ' {
				close(release)
				t.Fatalf("expected leading space keep-alive, got %q err=%v", b, err)
			}
			close(release)

			rest, err := io.ReadAll(buf)
			if err != nil {
				t.Fatalf("read post-commit JSON error: %v", err)
			}
			var message string
			if err := json.Unmarshal(append([]byte(" "), rest...), &message); err != nil {
				t.Fatalf("post-commit error payload is not a JSON string: %q (%v)", rest, err)
			}
			if !strings.Contains(message, tc.wantContain) {
				t.Errorf("error message = %q, want substring %q", message, tc.wantContain)
			}
			if tc.wantAbsent != "" && strings.Contains(message, tc.wantAbsent) {
				t.Errorf("error message leaked %q: %q", tc.wantAbsent, message)
			}
		})
	}
}

func TestNonStreamingKeepAliveCancellationAbortsUpstream(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	t.Cleanup(endpoint.Close)

	server := startBridge(t, Config{
		Protocol:          ProtocolGemini,
		Streaming:         StreamingAuto,
		BaseURL:           endpoint.URL,
		KeepAliveInterval: 20 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/models/m:"+generateAction, strings.NewReader("{}"))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream never started")
	}
	buf := bufio.NewReader(response.Body)
	if b, err := buf.ReadByte(); err != nil || b != ' ' {
		t.Fatalf("keepalive byte = %q err=%v", b, err)
	}

	cancel()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream was not canceled after client disconnect")
	}
}
