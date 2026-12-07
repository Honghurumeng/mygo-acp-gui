package agybridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const nativeGeminiReply = `{
  "candidates": [
    {"index": 2, "content": {"role": "model", "parts": [
      {"text": "thinking", "thought": true, "thoughtSignature": "opaque-signature+/="},
      {"functionCall": {"id": "native-id", "name": "lookup", "args": {"n": 9007199254740993}}, "thoughtSignature": "tool-signature"},
      {"text": "answer", "unknownPart": {"enabled": true}}
    ]}, "finishReason": "STOP", "finishMessage": "finished", "avgLogprobs": -0.25,
    "safetyRatings": [{"category": "HARM_CATEGORY_HATE_SPEECH", "probability": "NEGLIGIBLE", "blocked": false}],
    "citationMetadata": {"citationSources": [{"startIndex": 0, "endIndex": 6, "uri": "https://example.test"}]},
    "groundingMetadata": {"webSearchQueries": ["query"]}},
    {"index": 7, "content": {"role": "model", "parts": [{"text": "other candidate"}]}, "finishReason": "MAX_TOKENS"}
  ],
  "promptFeedback": {"safetyRatings": [{"category": "custom", "probability": "LOW"}]},
  "usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 12, "thoughtsTokenCount": 4, "cachedContentTokenCount": 2, "totalTokenCount": 26, "unknownUsage": 9007199254740993},
  "modelVersion": "native-model", "responseId": "native-response", "unknownTopLevel": {"future": [1, 2, 3]}
}`

func compactNativeJSON(t *testing.T, raw string) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestGeminiStreamingModesPreserveNativeJSONAndRequest(t *testing.T) {
	for _, mode := range []StreamingMode{StreamingAlways, StreamingAuto} {
		for _, array := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/array=%v", mode, array), func(t *testing.T) {
				const query = "key=query-secret&alt=sse&trace=a%20b&alt=json&%61lt=%73se&trace=x+y"
				requestBody := geminiTurn("unchanged native request")
				seen := make(chan recordedRequest, 1)
				seenQuery := make(chan string, 1)
				reply := nativeGeminiReply
				wantFrames := []string{compactNativeJSON(t, nativeGeminiReply)}
				if array {
					const feedback = `{"promptFeedback":{"blockReason":"SAFETY"},"unknown":true}`
					reply = "[" + nativeGeminiReply + "," + feedback + "]"
					wantFrames = append(wantFrames, feedback)
				}
				endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					seen <- recordedRequest{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), raw: string(raw)}
					seenQuery <- r.URL.RawQuery
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					_, _ = io.WriteString(w, reply)
				}))
				t.Cleanup(endpoint.Close)
				server := startBridge(t, Config{
					Protocol: ProtocolGemini, Streaming: mode, BaseURL: endpoint.URL,
					APIKey: "config-secret", Headers: "Authorization: Bearer override-secret\nX-Test: custom\nContent-Type: ignored\nContent-Length: 1\nTransfer-Encoding: ignored",
				})
				response, err := http.Post(server.URL+"/models/vendor/m:"+streamAction+"?"+query, "application/json", strings.NewReader(requestBody))
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
					t.Fatalf("response = %d %s", response.StatusCode, response.Header.Get("Content-Type"))
				}
				reader := newSSEReader(response.Body)
				for i, want := range wantFrames {
					payload, err := reader.Next()
					if err != nil || string(payload) != want {
						t.Fatalf("native frame %d changed: err=%v, got=%s", i, err, payload)
					}
				}
				if _, err := reader.Next(); err != io.EOF {
					t.Fatalf("extra frame: %v", err)
				}
				upstream := <-seen
				wantAction, wantAccept, wantQuery := streamAction, "text/event-stream", query
				if mode == StreamingAlways {
					wantAction, wantAccept = generateAction, "application/json"
					wantQuery = "key=query-secret&trace=a%20b&alt=json&trace=x+y"
				}
				if upstream.method != http.MethodPost || upstream.path != "/models/vendor/m:"+wantAction || <-seenQuery != wantQuery {
					t.Errorf("upstream action/query changed incorrectly: %s %s", upstream.method, upstream.path)
				}
				if upstream.raw != requestBody {
					t.Errorf("native request body changed")
				}
				for key, want := range map[string]string{"Accept": wantAccept, "Content-Type": "application/json", "Authorization": "Bearer override-secret", "X-Test": "custom", "Content-Length": fmt.Sprint(len(requestBody))} {
					if upstream.header.Get(key) != want {
						t.Errorf("incorrect upstream %s header", key)
					}
				}
			})
		}
	}
}

func TestGeminiNonStreamingJSONUnchanged(t *testing.T) {
	for _, mode := range []StreamingMode{StreamingAlways, StreamingAuto} {
		t.Run(string(mode), func(t *testing.T) {
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/models/m:"+generateAction || r.URL.RawQuery != "alt=json&key=query-secret" || r.Header.Get("Accept") != "application/json" {
					t.Error("non-streaming request changed")
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, nativeGeminiReply)
			}))
			t.Cleanup(endpoint.Close)
			server := startBridge(t, Config{Protocol: ProtocolGemini, Streaming: mode, BaseURL: endpoint.URL})
			response, err := http.Post(server.URL+"/models/m:"+generateAction+"?alt=json&key=query-secret", "application/json", strings.NewReader(geminiTurn("hi")))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			raw, err := io.ReadAll(response.Body)
			if err != nil || response.StatusCode != 200 || string(raw) != nativeGeminiReply || response.Header.Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatalf("non-streaming response changed: status=%d err=%v", response.StatusCode, err)
			}
		})
	}
}

func TestGeminiAutoFallbackBounded(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		message   string
		second    int
		wantCalls int
	}{
		{"400", 400, "stream is not supported", 200, 2},
		{"404", 404, "streamGenerateContent is not implemented", 200, 2},
		{"405", 405, "stream method not allowed", 200, 2},
		{"501", 501, "streaming not implemented", 200, 2},
		{"bounded", 400, "stream unsupported", 400, 2},
		{"auth", 401, "stream unauthorized", 200, 1},
		{"rate limit", 429, "stream rate limited", 200, 1},
		{"server", 503, "stream unavailable", 200, 1},
		{"bad model", 400, "unsupported model", 200, 1},
		{"invalid contents", 400, "stream request has invalid contents", 200, 1},
		{"not acceptable", 406, "stream unsupported", 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			body := geminiTurn("hi")
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				wantAction, wantQuery, wantAccept := streamAction, "alt=sse&key=query-secret&trace=a%20b", "text/event-stream"
				status := tc.status
				if call > 1 {
					wantAction, wantQuery, wantAccept = generateAction, "key=query-secret&trace=a%20b", "application/json"
					status = tc.second
				}
				if r.URL.Path != "/models/m:"+wantAction || r.URL.RawQuery != wantQuery || r.Header.Get("Accept") != wantAccept || r.Header.Get("Authorization") != "Bearer config-secret" || r.Header.Get("X-Test") != "custom" {
					t.Error("fallback did not preserve action/query/headers")
				}
				raw, _ := io.ReadAll(r.Body)
				if string(raw) != body {
					t.Error("fallback body changed")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				if status == 200 {
					_, _ = io.WriteString(w, nativeGeminiReply)
				} else {
					fmt.Fprintf(w, `{"error":{"code":%d,"message":%q,"status":"UPSTREAM_ERROR","details":[{"native":true}]}}`, status, tc.message)
				}
			}))
			t.Cleanup(endpoint.Close)
			server := startBridge(t, Config{Protocol: ProtocolGemini, BaseURL: endpoint.URL, APIKey: "config-secret", Headers: "X-Test: custom"})
			response, err := http.Post(server.URL+"/models/m:"+streamAction+"?alt=sse&key=query-secret&trace=a%20b", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			raw, err := io.ReadAll(response.Body)
			wantStatus := tc.status
			if tc.wantCalls == 2 {
				wantStatus = tc.second
			}
			if err != nil || response.StatusCode != wantStatus || int(calls.Load()) != tc.wantCalls {
				t.Fatalf("status=%d calls=%d err=%v", response.StatusCode, calls.Load(), err)
			}
			if wantStatus == 200 {
				if string(raw) != "data: "+compactNativeJSON(t, nativeGeminiReply)+"\r\n\r\n" {
					t.Error("fallback lost native metadata")
				}
			} else if !strings.Contains(string(raw), `"details":[{"native":true}]`) || !strings.Contains(string(raw), tc.message) {
				t.Errorf("native upstream error changed: %s", raw)
			}
		})
	}
}

func TestGeminiInvalidJSONAndErrorObjects(t *testing.T) {
	for _, mode := range []StreamingMode{StreamingAlways, StreamingAuto} {
		for _, tc := range []struct {
			name string
			raw  string
			want int
		}{
			{"http200 error", `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED","details":[{"native":true}]}}`, 429},
			{"error without code", `{"error":{"message":"failed","status":"UNKNOWN"}}`, 502},
			{"array error", `[{"candidates":[]},{"error":{"code":401,"message":"auth","status":"UNAUTHENTICATED"}}]`, 401},
			{"malformed", `{"candidates":oops}`, 502},
			{"truncated", `{"candidates":[`, 502},
			{"truncated array", `[{"candidates":[]},`, 502},
			{"trailing document", `{} {}`, 502},
			{"null", `null`, 502},
			{"empty", ``, 502},
			{"empty array", `[]`, 502},
			{"nonobject frame", `[{},42]`, 502},
		} {
			t.Run(string(mode)+"/"+tc.name, func(t *testing.T) {
				var calls atomic.Int32
				endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, tc.raw)
				}))
				t.Cleanup(endpoint.Close)
				server := startBridge(t, Config{Protocol: ProtocolGemini, Streaming: mode, BaseURL: endpoint.URL})
				response, err := http.Post(server.URL+"/models/m:"+streamAction, "application/json", strings.NewReader("{}"))
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				raw, err := io.ReadAll(response.Body)
				if err != nil || response.StatusCode != tc.want || response.Header.Get("Content-Type") != "application/json" || calls.Load() != 1 {
					t.Fatalf("status=%d calls=%d err=%v body=%s", response.StatusCode, calls.Load(), err, raw)
				}
				var object map[string]json.RawMessage
				if json.Unmarshal(raw, &object) != nil || object["error"] == nil || bytes.Contains(raw, []byte("data:")) {
					t.Fatalf("not a Gemini error: %s", raw)
				}
				if tc.name == "http200 error" || tc.name == "error without code" {
					if string(raw) != tc.raw {
						t.Error("native error metadata changed")
					}
				}
			})
		}
	}
}

func TestGeminiNativeSSEFlushesBeforeUpstreamCompletes(t *testing.T) {
	const first = ": native keepalive\r\nevent: message\r\ndata: {\"candidates\":[]}\r\n\r\n"
	const last = "data: {\"usageMetadata\":{\"totalTokenCount\":2}}\n\n"
	release := make(chan struct{}, 1)
	completed := make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(completed)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, first)
		w.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, last)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(endpoint.Close)
	server := startBridge(t, Config{Protocol: ProtocolGemini, BaseURL: endpoint.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer close(release)
	request, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/models/m:"+streamAction+"?alt=sse", strings.NewReader("{}"))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("bridge did not flush live SSE headers/event: %v", err)
	}
	defer response.Body.Close()
	prefix := make([]byte, len(first))
	if _, err := io.ReadFull(response.Body, prefix); err != nil || string(prefix) != first {
		t.Fatalf("first SSE bytes changed or buffered: %q %v", prefix, err)
	}
	select {
	case <-completed:
		t.Fatal("upstream completed before the first event was read")
	default:
	}
	release <- struct{}{}
	rest, err := io.ReadAll(response.Body)
	if err != nil || string(rest) != last || response.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("native SSE changed: %q %v", rest, err)
	}
}

func TestGeminiCancellationReachesUpstream(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     StreamingMode
		sse      bool
		fallback bool
	}{
		{"always JSON", StreamingAlways, false, false},
		{"auto JSON", StreamingAuto, false, false},
		{"auto SSE", StreamingAuto, true, false},
		{"auto fallback JSON", StreamingAuto, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered, canceled := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				if tc.fallback && call == 1 {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"message":"stream unsupported"}}`)
					return
				}
				if tc.sse {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {}\n\n")
				} else {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"candidates":[`)
				}
				w.(http.Flusher).Flush()
				close(entered)
				<-r.Context().Done()
				close(canceled)
			}))
			t.Cleanup(endpoint.Close)
			server := startBridge(t, Config{Protocol: ProtocolGemini, Streaming: tc.mode, BaseURL: endpoint.URL})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			request, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/models/m:"+streamAction, strings.NewReader("{}"))
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				response, err := http.DefaultClient.Do(request)
				if err == nil {
					_, _ = io.Copy(io.Discard, response.Body)
					response.Body.Close()
				}
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("upstream not entered")
			}
			cancel()
			for _, channel := range []<-chan struct{}{canceled, finished} {
				select {
				case <-channel:
				case <-time.After(5 * time.Second):
					t.Fatal("cancellation did not stop in-flight request")
				}
			}
			wantCalls := int32(1)
			if tc.fallback {
				wantCalls = 2
			}
			if calls.Load() != wantCalls {
				t.Fatalf("canceled request retried: %d calls", calls.Load())
			}
		})
	}
}

type geminiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f geminiRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type geminiTestBody struct {
	reader io.Reader
	read   int64
	closed bool
}

func (b *geminiTestBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.read += int64(n)
	return n, err
}
func (b *geminiTestBody) Close() error { b.closed = true; return nil }

type geminiFailedReader struct{}

func (geminiFailedReader) Read([]byte) (int, error) {
	return 0, errors.New("transport failed at https://upstream.test/?key=query-secret")
}

func TestGeminiJSONReadLimitsAndSafeDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reader io.Reader
	}{
		{"oversized valid prefix", io.MultiReader(strings.NewReader("{}"), io.LimitReader(zeroWhitespaceReader{}, maxNativeGeminiBytes+100))},
		{"truncated transport", io.MultiReader(strings.NewReader(`{"candidates":[`), geminiFailedReader{})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &geminiTestBody{reader: tc.reader}
			calls := 0
			config, err := normalizeConfig(Config{Protocol: ProtocolGemini, BaseURL: "https://upstream.test", HTTPClient: &http.Client{Transport: geminiRoundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}, nil
			})}})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			(&gateway{config: config}).routes().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1beta/models/m:"+streamAction+"?key=query-secret", strings.NewReader("{}")))
			if w.Code != 502 || !body.closed || body.read > maxNativeGeminiBytes+1 || calls != 1 || strings.Contains(w.Body.String(), "query-secret") {
				t.Fatalf("status=%d closed=%v read=%d calls=%d body=%s", w.Code, body.closed, body.read, calls, w.Body)
			}
		})
	}
	config, _ := normalizeConfig(Config{Protocol: ProtocolGemini, BaseURL: "https://upstream.test", HTTPClient: &http.Client{Transport: geminiRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("request failed with Authorization: Bearer config-secret and key=query-secret")
	})}})
	w := httptest.NewRecorder()
	(&gateway{config: config}).routes().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1beta/models/m:"+streamAction+"?key=query-secret", strings.NewReader("{}")))
	if w.Code != 502 || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "upstream.test") {
		t.Fatalf("unsafe transport diagnostic: %d %s", w.Code, w.Body)
	}
}

type zeroWhitespaceReader struct{}

func (zeroWhitespaceReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}
