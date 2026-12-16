package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// OpenCodeChildUsage is one OpenCode child session's own usage and model. It
// comes from `opencode session export --standalone <sessionId>`, which reads
// the session record the same way the CLI does for a local export. OpenCode's
// ACP child stream carries no token counters of its own.
//
// Counters follow this app's convention: reasoning is already part of Output
// (it is also kept in ThoughtTokens as a detail), so Tokens is the sum of
// Input, Output and the cache counters.
type OpenCodeChildUsage struct {
	Model            string
	Thinking         string
	Tokens           int64
	InputTokens      int64
	OutputTokens     int64
	ThoughtTokens    int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

// LoadOpenCodeChildUsage asks the configured OpenCode CLI for one child
// session's exported info. It runs `session export --standalone` in its own
// process group so it never touches the user's background service, reads only
// the leading `info` object and stops the export as soon as that is decoded.
func (s *Session) LoadOpenCodeChildUsage(ctx context.Context, sessionID, cwd string) (OpenCodeChildUsage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return OpenCodeChildUsage{}, err
	}
	if s == nil {
		return OpenCodeChildUsage{}, errors.New("session: nil session")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return OpenCodeChildUsage{}, errors.New("opencode session export: empty session id")
	}
	command := strings.TrimSpace(s.cfg.Launch.Command)
	if command == "" {
		return OpenCodeChildUsage{}, errors.New("opencode session export: missing opencode command")
	}
	if !filepath.IsAbs(command) {
		return OpenCodeChildUsage{}, fmt.Errorf("opencode session export: command must be absolute: %q", command)
	}
	if strings.TrimSpace(cwd) == "" {
		cwd = s.cfg.Workspace
	}
	if !filepath.IsAbs(cwd) {
		return OpenCodeChildUsage{}, fmt.Errorf("opencode session export: cwd must be absolute: %q", cwd)
	}

	cmd := exec.Command(command, "session", "export", "--standalone", sessionID)
	cmd.Dir = cwd
	cmd.Env = s.cfg.Launch.Env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return OpenCodeChildUsage{}, fmt.Errorf("opencode session export: %w", err)
	}
	stderr := newTailBuffer(8 * 1024)
	cmd.Stderr = stderr
	configureProcess(cmd)
	if err := cmd.Start(); err != nil {
		return OpenCodeChildUsage{}, fmt.Errorf("opencode session export: %w", err)
	}
	pid := cmd.Process.Pid

	type parseResult struct {
		usage OpenCodeChildUsage
		err   error
	}
	parsed := make(chan parseResult, 1)
	go func() {
		usage, err := parseOpenCodeSessionExport(stdout)
		parsed <- parseResult{usage: usage, err: err}
	}()

	stopGroup := func(force bool) {
		_ = signalGroup(pid, force)
	}
	waitCmd := func() error {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			return err
		case <-time.After(closeGrace):
			stopGroup(true)
			return <-done
		}
	}

	var result parseResult
	select {
	case result = <-parsed:
		// The info object is all we need; stop a still-running export so its
		// transcript tail never has to be serialized or decoded.
		stopGroup(false)
	case <-ctx.Done():
		stopGroup(false)
		select {
		case <-parsed:
		case <-time.After(closeGrace):
			stopGroup(true)
			<-parsed
		}
		_ = waitCmd()
		return OpenCodeChildUsage{}, ctx.Err()
	}
	waitErr := waitCmd()
	if result.err != nil {
		msg := result.err.Error()
		if waitErr != nil {
			msg = waitErr.Error() + ": " + msg
		}
		if tail := strings.TrimSpace(stderr.String()); tail != "" {
			msg += ": " + tail
		}
		return OpenCodeChildUsage{}, fmt.Errorf("opencode session export: %s", msg)
	}
	return result.usage, nil
}

type openCodeExportInfo struct {
	Tokens struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Model json.RawMessage `json:"model"`
}

// parseOpenCodeSessionExport decodes just the leading info object of
// `opencode session export` output. The messages array can be much larger than
// anything the subagent row needs, so it is never decoded.
func parseOpenCodeSessionExport(r io.Reader) (OpenCodeChildUsage, error) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return OpenCodeChildUsage{}, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return OpenCodeChildUsage{}, errors.New("unexpected export root")
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return OpenCodeChildUsage{}, err
		}
		key, _ := keyTok.(string)
		if key != "info" {
			if err := skipJSONValue(dec); err != nil {
				return OpenCodeChildUsage{}, err
			}
			continue
		}
		var info openCodeExportInfo
		if err := dec.Decode(&info); err != nil {
			return OpenCodeChildUsage{}, err
		}
		return openCodeUsageFromInfo(info), nil
	}
	return OpenCodeChildUsage{}, errors.New("session export has no info object")
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		for dec.More() {
			if _, err := dec.Token(); err != nil {
				return err
			}
			if err := skipJSONValue(dec); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := skipJSONValue(dec); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	}
	return nil
}

func openCodeUsageFromInfo(info openCodeExportInfo) OpenCodeChildUsage {
	input := max(info.Tokens.Input, 0)
	reasoning := max(info.Tokens.Reasoning, 0)
	output := max(info.Tokens.Output, 0) + reasoning
	cacheRead := max(info.Tokens.Cache.Read, 0)
	cacheWrite := max(info.Tokens.Cache.Write, 0)
	usage := OpenCodeChildUsage{
		Tokens:           input + output + cacheRead + cacheWrite,
		InputTokens:      input,
		OutputTokens:     output,
		ThoughtTokens:    reasoning,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
	}
	model, variant := openCodeExportModel(info.Model)
	usage.Model = model
	if variant != "" && !strings.EqualFold(variant, "default") {
		usage.Thinking = variant
	}
	return usage
}

func openCodeExportModel(raw json.RawMessage) (model, variant string) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text), ""
	}
	var obj struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return "", ""
	}
	provider := strings.TrimSpace(obj.ProviderID)
	id := strings.TrimSpace(obj.ID)
	model = id
	switch {
	case id == "":
		model = provider
	case provider == "", strings.HasPrefix(id, provider+"/"):
		model = id
	default:
		model = provider + "/" + id
	}
	return model, strings.TrimSpace(obj.Variant)
}
