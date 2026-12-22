package ui

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/oneshot"
	"github.com/reed/acp-gui/internal/session"
)

const archiveFileName = "sessions.json"

// loadSessionArchive opens the local session index and installs its rows in
// the sidebar. The archive is read before any agent process starts, so the
// saved list is available even when discovery is slow or an agent is missing.
func (a *App) loadSessionArchive(dataDir string) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir != "" {
		a.archive = archive.Open(filepath.Join(dataDir, archiveFileName))
	}
	a.loadArchive()
}

func (a *App) loadArchive() {
	a.invalidateUsage()
	if a.archive == nil {
		a.syncArchiveRows()
		return
	}
	file, err := a.archive.Load()
	if err != nil {
		a.SavedError = err.Error()
	}
	a.Archived = append([]archive.Session(nil), file.Sessions...)
	a.ArchivedOneOffs = append([]archive.OneOff(nil), file.OneOffs...)
	if a.sanitizeArchiveTitles() {
		a.saveArchive()
	}
	a.syncArchiveRows()
}

// sanitizeArchiveTitles rewrites titles saved by older versions that used the
// first user message verbatim or kept more than maxSessionTitleRunes. Those
// sessions are often just a clipboard image path, which would otherwise flash
// in the sidebar before session/list replaces it. It reports whether the
// archive changed.
func (a *App) sanitizeArchiveTitles() bool {
	changed := false
	for i := range a.Archived {
		title := a.Archived[i].Title
		if cleaned := cleanSessionTitle(title); cleaned != strings.TrimSpace(title) {
			a.Archived[i].Title = cleaned
			changed = true
		}
		name := a.Archived[i].ShowName
		if cleaned := limitSessionTitle(name); cleaned != strings.TrimSpace(name) {
			a.Archived[i].ShowName = cleaned
			changed = true
		}
	}
	return changed
}

// syncArchiveRows rebuilds the sidebar rows from the local archive. It is the
// only place that turns archive records into savedSession values.
func (a *App) syncArchiveRows() {
	rows := make([]savedSession, 0, len(a.Archived))
	for _, record := range a.Archived {
		if strings.TrimSpace(record.SessionID) == "" {
			continue
		}
		cwd := strings.TrimSpace(record.Cwd)
		rows = append(rows, savedSession{
			SessionSummary: acp.SessionSummary{
				SessionID: record.SessionID,
				Cwd:       cwd,
				Title:     cleanSessionTitle(record.Title),
				UpdatedAt: strings.TrimSpace(record.UpdatedAt),
			},
			AgentID:   strings.TrimSpace(record.AgentID),
			ShowName:  strings.TrimSpace(record.ShowName),
			Show:      record.Show,
			archived:  true,
			workspace: canonicalWorkspace(cwd),
		})
	}
	a.SavedSessions = sortSavedSessions(rows)
}

func (a *App) archiveIndex(agentID, sessionID string) int {
	for i, record := range a.Archived {
		if record.AgentID == agentID && record.SessionID == sessionID {
			return i
		}
	}
	return -1
}

func (a *App) saveArchive() {
	a.invalidateUsage()
	if a.archive == nil {
		return
	}
	file := archive.File{
		Version:  archive.CurrentVersion,
		Sessions: append([]archive.Session(nil), a.Archived...),
		OneOffs:  append([]archive.OneOff(nil), a.ArchivedOneOffs...),
	}
	if err := a.archive.Save(file); err != nil {
		a.SavedError = err.Error()
		return
	}
	// A successful write replaces a corrupt/missing archive, so an earlier
	// archive read/write warning no longer applies.
	if strings.HasPrefix(a.SavedError, "archive:") {
		a.SavedError = ""
	}
}

func archiveNow() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// recordUserTurnSent stores the local send time of one user prompt. ACP
// history carries no timestamps, so this list is what lets Jump show times
// after a restart. number is the visible user-turn ordinal at send time.
func (a *App) recordUserTurnSent(chat *Chat, number int, sentAt time.Time) {
	if chat == nil || number <= 0 || sentAt.IsZero() {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	record := &a.Archived[index]
	stamp := sentAt.UTC().Format(time.RFC3339Nano)
	for i := range record.UserTurns {
		if record.UserTurns[i].Number == number {
			record.UserTurns[i].SentAt = stamp
			a.saveArchive()
			return
		}
	}
	record.UserTurns = append(record.UserTurns, archive.UserTurn{Number: number, SentAt: stamp})
	a.saveArchive()
}

// recordUserTurnUsage stores the usage one finished turn reported, tagged with
// the model it ran with. The row recordUserTurnSent created carries it, so a
// session keeps per-turn usage and the usage panel can sum it by day and
// model. A turn that reported no usage is left without Tokens.
func (a *App) recordUserTurnUsage(chat *Chat, number int, turn acp.PromptUsage, model string) {
	if chat == nil || number <= 0 {
		return
	}
	tokens := turnTokensArchive(turn)
	if tokens == nil {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	record := &a.Archived[index]
	for i := range record.UserTurns {
		if record.UserTurns[i].Number != number {
			continue
		}
		record.UserTurns[i].Tokens = tokens
		record.UserTurns[i].Model = strings.TrimSpace(model)
		a.saveArchive()
		return
	}
}

// recordSubagentUsages books the token usage of every delegated child run that
// reached a terminal state into the session's subagents list, where the usage
// panel sums it under the child's own model. It is called before
// trackAgentStarts, which forgets the local start stamp of a row as soon as it
// finishes; after that the only date left would be "now".
//
// A child run has no user-turn ordinal: UserTurn.Number counts visible prompts,
// and cleanUserTurns drops duplicate numbers, so storing a child there would
// both invent a turn and lose the row. ID is the producer's id, which makes the
// call idempotent: the same plan update arrives live and again when
// session/load replays the history, and only the first one books the run.
func (a *App) recordSubagentUsages(chat *Chat) {
	if chat == nil {
		return
	}
	entries := chat.agentEntries()
	if len(entries) == 0 {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	record := &a.Archived[index]
	known := make(map[string]int, len(record.Subagents))
	for i, sub := range record.Subagents {
		known[sub.ID] = i
	}
	changed := false
	for _, entry := range entries {
		if !entry.IsAgent() || entry.Agent == nil {
			continue
		}
		status := planAgentState(entry)
		// A running or queued worker has no final numbers yet; pi reports them
		// with the terminal record only, and OpenCode children are fetched at
		// the terminal transition or during history hydration.
		if status == "in_progress" || entry.Agent.Tokens <= 0 {
			continue
		}
		id := strings.TrimSpace(entry.Agent.ID)
		if id == "" {
			continue
		}
		tokens := subagentTokensArchive(entry.Agent)
		if tokens == nil {
			continue
		}
		row := archive.SubagentTurn{
			ID:         id,
			ParentTurn: int(max(entry.Agent.ParentTurn, 0)),
			Model:      planAgentModelValue(*entry.Agent),
			Status:     status,
			DurationMs: max(entry.Agent.DurationMS, 0),
			Tokens:     tokens,
		}
		if at, ok := known[id]; ok {
			current := &record.Subagents[at]
			row.StartedAt = strings.TrimSpace(current.StartedAt)
			if row.StartedAt == "" {
				row.StartedAt = a.subagentStartedAt(chat, record, entry)
			}
			if subagentTurnEqual(*current, row) {
				continue
			}
			*current = row
		} else {
			row.StartedAt = a.subagentStartedAt(chat, record, entry)
			known[id] = len(record.Subagents)
			record.Subagents = append(record.Subagents, row)
		}
		changed = true
	}
	if !changed {
		return
	}
	a.saveArchive()
}

// subagentTurnEqual compares two archived child rows field by field so an
// idempotent plan/replay update does not cause a save, while an OpenCode
// child's later follow-up can refresh its cumulative counters under the same
// session id.
func subagentTurnEqual(left, right archive.SubagentTurn) bool {
	if left.ID != right.ID || left.ParentTurn != right.ParentTurn ||
		left.Model != right.Model || left.Status != right.Status ||
		left.StartedAt != right.StartedAt || left.DurationMs != right.DurationMs {
		return false
	}
	if left.Tokens == nil || right.Tokens == nil {
		return left.Tokens == right.Tokens
	}
	return *left.Tokens == *right.Tokens
}

// subagentStartedAt is the local time a child run counts for: the send time of
// the parent turn that dispatched it, else the moment this app saw the row
// start, else now. A plan update carries only durationMs, so the parent turn is
// the most honest day for a run replayed from history.
func (a *App) subagentStartedAt(chat *Chat, record *archive.Session, entry session.PlanEntry) string {
	if entry.Agent != nil && entry.Agent.ParentTurn > 0 {
		for _, turn := range record.UserTurns {
			if turn.Number == int(entry.Agent.ParentTurn) && strings.TrimSpace(turn.SentAt) != "" {
				return strings.TrimSpace(turn.SentAt)
			}
		}
	}
	if started := chat.agentStarts[planAgentKey(entry)]; !started.IsZero() {
		return started.UTC().Format(time.RFC3339Nano)
	}
	return archiveNow()
}

// subagentTokensArchive keeps the counters a finished child reported. It uses
// the same rounding as turnTokensArchive: an agent that only knows the total
// gets the parts summed instead, and a report with nothing in it is dropped.
func subagentTokensArchive(agent *session.PlanAgent) *archive.Tokens {
	if agent == nil {
		return nil
	}
	tokens := &archive.Tokens{
		Total:       int(max(agent.Tokens, 0)),
		Input:       int(max(agent.InputTokens, 0)),
		Output:      int(max(agent.OutputTokens, 0)),
		Thought:     int(max(agent.ThoughtTokens, 0)),
		CachedRead:  int(max(agent.CacheReadTokens, 0)),
		CachedWrite: int(max(agent.CacheWriteTokens, 0)),
	}
	if tokens.Total == 0 {
		tokens.Total = tokens.Input + tokens.Output + tokens.CachedRead + tokens.CachedWrite
	}
	if tokens.Total == 0 && tokens.Input == 0 && tokens.Output == 0 && tokens.Thought == 0 &&
		tokens.CachedRead == 0 && tokens.CachedWrite == 0 {
		return nil
	}
	return tokens
}

// planAgentModelValue is the child's model as a full "provider/model" value,
// the same shape user turns are booked under. The Agents row appends the
// reasoning effort for display; the ledger must not, because the effort is not
// part of the model the price is keyed on.
func planAgentModelValue(agent session.PlanAgent) string {
	provider := strings.TrimSpace(agent.Provider)
	model := strings.TrimSpace(agent.Model)
	switch {
	case model == "":
		return provider
	case provider == "", strings.HasPrefix(model, provider+"/"):
		return model
	default:
		return provider + "/" + model
	}
}

// turnTokensArchive keeps the counters a turn reported; all-zero is no usage.
// It also serves a one-off call: recordOneOff maps oneshot.Tokens through the
// same rules, so an agent that only knows the total gets the parts summed.
func turnTokensArchive(turn acp.PromptUsage) *archive.Tokens {
	tokens := &archive.Tokens{
		Total:       max(turn.TotalTokens, 0),
		Input:       max(turn.InputTokens, 0),
		Output:      max(turn.OutputTokens, 0),
		Thought:     max(turn.ThoughtTokens, 0),
		CachedRead:  max(turn.CachedReadTokens, 0),
		CachedWrite: max(turn.CachedWriteTokens, 0),
	}
	if tokens.Total == 0 {
		tokens.Total = tokens.Input + tokens.Output + tokens.CachedRead + tokens.CachedWrite
	}
	if tokens.Total == 0 && tokens.Input == 0 && tokens.Output == 0 && tokens.Thought == 0 &&
		tokens.CachedRead == 0 && tokens.CachedWrite == 0 {
		return nil
	}
	return tokens
}

// recordUserTurnDuration stores how long one user prompt took. It updates the
// entry recordUserTurnSent created, so sessions.json keeps one row per turn.
func (a *App) recordUserTurnDuration(chat *Chat, number int, elapsed time.Duration) {
	if chat == nil || number <= 0 || elapsed <= 0 {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	ms := elapsed.Milliseconds()
	if ms <= 0 {
		return
	}
	record := &a.Archived[index]
	for i := range record.UserTurns {
		if record.UserTurns[i].Number != number {
			continue
		}
		if record.UserTurns[i].DurationMs == ms {
			return
		}
		record.UserTurns[i].DurationMs = ms
		a.saveArchive()
		return
	}
}

// recordUserTurnTPS stores the final output-token speed pi's extension
// reported for one user prompt. It updates the same archive row as the
// runtime, so the Took row keeps its speed after a restart or session/load.
func (a *App) recordUserTurnTPS(chat *Chat, number int, tps float64) {
	if chat == nil || number <= 0 || !validTPS(tps) || tps <= 0 {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	record := &a.Archived[index]
	for i := range record.UserTurns {
		if record.UserTurns[i].Number != number {
			continue
		}
		if record.UserTurns[i].TPS == tps {
			return
		}
		record.UserTurns[i].TPS = tps
		a.saveArchive()
		return
	}
}

// replayTurn is the locally known timing of one user turn, used to restore
// timestamps and runtime captions after session/load replays the history.
type replayTurn struct {
	sentAt  time.Time
	elapsed time.Duration
	tps     float64
}

// applyReplayTimes attaches locally recorded send times and runtimes to
// replayed history. Timestamps are matched by user-turn number, so prompts
// sent outside this app stay unknown instead of borrowing a neighbour's
// metadata. The returned map is keyed by user-turn number and carries each
// prompt's start time and runtime, so applyReplayDurations can close the turn
// with the same caption a live turn gets.
func (a *App) applyReplayTimes(chat *Chat) map[int]replayTurn {
	if chat == nil {
		return nil
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return nil
	}
	records := a.Archived[index].UserTurns
	if len(records) == 0 {
		return nil
	}
	turns := make(map[int]replayTurn, len(records))
	for _, turn := range records {
		if turn.Number <= 0 {
			continue
		}
		parsed := replayTurn{}
		if turn.SentAt != "" {
			if at, err := time.Parse(time.RFC3339Nano, turn.SentAt); err == nil {
				parsed.sentAt = at
			}
		}
		if turn.DurationMs > 0 {
			parsed.elapsed = time.Duration(turn.DurationMs) * time.Millisecond
		}
		if validTPS(turn.TPS) && turn.TPS > 0 {
			parsed.tps = turn.TPS
		}
		if parsed.sentAt.IsZero() && parsed.elapsed <= 0 && parsed.tps <= 0 {
			continue
		}
		turns[turn.Number] = parsed
	}
	if len(turns) == 0 {
		return nil
	}
	runtimes := make(map[int]replayTurn, len(turns))
	number := 0
	for _, message := range chat.Messages {
		if message.Role != RoleUser {
			continue
		}
		number++
		turn, ok := turns[number]
		if !ok {
			continue
		}
		if message.SentAt.IsZero() && !turn.sentAt.IsZero() {
			message.SentAt = turn.sentAt
		}
		if turn.elapsed > 0 {
			// The agent's own replay timestamp (pi) is more specific than the
			// archive's, so the closing row counts from whichever time the user
			// prompt ended up showing.
			if !message.SentAt.IsZero() {
				turn.sentAt = message.SentAt
			}
			runtimes[number] = turn
		}
	}
	if len(runtimes) == 0 {
		return nil
	}
	return runtimes
}

// replayDoneAt is when a replayed turn closed: the prompt's start plus the
// archived runtime. An unknown start leaves the row without a clock time.
func replayDoneAt(turn replayTurn) time.Time {
	if turn.sentAt.IsZero() || turn.elapsed <= 0 {
		return time.Time{}
	}
	return turn.sentAt.Add(turn.elapsed)
}

// applyReplayDurations inserts the runtime caption after each replayed turn,
// just before the next user row and at the end of the history. Live turns add
// the same row from applyPromptResult.
func (a *App) applyReplayDurations(chat *Chat, runtimes map[int]replayTurn) {
	if chat == nil || len(runtimes) == 0 {
		return
	}
	summary := func(number int) *Message {
		turn, ok := runtimes[number]
		if !ok {
			return nil
		}
		return a.newTurnSummary(turn.elapsed, replayDoneAt(turn), turn.tps)
	}
	out := make([]*Message, 0, len(chat.Messages)+len(runtimes))
	number := 0
	for _, message := range chat.Messages {
		if message.Role == RoleUser {
			if row := summary(number); row != nil {
				out = append(out, row)
			}
			number++
		}
		out = append(out, message)
	}
	if row := summary(number); row != nil {
		out = append(out, row)
	}
	chat.Messages = out
}

func cleanArchivePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return path
}

// rememberArchivedSession records a session that was just created or loaded.
// Existing ShowName and soft-delete state are preserved.
func (a *App) rememberArchivedSession(chat *Chat) {
	if chat == nil {
		return
	}
	agentID := strings.TrimSpace(chat.Agent.ID)
	sessionID := strings.TrimSpace(chat.Info.SessionID)
	title := strings.TrimSpace(chat.Info.Title)
	// A new record can take the UI title as a fallback. For an existing one,
	// chat.Title may be the local ShowName and must not replace the agent
	// title stored in the archive.
	if title == "" && agentID != "" && sessionID != "" && a.archiveIndex(agentID, sessionID) < 0 {
		title = strings.TrimSpace(chat.Title)
	}
	title = cleanSessionTitle(title)
	a.activateArchivedSession(agentID, sessionID, chat.Workspace, title)
}

func (a *App) activateArchivedSession(agentID, sessionID, cwd, title string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	now := archiveNow()
	cwd = cleanArchivePath(cwd)
	title = cleanSessionTitle(title)
	if index := a.archiveIndex(agentID, sessionID); index >= 0 {
		record := &a.Archived[index]
		if cwd != "" {
			record.Cwd = cwd
		}
		if title != "" {
			record.Title = title
		}
		if record.CreatedAt == "" {
			record.CreatedAt = now
		}
		record.UpdatedAt = now
		// Opening a hidden row restores it.
		record.Show = true
	} else {
		a.Archived = append(a.Archived, archive.Session{
			AgentID:   agentID,
			SessionID: sessionID,
			Cwd:       cwd,
			Title:     title,
			CreatedAt: now,
			UpdatedAt: now,
			Show:      true,
		})
	}
	a.saveArchive()
	a.syncArchiveRows()
}

// mergeArchivedSessions imports metadata from the agent's session/list. It
// never changes Show or ShowName, so a deleted or renamed session cannot be
// resurrected by a refresh.
func (a *App) mergeArchivedSessions(agentID string, sessions []acp.SessionSummary) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return
	}
	now := archiveNow()
	for _, item := range sessions {
		sessionID := strings.TrimSpace(item.SessionID)
		if sessionID == "" {
			continue
		}
		// OpenCode's session/list returns child (subagent) sessions beside
		// top-level ones; they belong to their parent's Agents tray, not to
		// the sidebar as separate conversations. Older builds imported them
		// before recognizing the marker, so drop any stale archive row.
		if item.IsOpenCodeChild() {
			if index := a.archiveIndex(agentID, sessionID); index >= 0 {
				a.Archived = append(a.Archived[:index], a.Archived[index+1:]...)
			}
			continue
		}
		cwd := cleanArchivePath(item.Cwd)
		// Only sessions from workspaces the user added belong in the sidebar.
		// Import must never create workspace groups on its own.
		if cwd != "" && !a.workspaceKnown(cwd) {
			continue
		}
		title := cleanSessionTitle(item.Title)
		updatedAt := strings.TrimSpace(item.UpdatedAt)
		if index := a.archiveIndex(agentID, sessionID); index >= 0 {
			record := &a.Archived[index]
			if cwd != "" {
				record.Cwd = cwd
			}
			// An attachment-only fallback must not replace a more specific
			// title an earlier sync or this app already stored.
			if title != "" && !(title == imageSessionTitle && record.Title != "" && record.Title != imageSessionTitle) {
				record.Title = title
			}
			if updatedAt != "" {
				incoming := savedUpdatedAt(acp.SessionSummary{UpdatedAt: updatedAt})
				current := savedUpdatedAt(acp.SessionSummary{UpdatedAt: record.UpdatedAt})
				if current.IsZero() || incoming.After(current) {
					record.UpdatedAt = updatedAt
				}
			}
			if record.CreatedAt == "" {
				record.CreatedAt = now
			}
			continue
		}
		if updatedAt == "" {
			updatedAt = now
		}
		a.Archived = append(a.Archived, archive.Session{
			AgentID:   agentID,
			SessionID: sessionID,
			Cwd:       cwd,
			Title:     title,
			CreatedAt: now,
			UpdatedAt: updatedAt,
			Show:      true,
		})
	}
	a.saveArchive()
	a.syncArchiveRows()
}

// setArchivedUsage mirrors the latest usage_update into the archive. Agents do
// not replay usage on session/load, so this local copy is what keeps the
// context ring meaningful after a restart. When the update also carried the
// agent's session token totals, those replace the archived tokens in the same
// write. It only updates an existing record; usage never creates a sidebar row
// on its own.
func (a *App) setArchivedUsage(chat *Chat) {
	if chat == nil || chat.Usage == nil {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	record := &a.Archived[index]
	record.Usage = usageToArchive(chat.Usage)
	if chat.Tokens != nil {
		record.Tokens = tokensToArchive(chat.Tokens)
	}
	if model := chatUsageModel(chat); model != "" {
		record.Model = model
	}
	a.saveArchive()
}

// archivedUsage is the last context-window report stored for a session, or
// nil when the agent never reported one inside this app.
func (a *App) archivedUsage(agentID, sessionID string) *acp.Usage {
	index := a.archiveIndex(strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	if index < 0 {
		return nil
	}
	return usageFromArchive(a.Archived[index].Usage)
}

// rememberAskQuestionReply stores the user's reply to one ask_question call.
// ACP session/load replays the tool call and its questions but never the
// answer, so this local copy restores the tool card after a restart or reload.
func (a *App) rememberAskQuestionReply(chat *Chat, toolCallID string, answer *ToolQuestionAnswer) {
	if chat == nil || answer == nil {
		return
	}
	toolCallID = strings.TrimSpace(toolCallID)
	if toolCallID == "" {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	entry := archive.AskQuestion{ToolCallID: toolCallID, Skipped: answer.Skipped}
	if !answer.Skipped {
		for _, reply := range answer.Replies {
			entry.Answers = append(entry.Answers, archive.QuestionAnswer{
				Selected: append([]string(nil), reply.Selected...),
				Other:    strings.TrimSpace(reply.Other),
			})
		}
	}
	record := &a.Archived[index]
	for i := range record.AskQuestions {
		if record.AskQuestions[i].ToolCallID == toolCallID {
			record.AskQuestions[i] = entry
			a.saveArchive()
			return
		}
	}
	record.AskQuestions = append(record.AskQuestions, entry)
	a.saveArchive()
}

// archivedAskQuestionReply returns the locally stored reply for one
// ask_question tool call, or nil when none was recorded.
func (a *App) archivedAskQuestionReply(agentID, sessionID, toolCallID string) *ToolQuestionAnswer {
	toolCallID = strings.TrimSpace(toolCallID)
	if toolCallID == "" {
		return nil
	}
	index := a.archiveIndex(strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	if index < 0 {
		return nil
	}
	for _, item := range a.Archived[index].AskQuestions {
		if item.ToolCallID != toolCallID {
			continue
		}
		answer := &ToolQuestionAnswer{Skipped: item.Skipped}
		for _, reply := range item.Answers {
			answer.Replies = append(answer.Replies, ToolQuestionReply{
				Selected: append([]string(nil), reply.Selected...),
				Other:    reply.Other,
			})
		}
		return answer
	}
	return nil
}

func usageToArchive(usage *acp.Usage) *archive.Usage {
	if usage == nil {
		return nil
	}
	out := &archive.Usage{Used: usage.Used, Size: usage.Size}
	if usage.Cost != nil {
		out.Cost = &archive.Cost{Amount: usage.Cost.Amount, Currency: usage.Cost.Currency}
	}
	return out
}

func usageFromArchive(usage *archive.Usage) *acp.Usage {
	if usage == nil {
		return nil
	}
	out := &acp.Usage{Used: usage.Used, Size: usage.Size}
	if usage.Cost != nil {
		out.Cost = &acp.Cost{Amount: usage.Cost.Amount, Currency: usage.Cost.Currency}
	}
	return out
}

// addArchivedTokens folds one finished turn into the session's archived
// total. ACP reports tokens per prompt only, so this local sum is what keeps
// the composer caption meaningful after a restart or session/load. The
// prompt path has already touched the record; a missing row is ignored.
func (a *App) addArchivedTokens(chat *Chat, turn acp.PromptUsage) {
	if chat == nil {
		return
	}
	index := a.archiveIndex(strings.TrimSpace(chat.Agent.ID), strings.TrimSpace(chat.Info.SessionID))
	if index < 0 {
		return
	}
	record := &a.Archived[index]
	if record.Tokens == nil {
		record.Tokens = &archive.Tokens{}
	}
	addTurnTokens(record.Tokens, turn)
	if model := chatUsageModel(chat); model != "" {
		record.Model = model
	}
	a.saveArchive()
}

func addTurnTokens(tokens *archive.Tokens, turn acp.PromptUsage) {
	if tokens == nil {
		return
	}
	tokens.Total += turn.TotalTokens
	tokens.Input += turn.InputTokens
	tokens.Output += turn.OutputTokens
	tokens.Thought += turn.ThoughtTokens
	tokens.CachedRead += turn.CachedReadTokens
	tokens.CachedWrite += turn.CachedWriteTokens
	if turn.TotalTokens == 0 {
		tokens.Total += turn.InputTokens + turn.OutputTokens + turn.CachedReadTokens + turn.CachedWriteTokens
	}
}

// archivedTokens is the token volume stored for a session, or nil when the
// app never saw a finished turn with usage.
func (a *App) archivedTokens(agentID, sessionID string) *acp.SessionUsage {
	index := a.archiveIndex(strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	if index < 0 {
		return nil
	}
	return sessionUsageFromArchive(a.Archived[index].Tokens)
}

func tokensToArchive(tokens *acp.SessionUsage) *archive.Tokens {
	if tokens == nil {
		return nil
	}
	return &archive.Tokens{
		Total:       tokens.TotalTokens,
		Input:       tokens.InputTokens,
		Output:      tokens.OutputTokens,
		Thought:     tokens.ThoughtTokens,
		CachedRead:  tokens.CachedReadTokens,
		CachedWrite: tokens.CachedWriteTokens,
	}
}

func sessionUsageFromArchive(tokens *archive.Tokens) *acp.SessionUsage {
	if tokens == nil {
		return nil
	}
	return &acp.SessionUsage{
		TotalTokens:       tokens.Total,
		InputTokens:       tokens.Input,
		OutputTokens:      tokens.Output,
		ThoughtTokens:     tokens.Thought,
		CachedReadTokens:  tokens.CachedRead,
		CachedWriteTokens: tokens.CachedWrite,
	}
}

// touchArchivedSession moves a session to the top of its workspace list after
// a completed turn. It also records sessions created before this archive was
// introduced.
func (a *App) touchArchivedSession(chat *Chat) {
	if chat == nil {
		return
	}
	agentID := strings.TrimSpace(chat.Agent.ID)
	sessionID := strings.TrimSpace(chat.Info.SessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	now := archiveNow()
	index := a.archiveIndex(agentID, sessionID)
	if index < 0 {
		a.Archived = append(a.Archived, archive.Session{
			AgentID:   agentID,
			SessionID: sessionID,
			Cwd:       cleanArchivePath(chat.Workspace),
			Title:     cleanSessionTitle(chat.Info.Title),
			CreatedAt: now,
			UpdatedAt: now,
			Show:      true,
		})
	} else {
		record := &a.Archived[index]
		if cwd := cleanArchivePath(chat.Workspace); cwd != "" {
			record.Cwd = cwd
		}
		record.UpdatedAt = now
	}
	a.saveArchive()
	a.syncArchiveRows()
}

func (a *App) setArchivedTitle(chat *Chat, title string) {
	if chat == nil {
		return
	}
	title = cleanSessionTitle(title)
	if title == "" {
		return
	}
	agentID := strings.TrimSpace(chat.Agent.ID)
	sessionID := strings.TrimSpace(chat.Info.SessionID)
	index := a.archiveIndex(agentID, sessionID)
	if index < 0 {
		return
	}
	a.Archived[index].Title = title
	a.saveArchive()
	a.syncArchiveRows()
}

func (a *App) archivedShowName(agentID, sessionID string) string {
	index := a.archiveIndex(strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	if index < 0 {
		return ""
	}
	return limitSessionTitle(a.Archived[index].ShowName)
}

// adoptForkedArchiveRecord gives the session a fork created its own sidebar
// row. The record it forked from keeps its own history: the copy is a new
// session file, and booking the copied turns against both rows would count the
// same tokens twice in the usage panel. Only identity follows the fork, plus
// the local send times and runtimes of the kept prompts, so Jump and the Took
// captions still work after a restart. Prompt, context and token totals start
// empty and are refilled by the agent's next report.
func (a *App) adoptForkedArchiveRecord(chat *Chat, fromSessionID string) {
	if chat == nil {
		return
	}
	agentID := strings.TrimSpace(chat.Agent.ID)
	sessionID := strings.TrimSpace(chat.Info.SessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	now := archiveNow()
	record := archive.Session{
		AgentID:   agentID,
		SessionID: sessionID,
		Cwd:       cleanArchivePath(chat.Workspace),
		Title:     cleanSessionTitle(chat.Info.Title),
		CreatedAt: now,
		UpdatedAt: now,
		Show:      true,
	}
	keptTurns := chat.userMessageCount()
	var kept []archive.UserTurn
	if index := a.archiveIndex(agentID, fromSessionID); index >= 0 {
		from := a.Archived[index]
		if record.Cwd == "" {
			record.Cwd = from.Cwd
		}
		// The copy has the same first message, so the two rows read alike; the
		// local display name and hidden state belong to the conversation, not
		// to the file the agent wrote.
		record.ShowName = from.ShowName
		record.Show = from.Show
		for _, turn := range from.UserTurns {
			if turn.Number <= 0 || turn.Number > keptTurns {
				continue
			}
			turn.Tokens = nil
			turn.Model = ""
			kept = append(kept, turn)
		}
	}
	if index := a.archiveIndex(agentID, sessionID); index >= 0 {
		record := &a.Archived[index]
		if record.Cwd == "" {
			record.Cwd = cleanArchivePath(chat.Workspace)
		}
		record.UpdatedAt = now
		record.Show = true
		if len(record.UserTurns) == 0 {
			record.UserTurns = kept
		}
	} else {
		record.UserTurns = kept
		a.Archived = append(a.Archived, record)
	}
	a.saveArchive()
	a.syncArchiveRows()
}

func (a *App) setArchivedShowName(agentID, sessionID, name string) {
	index := a.archiveIndex(strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	if index < 0 {
		return
	}
	a.Archived[index].ShowName = limitSessionTitle(name)
	a.saveArchive()
	a.syncArchiveRows()
}

func (a *App) setArchivedShow(agentID, sessionID string, show bool) {
	index := a.archiveIndex(strings.TrimSpace(agentID), strings.TrimSpace(sessionID))
	if index < 0 {
		return
	}
	a.Archived[index].Show = show
	a.saveArchive()
	a.syncArchiveRows()
}

// hideArchivedSession soft-deletes a session. A missing record is created so
// the next session/list refresh cannot make the session visible again.
func (a *App) hideArchivedSession(chat *Chat) {
	if chat == nil {
		return
	}
	agentID := strings.TrimSpace(chat.Agent.ID)
	sessionID := strings.TrimSpace(chat.Info.SessionID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(chat.pendingSessionID)
	}
	a.hideArchivedRecord(agentID, sessionID, chat.Workspace, chat.Title)
}

func (a *App) hideArchivedRecord(agentID, sessionID, cwd, title string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	index := a.archiveIndex(agentID, sessionID)
	if index >= 0 {
		a.Archived[index].Show = false
		if cwd := cleanArchivePath(cwd); cwd != "" {
			a.Archived[index].Cwd = cwd
		}
	} else {
		now := archiveNow()
		a.Archived = append(a.Archived, archive.Session{
			AgentID:   agentID,
			SessionID: sessionID,
			Cwd:       cleanArchivePath(cwd),
			Title:     strings.TrimSpace(title),
			CreatedAt: now,
			UpdatedAt: now,
			Show:      false,
		})
	}
	a.saveArchive()
	a.syncArchiveRows()
}

func (a *App) hiddenArchivedCount() int {
	count := 0
	for _, record := range a.Archived {
		if !record.Show {
			count++
		}
	}
	return count
}

// recordOneOff books the usage of one finished one-off call, such as a
// thinking-block summary. The call ran outside every session, so its row goes
// to the archive's top level (OneOffs) instead of a Session: there is no
// session id, no user turn and no workspace to attach it to, and the sidebar
// must not grow a saved session for a button click. Direct API calls use a
// dedicated usage identity; older pi one-off rows retain their original agent.
//
// The id is generated per run, so the ledger stays idempotent even if the same
// save is written twice. A run that reported no tokens at all is left out
// rather than stored as a zero row the panel would have to filter.
func (a *App) recordOneOff(job string, result oneshot.Result, startedAt time.Time) {
	tokens := oneOffTokensArchive(result.Tokens)
	if tokens == nil {
		return
	}
	key := "oneoff-" + newOneOffID()
	for _, off := range a.ArchivedOneOffs {
		if off.ID == key {
			return
		}
	}
	duration := result.DurationMs
	if duration < 0 {
		duration = 0
	}
	stamp := startedAt
	if stamp.IsZero() {
		stamp = time.Now()
	}
	a.ArchivedOneOffs = append(a.ArchivedOneOffs, archive.OneOff{
		ID:         key,
		Kind:       strings.TrimSpace(job),
		AgentID:    oneOffUsageAgentID,
		Model:      oneOffModelValue(result),
		StartedAt:  stamp.UTC().Format(time.RFC3339Nano),
		DurationMs: duration,
		Tokens:     tokens,
	})
	a.saveArchive()
}

// oneOffModelValue is the full "protocol/model" the API run actually used. An
// already-prefixed model keeps its value instead of gaining a doubled prefix.
// An empty model stays empty: there is no session model to fall back to.
func oneOffModelValue(result oneshot.Result) string {
	provider := strings.TrimSpace(result.Provider)
	model := strings.TrimSpace(result.Model)
	switch {
	case model == "":
		return ""
	case provider == "", strings.HasPrefix(model, provider+"/"):
		return model
	default:
		return provider + "/" + model
	}
}

// oneOffTokensArchive keeps the native API counters normalized by oneshot.
// Output already includes reasoning, so Thought remains a detail and is never
// added again when a missing total is filled from the disjoint counters.
func oneOffTokensArchive(tokens oneshot.Tokens) *archive.Tokens {
	out := &archive.Tokens{
		Total:       max(tokens.Total, 0),
		Input:       max(tokens.Input, 0),
		Output:      max(tokens.Output, 0),
		Thought:     max(tokens.Thought, 0),
		CachedRead:  max(tokens.CachedRead, 0),
		CachedWrite: max(tokens.CachedWrite, 0),
	}
	if out.Total == 0 {
		out.Total = out.Input + out.Output + out.CachedRead + out.CachedWrite
	}
	if out.Total == 0 && out.Input == 0 && out.Output == 0 && out.Thought == 0 &&
		out.CachedRead == 0 && out.CachedWrite == 0 {
		return nil
	}
	return out
}

func newOneOffID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}
