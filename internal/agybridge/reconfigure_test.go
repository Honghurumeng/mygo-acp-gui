package agybridge

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestUpdatePreservesListenerAndInFlightRequest(t *testing.T) {
	const reply = `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}]}`
	entered := make(chan map[string]any, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseRequest := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseRequest()
	oldEndpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		entered <- body
		select {
		case <-release:
			_, _ = io.WriteString(w, reply)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(oldEndpoint.Close)
	nextRequest := make(chan map[string]any, 1)
	newEndpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		nextRequest <- body
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(newEndpoint.Close)

	config := Config{Protocol: ProtocolGemini, BaseURL: oldEndpoint.URL, Reasoning: map[string]string{"m": "low"}}
	server := startBridge(t, config)
	url := server.URL + "/models/m:generateContent"
	client := &http.Client{Timeout: 5 * time.Second}
	request := func() error {
		response, err := client.Post(url, "application/json", strings.NewReader(geminiTurn("hi")))
		if err != nil {
			return err
		}
		defer response.Body.Close()
		_, err = io.ReadAll(response.Body)
		return err
	}
	finished := make(chan error, 1)
	go func() { finished <- request() }()
	select {
	case body := <-entered:
		assertGeminiEffort(t, body, "LOW")
	case <-time.After(5 * time.Second):
		t.Fatal("first request did not reach the old endpoint")
	}

	config.BaseURL = newEndpoint.URL
	config.Reasoning = map[string]string{"m": "high"}
	if err := server.Update(config); err != nil {
		t.Fatal(err)
	}
	// Updates own a copy: later editor mutations cannot race with requests.
	config.Reasoning["m"] = "low"
	config.BaseURL = "invalid"
	if err := server.Update(config); err == nil {
		t.Fatal("invalid update was accepted")
	}
	if err := request(); err != nil {
		t.Fatalf("request using the original URL after update: %v", err)
	}
	select {
	case body := <-nextRequest:
		assertGeminiEffort(t, body, "HIGH")
	default:
		t.Fatal("next request did not use the new endpoint")
	}
	select {
	case err := <-finished:
		t.Fatalf("update interrupted the in-flight request: %v", err)
	default:
	}
	releaseRequest()
	if err := <-finished; err != nil {
		t.Fatalf("in-flight request failed after update: %v", err)
	}
}

func assertGeminiEffort(t *testing.T, body map[string]any, want string) {
	t.Helper()
	config, _ := body["generationConfig"].(map[string]any)
	thinking, _ := config["thinkingConfig"].(map[string]any)
	if thinking["thinkingLevel"] != want {
		t.Fatalf("thinkingConfig = %+v, want %s", thinking, want)
	}
}
