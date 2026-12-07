package oneshot

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// writePI creates a fake pi executable. The script gets its arguments in $@
// and the prompt on stdin.
func writePI(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake pi is Unix-only")
	}
	path := filepath.Join(t.TempDir(), "pi")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// jsonl makes a shell script that prints the given lines verbatim.
func jsonl(lines ...string) string {
	quoted := make([]string, 0, len(lines))
	for _, line := range lines {
		quoted = append(quoted, "'"+strings.ReplaceAll(line, "'", `'\''`)+"'")
	}
	return "printf '%s\\n' " + strings.Join(quoted, " ")
}

func TestArgsAreAPlainConversation(t *testing.T) {
	args := Request{
		Model:        " command/deepseek-v4.1-flash ",
		Thinking:     " high ",
		SystemPrompt: " be brief ",
	}.args()
	joined := strings.Join(args, "\n")
	for _, want := range []string{
		"--mode\njson", "--no-session",
		"--no-tools", "--no-extensions", "--no-mcp",
		"--no-skills", "--no-context-files", "--no-prompt-templates",
		"--no-approve",
		"--system-prompt\nbe brief",
		"--model\ncommand/deepseek-v4.1-flash",
		"--thinking\nhigh",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args missing %q: %v", want, args)
		}
	}
	// --mode json is already a one-shot run; -p would be redundant.
	for _, arg := range args {
		if arg == "-p" {
			t.Errorf("args still carry -p: %v", args)
		}
	}
}

func TestArgsOmitUnsetModelThinkingAndPrompt(t *testing.T) {
	joined := strings.Join(Request{}.args(), "\n")
	for _, unwanted := range []string{"--model", "--thinking", "--system-prompt"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("args contain %q: %v", unwanted, joined)
		}
	}
}

func TestRequestKind(t *testing.T) {
	if got := (Request{}).Kind(); got != JobOther {
		t.Errorf("empty job = %q, want %q", got, JobOther)
	}
	if got := (Request{Job: "  "}).Kind(); got != JobOther {
		t.Errorf("blank job = %q, want %q", got, JobOther)
	}
	if got := (Request{Job: " thought_summary "}).Kind(); got != JobThoughtSummary {
		t.Errorf("job = %q, want %q", got, JobThoughtSummary)
	}
}

func TestRunUsesStdinAndReturnsTrimmedText(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	path := writePI(t, `printf '%s\n' "$@" > "$ARGS_FILE"
cat > /dev/null
`+jsonl(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"  hello from stdin  \n"}]}}`))
	out, err := Run(context.Background(), Request{
		Path:     path,
		Env:      append(os.Environ(), "ARGS_FILE="+argsFile),
		Model:    "command/deepseek-v4.1-flash",
		Thinking: "high",
		Prompt:   "  hello from stdin  \n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if out != "hello from stdin" {
		t.Fatalf("out = %q", out)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "--model\ncommand/deepseek-v4.1-flash\n--thinking\nhigh\n") {
		t.Fatalf("model/thinking not passed last: %q", args)
	}
	if !strings.Contains(string(args), "--mode\njson\n") {
		t.Fatalf("--mode json not passed: %q", args)
	}
}

// RunResult reads the answer from the last assistant message_end and books the
// usage it carried. pi counts reasoning inside output, so Total stays pi's own
// totalTokens instead of adding the thought counter again.
func TestRunResultReadsUsage(t *testing.T) {
	path := writePI(t, `cat > /dev/null
`+jsonl(
		"not json at all, pi sometimes logs here",
		`{"type":"session","id":"oneshot-1"}`,
		`{"type":"message_start","message":{"role":"assistant"}}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"command","model":"deepseek/deepseek-v4.1-flash","durationMs":900,"timestamp":1700000000000,"content":[{"type":"text","text":"first draft"}],"usage":{"input":100,"output":8,"cacheRead":0,"cacheWrite":0,"reasoning":2,"totalTokens":108,"cost":{"total":0.001}}}}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"command","model":"deepseek/deepseek-v4.1-flash","durationMs":1200,"timestamp":1700000000000,"content":[{"type":"thinking","text":"ignored"},{"type":"text","text":"  hello "},{"type":"text","text":"world  "}],"usage":{"input":447,"output":3,"cacheRead":11,"cacheWrite":5,"reasoning":1,"totalTokens":450,"cost":{"input":0.00006705,"output":0.0000018,"cacheRead":0,"cacheWrite":0,"total":0.00006885,"totalFromProvider":false}}}}`,
		`{"type":"agent_settled"}`,
	))
	result, err := RunResult(context.Background(), Request{Path: path, Prompt: "hi", Job: JobThoughtSummary})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "hello world" {
		t.Errorf("text = %q, want the last assistant message", result.Text)
	}
	if result.Provider != "command" || result.Model != "deepseek/deepseek-v4.1-flash" {
		t.Errorf("provider/model = %q/%q", result.Provider, result.Model)
	}
	if result.DurationMs != 1200 {
		t.Errorf("durationMs = %d, want 1200", result.DurationMs)
	}
	want := Tokens{Total: 450, Input: 447, Output: 3, Thought: 1, CachedRead: 11, CachedWrite: 5}
	if result.Tokens != want {
		t.Errorf("tokens = %+v, want %+v", result.Tokens, want)
	}
	if math.Abs(result.Cost-0.00006885) > 1e-12 {
		t.Errorf("cost = %v, want pi's cost.total", result.Cost)
	}
}

// A stream without totalTokens gets the counters summed, and never adds the
// reasoning counter: pi already counts it inside output.
func TestRunResultFallsBackWithoutTotals(t *testing.T) {
	path := writePI(t, `cat > /dev/null
`+jsonl(
		`{"type":"message_end","message":{"role":"assistant","provider":"command","model":"m","timestamp":1700000000000,"content":"plain string content","usage":{"input":10,"output":6,"cacheRead":2,"cacheWrite":1,"reasoning":4}}}`,
		`{"type":"message_end","message":{"role":"assistant","provider":"command","model":"m","timestamp":1700000002500,"content":[{"type":"text","text":"done"}],"usage":{"input":10,"output":6,"reasoning":4}}}`,
	))
	result, err := RunResult(context.Background(), Request{Path: path, Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "done" {
		t.Errorf("text = %q", result.Text)
	}
	if want := (Tokens{Total: 16, Input: 10, Output: 6, Thought: 4}); result.Tokens != want {
		t.Errorf("tokens = %+v, want %+v (no reasoning added to the total)", result.Tokens, want)
	}
	// No durationMs: the gap from the first timestamp of the stream.
	if result.DurationMs != 2500 {
		t.Errorf("durationMs = %d, want the timestamp gap", result.DurationMs)
	}
}

// Run keeps its old contract: the trimmed final text, or the same errors it
// reported when it ran `pi -p`.
func TestRunStillReturnsText(t *testing.T) {
	path := writePI(t, `cat > /dev/null
`+jsonl(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"summary"}]}}`))
	out, err := Run(context.Background(), Request{Path: path, Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if out != "summary" {
		t.Fatalf("out = %q", out)
	}
	if _, err := RunResult(context.Background(), Request{Path: path}); err == nil ||
		!strings.Contains(err.Error(), "empty prompt") {
		t.Fatalf("empty prompt err = %v", err)
	}
}

func TestRunReportsStderr(t *testing.T) {
	path := writePI(t, `cat > /dev/null
echo "401: invalid key" >&2
exit 1`)
	_, err := Run(context.Background(), Request{Path: path, Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "401: invalid key") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsEmptyOutput(t *testing.T) {
	path := writePI(t, `cat > /dev/null
exit 0`)
	_, err := Run(context.Background(), Request{Path: path, Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "no text") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRequiresPathAndPrompt(t *testing.T) {
	if _, err := Run(context.Background(), Request{Prompt: "hi"}); err == nil {
		t.Fatal("empty path did not fail")
	}
	if _, err := Run(context.Background(), Request{Path: "/bin/true"}); err == nil {
		t.Fatal("empty prompt did not fail")
	}
}

func TestRunTimesOut(t *testing.T) {
	path := writePI(t, `sleep 5`)
	start := time.Now()
	_, err := Run(context.Background(), Request{Path: path, Prompt: "hi", Timeout: 100 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

// --mode json reports a failed turn inside the stream and still exits 0, so
// the stop reason decides: a failed run is an error, not a summary with usage.
func TestRunResultRejectsFailedTurn(t *testing.T) {
	path := writePI(t, `cat > /dev/null
`+jsonl(`{"type":"message_end","message":{"role":"assistant","provider":"command","model":"m","stopReason":"error","errorMessage":"401: invalid key","content":[{"type":"text","text":"partial"}],"usage":{"totalTokens":12}}}`))
	_, err := RunResult(context.Background(), Request{Path: path, Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "401: invalid key") {
		t.Fatalf("err = %v, want pi's errorMessage", err)
	}
	// A length stop is a usable answer with a warning, not a failure.
	path = writePI(t, `cat > /dev/null
`+jsonl(`{"type":"message_end","message":{"role":"assistant","stopReason":"length","content":[{"type":"text","text":"truncated"}],"usage":{"totalTokens":12}}}`))
	result, err := RunResult(context.Background(), Request{Path: path, Prompt: "hi"})
	if err != nil || result.Text != "truncated" {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
