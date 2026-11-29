package oneshot

import (
	"context"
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

func TestArgsAreAPlainConversation(t *testing.T) {
	args := Request{
		Model:        " command/deepseek-v4.1-flash ",
		Thinking:     " high ",
		SystemPrompt: " be brief ",
	}.args()
	joined := strings.Join(args, "\n")
	for _, want := range []string{
		"-p", "--no-session",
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
}

func TestArgsOmitUnsetModelThinkingAndPrompt(t *testing.T) {
	joined := strings.Join(Request{}.args(), "\n")
	for _, unwanted := range []string{"--model", "--thinking", "--system-prompt"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("args contain %q: %v", unwanted, joined)
		}
	}
}

func TestRunUsesStdinAndReturnsTrimmedText(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	path := writePI(t, `printf '%s\n' "$@" > "$ARGS_FILE"
cat`)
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
}

func TestRunReportsStderr(t *testing.T) {
	path := writePI(t, `echo "401: invalid key" >&2
exit 1`)
	_, err := Run(context.Background(), Request{Path: path, Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "401: invalid key") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsEmptyOutput(t *testing.T) {
	path := writePI(t, `exit 0`)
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
