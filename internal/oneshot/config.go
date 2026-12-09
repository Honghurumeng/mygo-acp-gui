package oneshot

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Protocol is a native, non-streaming API format, not an agent or model vendor.
type Protocol string

const (
	ProtocolOpenAI    Protocol = "openai"
	ProtocolAnthropic Protocol = "anthropic"
	ProtocolGemini    Protocol = "gemini"
)

// ProtocolOptions returns a fresh slice in the settings display order.
func ProtocolOptions() []Protocol {
	return []Protocol{ProtocolOpenAI, ProtocolAnthropic, ProtocolGemini}
}

var (
	ErrNotConfigured          = errors.New("one-off API URL and model are required")
	ErrModelListNotConfigured = errors.New("one-off API URL is required to fetch models")
	ErrInvalidURL             = errors.New("invalid one-off API URL")
	ErrInvalidAPIKey          = errors.New("one-off API key contains invalid characters")
	ErrInvalidModel           = errors.New("one-off model contains unsafe path or control characters")
	ErrUnsupportedProtocol    = errors.New("unsupported one-off API protocol")
)

// Config is comparable and can also be used directly as the persisted setting.
// BaseURL is an API root including its version, for example https://api.openai.com/v1.
// A blank APIKey is allowed for local or otherwise unauthenticated endpoints.
type Config struct {
	Protocol Protocol `json:"protocol,omitempty"`
	BaseURL  string   `json:"baseURL,omitempty"`
	APIKey   string   `json:"apiKey,omitempty"`
	Model    string   `json:"model,omitempty"`
}

// Normalize trims settings without defaulting or converting an unknown protocol.
// Only literal trailing path slashes are removed: query values, fragments and
// percent-encoded slashes are left intact. Invalid URLs are not repaired.
func (c Config) Normalize() Config {
	c.Protocol = Protocol(strings.ToLower(strings.TrimSpace(string(c.Protocol))))
	c.BaseURL = strings.TrimSpace(c.BaseURL)
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.Model = strings.TrimSpace(c.Model)

	if strings.ContainsFunc(c.BaseURL, unicode.IsSpace) || hasControl(c.BaseURL) {
		return c
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return c
	}
	escaped := u.EscapedPath()
	trimmed := strings.TrimRight(escaped, "/")
	if trimmed != escaped {
		u.Path, _ = url.PathUnescape(trimmed)
		u.RawPath = trimmed
		c.BaseURL = u.String()
	}
	return c
}

// EffectiveProtocol defaults only an empty protocol. Call Normalize first when
// working with untrimmed settings; an unknown configured protocol stays unknown.
func (c Config) EffectiveProtocol() Protocol {
	if c.Protocol == "" {
		return ProtocolOpenAI
	}
	return c.Protocol
}

// Validate reports safe, sentinel errors without including any configured URL,
// key or model. Controls are checked before trimming so a trailing newline in a
// credential or model is not silently accepted by RunResult.
func (c Config) Validate() error {
	raw := c
	c = c.Normalize()
	switch c.EffectiveProtocol() {
	case ProtocolOpenAI, ProtocolAnthropic, ProtocolGemini:
	default:
		return ErrUnsupportedProtocol
	}
	if c.BaseURL == "" || c.Model == "" {
		return ErrNotConfigured
	}
	u, err := raw.validatedEndpoint()
	if err != nil {
		return err
	}
	if !utf8.ValidString(raw.Model) || hasControl(raw.Model) || !safeModel(c.Model) {
		return ErrInvalidModel
	}
	// Complete Gemini endpoints are supported only when their model matches
	// the requested model (ignoring one leading "models/"). Never silently
	// send a request for a different model or append a second method route.
	if c.EffectiveProtocol() == ProtocolGemini && strings.HasSuffix(u.Path, ":generateContent") &&
		!strings.HasSuffix(u.Path, "/models/"+geminiModelPath(c.Model)+":generateContent") {
		return fmt.Errorf("%w: model does not match the complete Gemini endpoint", ErrInvalidModel)
	}
	return nil
}

// ValidateModelList checks only the endpoint and its credentials. A model is
// deliberately not required: fetching the list helps configure that field.
func (c Config) ValidateModelList() error {
	_, err := c.validatedEndpoint()
	return err
}

func (c Config) validatedEndpoint() (*url.URL, error) {
	raw := c
	c = c.Normalize()
	switch c.EffectiveProtocol() {
	case ProtocolOpenAI, ProtocolAnthropic, ProtocolGemini:
	default:
		return nil, ErrUnsupportedProtocol
	}
	if c.BaseURL == "" {
		return nil, ErrModelListNotConfigured
	}
	if !utf8.ValidString(raw.BaseURL) || hasControl(raw.BaseURL) {
		return nil, ErrInvalidURL
	}
	u, err := safeBaseURL(c.BaseURL)
	if err != nil {
		return nil, err
	}
	if !utf8.ValidString(raw.APIKey) || hasControl(raw.APIKey) {
		return nil, ErrInvalidAPIKey
	}
	return u, nil
}

func safeBaseURL(value string) (*url.URL, error) {
	if strings.ContainsFunc(value, unicode.IsSpace) || strings.Contains(value, "#") {
		return nil, ErrInvalidURL
	}
	u, err := url.Parse(value)
	if err != nil || u.Opaque != "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || hasControl(u.Path) {
		return nil, ErrInvalidURL
	}
	query, err := url.QueryUnescape(u.RawQuery)
	if err != nil || hasControl(query) {
		return nil, ErrInvalidURL
	}
	if strings.HasPrefix(u.Host, "[") {
		address, _, _ := strings.Cut(u.Hostname(), "%") // IPv6 zone identifiers are allowed.
		if net.ParseIP(address) == nil {
			return nil, ErrInvalidURL
		}
	} else if strings.Contains(u.Hostname(), ":") {
		return nil, ErrInvalidURL // IPv6 addresses must be bracketed.
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, ErrInvalidURL
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, ErrInvalidURL
	}
	return u, nil
}

func hasControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

// Models are freeform, including Unicode and vendor/model names. Inspect
// percent-encoded forms too, since proxies may decode a path more than once.
// Do not use path.Join: it would clean traversal and change the native route.
func safeModel(model string) bool {
	for {
		if !utf8.ValidString(model) || hasControl(model) || strings.Contains(model, "\\") {
			return false
		}
		for _, segment := range strings.Split(model, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return false
			}
		}
		decoded := decodeModelEscapes(model)
		if decoded == model {
			return true
		}
		model = decoded
	}
}

// Unlike URL parsing, model names can contain literal percent signs. Decode
// every well-formed escape while leaving other percent signs literal, so an
// invalid escape elsewhere cannot conceal an encoded traversal segment.
func decodeModelEscapes(value string) string {
	if !strings.Contains(value, "%") {
		return value
	}
	var out strings.Builder
	out.Grow(len(value))
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && i+2 < len(value) {
			hi, lo := hexDigit(value[i+1]), hexDigit(value[i+2])
			if hi >= 0 && lo >= 0 {
				out.WriteByte(byte(hi<<4 | lo))
				i += 2
				continue
			}
		}
		out.WriteByte(value[i])
	}
	return out.String()
}

func hexDigit(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10
	default:
		return -1
	}
}

func geminiModelPath(model string) string {
	return strings.TrimPrefix(model, "models/")
}
