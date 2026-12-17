package oneshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/egoist/mygo/netproxy"
)

// Share the standard connection pool, but follow the system proxy settings
// and never forward credentials through a redirect, even on the same origin
// (including custom Anthropic/Gemini headers).
var nativeClient = http.Client{
	Transport: netproxy.Transport(),
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// requestJSON is shared by generation and model-list calls. The caller has
// validated and normalized config and supplied a bounded context. maxBytes is
// the remaining 8 MiB budget (across all pages for a catalog request).
func requestJSON(ctx context.Context, config Config, method string, endpoint *url.URL, payload []byte, maxBytes int) ([]byte, int, error) {
	protocol := config.EffectiveProtocol()
	if err := contextError(ctx, protocol, 0); err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, 0, ErrInvalidURL
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch protocol {
	case ProtocolOpenAI:
		if config.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+config.APIKey)
		}
	case ProtocolAnthropic:
		req.Header.Set("anthropic-version", "2023-06-01")
		if config.APIKey != "" {
			req.Header.Set("x-api-key", config.APIKey)
		}
	case ProtocolGemini:
		if config.APIKey != "" {
			req.Header.Set("x-goog-api-key", config.APIKey)
		}
	}
	resp, err := nativeClient.Do(req)
	if err != nil {
		if canceled := contextError(ctx, protocol, 0); canceled != nil {
			return nil, 0, canceled
		}
		// url.Error includes the full URL/query. Only diagnose the underlying
		// transport failure, redact it, and never wrap the original error.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, 0, fmt.Errorf("one-off %s HTTP request failed: %s", protocol, safeDiagnostic(err.Error(), config.APIKey))
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	failure := func(diagnostic string) ([]byte, int, error) {
		return nil, status, responseError(protocol, status, diagnostic, config.APIKey)
	}
	if status >= 300 && status < 400 {
		// Neither Location nor the redirect body belongs in diagnostics.
		return failure("redirects are disabled")
	}
	if resp.ContentLength > int64(maxBytes) {
		return failure("response body exceeds the 8 MiB limit")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if canceled := contextError(ctx, protocol, status); canceled != nil {
		return nil, status, canceled
	}
	if err != nil {
		return failure("could not read response body")
	}
	if len(body) > maxBytes {
		return failure("response body exceeds the 8 MiB limit")
	}
	if status < 200 || status >= 300 {
		diagnostic := errorDiagnostic(body)
		if diagnostic == "" {
			diagnostic = "upstream request failed"
		}
		return failure(diagnostic)
	}
	return body, status, nil
}

func contextError(ctx context.Context, protocol Protocol, status int) error {
	if err := ctx.Err(); err != nil {
		action := "canceled"
		if errors.Is(err, context.DeadlineExceeded) {
			action = "timed out"
		}
		if status != 0 {
			return fmt.Errorf("one-off %s HTTP %d: request %s: %w", protocol, status, action, err)
		}
		return fmt.Errorf("one-off %s request %s: %w", protocol, action, err)
	}
	return nil
}
