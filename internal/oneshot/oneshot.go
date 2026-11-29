// Package oneshot runs one short pi prompt for a UI task.
//
// It is intentionally not an ACP client and not a session: every call starts
// `pi -p`, sends the prompt on stdin, asks for no tools and no persisted
// session, and returns the final assistant text on stdout. The model and
// thinking level come from the user's One-off tasks setting.
package oneshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ErrNoPi reports a missing pi executable. The UI turns it into a localized
// install hint instead of showing the raw error.
var ErrNoPi = errors.New("pi was not found")

// DefaultTimeout bounds one call. A summary is short; a run this long means
// the provider or pi is stuck, not that the task needs more time.
const DefaultTimeout = 60 * time.Second

// Request is one one-off call.
type Request struct {
	// Path is the absolute pi executable.
	Path string
	// Dir is the working directory. It is usually the chat's workspace; with
	// no tools and no context files it only groups the run, it does not give
	// the model access to the folder.
	Dir string
	// Env is the complete child environment, usually the login-shell
	// environment. Nil inherits the app's environment.
	Env []string
	// Model is a pi model value such as "command/deepseek-v4.1-flash".
	// Empty uses pi's default model.
	Model string
	// Thinking is a pi thinking level. Empty uses the model's default.
	Thinking string
	// SystemPrompt replaces pi's coding-agent prompt. Empty keeps pi's.
	SystemPrompt string
	// Prompt is sent on stdin, so long text does not hit the argv limit.
	Prompt string
	// Timeout overrides DefaultTimeout.
	Timeout time.Duration
}

// args is the fixed "plain conversation" argument list. Tools, extensions,
// MCP, skills, context files and prompt templates are all off, and the run
// leaves no session behind.
func (r Request) args() []string {
	args := []string{
		"-p", "--no-session",
		"--no-tools", "--no-extensions", "--no-mcp",
		"--no-skills", "--no-context-files", "--no-prompt-templates",
		"--no-approve",
	}
	if system := strings.TrimSpace(r.SystemPrompt); system != "" {
		args = append(args, "--system-prompt", system)
	}
	if model := strings.TrimSpace(r.Model); model != "" {
		args = append(args, "--model", model)
	}
	if thinking := strings.TrimSpace(r.Thinking); thinking != "" {
		args = append(args, "--thinking", thinking)
	}
	return args
}

// Run executes the request and returns the trimmed final text. A failed or
// empty answer is an error carrying pi's stderr (or its exit status).
func Run(ctx context.Context, req Request) (string, error) {
	path := strings.TrimSpace(req.Path)
	if path == "" {
		return "", ErrNoPi
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return "", errors.New("empty prompt")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, req.args()...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdin = strings.NewReader(req.Prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// Do not let a stuck grandchild hold the output pipes after the direct
	// process is killed.
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("pi timed out after %s", timeout)
		}
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return "", errors.New(message)
		}
		return "", fmt.Errorf("pi failed: %w", err)
	}
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		return "", errors.New("pi returned no text")
	}
	return out, nil
}
