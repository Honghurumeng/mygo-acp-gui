package session

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agent"
)

func TestParseOpenCodeSessionExportReadsInfoOnly(t *testing.T) {
	raw := `{"messages":[{"id":"m1","content":[{"type":"text","text":"huge"}]}],` +
		`"info":{"title":"child","model":{"id":"deepseek-v4.1-flash","providerID":"opencode-go","variant":"max"},` +
		`"tokens":{"input":3597,"output":3,"reasoning":35,"cache":{"read":1408,"write":7}}}}`
	usage, err := parseOpenCodeSessionExport(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if usage.Model != "opencode-go/deepseek-v4.1-flash" || usage.Thinking != "max" {
		t.Errorf("model/thinking = %q / %q", usage.Model, usage.Thinking)
	}
	// Reasoning is folded into Output (the app convention) and kept as a
	// Thought detail, so Tokens equals input+output+reasoning+cache.
	if usage.Tokens != 3597+3+35+1408+7 || usage.InputTokens != 3597 ||
		usage.OutputTokens != 38 || usage.ThoughtTokens != 35 ||
		usage.CacheReadTokens != 1408 || usage.CacheWriteTokens != 7 {
		t.Errorf("usage = %+v", usage)
	}
}

func TestParseOpenCodeSessionExportRejectsMalformed(t *testing.T) {
	for _, raw := range []string{`[]`, `{"messages":[]}`, `{"info":`} {
		if _, err := parseOpenCodeSessionExport(strings.NewReader(raw)); err == nil {
			t.Errorf("parse(%q) succeeded, want error", raw)
		}
	}
}

func TestOpenCodeChildUsageRunsExportAndNormalizes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "opencode")
	body := `#!/bin/sh
if [ "$1" = "session" ] && [ "$2" = "export" ] && [ "$3" = "--standalone" ] && [ "$4" = "ses_child" ]; then
  printf '%s\n' "$@" > args.txt
  printf '%s' '{"info":{"model":{"id":"deepseek-v4.1-flash","providerID":"opencode-go","variant":"high"},"tokens":{"input":100,"output":5,"reasoning":10,"cache":{"read":20,"write":0}}},"messages":[]}'
  exit 0
fi
echo "unexpected args: $*" >&2
exit 2
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Session{cfg: Config{
		Launch:    agent.LaunchSpec{Command: script, Env: os.Environ()},
		Workspace: dir,
	}}
	usage, err := s.LoadOpenCodeChildUsage(context.Background(), "ses_child", dir)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Model != "opencode-go/deepseek-v4.1-flash" || usage.Thinking != "high" {
		t.Errorf("model/thinking = %q / %q", usage.Model, usage.Thinking)
	}
	if usage.Tokens != 135 || usage.InputTokens != 100 || usage.OutputTokens != 15 || usage.ThoughtTokens != 10 {
		t.Errorf("usage = %+v", usage)
	}
	args, err := os.ReadFile(filepath.Join(dir, "args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(args)); got != "session\nexport\n--standalone\nses_child" {
		t.Errorf("args = %q", got)
	}
}

func TestOpenCodeChildUsageReportsStderrAndStopsOnTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	dir := t.TempDir()
	fail := filepath.Join(dir, "fail-opencode")
	if err := os.WriteFile(fail, []byte("#!/bin/sh\necho 'session not found' >&2\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Session{cfg: Config{
		Launch:    agent.LaunchSpec{Command: fail, Env: os.Environ()},
		Workspace: dir,
	}}
	if _, err := s.LoadOpenCodeChildUsage(context.Background(), "ses_missing", dir); err == nil ||
		!strings.Contains(err.Error(), "session not found") {
		t.Fatalf("error = %v, want stderr detail", err)
	}

	slow := filepath.Join(dir, "slow-opencode")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nsleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.cfg.Launch.Command = slow
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := s.LoadOpenCodeChildUsage(ctx, "ses_child", dir)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("timed out in %s, want process group killed promptly", elapsed)
	}
}
