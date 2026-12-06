package agybridge

import (
	"encoding/json"
	"errors"
	"fmt"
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

// handleModels answers agy's GET /v1beta/models?pageSize=1000 with the
// endpoint's own catalog mapped to Gemini's shape. An endpoint that cannot list
// its models yields an empty list, which makes agy fall back to its three
// built-in gateway models.
func (b *gateway) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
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
	body, err := readGeminiBody(r)
	if err != nil {
		writeGeminiError(w, http.StatusBadRequest, err.Error())
		return
	}
	stream := action == streamAction

	// StreamingAlways trades the endpoint's stream for frames this bridge
	// writes, which is what an endpoint with no streaming call needs.
	upstreamStream := stream && b.config.Streaming != StreamingAlways
	response, err := b.upstreamTurn(r, model, body, upstreamStream)
	if err != nil {
		writeGeminiError(w, http.StatusBadGateway, err.Error())
		return
	}
	if response == nil {
		// The endpoint refused to stream; ask again without the flag and
		// replay the complete answer as frames.
		response, err = b.upstreamTurn(r, model, body, false)
		if err != nil {
			writeGeminiError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	if !stream {
		writeJSON(w, http.StatusOK, response)
		return
	}
	writeGeminiStream(w, response)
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
	if strings.ContainsAny(model, "/\\") {
		return "", "", false
	}
	return model, action, true
}

// readGeminiBody reads and normalizes agy's request body. The sanitizing step
// drops the fields the translation library rejects, so a newer CLI that adds
// another one does not break every turn.
func readGeminiBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxRequestBytes))
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		return nil, fmt.Errorf("body is not a JSON object: %w", err)
	}
	return sanitizeGeminiRequest(body)
}

// sanitizeGeminiRequest keeps the Gemini fields the translation understands.
// agy sends `labels` (Google's routing hints) on every call, and a future build
// may send more pointing at Google's own backend; none of it means anything to
// another provider.
func sanitizeGeminiRequest(body map[string]any) ([]byte, error) {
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
	}
	return json.Marshal(body)
}

// geminiModels maps a list of model IDs to the Gemini list shape agy reads.
// The IDs are what agy later puts in the request path, so they are returned
// unchanged.
func geminiModels(ids []string) map[string]any {
	models := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		models = append(models, map[string]any{
			"name":                       "models/" + id,
			"displayName":                id,
			"supportedGenerationMethods": []string{generateAction, streamAction},
		})
	}
	return map[string]any{"models": models}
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
