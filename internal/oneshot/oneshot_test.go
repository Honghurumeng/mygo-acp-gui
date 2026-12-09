package oneshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testAPIKey = "local-mock-secret-never-a-real-key"

func jsonBody(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func nativeAnswer(t *testing.T, protocol Protocol, text string) string {
	t.Helper()
	switch protocol {
	case ProtocolOpenAI:
		return jsonBody(t, map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}}}})
	case ProtocolAnthropic:
		return jsonBody(t, map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}}})
	case ProtocolGemini:
		return jsonBody(t, map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"role": "model", "parts": []any{map[string]any{"text": text}}}}}})
	default:
		t.Fatalf("bad test protocol %q", protocol)
		return ""
	}
}

func mockRequest(t *testing.T, protocol Protocol, status int, response string) (Request, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(server.Close)
	return Request{
		Config: Config{Protocol: protocol, BaseURL: server.URL + "/api/v1", APIKey: testAPIKey, Model: "requested/model"},
		Prompt: "hello 世界", Timeout: 5 * time.Second,
	}, &calls
}

func requireFailure(t *testing.T, result Result, err error, status int, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("call succeeded unexpectedly: %+v", result)
	}
	if result != (Result{}) {
		t.Fatalf("failed call returned a bookable result: %+v", result)
	}
	if status != 0 && !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
		t.Fatalf("error has no upstream HTTP status: %v", err)
	}
	if key != "" && strings.Contains(err.Error(), key) {
		t.Fatalf("error exposes the configured key: %v", err)
	}
}

func checkAuth(t *testing.T, r *http.Request, protocol Protocol, key string) {
	t.Helper()
	want := map[string]string{
		"Authorization": "", "x-api-key": "", "x-goog-api-key": "", "anthropic-version": "",
	}
	switch protocol {
	case ProtocolOpenAI:
		if key != "" {
			want["Authorization"] = "Bearer " + key
		}
	case ProtocolAnthropic:
		want["anthropic-version"] = "2023-06-01"
		want["x-api-key"] = key
	case ProtocolGemini:
		want["x-goog-api-key"] = key
	}
	for header, value := range want {
		if got := r.Header.Get(header); got != value {
			t.Errorf("%s header = %q, want %q", header, got, value)
		}
	}
}

func TestRunResultNativeRequestsAndResponses(t *testing.T) {
	const prompt = "  用户问题 🌏\nkeep whitespace  "
	const system = "  系统 instructions\nbe brief  "
	const query = "tag=one&tag=two&empty=&hint=%2F&next=/"
	cases := []struct {
		protocol Protocol
		root     string
		path     string
		body     map[string]any
		response string
		model    string
		tokens   Tokens
	}{
		{
			protocol: ProtocolOpenAI, root: "/v1/", path: "/v1/chat/completions",
			body: map[string]any{"model": "vendor/model", "stream": false, "messages": []any{
				map[string]any{"role": "system", "content": system}, map[string]any{"role": "user", "content": prompt},
			}},
			response: `{"provider":"spoofed","durationMs":987654321,"model":" actual/openai ","choices":[{"message":{"role":"assistant","content":"  answer 世界  \n","reasoning_content":"private reasoning"},"finish_reason":"stop"},{"message":{"content":"not the first answer"}}],"usage":{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130,"prompt_tokens_details":{"cached_tokens":40},"completion_tokens_details":{"reasoning_tokens":12}}}`,
			model:    "actual/openai", tokens: Tokens{Total: 130, Input: 60, Output: 30, Thought: 12, CachedRead: 40},
		},
		{
			protocol: ProtocolAnthropic, root: "/v1/", path: "/v1/messages",
			body: map[string]any{"model": "vendor/model", "system": system, "stream": false, "max_tokens": float64(4096),
				"messages": []any{map[string]any{"role": "user", "content": prompt}}},
			response: `{"type":"message","role":"assistant","model":"actual/anthropic","stop_reason":"end_turn","content":[{"type":"thinking","thinking":"private reasoning"},{"type":"text","text":"  answer "},{"type":"tool_use","id":"ignored","name":"ignored","input":{}},{"type":"text","text":"世界  \n"}],"usage":{"input_tokens":100,"output_tokens":30,"cache_read_input_tokens":40,"cache_creation_input_tokens":10}}`,
			model:    "actual/anthropic", tokens: Tokens{Total: 180, Input: 100, Output: 30, CachedRead: 40, CachedWrite: 10},
		},
		{
			protocol: ProtocolGemini, root: "/v1beta/", path: "/v1beta/models/vendor/model:generateContent",
			body: map[string]any{
				"systemInstruction": map[string]any{"parts": []any{map[string]any{"text": system}}},
				"contents":          []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": prompt}}}},
			},
			response: `{"modelVersion":"actual/gemini","candidates":[{"finishReason":"STOP","content":{"role":"model","parts":[{"text":"private reasoning","thought":true},{"text":"  answer "},{"functionCall":{"name":"ignored","args":{}}},{"text":"世界  \n","thought":false}]}},{"content":{"parts":[{"text":"not the first answer"}]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":30,"thoughtsTokenCount":12,"cachedContentTokenCount":40,"totalTokenCount":142}}`,
			model:    "actual/gemini", tokens: Tokens{Total: 142, Input: 60, Output: 42, Thought: 12, CachedRead: 40},
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.EscapedPath() != tc.path || r.URL.RawQuery != query {
					t.Errorf("request = %s %s?%s", r.Method, r.URL.EscapedPath(), r.URL.RawQuery)
				}
				checkAuth(t, r, tc.protocol, testAPIKey)
				if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
					t.Errorf("JSON headers missing: %v", r.Header)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("invalid request JSON: %v", err)
				} else if !reflect.DeepEqual(body, tc.body) {
					t.Errorf("native body = %#v, want %#v", body, tc.body)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.response)
			}))
			defer server.Close()
			req := Request{
				Config: Config{Protocol: Protocol(" " + strings.ToUpper(string(tc.protocol)) + " "),
					BaseURL: server.URL + tc.root + "?" + query, APIKey: " " + testAPIKey + " ", Model: " vendor/model "},
				SystemPrompt: system, Prompt: prompt, Job: JobThoughtSummary,
			}
			original := req
			started := time.Now()
			result, err := RunResult(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if result.Text != "answer 世界" || result.Provider != string(tc.protocol) || result.Model != tc.model || result.Tokens != tc.tokens {
				t.Fatalf("result = %+v, want text/model/tokens for %s", result, tc.protocol)
			}
			if result.DurationMs < 0 || result.DurationMs > time.Since(started).Milliseconds()+1 {
				t.Errorf("duration is not elapsed wall time: %d ms", result.DurationMs)
			}
			if calls.Load() != 1 || req != original {
				t.Fatalf("calls = %d, request mutated = %v", calls.Load(), req != original)
			}
		})
	}
}

func TestRunWrapperNoAuthAndNoSystem(t *testing.T) {
	if DefaultTimeout != 60*time.Second {
		t.Fatalf("DefaultTimeout = %s", DefaultTimeout)
	}
	for _, protocol := range ProtocolOptions() {
		t.Run(string(protocol), func(t *testing.T) {
			response := nativeAnswer(t, protocol, "  hello 世界 \n")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				checkAuth(t, r, protocol, "")
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if _, ok := body["system"]; ok {
					t.Error("blank Anthropic system was sent")
				}
				if _, ok := body["systemInstruction"]; ok {
					t.Error("blank Gemini system was sent")
				}
				if messages, ok := body["messages"].([]any); ok && len(messages) != 1 {
					t.Errorf("blank system message was sent: %v", messages)
				}
				_, _ = io.WriteString(w, response) // Valid JSON also works without a JSON Content-Type.
			}))
			defer server.Close()
			configured := protocol
			if protocol == ProtocolOpenAI {
				configured = "" // The only protocol default is OpenAI Chat Completions.
			}
			text, err := Run(context.Background(), Request{
				Config:       Config{Protocol: configured, BaseURL: server.URL, Model: "model", APIKey: "   "},
				SystemPrompt: " \n ", Prompt: "hello", Timeout: -1,
			})
			if err != nil || text != "hello 世界" {
				t.Fatalf("Run = %q, %v", text, err)
			}
		})
	}
}

func TestEndpointRootsCompleteRoutesModelsAndQueries(t *testing.T) {
	const query = "tag=one&tag=two&empty=&encoded=%2F&next=/"
	longModel := "vendor/" + strings.Repeat("model-", 4096)
	cases := []struct {
		name     string
		protocol Protocol
		basePath string
		model    string
		wantPath string
	}{
		{"openai no guessed version", ProtocolOpenAI, "", "model", "/chat/completions"},
		{"openai complete", ProtocolOpenAI, "/proxy/v1/chat/completions/", longModel, "/proxy/v1/chat/completions"},
		{"openai does not convert responses API", ProtocolOpenAI, "/v1/responses", "model", "/v1/responses/chat/completions"},
		{"anthropic no guessed version", ProtocolAnthropic, "", "model", "/messages"},
		{"anthropic complete", ProtocolAnthropic, "/proxy/v1/messages///", longModel, "/proxy/v1/messages"},
		{"escaped base path", ProtocolAnthropic, "/proxy%2Froot/v1/", "model", "/proxy%2Froot/v1/messages"},
		{"gemini no guessed version", ProtocolGemini, "", "models/vendor/model", "/models/vendor/model:generateContent"},
		{"gemini long slash model", ProtocolGemini, "/v1beta/", "models/" + longModel, "/v1beta/models/" + longModel + ":generateContent"},
		{"gemini escapes path delimiters", ProtocolGemini, "/v1beta/", "models/vendor/模型 ?#%literal", "/v1beta/models/vendor/" + url.PathEscape("模型 ?#%literal") + ":generateContent"},
		{"gemini complete", ProtocolGemini, "/proxy/v1beta/models/vendor/model:generateContent/", "models/vendor/model", "/proxy/v1beta/models/vendor/model:generateContent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := nativeAnswer(t, tc.protocol, "answer")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != tc.wantPath || r.URL.RawQuery != query {
					t.Errorf("endpoint mismatch: path=%q, query=%q", r.URL.EscapedPath(), r.URL.RawQuery)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if tc.protocol != ProtocolGemini && body["model"] != tc.model {
					t.Errorf("model was rewritten: %v", body["model"])
				}
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()
			result, err := RunResult(context.Background(), Request{
				Config: Config{Protocol: tc.protocol, BaseURL: server.URL + tc.basePath + "?" + query, Model: " " + tc.model + " "},
				Prompt: "hello", Timeout: 5 * time.Second,
			})
			if err != nil || result.Model != tc.model || result.Provider != string(tc.protocol) {
				t.Fatalf("model fallback/endpoint failed: model=%q, error=%v", result.Model, err)
			}
		})
	}
}

func TestModelFallbackWhenResponseModelBlank(t *testing.T) {
	cases := []struct {
		protocol Protocol
		response string
	}{
		{ProtocolOpenAI, `{"model":"  ","choices":[{"message":{"content":"answer"}}]}`},
		{ProtocolAnthropic, `{"model":"  ","content":[{"type":"text","text":"answer"}]}`},
		{ProtocolGemini, `{"modelVersion":"  ","candidates":[{"content":{"parts":[{"text":"answer"}]}}]}`},
	}
	for _, tc := range cases {
		req, _ := mockRequest(t, tc.protocol, http.StatusOK, tc.response)
		result, err := RunResult(context.Background(), req)
		if err != nil || result.Model != req.Model {
			t.Errorf("%s blank model fallback = %q, %v", tc.protocol, result.Model, err)
		}
	}
}

func bodyWithUsage(protocol Protocol, usage string) string {
	switch protocol {
	case ProtocolOpenAI:
		return `{"choices":[{"message":{"content":"answer"}}],"usage":` + usage + `}`
	case ProtocolAnthropic:
		return `{"content":[{"type":"text","text":"answer"}],"usage":` + usage + `}`
	case ProtocolGemini:
		return `{"candidates":[{"content":{"parts":[{"text":"answer"}]}}],"usageMetadata":` + usage + `}`
	default:
		panic("invalid test protocol")
	}
}

func TestNativeTokenAccounting(t *testing.T) {
	cases := []struct {
		name     string
		protocol Protocol
		usage    string
		want     Tokens
	}{
		{"openai missing total", ProtocolOpenAI, `{"prompt_tokens":10,"completion_tokens":6,"prompt_tokens_details":{"cached_tokens":3},"completion_tokens_details":{"reasoning_tokens":4}}`, Tokens{Total: 16, Input: 7, Output: 6, Thought: 4, CachedRead: 3}},
		{"openai upstream total", ProtocolOpenAI, `{"prompt_tokens":10,"completion_tokens":6,"total_tokens":99,"completion_tokens_details":{"reasoning_tokens":4}}`, Tokens{Total: 99, Input: 10, Output: 6, Thought: 4}},
		{"openai explicit zero total", ProtocolOpenAI, `{"prompt_tokens":10,"completion_tokens":6,"total_tokens":0}`, Tokens{Input: 10, Output: 6}},
		{"openai null total", ProtocolOpenAI, `{"prompt_tokens":10,"completion_tokens":6,"total_tokens":null}`, Tokens{Total: 16, Input: 10, Output: 6}},
		{"openai negative counters", ProtocolOpenAI, `{"prompt_tokens":-10,"completion_tokens":-6,"total_tokens":-9,"prompt_tokens_details":{"cached_tokens":-3},"completion_tokens_details":{"reasoning_tokens":-4}}`, Tokens{}},
		{"openai cache exceeds prompt", ProtocolOpenAI, `{"prompt_tokens":2,"completion_tokens":1,"prompt_tokens_details":{"cached_tokens":5},"completion_tokens_details":{"reasoning_tokens":1}}`, Tokens{Total: 6, Output: 1, Thought: 1, CachedRead: 5}},
		{"anthropic cache is separate input", ProtocolAnthropic, `{"input_tokens":10,"output_tokens":6,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}`, Tokens{Total: 21, Input: 10, Output: 6, CachedRead: 3, CachedWrite: 2}},
		{"anthropic optional upstream total", ProtocolAnthropic, `{"input_tokens":10,"output_tokens":6,"total_tokens":50}`, Tokens{Total: 50, Input: 10, Output: 6}},
		{"anthropic negative counters", ProtocolAnthropic, `{"input_tokens":-10,"output_tokens":-6,"cache_read_input_tokens":-3,"cache_creation_input_tokens":-2}`, Tokens{}},
		{"anthropic no invented reasoning field", ProtocolAnthropic, `{"input_tokens":10,"output_tokens":6,"reasoning_tokens":4}`, Tokens{Total: 16, Input: 10, Output: 6}},
		{"gemini missing total includes thought once", ProtocolGemini, `{"promptTokenCount":10,"candidatesTokenCount":6,"thoughtsTokenCount":4,"cachedContentTokenCount":3}`, Tokens{Total: 20, Input: 7, Output: 10, Thought: 4, CachedRead: 3}},
		{"gemini upstream total", ProtocolGemini, `{"promptTokenCount":10,"candidatesTokenCount":6,"thoughtsTokenCount":4,"totalTokenCount":50}`, Tokens{Total: 50, Input: 10, Output: 10, Thought: 4}},
		{"gemini explicit zero total", ProtocolGemini, `{"promptTokenCount":10,"candidatesTokenCount":6,"thoughtsTokenCount":4,"totalTokenCount":0}`, Tokens{Input: 10, Output: 10, Thought: 4}},
		{"gemini negative counters", ProtocolGemini, `{"promptTokenCount":-10,"candidatesTokenCount":-6,"thoughtsTokenCount":-4,"cachedContentTokenCount":-3,"totalTokenCount":-9}`, Tokens{}},
		{"gemini cache exceeds prompt", ProtocolGemini, `{"promptTokenCount":2,"candidatesTokenCount":-1,"thoughtsTokenCount":4,"cachedContentTokenCount":5}`, Tokens{Total: 9, Output: 4, Thought: 4, CachedRead: 5}},
		{"openai overflow clamp", ProtocolOpenAI, `{"prompt_tokens":999999999999999999999,"completion_tokens":1}`, Tokens{Total: maxTokenCount, Input: maxTokenCount, Output: 1}},
		{"anthropic sum saturates", ProtocolAnthropic, `{"input_tokens":9223372036854775807,"output_tokens":6,"cache_creation_input_tokens":2}`, Tokens{Total: maxTokenCount, Input: maxTokenCount, Output: 6, CachedWrite: 2}},
		{"gemini output sum saturates", ProtocolGemini, `{"candidatesTokenCount":9223372036854775807,"thoughtsTokenCount":4}`, Tokens{Total: maxTokenCount, Output: maxTokenCount, Thought: 4}},
		{"negative overflow clamp", ProtocolOpenAI, `{"prompt_tokens":-999999999999999999999}`, Tokens{}},
	}
	for _, protocol := range ProtocolOptions() {
		cases = append(cases, struct {
			name     string
			protocol Protocol
			usage    string
			want     Tokens
		}{string(protocol) + " no usage", protocol, "null", Tokens{}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := mockRequest(t, tc.protocol, http.StatusOK, bodyWithUsage(tc.protocol, tc.usage))
			result, err := RunResult(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if result.Tokens != tc.want {
				t.Fatalf("tokens = %+v, want %+v", result.Tokens, tc.want)
			}
		})
	}
}

func TestRunResultRejectsInvalidRequestsBeforeHTTP(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		t.Error("invalid request reached HTTP")
	}))
	defer server.Close()
	valid := Config{BaseURL: server.URL + "/v1", Model: "model"}
	cases := []struct {
		name   string
		config Config
		prompt string
		want   error
	}{
		{"missing config", Config{}, "hello", ErrNotConfigured},
		{"unknown protocol", Config{Protocol: "other", BaseURL: valid.BaseURL, Model: "model"}, "hello", ErrUnsupportedProtocol},
		{"fragment", Config{BaseURL: valid.BaseURL + "#fragment", Model: "model"}, "hello", ErrInvalidURL},
		{"URL whitespace", Config{BaseURL: valid.BaseURL + "/bad space/", Model: "model"}, "hello", ErrInvalidURL},
		{"invalid key", Config{BaseURL: valid.BaseURL, Model: "model", APIKey: "secret\n"}, "hello", ErrInvalidAPIKey},
		{"traversal", Config{BaseURL: valid.BaseURL, Model: "vendor/../model"}, "hello", ErrInvalidModel},
		{"Gemini endpoint mismatch", Config{Protocol: ProtocolGemini, BaseURL: valid.BaseURL + "/models/other:generateContent", Model: "model"}, "hello", ErrInvalidModel},
		{"empty prompt", valid, " \n \t ", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := RunResult(context.Background(), Request{Config: tc.config, Prompt: tc.prompt})
			requireFailure(t, result, err, 0, "")
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := RunResult(ctx, Request{Config: valid, Prompt: "hello"})
	requireFailure(t, result, err, 0, "")
	if !errors.Is(err, context.Canceled) || calls.Load() != 0 {
		t.Fatalf("pre-canceled request: calls=%d, error=%v", calls.Load(), err)
	}
}

func TestRunWrapperReturnsEmptyTextOnFailureWithoutRetry(t *testing.T) {
	req, calls := mockRequest(t, ProtocolOpenAI, http.StatusServiceUnavailable, `{"error":{"message":"temporarily unavailable"}}`)
	text, err := Run(context.Background(), req)
	if text != "" || err == nil || calls.Load() != 1 {
		t.Fatalf("Run failure = %q, %v, calls=%d", text, err, calls.Load())
	}
}
