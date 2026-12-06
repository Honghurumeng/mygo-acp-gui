package agybridge

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	// requestTimeout bounds one upstream call. A turn that keeps streaming
	// answers resets the client's deadline per read, so the value bounds a
	// silent endpoint rather than a long answer.
	requestTimeout = 10 * time.Minute

	// modelsPath is agy's model list route; the CLI also asks for /v1/models
	// when the gateway root carries no /v1beta.
	modelsPath = "/v1beta/models"

	// maxModelPages bounds the model-list paging, so an endpoint that keeps
	// returning another page cannot pin the bridge.
	maxModelPages = 20
)

// headerName is an HTTP header field name (RFC 9110 token).
var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// parseHeaders reads "Name: Value" lines. Blank lines and lines starting with
// '#' are ignored, so the settings panel can carry comments.
func parseHeaders(text string) (map[string]string, error) {
	out := make(map[string]string, 2)
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("agygateway: headers line %d: expected Name: Value", i+1)
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if !headerName.MatchString(name) {
			return nil, fmt.Errorf("agygateway: headers line %d: invalid header name %q", i+1, name)
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("agygateway: headers line %d: value contains NUL", i+1)
		}
		out[name] = value
	}
	return out, nil
}

// applyHeaders sets the configured headers on an upstream request. A header the
// user configured replaces the one the bridge chose, except for the headers
// that describe the body: a wrong Content-Type would break the call, so those
// stay as the encoder set them.
func (b *gateway) applyHeaders(header http.Header) {
	if b.config.APIKey != "" {
		header.Set("Authorization", "Bearer "+b.config.APIKey)
	}
	headers, err := parseHeaders(b.config.Headers)
	if err != nil {
		// Validate rejected this text, so normalization cannot fail here.
		return
	}
	for name, value := range headers {
		switch strings.ToLower(name) {
		case "content-type", "content-length", "transfer-encoding":
			// The body, not the settings panel, decides these.
			continue
		}
		header.Set(name, value)
	}
}
