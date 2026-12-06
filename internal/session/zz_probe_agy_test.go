package session

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agybridge"
	"github.com/reed/acp-gui/internal/agyprovider"
)

var convID = regexp.MustCompile(`Conversation ID: ([0-9a-f-]{36})`)

func TestProbeAgyConversationID(t *testing.T) {
	if os.Getenv("ACP_REAL_AGY") == "" {
		t.Skip("set ACP_REAL_AGY=1")
	}
	var (
		mu  sync.Mutex
		ids []string
	)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"models":[{"name":"models/probe-model","displayName":"probe-model","supportedGenerationMethods":["generateContent","streamGenerateContent"]}]}`)
			return
		}
		if m := convID.FindStringSubmatch(string(raw)); m != nil {
			mu.Lock()
			ids = append(ids, m[1])
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}]}`+"\r\n\r\n")
	}))
	defer endpoint.Close()

	gateway, err := agybridge.Start(agybridge.Config{Protocol: agybridge.ProtocolGemini, BaseURL: endpoint.URL, Models: []string{"probe-model"}})
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	env := agent.ResolveEnvironment(ctx, agent.ResolveOptions{})
	spec, err := agent.AgyLaunchSpec(env, &agyprovider.Config{Enabled: true, Protocol: agyprovider.ProtocolGemini, BaseURL: gateway.URL, Models: []string{"probe-model"}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Start(ctx, Config{Launch: spec, Workspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession(t, s)
	t.Logf("ACP sessionId = %q", s.Info().SessionID)
	if _, err := s.Prompt(ctx, "say hi"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	t.Logf("conversation ids seen in systemInstruction = %v", ids)
}
