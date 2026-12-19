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
// process and never listens beyond 127.0.0.1. The caller closes it on shutdown.
package agybridge

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/netproxy"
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

// ModelLimits are the token limits a model list entry declares to agy. Zero
// leaves that limit unset so agy keeps its own default. ContextWindow is served
// as inputTokenLimit in the gateway catalog (agy uses it for the usage ring and
// compaction); MaxOutputTokens is served as outputTokenLimit and is also forced
// into generationConfig.maxOutputTokens on every turn for the model.
type ModelLimits struct {
	ContextWindow   int
	MaxOutputTokens int
}

// ModelInfo is one model the settings panel can fetch from an endpoint or the
// gateway can serve to agy. Limits are zero when the source does not report
// them.
type ModelInfo struct {
	ID              string
	ContextWindow   int
	MaxOutputTokens int
}

// Config describes the endpoint the bridge talks to.
type Config struct {
	// Protocol is the endpoint's wire format. OpenAI and Anthropic are
	// translated; Gemini is forwarded with any configured reasoning override.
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
	// Reasoning is the effort the bridge forces on each model's turns, keyed by
	// model id. A model that is not here keeps agy's own thinking controls: the
	// bridge only overrides what the settings panel configured, because agy
	// never transmits the selected thought_level in gateway mode.
	Reasoning map[string]string
	// Limits holds per-model context window and max output tokens. The context
	// window travels through the gateway's model list (agy reads
	// inputTokenLimit); the max output is both advertised there and enforced
	// on every request so an open session picks up a new value immediately.
	Limits map[string]ModelLimits
	// HTTPClient sends the upstream requests. Nil uses a client with a
	// 10-minute timeout so a long turn still finishes.
	HTTPClient *http.Client
	// KeepAliveInterval controls how long a turn waits before committing HTTP
	// 200 and flushing keep-alive bytes (SSE comments for :streamGenerateContent,
	// leading JSON whitespace for :generateContent). Zero uses defaultKeepAlive
	// (15s, below agy's 60s ResponseHeaderTimeout).
	KeepAliveInterval time.Duration
}

// Server is a running bridge. Close stops it.
type Server struct {
	handler atomic.Value // http.Handler; each request retains its configuration.
	server  *http.Server
	// URL is the Gemini gateway root agy has to be pointed at, for example
	// http://127.0.0.1:53421/v1beta.
	URL string
}

// Start listens on the loopback interface and serves agy's Gemini gateway
// calls from the configured endpoint. It binds an ephemeral port, so several
// agy processes can each have their own bridge.
func Start(config Config) (*Server, error) {
	server := &Server{}
	if err := server.Update(config); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("agybridge: listen: %w", err)
	}
	server.URL = "http://" + listener.Addr().String() + "/v1beta"
	server.server = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			server.handler.Load().(http.Handler).ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: requestTimeout,
	}
	go func() {
		// Serve returns when Close closes the listener; no other error is
		// actionable here.
		_ = server.server.Serve(listener)
	}()
	return server, nil
}

// Update atomically replaces the configuration for subsequent requests without
// changing the listener or interrupting requests already in flight. Invalid
// configurations leave the previous one active.
func (s *Server) Update(config Config) error {
	normalized, err := normalizeConfig(config)
	if err != nil {
		return err
	}
	b := &gateway{config: normalized}
	s.handler.Store(b.routes())
	return nil
}

// Close stops the listener and closes requests in flight.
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
	config.Reasoning = normalizeReasoning(config.Reasoning)
	config.Limits = normalizeLimits(config.Limits)
	if config.HTTPClient == nil {
		// Follow the system proxy (PAC or manual settings on macOS, including
		// Clash and similar local proxies) like the app's web view does;
		// proxy environment variables and loopback bypass still apply.
		config.HTTPClient = &http.Client{
			Timeout:   requestTimeout,
			Transport: netproxy.Transport(),
		}
	}
	if config.KeepAliveInterval <= 0 {
		config.KeepAliveInterval = defaultKeepAlive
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

// normalizeLimits trims model ids, clears negative limits and drops entries
// with no limit at all. A model outside a curated list keeps its entry: the
// list can be nil (the endpoint's catalog), while the settings panel may still
// name limits for that model.
func normalizeLimits(limits map[string]ModelLimits) map[string]ModelLimits {
	if len(limits) == 0 {
		return nil
	}
	out := make(map[string]ModelLimits, len(limits))
	for model, value := range limits {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if value.ContextWindow < 0 {
			value.ContextWindow = 0
		}
		if value.MaxOutputTokens < 0 {
			value.MaxOutputTokens = 0
		}
		if value.ContextWindow == 0 && value.MaxOutputTokens == 0 {
			continue
		}
		out[model] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeReasoning trims the forced efforts and drops the entries that carry
// no value. A model outside a curated list keeps its entry: that list can be
// nil, which means the endpoint's own catalog, and the model may still be one
// the settings panel names.
func normalizeReasoning(reasoning map[string]string) map[string]string {
	if len(reasoning) == 0 {
		return nil
	}
	out := make(map[string]string, len(reasoning))
	for model, effort := range reasoning {
		model = strings.TrimSpace(model)
		effort = strings.TrimSpace(effort)
		if model == "" || effort == "" {
			continue
		}
		out[model] = effort
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
