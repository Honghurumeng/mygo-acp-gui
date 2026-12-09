package oneshot

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestProtocolOptions(t *testing.T) {
	want := []Protocol{ProtocolOpenAI, ProtocolAnthropic, ProtocolGemini}
	if got := ProtocolOptions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("protocols = %v, want %v", got, want)
	}
	options := ProtocolOptions()
	options[0] = "changed"
	if !reflect.DeepEqual(ProtocolOptions(), want) {
		t.Fatal("ProtocolOptions returned a shared mutable slice")
	}
}

func TestConfigComparableAndJSON(t *testing.T) {
	config := Config{Protocol: ProtocolAnthropic, BaseURL: "https://example.test/v1", APIKey: "local-only", Model: "vendor/model"}
	// This also makes comparability a compile-time assertion.
	cache := map[Config]bool{config: true}
	if !cache[config] || config != config {
		t.Fatal("Config is not usable as a value/key")
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"protocol":"anthropic","baseURL":"https://example.test/v1","apiKey":"local-only","model":"vendor/model"}`
	if string(encoded) != want {
		t.Fatalf("JSON = %s, want %s", encoded, want)
	}
	var decoded Config
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded != config {
		t.Fatalf("JSON round trip = %+v, %v", decoded, err)
	}
	encoded, err = json.Marshal(Config{})
	if err != nil || string(encoded) != "{}" {
		t.Fatalf("empty Config JSON = %s, %v", encoded, err)
	}
}

func TestConfigNormalize(t *testing.T) {
	original := Config{
		Protocol: "  AnThRoPiC ", BaseURL: " https://example.test/v1///?route=/one/&tag=a&tag=b ",
		APIKey: " local-only ", Model: " vendor/模型 ",
	}
	want := Config{
		Protocol: ProtocolAnthropic, BaseURL: "https://example.test/v1?route=/one/&tag=a&tag=b",
		APIKey: "local-only", Model: "vendor/模型",
	}
	if got := original.Normalize(); got != want {
		t.Fatalf("Normalize = %+v, want %+v", got, want)
	}
	if original.Protocol != "  AnThRoPiC " {
		t.Fatal("Normalize modified the original value")
	}
	cases := []struct {
		name, input, want string
	}{
		{"root", " https://example.test/// ", "https://example.test"},
		{"query slash", "http://localhost/?next=/", "http://localhost?next=/"},
		{"query and empty value", "https://example.test/v1/?tag=&next=%2F&next=/", "https://example.test/v1?tag=&next=%2F&next=/"},
		{"escaped slash", "https://example.test/v1%2F/?q=/", "https://example.test/v1%2F?q=/"},
		{"fragment is not stripped", "https://example.test/v1/#anchor/", "https://example.test/v1#anchor/"},
		{"incomplete scheme", " https:// ", "https://"},
		{"invalid escape", " https://example.test/%zz/ ", "https://example.test/%zz/"},
		{"invalid whitespace not repaired", "https://example.test/has space/", "https://example.test/has space/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (Config{BaseURL: tc.input}).Normalize()
			if got.BaseURL != tc.want {
				t.Errorf("URL = %q, want %q", got.BaseURL, tc.want)
			}
			if got.Normalize() != got {
				t.Fatal("Normalize is not idempotent")
			}
		})
	}
	unknown := (Config{Protocol: "  FUTURE-API  "}).Normalize()
	if unknown.Protocol != "future-api" || unknown.EffectiveProtocol() != "future-api" {
		t.Fatalf("unknown protocol was converted: %q", unknown.Protocol)
	}
	if (Config{}).Normalize().Protocol != "" || (Config{}).EffectiveProtocol() != ProtocolOpenAI {
		t.Fatal("empty protocol should stay unset, with an OpenAI effective default")
	}
	configured := Config{Protocol: " Custom "}
	if configured.EffectiveProtocol() != configured.Protocol {
		t.Fatal("EffectiveProtocol should not reinterpret a configured protocol")
	}
}

func TestConfigValidateAcceptsNativeFreeformSettings(t *testing.T) {
	cases := []Config{
		{BaseURL: " http://localhost:11434/v1/ ", Model: " vendor/model ", APIKey: "   "},
		{Protocol: " OPENAI ", BaseURL: "https://example.test/v1?tag=a&tag=b&empty=&path=%2F", Model: "model-name"},
		{Protocol: ProtocolAnthropic, BaseURL: "https://example.test/proxy/api%20root/v1", Model: "vendor/模型 2027", APIKey: " padded-key "},
		{Protocol: ProtocolGemini, BaseURL: "http://[::1]:8080/v1beta", Model: "models/vendor/model"},
		{Protocol: ProtocolGemini, BaseURL: "http://[fe80::1%25en0]:8080/v1beta", Model: "vendor/model"},
		{Protocol: ProtocolGemini, BaseURL: "https://example.test/v1beta", Model: "vendor/" + strings.Repeat("long-model-", 1024)},
		{Protocol: ProtocolGemini, BaseURL: "https://example.test/v1beta", Model: "vendor/model ?#%literal"},
		{Protocol: ProtocolGemini, BaseURL: "https://example.test/v1beta/models/vendor/model:generateContent?hint=/", Model: "models/vendor/model"},
	}
	for i, config := range cases {
		if err := config.Validate(); err != nil {
			t.Errorf("case %d rejected: %v", i, err)
		}
	}
}

func TestConfigValidateRequiredAndProtocol(t *testing.T) {
	cases := []struct {
		name   string
		config Config
		want   error
	}{
		{"empty", Config{}, ErrNotConfigured},
		{"missing URL", Config{Model: "model"}, ErrNotConfigured},
		{"missing model", Config{BaseURL: "https://example.test/v1"}, ErrNotConfigured},
		{"blank URL", Config{BaseURL: "  ", Model: "model"}, ErrNotConfigured},
		{"blank model", Config{BaseURL: "https://example.test/v1", Model: "  "}, ErrNotConfigured},
		{"unknown", Config{Protocol: " responses ", BaseURL: "https://example.test/v1", Model: "model"}, ErrUnsupportedProtocol},
		{"unknown remains unsupported when unset", Config{Protocol: "future"}, ErrUnsupportedProtocol},
		{"complete Gemini model mismatch", Config{Protocol: ProtocolGemini, BaseURL: "https://example.test/v1beta/models/other:generateContent", Model: "model"}, ErrInvalidModel},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.config.Validate(); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConfigValidateRejectsUnsafeURLs(t *testing.T) {
	urls := []string{
		"/relative/v1", "example.test/v1", "ftp://example.test/v1", "https://", "http:example.test/v1",
		"http:///v1", "https://user:password@example.test/v1", "https://user@example.test/v1",
		"https://example.test/v1#anchor", "https://example.test/v1#", "https://exa mple.test/v1",
		"https://example.test/has space/", "https://example.test/has\u00a0space/",
		"https://example.test/v1\n", "\thttps://example.test/v1", "https://example.test/\x00",
		"https://example.test/\u2028", "https://example.test/%zz", "https://example.test/v1?bad=%zz",
		"https://example.test/%0a", "https://example.test/v1?bad=%0d%0a",
		"https://example.test:bad/v1", "https://example.test:0/v1", "https://example.test:65536/v1",
		"https://example.test:/v1", "http://[]/v1", "http://[not-an-ip]/v1", "http://::1/v1",
		"https://example.test/" + string([]byte{0xff}),
	}
	for _, baseURL := range urls {
		if err := (Config{BaseURL: baseURL, Model: "model"}).Validate(); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("URL %q: error = %v, want ErrInvalidURL", baseURL, err)
		}
	}
}

func TestConfigValidateRejectsUnsafeKeysAndModels(t *testing.T) {
	valid := Config{BaseURL: "https://example.test/v1", Model: "vendor/model"}
	for _, key := range []string{"bad\nkey", "bad\rkey", "\tkey", "key\n", "bad\x00key", "bad\x7fkey", "key\u0085", "bad\u2028key", string([]byte{0xff})} {
		config := valid
		config.APIKey = key
		if err := config.Validate(); !errors.Is(err, ErrInvalidAPIKey) {
			t.Errorf("key %q: error = %v, want ErrInvalidAPIKey", key, err)
		}
	}
	models := []string{
		"bad\nmodel", "model\r", "\tmodel", "model\x00", "bad\x7fmodel", "model\u2029", string([]byte{0xff}),
		".", "..", "../model", "vendor/../model", "vendor/./model", "/model", "vendor/", "vendor//model",
		"models/", "vendor\\model", "vendor/%2e%2e/model", "%2E%2E/model", "vendor/%252e%252e/model",
		"vendor%2f..%2fmodel", "vendor/%5c../model", "vendor/%00model", "%literal/%2e%2e/model",
	}
	for _, model := range models {
		config := valid
		config.Model = model
		if err := config.Validate(); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("model %q: error = %v, want ErrInvalidModel", model, err)
		}
	}
}

func TestConfigValidationErrorsDoNotExposeSecrets(t *testing.T) {
	const key = "not-a-real-key-private"
	cases := []Config{
		{BaseURL: "https://private-user:private-password@example.test/v1", Model: "model", APIKey: key},
		{BaseURL: "https://example.test/v1?key=" + key + "#bad", Model: "model", APIKey: key},
		{BaseURL: "https://example.test/v1", Model: "model", APIKey: key + "\n"},
		{BaseURL: "https://example.test/v1", Model: key + "/../model", APIKey: key},
		{Protocol: Protocol(key), BaseURL: "https://example.test/v1", Model: "model", APIKey: key},
	}
	for _, config := range cases {
		err := config.Validate()
		if err == nil {
			t.Fatal("unsafe config succeeded")
		}
		for _, secret := range []string{key, "private-user", "private-password", config.BaseURL} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("validation diagnostic exposes a configured secret: %v", err)
			}
		}
	}
}

func TestRequestKind(t *testing.T) {
	cases := []struct{ job, want string }{
		{"", JobOther}, {"  ", JobOther}, {" thought_summary ", JobThoughtSummary}, {" custom-task ", "custom-task"},
	}
	for _, tc := range cases {
		if got := (Request{Job: tc.job}).Kind(); got != tc.want {
			t.Errorf("Kind(%q) = %q, want %q", tc.job, got, tc.want)
		}
	}
}
