// Package oneshot runs bounded, non-streaming one-off prompts directly against
// OpenAI Chat Completions, Anthropic Messages or Gemini generateContent APIs.
// It also fetches the configured endpoint's native model list on request.
// No agents, subprocesses, tools, retries or protocol conversions are involved.
package oneshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultTimeout = 60 * time.Second

const (
	JobOther          = "oneoff"
	JobThoughtSummary = "thought_summary"
	JobAPITest        = "api_test"
)

const (
	maxResponseBytes   = 8 << 20
	maxErrorDiagnostic = 1024
	anthropicMaxTokens = 4096
)

// Request is a single native API call. Prompts are preserved verbatim; only
// an empty/whitespace-only Prompt is rejected. Nonpositive Timeout uses the
// default, and a parent context can always impose an earlier deadline.
type Request struct {
	Config
	SystemPrompt string
	Prompt       string
	Timeout      time.Duration
	Job          string
}

func (r Request) Kind() string {
	if job := strings.TrimSpace(r.Job); job != "" {
		return job
	}
	return JobOther
}

// Tokens uses disjoint billable input/output/cache counters. Thought is a
// detail already included in Output, not another term to add to Total.
type Tokens struct {
	Total       int
	Input       int
	Output      int
	Thought     int
	CachedRead  int
	CachedWrite int
}

// Result is bookable only on success. Provider is the canonical protocol name;
// Model is the response model when supplied, otherwise the requested model.
// DurationMs is elapsed wall-clock time, never a provider-reported duration.
type Result struct {
	Text       string
	Provider   string
	Model      string
	DurationMs int64
	Tokens     Tokens
}

func Run(ctx context.Context, req Request) (string, error) {
	result, err := RunResult(ctx, req)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// RunResult returns a zero Result on every failure so unsuccessful calls cannot
// be booked. The request context bounds both HTTP and all response-body reads.
func RunResult(ctx context.Context, req Request) (Result, error) {
	started := time.Now()
	if err := req.Config.Validate(); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return Result{}, errors.New("one-off prompt is empty")
	}
	req.Config = req.Config.Normalize()
	protocol := req.EffectiveProtocol()
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := contextError(ctx, protocol, 0); err != nil {
		return Result{}, err
	}

	endpoint, err := endpointURL(req.Config)
	if err != nil {
		return Result{}, err
	}
	payload, err := json.Marshal(nativePayload(req))
	if err != nil {
		return Result{}, fmt.Errorf("one-off %s request could not be encoded", protocol)
	}
	body, status, err := requestJSON(ctx, req.Config, http.MethodPost, endpoint, payload, maxResponseBytes)
	if err != nil {
		return Result{}, err
	}
	result, err := decodeNativeResponse(protocol, body)
	if err != nil {
		return Result{}, responseError(protocol, status, err.Error(), req.APIKey)
	}
	if canceled := contextError(ctx, protocol, status); canceled != nil {
		return Result{}, canceled
	}
	result.Provider = string(protocol)
	if result.Model == "" {
		result.Model = req.Model
	}
	result.DurationMs = time.Since(started).Milliseconds()
	return result, nil
}

// endpointURL never guesses a version. API roots are extended without path
// cleaning, and their raw query is preserved. Already-complete endpoints with
// the native route suffix are used as-is; Validate requires a complete Gemini
// endpoint to match the configured model. No other API routes are recognized.
func endpointURL(c Config) (*url.URL, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, ErrInvalidURL
	}
	var route, escapedRoute string
	switch c.EffectiveProtocol() {
	case ProtocolOpenAI:
		route = "/chat/completions"
		escapedRoute = route
	case ProtocolAnthropic:
		route = "/messages"
		escapedRoute = route
	case ProtocolGemini:
		model := geminiModelPath(c.Model)
		route = "/models/" + model + ":generateContent"
		segments := strings.Split(model, "/")
		for i := range segments {
			segments[i] = url.PathEscape(segments[i])
		}
		escapedRoute = "/models/" + strings.Join(segments, "/") + ":generateContent"
	default:
		return nil, ErrUnsupportedProtocol
	}
	if !strings.HasSuffix(u.Path, route) {
		u.RawPath = u.EscapedPath() + escapedRoute
		u.Path, err = url.PathUnescape(u.RawPath)
		if err != nil {
			return nil, ErrInvalidURL
		}
	}
	return u, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type promptPart struct {
	Text string `json:"text"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []promptPart `json:"parts"`
}

func nativePayload(req Request) any {
	messages := []chatMessage{{Role: "user", Content: req.Prompt}}
	hasSystem := strings.TrimSpace(req.SystemPrompt) != ""
	switch req.EffectiveProtocol() {
	case ProtocolOpenAI:
		if hasSystem {
			messages = append([]chatMessage{{Role: "system", Content: req.SystemPrompt}}, messages...)
		}
		return struct {
			Model    string        `json:"model"`
			Messages []chatMessage `json:"messages"`
			Stream   bool          `json:"stream"`
		}{req.Model, messages, false}
	case ProtocolAnthropic:
		system := ""
		if hasSystem {
			system = req.SystemPrompt
		}
		return struct {
			Model     string        `json:"model"`
			System    string        `json:"system,omitempty"`
			Messages  []chatMessage `json:"messages"`
			MaxTokens int           `json:"max_tokens"`
			Stream    bool          `json:"stream"`
		}{req.Model, system, messages, anthropicMaxTokens, false}
	case ProtocolGemini:
		var system *geminiContent
		if hasSystem {
			system = &geminiContent{Parts: []promptPart{{Text: req.SystemPrompt}}}
		}
		return struct {
			SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
			Contents          []geminiContent `json:"contents"`
		}{system, []geminiContent{{Role: "user", Parts: []promptPart{{Text: req.Prompt}}}}}
	default:
		return nil // RunResult validates the protocol before constructing a body.
	}
}
