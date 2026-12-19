package agybridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// gateway serves agy's Gemini gateway routes from another protocol's endpoint.
type gateway struct {
	config Config
}

// routes builds the mux. agy calls the model list at the gateway root it was
// given and the turn at <root>/models/<model>:<action>; both /v1beta and /v1
// roots are accepted, because the CLI appends /v1beta only when the configured
// URL does not carry a version segment already.
func (b *gateway) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(modelsPath, b.handleModels)
	mux.HandleFunc("/v1/models", b.handleModels)
	mux.HandleFunc("/v1beta/models/", b.handleGenerate)
	mux.HandleFunc("/v1/models/", b.handleGenerate)
	return mux
}

// handleModels answers agy's GET /v1beta/models?pageSize=1000 with the model
// list the user edited in Settings. Only a provider with no local list asks the
// endpoint, and any failure there yields an empty list, which makes agy fall
// back to its three built-in gateway models.
func (b *gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if b.config.Models != nil {
		writeJSON(w, http.StatusOK, geminiModels(b.curatedModels()))
		return
	}
	models, err := b.listModels(r)
	if err != nil {
		// A failed catalog must not fail the session: agy only needs some
		// model IDs, and its own fallback covers an empty answer.
		writeJSON(w, http.StatusOK, geminiModels(nil))
		return
	}
	writeJSON(w, http.StatusOK, geminiModels(models))
}

// handleGenerate answers both of agy's turn calls. The CLI only uses
// :streamGenerateContent, but :generateContent is served too so a build that
// switches to the non-streaming call keeps working.
func (b *gateway) handleGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	model, action, ok := parseModelPath(r.URL.Path)
	if !ok {
		writeGeminiError(w, http.StatusNotFound, "unknown gateway route")
		return
	}
	effort := b.reasoningFor(model)
	limits := b.limitsFor(model)
	if b.config.Protocol == ProtocolGemini {
		defer r.Body.Close()
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
		if err == nil {
			body, err = applyMaxOutputTokens(body, limits.MaxOutputTokens)
		}
		if err == nil {
			body, err = applyReasoningLevel(body, ProtocolGemini, effort)
		}
		if err != nil {
			writeGeminiError(w, http.StatusBadRequest, err.Error())
			return
		}
		b.forwardGemini(w, r, model, action, body)
		return
	}
	body, err := readGeminiBody(r, b.config.Protocol, effort != "")
	if err == nil {
		body, err = applyMaxOutputTokens(body, limits.MaxOutputTokens)
	}
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, err.Error())
		return
	}
	stream := action == streamAction

	// StreamingAlways trades the endpoint's stream for frames this bridge
	// writes, which is what an endpoint with no streaming call needs.
	upstreamStream := stream && b.config.Streaming != StreamingAlways

	type turnResult struct {
		response map[string]any
		err      error
	}
	mode := jsonKeepAlive
	if stream {
		mode = sseKeepAlive
	}
	workCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	res, committed, ok := waitWithKeepAlive(
		workCtx,
		cancel,
		w,
		b.config.KeepAliveInterval,
		mode,
		func(ctx context.Context) turnResult {
			response, err := b.executeTranslatedTurn(ctx, model, body, upstreamStream, effort)
			return turnResult{response: response, err: err}
		},
		nil,
	)
	if !ok {
		return
	}
	if res.err != nil {
		if committed {
			if stream {
				writeCommittedSSEError(w, res.err.Error())
			} else {
				writeCommittedJSONError(w, res.err.Error())
			}
			return
		}
		writeGeminiError(w, http.StatusBadGateway, res.err.Error())
		return
	}
	if stream {
		writeGeminiStream(w, res.response, committed)
		return
	}
	if !committed {
		writeJSON(w, http.StatusOK, res.response)
		return
	}
	encoded, err := json.Marshal(res.response)
	if err != nil {
		writeCommittedJSONError(w, err.Error())
		return
	}
	_, _ = w.Write(encoded)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (b *gateway) executeTranslatedTurn(ctx context.Context, model string, body []byte, upstreamStream bool, effort string) (map[string]any, error) {
	response, err := b.upstreamTurn(ctx, model, body, upstreamStream, effort)
	if err != nil {
		return nil, err
	}
	if response == nil {
		// The endpoint refused to stream; ask again without the flag and
		// replay the complete answer as frames.
		return b.upstreamTurn(ctx, model, body, false, effort)
	}
	return response, nil
}

// parseModelPath splits agy's model route into the model and the action.
func parseModelPath(path string) (model, action string, ok bool) {
	rest := path
	for _, prefix := range []string{"/v1beta/models/", "/v1/models/"} {
		if trimmed, found := strings.CutPrefix(path, prefix); found {
			rest = trimmed
			break
		}
	}
	if rest == path {
		return "", "", false
	}
	index := strings.LastIndexByte(rest, ':')
	if index <= 0 || index == len(rest)-1 {
		return "", "", false
	}
	model, action = rest[:index], rest[index+1:]
	if action != generateAction && action != streamAction {
		return "", "", false
	}
	// A model id may itself contain slashes: the settings panel accepts the
	// same spelling an OpenAI-compatible catalog uses ("vendor/model"), and
	// agy puts the id verbatim into the path. Dropping those turns into
	// "unknown gateway route" for every turn. Backslashes and dot segments
	// stay out because the id ends up in the upstream URL.
	if strings.ContainsRune(model, '\\') || unsafeModelSegment(model) {
		return "", "", false
	}
	return model, action, true
}

// unsafeModelSegment rejects the dot segments that would move the upstream URL
// above the endpoint's own prefix. A model id is data, not filesystem input,
// but the endpoint's router may still normalize it.
func unsafeModelSegment(model string) bool {
	for _, segment := range strings.Split(model, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return true
		}
	}
	return false
}

// readGeminiBody reads and normalizes agy's request body. The sanitizing step
// drops the fields the translation library rejects, so a newer CLI that adds
// another one does not break every turn. target is the endpoint's wire format,
// because one control is expressible in one protocol and not in another.
func readGeminiBody(r *http.Request, target Protocol, overrideReasoning bool) ([]byte, error) {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxRequestBytes))
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		return nil, fmt.Errorf("body is not a JSON object: %w", err)
	}
	if overrideReasoning {
		// The endpoint value is applied after translation. Discard agy's
		// controls first so even an unknown level cannot fail translation or
		// leave a conflicting thinking mode or budget behind.
		if config, ok := body["generationConfig"].(map[string]any); ok {
			delete(config, "thinkingConfig")
		}
	}
	return sanitizeGeminiRequest(body, target)
}

// sanitizeGeminiRequest keeps the Gemini fields the translation understands.
// agy sends `labels` (Google's routing hints) on every call, and a future build
// may send more pointing at Google's own backend; none of it means anything to
// another provider.
func sanitizeGeminiRequest(body map[string]any, target Protocol) ([]byte, error) {
	for name := range body {
		switch name {
		case "model", "contents", "systemInstruction", "generationConfig", "tools", "toolConfig":
		default:
			delete(body, name)
		}
	}
	if config, ok := body["generationConfig"].(map[string]any); ok {
		for name := range config {
			switch name {
			case "maxOutputTokens", "temperature", "topP", "topK", "stopSequences",
				"candidateCount", "frequencyPenalty", "presencePenalty", "seed",
				"responseMimeType", "responseJsonSchema", "responseSchema",
				"thinkingConfig":
			default:
				delete(config, name)
			}
		}
		if spec, ok := config["thinkingConfig"].(map[string]any); ok {
			switch {
			case disabledThinking(spec):
				// agy's gateway mode asks for no thinking on most turns; the
				// translation would send `reasoning_effort: "none"`, which
				// endpoints spell differently or reject outright.
				delete(config, "thinkingConfig")
			case target == ProtocolAnthropic:
				// Messages can express whether reasoning text is shown, and
				// the bridge does not add it there: the endpoint's own
				// thinking blocks are relayed as they are.
			default:
				// Chat Completions cannot express the display flag, and the
				// bridge relays the endpoint's reasoning text as a Gemini
				// thought instead (see reasoning.go).
				delete(spec, "includeThoughts")
			}
		}
	}
	return json.Marshal(body)
}

// disabledThinking reports whether the request asks for no thinking at all.
func disabledThinking(spec map[string]any) bool {
	if level, _ := spec["thinkingLevel"].(string); strings.TrimSpace(level) != "" {
		return false
	}
	budget, ok := spec["thinkingBudget"].(float64)
	if !ok {
		return false
	}
	include, _ := spec["includeThoughts"].(bool)
	return budget == 0 && !include
}

// geminiModels maps models to the Gemini list shape agy reads. The IDs are
// what agy later puts in the request path, so they are returned unchanged.
// inputTokenLimit sets agy's context window (usage ring and compaction) and
// outputTokenLimit its default maxOutputTokens; fields with zero are omitted so
// agy keeps its own defaults.
func geminiModels(models []ModelInfo) map[string]any {
	out := make([]map[string]any, 0, len(models))
	for _, model := range models {
		if model.ID == "" {
			continue
		}
		entry := map[string]any{
			"name":                       "models/" + model.ID,
			"displayName":                model.ID,
			"supportedGenerationMethods": []string{generateAction, streamAction},
		}
		if model.ContextWindow > 0 {
			entry["inputTokenLimit"] = model.ContextWindow
		}
		if model.MaxOutputTokens > 0 {
			entry["outputTokenLimit"] = model.MaxOutputTokens
		}
		out = append(out, entry)
	}
	return map[string]any{"models": out}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		writeGeminiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeGeminiError reports a failure in the shape agy already parses, so a
// broken endpoint shows the endpoint's message instead of a transport error.
func writeGeminiError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": status, "message": message, "status": "FAILED_PRECONDITION"},
	})
}

var errNoModels = errors.New("agygateway: the endpoint listed no models")
