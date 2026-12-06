// Package agybridge runs a local Gemini-compatible gateway for the Antigravity
// CLI (`agy`) in front of an endpoint that speaks another protocol.
//
// agy's gateway mode speaks exactly one wire format: GET <root>/v1beta/models
// lists the models and POST <root>/v1beta/models/<model>:streamGenerateContent
// streams a turn as Gemini SSE. An endpoint that only offers OpenAI Chat
// Completions or Anthropic Messages therefore cannot be used directly. This
// package listens on the loopback interface, accepts agy's Gemini calls and
// translates them with github.com/Token-360/llm-protocol-translator.
//
// Two behaviours are not plain translation:
//
//   - Streaming mode Always calls the endpoint without its stream flag and
//     replays the complete response as Gemini SSE frames, so an endpoint that
//     implements only the non-streaming call still drives agy's stream reader.
//     Mode Auto relays the endpoint's own stream, and falls back to replay when
//     the endpoint reports that it cannot stream.
//   - Tool policy Drop hides agy's tool declarations, so an endpoint whose tool
//     calling does not converge cannot trap the CLI in a call/tool-result loop.
//
// The bridge never executes tools, never keeps credentials beyond its own
// process and never listens beyond 127.0.0.1. It stops with the agy process it
// was started for.
package agybridge

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Protocol names the endpoint's wire format.
type Protocol string

const (
	// ProtocolGemini forwards Gemini requests and responses, with an optional
	// override for the selected model's thinking settings.
	ProtocolGemini    Protocol = "gemini"
	ProtocolOpenAI    Protocol = "openai"
	ProtocolAnthropic Protocol = "anthropic"
)

// StreamingMode says how a turn is requested from the endpoint.
type StreamingMode string

const (
	// StreamingAuto relays the endpoint's stream and replays a complete
	// response as frames when the endpoint does not stream.
	StreamingAuto StreamingMode = "auto"
	// StreamingAlways asks for a complete response and replays it as frames.
	StreamingAlways StreamingMode = "always"
)

// ToolPolicy says whether agy's tool declarations reach the endpoint.
type ToolPolicy string

const (
	ToolPassthrough ToolPolicy = "passthrough"
	ToolDrop        ToolPolicy = "drop"
)

// Config describes the endpoint the bridge talks to.
type Config struct {
	// Protocol is the endpoint's wire format. OpenAI and Anthropic are
	// translated; Gemini is forwarded as is, which is only worth a listener
	// when the settings panel serves a local model list.
	Protocol Protocol
	// Streaming is the streaming mode; empty means Auto.
	Streaming StreamingMode
	// Tools is the tool policy; empty means Passthrough.
	Tools ToolPolicy
	// BaseURL is the endpoint root, for example https://api.openai.com/v1.
	BaseURL string
	// APIKey is sent as Authorization: Bearer. Empty leaves the header out.
	APIKey string
	// Headers are extra request headers, one "Name: Value" per line.
	Headers string
	// Models is the list the settings panel edits. When it is not nil the
	// bridge serves exactly these ids and never calls the endpoint's catalog,
	// so a gateway that cannot list its models (or lists the wrong ones) still
	// gives the CLI a usable picker. Nil means read the endpoint's catalog.
	Models []string
	// HTTPClient sends the upstream requests. Nil uses a client with a
	// 10-minute timeout so a long turn still finishes.
	HTTPClient *http.Client
}

// Server is a running bridge. Close stops it.
type Server struct {
	gateway  *gateway
	server   *http.Server
	// URL is the Gemini gateway root agy has to be pointed at, for example
	// http://127.0.0.1:53421/v1beta.
	URL string
}

// Start listens on the loopback interface and serves agy's Gemini gateway
// calls from the configured endpoint. It binds an ephemeral port, so several
// agy processes can each have their own bridge.
func Start(config Config) (*Server, error) {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	b := &gateway{config: normalized}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("agybridge: listen: %w", err)
	}
	server := &Server{
		gateway: b,
		server:   &http.Server{Handler: b.routes(), ReadHeaderTimeout: requestTimeout},
		URL:      "http://" + listener.Addr().String() + "/v1beta",
	}
	go func() {
		// Serve returns when Close closes the listener; no other error is
		// actionable here.
		_ = server.server.Serve(listener)
	}()
	return server, nil
}

// Close stops the listener and drains the requests in flight.
func (s *Server) Close() error {
	if s == nil || s.server == nil {
		return nil
	}
	return s.server.Close()
}

func normalizeConfig(config Config) (Config, error) {
	switch config.Protocol {
	case ProtocolGemini, ProtocolOpenAI, ProtocolAnthropic:
	default:
		return Config{}, fmt.Errorf("agybridge: unsupported protocol %q", config.Protocol)
	}
	switch config.Streaming {
	case "":
		config.Streaming = StreamingAuto
	case StreamingAuto, StreamingAlways:
	default:
		return Config{}, fmt.Errorf("agybridge: unsupported streaming mode %q", config.Streaming)
	}
	switch config.Tools {
	case "":
		config.Tools = ToolPassthrough
	case ToolPassthrough, ToolDrop:
	default:
		return Config{}, fmt.Errorf("agybridge: unsupported tool policy %q", config.Tools)
	}
	base := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if base == "" {
		return Config{}, errors.New("agybridge: base URL is required")
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return Config{}, fmt.Errorf("agybridge: base URL must be an http(s) address: %q", base)
	}
	config.BaseURL = base
	config.APIKey = strings.TrimSpace(config.APIKey)
	config.Models = normalizeModels(config.Models)
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: requestTimeout}
	}
	if _, err := parseHeaders(config.Headers); err != nil {
		return Config{}, err
	}
	return config, nil
}

// normalizeModels trims the ids, drops blanks and duplicates and keeps the
// user's order, so the picker shows the list as it was edited.
func normalizeModels(models []string) []string {
	if models == nil {
		return nil
	}
	out := make([]string, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out
}
