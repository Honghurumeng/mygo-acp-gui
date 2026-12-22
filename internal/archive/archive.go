// Package archive stores the app's local session index.
//
// The archive is the source of truth for the sidebar's saved session list.
// It links each agent session id to the agent that owns it and keeps local UI
// state that the agent does not know about: whether the session is shown, the
// user's display name, per-turn timing and the last context-window report.
//
// The same file also keeps the usage of one-off calls (OneOffs) that ran
// outside every session, such as a thinking-block summary. They stay at the
// top level next to Sessions instead of inside a Session record because no
// agent session owns them: there is no session id, no turn number and no
// workspace to attach them to, and the session list must not grow rows for
// runs the user started from a single button.
package archive

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CurrentVersion is the schema version this build writes.
const CurrentVersion = 1

// Session is one locally archived ACP session. AgentID and SessionID identify
// the agent-side session; Cwd, Title and UpdatedAt mirror the metadata the
// agent reports. ShowName and Show are local-only, as are UserTurns and
// Subagents: the archive is what remembers the things the agent does not send
// back, namely when a turn ran, what it cost and which delegated workers it
// dispatched.
type Session struct {
	AgentID   string `json:"agentId"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
	ShowName  string `json:"showName,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	// UserTurns records when the user sent prompts. ACP history has no
	// timestamps, so the app keeps them locally by turn number.
	UserTurns []UserTurn `json:"userTurns,omitempty"`
	// Subagents records the usage of delegated child runs that reached a
	// terminal state. ID is the producer's id, which makes recording
	// idempotent: the same plan update can be replayed (live, or from
	// session/load history) without booking the same run twice. They are kept
	// apart from UserTurns because a child run is not a user turn: Number in
	// UserTurns is the visible prompt ordinal, a namespace a child does not
	// belong to, and the duplicate-by-number cleaning there would eat them.
	Subagents []SubagentTurn `json:"subagents,omitempty"`
	// Usage is the last context-window report the agent sent for this
	// session. Agents do not necessarily replay usage_update on session/load,
	// so the ring would otherwise be empty after a restart.
	Usage *Usage `json:"usage,omitempty"`
	// Tokens is the session token volume. It holds the agent's own session
	// totals when it reports them (pi's usage_update._meta) and otherwise the
	// sum of the prompt usage the app has seen.
	Tokens *Tokens `json:"tokens,omitempty"`
	// Model is the model value the session ran with when it last reported
	// usage, and by usage it is what the usage panel books this session's
	// tokens under. It is the agent's own value ("provider/model"); an agent
	// without a model select leaves it empty and the panel shows "unknown".
	Model string `json:"model,omitempty"`
	// AskQuestions keeps the user's replies to ask_question tool calls.
	// Antigravity persists them in its own conversation record, but ACP
	// session/load only replays the questions (rawInput), not the answers,
	// so the local archive is what restores the tool card after a reload.
	AskQuestions []AskQuestion `json:"askQuestions,omitempty"`
	// Show is false after the user deletes the session. The record is kept
	// so a later agent session/list cannot make it reappear.
	Show bool `json:"show"`
}

// UserTurn is the local send time and runtime of the Number-th user prompt in
// a session, counting only visible user rows and starting at 1. Number, rather
// than the slice index, keeps metadata attached to the right turn when the app
// did not see the beginning of a session.
type UserTurn struct {
	Number int    `json:"number"`
	SentAt string `json:"sentAt"`
	// DurationMs is how long the turn ran, from prompt send to prompt result.
	// Zero means the turn never finished inside this app (or predates it).
	DurationMs int64 `json:"durationMs,omitempty"`
	// Tokens is the usage this one turn reported, and Model the model it ran
	// with. They are what the usage panel sums: SentAt gives the local day, so
	// a session that spans days still splits across them. A turn without a
	// usage block leaves both empty.
	Tokens *Tokens `json:"tokens,omitempty"`
	Model  string  `json:"model,omitempty"`
	// TPS is the output-token speed pi's bundled acp-gui-tps extension reported
	// for this turn (tokens per second). Zero means the agent did not report a
	// speed; the archive keeps it so the Took row can restore the value after
	// a restart or session/load.
	TPS float64 `json:"tps,omitempty"`
}

// SubagentTurn is the usage of one delegated child run. It is its own row so
// the usage panel can book it under the child's own model without inventing a
// user turn: StartedAt gives the local day it counts for, Tokens what it burned
// and ParentTurn the user turn that dispatched it (zero when the producer did
// not report one).
type SubagentTurn struct {
	ID         string  `json:"id"`
	ParentTurn int     `json:"parentTurn,omitempty"`
	Model      string  `json:"model,omitempty"`
	Status     string  `json:"status,omitempty"`
	StartedAt  string  `json:"startedAt,omitempty"`
	DurationMs int64   `json:"durationMs,omitempty"`
	Tokens     *Tokens `json:"tokens,omitempty"`
}

// AskQuestion is the user's side of one ask_question tool call, keyed by the
// tool call id so a replayed history can attach it again. Answers stay aligned
// with the questions the agent sent; Skipped records that the user declined
// to answer.
type AskQuestion struct {
	ToolCallID string           `json:"toolCallId"`
	Answers    []QuestionAnswer `json:"answers,omitempty"`
	Skipped    bool             `json:"skipped,omitempty"`
}

// QuestionAnswer is one reply to one question: chosen option labels and/or the
// free-form text the user typed in Other.
type QuestionAnswer struct {
	Selected []string `json:"selected,omitempty"`
	Other    string   `json:"other,omitempty"`
}

// OneOff is one finished one-off (non-session) call. ID is a per-run id the
// caller generates, which keeps the ledger idempotent; Kind says which UI job
// ran ("thought_summary", ...). Model is the full "provider/model" the run
// actually used, so the usage panel books it under that model.
//
// It is not a SubagentTurn: a subagent is dispatched by a session's parent
// turn, while a one-off call runs on its own and belongs to no session at all.
type OneOff struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind,omitempty"`
	AgentID    string  `json:"agentId,omitempty"`
	Model      string  `json:"model,omitempty"`
	StartedAt  string  `json:"startedAt,omitempty"`
	DurationMs int64   `json:"durationMs,omitempty"`
	Tokens     *Tokens `json:"tokens,omitempty"`
}

// Usage mirrors the ACP usage_update payload: used and size are context-window
// tokens, Cost is the optional spend the agent reports with them. Size is zero
// when the agent knows the used tokens but not the window size.
type Usage struct {
	Used int   `json:"used"`
	Size int   `json:"size,omitempty"`
	Cost *Cost `json:"cost,omitempty"`
}

// Cost is the monetary cost carried by usage_update.
type Cost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// Tokens is the accumulated prompt volume of one session. Input excludes the
// cache counters, matching ACP's per-turn Usage fields; Total is their sum
// plus thought tokens where the agent counted them.
type Tokens struct {
	Total       int `json:"total,omitempty"`
	Input       int `json:"input,omitempty"`
	Output      int `json:"output,omitempty"`
	Thought     int `json:"thought,omitempty"`
	CachedRead  int `json:"cachedRead,omitempty"`
	CachedWrite int `json:"cachedWrite,omitempty"`
}

// File is the on-disk archive document. Sessions is the saved session list;
// OneOffs holds the calls that ran outside every session, so it lives beside
// Sessions rather than inside one of them.
type File struct {
	Version  int       `json:"version"`
	Sessions []Session `json:"sessions"`
	OneOffs  []OneOff  `json:"oneOffs,omitempty"`
}

// Store reads and writes one archive file. A nil Store or an empty path is a
// no-op, which keeps tests and portable runs free of side effects.
type Store struct {
	mu   sync.Mutex
	path string
}

// Open returns a store for path. The file is not read until Load.
func Open(path string) *Store {
	return &Store{path: strings.TrimSpace(path)}
}

// Path is the archive file location. It is empty when persistence is off.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load reads the archive. A missing file is not an error: it returns an empty
// archive at the current version. Invalid individual rows are dropped with a
// warning so one bad record cannot hide the rest.
func (s *Store) Load() (File, error) {
	if s == nil || s.path == "" {
		return File{Version: CurrentVersion}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file := File{Version: CurrentVersion}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return file, nil
		}
		return file, fmt.Errorf("archive: read %s: %w", s.path, err)
	}
	return decode(data)
}

// Save writes the archive atomically. Parent directories are created as needed
// and the file is mode 0600 because it records local paths and session ids.
func (s *Store) Save(file File) error {
	if s == nil || s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if file.Version <= 0 {
		file.Version = CurrentVersion
	}
	if file.Sessions == nil {
		file.Sessions = []Session{}
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("archive: encode: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("archive: create data directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".sessions-*.json")
	if err != nil {
		return fmt.Errorf("archive: create temporary file: %w", err)
	}
	name := tmp.Name()
	remove := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		remove()
		return fmt.Errorf("archive: write temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		remove()
		return fmt.Errorf("archive: sync temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("archive: close temporary file: %w", err)
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("archive: chmod temporary file: %w", err)
	}
	if err := os.Rename(name, s.path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("archive: replace %s: %w", s.path, err)
	}
	return nil
}

type rawFile struct {
	Version  int          `json:"version"`
	Sessions []rawSession `json:"sessions"`
	OneOffs  []OneOff     `json:"oneOffs"`
}

type rawSession struct {
	AgentID   string         `json:"agentId"`
	SessionID string         `json:"sessionId"`
	Cwd       string         `json:"cwd"`
	Title     string         `json:"title"`
	ShowName  string         `json:"showName"`
	CreatedAt string         `json:"createdAt"`
	UpdatedAt string         `json:"updatedAt"`
	UserTurns []UserTurn     `json:"userTurns"`
	Subagents []SubagentTurn `json:"subagents"`
	Usage     *Usage         `json:"usage"`
	Tokens    *Tokens        `json:"tokens"`
	Model     string         `json:"model"`
	// AskQuestions stores user replies that ACP history does not replay.
	AskQuestions []AskQuestion `json:"askQuestions"`
	// Missing show on an older record means visible.
	Show *bool `json:"show"`
}

func decode(data []byte) (File, error) {
	file := File{Version: CurrentVersion}
	var raw rawFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return file, fmt.Errorf("archive: invalid JSON: %w", err)
	}

	var problems []error
	if raw.Version > CurrentVersion {
		problems = append(problems, fmt.Errorf("archive: version %d is newer than %d; unknown fields are ignored", raw.Version, CurrentVersion))
	}
	seen := make(map[string]bool, len(raw.Sessions))
	for i, item := range raw.Sessions {
		agentID := strings.TrimSpace(item.AgentID)
		sessionID := strings.TrimSpace(item.SessionID)
		if agentID == "" || sessionID == "" {
			problems = append(problems, fmt.Errorf("archive: ignoring session %d without agentId/sessionId", i))
			continue
		}
		key := agentID + "\x00" + sessionID
		if seen[key] {
			problems = append(problems, fmt.Errorf("archive: ignoring duplicate session %s for %s", sessionID, agentID))
			continue
		}
		seen[key] = true

		show := true
		if item.Show != nil {
			show = *item.Show
		}
		record := Session{
			AgentID:      agentID,
			SessionID:    sessionID,
			Cwd:          cleanPath(item.Cwd),
			Title:        strings.TrimSpace(item.Title),
			ShowName:     strings.TrimSpace(item.ShowName),
			CreatedAt:    strings.TrimSpace(item.CreatedAt),
			UpdatedAt:    strings.TrimSpace(item.UpdatedAt),
			UserTurns:    cleanUserTurns(item.UserTurns),
			Subagents:    cleanSubagents(item.Subagents),
			Usage:        cleanUsage(item.Usage),
			Tokens:       cleanTokens(item.Tokens),
			Model:        strings.TrimSpace(item.Model),
			AskQuestions: cleanAskQuestions(item.AskQuestions),
			Show:         show,
		}
		file.Sessions = append(file.Sessions, record)
	}
	file.OneOffs = cleanOneOffs(raw.OneOffs)
	return file, errors.Join(problems...)
}

// cleanUserTurns drops incomplete or duplicate entries. A duplicate number
// keeps the first entry, matching the send-order append this package writes.
func cleanUserTurns(turns []UserTurn) []UserTurn {
	if len(turns) == 0 {
		return nil
	}
	out := make([]UserTurn, 0, len(turns))
	seen := make(map[int]bool, len(turns))
	for _, turn := range turns {
		at := strings.TrimSpace(turn.SentAt)
		if turn.Number <= 0 || at == "" || seen[turn.Number] {
			continue
		}
		seen[turn.Number] = true
		duration := turn.DurationMs
		if duration < 0 {
			duration = 0
		}
		tps := turn.TPS
		if tps < 0 || math.IsNaN(tps) || math.IsInf(tps, 0) {
			tps = 0
		}
		out = append(out, UserTurn{
			Number:     turn.Number,
			SentAt:     at,
			DurationMs: duration,
			Tokens:     cleanTokens(turn.Tokens),
			Model:      strings.TrimSpace(turn.Model),
			TPS:        tps,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cleanSubagents drops child runs without an id or without a usable token
// report, keys them by the producer's id (a replayed plan update must not book
// the same run twice) and clamps corrupt fields. The first entry of an id wins,
// matching the monotonic plan updates the UI writes from.
func cleanSubagents(subagents []SubagentTurn) []SubagentTurn {
	if len(subagents) == 0 {
		return nil
	}
	out := make([]SubagentTurn, 0, len(subagents))
	seen := make(map[string]bool, len(subagents))
	for _, sub := range subagents {
		id := strings.TrimSpace(sub.ID)
		if id == "" || seen[id] {
			continue
		}
		tokens := cleanTokens(sub.Tokens)
		if tokens == nil {
			continue
		}
		seen[id] = true
		duration := sub.DurationMs
		if duration < 0 {
			duration = 0
		}
		parentTurn := sub.ParentTurn
		if parentTurn < 0 {
			parentTurn = 0
		}
		out = append(out, SubagentTurn{
			ID:         id,
			ParentTurn: parentTurn,
			Model:      strings.TrimSpace(sub.Model),
			Status:     strings.TrimSpace(sub.Status),
			StartedAt:  strings.TrimSpace(sub.StartedAt),
			DurationMs: duration,
			Tokens:     tokens,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cleanAskQuestions drops empty or duplicate tool-call ids and trims the
// recorded labels and free-form answers. The first entry of an id wins.
func cleanAskQuestions(items []AskQuestion) []AskQuestion {
	if len(items) == 0 {
		return nil
	}
	out := make([]AskQuestion, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ToolCallID)
		if id == "" || seen[id] {
			continue
		}
		var answers []QuestionAnswer
		if !item.Skipped {
			answers = cleanQuestionAnswers(item.Answers)
			if len(answers) == 0 {
				continue
			}
		}
		seen[id] = true
		out = append(out, AskQuestion{ToolCallID: id, Answers: answers, Skipped: item.Skipped})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cleanQuestionAnswers(answers []QuestionAnswer) []QuestionAnswer {
	if len(answers) == 0 {
		return nil
	}
	out := make([]QuestionAnswer, len(answers))
	filled := false
	for i, answer := range answers {
		var selected []string
		seen := make(map[string]bool, len(answer.Selected))
		for _, label := range answer.Selected {
			label = strings.TrimSpace(label)
			if label == "" || seen[label] {
				continue
			}
			seen[label] = true
			selected = append(selected, label)
		}
		other := strings.TrimSpace(answer.Other)
		if len(selected) > 0 || other != "" {
			filled = true
		}
		out[i] = QuestionAnswer{Selected: selected, Other: other}
	}
	if !filled {
		return nil
	}
	return out
}

// cleanOneOffs drops one-off rows without an id or without a usable token
// report, keys them by the caller's run id (a retried save must not book the
// same call twice) and clamps corrupt fields. The first entry of an id wins.
// A row without tokens is useless to the usage panel, which is the only reader.
func cleanOneOffs(oneOffs []OneOff) []OneOff {
	if len(oneOffs) == 0 {
		return nil
	}
	out := make([]OneOff, 0, len(oneOffs))
	seen := make(map[string]bool, len(oneOffs))
	for _, off := range oneOffs {
		id := strings.TrimSpace(off.ID)
		if id == "" || seen[id] {
			continue
		}
		tokens := cleanTokens(off.Tokens)
		if tokens == nil {
			continue
		}
		seen[id] = true
		duration := off.DurationMs
		if duration < 0 {
			duration = 0
		}
		out = append(out, OneOff{
			ID:         id,
			Kind:       strings.TrimSpace(off.Kind),
			AgentID:    strings.TrimSpace(off.AgentID),
			Model:      strings.TrimSpace(off.Model),
			StartedAt:  strings.TrimSpace(off.StartedAt),
			DurationMs: duration,
			Tokens:     tokens,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cleanUsage drops a report with no usable numbers and clamps corrupt values
// to zero. An all-zero report is omitted rather than stored as a real answer.
func cleanUsage(usage *Usage) *Usage {
	if usage == nil {
		return nil
	}
	used := usage.Used
	if used < 0 {
		used = 0
	}
	size := usage.Size
	if size < 0 {
		size = 0
	}
	out := &Usage{Used: used, Size: size}
	if cost := usage.Cost; cost != nil && cost.Amount > 0 && !math.IsInf(cost.Amount, 0) && !math.IsNaN(cost.Amount) {
		currency := strings.TrimSpace(cost.Currency)
		if currency == "" {
			currency = "USD"
		}
		out.Cost = &Cost{Amount: cost.Amount, Currency: currency}
	}
	if out.Used == 0 && out.Size == 0 && out.Cost == nil {
		return nil
	}
	return out
}

// cleanTokens clamps negative counters and drops a report whose counters are
// all zero. An all-zero sum is omitted rather than stored as a real answer.
func cleanTokens(tokens *Tokens) *Tokens {
	if tokens == nil {
		return nil
	}
	out := &Tokens{
		Total:       max(tokens.Total, 0),
		Input:       max(tokens.Input, 0),
		Output:      max(tokens.Output, 0),
		Thought:     max(tokens.Thought, 0),
		CachedRead:  max(tokens.CachedRead, 0),
		CachedWrite: max(tokens.CachedWrite, 0),
	}
	if out.Total == 0 && out.Input == 0 && out.Output == 0 && out.Thought == 0 &&
		out.CachedRead == 0 && out.CachedWrite == 0 {
		return nil
	}
	return out
}

func cleanPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		return path
	}
	return filepath.Clean(path)
}
