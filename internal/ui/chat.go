package ui

import (
	"context"
	"strings"
	"sync"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

// Chat is one independent agent process and ACP session, together with the
// conversation it shows. Chats run in parallel: each owns its process,
// messages, composer and permission requests. Switching chats only changes
// which one is drawn.
//
// All fields are read and written on the UI thread; the only exceptions are
// the connect fields, which Shutdown may touch from another goroutine.
type Chat struct {
	ID    int
	Agent agent.LaunchSpec

	Workspace string
	// md is this chat's Markdown options, with the picture cache of its
	// workspace (see chatMarkdown). Every other setting is copied from the
	// app's options before a frame, and it must not be copied: Options holds
	// a sync.Map.
	md *markdown.Options
	// createdAt orders sidebar rows together with the archived session's
	// last activity, so a new conversation starts at the top of its group.
	createdAt time.Time
	// lastActiveAt is the last prompt, agent update or selection. The idle
	// sleeper closes the agent process when it gets old; the transcript and
	// session id stay, so the next prompt resumes with session/load.
	lastActiveAt time.Time

	Session        *session.Session
	Info           session.Info
	Connecting     bool
	Connected      bool
	Busy           string
	ConnectError   string
	WorkspaceError string

	Messages []*Message
	// Subagents maps agent-managed child session ids to their transcript and
	// status card. Child updates use the same ACP connection and process.
	Subagents  map[string]*Subagent
	Input      string
	Streaming  bool
	Cancelling bool
	LastStop   string
	// deferredTurn is the turn whose prompt result already arrived while one
	// of its live child sessions is still running. The live timer keeps
	// counting and the Took row is added when the last child settles and the
	// parent's own reaction to the report goes quiet, so the summary covers
	// the whole wait instead of only the parent's reply.
	deferredTurn *turnState
	// deferredSettleAt is when the deferred turn may close if nothing else
	// happens. A live child settling arms a grace window; every parent update
	// after that shortens it to the quiet window. OpenCode does not mark the
	// start or end of the turn it resumes after a background child reports
	// (anomalyco/opencode#63855), so the quiet window is the only boundary a
	// client can observe today.
	deferredSettleAt time.Time
	// deferredStopReason and deferredErr feed the completion notification
	// that was held back with the Took row.
	deferredStopReason string
	deferredErr        error

	Commands    []acp.AvailableCommand
	Attachments []Attachment
	// FileRefs are the files named through the composer's @ list. The
	// composer shows no chips for them; they only label the sent user row
	// and let send drop mentions the user edited away.
	FileRefs   []FileRef
	Plan       []session.PlanEntry
	PlanOpen   bool
	AgentsOpen bool
	// agentStarts is when each Agents row was first seen running, keyed by
	// planAgentKey. A running row counts up from it until the producer reports
	// the final duration, because a plan update alone carries no start time.
	agentStarts map[string]time.Time
	Usage       *acp.Usage
	// Tokens is the session's token volume. Agents that report their own
	// session totals in usage_update replace it; otherwise every finished
	// prompt adds its usage block. The archive persists it so the composer
	// caption survives a restart or session/load.
	Tokens     *acp.SessionUsage
	Title      string
	ConfigBusy string

	// MentionOpen shows the @ file list. MentionStart is the rune offset of
	// the @, MentionQuery the text typed after it, and MentionIndex the
	// keyboard-selected row. fileIndex is the cached workspace walk.
	MentionOpen      bool
	MentionStart     int
	MentionQuery     string
	MentionIndex     int
	fileIndex        []string
	fileIndexRoot    string
	fileIndexLoading bool
	fileIndexLoaded  bool
	fileIndexErr     string
	focusComposer    bool
	// composerCaret is where the next composer build puts the caret after
	// a mention completion; negative keeps the editor's selection.
	composerCaret int

	// ComposerHeight is the draggable height of the composer card.
	ComposerHeight float32
	// ModelOpen, ModeOpen and MenuOpen are the popovers of the composer and
	// the sidebar; QuickMessagesOpen is the saved-prompt list and JumpOpen
	// the jump-to-message modal. The view closes them when the chat is left.
	// quickMessageCaret is where the list opened, so a pick inserts at the
	// caret instead of replacing the draft. AgentDetailOpen shows the
	// selected subagent row's task and result; AgentDetailKey keeps the
	// dialog on the same plan entry while the agent updates its status.
	ModelOpen         bool
	ModelProvider     string
	ModeOpen          bool
	SubagentOpen      bool
	MenuOpen          bool
	JumpOpen          bool
	QuickMessagesOpen bool
	quickMessageCaret int
	AgentDetailOpen   bool
	AgentDetailKey    string

	// SubagentModel and SubagentThinking are what pi's acp_gui_delegate tool
	// starts its child pi with: a `provider/id` pattern and a pi thinking
	// level. Empty inherits the parent's value, which is what every other
	// agent does. The picks reach the installed extension through the state
	// file this chat's pi process is started with. SubagentProvider is only
	// the provider column the panel is browsing.
	SubagentModel    string
	SubagentThinking string
	SubagentProvider string

	// AutoApprove automatically approves permission requests for an
	// Antigravity, OpenCode or Command Code chat instead of opening the
	// permission dialog.
	AutoApprove bool

	// PendingConfig holds config choices made while this chat is still a
	// draft: the composer shows the discovery cache, and Connect applies the
	// picks right after session/new.
	PendingConfig map[string]string
	// PendingMode is the draft's session mode. The discovery probe supplies
	// the visible list, and Connect applies the pick right after session/new.
	PendingMode string

	// pendingSend remembers a submit made while the chat was still a draft:
	// Connect runs first, then the prompt is sent.
	pendingSend bool
	// pendingFork is a fork asked for while the chat slept: it waits for the
	// wake's session/load replay before the process can switch sessions.
	pendingFork *pendingFork

	gitWorkspace  string
	gitBranchName string
	// BranchPicker is the composer chip's list while this chat is still a
	// draft. A live session keeps the branch it started on, so the chip
	// turns read-only after Connect.
	BranchPicker branchPickerState

	Unread    bool
	Attention bool

	pendingSessionID     string
	pendingSessionAction string
	pendingSessionTitle  string
	// pendingSessionWake marks a load that resumes a sleeping conversation,
	// not a saved session opened in a new tab. Only a wake re-applies the
	// config and mode the user picked while the process was closed.
	pendingSessionWake bool
	replaying          bool
	// replayCwd is the workspace the session being loaded belongs to while
	// replay is running; loadHistory may switch chats across workspaces and
	// only updates Chat.Workspace after the load returns. Child-session
	// hydration uses it so it does not load against the previous workspace.
	replayCwd string
	// replayKey is the persisted message the current replay chunks belong
	// to. pi-acp tags each chunk, so a new key starts a new row even when
	// the preceding message produced no visible chunk (a failed turn).
	replayKey string

	Closed bool

	turn *turnState
	// DetailsOpen remembers which runs of thinking, tool and status rows are
	// unfolded.
	// The key is the run's first hidden row, so one turn can hold several runs
	// and opening one leaves the others folded. A missing key stays folded, so
	// the conversation reads as body text plus the final summary.
	DetailsOpen map[int]*bool
	// rows is the folded conversation the last build drew. The jump list uses
	// it to find the row a message occupies, since folding hides rows and
	// shifts every index below them.
	rows []*Message
	list mui.ListState
	// jumpScroll keeps the place of the jump-to-message list. It opens at
	// its end so the newest prompt shows first.
	jumpScroll mui.ScrollState
	// agentsScroll keeps the place of the Agents tray while a long fleet
	// overflows its height cap. The list does not follow new workers, so the
	// row a user is reading stays put when the parent delegates another child.
	agentsScroll mui.ScrollState

	connectMu     sync.Mutex
	connectGen    int
	connectCancel context.CancelFunc
}

// name is the label shown in the chat tabs.
func (c *Chat) name() string {
	if c == nil {
		return ""
	}
	if title := strings.TrimSpace(c.Title); title != "" {
		// Views give the full label a SingleLine text, which layout cuts to
		// their width; a fixed rune count here would ignore the window size.
		return singleLine(title)
	}
	return Tf("Chat %d", c.ID)
}

func (c *Chat) agentName() string {
	if c == nil {
		return ""
	}
	if c.Agent.Name != "" {
		return c.Agent.Name
	}
	return c.Agent.ID
}

func (c *Chat) live() bool {
	return c != nil && (c.Session != nil || c.Connecting)
}

func (c *Chat) subagent(sessionID string) *Subagent {
	if c == nil || sessionID == "" || c.Subagents == nil {
		return nil
	}
	return c.Subagents[sessionID]
}

// detailsOpen returns the fold state of the run that starts at the given
// hidden row, creating it collapsed. Callers get a stable pointer, so MyGo's
// disclosure can toggle it in place.
func (c *Chat) detailsOpen(key int) *bool {
	if c.DetailsOpen == nil {
		c.DetailsOpen = make(map[int]*bool)
	}
	open := c.DetailsOpen[key]
	if open == nil {
		folded := false
		open = &folded
		c.DetailsOpen[key] = open
	}
	return open
}

// rowOf returns the index a message takes in the folded conversation, or 0
// when it is not drawn (a folded row or a stale message).
func (c *Chat) rowOf(message *Message) int {
	if c == nil {
		return 0
	}
	for i, row := range c.rows {
		if row == message {
			return i
		}
	}
	return 0
}

// canForceStop reports whether the row's Force stop action applies: a
// process is running or starting.
func (c *Chat) canForceStop() bool {
	return c != nil && !c.Closed && c.live()
}

// resumableSessionID is the agent-side session ID a native CLI can resume:
// the live or archived session, else the one history replay is loading. A
// draft has none. It is the same choice the Copy ID menu makes.
func (c *Chat) resumableSessionID() string {
	if c == nil {
		return ""
	}
	if id := strings.TrimSpace(c.Info.SessionID); id != "" {
		return id
	}
	return strings.TrimSpace(c.pendingSessionID)
}

// sleeping reports whether the chat kept its transcript and ACP session id
// but its agent process is closed. Idle hibernation uses this state; sending
// the next prompt resumes the session with session/load.
func (c *Chat) sleeping() bool {
	return c != nil && !c.Closed && c.Session == nil && !c.Connecting &&
		strings.TrimSpace(c.Info.SessionID) != ""
}

// markActive records user or agent activity for the idle sleeper.
func (c *Chat) markActive() {
	if c != nil {
		c.lastActiveAt = time.Now()
	}
}

// emptyDraft reports whether the chat is an unused new conversation: no
// process, no session, no transcript, no composer input and no pending load.
// Creating a conversation can drop such a tab instead of stacking another
// empty one next to it; a draft the user typed into or renamed is kept.
func (c *Chat) emptyDraft() bool {
	if c == nil || c.Closed || c.Session != nil || c.Connecting {
		return false
	}
	if c.Info.SessionID != "" || c.pendingSessionID != "" || c.ConnectError != "" {
		return false
	}
	if c.Busy != "" || c.Streaming || c.replaying {
		return false
	}
	if strings.TrimSpace(c.Input) != "" || len(c.Attachments) > 0 || len(c.FileRefs) > 0 {
		return false
	}
	if len(c.Messages) > 0 || len(c.Subagents) > 0 || c.turn != nil {
		return false
	}
	return strings.TrimSpace(c.Title) == ""
}

// draftConfig returns a copy of the draft's config choices, or nil when the
// chat is not a draft or nothing was picked.
func (c *Chat) draftConfig() map[string]string {
	if c == nil || c.Session != nil || len(c.PendingConfig) == 0 {
		return nil
	}
	out := make(map[string]string, len(c.PendingConfig))
	for id, value := range c.PendingConfig {
		out[id] = value
	}
	return out
}

// seedDraftConfig keeps the live selection visible after a disconnect, so a
// later reconnect re-applies it instead of falling back to the defaults.
func (c *Chat) seedDraftConfig() {
	if c == nil {
		return
	}
	for _, option := range c.Info.ConfigOptions {
		if len(option.Options) == 0 || option.CurrentValue == "" {
			continue
		}
		if c.PendingConfig == nil {
			c.PendingConfig = make(map[string]string)
		}
		c.PendingConfig[option.ID] = option.CurrentValue
	}
}

// clearDraftConfig drops choices that belong to a previous agent.
func (c *Chat) clearDraftConfig() {
	if c == nil {
		return
	}
	c.PendingConfig = nil
	c.PendingMode = ""
	c.ModelProvider = ""
	c.SubagentModel = ""
	c.SubagentThinking = ""
	c.SubagentProvider = ""
	c.AutoApprove = false
}

// draftMode returns the mode picked while this chat is still a draft.
func (c *Chat) draftMode() string {
	if c == nil || c.Session != nil {
		return ""
	}
	return c.PendingMode
}

// seedDraftMode keeps the live mode selected after a disconnect, so a later
// reconnect re-applies it.
func (c *Chat) seedDraftMode() {
	if c == nil || len(c.Info.Modes) == 0 || c.Info.CurrentModeID == "" {
		return
	}
	c.PendingMode = c.Info.CurrentModeID
}

func (c *Chat) clearPendingSession() {
	if c == nil {
		return
	}
	c.pendingSessionID = ""
	c.pendingSessionAction = ""
	c.pendingSessionTitle = ""
	c.pendingSessionWake = false
	c.pendingFork = nil
}

// beginConnect cancels any older connect and returns a context whose
// generation identifies its callbacks.
func (c *Chat) beginConnect() (context.Context, int, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	c.connectMu.Lock()
	if c.connectCancel != nil {
		c.connectCancel()
	}
	c.connectGen++
	c.connectCancel = cancel
	gen := c.connectGen
	c.connectMu.Unlock()
	return ctx, gen, cancel
}

// cancelConnect invalidates callbacks of the current connect and cancels it.
func (c *Chat) cancelConnect() {
	c.connectMu.Lock()
	c.connectGen++
	cancel := c.connectCancel
	c.connectCancel = nil
	c.connectMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *Chat) clearConnect(gen int) {
	c.connectMu.Lock()
	if c.connectGen == gen {
		c.connectCancel = nil
	}
	c.connectMu.Unlock()
}

func (c *Chat) connectCurrent(gen int) bool {
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	return c.connectGen == gen
}

func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// conversationState restores a chat when opening a saved session fails.
type conversationState struct {
	messages    []*Message
	subagents   map[string]*Subagent
	turn        *turnState
	info        session.Info
	title       string
	commands    []acp.AvailableCommand
	plan        []session.PlanEntry
	planOpen    bool
	agentsOpen  bool
	usage       *acp.Usage
	tokens      *acp.SessionUsage
	attachments []Attachment
	files       []FileRef
	lastStop    string
}

func (c *Chat) snapshot() conversationState {
	return conversationState{
		messages:    c.Messages,
		subagents:   c.Subagents,
		turn:        c.turn,
		info:        c.Info,
		title:       c.Title,
		commands:    c.Commands,
		plan:        c.Plan,
		planOpen:    c.PlanOpen,
		agentsOpen:  c.AgentsOpen,
		usage:       c.Usage,
		tokens:      c.Tokens,
		attachments: c.Attachments,
		files:       c.FileRefs,
		lastStop:    c.LastStop,
	}
}

func (c *Chat) restore(state conversationState) {
	c.Messages = state.messages
	c.Subagents = state.subagents
	c.AgentDetailOpen = false
	c.AgentDetailKey = ""
	c.turn = state.turn
	c.Info = state.info
	c.Title = state.title
	c.Commands = state.commands
	c.Plan = state.plan
	c.PlanOpen = state.planOpen
	c.AgentsOpen = state.agentsOpen
	c.Usage = state.usage
	c.Tokens = state.tokens
	c.Attachments = state.attachments
	c.FileRefs = state.files
	c.LastStop = state.lastStop
	c.replaying = false
	c.replayCwd = ""
	c.replayKey = ""
	c.Streaming = false
	c.Cancelling = false
	c.deferredTurn = nil
	c.deferredSettleAt = time.Time{}
	c.deferredStopReason = ""
	c.deferredErr = nil
}

// chatIndex returns the position of chat in the tabs.
func (a *App) chatIndex(chat *Chat) int {
	if chat == nil {
		return -1
	}
	for i, candidate := range a.Chats {
		if candidate == chat {
			return i
		}
	}
	return -1
}

// activeChat is the chat shown in the main area, or nil when all are closed.
func (a *App) activeChat() *Chat {
	if a.Active < 0 || a.Active >= len(a.Chats) {
		return nil
	}
	return a.Chats[a.Active]
}

// preferredAgent is the launch spec used for a new chat when the active chat
// has none.
func (a *App) preferredAgent() (agent.LaunchSpec, bool) {
	if chat := a.activeChat(); chat != nil && chat.Agent.ID != "" {
		return chat.Agent, true
	}
	if a.AgentIndex >= 0 && a.AgentIndex < len(a.Agents) {
		return a.Agents[a.AgentIndex], true
	}
	if len(a.Agents) > 0 {
		return a.Agents[0], true
	}
	return agent.LaunchSpec{}, false
}

func (a *App) defaultWorkspace() string {
	// A removed group is hidden from the sidebar, so a new conversation should
	// not silently land in it.
	if chat := a.activeChat(); chat != nil && strings.TrimSpace(chat.Workspace) != "" && !a.workspaceRemoved(chat.Workspace) {
		return chat.Workspace
	}
	if strings.TrimSpace(a.Workspace) != "" {
		return a.Workspace
	}
	return "."
}

func (a *App) newChatTabIn(workspace string) *Chat {
	chat := &Chat{
		ID:             a.nextChatID(),
		Workspace:      workspace,
		createdAt:      time.Now(),
		lastActiveAt:   time.Now(),
		ComposerHeight: defaultComposerHeight,
		composerCaret:  -1,
	}
	if spec, ok := a.preferredAgent(); ok {
		chat.Agent = spec
		a.restoreSelection(chat)
	}
	a.chatsMu.Lock()
	a.Chats = append(a.Chats, chat)
	a.Active = len(a.Chats) - 1
	a.chatsMu.Unlock()
	a.AgentIndex = a.agentIndex(chat.Agent.ID)
	a.Workspace = chat.Workspace
	a.ensureWorkspace(chat.Workspace)
	a.WorkspaceCollapsed[chat.Workspace] = false
	a.showNextPermission()
	return chat
}

// newChatTab opens a draft chat in the current workspace.
func (a *App) newChatTab() *Chat {
	return a.newChatTabIn(a.defaultWorkspace())
}

// newConversationIn opens a new draft conversation in workspace the way the
// sidebar's ＋ does. Unused drafts left behind by a closed process (or by an
// earlier ＋) are dropped first, so empty conversations do not accumulate.
func (a *App) newConversationIn(workspace string) *Chat {
	for _, chat := range a.chatsSnapshot() {
		if chat.emptyDraft() && sameWorkspace(chat.Workspace, workspace) {
			a.removeChat(chat)
		}
	}
	return a.newChatTabIn(workspace)
}

// ensureChat returns the active chat, opening a draft tab when none exists.
func (a *App) ensureChat() *Chat {
	if chat := a.activeChat(); chat != nil {
		return chat
	}
	return a.newChatTab()
}

// selectChat makes chat active and clears its unread marker.
func (a *App) selectChat(chat *Chat) {
	index := a.chatIndex(chat)
	if index < 0 {
		return
	}
	if index == a.Active {
		chat.Unread = false
		chat.gitWorkspace = ""
		a.showNextPermission()
		a.updateDockBadge()
		return
	}
	previous := a.activeChat()
	if previous != nil {
		previous.ModelOpen = false
		previous.ModeOpen = false
		previous.SubagentOpen = false
		previous.MenuOpen = false
		previous.JumpOpen = false
		previous.QuickMessagesOpen = false
		previous.AgentDetailOpen = false
		previous.MentionOpen = false
		previous.BranchPicker.close()
	}
	a.Active = index
	chat.Unread = false
	chat.gitWorkspace = ""
	chat.ModelOpen = false
	chat.ModeOpen = false
	chat.SubagentOpen = false
	chat.MenuOpen = false
	chat.JumpOpen = false
	chat.QuickMessagesOpen = false
	chat.AgentDetailOpen = false
	chat.MentionOpen = false
	chat.BranchPicker.close()
	a.AgentIndex = a.agentIndex(chat.Agent.ID)
	a.Workspace = chat.Workspace
	a.ensureWorkspace(chat.Workspace)
	a.WorkspaceCollapsed[chat.Workspace] = false
	chat.markActive()
	a.persistSettings()
	a.showNextPermission()
	a.updateDockBadge()
}

func (a *App) agentIndex(id string) int {
	for i, spec := range a.Agents {
		if spec.ID == id {
			return i
		}
	}
	return 0
}

// removeChat closes the chat's process and drops its tab.
func (a *App) removeChat(chat *Chat) {
	index := a.chatIndex(chat)
	if index < 0 || chat.Closed {
		return
	}
	chat.Closed = true
	chat.cancelConnect()
	chat.pendingSend = false
	a.releasePiSubagentState(chat)
	a.cancelPermissionsFor(chat)
	// Deleting a tab also soft-deletes its archived session. Otherwise the
	// next session/list sync would put it back in the sidebar.
	a.hideArchivedSession(chat)
	if a.RenameChat == chat {
		a.RenameOpen = false
		a.RenameChat = nil
	}

	a.chatsMu.Lock()
	a.Chats = append(a.Chats[:index], a.Chats[index+1:]...)
	if a.Active >= len(a.Chats) {
		a.Active = len(a.Chats) - 1
	} else if a.Active > index {
		a.Active--
	}
	a.chatsMu.Unlock()
	if current := a.activeChat(); current != nil {
		current.Unread = false
		a.AgentIndex = a.agentIndex(current.Agent.ID)
		a.Workspace = current.Workspace
	}
	a.persistSettings()
	a.showNextPermission()

	if s := chat.Session; s != nil {
		chat.Session = nil
		a.closeInBackground(chat, s)
	}
	a.resetConversation(chat)
}

func (a *App) chatsSnapshot() []*Chat {
	a.chatsMu.Lock()
	defer a.chatsMu.Unlock()
	return append([]*Chat(nil), a.Chats...)
}

func (a *App) activeBusy() bool {
	chat := a.activeChat()
	return chat != nil && (chat.Busy != "" || chat.Streaming)
}

// anyLiveChat reports whether any tab is connected or connecting.
func (a *App) anyLiveChat() bool {
	for _, chat := range a.Chats {
		if chat.live() {
			return true
		}
	}
	return false
}
