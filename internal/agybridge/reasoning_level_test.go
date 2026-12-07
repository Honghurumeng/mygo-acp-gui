package agybridge

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConfiguredReasoningOverridesEveryAGYControl(t *testing.T) {
	for _, tc := range []struct {
		protocol Protocol
		effort   string
		reply    string
	}{
		{ProtocolGemini, "high", `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}]}`},
		{ProtocolOpenAI, "vendor-effort_2", `{"id":"c1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`},
		{ProtocolAnthropic, "ultra", `{"id":"msg1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			requests := make(chan map[string]any, 1)
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				requests <- body
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer endpoint.Close()
			server := startBridge(t, Config{
				Protocol: tc.protocol, BaseURL: endpoint.URL,
				Reasoning: map[string]string{"m": tc.effort},
			})
			client := &http.Client{Timeout: 5 * time.Second}
			for _, control := range []string{
				`{"maxOutputTokens":256}`,
				`{"maxOutputTokens":256,"thinkingConfig":{"thinkingBudget":0,"includeThoughts":false}}`,
				`{"maxOutputTokens":256,"thinkingConfig":{"thinkingLevel":"LOW"}}`,
				`{"maxOutputTokens":256,"thinkingConfig":{"thinkingBudget":8192,"includeThoughts":true}}`,
				`{"maxOutputTokens":256,"thinkingConfig":{"thinkingLevel":"AGY_FUTURE_LEVEL","thinkingBudget":0}}`,
			} {
				body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":` + control + `}`
				response, err := client.Post(server.URL+"/models/m:generateContent", "application/json", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || response.StatusCode != http.StatusOK {
					t.Fatalf("AGY control %s: status %d, body %s, error %v", control, response.StatusCode, raw, err)
				}
				var forwarded map[string]any
				select {
				case forwarded = <-requests:
				default:
					t.Fatalf("AGY control %s never reached the endpoint", control)
				}
				switch tc.protocol {
				case ProtocolGemini:
					assertGeminiEffort(t, forwarded, "HIGH")
					config, _ := forwarded["generationConfig"].(map[string]any)
					thinking, _ := config["thinkingConfig"].(map[string]any)
					if _, ok := thinking["thinkingBudget"]; ok {
						t.Fatalf("conflicting budget survived: %+v", thinking)
					}
				case ProtocolOpenAI:
					if forwarded["reasoning_effort"] != tc.effort {
						t.Fatalf("reasoning_effort = %v", forwarded["reasoning_effort"])
					}
				case ProtocolAnthropic:
					output, _ := forwarded["output_config"].(map[string]any)
					thinking, _ := forwarded["thinking"].(map[string]any)
					if output["effort"] != tc.effort || thinking["type"] != "adaptive" {
						t.Fatalf("thinking = %+v, output_config = %+v", thinking, output)
					}
					if _, ok := thinking["budget_tokens"]; ok {
						t.Fatalf("conflicting budget survived: %+v", thinking)
					}
				}
			}
		})
	}
}
