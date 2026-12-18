package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/terminal"
)

// SupportsTerminalResume reports whether id names a builtin agent whose native
// CLI has a resume command this app knows how to build.
func SupportsTerminalResume(id string) bool {
	switch strings.TrimSpace(id) {
	case PiID, CommandCodeID, CodexID, OpenCodeID, AgyID:
		return true
	}
	return false
}

// TerminalResumeSpec builds the command that opens sessionID in a terminal
// with the agent's own CLI. The GUI keeps its ACP process: the terminal program
// reads the agent's session store directly, so the same conversation can be
// open in both places and the user chooses which one to continue in.
//
// The CLI path comes from the resolved Environment (falling back to the launch
// spec), and PATH includes Node and the CLI's own directory so Node-based CLIs
// (pi, command-code) start from a terminal that did not inherit the app's
// login environment. For agy an enabled custom provider contributes its gateway
// variables, including the loopback bridge URL while the app is running.
func TerminalResumeSpec(spec LaunchSpec, env Environment, provider *agyprovider.Config, sessionID, dir string) (terminal.Request, error) {
	id := strings.TrimSpace(spec.ID)
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return terminal.Request{}, errors.New("agent: session has no id to resume")
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return terminal.Request{}, errors.New("agent: workspace is empty")
	}
	var command string
	var args []string
	switch id {
	case PiID:
		command = firstNonEmptyPath(env.PiPath, spec.PiPath)
		args = []string{"--session", sessionID}
	case CommandCodeID:
		command = firstNonEmptyPath(env.CommandCodePath, spec.Command)
		args = []string{"--resume", sessionID}
	case CodexID:
		// The codex ACP launch spec runs the adapter bundle and carries the CLI
		// path in CODEX_PATH, not in Command.
		command = firstNonEmptyPath(env.CodexPath, envValue(spec.Env, "CODEX_PATH"))
		args = []string{"resume", sessionID}
	case OpenCodeID:
		command = firstNonEmptyPath(env.OpenCodePath, spec.Command)
		args = []string{"--session", sessionID}
	case AgyID:
		command = firstNonEmptyPath(env.AgyPath, spec.Command)
		args = []string{"--conversation", sessionID}
	default:
		return terminal.Request{}, fmt.Errorf("agent %s: resume in terminal is not supported", spec.ID)
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return terminal.Request{}, fmt.Errorf("agent %s: CLI path was not resolved", id)
	}
	if !filepath.IsAbs(command) {
		return terminal.Request{}, fmt.Errorf("agent %s: CLI path must be absolute: %q", id, command)
	}
	command = filepath.Clean(command)
	path := firstNonEmptyPath(env.Path, envValue(env.Env, "PATH"), envValue(spec.Env, "PATH"), os.Getenv("PATH"))
	if node := firstNonEmptyPath(env.NodePath, spec.NodePath); node != "" {
		path = prependPathDirs(path, filepath.Dir(node))
	}
	path = prependPathDirs(path, filepath.Dir(command))
	request := terminal.Request{
		Dir:     dir,
		Command: command,
		Args:    args,
		Env:     []terminal.Env{{Name: "PATH", Value: path}},
	}
	if id == AgyID && provider != nil {
		variables, err := provider.Variables()
		if err != nil {
			return terminal.Request{}, fmt.Errorf("agent %s: provider: %w", id, err)
		}
		for _, variable := range variables {
			request.Env = append(request.Env, terminal.Env{Name: variable.Name, Value: variable.Value})
		}
	}
	return request, nil
}

func firstNonEmptyPath(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// prependPathDirs puts dirs in front of path without duplicating entries, so
// the terminal finds the Node and CLI versions the app resolved first.
func prependPathDirs(path string, dirs ...string) string {
	current := filepath.SplitList(path)
	seen := make(map[string]bool, len(current)+len(dirs))
	out := make([]string, 0, len(current)+len(dirs))
	for _, dir := range dirs {
		if dir == "" || dir == "." || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	for _, dir := range current {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, dir)
	}
	return strings.Join(out, string(os.PathListSeparator))
}
