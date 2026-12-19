package agyprovider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeAndVariables(t *testing.T) {
	config := Config{
		Enabled: true,
		APIKey:  "  key-123  ",
		BaseURL: " https://api.example.com/v1beta/ ",
		Headers: " # note\r\n" +
			"x-api-key: abc\r\n" +
			"X-Other:  def  \r\n",
		ExtraEnv: "# note\r\n" +
			"HTTP_PROXY=\"http://127.0.0.1:7890\"\r\n" +
			"export AGY_LLM_GATEWAY_URL=ignored\r\n" +
			"\r\n" +
			"TOKEN='a b'\r\n",
	}.Normalize()
	if config.APIKey != "key-123" || config.BaseURL != "https://api.example.com/v1beta" {
		t.Fatalf("normalize = %+v", config)
	}
	if strings.Contains(config.Headers, "\r") || strings.HasPrefix(config.Headers, " ") {
		t.Errorf("headers were not normalized: %q", config.Headers)
	}
	variables, err := config.Variables()
	if err != nil {
		t.Fatalf("Variables: %v", err)
	}
	if len(variables) != 6 {
		t.Fatalf("variables = %+v", variables)
	}
	if variables[0] != (Variable{Name: GatewayAuthEnv, Value: "1"}) {
		t.Errorf("gateway switch = %+v", variables[0])
	}
	if variables[1] != (Variable{Name: GatewayURLEnv, Value: "https://api.example.com/v1beta"}) {
		t.Errorf("gateway URL = %+v", variables[1])
	}
	if variables[2] != (Variable{Name: GatewayAPIKeyEnv, Value: "key-123"}) {
		t.Errorf("gateway key = %+v", variables[2])
	}
	if variables[3].Name != GatewayHeadersEnv {
		t.Fatalf("headers variable = %+v", variables[3])
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(variables[3].Value), &headers); err != nil {
		t.Fatalf("headers are not JSON: %v (%q)", err, variables[3].Value)
	}
	if headers["x-api-key"] != "abc" || headers["X-Other"] != "def" {
		t.Errorf("headers = %+v", headers)
	}
	if variables[4] != (Variable{Name: "HTTP_PROXY", Value: "http://127.0.0.1:7890"}) {
		t.Errorf("extra proxy = %+v", variables[4])
	}
	if variables[5] != (Variable{Name: "TOKEN", Value: "a b"}) {
		t.Errorf("extra token = %+v", variables[5])
	}

	// A disabled provider never exports anything, even with values saved.
	config.Enabled = false
	if variables, err := config.Variables(); err != nil || len(variables) != 0 {
		t.Errorf("disabled variables = %+v, %v", variables, err)
	}
}

func TestValidate(t *testing.T) {
	if err := (Config{}).Validate(); err != nil {
		t.Errorf("zero config: %v", err)
	}
	if err := (Config{Enabled: true, APIKey: "key"}).Validate(); err == nil {
		t.Error("enabled without a base URL was accepted")
	}
	if err := (Config{Enabled: true, BaseURL: "https://example.com/v1beta"}).Validate(); err != nil {
		t.Errorf("base URL only: %v", err)
	}
	if err := (Config{Enabled: true, BaseURL: "ftp://example.com"}).Validate(); err == nil {
		t.Error("non-http base URL was accepted")
	}
	if err := (Config{Enabled: true, BaseURL: "api.example.com"}).Validate(); err == nil {
		t.Error("base URL without a scheme was accepted")
	}
	if err := (Config{Enabled: true, BaseURL: "https://example.com", APIKey: "a\nb"}).Validate(); err == nil {
		t.Error("API key with a line break was accepted")
	}
	if err := (Config{Enabled: true, BaseURL: "https://example.com", Headers: "NO COLON"}).Validate(); err == nil {
		t.Error("header without a colon was accepted")
	}
	if err := (Config{Enabled: true, BaseURL: "https://example.com", Headers: "Bad Header: x"}).Validate(); err == nil {
		t.Error("invalid header name was accepted")
	}
	for _, extra := range []string{"NO EQUALS", "1BAD=x", "GOOD=1\n2BAD=2"} {
		if err := (Config{Enabled: true, BaseURL: "https://example.com", ExtraEnv: extra}).Validate(); err == nil {
			t.Errorf("extra env %q was accepted", extra)
		}
	}
	if err := (Config{Enabled: true, BaseURL: "https://example.com", ExtraEnv: "HTTPS_PROXY=http://proxy:8080"}).Validate(); err != nil {
		t.Errorf("extra env: %v", err)
	}
	// A disabled provider keeps the saved text even when it no longer parses:
	// it is not applied, so loading must not warn.
	if err := (Config{ExtraEnv: "BROKEN LINE", Headers: "BROKEN"}).Validate(); err != nil {
		t.Errorf("disabled broken config: %v", err)
	}
}

func TestEnvFileAndSave(t *testing.T) {
	config := Config{
		Enabled: true,
		APIKey:  "key-123",
		BaseURL: "https://api.example.com/v1beta",
		Headers: "x-api-key: abc",
		ExtraEnv: "# comment\n" +
			"HTTP_PROXY=http://127.0.0.1:7890\n" +
			"QUOTED=a b\n",
	}.Normalize()
	data, err := config.EnvFile()
	if err != nil {
		t.Fatalf("EnvFile: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		GatewayAuthEnv + "=1\n",
		GatewayURLEnv + "=https://api.example.com/v1beta\n",
		GatewayAPIKeyEnv + "=key-123\n",
		GatewayHeadersEnv + "=",
		"HTTP_PROXY=http://127.0.0.1:7890\n",
		"QUOTED=\"a b\"\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("env file %q does not contain %q", text, want)
		}
	}
	if strings.Contains(text, "# comment") {
		t.Errorf("extra comment leaked into the generated file: %q", text)
	}

	path := filepath.Join(t.TempDir(), EnvFileName)
	if err := config.SaveEnvFile(path); err != nil {
		t.Fatalf("SaveEnvFile: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode = %o, want 600", got)
		}
	}

	// Disabling the provider removes the file, so stale credentials do not
	// outlive the setting.
	disabled := Config{APIKey: "key-123"}.Normalize()
	if err := disabled.SaveEnvFile(path); err != nil {
		t.Fatalf("SaveEnvFile(disabled): %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file survived disabling the provider: %v", err)
	}
}

func TestProtocolDefaults(t *testing.T) {
	// A saved provider from before the protocol field existed stays Gemini: an
	// empty value must never turn into a bridge or a different endpoint.
	config := Config{Enabled: true, BaseURL: "https://api.example.com/v1beta"}.Normalize()
	if config.EffectiveProtocol() != ProtocolGemini {
		t.Errorf("protocol = %q", config.EffectiveProtocol())
	}
	if config.NeedsBridge() {
		t.Errorf("a Gemini provider needs no bridge")
	}
	if config.EffectiveStreaming() != StreamingAuto {
		t.Errorf("streaming = %q", config.EffectiveStreaming())
	}
	if config.EffectiveTools() != ToolPassthrough {
		t.Errorf("tools = %q", config.EffectiveTools())
	}
	if err := config.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestProtocolBridgeAndOptions(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolOpenAI, ProtocolAnthropic} {
		config := Config{Enabled: true, Protocol: protocol, BaseURL: "https://api.example.com/v1"}.Normalize()
		if config.Protocol != protocol {
			t.Errorf("protocol = %q", config.Protocol)
		}
		if !config.NeedsBridge() {
			t.Errorf("%s should need the local bridge", protocol)
		}
	}
	// Unknown values are cleared, so the Effective* accessors fall back while
	// settings.json stays free of a made-up value.
	config := Config{Enabled: true, Protocol: "grpc", Streaming: "later", Tools: "maybe"}.Normalize()
	if config.Protocol != "" || config.Streaming != "" || config.Tools != "" {
		t.Errorf("unknown values were kept: %+v", config)
	}
	if config.EffectiveProtocol() != ProtocolGemini || config.EffectiveStreaming() != StreamingAuto || config.EffectiveTools() != ToolPassthrough {
		t.Errorf("unknown values did not fall back: %+v", config)
	}
	// A disabled provider never needs a bridge, even with a bridged protocol.
	if (Config{Protocol: ProtocolOpenAI}).NeedsBridge() {
		t.Error("a disabled provider asked for a bridge")
	}
	drop := Config{Enabled: true, Protocol: ProtocolOpenAI, Streaming: StreamingAlways, Tools: ToolDrop}.Normalize()
	if drop.EffectiveStreaming() != StreamingAlways || drop.EffectiveTools() != ToolDrop {
		t.Errorf("explicit options = %+v", drop)
	}
}

func TestModelEntryReasoningIsFreeText(t *testing.T) {
	// The value is whatever the user typed, kept verbatim: no level list, no
	// mapping. Trimming is the only normalization.
	entry := ModelEntry{ID: "m"}.WithReasoning("  HIGH  ")
	if entry.Reasoning != "HIGH" {
		t.Fatalf("entry = %+v", entry)
	}
	if got, ok := ReasoningFor([]ModelEntry{entry}, "m"); !ok || got != "HIGH" {
		t.Fatalf("ReasoningFor = %q, %v", got, ok)
	}
	// An endpoint-specific spelling survives a save and reload untouched.
	normalized := NormalizeModelEntries([]ModelEntry{entry})
	if got, ok := ReasoningFor(normalized, "m"); !ok || got != "HIGH" {
		t.Fatalf("after normalization = %q, %v", got, ok)
	}
	// Clearing disarms the override so the endpoint decides again.
	if cleared := entry.WithReasoning("   "); cleared.Reasoning != "" {
		t.Fatalf("cleared entry = %+v", cleared)
	}
	if _, ok := ReasoningFor([]ModelEntry{{ID: "m"}}, "m"); ok {
		t.Error("a model without a value reported a forced effort")
	}
}

func TestNormalizeModelEntriesAdoptsLegacyMappings(t *testing.T) {
	// A mapping written by the level picker becomes the single forced value;
	// the retrieval order is the display order of the levels.
	entries := NormalizeModelEntries([]ModelEntry{
		{ID: "a", ReasoningMapping: map[string]string{"high": "high", "low": "low"}},
		{ID: "b", Levels: []string{"xhigh"}},
		{ID: " c ", Reasoning: "max"},
		{ID: "c"},
		{ID: "d", ReasoningMapping: map[string]string{"bogus": "x"}},
		{ID: "e", Reasoning: "ultra", ReasoningMapping: map[string]string{"low": "low"}},
	})
	if len(entries) != 5 {
		t.Fatalf("entries = %+v", entries)
	}
	for i, want := range []struct {
		id        string
		reasoning string
	}{
		{"a", "low"},
		{"b", "xhigh"},
		{"c", "max"},
		{"d", ""},
		{"e", "ultra"},
	} {
		if entries[i].ID != want.id || entries[i].Reasoning != want.reasoning {
			t.Errorf("entry %d = %+v, want %s/%q", i, entries[i], want.id, want.reasoning)
		}
	}
	if entries[3].Reasoning != "" {
		t.Error("an unmapped entry came out with a value")
	}
	if entries[0].ReasoningMapping != nil || entries[0].Levels != nil {
		t.Errorf("legacy fields survived normalization: %+v", entries[0])
	}
}

func TestForcedCount(t *testing.T) {
	entries := []ModelEntry{
		{ID: "a", Reasoning: "high"},
		{ID: "b"},
		{ID: "c", Reasoning: "max"},
	}
	if got := ForcedCount(entries); got != 2 {
		t.Fatalf("ForcedCount = %d, want 2", got)
	}
}

func TestValidReasoningValueFollowsTheProtocol(t *testing.T) {
	// Model-specific names are supplied by the user, not a fixed list.
	for _, protocol := range []Protocol{ProtocolGemini, ProtocolOpenAI, ProtocolAnthropic} {
		for _, level := range []string{"low", "medium", "high", "xhigh", "ultra", "vendor-effort_2"} {
			if !ValidReasoningValue(protocol, level) {
				t.Errorf("%s rejects user effort %q", protocol, level)
			}
		}
	}
	// Each protocol also takes the spellings only it understands, so a value
	// that works on one endpoint does not become an error on save.
	for _, value := range []string{"off", "max", "HIGH", "MINIMAL", "2048", "-1"} {
		if !ValidReasoningValue(ProtocolGemini, value) {
			t.Errorf("Gemini rejected %q", value)
		}
	}
	if !ValidReasoningValue(ProtocolAnthropic, "max") || !ValidReasoningValue(ProtocolAnthropic, "off") {
		t.Error("Anthropic rejected a documented value")
	}
	if ValidReasoningValue(ProtocolGemini, "-2") {
		t.Error("Gemini accepted a budget below -1")
	}
	// A value that would break the request is rejected everywhere.
	for _, protocol := range []Protocol{ProtocolGemini, ProtocolOpenAI, ProtocolAnthropic} {
		if ValidReasoningValue(protocol, "  ") || ValidReasoningValue(protocol, "a b") {
			t.Errorf("%s accepted a blank or spaced value", protocol)
		}
	}
}

func TestModelEntryTokenLimits(t *testing.T) {
	entries := NormalizeModelEntries([]ModelEntry{
		{ID: " m ", ContextWindow: 128000, MaxOutputTokens: 4096},
		{ID: "negative", ContextWindow: -10, MaxOutputTokens: -20},
		{ID: "m", ContextWindow: 1},
	})
	if len(entries) != 2 || entries[0].ID != "m" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].ContextWindow != 128000 || entries[0].MaxOutputTokens != 4096 {
		t.Errorf("limits were lost: %+v", entries[0])
	}
	if entries[1].ContextWindow != 0 || entries[1].MaxOutputTokens != 0 {
		t.Errorf("negative limits were kept: %+v", entries[1])
	}
	if context, max := LimitsFor(entries, "m"); context != 128000 || max != 4096 {
		t.Errorf("LimitsFor = %d, %d", context, max)
	}
	if context, max := LimitsFor(entries, "missing"); context != 0 || max != 0 {
		t.Errorf("missing model limits = %d, %d", context, max)
	}
	// Empty limits stay out of settings.json; configured ones round trip.
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"contextWindow":0`) || strings.Contains(string(data), `"maxOutputTokens":0`) {
		t.Errorf("zero limits were written: %s", data)
	}
	var decoded []ModelEntry
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded[0].ContextWindow != 128000 || decoded[0].MaxOutputTokens != 4096 {
		t.Errorf("round trip = %+v", decoded[0])
	}
}
