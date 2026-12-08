// Package oneshot runs one short pi prompt for a UI task.
//
// It is intentionally not an ACP client and not a session: every call starts
// `pi --mode json`, sends the prompt on stdin, asks for no tools and no
// persisted session, and reads the final assistant text and its usage from the
// JSONL stream. The model and thinking level come from the user's One-off tasks
// setting.
//
// The run uses --mode json rather than -p because a one-off call reports what it
// burned: -p prints bare text, while the json stream carries the per-message
// `usage`, `provider`, `model` and `durationMs` the usage panel books. A failed
// run still exits non-zero and still writes its diagnostics to stderr; the two
// streams stay separate, and only stdout is parsed.
package oneshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrNoPi reports a missing pi executable. The UI turns it into a localized
// install hint instead of showing the raw error.
var ErrNoPi = errors.New("pi was not found")

// DefaultTimeout bounds one call. A summary is short; a run this long means
// the provider or pi is stuck, not that the task needs more time.
const DefaultTimeout = 60 * time.Second

// waitDelay bounds pipe draining after the process exits or is canceled. The
// stdout parser must be an exec-managed Writer for this limit to apply.
const waitDelay = 2 * time.Second

// The job names a one-off call is booked under. They are stored in the
// archive's oneOffs[] rows, so they are stable values, not display text.
const (
	JobOther          = "oneoff"
	JobThoughtSummary = "thought_summary"
)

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
	// Job names what this call does, such as JobThoughtSummary. The usage
	// ledger books the run under it. Empty is JobOther.
	Job string
}

// Kind is the job name to book this call under.
func (r Request) Kind() string {
	if job := strings.TrimSpace(r.Job); job != "" {
		return job
	}
	return JobOther
}

// Tokens mirrors pi's per-message usage. Thought is pi's `reasoning`, which pi
// already counts inside Output, so Total (pi's own totalTokens) must never add
// it again.
type Tokens struct {
	Total       int
	Input       int
	Output      int
	Thought     int // pi's `reasoning`; already part of Output
	CachedRead  int
	CachedWrite int
}

// Result is one finished call: the text the UI shows plus what the run burned.
type Result struct {
	Text       string
	Provider   string
	Model      string
	DurationMs int64
	Tokens     Tokens
	Cost       float64 // pi's own cost.total, 0 when it did not report one
	// StopReason and ErrorMessage are what pi said about the turn. They are
	// not part of the ledger; RunResult uses them because --mode json reports
	// a failed turn inside the stream while still exiting 0.
	StopReason   string
	ErrorMessage string
}

// args is the fixed "plain conversation" argument list. Tools, extensions,
// MCP, skills, context files and prompt templates are all off, and the run
// leaves no session behind. --mode json is already a one-shot run, so no -p
// belongs here.
func (r Request) args() []string {
	args := []string{
		"--mode", "json", "--no-session",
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
	result, err := RunResult(ctx, req)
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// RunResult executes the request and returns the final text plus the usage the
// run reported. The stream is read line by line and only the last assistant
// message is kept, so a long turn does not grow memory: every event is one
// JSONL line, and the answer and its usage arrive in the same `message_end`.
func RunResult(ctx context.Context, req Request) (Result, error) {
	path := strings.TrimSpace(req.Path)
	if path == "" {
		return Result{}, ErrNoPi
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return Result{}, errors.New("empty prompt")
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
	var stdout eventStream
	cmd.Stdout = &stdout
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// Wait owns the stdout/stderr copying goroutines: it drains normal output
	// before returning, but closes their pipes if a descendant holds them open.
	// An external StdoutPipe reader would not be bounded by WaitDelay.
	cmd.WaitDelay = waitDelay
	configureProcess(cmd)

	if err := cmd.Start(); err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return Result{}, errors.New(message)
		}
		return Result{}, fmt.Errorf("pi failed: %w", err)
	}
	// Also clean up descendants after a normal parent exit, when CommandContext
	// may already have stopped watching the context. WaitDelay alone only
	// releases pipes; it does not terminate the processes holding them.
	defer cleanupProcess(cmd)
	runErr := cmd.Wait()
	// Wait has joined all copying goroutines, so reading the parser and stderr
	// here is race-free. Only now flush a final JSONL line without a newline.
	result := stdout.finish()

	if runErr != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Result{}, fmt.Errorf("pi timed out after %s", timeout)
		}
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return Result{}, errors.New(message)
		}
		return Result{}, fmt.Errorf("pi failed: %w", runErr)
	}
	text := strings.TrimSpace(result.Text)
	if text == "" {
		return Result{}, errors.New("pi returned no text")
	}
	// --mode json reports a failed turn inside the stream and still exits 0,
	// so the stop reason is the only signal: booking a failed run would count
	// tokens for an answer the user never got.
	if reason := strings.ToLower(result.StopReason); reason == "error" || reason == "aborted" {
		if message := strings.TrimSpace(result.ErrorMessage); message != "" {
			return Result{}, errors.New(message)
		}
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return Result{}, errors.New(message)
		}
		return Result{}, fmt.Errorf("pi stopped the turn: %s", reason)
	}
	result.Text = text
	return result, nil
}

// event is the subset of one pi JSONL line this package reads. pi emits a
// `session` header, then message_start/update/end, turn_end and agent_end;
// only `message_end` carries the answer and its usage. Keeping message as raw
// bytes means one odd field type cannot invalidate the rest of the event.
type event struct {
	Type      string          `json:"type"`
	Message   json.RawMessage `json:"message"`
	Timestamp json.RawMessage `json:"timestamp"`
}

// eventMessage is the assistant payload of a message_end. Numbers stay raw so
// a quoted number or a null is handled the same way as a real one.
type eventMessage struct {
	Role         string          `json:"role"`
	Provider     string          `json:"provider"`
	Model        string          `json:"model"`
	Content      json.RawMessage `json:"content"`
	Usage        json.RawMessage `json:"usage"`
	DurationMs   json.RawMessage `json:"durationMs"`
	Timestamp    json.RawMessage `json:"timestamp"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
}

// eventStream parses stdout in the exec-managed copying goroutine. Write only
// does in-memory work: it never waits on another reader or goroutine, so closing
// exec's pipe at WaitDelay can always release the copy. Only an unfinished line
// and the last assistant result are retained; there is no line length limit.
// finish must be called after the writer has stopped (after cmd.Wait).
type eventStream struct {
	line             []byte
	result           Result
	firstTimestampMs int64
}

func (s *eventStream) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			s.line = append(s.line, p...)
			break
		}
		line := p[:end+1]
		if len(s.line) > 0 {
			s.line = append(s.line, line...)
			line = s.line
		}
		s.readLine(line)
		s.line = nil
		p = p[end+1:]
	}
	return n, nil
}

func (s *eventStream) finish() Result {
	if len(s.line) > 0 {
		s.readLine(s.line)
		s.line = nil
	}
	return s.result
}

// Every line stands alone: noise, a truncated line or a field of the wrong
// type is skipped instead of failing the call, because one bad event must not
// lose an otherwise good answer.
func (s *eventStream) readLine(line []byte) {
	item, ok := parseEvent(line)
	if !ok {
		return
	}
	// The first timestamp of the stream is when the run began; it is the
	// fallback start for a message_end without its own duration.
	if s.firstTimestampMs == 0 {
		if at, ok := timestampOf(item); ok && at > 0 {
			s.firstTimestampMs = at
		}
	}
	if item.Type == "message_end" && strings.TrimSpace(item.Message.Role) == "assistant" {
		if text := messageText(item.Message.Content); text != "" {
			// A message without text (a tool-only turn) keeps the previous
			// answer; the usage below is still the newest one.
			s.result.Text = text
		}
		s.result.Provider = strings.TrimSpace(item.Message.Provider)
		s.result.Model = strings.TrimSpace(item.Message.Model)
		s.result.Tokens = tokensOf(item.Message.Usage)
		s.result.Cost = costOf(item.Message.Usage)
		s.result.DurationMs = durationOf(item.Message, s.firstTimestampMs)
		s.result.StopReason = strings.TrimSpace(item.Message.StopReason)
		s.result.ErrorMessage = strings.TrimSpace(item.Message.ErrorMessage)
	}
}

// readEvents consumes the same JSONL parser from a reader, including its tail.
func readEvents(r io.Reader) Result {
	var stream eventStream
	_, _ = io.Copy(&stream, r)
	return stream.finish()
}

// parsedEvent is one decoded line: its type plus the leniently decoded
// message payload.
type parsedEvent struct {
	Type    string
	Message eventMessage
	// Timestamp is the event's own timestamp, when it has one above the
	// message payload.
	Timestamp json.RawMessage
}

// parseEvent decodes one line, reporting false for noise and for a line whose
// envelope is not an event object.
func parseEvent(line []byte) (parsedEvent, bool) {
	var parsed parsedEvent
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return parsed, false
	}
	var raw event
	if json.Unmarshal(trimmed, &raw) != nil {
		return parsed, false
	}
	// The message payload is decoded separately and leniently: a bad field
	// there leaves the type and whatever else parsed intact.
	_ = json.Unmarshal(raw.Message, &parsed.Message)
	parsed.Type = raw.Type
	parsed.Timestamp = raw.Timestamp
	return parsed, true
}

// timestampOf is the millisecond stamp of one event: the message's own or the
// event envelope's.
func timestampOf(item parsedEvent) (int64, bool) {
	if at, ok := numberOf(item.Message.Timestamp); ok && at > 0 {
		return at, true
	}
	return numberOf(item.Timestamp)
}

// messageText joins the text blocks of an assistant message. pi writes content
// as an array of typed blocks; some versions write a bare string.
func messageText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) != nil {
			return ""
		}
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(trimmed, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type == "text" && block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "")
}

// tokensOf maps pi's usage onto the ledger's counters. Total is pi's own
// totalTokens; when it did not report one, the counters are summed without
// reasoning, because pi already counts reasoning inside output.
func tokensOf(raw json.RawMessage) Tokens {
	fields := objectFields(raw)
	tokens := Tokens{
		Total:       intField(fields, "totalTokens"),
		Input:       intField(fields, "input"),
		Output:      intField(fields, "output"),
		Thought:     intField(fields, "reasoning"),
		CachedRead:  intField(fields, "cacheRead"),
		CachedWrite: intField(fields, "cacheWrite"),
	}
	if tokens.Total <= 0 {
		tokens.Total = tokens.Input + tokens.Output + tokens.CachedRead + tokens.CachedWrite
	}
	return tokens
}

// costOf is pi's own cost.total for the message.
func costOf(raw json.RawMessage) float64 {
	fields := objectFields(raw)
	cost := objectFields(fields["cost"])
	value, ok := floatOf(cost["total"])
	if !ok || value < 0 {
		return 0
	}
	return value
}

// durationOf is how long the message took: pi's durationMs when present,
// otherwise the gap from the first timestamp of the stream, otherwise 0.
func durationOf(message eventMessage, firstTimestampMs int64) int64 {
	if value, ok := numberOf(message.DurationMs); ok && value >= 0 {
		return value
	}
	if at, ok := numberOf(message.Timestamp); ok && at > firstTimestampMs && firstTimestampMs > 0 {
		return at - firstTimestampMs
	}
	return 0
}

// objectFields decodes a JSON object into its raw members. A missing, null or
// non-object value yields nil, so callers read fields without checking types.
func objectFields(raw json.RawMessage) map[string]json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(trimmed, &fields) != nil {
		return nil
	}
	return fields
}

// intField is one counter, clamped to zero. A missing or non-numeric field is
// a zero counter, not an error.
func intField(fields map[string]json.RawMessage, name string) int {
	value, ok := numberOf(fields[name])
	if !ok || value < 0 {
		return 0
	}
	return int(value)
}

// numberOf reads a JSON number, including the quoted form some providers use.
func numberOf(raw json.RawMessage) (int64, bool) {
	value, ok := floatOf(raw)
	if !ok {
		return 0, false
	}
	return int64(value), true
}

// floatOf reads a JSON number or numeric string.
func floatOf(raw json.RawMessage) (float64, bool) {
	text := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if text == "" || text == "null" {
		return 0, false
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}
