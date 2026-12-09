package oneshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type httpOutcome struct {
	result Result
	err    error
}

func TestTimeoutAndExternalCancellationInterruptHeadersAndBody(t *testing.T) {
	for _, protocol := range ProtocolOptions() {
		for _, hangingBody := range []bool{false, true} {
			for _, externalCancel := range []bool{false, true} {
				stage, action := "headers", "timeout"
				if hangingBody {
					stage = "body"
				}
				if externalCancel {
					action = "cancel"
				}
				t.Run(fmt.Sprintf("%s/%s/%s", protocol, stage, action), func(t *testing.T) {
					response := nativeAnswer(t, protocol, "already complete JSON, but the HTTP body has no EOF")
					ready := make(chan struct{})
					ended := make(chan struct{})
					release := make(chan struct{})
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						defer close(ended)
						_, _ = io.Copy(io.Discard, r.Body)
						if hangingBody {
							w.Header().Set("Content-Type", "application/json")
							_, _ = io.WriteString(w, response)
							w.(http.Flusher).Flush()
						}
						close(ready)
						select {
						case <-r.Context().Done():
						case <-release:
						}
					}))
					ctx, cancel := context.WithCancel(context.Background())
					done := make(chan httpOutcome, 1)
					received := false
					t.Cleanup(func() {
						cancel()
						close(release)
						server.Close()
						if !received {
							select {
							case <-done:
							case <-time.After(2 * time.Second):
								t.Error("HTTP runner did not exit after cleanup")
							}
						}
					})
					timeout := 250 * time.Millisecond
					if externalCancel {
						timeout = 0 // External cancellation must also interrupt the default timeout.
					}
					started := time.Now()
					go func() {
						result, err := RunResult(ctx, Request{
							Config: Config{Protocol: protocol, BaseURL: server.URL + "/v1", Model: "model", APIKey: testAPIKey},
							Prompt: "hello", Timeout: timeout,
						})
						done <- httpOutcome{result, err}
					}()
					select {
					case <-ready:
					case <-time.After(2 * time.Second):
						t.Fatal("HTTP mock did not reach the hanging stage")
					}
					if externalCancel {
						started = time.Now()
						cancel()
					}
					var outcome httpOutcome
					select {
					case outcome = <-done:
						received = true
					case <-time.After(2 * time.Second):
						t.Fatal("cancellation did not promptly interrupt HTTP/body reads")
					}
					status := 0
					if hangingBody && !externalCancel {
						status = http.StatusOK
					}
					// A server flush is not an acknowledgement that Client.Do has
					// received headers. Immediate external cancellation may win
					// that race, in which case no upstream status is known.
					requireFailure(t, outcome.result, outcome.err, status, testAPIKey)
					wantErr, message := context.DeadlineExceeded, "timed out"
					if externalCancel {
						wantErr, message = context.Canceled, "canceled"
					}
					if !errors.Is(outcome.err, wantErr) || !strings.Contains(outcome.err.Error(), message) || time.Since(started) > 2*time.Second {
						t.Fatalf("cancellation error = %v, elapsed=%s", outcome.err, time.Since(started))
					}
					select {
					case <-ended:
					case <-time.After(2 * time.Second):
						t.Fatal("cancellation did not close the connection/response body")
					}
				})
			}
		}
	}
}

func TestParentDeadlineOverridesRequestTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer func() { close(release); server.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	started := time.Now()
	result, err := RunResult(ctx, Request{
		Config: Config{BaseURL: server.URL, Model: "model"}, Prompt: "hello", Timeout: 5 * time.Second,
	})
	requireFailure(t, result, err, http.StatusOK, "")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
		t.Fatalf("parent deadline was ignored: %v, elapsed=%s", err, time.Since(started))
	}
}

func TestRedirectsAreBlockedWithoutCredentialLeak(t *testing.T) {
	for _, protocol := range ProtocolOptions() {
		for _, status := range []int{301, 302, 303, 307, 308} {
			for _, sameOrigin := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/same_origin_%v", protocol, status, sameOrigin), func(t *testing.T) {
					var destinationCalls, sourceCalls, localTargetCalls atomic.Int64
					destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						destinationCalls.Add(1)
						t.Errorf("redirect leaked a request/credentials to another origin: %v", r.Header)
					}))
					defer destination.Close()
					location := destination.URL + "/target?echo=" + url.QueryEscape(testAPIKey)
					if sameOrigin {
						location = "/target?echo=" + url.QueryEscape(testAPIKey)
					}
					source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path == "/target" {
							localTargetCalls.Add(1)
							t.Error("same-origin redirect was followed")
							return
						}
						sourceCalls.Add(1)
						checkAuth(t, r, protocol, testAPIKey)
						http.Redirect(w, r, location, status)
					}))
					defer source.Close()
					result, err := RunResult(context.Background(), Request{
						Config: Config{Protocol: protocol, BaseURL: source.URL + "/v1", Model: "model", APIKey: testAPIKey},
						Prompt: "hello", Timeout: time.Second,
					})
					requireFailure(t, result, err, status, testAPIKey)
					if !strings.Contains(err.Error(), "redirect") || sourceCalls.Load() != 1 || destinationCalls.Load() != 0 || localTargetCalls.Load() != 0 {
						t.Fatalf("redirect was followed/retried: source=%d, destination=%d, local=%d, error=%v",
							sourceCalls.Load(), destinationCalls.Load(), localTargetCalls.Load(), err)
					}
				})
			}
		}
	}
}

func TestDurationIsElapsedWallTime(t *testing.T) {
	ready := make(chan struct{})
	release := make(chan struct{})
	response := `{"durationMs":999999999,"choices":[{"message":{"content":"answer"}}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(ready)
		<-release
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()
	done := make(chan httpOutcome, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	go func() {
		result, err := RunResult(ctx, Request{Config: Config{BaseURL: server.URL, Model: "model"}, Prompt: "hello"})
		done <- httpOutcome{result, err}
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("duration mock did not receive the request")
	}
	const hold = 30 * time.Millisecond
	timer := time.NewTimer(hold)
	<-timer.C
	close(release)
	select {
	case outcome := <-done:
		if outcome.err != nil || outcome.result.DurationMs < hold.Milliseconds() || outcome.result.DurationMs > time.Since(started).Milliseconds()+1 {
			t.Fatalf("duration=%d, error=%v, elapsed=%s", outcome.result.DurationMs, outcome.err, time.Since(started))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("duration call did not finish")
	}
}
