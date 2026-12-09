package oneshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNativeFinalTextOnly(t *testing.T) {
	cases := []struct {
		name     string
		protocol Protocol
		response string
		want     string
	}{
		{"openai text parts", ProtocolOpenAI, `{"choices":[{"message":{"content":[{"type":"reasoning","text":"ignored"},{"type":"text","text":"  hello "},{"type":"image_url","image_url":{"url":"ignored"}},{"type":"text","text":"世界  "}],"reasoning_content":"ignored"}}]}`, "hello 世界"},
		{"openai first choice", ProtocolOpenAI, `{"choices":[{"message":{"content":"first"}},{"message":{"content":"second"}}]}`, "first"},
		{"openai usable length stop", ProtocolOpenAI, `{"choices":[{"finish_reason":"length","message":{"content":"truncated but usable"}}]}`, "truncated but usable"},
		{"openai null error", ProtocolOpenAI, `{"error":null,"choices":[{"message":{"content":"answer"}}]}`, "answer"},
		{"anthropic text blocks", ProtocolAnthropic, `{"content":[{"type":"thinking","thinking":"ignored","text":"also ignored"},{"type":"text","text":"  hello "},{"type":"redacted_thinking","data":"ignored"},{"type":"tool_use","text":"ignored","input":{}},{"type":"tool_result","text":"ignored"},{"type":"text","text":"世界  "}]}`, "hello 世界"},
		{"anthropic usable max tokens", ProtocolAnthropic, `{"stop_reason":"max_tokens","content":[{"type":"text","text":"usable"}]}`, "usable"},
		{"anthropic irrelevant tool text shape is ignored", ProtocolAnthropic, `{"content":[{"type":"tool_use","text":{"not":"answer text"}},{"type":"text","text":"answer"}]}`, "answer"},
		{"gemini thought and nontext parts", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"ignored","thought":true},{"text":"  hello "},{"inlineData":{"mimeType":"image/png","data":"ignored"}},{"functionCall":{"name":"ignored"}},{"text":"世界  ","thought":false}]}}]}`, "hello 世界"},
		{"gemini first candidate", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"first"}]}},{"content":{"parts":[{"text":"second"}]}}]}`, "first"},
		{"gemini usable max tokens", ProtocolGemini, `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"usable"}]}}]}`, "usable"},
		{"gemini thought text shape is ignored", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":null,"thought":true},{"text":"answer"}]}}]}`, "answer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, calls := mockRequest(t, tc.protocol, http.StatusOK, tc.response)
			result, err := RunResult(context.Background(), req)
			if err != nil || result.Text != tc.want || calls.Load() != 1 {
				t.Fatalf("text = %q, error=%v, calls=%d", result.Text, err, calls.Load())
			}
		})
	}
}

func TestRejectsEmptyThoughtOnlyRefusedBlockedAndMalformedNativeAnswers(t *testing.T) {
	cases := []struct {
		name     string
		protocol Protocol
		response string
		message  string
	}{
		{"openai refusal field", ProtocolOpenAI, `{"choices":[{"message":{"content":"partial","refusal":"cannot answer"}}],"usage":{"total_tokens":50}}`, "refused"},
		{"openai refusal part", ProtocolOpenAI, `{"choices":[{"message":{"content":[{"type":"text","text":"partial"},{"type":"refusal","refusal":"cannot answer"}]}}]}`, "refused"},
		{"openai content filter", ProtocolOpenAI, `{"choices":[{"finish_reason":"content_filter","message":{"content":"partial"}}]}`, "blocked"},
		{"openai error finish", ProtocolOpenAI, `{"choices":[{"finish_reason":"error","message":{"content":"partial"}}]}`, "blocked"},
		{"openai reasoning only", ProtocolOpenAI, `{"choices":[{"message":{"content":null,"reasoning_content":"private reasoning"}}],"usage":{"completion_tokens":50,"total_tokens":50}}`, "answer text"},
		{"openai first choice empty even if later usable", ProtocolOpenAI, `{"choices":[{"message":{"reasoning_content":"private reasoning"}},{"message":{"content":"later answer"}}]}`, "answer text"},
		{"openai empty choices", ProtocolOpenAI, `{"choices":[]}`, "answer choice"},
		{"openai whitespace text", ProtocolOpenAI, `{"choices":[{"message":{"content":"  \n "}}]}`, "answer text"},
		{"openai does not convert Responses text parts", ProtocolOpenAI, `{"choices":[{"message":{"content":[{"type":"output_text","text":"wrong API"}]}}]}`, "answer text"},
		{"openai malformed content", ProtocolOpenAI, `{"choices":[{"message":{"content":{"text":"wrong shape"}}}]}`, "malformed"},
		{"openai malformed text part", ProtocolOpenAI, `{"choices":[{"message":{"content":[{"type":"text","text":{"value":"wrong shape"}}]}}]}`, "malformed"},
		{"openai missing text part value", ProtocolOpenAI, `{"choices":[{"message":{"content":[{"type":"text"}]}}]}`, "malformed"},
		{"openai null text part cannot be hidden by valid text", ProtocolOpenAI, `{"choices":[{"message":{"content":[{"type":"text","text":null},{"type":"text","text":"partial"}]}}]}`, "malformed"},
		{"openai choices wrong type", ProtocolOpenAI, `{"choices":"wrong shape"}`, "malformed"},
		{"openai model wrong type", ProtocolOpenAI, `{"model":[],"choices":[{"message":{"content":"partial"}}]}`, "malformed"},
		{"openai user role", ProtocolOpenAI, `{"choices":[{"message":{"role":"user","content":"wrong role"}}]}`, "assistant"},
		{"openai quoted token counter", ProtocolOpenAI, `{"choices":[{"message":{"content":"partial"}}],"usage":{"prompt_tokens":"12"}}`, "malformed"},
		{"openai fractional token counter", ProtocolOpenAI, `{"choices":[{"message":{"content":"partial"}}],"usage":{"prompt_tokens":1.2}}`, "malformed"},
		{"openai no Anthropic conversion", ProtocolOpenAI, `{"content":[{"type":"text","text":"wrong API"}],"usage":{"input_tokens":10}}`, "answer choice"},
		{"anthropic thinking only", ProtocolAnthropic, `{"content":[{"type":"thinking","thinking":"private reasoning"}],"usage":{"output_tokens":50}}`, "answer text"},
		{"anthropic tool only", ProtocolAnthropic, `{"content":[{"type":"tool_use","name":"ignored","input":{}}]}`, "answer text"},
		{"anthropic empty blocks", ProtocolAnthropic, `{"content":[]}`, "answer text"},
		{"anthropic whitespace text", ProtocolAnthropic, `{"content":[{"type":"text","text":" \n "}]}`, "answer text"},
		{"anthropic refusal reason", ProtocolAnthropic, `{"stop_reason":"refusal","content":[{"type":"text","text":"refusal text"}]}`, "refused"},
		{"anthropic refusal block", ProtocolAnthropic, `{"content":[{"type":"refusal","text":"refusal text"}]}`, "refused"},
		{"anthropic content wrong type", ProtocolAnthropic, `{"content":"not an array"}`, "malformed"},
		{"anthropic text wrong type", ProtocolAnthropic, `{"content":[{"type":"text","text":123}]}`, "malformed"},
		{"anthropic null text cannot be hidden by valid text", ProtocolAnthropic, `{"content":[{"type":"text","text":null},{"type":"text","text":"partial"}]}`, "malformed"},
		{"anthropic missing text cannot be hidden by valid text", ProtocolAnthropic, `{"content":[{"type":"text"},{"type":"text","text":"partial"}]}`, "malformed"},
		{"anthropic user role", ProtocolAnthropic, `{"role":"user","content":[{"type":"text","text":"wrong role"}]}`, "assistant"},
		{"anthropic no OpenAI conversion", ProtocolAnthropic, `{"choices":[{"message":{"content":"wrong API"}}]}`, "answer text"},
		{"gemini thought only", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"private reasoning","thought":true}]}}],"usageMetadata":{"candidatesTokenCount":10,"thoughtsTokenCount":50,"totalTokenCount":60}}`, "answer text"},
		{"gemini first thought only despite later answer", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"thought","thought":true}]}},{"content":{"parts":[{"text":"later answer"}]}}]}`, "answer text"},
		{"gemini prompt blocked", ProtocolGemini, `{"promptFeedback":{"blockReason":"SAFETY","blockReasonMessage":"safety policy"},"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}`, "blocked"},
		{"gemini prompt rating blocked", ProtocolGemini, `{"promptFeedback":{"safetyRatings":[{"blocked":true}]},"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}`, "blocked"},
		{"gemini candidate blocked", ProtocolGemini, `{"candidates":[{"finishReason":"SAFETY","content":{"parts":[{"text":"partial"}]}}]}`, "blocked"},
		{"gemini candidate rating blocked", ProtocolGemini, `{"candidates":[{"finishReason":"STOP","safetyRatings":[{"blocked":true}],"content":{"parts":[{"text":"partial"}]}}]}`, "blocked"},
		{"gemini recitation", ProtocolGemini, `{"candidates":[{"finishReason":"RECITATION","content":{"parts":[{"text":"partial"}]}}]}`, "blocked"},
		{"gemini prohibited content", ProtocolGemini, `{"candidates":[{"finishReason":"PROHIBITED_CONTENT","content":{"parts":[{"text":"partial"}]}}]}`, "blocked"},
		{"gemini other failed finish", ProtocolGemini, `{"candidates":[{"finishReason":"OTHER","content":{"parts":[{"text":"partial"}]}}]}`, "did not complete"},
		{"gemini empty candidates", ProtocolGemini, `{"candidates":[]}`, "answer candidate"},
		{"gemini empty parts", ProtocolGemini, `{"candidates":[{"content":{"parts":[]}}]}`, "answer text"},
		{"gemini whitespace text", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"  \n "}]}}]}`, "answer text"},
		{"gemini text wrong type", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":123}]}}]}`, "malformed"},
		{"gemini null text cannot be hidden by valid text", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":null},{"text":"partial"}]}}]}`, "malformed"},
		{"gemini thought wrong type", ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"partial","thought":"true"}]}}]}`, "malformed"},
		{"gemini candidates wrong type", ProtocolGemini, `{"candidates":{}}`, "malformed"},
		{"gemini user role", ProtocolGemini, `{"candidates":[{"content":{"role":"user","parts":[{"text":"wrong role"}]}}]}`, "model message"},
		{"gemini no OpenAI conversion", ProtocolGemini, `{"choices":[{"message":{"content":"wrong API"}}]}`, "answer candidate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, calls := mockRequest(t, tc.protocol, http.StatusOK, tc.response)
			result, err := RunResult(context.Background(), req)
			requireFailure(t, result, err, http.StatusOK, testAPIKey)
			if !strings.Contains(err.Error(), tc.message) || calls.Load() != 1 {
				t.Fatalf("error = %v, expected %q; calls=%d", err, tc.message, calls.Load())
			}
		})
	}
}

func TestHTTPFailuresErrorEnvelopesAndInvalidJSON(t *testing.T) {
	cases := []struct {
		name     string
		protocol Protocol
		status   int
		body     string
		message  string
	}{
		{"openai HTTP error", ProtocolOpenAI, 400, `{"error":{"message":"invalid request","type":"invalid_request_error"}}`, "invalid request"},
		{"anthropic HTTP error", ProtocolAnthropic, 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid credentials"}}`, "invalid credentials"},
		{"gemini HTTP error", ProtocolGemini, 403, `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"access denied"}}`, "access denied"},
		{"openai error at 200 overrides answer", ProtocolOpenAI, 200, `{"error":{"message":"upstream rejected"},"choices":[{"message":{"content":"partial"}}],"usage":{"total_tokens":20}}`, "upstream rejected"},
		{"anthropic error at 200", ProtocolAnthropic, 200, `{"type":"error","error":{"type":"overloaded_error","message":"overloaded"}}`, "overloaded"},
		{"gemini error at 200", ProtocolGemini, 200, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"quota exhausted"}}`, "quota exhausted"},
		{"string error at 200", ProtocolOpenAI, 200, `{"error":"native API failed"}`, "native API failed"},
		{"empty error object", ProtocolOpenAI, 200, `{"error":{}}`, "error"},
		{"nonnull false error", ProtocolOpenAI, 200, `{"error":false,"choices":[{"message":{"content":"partial"}}]}`, "error"},
		{"type error with top-level message", ProtocolAnthropic, 200, `{"type":"error","message":"API failed"}`, "API failed"},
		{"HTTP failure with answer still fails", ProtocolOpenAI, 500, `{"choices":[{"message":{"content":"partial"}}],"usage":{"total_tokens":20}}`, "failed"},
		{"plain HTTP failure", ProtocolOpenAI, 502, "bad gateway", "bad gateway"},
		{"HTML HTTP failure", ProtocolAnthropic, 503, "<html>service unavailable</html>", "service unavailable"},
		{"JSON string HTTP failure", ProtocolGemini, 429, `"rate limited"`, "rate limited"},
		{"empty HTTP failure", ProtocolOpenAI, 500, "", "failed"},
		{"non JSON at 200", ProtocolOpenAI, 200, "not JSON", "JSON"},
		{"SSE is not supported", ProtocolOpenAI, 200, "data: {\"choices\":[]}\n\ndata: [DONE]\n", "JSON"},
		{"malformed JSON", ProtocolOpenAI, 200, `{"choices":`, "malformed"},
		{"invalid UTF8 is malformed JSON", ProtocolOpenAI, 200, `{"choices":[{"message":{"content":"` + string([]byte{0xff}) + `"}}]}`, "malformed"},
		{"trailing garbage", ProtocolOpenAI, 200, `{"choices":[]} garbage`, "malformed"},
		{"two JSON documents", ProtocolOpenAI, 200, `{"choices":[]}{"choices":[]}`, "malformed"},
		{"empty body", ProtocolOpenAI, 200, "", "empty"},
		{"whitespace body", ProtocolOpenAI, 200, " \n\t ", "empty"},
		{"null body", ProtocolOpenAI, 200, "null", "JSON"},
		{"array body", ProtocolOpenAI, 200, "[]", "JSON"},
		{"JSON string body", ProtocolOpenAI, 200, `"answer"`, "JSON"},
		{"empty object", ProtocolOpenAI, 200, "{}", "answer"},
		{"no content status", ProtocolOpenAI, 204, "", "empty"},
		{"error without message uses native status", ProtocolGemini, 403, `{"error":{"code":403,"status":"PERMISSION_DENIED"}}`, "PERMISSION_DENIED"},
		{"error without message uses native type", ProtocolAnthropic, 401, `{"error":{"type":"authentication_error"}}`, "authentication_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, calls := mockRequest(t, tc.protocol, tc.status, tc.body)
			result, err := RunResult(context.Background(), req)
			requireFailure(t, result, err, tc.status, testAPIKey)
			if !strings.Contains(err.Error(), tc.message) || calls.Load() != 1 {
				t.Fatalf("error = %v, expected %q; calls=%d", err, tc.message, calls.Load())
			}
		})
	}
}

func TestDiagnosticsRedactKeysIncludingEncodedEchoes(t *testing.T) {
	const key = `mock-key"/<>&世界?= value`
	encoded := jsonBody(t, key)
	ascii := strconv.QuoteToASCII(key)
	cases := []struct {
		name     string
		protocol Protocol
		status   int
		body     string
	}{
		{"openai error JSON", ProtocolOpenAI, 200, jsonBody(t, map[string]any{"error": map[string]any{"message": "invalid key " + key}})},
		{"anthropic error JSON", ProtocolAnthropic, 401, jsonBody(t, map[string]any{"type": "error", "error": map[string]any{"message": "invalid key " + key}})},
		{"gemini error JSON", ProtocolGemini, 403, jsonBody(t, map[string]any{"error": map[string]any{"message": "invalid key " + key}})},
		{"plain echo", ProtocolOpenAI, 400, "invalid key " + key},
		{"escaped JSON in non JSON body", ProtocolOpenAI, 400, "diagnostic: " + encoded},
		{"ASCII escaped echo", ProtocolOpenAI, 400, "diagnostic: " + ascii},
		{"query escaped echo", ProtocolGemini, 400, "invalid key " + url.QueryEscape(key)},
		{"path escaped echo", ProtocolGemini, 400, "invalid key " + url.PathEscape(key)},
		{"HTML escaped echo", ProtocolAnthropic, 400, "invalid key " + html.EscapeString(key)},
		{"blocked message echo", ProtocolGemini, 200, jsonBody(t, map[string]any{"promptFeedback": map[string]any{"blockReason": "SAFETY", "blockReasonMessage": "invalid key " + key}})},
		{"finish message echo", ProtocolGemini, 200, jsonBody(t, map[string]any{"candidates": []any{map[string]any{"finishReason": "SAFETY", "finishMessage": "invalid key " + key}}})},
		{"finish reason echo must not case-convert secret", ProtocolGemini, 200, jsonBody(t, map[string]any{"candidates": []any{map[string]any{"finishReason": key}}})},
		{"controls in diagnostic", ProtocolOpenAI, 400, jsonBody(t, map[string]any{"error": map[string]any{"message": "invalid " + key + "\nline\t\u001b[31m"}})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := mockRequest(t, tc.protocol, tc.status, tc.body)
			req.APIKey = key
			result, err := RunResult(context.Background(), req)
			requireFailure(t, result, err, tc.status, key)
			for _, secret := range []string{encoded[1 : len(encoded)-1], ascii[1 : len(ascii)-1], url.QueryEscape(key), url.PathEscape(key), html.EscapeString(key)} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("diagnostic exposes an encoded key: %v", err)
				}
			}
			if !strings.Contains(err.Error(), "[redacted]") || strings.ContainsAny(err.Error(), "\r\n\t\x1b") {
				t.Fatalf("unsafe/unredacted diagnostic: %v", err)
			}
		})
	}
}

func TestDiagnosticsAreBoundedUTF8AndRedactedBeforeTruncation(t *testing.T) {
	cases := []struct{ name, body string }{
		{"large ASCII error", strings.Repeat("x", 1<<20)},
		{"large Unicode error", "invalid " + testAPIKey + " " + strings.Repeat("界", 1<<18)},
		{"key across cap", strings.Repeat("x", maxErrorDiagnostic-5) + testAPIKey + strings.Repeat("y", maxErrorDiagnostic)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := mockRequest(t, ProtocolOpenAI, 500, tc.body)
			result, err := RunResult(context.Background(), req)
			requireFailure(t, result, err, 500, testAPIKey)
			if len(err.Error()) > maxErrorDiagnostic+128 || !utf8.ValidString(err.Error()) || strings.Contains(err.Error(), testAPIKey[:12]) {
				t.Fatalf("diagnostic is unbounded, invalid or partially exposes a key: length=%d", len(err.Error()))
			}
		})
	}
}

func TestTransportErrorsDoNotIncludeURLQueries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	server.Close() // A deterministic local connection failure, not a real endpoint.
	config := Config{BaseURL: server.URL + "/v1?private=" + testAPIKey, Model: "model", APIKey: testAPIKey}
	result, err := RunResult(context.Background(), Request{Config: config, Prompt: "hello", Timeout: time.Second})
	requireFailure(t, result, err, 0, testAPIKey)
	if strings.Contains(err.Error(), "private=") || strings.Contains(err.Error(), config.BaseURL) {
		t.Fatalf("transport diagnostic retained the configured URL: %v", err)
	}
}

func TestLargeAnswersAreNotTruncated(t *testing.T) {
	text := strings.TrimSpace(strings.Repeat("long answer 世界\n", 32<<10))
	for _, protocol := range ProtocolOptions() {
		t.Run(string(protocol), func(t *testing.T) {
			req, _ := mockRequest(t, protocol, http.StatusOK, nativeAnswer(t, protocol, text))
			result, err := RunResult(context.Background(), req)
			if err != nil || result.Text != text {
				t.Fatalf("large answer: got %d bytes, want %d, error=%v", len(result.Text), len(text), err)
			}
		})
	}
}

func TestResponseSizeLimitClosesHangingBodies(t *testing.T) {
	for _, knownLength := range []bool{true, false} {
		name := "chunked"
		if knownLength {
			name = "content_length"
		}
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			ended := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(ended)
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				if knownLength {
					w.Header().Set("Content-Length", strconv.Itoa(maxResponseBytes+1))
				}
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				if !knownLength {
					chunk := bytes.Repeat([]byte("x"), 32<<10)
					for left := maxResponseBytes + 1; left > 0; {
						n := min(left, len(chunk))
						if _, err := w.Write(chunk[:n]); err != nil {
							return
						}
						w.(http.Flusher).Flush()
						left -= n
					}
				}
				// No EOF: the client must reject the size, then close the body.
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			t.Cleanup(func() { close(release); server.Close() })
			started := time.Now()
			result, err := RunResult(context.Background(), Request{
				Config: Config{BaseURL: server.URL + "/v1", Model: "model", APIKey: testAPIKey},
				Prompt: "hello", Timeout: 5 * time.Second,
			})
			requireFailure(t, result, err, http.StatusOK, testAPIKey)
			if !strings.Contains(err.Error(), "8 MiB") || time.Since(started) > 3*time.Second {
				t.Fatalf("response size was not bounded promptly: %v", err)
			}
			select {
			case <-ended:
			case <-time.After(2 * time.Second):
				t.Fatal("oversized response body was not closed")
			}
		})
	}
}

func TestResponseSizeLimitAppliesAfterDecompression(t *testing.T) {
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := io.Copy(writer, strings.NewReader(strings.Repeat("x", maxResponseBytes+1))); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(compressed.Len()))
		_, _ = w.Write(compressed.Bytes())
	}))
	defer server.Close()
	result, err := RunResult(context.Background(), Request{
		Config: Config{BaseURL: server.URL, Model: "model"}, Prompt: "hello", Timeout: 5 * time.Second,
	})
	requireFailure(t, result, err, http.StatusOK, "")
	if !strings.Contains(err.Error(), "8 MiB") {
		t.Fatalf("decoded response escaped the body limit: %v", err)
	}
}

func TestTruncatedHTTPBodyCannotBookAnOtherwiseValidAnswer(t *testing.T) {
	response := nativeAnswer(t, ProtocolOpenAI, "partial")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(response)+100))
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()
	result, err := RunResult(context.Background(), Request{
		Config: Config{BaseURL: server.URL, Model: "model"}, Prompt: "hello", Timeout: time.Second,
	})
	requireFailure(t, result, err, http.StatusOK, "")
	if !strings.Contains(err.Error(), "read response body") {
		t.Fatalf("truncated body error = %v", err)
	}
}
