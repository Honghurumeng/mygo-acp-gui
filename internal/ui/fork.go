// The branch action at the end of a finished turn.
//
// pi keeps a conversation as a tree of entries, and its session file records
// one user message per prompt, so a turn has a durable identity: the entry id
// of the prompt that started the next turn. pi-acp can fork at such an entry
// and move the live process onto the copy, which is what pi's own `/fork` does
// in the terminal. The other agents have no turn-level fork, so the action is
// only built for a pi chat (the agent's capability announcement is what says
// so, not the agent id alone).
//
// A sleeping conversation has no process to switch, so its click wakes the
// chat first and the fork runs after the wake's session/load replay.

package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/session"
)

// forkTimeout bounds one fork or clone. pi copies the active branch of the
// session file, which is a local file operation, so a longer wait means the
// agent process is gone rather than busy.
const forkTimeout = 30 * time.Second

// canForkAfter reports whether the branch action can run for this chat right
// now: the agent must announce pi-acp's private session control, the chat must
// own a session, and no turn or other session control may be in flight. A
// sleeping conversation qualifies: the click wakes it and forks afterwards.
//
// The announcement is what keeps the action off every other agent: pi-acp is
// the only adapter with a turn-level fork, and it is the one that lists the
// method in initialize._meta. A pi agent whose bundle predates that
// announcement keeps the button hidden too, which is the safe answer - without
// the method there is nothing to call.
func (a *App) canForkAfter(chat *Chat) bool {
	if chat == nil || chat.Closed || chat.Connecting || chat.replaying {
		return false
	}
	// A live process switches at once; a sleeping conversation is reloaded
	// first (see wakeForFork).
	if chat.Session == nil && !chat.sleeping() {
		return false
	}
	if chat.Busy != "" || chat.Streaming || chat.Cancelling {
		return false
	}
	return chat.Info.AgentCapabilities.PiSessionControl("fork")
}

// canForkTurn is canForkAfter for one finished turn: the turn also has to have
// a fork point this agent can name (see turnForkTarget).
func (a *App) canForkTurn(chat *Chat, m *Message) bool {
	if !a.canForkAfter(chat) {
		return false
	}
	_, _, _, ok := turnForkTarget(chat, m)
	return ok
}

// turnForkTarget resolves where a fork at the end of row m cuts.
//
// pi's fork starts before a user message, so the fork point of turn N is the
// prompt that opened turn N+1: everything the turn N produced is kept and the
// next prompt is left behind. Rows that are not agent prompts (a `/compact`
// row, a prompt an extension handled, a failed send) carry no entry id and are
// simply skipped, so they neither become a fork point nor shift one. When no
// later prompt exists, the turn is the branch's leaf and only a clone can keep
// it whole.
func turnForkTarget(chat *Chat, m *Message) (entryID string, clone bool, keep int, ok bool) {
	if chat == nil || m == nil {
		return "", false, 0, false
	}
	index := -1
	for i, message := range chat.Messages {
		if message == m {
			index = i
			break
		}
	}
	if index < 0 {
		return "", false, 0, false
	}
	sawLaterPrompt := false
	for _, message := range chat.Messages[index+1:] {
		if message == nil || message.Role != RoleUser || message.SubagentID != "" {
			continue
		}
		sawLaterPrompt = true
		if message.EntryID != "" {
			return message.EntryID, false, index + 1, true
		}
	}
	if sawLaterPrompt {
		// Prompts exist that this agent did not name, so where the turn ends
		// cannot be proven. Cloning would keep turns the user asked to cut, so
		// the action stays unavailable instead of guessing.
		return "", false, 0, false
	}
	return "", true, index + 1, true
}

// turnForkAction is the quiet branch button on a finished turn's caption. It
// looks like the copy action under a prompt: the face is the icon alone, and
// the label and tooltip carry the words.
func (a *App) turnForkAction(c *mui.Context, chat *Chat, m *Message, visible bool) {
	size := a.chatFont(11)
	b := squareIconButton(c, T("Fork after this turn"), size).
		Tooltip(T("Fork after this turn: copy the conversation up to here into a new session and continue there"))
	if b.Clicked() {
		a.forkAfterTurn(chat, m)
	}
	b.Children(func() {
		mui.Icon(c, gitBranchIcon).Size(size, size).Shrink(0).AccessHidden(true)
	})
	if !visible {
		b.Opacity(0).IgnoreInput(true).AccessHidden(true)
	}
}

// forkAfterTurn starts the fork for the turn that row m closes. The agent
// switch happens in the chat's own process, so the tab keeps its identity and
// only the session id, the transcript and the local archive records move.
func (a *App) forkAfterTurn(chat *Chat, m *Message) {
	if !a.canForkAfter(chat) {
		return
	}
	entryID, clone, keep, ok := turnForkTarget(chat, m)
	if !ok {
		return
	}
	if chat.Session == nil {
		// Sleeping: there is no process to switch yet, so the click wakes the
		// conversation and the fork runs once history is replayed.
		a.wakeForFork(chat, entryID, clone)
		return
	}
	a.runFork(chat, entryID, clone, keep)
}

// pendingFork is a fork asked for while the conversation slept. The cut is
// resolved again after the wake replay, which replaces the transcript the
// click was made on, so only the agent-side fork point is carried over.
type pendingFork struct {
	// fromID is the session the click belonged to, so a wake that ends up on
	// another session drops the fork instead of cutting the wrong tab.
	fromID  string
	entryID string
	clone   bool
}

// wakeForFork reloads a sleeping conversation so that its agent process can
// move onto the fork's new session, using the same pending-load path a typed
// prompt takes. finishReplay starts the switch once history is back.
func (a *App) wakeForFork(chat *Chat, entryID string, clone bool) {
	chat.pendingFork = &pendingFork{fromID: chat.Info.SessionID, entryID: entryID, clone: clone}
	chat.pendingSessionID = chat.Info.SessionID
	chat.pendingSessionAction = "load"
	chat.pendingSessionTitle = chat.Title
	chat.pendingSessionWake = true
	chat.markActive()
	a.connectChat(chat)
	if !chat.Connecting {
		// The wake never started (no agent, unusable workspace); connectChat
		// has already reported why, and nothing will replay.
		chat.pendingFork = nil
	}
}

// resumeFork starts the fork a wake deferred. The fork point is looked up by
// the agent entry id the click recorded, in the transcript session/load just
// rebuilt: a replay that did not keep that entry refuses the fork rather than
// cutting the conversation at a guessed row.
func (a *App) resumeFork(chat *Chat, fork *pendingFork) {
	if chat == nil || chat.Closed || chat.Session == nil || fork == nil {
		return
	}
	if fork.fromID != "" && chat.Info.SessionID != fork.fromID {
		return
	}
	keep, ok := forkCut(chat.Messages, fork)
	if !ok {
		a.addError(chat, forkError(errors.New(T("The reloaded conversation does not contain this fork point."))))
		return
	}
	a.runFork(chat, fork.entryID, fork.clone, keep)
}

// forkCut is where a deferred fork cuts the replayed transcript: the row of the
// prompt the click forked at, or nothing at all for a clone, which keeps the
// branch the replay restored whole.
func forkCut(messages []*Message, fork *pendingFork) (int, bool) {
	if fork == nil {
		return 0, false
	}
	if fork.clone {
		return 0, true
	}
	for i, message := range messages {
		if message == nil || message.Role != RoleUser || message.SubagentID != "" {
			continue
		}
		if message.EntryID == fork.entryID {
			return i, true
		}
	}
	return 0, false
}

// runFork runs one fork or clone in the chat's live process. keep is where the
// transcript is cut afterwards (0 keeps all of it), which the caller knows
// because it resolved the fork point.
func (a *App) runFork(chat *Chat, entryID string, clone bool, keep int) {
	s := chat.Session
	if s == nil {
		return
	}
	oldID := chat.Info.SessionID
	chat.Busy = "fork"
	chat.markActive()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), forkTimeout)
		defer cancel()
		var res session.SessionSwitch
		var err error
		if clone {
			res, err = s.CloneSession(ctx)
		} else {
			res, err = s.ForkSession(ctx, entryID)
		}
		a.Post(func() {
			a.finishFork(chat, s, oldID, keep, res, err)
		})
	}()
}

// finishFork applies the result of a fork or clone. The agent announced the
// switch before answering, so the next updates already use the new id; this
// finishes the move in the UI.
func (a *App) finishFork(chat *Chat, s *session.Session, oldID string, keep int, res session.SessionSwitch, err error) {
	if chat == nil || chat.Session != s {
		return
	}
	chat.Busy = ""
	if err != nil {
		// The switch may have happened even though the call failed to report
		// it, so follow the session's own id: the tab must never keep
		// prompting one the agent no longer serves.
		a.applySessionRekey(chat, session.Rekey{Kind: "fork", SessionID: s.Info().SessionID})
		a.addError(chat, forkError(err))
		return
	}
	if res.Cancelled {
		a.addNotice(chat, T("A pi extension cancelled the fork."), &session.Notice{Kind: "fork", Level: "warning"})
		return
	}
	a.applyForkedChat(chat, firstNonEmpty(oldID, res.PreviousSessionID), res.SessionID, keep)
}

// forkError names the failed action before the agent's own message, which by
// itself ("piAcp/session/fork: ...") does not say what the user asked for.
func forkError(err error) error {
	return &forkFailedError{cause: err}
}

type forkFailedError struct{ cause error }

func (e *forkFailedError) Error() string { return T("Fork failed.") + " " + e.cause.Error() }
func (e *forkFailedError) Unwrap() error { return e.cause }

// applyForkedChat turns this tab into the session the fork created.
//
// The transcript is cut back to the turn the fork started at: the branch that
// followed stays in the session the tab left, which is still on disk and still
// listed in the sidebar. Plan, agents, usage and fold state are dropped too —
// they described the branch we left, and pi starts the new session without
// them. The token and context counters stay empty until the next prompt, when
// pi reports the new session's own totals.
func (a *App) applyForkedChat(chat *Chat, oldID, newID string, keep int) {
	newID = strings.TrimSpace(newID)
	if chat == nil || newID == "" {
		return
	}
	if keep > 0 && keep < len(chat.Messages) {
		chat.Messages = chat.Messages[:keep]
	}
	chat.Info.SessionID = newID
	chat.DetailsOpen = nil
	chat.Plan = nil
	chat.PlanOpen = false
	chat.AgentsOpen = false
	chat.Subagents = nil
	chat.agentStarts = nil
	chat.Usage = nil
	chat.Tokens = nil
	chat.turn = nil
	chat.deferredTurn = nil
	chat.deferredSettleAt = time.Time{}
	chat.replayKey = ""
	chat.Streaming = false
	chat.Cancelling = false
	chat.LastStop = ""
	chat.markActive()
	a.adoptForkedArchiveRecord(chat, oldID)
	a.addNotice(chat, T("Forked. This tab continues in the new session; the original session stays in the sidebar."),
		&session.Notice{Kind: "fork", Level: "info"})
}

// applySessionRekey follows a private agent session switch announced as an
// update: the ACP session id this tab addresses changed under it. A fork this
// app started finishes the move itself (transcript cut, archive row), so this
// only adopts the id early, which keeps later updates and prompts addressed to
// the live session.
func (a *App) applySessionRekey(chat *Chat, rekey session.Rekey) {
	if chat == nil || chat.Closed {
		return
	}
	newID := strings.TrimSpace(rekey.SessionID)
	if newID == "" || newID == chat.Info.SessionID {
		return
	}
	if chat.Busy == "fork" {
		// finishFork owns this switch: it adopts the id, cuts the transcript
		// and writes the archive row for the new session in one step.
		return
	}
	chat.Info.SessionID = newID
	// A switch this app did not start: keep the tab usable and archive the
	// session it now shows. The transcript still describes the old branch, so
	// it is left alone rather than cut at a guessed point.
	a.touchArchivedSession(chat)
}
