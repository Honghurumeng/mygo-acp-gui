// Package terminal opens a new terminal window that runs one command.
//
// The app does not embed a terminal: it writes a short POSIX shell script and
// hands it to the system terminal application. The script removes itself
// before executing the command, so the environment it exports (for example an
// Antigravity gateway key) lives in a private temp file only until the
// terminal starts.
package terminal

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Env is one environment entry the script exports before the command starts.
type Env struct {
	Name  string
	Value string
}

// Request is one command to open in a new terminal window.
type Request struct {
	// Dir is the working directory the script enters before running Command.
	Dir string
	// Command is the absolute path of the program to run.
	Command string
	Args    []string
	// Env is exported by the script after it enters Dir.
	Env []Env
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (r Request) validate() error {
	if strings.TrimSpace(r.Dir) == "" {
		return errors.New("terminal: working directory is empty")
	}
	if !filepath.IsAbs(r.Dir) {
		return fmt.Errorf("terminal: working directory must be absolute: %q", r.Dir)
	}
	if strings.ContainsRune(r.Dir, 0) {
		return errors.New("terminal: working directory contains NUL")
	}
	info, err := os.Stat(r.Dir)
	if err != nil {
		return fmt.Errorf("terminal: working directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("terminal: working directory is not a directory: %s", r.Dir)
	}
	if strings.TrimSpace(r.Command) == "" {
		return errors.New("terminal: command is empty")
	}
	if !filepath.IsAbs(r.Command) {
		return fmt.Errorf("terminal: command must be absolute: %q", r.Command)
	}
	if strings.ContainsRune(r.Command, 0) {
		return errors.New("terminal: command contains NUL")
	}
	for _, arg := range r.Args {
		if strings.ContainsRune(arg, 0) {
			return errors.New("terminal: argument contains NUL")
		}
	}
	for _, env := range r.Env {
		if !envName.MatchString(env.Name) {
			return fmt.Errorf("terminal: invalid environment name %q", env.Name)
		}
		if strings.ContainsRune(env.Value, 0) {
			return fmt.Errorf("terminal: environment %s contains NUL", env.Name)
		}
	}
	return nil
}

// Open writes a self-removing script for r and asks the system terminal
// application to run it. The terminal process outlives this call and is not
// managed by the app.
func Open(r Request) error {
	if err := r.validate(); err != nil {
		return err
	}
	path, err := writeScript(r)
	if err != nil {
		return err
	}
	if err := launch(path); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeScript(r Request) (string, error) {
	f, err := os.CreateTemp("", "acp-gui-resume-*.command")
	if err != nil {
		return "", fmt.Errorf("terminal: create script: %w", err)
	}
	path := f.Name()
	fail := func(err error) (string, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if _, err := f.WriteString(script(r)); err != nil {
		return fail(fmt.Errorf("terminal: write script: %w", err))
	}
	if err := f.Chmod(0o700); err != nil {
		return fail(fmt.Errorf("terminal: chmod script: %w", err))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("terminal: close script: %w", err)
	}
	return path, nil
}

// script renders the shell script. It deletes itself first so the file is
// gone even if the command never starts, and unsets pi-acp's ACP extension
// gates so a terminal pi does not load the GUI-only extensions.
func script(r Request) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("rm -f \"$0\"\n")
	b.WriteString("unset PI_ACP PI_ACP_SUBAGENT_STATE\n")
	b.WriteString("cd " + quote(r.Dir) + " || exit 1\n")
	for _, env := range r.Env {
		b.WriteString("export " + env.Name + "=" + quote(env.Value) + "\n")
	}
	words := append([]string{r.Command}, r.Args...)
	b.WriteString("exec")
	for _, word := range words {
		b.WriteString(" " + quote(word))
	}
	b.WriteString("\n")
	return b.String()
}

// quote quotes one word for a POSIX shell; single quotes preserve every
// character except a single quote, which is spliced with '\''.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func launch(scriptPath string) error {
	switch runtime.GOOS {
	case "darwin":
		return launchDarwin(scriptPath)
	case "linux":
		return launchLinux(scriptPath)
	default:
		return fmt.Errorf("terminal: opening a terminal is not supported on %s", runtime.GOOS)
	}
}

func launchDarwin(scriptPath string) error {
	cmd := exec.Command("open", "-a", "Terminal", scriptPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("terminal: open Terminal: %s", msg)
		}
		return fmt.Errorf("terminal: open Terminal: %w", err)
	}
	return nil
}

var linuxTerminals = []struct {
	name string
	args []string
}{
	{"x-terminal-emulator", []string{"-e"}},
	{"gnome-terminal", []string{"--"}},
	{"konsole", []string{"-e"}},
	{"kitty", nil},
	{"alacritty", []string{"-e"}},
	{"wezterm", []string{"start", "--"}},
	{"xterm", []string{"-e"}},
}

func launchLinux(scriptPath string) error {
	candidates := make([]struct {
		name string
		args []string
	}, 0, len(linuxTerminals)+1)
	if term := strings.TrimSpace(os.Getenv("TERMINAL")); term != "" {
		args := []string{"-e"}
		base := filepath.Base(term)
		for _, known := range linuxTerminals {
			if known.name == base {
				args = known.args
				break
			}
		}
		candidates = append(candidates, struct {
			name string
			args []string
		}{term, args})
	}
	candidates = append(candidates, linuxTerminals...)
	var failures []string
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate.name)
		if err != nil {
			continue
		}
		args := append(append([]string(nil), candidate.args...), scriptPath)
		cmd := exec.Command(path, args...)
		if err := cmd.Start(); err != nil {
			failures = append(failures, candidate.name+": "+err.Error())
			continue
		}
		go func(cmd *exec.Cmd) { _ = cmd.Wait() }(cmd)
		return nil
	}
	if len(failures) > 0 {
		return fmt.Errorf("terminal: could not start a terminal: %s", strings.Join(failures, "; "))
	}
	return errors.New("terminal: no terminal emulator found")
}
