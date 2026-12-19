package agybridge

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBridgeServesConfiguredTokenLimits(t *testing.T) {
	endpoint := newFakeEndpoint(t)
	server := startBridge(t, Config{
		BaseURL: endpoint.server.URL,
		Models:  []string{"limited", "plain"},
		Limits: map[string]ModelLimits{
			"limited": {ContextWindow: 128000, MaxOutputTokens: 4096},
		},
	})
	response, err := http.Get(server.URL + "/models")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	var list struct {
		Models []struct {
			Name             string `json:"name"`
			InputTokenLimit  int    `json:"inputTokenLimit"`
			OutputTokenLimit int    `json:"outputTokenLimit"`
		} `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 2 {
		t.Fatalf("models = %+v", list.Models)
	}
	if list.Models[0].Name != "models/limited" || list.Models[0].InputTokenLimit != 128000 || list.Models[0].OutputTokenLimit != 4096 {
		t.Fatalf("limited entry = %+v", list.Models[0])
	}
	// A model without configured limits omits the fields so agy keeps its own
	// defaults instead of receiving zero limits.
	if list.Models[1].Name != "models/plain" || list.Models[1].InputTokenLimit != 0 || list.Models[1].OutputTokenLimit != 0 {
		t.Fatalf("plain entry = %+v", list.Models[1])
	}
	if requests := endpoint.recorded(); len(requests) != 0 {
		t.Fatalf("curated list queried the endpoint: %+v", requests)
	}
}

func TestBridgeCatalogPreservesEndpointTokenLimits(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/models") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"name":"models/gemini-limited","displayName":"Gemini Limited","inputTokenLimit":200000,"outputTokenLimit":8192,"supportedGenerationMethods":["generateContent","streamGenerateContent"]}]}`)
	}))
	defer endpoint.Close()

	server := startBridge(t, Config{Protocol: ProtocolGemini, BaseURL: endpoint.URL})
	response, err := http.Get(server.URL + "/models")
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	defer response.Body.Close()
	var list struct {
		Models []struct {
			Name             string `json:"name"`
			InputTokenLimit  int    `json:"inputTokenLimit"`
			OutputTokenLimit int    `json:"outputTokenLimit"`
		} `json:"models"`
	}
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Models) != 1 || list.Models[0].Name != "models/gemini-limited" ||
		list.Models[0].InputTokenLimit != 200000 || list.Models[0].OutputTokenLimit != 8192 {
		t.Fatalf("catalog = %+v", list.Models)
	}

	models, err := ListModels(Config{Protocol: ProtocolGemini, BaseURL: endpoint.URL})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gemini-limited" || models[0].ContextWindow != 200000 || models[0].MaxOutputTokens != 8192 {
		t.Fatalf("ListModels = %+v", models)
	}
}

func TestBridgeReadsOpenAICatalogTokenLimits(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[
		  {"id":"long","context_length":1000000,"top_provider":{"max_completion_tokens":32000}},
		  {"id":"short","context_window":64000,"max_output_tokens":2048}
		]}`)
	}))
	defer endpoint.Close()

	models, err := ListModels(Config{Protocol: ProtocolOpenAI, BaseURL: endpoint.URL})
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}
	if models[0].ID != "long" || models[0].ContextWindow != 1000000 || models[0].MaxOutputTokens != 32000 {
		t.Errorf("long = %+v", models[0])
	}
	if models[1].ID != "short" || models[1].ContextWindow != 64000 || models[1].MaxOutputTokens != 2048 {
		t.Errorf("short = %+v", models[1])
	}
}

func TestBridgeAppliesConfiguredMaxOutputTokens(t *testing.T) {
	for _, tc := range []struct {
		protocol Protocol
		reply    string
		field    string
	}{
		{ProtocolGemini, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}]}`, "generationConfig"},
		{ProtocolOpenAI, `{"id":"c1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`, "max_completion_tokens"},
		{ProtocolAnthropic, `{"id":"msg1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`, "max_tokens"},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			var forwarded map[string]any
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&forwarded)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer endpoint.Close()
			server := startBridge(t, Config{
				Protocol: tc.protocol,
				BaseURL:  endpoint.URL,
				Limits: map[string]ModelLimits{
					"m": {ContextWindow: 128000, MaxOutputTokens: 1024},
				},
			})
			body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":256}}`
			response, err := http.Post(server.URL+"/models/m:generateContent", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			raw, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, body = %s", response.StatusCode, raw)
			}
			switch tc.protocol {
			case ProtocolGemini:
				config, _ := forwarded["generationConfig"].(map[string]any)
				if config["maxOutputTokens"] != float64(1024) {
					t.Fatalf("generationConfig = %+v", config)
				}
			default:
				if forwarded[tc.field] != float64(1024) {
					t.Fatalf("%s = %v, body = %+v", tc.field, forwarded[tc.field], forwarded)
				}
			}
		})
	}
}

func TestBridgeLeavesUnconfiguredMaxOutputTokens(t *testing.T) {
	requests := make(chan map[string]any, 1)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		requests <- body
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}]}`)
	}))
	defer endpoint.Close()
	server := startBridge(t, Config{Protocol: ProtocolGemini, BaseURL: endpoint.URL})
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":256}}`
	response, err := http.Post(server.URL+"/models/m:generateContent", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	response.Body.Close()
	forwarded := <-requests
	config, _ := forwarded["generationConfig"].(map[string]any)
	if config["maxOutputTokens"] != float64(256) {
		t.Fatalf("agy's own maxOutputTokens changed: %+v", config)
	}
}
