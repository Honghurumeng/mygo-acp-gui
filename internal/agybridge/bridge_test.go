package agybridge

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// fakeEndpoint is an OpenAI-compatible endpoint the tests point the bridge at.
// It records the requests it received and answers with the configured reply.
type fakeEndpoint struct {
	t         *testing.T
	mu        sync.Mutex
	requests  []recordedRequest
	models    []string
	reply     func(recordedRequest) (status int, body string)
	streaming bool
	server    *httptest.Server
}

type recordedRequest struct {
	method string
	path   string
	header http.Header
	body   map[string]any
	raw    string
}

func newFakeEndpoint(t *testing.T) *fakeEndpoint {
	t.Helper()
	fake := &fakeEndpoint{
		t:      t,
		models: []string{"test-alpha", "test-beta"},
		reply: func(recordedRequest) (int, string) {
			return http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"test-alpha",` +
				`"choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"hello from the endpoint"}}],` +
				`"usage":{"prompt_tokens":11,"completion_tokens":5,"total_tokens":16}}`
		},
	}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeEndpoint) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	recorded := recordedRequest{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), raw: string(raw)}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &recorded.body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, recorded)
	f.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
		ids := make([]map[string]any, 0, len(f.models))
		for _, id := range f.models {
			ids = append(ids, map[string]any{"id": id, "object": "model"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": ids})
	case r.Method == http.MethodPost:
		status, body := f.reply(recorded)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeEndpoint) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func startBridge(t *testing.T, config Config) *Server {
	t.Helper()
	if config.Protocol == "" {
		config.Protocol = ProtocolOpenAI
	}
	server, err := Start(config)
	if err != nil {
		t.Fatalf("start bridge: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

// geminiTurn builds a request body in the shape the CLI sends, including the
// Google-only fields the bridge has to drop.
func geminiTurn(text string) string {
	return fmt.Sprintf(`{
	  "contents":[{"role":"user","parts":[{"text":%q}]}],
	  "systemInstruction":{"role":"user","parts":[{"text":"be terse"}]},
	  "labels":{"client":"antigravity-cli","goog-originating-service-id":"a153"},
	  "generationConfig":{"maxOutputTokens":256,"thinkingConfig":{"includeThoughts":false,"thinkingBudget":0}}}`,
		text)
}

// readStream collects the data payloads of an SSE reply.
func readStream(t *testing.T, body io.Reader) []map[string]any {
	t.Helper()
	reader := newSSEReader(body)
	frames := make([]map[string]any, 0, 8)
	for {
		payload, err := reader.Next()
		if err == io.EOF {
			return frames
		}
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		var frame map[string]any
		if err := json.Unmarshal(payload, &frame); err != nil {
			t.Fatalf("frame %q: %v", payload, err)
		}
		frames = append(frames, frame)
	}
}

func TestStartRejectsBadConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config Config
		want   string
	}{
		{"protocol", Config{Protocol: "grpc", BaseURL: "https://api.example.com"}, "unsupported protocol"},
		{"streaming", Config{Protocol: ProtocolOpenAI, Streaming: "sometimes", BaseURL: "https://api.example.com"}, "unsupported streaming mode"},
		{"tools", Config{Protocol: ProtocolOpenAI, Tools: "maybe", BaseURL: "https://api.example.com"}, "unsupported tool policy"},
		{"no url", Config{Protocol: ProtocolOpenAI}, "base URL is required"},
		{"bad url", Config{Protocol: ProtocolOpenAI, BaseURL: "api.example.com"}, "http(s)"},
		{"headers", Config{Protocol: ProtocolOpenAI, BaseURL: "https://api.example.com", Headers: "nope"}, "expected Name: Value"},
		{"header name", Config{Protocol: ProtocolOpenAI, BaseURL: "https://api.example.com", Headers: "bad name: 1"}, "invalid header name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Start(tc.config)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestBridgePublishesModelsToAGY(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.models = []string{"alpha-1", "beta-2"}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL})

	response, err := http.Get(server.URL + "/models?pageSize=1000")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	var list struct {
		Models []struct {
			Name        string `json:"name"`
			DisplayName string `json:"displayName"`
		} `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode models: %v", err)
	}
	if len(list.Models) != 2 || list.Models[0].Name != "models/alpha-1" || list.Models[0].DisplayName != "alpha-1" {
		t.Fatalf("models = %+v", list.Models)
	}
	if requests := endpoint.recorded(); len(requests) != 1 || requests[0].path != "/models" {
		t.Fatalf("upstream requests = %+v", requests)
	}
}

func TestBridgeModelListFallsBackToEmpty(t *testing.T) {
	// A 500 on the catalog must still produce a list agy can read, so the
	// session starts and the CLI keeps its built-in gateway models.
	endpoint := newFakeEndpoint(t)
	endpoint.models = nil
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusInternalServerError, `{"error":{"message":"boom"}}`
	}
	server := httptest.NewServer(nil)
	server.Close()
	// Serve the failing endpoint from the fake's handler but answer 500 on GET.
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"catalog unavailable"}}`)
	}))
	defer failing.Close()
	bridgeServer := startBridge(t, Config{BaseURL: failing.URL})

	response, err := http.Get(bridgeServer.URL + "/models")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var list struct {
		Models []any `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 0 {
		t.Fatalf("models = %+v, want none", list.Models)
	}
}

func TestBridgeReplaysNonStreamingEndpointAsGeminiSSE(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"test-alpha",
		  "choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant",
		  "content":"The endpoint answered in one piece, and the bridge replays it as frames."}}],
		  "usage":{"prompt_tokens":9,"completion_tokens":14,"total_tokens":23}}`
	}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/event-stream") {
		t.Fatalf("content type = %q", contentType)
	}

	frames := readStream(t, response.Body)
	var text strings.Builder
	finish := ""
	var usage map[string]any
	for _, frame := range frames {
		candidates, _ := frame["candidates"].([]any)
		for _, raw := range candidates {
			candidate, _ := raw.(map[string]any)
			if reason, ok := candidate["finishReason"].(string); ok {
				finish = reason
			}
			content, _ := candidate["content"].(map[string]any)
			parts, _ := content["parts"].([]any)
			for _, rawPart := range parts {
				part, _ := rawPart.(map[string]any)
				if value, ok := part["text"].(string); ok {
					text.WriteString(value)
				}
			}
		}
		if value, ok := frame["usageMetadata"].(map[string]any); ok {
			usage = value
		}
	}
	want := "The endpoint answered in one piece, and the bridge replays it as frames."
	if text.String() != want {
		t.Fatalf("text = %q, want %q", text.String(), want)
	}
	if len(frames) < 3 {
		t.Fatalf("frames = %d, want the text split over several", len(frames))
	}
	if finish != "STOP" {
		t.Errorf("finishReason = %q", finish)
	}
	if usage == nil || usage["totalTokenCount"] != float64(23) {
		t.Errorf("usage = %+v", usage)
	}

	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(requests))
	}
	if stream, _ := requests[0].body["stream"].(bool); stream {
		t.Errorf("streaming mode Always sent stream=true: %v", requests[0].body["stream"])
	}
	if requests[0].path != "/chat/completions" {
		t.Errorf("path = %q", requests[0].path)
	}
	messages, _ := requests[0].body["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %+v", messages)
	}
	first, _ := messages[0].(map[string]any)
	if first["role"] != "system" || first["content"] != "be terse" {
		t.Errorf("system message = %+v", first)
	}
	if _, ok := requests[0].body["labels"]; ok {
		t.Errorf("Google labels reached the endpoint: %+v", requests[0].body)
	}
	if config, ok := requests[0].body["generationConfig"]; ok {
		t.Errorf("Gemini generationConfig reached the endpoint: %+v", config)
	}
}

func TestBridgeRelaysOpenAIStreamInAutoMode(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusOK, "data: " + `{"id":"c","object":"chat.completion.chunk","created":0,"model":"test-alpha","choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"}}]}` + "\n\n" +
			"data: " + `{"id":"c","object":"chat.completion.chunk","created":0,"model":"test-alpha","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}` + "\n\n"
	}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAuto})

	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	frames := readStream(t, response.Body)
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
	if text.String() != "Hello" {
		t.Fatalf("text = %q", text.String())
	}
	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if stream, _ := requests[0].body["stream"].(bool); !stream {
		t.Errorf("auto mode did not ask for a stream: %+v", requests[0].body)
	}
	if requests[0].header.Get("Accept") != "text/event-stream" {
		t.Errorf("Accept = %q", requests[0].header.Get("Accept"))
	}
}

func TestBridgeRetriesWhenEndpointRefusesStream(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(request recordedRequest) (int, string) {
		if stream, _ := request.body["stream"].(bool); stream {
			return http.StatusBadRequest, `{"error":{"message":"stream is not supported","type":"invalid_request_error"}}`
		}
		return http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"test-alpha",
		  "choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"complete answer"}}],
		  "usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`
	}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAuto})

	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	frames := readStream(t, response.Body)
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
	if text.String() != "complete answer" {
		t.Fatalf("text = %q", text.String())
	}
	requests := endpoint.recorded()
	if len(requests) != 2 {
		t.Fatalf("upstream calls = %d, want the stream plus the retry", len(requests))
	}
	if stream, _ := requests[0].body["stream"].(bool); !stream {
		t.Errorf("first call did not ask for a stream")
	}
	if stream, _ := requests[1].body["stream"].(bool); stream {
		t.Errorf("retry asked for a stream again")
	}
}

func TestBridgeReportsEndpointErrors(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusUnauthorized, `{"error":{"message":"invalid api key"}}`
	}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.Contains(body.Error.Message, "invalid api key") {
		t.Fatalf("message = %q", body.Error.Message)
	}
}

func TestBridgeDropsToolsWhenConfigured(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways, Tools: ToolDrop})

	turn := `{"contents":[{"role":"user","parts":[{"text":"read a file"}]}],
	  "tools":[{"functionDeclarations":[{"name":"read_file","description":"read",
	    "parameters":{"type":"object","properties":{"path":{"type":"string"}}}}]}]}`
	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent",
		"application/json", strings.NewReader(turn))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	frames := readStream(t, response.Body)
	if len(frames) == 0 {
		t.Fatal("no frames")
	}
	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if tools, ok := requests[0].body["tools"]; ok && tools != nil {
		t.Fatalf("tools reached the endpoint: %+v", tools)
	}
}

func TestBridgeStampsToolCallIDs(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	// The CLI leaves the ids out and pairs the result by name and position.
	turn := `{"contents":[
	  {"role":"user","parts":[{"text":"read a.txt"}]},
	  {"role":"model","parts":[{"functionCall":{"name":"read_file","args":{"path":"a.txt"}}}]},
	  {"role":"user","parts":[{"functionResponse":{"name":"read_file","response":{"output":"hello"}}}]}
	],"tools":[{"functionDeclarations":[{"name":"read_file",
	  "parameters":{"type":"object","properties":{"path":{"type":"string"}}}}]}]}`
	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent",
		"application/json", strings.NewReader(turn))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readStream(t, response.Body)

	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	messages, _ := requests[0].body["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("messages = %+v", messages)
	}
	assistant, _ := messages[1].(map[string]any)
	calls, _ := assistant["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("tool calls = %+v", calls)
	}
	call, _ := calls[0].(map[string]any)
	callID, _ := call["id"].(string)
	if !strings.HasPrefix(callID, "agycall_") {
		t.Fatalf("tool call id = %q", callID)
	}
	result, _ := messages[2].(map[string]any)
	if result["tool_call_id"] != callID {
		t.Fatalf("result paired with %v, want %q", result["tool_call_id"], callID)
	}
}

func TestBridgeBreaksRepeatedToolLoop(t *testing.T) {
	// The endpoint ignores the result and asks for the same call again, which
	// is what turned one CLI turn into thousands of upstream messages.
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"test-alpha",
		  "choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"reading again",
		  "tool_calls":[
		    {"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}},
		    {"id":"call_2","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}},
		    {"id":"call_3","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}},
		    {"id":"call_4","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}
		  ]}}],
		  "usage":{"prompt_tokens":5,"completion_tokens":5,"total_tokens":10}}`
	}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	turn := `{"contents":[{"role":"user","parts":[{"text":"read a.txt"}]}],"tools":[{"functionDeclarations":[{"name":"read_file",
	  "parameters":{"type":"object","properties":{"path":{"type":"string"}}}}]}]}`
	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent",
		"application/json", strings.NewReader(turn))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	frames := readStream(t, response.Body)
	var text strings.Builder
	calls := 0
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
				if _, ok := part["functionCall"]; ok {
					calls++
				}
			}
		}
	}
	if calls != 0 {
		t.Fatalf("the loop was relayed: %d function calls", calls)
	}
	if !strings.Contains(text.String(), "read_file") || !strings.Contains(text.String(), "avoid a loop") {
		t.Fatalf("replacement text = %q", text.String())
	}
}

func TestBridgeServesNonStreamingGeminiCall(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	response, err := http.Post(server.URL+"/models/test-alpha:generateContent",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var body struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		UsageMetadata map[string]any `json:"usageMetadata"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Candidates) != 1 || body.Candidates[0].FinishReason != "STOP" {
		t.Fatalf("candidates = %+v", body.Candidates)
	}
	if len(body.Candidates[0].Content.Parts) != 1 || body.Candidates[0].Content.Parts[0].Text != "hello from the endpoint" {
		t.Fatalf("parts = %+v", body.Candidates[0].Content.Parts)
	}
	if body.UsageMetadata["totalTokenCount"] != float64(16) {
		t.Errorf("usage = %+v", body.UsageMetadata)
	}
}

func TestBridgeSendsConfiguredHeaders(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{
		BaseURL: endpoint.server.URL,
		APIKey:  "key-123",
		Headers: "# comment\nx-api-key: abc\nx-tenant: team-1",
	})

	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent",
		"application/json", strings.NewReader(geminiTurn("hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readStream(t, response.Body)

	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	header := requests[0].header
	if got := header.Get("Authorization"); got != "Bearer key-123" {
		t.Errorf("Authorization = %q", got)
	}
	if got := header.Get("x-api-key"); got != "abc" {
		t.Errorf("x-api-key = %q", got)
	}
	if got := header.Get("x-tenant"); got != "team-1" {
		t.Errorf("x-tenant = %q", got)
	}
	if got := header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want the body's own", got)
	}
}

func TestBridgeServesAnthropicEndpoint(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []recordedRequest
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		requests = append(requests, recordedRequest{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), body: body, raw: string(raw)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-test",
		  "content":[{"type":"text","text":"hello from anthropic"}],"stop_reason":"end_turn",
		  "usage":{"input_tokens":12,"output_tokens":4}}`)
	}))
	defer endpoint.Close()

	server := startBridge(t, Config{Protocol: ProtocolAnthropic, BaseURL: endpoint.URL, Streaming: StreamingAlways, APIKey: "sk-ant"})
	response, err := http.Post(server.URL+"/models/claude-test:streamGenerateContent",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	frames := readStream(t, response.Body)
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
	if text.String() != "hello from anthropic" {
		t.Fatalf("text = %q", text.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 1 {
		t.Fatalf("anthropic calls = %d", len(requests))
	}
	if requests[0].path != "/messages" {
		t.Errorf("path = %q", requests[0].path)
	}
	if got := requests[0].header.Get("anthropic-version"); got == "" {
		t.Errorf("anthropic-version header missing")
	}
	if got := requests[0].header.Get("Authorization"); got != "Bearer sk-ant" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestBridgeServesSlashedModelID(t *testing.T) {
	// An OpenAI-compatible catalog spells model names as "vendor/model", and
	// agy puts the picked name verbatim into its path. Rejecting the slash made
	// every turn of such a model answer "unknown gateway route".
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"deepseek/deepseek-v4.1-flash",
		  "choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant",
		  "content":"slashed model reply"}}],
		  "usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`
	}
	server := startBridge(t, Config{
		BaseURL:   endpoint.server.URL,
		Streaming: StreamingAlways,
		Models:    []string{"deepseek/deepseek-v4.1-flash"},
	})

	response, err := http.Post(server.URL+"/models/deepseek/deepseek-v4.1-flash:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	var text strings.Builder
	for _, frame := range readStream(t, response.Body) {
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
	if text.String() != "slashed model reply" {
		t.Fatalf("text = %q", text.String())
	}
	// The upstream request must carry the whole id, not just its last segment.
	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("endpoint calls = %d", len(requests))
	}
	if model, _ := requests[0].body["model"].(string); model != "deepseek/deepseek-v4.1-flash" {
		t.Errorf("upstream model = %q", model)
	}
}

func TestParseModelPath(t *testing.T) {
	for _, tc := range []struct {
		path   string
		model  string
		action string
		ok     bool
	}{
		{"/v1beta/models/gemini-1:streamGenerateContent", "gemini-1", streamAction, true},
		{"/v1beta/models/gemini-1:generateContent", "gemini-1", generateAction, true},
		// A model id may carry slashes: agy puts the id from the model list
		// verbatim into the path, and OpenAI-compatible catalogs spell names
		// as "vendor/model".
		{"/v1beta/models/deepseek/deepseek-v4.1-flash:streamGenerateContent", "deepseek/deepseek-v4.1-flash", streamAction, true},
		{"/v1/models/models/gemini-1:generateContent", "models/gemini-1", generateAction, true},
		{"/v1beta/models/:generateContent", "", "", false},
		{"/v1beta/models/a//b:generateContent", "", "", false},
		{"/v1beta/models/a/../b:generateContent", "", "", false},
		{"/v1beta/models/..:generateContent", "", "", false},
		{"/v1beta/models/a\\b:generateContent", "", "", false},
		{"/v1beta/models/a:countTokens", "", "", false},
		{"/v1beta/other", "", "", false},
	} {
		model, action, ok := parseModelPath(tc.path)
		if ok != tc.ok || (ok && (model != tc.model || action != tc.action)) {
			t.Errorf("parseModelPath(%q) = %q, %q, %v", tc.path, model, action, ok)
		}
	}
}

func TestChunkRunesKeepsCharactersWhole(t *testing.T) {
	chunks := chunkRunes("你好世界再见", 2)
	want := []string{"你好", "世界", "再见"}
	if len(chunks) != len(want) {
		t.Fatalf("chunks = %q", chunks)
	}
	for i := range want {
		if chunks[i] != want[i] {
			t.Fatalf("chunks = %q, want %q", chunks, want)
		}
	}
}

func TestBridgeStopsWithClose(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{BaseURL: endpoint.server.URL})
	url := server.URL
	if err := server.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	// The port is closed: the request must fail instead of reaching the fake.
	if _, err := client.Get(url + "/models"); err == nil {
		t.Fatal("the bridge still listens after Close")
	}
}

func TestBridgeServesCuratedModels(t *testing.T) {
	// A curated list wins over the endpoint's catalog: agy gets exactly these
	// ids and no upstream model call happens at all.
	endpoint := newFakeEndpoint(t)
	endpoint.models = []string{"from-endpoint-1", "from-endpoint-2"}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Models: []string{" curated-a ", "curated-b", "curated-a", ""}})

	response, err := http.Get(server.URL + "/models?pageSize=1000")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	var list struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 2 || list.Models[0].Name != "models/curated-a" || list.Models[1].Name != "models/curated-b" {
		t.Fatalf("models = %+v", list.Models)
	}
	if requests := endpoint.recorded(); len(requests) != 0 {
		t.Fatalf("the bridge called the endpoint's catalog: %+v", requests)
	}
}

func TestBridgeEmptyCuratedListServesNothing(t *testing.T) {
	// An explicitly empty list is a decision, not a fallback: agy must see no
	// models instead of the endpoint's catalog.
	endpoint := newFakeEndpoint(t)
	endpoint.models = []string{"from-endpoint"}
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Models: []string{}})

	response, err := http.Get(server.URL + "/models")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	var list struct {
		Models []any `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 0 {
		t.Fatalf("models = %+v", list.Models)
	}
	if requests := endpoint.recorded(); len(requests) != 0 {
		t.Fatalf("the bridge called the endpoint's catalog: %+v", requests)
	}
}

func TestBridgeForwardsGeminiTurnsUnchanged(t *testing.T) {
	// The Gemini protocol exists for the curated list; the turn itself must
	// reach the endpoint as agy wrote it and come back unchanged.
	var (
		mu     sync.Mutex
		seen   []recordedRequest
		hits   = 0
		stream string
	)
	stream = "data: " + `{"candidates":[{"content":{"parts":[{"text":"native gemini"}]},"finishReason":"STOP","index":0}]}` + "\n\n"
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, recordedRequest{method: r.Method, path: r.URL.Path, raw: string(raw), header: r.Header.Clone()})
		hits++
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	defer endpoint.Close()

	server := startBridge(t, Config{Protocol: ProtocolGemini, BaseURL: endpoint.URL, Models: []string{"gemini-curated"}})
	response, err := http.Post(server.URL+"/models/gemini-curated:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(body), "native gemini") {
		t.Fatalf("body = %q", body)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("endpoint hits = %d", hits)
	}
	if seen[0].path != "/models/gemini-curated:streamGenerateContent" {
		t.Fatalf("path = %q", seen[0].path)
	}
	if !strings.Contains(seen[0].raw, `"contents"`) {
		t.Fatalf("body = %q", seen[0].raw)
	}
}

// TestBridgeAppliesConfiguredReasoning covers the value the settings panel
// forces on a model. agy never transmits its own thought_level in gateway mode,
// so whatever the CLI asks for, the turn reaches the endpoint with the
// configured effort. A model without one keeps agy's request untouched.
func TestBridgeAppliesConfiguredReasoning(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []recordedRequest
	)
	stream := "data: " + `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}]}` + "\n\n"
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, recordedRequest{method: r.Method, path: r.URL.Path, raw: string(raw)})
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stream)
	}))
	defer endpoint.Close()

	server := startBridge(t, Config{
		Protocol:  ProtocolGemini,
		BaseURL:   endpoint.URL,
		Models:    []string{"curated", "plain"},
		Reasoning: map[string]string{"curated": "HIGH", "plain": ""},
	})
	turn := func(model string) {
		t.Helper()
		response, err := http.Post(server.URL+"/models/"+model+":streamGenerateContent?alt=sse",
			"application/json", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
			 "generationConfig":{"maxOutputTokens":256,"thinkingConfig":{"includeThoughts":false,"thinkingBudget":0}}}`))
		if err != nil {
			t.Fatalf("turn %s: %v", model, err)
		}
		defer response.Body.Close()
		readStream(t, response.Body)
	}
	turn("curated")
	turn("plain")

	mu.Lock()
	captured := append([]recordedRequest(nil), seen...)
	mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("endpoint hits = %d", len(captured))
	}
	var forced map[string]any
	if err := json.Unmarshal([]byte(captured[0].raw), &forced); err != nil {
		t.Fatalf("body: %v", err)
	}
	config, _ := forced["generationConfig"].(map[string]any)
	thinking, _ := config["thinkingConfig"].(map[string]any)
	if thinking["thinkingLevel"] != "HIGH" {
		t.Errorf("thinkingConfig = %+v, want thinkingLevel HIGH", thinking)
	}
	// The gateway's own "no thinking" budget must not survive next to a forced
	// level, or the endpoint gets two contradicting controls.
	if _, ok := thinking["thinkingBudget"]; ok {
		t.Errorf("forced turn kept thinkingBudget: %+v", thinking)
	}
	// A model with no configured value is forwarded as agy wrote it: a Gemini
	// endpoint understands thinkingBudget: 0 natively.
	if !strings.Contains(captured[1].raw, `"thinkingBudget":0`) {
		t.Errorf("plain turn lost agy's own budget: %q", captured[1].raw)
	}
	if strings.Contains(captured[1].raw, "thinkingLevel") {
		t.Errorf("plain turn invented a level: %q", captured[1].raw)
	}
}

func TestListModelsReadsEndpointCatalog(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.models = []string{"zeta", "alpha"}
	models, err := ListModels(Config{Protocol: ProtocolOpenAI, BaseURL: endpoint.server.URL})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 || models[0].ID != "alpha" || models[1].ID != "zeta" {
		t.Fatalf("models = %+v", models)
	}
}

// The default upstream client must follow the system's proxy settings (and
// proxy environment overrides), as the app's web view does. Otherwise model
// list fetches and bridged turns bypass a local proxy and fail on endpoints
// whose DNS or TLS only work through it.
func TestDefaultHTTPClientUsesSystemProxy(t *testing.T) {
	config, err := normalizeConfig(Config{Protocol: ProtocolGemini, BaseURL: "https://example.test/v1beta"})
	if err != nil {
		t.Fatalf("normalizeConfig: %v", err)
	}
	if config.HTTPClient == nil || config.HTTPClient.Transport != netproxy.Transport() {
		t.Fatalf("default client transport must be netproxy.Transport()")
	}
}

// TestBridgeRelaysReasoningContent covers an OpenAI-compatible endpoint that
// reports its thinking in `reasoning_content`. The translation library treats
// that field as an unsupported extension and refuses the whole turn, which used
// to end every answer with "translation stream is closed".
func TestBridgeRelaysReasoningContent(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(request recordedRequest) (int, string) {
		if stream, _ := request.body["stream"].(bool); stream {
			return http.StatusOK, "data: " + `{"id":"c","object":"chat.completion.chunk","created":0,"model":"test-alpha","choices":[{"index":0,"delta":{"reasoning_content":"thinking it over"}}]}` + "\n\n" +
				"data: " + `{"id":"c","object":"chat.completion.chunk","created":0,"model":"test-alpha","choices":[{"index":0,"delta":{"content":"pong"},"finish_reason":"stop"}]}` + "\n\n"
		}
		return http.StatusOK, `{"id":"chatcmpl-1","object":"chat.completion","created":0,"model":"test-alpha",
		  "choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"pong",
		  "reasoning_content":"thinking it over"}}],
		  "usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`
	}

	for _, mode := range []StreamingMode{StreamingAuto, StreamingAlways} {
		server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: mode})
		response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent?alt=sse",
			"application/json", strings.NewReader(geminiTurn("say hi")))
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(response.Body)
			t.Fatalf("mode %s: status = %d body = %s", mode, response.StatusCode, raw)
		}
		var text, thought strings.Builder
		for _, frame := range readStream(t, response.Body) {
			candidates, _ := frame["candidates"].([]any)
			for _, raw := range candidates {
				candidate, _ := raw.(map[string]any)
				content, _ := candidate["content"].(map[string]any)
				parts, _ := content["parts"].([]any)
				for _, rawPart := range parts {
					part, _ := rawPart.(map[string]any)
					value, _ := part["text"].(string)
					if isThought, _ := part["thought"].(bool); isThought {
						thought.WriteString(value)
						continue
					}
					text.WriteString(value)
				}
			}
		}
		if text.String() != "pong" {
			t.Errorf("mode %s: text = %q", mode, text.String())
		}
		if thought.String() != "thinking it over" {
			t.Errorf("mode %s: thought = %q", mode, thought.String())
		}
	}
}

// TestBridgeDropsDisabledThinking covers the gateway mode's
// `thinkingConfig.thinkingBudget = 0`: the translation turns it into
// `reasoning_effort: "none"`, a value endpoints spell differently or reject, so
// the bridge leaves the control out.
func TestBridgeDropsDisabledThinking(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(geminiTurn("say hi")))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readStream(t, response.Body)
	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if effort, ok := requests[0].body["reasoning_effort"]; ok {
		t.Errorf("reasoning_effort reached the endpoint: %v", effort)
	}
	if reasoning, ok := requests[0].body["reasoning"]; ok {
		t.Errorf("reasoning control reached the endpoint: %v", reasoning)
	}

	// A real thinking level still has to reach the endpoint.
	picked := geminiTurn("say hi")
	picked = strings.Replace(picked, `{"includeThoughts":false,"thinkingBudget":0}`, `{"includeThoughts":true,"thinkingLevel":"HIGH"}`, 1)
	response, err = http.Post(server.URL+"/models/test-alpha:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(picked))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readStream(t, response.Body)
	requests = endpoint.recorded()
	if len(requests) != 2 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if requests[1].body["reasoning_effort"] != "high" {
		t.Errorf("reasoning_effort = %v, want high", requests[1].body["reasoning_effort"])
	}
}

// TestBridgeKeepsIncludeThoughtsForMessages covers the one target that can
// express whether reasoning text is shown. Chat Completions cannot, so there it
// is dropped and the endpoint's reasoning is relayed as a Gemini thought; for
// Messages the flag reaches the endpoint unchanged.
func TestBridgeKeepsIncludeThoughtsForMessages(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	endpoint.reply = func(recordedRequest) (int, string) {
		return http.StatusOK, `{"id":"msg_1","type":"message","role":"assistant","model":"test-alpha",
		  "content":[{"type":"text","text":"hello from messages"}],"stop_reason":"end_turn",
		  "usage":{"input_tokens":3,"output_tokens":2}}`
	}
	server := startBridge(t, Config{Protocol: ProtocolAnthropic, BaseURL: endpoint.server.URL, Streaming: StreamingAlways})

	// A disabled budget is dropped for every target; a display flag without a
	// budget is the one control Messages can carry.
	turn := `{"contents":[{"role":"user","parts":[{"text":"say hi"}]}],
	  "generationConfig":{"maxOutputTokens":256,"thinkingConfig":{"includeThoughts":false}}}`
	response, err := http.Post(server.URL+"/models/test-alpha:streamGenerateContent?alt=sse",
		"application/json", strings.NewReader(turn))
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	defer response.Body.Close()
	readStream(t, response.Body)
	requests := endpoint.recorded()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	thinking, _ := requests[0].body["thinking"].(map[string]any)
	if requests[0].body["thinking"] == nil {
		t.Fatalf("thinking control missing: %+v", requests[0].body)
	}
	if thinking["display"] != "omitted" {
		t.Errorf("thinking = %+v, want display omitted for includeThoughts=false", thinking)
	}
	if _, ok := requests[0].body["reasoning_effort"]; ok {
		t.Errorf("Chat control leaked into Messages: %+v", requests[0].body)
	}
}
