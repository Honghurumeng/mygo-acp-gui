package oneshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func modelCatalog(protocol Protocol, ids ...string) string {
	entries := make([]string, 0, len(ids))
	for _, id := range ids {
		if protocol == ProtocolGemini {
			entries = append(entries, fmt.Sprintf(`{"name":%q}`, "models/"+id))
		} else {
			entries = append(entries, fmt.Sprintf(`{"id":%q}`, id))
		}
	}
	field := "data"
	if protocol == ProtocolGemini {
		field = "models"
	}
	return fmt.Sprintf(`{%q:[%s]}`, field, strings.Join(entries, ","))
}

func TestListModelsNativeCatalogsWithoutSelectedModel(t *testing.T) {
	const query = "tag=one&tag=two&empty=&hint=%2F&next=/"
	for _, protocol := range ProtocolOptions() {
		t.Run(string(protocol), func(t *testing.T) {
			response := modelCatalog(protocol, "z-model", " vendor/model ", "z-model", "", "../unsafe", "bad\nmodel", "vendor/%2e%2e/model", "a-model")
			if protocol == ProtocolGemini {
				response = `{"models":[{"name":"models/z-model","supportedGenerationMethods":["generateContent","countTokens"]},{"name":" models/vendor/model "},{"name":"models/z-model"},{"name":"models/embedding","supportedGenerationMethods":["embedContent"]},{"name":"models/"},{"name":"models/../unsafe"},{"name":"models/bad\nmodel"},{"name":"models/a-model"}]}`
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/proxy%2Froot/v1/models" || r.URL.RawQuery != query {
					t.Errorf("catalog request = %s %s?%s", r.Method, r.URL.EscapedPath(), r.URL.RawQuery)
				}
				checkAuth(t, r, protocol, testAPIKey)
				if r.Header.Get("Accept") != "application/json" || r.Header.Get("Content-Type") != "" || r.ContentLength != 0 {
					t.Errorf("GET must have no generation payload: %v, length=%d", r.Header, r.ContentLength)
				}
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()
			for _, model := range []string{"", "../invalid\nmodel"} {
				config := Config{Protocol: Protocol(" " + strings.ToUpper(string(protocol)) + " "),
					BaseURL: server.URL + "/proxy%2Froot/v1///?" + query, APIKey: " " + testAPIKey + " ", Model: model}
				original := config
				models, err := ListModels(context.Background(), config)
				want := []string{"a-model", "vendor/model", "z-model"}
				if err != nil || !reflect.DeepEqual(models, want) || config != original {
					t.Fatalf("models = %v, error = %v, config mutated = %v", models, err, config != original)
				}
			}
			if calls.Load() != 2 {
				t.Fatalf("catalog made unexpected calls: %d", calls.Load())
			}
		})
	}
}

func TestListModelsEndpointPathsAndQueries(t *testing.T) {
	const query = "tag=a&tag=b&empty=&encoded=%2F&next=/"
	for _, tc := range []struct {
		name, basePath, model, wantPath string
		protocol                        Protocol
	}{
		{"openai root", "", "", "/models", ProtocolOpenAI},
		{"openai complete", "/v1/chat/completions/", "", "/v1/models", ProtocolOpenAI},
		{"openai catalog", "/proxy/v1/models///", "", "/proxy/v1/models", ProtocolOpenAI},
		{"openai encoded route", "/proxy%2Froot/v1/chat/%63ompletions", "", "/proxy%2Froot/v1/models", ProtocolOpenAI},
		{"anthropic root", "/v1", "", "/v1/models", ProtocolAnthropic},
		{"anthropic complete", "/proxy%20root/v1/messages", "", "/proxy%20root/v1/models", ProtocolAnthropic},
		{"anthropic catalog", "/v1/models", "", "/v1/models", ProtocolAnthropic},
		{"gemini root", "/v1beta", "", "/v1beta/models", ProtocolGemini},
		{"gemini catalog", "/v1beta/models/", "", "/v1beta/models", ProtocolGemini},
		{"gemini complete without model", "/proxy%2Froot/v1beta/models/vendor/model:generateContent/", "", "/proxy%2Froot/v1beta/models", ProtocolGemini},
		{"gemini complete mismatched model", "/v1beta/models/actual:generateContent", "other", "/v1beta/models", ProtocolGemini},
		{"gemini complete nested model", "/v1beta/models/vendor/models/model:generateContent", "vendor/models/model", "/v1beta/models", ProtocolGemini},
		{"gemini complete encoded model", "/v1beta/models/model%20name%3AgenerateContent", "", "/v1beta/models", ProtocolGemini},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != tc.wantPath || r.URL.RawQuery != query {
					t.Errorf("model endpoint = %s?%s, want %s?%s", r.URL.EscapedPath(), r.URL.RawQuery, tc.wantPath, query)
				}
				_, _ = io.WriteString(w, modelCatalog(tc.protocol, "model"))
			}))
			defer server.Close()
			models, err := ListModels(context.Background(), Config{Protocol: tc.protocol,
				BaseURL: server.URL + tc.basePath + "?" + query, Model: tc.model})
			if err != nil || !reflect.DeepEqual(models, []string{"model"}) {
				t.Fatalf("model endpoint failed: %v, %v", models, err)
			}
		})
	}
}

func TestListModelsNativePagination(t *testing.T) {
	const query = "tag=one&tag=two&empty=&hint=%2F&next=/"
	const next = "next cursor+/=?"
	for _, protocol := range []Protocol{ProtocolAnthropic, ProtocolGemini} {
		t.Run(string(protocol), func(t *testing.T) {
			key, response := "after_id", `{"data":[{"id":"z"},{"id":"b"}],"has_more":true,"last_id":`+fmt.Sprintf("%q", next)+`}`
			if protocol == ProtocolGemini {
				key, response = "pageToken", `{"models":[{"name":"models/z"},{"name":"models/b"}],"nextPageToken":`+fmt.Sprintf("%q", next)+`}`
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)
				checkAuth(t, r, protocol, testAPIKey)
				if r.URL.Path != "/v1/models" || !strings.HasPrefix(r.URL.RawQuery, query+"&") {
					t.Errorf("pagination changed the endpoint/query: %s?%s", r.URL.Path, r.URL.RawQuery)
				}
				wantCursor := "start"
				if call == 2 {
					wantCursor = next
				}
				if got := r.URL.Query()[key]; !reflect.DeepEqual(got, []string{wantCursor}) {
					t.Errorf("cursor = %v, want %q", got, wantCursor)
				}
				if call == 1 {
					_, _ = io.WriteString(w, response)
				} else {
					_, _ = io.WriteString(w, modelCatalog(protocol, "a", "b"))
				}
			}))
			defer server.Close()
			models, err := ListModels(context.Background(), Config{Protocol: protocol,
				BaseURL: server.URL + "/v1?" + query + "&" + key + "=start", APIKey: testAPIKey})
			if err != nil || !reflect.DeepEqual(models, []string{"a", "b", "z"}) || calls.Load() != 2 {
				t.Fatalf("paginated models = %v, error = %v, calls=%d", models, err, calls.Load())
			}
		})
	}
}

func TestListModelsFailuresAndEmptyCatalogs(t *testing.T) {
	for _, protocol := range ProtocolOptions() {
		for _, tc := range []struct {
			name, response string
			status         int
			empty          bool
		}{
			{"no list endpoint", `{"error":{"message":"not supported"}}`, 404, false},
			{"authentication", `{"error":{"message":"invalid ` + testAPIKey + `"}}`, 401, false},
			{"200 error", `{"error":{"message":"invalid ` + testAPIKey + `"}}`, 200, false},
			{"200 error type", `{"type":"error","message":"invalid key"}`, 200, false},
			{"missing array", `{}`, 200, false},
			{"wrong native array", modelCatalog(ProtocolGemini, "wrong"), 200, protocol == ProtocolGemini},
			{"invalid array", `{"data":{},"models":{}}`, 200, false},
			{"invalid id", `{"data":[{"id":123}],"models":[{"name":123}]}`, 200, false},
			{"truncated JSON", `{"data":[`, 200, false},
			{"non object", `[]`, 200, false},
			{"null", `null`, 200, false},
			{"empty body", ``, 200, false},
			{"empty catalog", modelCatalog(protocol), 200, true},
		} {
			t.Run(string(protocol)+"/"+tc.name, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.response)
				}))
				defer server.Close()
				models, err := ListModels(context.Background(), Config{Protocol: protocol, BaseURL: server.URL, APIKey: testAPIKey})
				if tc.empty {
					if err != nil {
						t.Fatal(err)
					}
				} else if err == nil || models != nil || strings.Contains(err.Error(), testAPIKey) ||
					!strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", tc.status)) {
					t.Fatalf("bad list failure: models=%v, error=%v", models, err)
				}
				if calls.Load() != 1 {
					t.Fatalf("failure retried: %d calls", calls.Load())
				}
			})
		}
	}
}

func TestListModelsValidateBeforeAnyNetwork(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()
	for _, tc := range []struct {
		config Config
		want   error
	}{
		{Config{}, ErrModelListNotConfigured},
		{Config{BaseURL: "  ", Model: "model"}, ErrModelListNotConfigured},
		{Config{BaseURL: "file:///private", APIKey: testAPIKey}, ErrInvalidURL},
		{Config{BaseURL: server.URL + "\n"}, ErrInvalidURL},
		{Config{BaseURL: server.URL + "?key=" + testAPIKey + "#fragment"}, ErrInvalidURL},
		{Config{BaseURL: server.URL, APIKey: testAPIKey + "\n"}, ErrInvalidAPIKey},
		{Config{BaseURL: server.URL, Protocol: "unsupported"}, ErrUnsupportedProtocol},
	} {
		if err := tc.config.ValidateModelList(); !errors.Is(err, tc.want) {
			t.Fatalf("ValidateModelList = %v, want %v", err, tc.want)
		}
		models, err := ListModels(context.Background(), tc.config)
		if !errors.Is(err, tc.want) || models != nil || strings.Contains(err.Error(), testAPIKey) {
			t.Fatalf("unsafe list config succeeded/leaked key: %v, %v", models, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if models, err := ListModels(ctx, Config{BaseURL: server.URL}); models != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled fetch = %v, %v", models, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid configuration made %d network calls", calls.Load())
	}
}

func TestListModelsRejectsRedirectsAndRedactsDiagnostics(t *testing.T) {
	for _, protocol := range ProtocolOptions() {
		t.Run(string(protocol), func(t *testing.T) {
			var targetCalls atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetCalls.Add(1)
			}))
			defer target.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				checkAuth(t, r, protocol, testAPIKey)
				if r.URL.Query().Get("mode") == "redirect" {
					http.Redirect(w, r, target.URL+"/models?key="+testAPIKey, http.StatusTemporaryRedirect)
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, strings.Repeat("x", maxErrorDiagnostic-5)+testAPIKey+" "+url.QueryEscape(testAPIKey))
			}))
			defer server.Close()
			for _, mode := range []string{"redirect", "error"} {
				models, err := ListModels(context.Background(), Config{Protocol: protocol,
					BaseURL: server.URL + "?mode=" + mode, APIKey: testAPIKey})
				if err == nil || models != nil || strings.Contains(err.Error(), testAPIKey) || targetCalls.Load() != 0 || len(err.Error()) > maxErrorDiagnostic+100 {
					t.Fatalf("model fetch leaked/followed redirect: %v, %v, target calls=%d", models, err, targetCalls.Load())
				}
				if mode == "redirect" && !strings.Contains(err.Error(), "redirect") {
					t.Fatalf("missing redirect diagnostic: %v", err)
				}
			}
		})
	}
}

func TestListModelsPaginationFailureBounds(t *testing.T) {
	for _, protocol := range []Protocol{ProtocolAnthropic, ProtocolGemini} {
		for _, failure := range []string{"second page error", "repeated cursor", "invalid cursor", "missing cursor", "page limit", "entry limit", "byte limit"} {
			t.Run(string(protocol)+"/"+failure, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					call := calls.Add(1)
					cursor := "next"
					switch failure {
					case "second page error":
						if call == 2 {
							w.WriteHeader(http.StatusServiceUnavailable)
							_, _ = io.WriteString(w, `{"error":{"message":"upstream unavailable"}}`)
							return
						}
					case "invalid cursor":
						cursor = "bad\ncursor"
					case "missing cursor":
						cursor = ""
					case "page limit":
						cursor = fmt.Sprint(call)
					}
					response := strings.TrimSuffix(modelCatalog(protocol, "model"), "}")
					if protocol == ProtocolAnthropic {
						response += fmt.Sprintf(`,"has_more":true,"last_id":%q}`, cursor)
					} else {
						if failure == "missing cursor" {
							response += `,"nextPageToken":123}`
						} else {
							response += fmt.Sprintf(`,"nextPageToken":%q}`, cursor)
						}
					}
					if failure == "entry limit" {
						response = modelCatalog(protocol, strings.Split(strings.Repeat("a,", maxModelEntries), ",")...)
					}
					if failure == "byte limit" {
						response += strings.Repeat(" ", maxResponseBytes/2)
					}
					_, _ = io.WriteString(w, response)
				}))
				defer server.Close()
				models, err := ListModels(context.Background(), Config{Protocol: protocol, BaseURL: server.URL})
				if err == nil || models != nil || calls.Load() > maxModelPages {
					t.Fatalf("unbounded/partial pagination: models=%v, error=%v, calls=%d", models, err, calls.Load())
				}
			})
		}
	}
}

func TestListModelsTimeoutAndCancellationInterruptBody(t *testing.T) {
	for _, protocol := range ProtocolOptions() {
		for _, body := range []bool{false, true} {
			for _, externalCancel := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/body=%v/cancel=%v", protocol, body, externalCancel), func(t *testing.T) {
					ready, release := make(chan struct{}), make(chan struct{})
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if body {
							_, _ = io.WriteString(w, modelCatalog(protocol, "already complete JSON without EOF"))
							w.(http.Flusher).Flush()
						}
						close(ready)
						select {
						case <-r.Context().Done():
						case <-release:
						}
					}))
					defer func() { close(release); server.Close() }()
					ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
					defer cancel()
					done := make(chan error, 1)
					go func() {
						models, err := ListModels(ctx, Config{Protocol: protocol, BaseURL: server.URL})
						if models != nil {
							t.Errorf("canceled fetch returned a partial list: %v", models)
						}
						done <- err
					}()
					select {
					case <-ready:
					case <-time.After(2 * time.Second):
						t.Fatal("catalog request did not start")
					}
					want := context.DeadlineExceeded
					if externalCancel {
						want = context.Canceled
						cancel()
					}
					select {
					case err := <-done:
						if !errors.Is(err, want) {
							t.Fatalf("catalog cancellation = %v, want %v", err, want)
						}
					case <-time.After(2 * time.Second):
						t.Fatal("catalog cancellation did not interrupt headers/body")
					}
				})
			}
		}
	}
}
