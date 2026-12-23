// Package ui is the native MyGo interface. It owns the selected agent and
// workspace, the message list, and the permission dialog. Session callbacks
// never touch this state directly: they post through Window.Update (or a
// queue in tests), and the view only reads on the UI thread.
package ui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/feishu"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/logs"
	"github.com/reed/acp-gui/internal/modelconfig"
	"github.com/reed/acp-gui/internal/oneshot"
	"github.com/reed/acp-gui/internal/session"
	"github.com/reed/acp-gui/internal/settings"
	"github.com/reed/acp-gui/internal/subscriptions"
	"github.com/reed/acp-gui/internal/terminal"
	"github.com/reed/acp-gui/internal/updatecheck"
	"github.com/reed/acp-gui/internal/usage"
)

// Options configures the app. A non-nil Agents slice skips discovery, which
// lets tests and future catalogs inject launch specs.
type Options struct {
	Version   string
	Resources string
	Agents    []agent.LaunchSpec
	Workspace string
	Resolve   agent.ResolveOptions
	// DataDir enables settings.json persistence; empty keeps everything in
	// memory (tests, portable runs).
	DataDir string
	// ProbeAgent checks one builtin agent during discovery. Nil uses
	// session.Probe; tests can replace it to drive the status machine
	// without spawning a process.
	ProbeAgent func(context.Context, agent.LaunchSpec) error
	// ProbeConfig reads an agent's session config options during discovery
	// and when the draft model panel needs a refresh. Nil uses
	// session.ProbeConfig; tests can replace it.
	ProbeConfig func(context.Context, agent.LaunchSpec) (session.Info, error)
	// ProbeModels reads and caches config options for the models that are
	// missing from the per-model cache. Nil uses session.ProbeConfigModels,
	// or ProbeConfig when that is injected; tests can replace it.
	ProbeModels func(context.Context, agent.LaunchSpec, session.ModelProbe) (session.Info, error)
	// ReadClipboardImage returns the clipboard image as PNG, or nil. Nil
	// uses mygo.Clipboard.ReadImage; tests inject a fixed image.
	ReadClipboardImage func() []byte
	// OpenImages opens the native multi-image picker. Nil uses
	// mygo.Dialog.Open; tests inject paths without a window.
	OpenImages func() ([]string, error)
	// FileIndex lists workspace-relative files for @ mentions. Nil uses the
	// built-in workspace walker; tests inject a small deterministic list.
	FileIndex func(string) ([]string, error)
	// RevealItem shows a file or folder in the system file manager. Nil uses
	// mygo.Shell.ShowItemInFolder; tests replace it to capture the path.
	RevealItem func(string)
	// OpenTerminal runs a command in a new terminal window. Nil uses
	// terminal.Open; tests replace it to capture the request without opening
	// a window.
	OpenTerminal func(terminal.Request) error
	// PreferredLanguages are the languages the user reads, most preferred
	// first, which the System language setting picks from. Nil means English,
	// so tests and portable runs are deterministic.
	PreferredLanguages []string
	// OnLanguage hears the language setting (system, en or zh-Hans) change, at
	// startup and when the Settings panel changes it. main uses it to give
	// MyGo's own controls, menus and dialogs the same language. Nil does
	// nothing, as in tests.
	OnLanguage func(setting string)
	// CheckUpdates looks up newer versions of the installed builtin CLIs. Nil
	// uses updatecheck.Check against the npm registry; tests inject a fixed
	// answer so discovery never reaches the network.
	CheckUpdates func(context.Context, []updatecheck.Target) map[string]updatecheck.Result
	// FetchSubscription queries one subscription provider with its API key.
	// Nil uses subscriptions.Fetch; tests inject a fixed answer so the panel
	// never reaches the network.
	FetchSubscription func(context.Context, string, string) (subscriptions.Snapshot, error)
	// LoadSubagentTranscript replays an OpenCode child session on the shared
	// agent process. Nil uses (*session.Session).LoadChildTranscript; tests
	// inject a deterministic result.
	LoadSubagentTranscript func(context.Context, *session.Session, string, string) (session.Info, []session.Event, error)
	// LoadSubagentUsage reads an OpenCode child session's own token usage and
	// model. Nil uses (*session.Session).LoadOpenCodeChildUsage; tests inject
	// a deterministic result.
	LoadSubagentUsage func(context.Context, *session.Session, string, string) (session.OpenCodeChildUsage, error)
	// OneOffRun makes a direct one-off API request for a UI task such as a
	// thinking summary. Nil uses oneshot.RunResult; tests inject a fake so no
	// provider call happens.
	OneOffRun func(context.Context, oneshot.Request) (oneshot.Result, error)
}

// MessageRole is how a chat row is drawn.
type MessageRole int

const (
	RoleUser MessageRole = iota
	RoleAssistant
	RoleTool
	RoleSystem
	RoleError
	// RoleTurn is the muted runtime caption that closes a completed turn.
	RoleTurn
	// RoleInbound is a left-aligned message sent to this client by another
	// agent session, such as the task assigned to a subagent.
	RoleInbound
	// RoleSubagent is the announcement card for one agent-managed child
	// session. Its transcript rows keep their normal roles and use SubagentID
	// so they remain searchable and replayable in the parent chat.
	RoleSubagent
	// RoleDetails is the synthetic one-line row that folds a run of thinking,
	// tool calls and status notices. It is built at draw time, never stored in
	// Chat.Messages.
	RoleDetails
)

// Message is one row in the chat list.
type Message struct {
	ID          int
	Role        MessageRole
	Text        string
	Thought     string
	Done        bool
	ShowThought bool
	Title       string
	Status      string
	ToolCallID  string
	Detail      string
	// ToolKind is the ACP kind of a tool call (read, edit, search, execute,
	// think, fetch, switch_mode, other). ToolPaths, ToolDiffs, ToolImages and
	// ToolExit keep what the card renders per kind; Detail stays the flat text
	// fallback for calls the parser does not understand.
	ToolKind    string
	ToolPaths   []string
	ToolDiffs   []ToolDiff
	ToolImages  []ToolImage
	ToolExit    *int
	ToolCwd     string
	ToolOffset  int
	ToolLimit   int
	ToolPattern string
	ToolURL     string
	// ToolQuestions and ToolQuestionAnswer hold one ask_question exchange:
	// the questions parsed from rawInput and the user's reply, which is kept
	// in the local archive because ACP session/load does not replay replies.
	ToolQuestions      []ToolQuestion
	ToolQuestionAnswer *ToolQuestionAnswer
	// ToolStart and ToolEnd bracket a call's runtime for its header.
	ToolStart time.Time
	ToolEnd   time.Time
	// Diff viewer state is rebuilt when the diffs or the font change, so a
	// streaming call does not rebuild its diff on every frame. toolOutputOpen
	// expands a command's trimmed output to its full text.
	toolDiffState  []*editor.DiffState
	toolDiffSource []ToolDiff
	toolDiffFont   float32
	toolOutputOpen bool
	// toolImageCache holds the decoded pictures of ToolImages while the card
	// is open. It is dropped when the call reports a different set.
	toolImageCache *toolImageCache
	NoticeKind     string
	NoticeLevel    string
	// SubagentID and SubagentName identify child-session output. They stay
	// empty for the root conversation.
	SubagentID   string
	SubagentName string
	// DetailOpen opens a tool card or subagent transcript. Details stay hidden
	// until it is true; cards start collapsed.
	DetailOpen bool
	// subagentSpawn remembers the OpenCode native `subagent` tool call's input
	// and child id across its tool_call/tool_call_update pair so the child
	// appears in the Agents tray even when the agent is loaded from history.
	subagentSpawn *openCodeSubagentSpawn
	Attachments   []Attachment
	// FileRefs mirror @ mentions from the prompt, so the user's row lists
	// the files the message refers to.
	FileRefs []FileRef
	// SentAt is when a user prompt was sent. Replayed history has no
	// timestamps, so it stays zero unless the local archive recorded one.
	SentAt time.Time
	// EntryID is the agent session file's own id for a user prompt (pi-acp
	// reports it on the prompt result and on replayed user chunks). It stays
	// empty for prompts the agent handled without adding a user message, and
	// for agents that do not report entries.
	EntryID string
	// Elapsed is the runtime shown in a RoleTurn summary row. It is kept as
	// a duration rather than text so the label can be formatted at draw time.
	Elapsed time.Duration
	// TPS is the turn's final output-token speed (tokens per second) when pi's
	// bundled acp-gui-tps extension reported one for this turn; zero hides it.
	TPS float64
	// DoneAt is the local clock time that row's turn closed, so the caption
	// can show when it ended next to how long it ran. It stays zero for
	// replayed turns whose archive has no send time.
	DoneAt time.Time
	// GroupKey, GroupThoughts, GroupTools and GroupNotices describe a
	// RoleDetails row: the turn it folds (the key into Chat.DetailsOpen) and
	// the counts its label shows.
	GroupKey      int
	GroupThoughts int
	GroupTools    int
	GroupNotices  int
	// hideThought is set on a reply while its turn is folded, so the body
	// stays visible without the thinking block above it. It is draw state,
	// rebuilt every frame from Chat.DetailsOpen.
	hideThought bool
	// Summary is the result of the thinking block's one-off Summarize action.
	// SummaryBusy and SummaryErr cover the run and its failure. These three
	// are UI state only: no archive, replay or settings path copies them, so
	// a summary disappears when its chat is reopened.
	Summary     string
	SummaryBusy bool
	SummaryErr  string
}

// Attachment is an image attached to a prompt.
type Attachment struct {
	Name     string
	MimeType string
	Data     string
	Bitmap   *mui.Bitmap
}

// AgentStatus is one row of discovery/probe state.
type AgentStatus struct {
	ID          string
	Name        string
	Version     string
	Status      string
	Detail      string
	InstallHint string
	// LatestVersion is a newer version found by the startup update check.
	// Empty means the installed CLI is current, the check failed or the
	// check was not possible; it never changes Status.
	LatestVersion string
	// UpdateError is set when an agent's own (non-npm) update manifest could
	// not be read. npm check failures stay silent, but this source is
	// undocumented and worth surfacing when it changes (see agy.md).
	UpdateError string
}

// AgentModeState is the session mode list cached from a config probe.
type AgentModeState struct {
	Modes         []acp.Mode
	CurrentModeID string
}

// Agent status values.
const (
	AgentProbing   = "probing"
	AgentReady     = "ready"
	AgentNeedsAuth = "needs-auth"
	AgentNotACP    = "installed-not-acp"
	AgentMissing   = "not-installed"
	AgentError     = "error"
)

type turnState struct {
	assistant *Message
	// assistants maps a content chunk's messageId to the assistant row it
	// continues. Chunks of one message stay in that row even when tool calls
	// or another message's chunks arrive between them. Agents that do not
	// send messageId leave the map empty and use assistant only.
	assistants map[string]*Message
	tools      map[string]*Message
	// number is the user-turn ordinal this prompt belongs to, and startedAt
	// is when it was sent. Both stay zero for replayed history.
	number    int
	startedAt time.Time
	// startMessage is the first chat row of this turn, so empty-reply checks
	// inspect only the messages this turn produced.
	startMessage int
	// tokensAuthoritative is set when a usage_update inside this turn carried
	// the agent's own session token totals. The prompt result's usage is then
	// already included and must not be added again.
	tokensAuthoritative bool
	// model is the model config value the turn started with. The usage panel
	// books a turn under it, not under whatever the agent later selected, so a
	// report that arrives after a switch still lands on the model that ran.
	model string
	// tps is the latest tokens-per-second report pi's bundled extension sent
	// for this turn (zero when none arrived). summary points at the Took row
	// this turn wrote, so a settled report racing the prompt result can stamp
	// the row after it appears.
	tps     float64
	summary *Message
}

// Subagent is one child session announced by the agent. Its output shares the
// parent chat list but keeps independent streaming and tool-call state, so a
// child tool cannot close the parent's current assistant row.
type Subagent struct {
	ID          string
	ParentID    string
	Title       string
	Description string
	State       string
	StopReason  string
	CWD         string
	CanCancel   bool
	Card        *Message
	// Listed marks a child that also belongs in the Agents tray (OpenCode
	// child sessions, live or restored from history). TrayOnly is the OpenCode
	// subset with no inline RoleSubagent card at all; other live children can
	// be listed beside their card.
	Listed   bool
	TrayOnly bool
	// Task is the prompt the parent sent to the child when the agent exposes
	// it (OpenCode's native `subagent` tool call).
	Task string
	// Error holds a child failure summary when one is available.
	Error string
	// Model and Thinking are the child's model selection when known: OpenCode
	// reports it per session through configOptions (the parent's at spawn for
	// a live child, the child's own on history hydration).
	Model    string
	Thinking string
	// ParentTurn is the parent chat's user-turn ordinal that dispatched this
	// child, shown as the `[N]` prefix in the Agents row.
	ParentTurn int64
	// Tokens and the counters behind it mirror the Agents row's usage fields.
	// pi reports them with the terminal plan record; OpenCode children get
	// them from the CLI's session export once they reach a terminal state or
	// finish history hydration.
	Tokens           int64
	InputTokens      int64
	OutputTokens     int64
	ThoughtTokens    int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	// usageLoading and usageLoaded track the one-shot OpenCode child usage
	// lookup for the current terminal run; a later follow-up resets loaded.
	usageLoading bool
	usageLoaded  bool
	// StartedAt and EndedAt bracket a live child for the Agents row clock and
	// the final duration. Restored history leaves them zero because replay
	// carries no wall-clock start.
	StartedAt time.Time
	EndedAt   time.Time
	// order is the child's creation order in the parent chat. It keeps tray
	// rows stable without depending on an inline card's message id.
	order int
	// Hydrating and Hydrated track the background replay of a child session
	// restored from an OpenCode parent history.
	Hydrating bool
	Hydrated  bool
	// Live means the child reports its own lifecycle (OpenCode's child-update
	// channel). The parent prompt result must not force-complete it.
	Live bool
	// spawnTurn is the parent turn that started this child. A deferred Took
	// row only waits for children of its own turn, not for unrelated
	// background work from an earlier prompt.
	spawnTurn *turnState
	// Transcript is the scroll position of the child's transcript window
	// inside its card. It keeps the place while the card scrolls out of
	// view and follows the end while live rows keep arriving.
	Transcript mui.ListState

	turn     *turnState
	incoming *Message
}

// App is the root UI state.
type App struct {
	Version   string
	Resources string
	// DataDir is the persistent app directory, empty for in-memory runs.
	DataDir       string
	Agents        []agent.LaunchSpec
	AgentIndex    int
	AgentStatuses []AgentStatus
	// AgentConfigs caches each ready agent's session config options (the
	// model/thinking selects behind the composer chip) from a throwaway
	// session/new during discovery, so a draft can pick them before it
	// connects. Keyed by agent ID. The cache is refreshed from live sessions
	// and by reopening the model panel; ACP has no provider-readiness call,
	// so the agent's current model list is the only availability signal.
	AgentConfigs map[string][]acp.ConfigOption
	// AgentModes caches the session modes returned by the same throwaway
	// session/new, so the mode chip is visible in a draft instead of only
	// after the first connect. Keyed by agent ID.
	AgentModes map[string]AgentModeState
	// AgentModelConfigs caches, per agent and model value, the config
	// options the agent returned for that model. ACP only reports thinking
	// levels for a session's current model, so this is what lets a draft
	// show another model's levels without connecting. It is persisted in
	// model-config.json, and a later startup sweeps only new models.
	AgentModelConfigs map[string]map[string]modelconfig.Model
	Env               agent.Environment
	Resolving         bool
	ResolveError      string

	// Workspace is the draft workspace used when no chat exists. An open
	// chat carries its own workspace.
	Workspace      string
	WorkspaceError string

	// Workspaces is the ordered list of folders shown in the sidebar.
	// Collapsed and Expanded hold the sidebar state of each workspace.
	// RemovedWorkspaces soft-deletes groups: they stay in the list (and in
	// settings.json) but are hidden until they are shown again.
	Workspaces            []string
	WorkspaceCollapsed    map[string]bool
	WorkspaceExpanded     map[string]bool
	RemovedWorkspaces     map[string]bool
	ShowRemovedWorkspaces bool
	WorkspaceMenuOpen     string
	SidebarOpen           bool
	GitPanelOpen          bool
	// RightTab selects the right column: "git" or "files". The panel width
	// and open/closed state are shared, so tabs never stack.
	RightTab string
	Git      gitPanelState
	Files    filePanelState
	// ProtolabOpen shows the full-width Protolab web UI in place of the
	// conversation and side panels. protolabView is its embedded web view,
	// created with the window and destroyed with it.
	ProtolabOpen      bool
	protolabView      *mygo.WebView
	protolabHostTheme string

	Chats  []*Chat
	Active int

	RenameOpen      bool
	RenameChat      *Chat
	RenameSaved     bool
	RenameAgentID   string
	RenameSessionID string
	RenameText      string

	// ForceStopChat owns the confirmation dialog for stopping an agent
	// process by hand, opened from a conversation's row.
	ForceStopOpen bool
	ForceStopChat *Chat

	// SettingsOpen shows the settings panel. SettingsSection is the selected
	// category in its left column.
	SettingsOpen    bool
	SettingsSection string
	// AgyProvider is the saved gateway for Antigravity; AgyProviderDraft is
	// the panel's editable copy. The model list is a real list, so the panel
	// edits entries (one id plus its free-text reasoning effort and optional
	// token limits) instead of text; the draft's add field is what "Add model"
	// reads, and the per-model maps hold each row's fields while they are being
	// typed. The app writes the values to <data>/agy-provider.env and gives
	// them only to new agy processes. Existing gateway sessions use the
	// bridge's updated configuration without replacing their child environment.
	AgyProvider           agyprovider.Config
	AgyProviderDraft      agyprovider.Config
	AgyProviderModelInput string
	// The per-model editor texts are keyed by model id so a row keeps what was
	// typed before the draft was normalized.
	AgyProviderReasoning       map[string]string
	AgyProviderContextWindow   map[string]string
	AgyProviderMaxOutputTokens map[string]string
	AgyProviderModelsFetch     string
	AgyProviderNotice          string
	// agyBridge is the loopback Gemini gateway of a provider that speaks
	// another protocol. It starts on first use and stops with the app.
	agyBridge agyBridge
	// Appearance is the light/dark choice (system, light or dark). Theme
	// names the colors (default, nord, solarized, catppuccin, claude, green,
	// green-soft, vscode, everforest, one-dark or tokyo-night). Both are
	// persisted in settings.json and applied in View.
	Appearance string
	Theme      string
	// Language is the language the app shows: system (the desktop's
	// preference), en or zh-Hans. It is persisted in settings.json and drives
	// both the app's own messages (internal/i18n) and MyGo's.
	Language string
	// Fonts scales each text area: the workspace list, the conversation, the
	// composer and the Git panel. It is persisted in settings.json.
	Fonts settings.Fonts
	// ViewerWidth is the floating file viewer's width after the user drags its
	// left edge. Zero follows the window; the value is persisted.
	ViewerWidth float32
	// SidebarWidth and RightPanelWidth are the columns' widths after the user
	// drags their inner edge. Zero follows the built-in width; both are
	// persisted and clamped again to the room each window has.
	SidebarWidth    float32
	RightPanelWidth float32
	// NotificationsEnabled gates desktop notifications. It defaults to on and
	// is persisted in settings.json.
	NotificationsEnabled bool
	// NotificationTestNotice is the result of the test button, shown under it.
	NotificationTestNotice string
	// Webhook posts the notification events to a Feishu (Lark) group through
	// a custom bot, so a phone hears about a finished turn while the app is
	// elsewhere. It is independent of the desktop switches above and is
	// persisted in settings.json.
	Webhook settings.Webhook
	// WebhookNotice is the result of the webhook test button, shown under it.
	WebhookNotice string
	// webhookSend posts one message; nil uses the Feishu client (see
	// notify.go). Tests replace it to record what the app would send.
	webhookSend func(address, secret string, message feishu.Message) error
	// DockBadgeEnabled gates the Dock icon badge. It defaults to on and is
	// persisted in settings.json.
	DockBadgeEnabled bool
	// dockBadgeCount is the badge last sent to the platform; -1 means none
	// was sent yet. Comparing against it keeps UI updates from calling the
	// platform when the count did not change.
	dockBadgeCount int
	// OneOff is the saved native API configuration for small UI tasks, such
	// as summarizing a thinking block. It uses no agent or ACP session.
	OneOff settings.OneOff
	// OneOffDraft and OneOffNotice belong to the settings editor. Closing and
	// reopening Settings discards unsaved edits, as for Antigravity providers.
	OneOffDraft  settings.OneOff
	OneOffNotice string
	// Model catalogs and API test replies are transient editor state, never
	// persisted. Generations keep late checks from overwriting newer edits.
	OneOffModels        []string
	OneOffModelsBusy    bool
	OneOffModelsNotice  string
	OneOffTestBusy      bool
	OneOffTestNotice    string
	OneOffTestResult    string
	oneOffModelsVersion uint64
	oneOffModelsCancel  context.CancelFunc
	oneOffTestVersion   uint64
	oneOffTestCancel    context.CancelFunc
	// oneOffListModels fetches directly from the draft endpoint. Nil uses
	// oneshot.ListModels; tests can replace it without network access.
	oneOffListModels func(context.Context, oneshot.Config) ([]string, error)
	// oneOffRun makes a direct one-off API call. Tests inject it; New defaults
	// to oneshot.RunResult.
	oneOffRun func(context.Context, oneshot.Request) (oneshot.Result, error)
	// QuickMessages are the prompts the composer's message button offers.
	// They are persisted in settings.json; a new app starts with the
	// built-in list, and deleting every entry is kept as an empty list.
	QuickMessages []settings.QuickMessage
	// The settings editor's draft. QuickMessageEditing marks an edit of
	// QuickMessageEditIndex; otherwise Save appends a new message.
	// QuickMessageEditorHeight is how tall the message box is in DIPs, which
	// the user drags by the grip above it. Zero keeps its built-in height; the
	// value is persisted with the other quick message settings.
	QuickMessageTitle        string
	QuickMessageText         string
	QuickMessageEditorHeight float32
	QuickMessageEditing      bool
	QuickMessageEditIndex    int
	QuickMessageNotice       string

	SavedLoading  bool
	SavedError    string
	SavedSessions []savedSession
	ShowDeleted   bool
	SavedMenuOpen string
	// savedVersions keeps the latest session/list generation per agent, so a
	// slow result cannot overwrite a newer one for the same agent.
	savedVersions map[string]int
	// savedSynced records the agents whose session/list was imported once
	// after they connected, replacing the old manual refresh button.
	savedSynced map[string]bool

	// Archived is the local session index. SavedSessions is the UI view of
	// it, sorted for the sidebar. archive is nil when DataDir is empty.
	Archived []archive.Session
	// ArchivedOneOffs is the usage of one-off calls (summaries and API tests) that
	// ran outside every session. They live at the archive's top level because
	// no session owns them, and the usage panel books them beside the turns.
	ArchivedOneOffs []archive.OneOff
	archive         *archive.Store

	SettingsWarning string

	// ImagePreview is the attachment shown enlarged by imagePreviewDialog,
	// and DiagramPreview the Mermaid diagram a click on its picture opened.
	ImagePreview   *Attachment
	DiagramPreview *mermaidDiagram
	ImageOpen      bool
	// ImageView is the preview's zoom and placement, kept while it is open.
	ImageView imageView
	// ImageNotice is the preview's last download result, ImageNoticeErr
	// coloring it as an error.
	ImageNotice    string
	ImageNoticeErr bool

	Permission      *permissionPrompt
	PermissionOpen  bool
	permissionQueue []*permissionPrompt
	// questionInputFocused keeps the composer from stealing focus back while
	// the user types into an elicitation "Other" field above it.
	questionInputFocused bool

	MD markdown.Options
	// ViewerMD renders Markdown previews in the floating viewer card with the
	// right panel's font scale. It is a separate Options value because
	// markdown.Options contains a sync.Map and must not be copied.
	ViewerMD markdown.Options
	// mermaidCache keeps parsed Mermaid diagrams for redraws. The hooks in
	// mermaid.go fill both Options' Code maps before a frame.
	mermaidCache mermaidCache
	// suppressSubagentTag hides the per-row child attribution while a row is
	// drawn inside its subagent card, whose header already names the child.
	// It is draw state, set only around the transcript window's rows.
	suppressSubagentTag bool

	chatsMu  sync.Mutex
	nextChat int
	// win is the open window, nil while the app runs in the background.
	win     *mygo.Window
	postMu  sync.Mutex
	pending []func()
	// updateWin is the last window, kept after it closed: MyGo runs
	// Window.Update closures on the UI thread without drawing a closed
	// window, so background updates keep landing while no window is open.
	// It is nil until the first window exists (tests).
	updateWin *mygo.Window
	closed    atomic.Bool
	// deferredActive tells the background settle sleeper that some chat has
	// a deferred turn. It only posts to the UI thread while true, so an idle
	// app does not redraw five times a second.
	deferredActive atomic.Bool
	shutdownOnce   sync.Once
	cleanup        sync.WaitGroup

	lifeCtx    context.Context
	lifeCancel context.CancelFunc

	sessionsMu sync.Mutex
	sessions   map[*session.Session]struct{}

	// sharedMu guards sharedProcesses, one reusable agent process per agent
	// that supports several ACP sessions (OpenCode). Each entry has its own
	// mutex so starting a second conversation attaches while the first is
	// still connecting instead of spawning a second process.
	sharedMu        sync.Mutex
	sharedProcesses map[string]*sharedProcess

	discoverMu     sync.Mutex
	discoverCancel context.CancelFunc

	injectedAgents bool
	// discoveryStarted keeps a reopened window from probing the agents
	// again; discovery runs once per app, not once per window.
	discoveryStarted       bool
	resolveOpts            agent.ResolveOptions
	probeAgent             func(context.Context, agent.LaunchSpec) error
	probeConfig            func(context.Context, agent.LaunchSpec) (session.Info, error)
	probeModels            func(context.Context, agent.LaunchSpec, session.ModelProbe) (session.Info, error)
	checkUpdates           func(context.Context, []updatecheck.Target) map[string]updatecheck.Result
	loadSubagentTranscript func(context.Context, *session.Session, string, string) (session.Info, []session.Event, error)
	loadSubagentUsage      func(context.Context, *session.Session, string, string) (session.OpenCodeChildUsage, error)
	readClipboardImage     func() []byte
	openImages             func() ([]string, error)
	fileIndexer            func(string) ([]string, error)
	revealItem             func(string)
	openTerminal           func(terminal.Request) error
	// notify shows a desktop notification. Nil uses mygo (see notify.go);
	// tests replace it to capture what the app would show.
	notify func(desktopNotification)
	// setDockBadge shows n on the Dock icon. Nil uses mygo (see badge.go);
	// tests replace it to capture the count.
	setDockBadge func(int)
	// isFocused overrides the window's focus state in tests; nil asks the
	// window.
	isFocused func() bool

	// agentConfigAt and agentConfigBusy throttle config probes. Both are
	// UI-thread state; background probes only post their result back.
	agentConfigAt   map[string]time.Time
	agentConfigBusy map[string]bool

	settings         *settings.Store
	settingsPaths    settings.Paths
	preferredAgentID string
	// preferredLanguages are the user's languages at startup, which the
	// System language setting picks from, and onLanguage gives the chosen
	// setting to main for MyGo's own strings (both from Options).
	preferredLanguages []string
	onLanguage         func(string)
	// lastSelections remembers the model-panel values and session mode per
	// agent, so a new draft starts where the last conversation left off. It
	// is loaded from settings.json and rewritten by rememberSelection.
	lastSelections map[string]settings.Selection
	// modelConfig persists AgentModelConfigs; nil when there is no data
	// directory.
	modelConfig *modelconfig.Store
	// Usage is the usage panel's settings: model prices, model groups and the
	// display mode, persisted in usage.json. The numbers themselves are not
	// here: the panel sums the per-turn rows the session archive keeps
	// (App.Archived), so a restart and the sidebar's saved list agree by
	// construction (see docs/design/usage.md).
	Usage usage.File
	// The overview and its separate settings panel are mutually exclusive.
	// UsageHover is the last inspected day/month (initially today/this month),
	// UsageRow discloses one of its top ten models, and UsageTab selects the
	// settings category. These are UI state, not ledger entries.
	UsageOpen          bool
	UsageSettingsOpen  bool
	UsageTab           string
	UsageHover         string
	UsageChartIndex    int
	UsageChartCurrency string // Cost bars show one currency at a time; not persisted.
	UsageRow           string
	UsageModelFilter   string
	UsageGroupIndex    int
	UsageGroupName     string
	UsageGroupModels   string
	UsageGroupRates    usageRateDraft
	UsageGroupNotice   string
	// UsageNotice is the last settings write problem, shown under the panel.
	UsageNotice string
	// Subscriptions holds the saved OpenCode Go and Command Code API keys.
	// SubscriptionKeyDrafts are the editable inputs in the subscription
	// settings panel; snapshots and notices are transient per-key state held
	// in memory only. SubscriptionOpen is the usage panel and
	// SubscriptionSettingsOpen its separate key editor, mirroring Usage.
	Subscriptions            settings.Subscriptions
	SubscriptionKeyDrafts    subscriptionKeyDrafts
	SubscriptionOpen         bool
	SubscriptionSettingsOpen bool
	SubscriptionStates       map[string]*subscriptionState
	SubscriptionNotice       string
	// fetchSubscription queries one provider's usage. Nil uses
	// subscriptions.Fetch; tests replace it to stay offline.
	fetchSubscription func(context.Context, string, string) (subscriptions.Snapshot, error)
	// Archive/settings writes invalidate these caches, even when an existing
	// turn is corrected without changing the number of entries. The series
	// key also includes the local month/year boundary.
	usageSeriesCache usage.Series
	usageSeriesKey   string
	usageChartCache  usageChartData
	usageModelsCache []usage.Bucket
	usageStore       *usage.Store
	// subagentDir holds one state file per pi conversation for the installed
	// delegate extension: the model the composer pinned for its children. It
	// is created on first use and removed on shutdown, so it holds runtime
	// state only; settings.json remembers the pick itself.
	subagentDirOnce sync.Once
	subagentDir     string

	logDir     string
	logsMu     sync.Mutex
	logs       map[string]*logs.Log
	logsClosed bool

	next int
}

// New creates the root state. Discovery starts when Attach is called, or
// immediately for injected agents.
func New(opts Options) *App {
	version := opts.Version
	if version == "" {
		version = "dev"
	}
	workspace := strings.TrimSpace(opts.Workspace)
	if workspace == "" {
		if home, err := os.UserHomeDir(); err == nil {
			workspace = home
		}
	}
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	a := &App{
		Version:            version,
		lifeCtx:            lifeCtx,
		lifeCancel:         lifeCancel,
		Resources:          opts.Resources,
		DataDir:            strings.TrimSpace(opts.DataDir),
		Workspace:          workspace,
		Active:             -1,
		SidebarOpen:        true,
		GitPanelOpen:       true,
		RightTab:           rightTabGit,
		Git:                gitPanelState{TopHeight: defaultGitTopHeight},
		Files:              newFilePanelState(""),
		MD:                 markdown.Options{},
		sessions:           make(map[*session.Session]struct{}),
		sharedProcesses:    make(map[string]*sharedProcess),
		logs:               make(map[string]*logs.Log),
		resolveOpts:        opts.Resolve,
		preferredLanguages: append([]string(nil), opts.PreferredLanguages...),
		onLanguage:         opts.OnLanguage,
		probeAgent:         opts.ProbeAgent,
		checkUpdates:       updatecheck.Check,
		injectedAgents:     opts.Agents != nil,
		probeConfig:        session.ProbeConfig,
		probeModels:        session.ProbeConfigModels,
		Workspaces:         []string{},
		AgentConfigs:       make(map[string][]acp.ConfigOption),
		AgentModes:         make(map[string]AgentModeState),
		AgentModelConfigs:  make(map[string]map[string]modelconfig.Model),
		agentConfigAt:      make(map[string]time.Time),
		agentConfigBusy:    make(map[string]bool),
		WorkspaceCollapsed: make(map[string]bool),
		WorkspaceExpanded:  make(map[string]bool),
		RemovedWorkspaces:  make(map[string]bool),
		savedSynced:        make(map[string]bool),
		lastSelections:     make(map[string]settings.Selection),

		Appearance:           AppearanceSystem,
		Theme:                ThemeDefault,
		Language:             i18n.System,
		Fonts:                defaultFontScales(),
		QuickMessages:        settings.DefaultQuickMessages(),
		NotificationsEnabled: true,
		DockBadgeEnabled:     true,
		dockBadgeCount:       -1,
	}
	if opts.Agents != nil {
		a.Agents = append([]agent.LaunchSpec(nil), opts.Agents...)
		a.Resolving = false
		for _, spec := range a.Agents {
			a.AgentStatuses = append(a.AgentStatuses, AgentStatus{ID: spec.ID, Name: spec.Name, Version: spec.Version, Status: AgentReady})
		}
	} else {
		a.Resolving = true
	}
	if a.probeAgent == nil {
		a.probeAgent = func(ctx context.Context, spec agent.LaunchSpec) error {
			_, err := session.Probe(ctx, spec)
			return err
		}
	}
	if opts.ProbeConfig != nil {
		a.probeConfig = opts.ProbeConfig
		// An injected config probe is the whole probe: tests that replace it
		// do not expect a second, real agent process for the model sweep.
		a.probeModels = nil
	}
	if opts.ProbeModels != nil {
		a.probeModels = opts.ProbeModels
	}
	if opts.CheckUpdates != nil {
		a.checkUpdates = opts.CheckUpdates
	}
	a.loadSubagentTranscript = opts.LoadSubagentTranscript
	if a.loadSubagentTranscript == nil {
		a.loadSubagentTranscript = func(ctx context.Context, s *session.Session, sessionID, cwd string) (session.Info, []session.Event, error) {
			if s == nil {
				return session.Info{}, nil, context.Canceled
			}
			return s.LoadChildTranscript(ctx, sessionID, cwd)
		}
	}
	a.loadSubagentUsage = opts.LoadSubagentUsage
	if a.loadSubagentUsage == nil {
		a.loadSubagentUsage = func(ctx context.Context, s *session.Session, sessionID, cwd string) (session.OpenCodeChildUsage, error) {
			if s == nil {
				return session.OpenCodeChildUsage{}, context.Canceled
			}
			return s.LoadOpenCodeChildUsage(ctx, sessionID, cwd)
		}
	}
	a.oneOffRun = opts.OneOffRun
	if a.oneOffRun == nil {
		a.oneOffRun = oneshot.RunResult
	}
	a.fetchSubscription = opts.FetchSubscription
	if a.fetchSubscription == nil {
		a.fetchSubscription = subscriptions.Fetch
	}
	a.readClipboardImage = opts.ReadClipboardImage
	if a.readClipboardImage == nil {
		a.readClipboardImage = mygo.Clipboard.ReadImage
	}
	a.openImages = opts.OpenImages
	a.fileIndexer = opts.FileIndex
	if a.fileIndexer == nil {
		a.fileIndexer = scanWorkspaceFiles
	}
	a.revealItem = opts.RevealItem
	if a.revealItem == nil {
		a.revealItem = func(path string) { mygo.Shell.ShowItemInFolder(path) }
	}
	a.openTerminal = opts.OpenTerminal
	if a.openTerminal == nil {
		a.openTerminal = terminal.Open
	}
	a.loadSettings(opts.DataDir, strings.TrimSpace(opts.Workspace) == "")
	a.loadSessionArchive(opts.DataDir)
	a.loadModelConfigs(opts.DataDir)
	a.loadUsage(opts.DataDir)
	a.ensureWorkspace(a.Workspace)
	if opts.Agents != nil {
		a.AgentIndex = a.agentIndex(a.preferredAgentID)
	}
	if a.resolveOpts.Shell == "" {
		a.resolveOpts.Shell = firstNonEmpty(os.Getenv("ACP_GUI_SHELL"), a.settingsPaths.Shell)
	}
	if a.resolveOpts.NodePath == "" {
		a.resolveOpts.NodePath = firstNonEmpty(os.Getenv("ACP_GUI_NODE"), a.settingsPaths.Node)
	}
	if a.resolveOpts.PiPath == "" {
		a.resolveOpts.PiPath = firstNonEmpty(os.Getenv("ACP_GUI_PI"), a.settingsPaths.Pi)
	}
	if a.resolveOpts.CommandCodePath == "" {
		a.resolveOpts.CommandCodePath = firstNonEmpty(os.Getenv("ACP_GUI_COMMAND_CODE"), a.settingsPaths.CommandCode)
	}
	if a.resolveOpts.CodexPath == "" {
		a.resolveOpts.CodexPath = firstNonEmpty(os.Getenv("ACP_GUI_CODEX"), a.settingsPaths.Codex)
	}
	if a.resolveOpts.OpenCodePath == "" {
		a.resolveOpts.OpenCodePath = firstNonEmpty(os.Getenv("ACP_GUI_OPENCODE"), a.settingsPaths.OpenCode)
	}
	if a.resolveOpts.AgyPath == "" {
		a.resolveOpts.AgyPath = firstNonEmpty(os.Getenv("ACP_GUI_AGY"), a.settingsPaths.Agy)
	}
	// Start with a draft conversation so the compose box and its controls are
	// visible; the first message connects it.
	// The initial draft expands its group. Capture the persisted state first
	// and re-apply it, so a collapsed workspace stays collapsed across
	// restarts.
	collapsed := append([]string(nil), a.collapsedWorkspaceList()...)
	a.newChatTabIn(a.defaultWorkspace())
	for _, workspace := range collapsed {
		a.WorkspaceCollapsed[workspace] = true
	}
	a.startIdleSleeper()
	a.startDeferredSettleSleeper()
	return a
}

// loadSettings restores saved preferences. Its warnings never block startup:
// defaults stay in place and the toolbar shows the problem.
func (a *App) loadSettings(dataDir string, workspaceDefault bool) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	a.settings = settings.Open(filepath.Join(dataDir, "settings.json"))
	a.logDir = filepath.Join(dataDir, "logs")
	file, err := a.settings.Load()
	if err != nil {
		a.SettingsWarning = err.Error()
	}
	a.settingsPaths = file.Paths
	a.preferredAgentID = file.LastAgent
	a.AgyProvider = file.AgyProvider
	if err := a.refreshAgyEnvFile(); err != nil {
		a.SettingsWarning = strings.TrimSpace(strings.Join([]string{a.SettingsWarning, err.Error()}, "\n"))
	}
	if len(file.LastSelections) > 0 {
		a.lastSelections = file.LastSelections
	}
	a.Appearance = normalizeAppearance(file.Appearance)
	a.Theme = normalizeTheme(file.Theme)
	a.Language = i18n.Normalize(file.Language)
	a.applyLanguage()
	a.Fonts = normalizeFontScales(file.Fonts)
	a.ViewerWidth = normalizeViewerWidth(file.ViewerWidth)
	a.SidebarWidth = normalizeSidebarWidth(file.SidebarWidth)
	a.RightPanelWidth = normalizeRightPanelWidth(file.RightPanelWidth)
	a.NotificationsEnabled = file.Notifications
	a.DockBadgeEnabled = file.DockBadge
	a.Webhook = file.Webhook.Normalize()
	a.OneOff = file.OneOff.Normalize()
	a.loadOneOffDraft()
	a.Subscriptions = file.Subscriptions.Normalize()
	a.QuickMessages = file.QuickMessages
	a.QuickMessageEditorHeight = normalizeQuickMessageEditorHeight(file.QuickMessageEditorHeight)
	for _, workspace := range file.Workspaces {
		a.ensureWorkspace(workspace)
	}
	for _, workspace := range file.RemovedWorkspaces {
		// Keep the record addressable so "Show removed" can restore it.
		a.ensureWorkspace(workspace)
		a.markWorkspaceRemoved(workspace)
	}
	if a.WorkspaceCollapsed == nil {
		a.WorkspaceCollapsed = make(map[string]bool)
	}
	for _, workspace := range file.CollapsedWorkspaces {
		a.WorkspaceCollapsed[workspace] = true
	}
	if workspaceDefault && file.LastWorkspace != "" {
		a.Workspace = file.LastWorkspace
	}
	// The draft must not target a removed group, otherwise new sessions would
	// land in a workspace the sidebar does not show.
	if workspaceDefault && a.workspaceRemoved(a.Workspace) {
		a.Workspace = a.firstVisibleWorkspace()
		if a.Workspace == "" {
			if home, err := os.UserHomeDir(); err == nil {
				a.Workspace = home
			}
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// Attach gives the app its window and starts discovery once. Call it on the
// main thread after the window exists. Updates posted while no window was
// open apply before the new window draws its first frame.
func (a *App) Attach(win *mygo.Window) {
	a.postMu.Lock()
	a.win = win
	a.updateWin = win
	// Probe the agents once: a reopened window keeps the discovery results.
	discover := !a.injectedAgents && !a.discoveryStarted
	a.discoveryStarted = true
	pending := a.pending
	a.pending = nil
	a.postMu.Unlock()
	for _, fn := range pending {
		fn()
	}
	win.OnFocus(func() {
		a.clearActiveUnread()
		a.refreshGitOnFocus()
		a.refreshFilesOnFocus()
	})
	// Repaint the badge for this run: a count cached before the first
	// window would otherwise look unchanged and never reach the platform.
	// Reopening the window shows the active chat, so what finished while it
	// was closed is read again.
	a.dockBadgeCount = -1
	a.clearActiveUnread()
	a.updateDockBadge()
	if discover {
		a.startDiscovery()
	}
	a.attachProtolab(win)
}

// Detach forgets win after it closed, so dialogs no longer reach a destroyed
// window. Updates keep posting through it (see updateWin): the app and its
// agents run on in the background until the app quits.
func (a *App) Detach(win *mygo.Window) {
	a.postMu.Lock()
	if a.win == win {
		a.win = nil
	}
	if a.protolabView != nil && a.protolabView.Window() == win {
		a.protolabView = nil
		a.protolabHostTheme = ""
	}
	a.postMu.Unlock()
}

func (a *App) window() *mygo.Window {
	a.postMu.Lock()
	defer a.postMu.Unlock()
	return a.win
}

// Post runs fn on the UI thread and redraws, or only runs it while the app
// has no window. Before the first window exists (tests), fn is queued for
// Flush.
func (a *App) Post(fn func()) {
	if fn == nil || a.closed.Load() {
		return
	}
	a.postMu.Lock()
	win := a.win
	if win == nil {
		// No window: land the update through the closed one without a
		// redraw, or queue it until the first window exists (tests).
		win = a.updateWin
	}
	if win == nil {
		a.pending = append(a.pending, fn)
		a.postMu.Unlock()
		return
	}
	a.postMu.Unlock()
	win.Update(fn)
}

// Flush applies queued updates in tests that have no window.
func (a *App) Flush() {
	a.postMu.Lock()
	pending := a.pending
	a.pending = nil
	a.postMu.Unlock()
	for _, fn := range pending {
		fn()
	}
}

// shutdownSessionGrace bounds the total time Shutdown waits for all session
// closes together. Sessions are closed concurrently, and each Close already
// sends SIGTERM, SIGKILLs after the grace period and reaps the group, so five
// seconds covers the kill phase; past that we stop blocking application exit
// and leave any surviving process groups to the OS.
const shutdownSessionGrace = 5 * time.Second

// Shutdown stops a pending connect and closes every agent process group.
// It is safe to call from OnWillQuit; closing a window does not call it.
func (a *App) Shutdown() {
	a.shutdownOnce.Do(func() {
		a.persistSettings()
		// Set closed and take the session snapshot under the same lock
		// trackSession uses, so a session cannot slip in after the
		// snapshot and escape cleanup.
		a.sessionsMu.Lock()
		a.closed.Store(true)
		sessions := make([]*session.Session, 0, len(a.sessions))
		for s := range a.sessions {
			sessions = append(sessions, s)
		}
		a.sessionsMu.Unlock()

		for _, chat := range a.chatsSnapshot() {
			chat.cancelConnect()
		}
		a.lifeCancel()
		a.cancelDiscovery()
		// Close the sessions concurrently so exit time does not grow with the
		// number of agents, and wait for a bounded total instead of N times
		// the per-session close budget.
		var wg sync.WaitGroup
		for _, s := range sessions {
			wg.Add(1)
			go func(s *session.Session) {
				defer wg.Done()
				_ = s.Close()
			}(s)
		}
		closed := make(chan struct{})
		go func() {
			wg.Wait()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(shutdownSessionGrace):
		}
		a.closeSharedProcesses()
		a.closeAgyBridge()
		a.cleanup.Wait()
		// The delegate extensions are gone with their processes; the runtime
		// files that carried their picks can go too.
		a.releasePiSubagentStates()
		a.closeLogs()
	})
}

// trackSession registers a session before it is posted to the UI so that a
// concurrent shutdown can still clean it up.
func (a *App) trackSession(s *session.Session) bool {
	a.sessionsMu.Lock()
	if a.closed.Load() {
		a.sessionsMu.Unlock()
		// Shutdown may already be waiting for connect goroutines. Close
		// synchronously so the process group is gone when it returns.
		_ = s.Close()
		return false
	}
	a.sessions[s] = struct{}{}
	a.sessionsMu.Unlock()
	return true
}

func (a *App) untrackSession(s *session.Session) {
	a.sessionsMu.Lock()
	delete(a.sessions, s)
	a.sessionsMu.Unlock()
}

func (a *App) nextID() int {
	a.next++
	return a.next
}

func (a *App) nextChatID() int {
	a.nextChat++
	return a.nextChat
}

// View builds the window: a collapsible workspace sidebar, a title bar, the
// conversation with its composer, the collapsible right column, and the rail
// of tab icons at the window's right edge.
func (a *App) View(c *mui.Context) {
	a.applyTheme(c)
	a.installMermaidHooks()
	// Markdown headings and code are sized in ems of this body size, so one
	// value scales the whole message while keeping its hierarchy.
	a.MD.Theme = &markdown.Theme{FontSize: a.chatBodyFont(c)}
	a.ViewerMD.Theme = &markdown.Theme{FontSize: a.gitFont(c.Theme().FontSize)}
	a.syncWorkspaces()
	chat := a.activeChat()
	var rows []*Message
	if chat != nil {
		rows = conversationRows(chat)
		chat.rows = rows
		chat.list.Key = func(i int) any { return rows[i].ID }
		chat.list.FollowEnd = true
		chat.list.FollowAnimation = &mui.Smooth
	}

	mui.Row(c).Fill().Children(func() {
		if a.SidebarOpen {
			a.sidebar(c)
		}
		a.conversation(c, chat, rows)
		if a.GitPanelOpen {
			switch a.RightTab {
			case rightTabFiles:
				a.fileViewerPopover(c, a.filePanel(c))
			default:
				// The diff floats over the conversation with its right edge on
				// the panel's left edge, so the panel stays visible and usable.
				a.gitDiffPopover(c, a.gitPanel(c))
			}
		}
		// Protolab is an overlay: the conversation stays mounted under it, so
		// leaving Protolab does not rebuild the message list or restart its
		// follow animation (which made the back button feel stuck).
		if a.ProtolabOpen {
			a.protolabPanel(c)
		}
		a.rightRail(c)
	})

	a.gitDiscardDialog(c)
	a.gitBranchCreateDialog(c)
	if chat != nil {
		a.jumpDialog(c, chat)
		a.subagentDetailDialog(c, chat)
	}
	a.permissionDialog(c)
	a.settingsDialog(c)
	a.usageDialog(c)
	a.subscriptionsDialog(c)
	a.renameDialog(c)
	a.forceStopDialog(c)
	a.fileCreateDialog(c)
	a.fileRenameDialog(c)
	a.fileDeleteDialog(c)
	a.imagePreviewDialog(c)
}

// conversation is the middle column: its bar, messages and composer.
func (a *App) conversation(c *mui.Context, chat *Chat, rows []*Message) {
	column := mui.Column(c).Grow(1).FillHeight().Background(c.Theme().Background)
	column.Children(func() {
		a.header(c)
		a.banner(c)
		if chat == nil {
			mui.Column(c).Grow(1).Children(func() { a.emptyState(c) })
			return
		}
		mui.Box(c).Grow(1).Children(func() {
			mui.List(c, &chat.list, len(rows), func(i int) {
				a.message(c, chat, rows[i])
			}).Fill().Padding(16, 20).Gap(16).Justify(mui.End).Children(func() {
				if len(rows) == 0 {
					a.emptyState(c)
				}
			})
			a.jumpToLatestButton(c, chat)
			a.turnTimer(c, chat)
		})
		if a.commandOpen(chat) {
			a.commandPalette(c, chat)
		}
		a.composer(c)
	})
	// The sidebar's drag grip sits on the conversation's left edge, on this
	// side of the border: the sidebar's own edge belongs to its scroll bar's
	// track. It is a child of this column, so floating cards built later
	// cover it instead of the grip covering them.
	if a.SidebarOpen {
		column.Children(func() { a.sidebarResizeHandle(c) })
	}
}

// header is the conversation bar: sidebar toggle, title and the session
// actions. Agent discovery details stay in the sidebar footer.
func (a *App) header(c *mui.Context) {
	t := c.Theme()
	chat := a.activeChat()
	title := T("New conversation")
	if chat != nil {
		title = chat.name()
	}
	mui.Row(c).Height(60).Gap(8).Padding(0, 16).AlignItems(mui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		icon, label := menuIcon, T("Show sidebar")
		if a.SidebarOpen {
			icon, label = chevronLeftIcon, T("Hide sidebar")
		}
		// A fixed square and SVG face avoid font-dependent advances and baselines.
		toggle := quietButtonBase(c, label).Size(26, 26).Padding(0).Shrink(0).Center().Tooltip(label)
		toggle.Children(func() {
			mui.Icon(c, icon).Size(16, 16).Shrink(0).AccessHidden(true)
		})
		if toggle.Clicked() {
			a.SidebarOpen = !a.SidebarOpen
		}
		mui.Column(c).Gap(1).Grow(1).MinWidth(0).Children(func() {
			mui.Row(c).Gap(6).AlignItems(mui.Center).MinWidth(0).Children(func() {
				if chat != nil {
					agentBadge(c, chat.Agent.ID, 13)
				}
				// Let layout cut the title to the room the actions leave, so it
				// ellipsizes by width instead of at a fixed rune count.
				mui.Text(c, title).FontSize(15).Bold().SingleLine().MinWidth(0)
				a.resumeInTerminalAction(c, chat)
			})
			sub := a.statusLine()
			if chat != nil && strings.TrimSpace(chat.Workspace) != "" {
				if sub != "" {
					sub += " · "
				}
				sub += filepath.Base(chat.Workspace)
			}
			if sub != "" {
				mutedText(c, sub, 10).SingleLine().MinWidth(0)
			}
		})
		a.headerActions(c, chat)
	})
}

func (a *App) headerActions(c *mui.Context, chat *Chat) {
	if chat == nil {
		return
	}
	action := func(label, tip string) mui.Element {
		return quietButton(c, label).Label(tip).FontSize(11)
	}
	if chat.Connecting {
		mutedText(c, T("Connecting…"), 11)
		if action(T("Cancel"), T("Cancel connecting")).Clicked() {
			a.Disconnect()
		}
		return
	}
}

// banner shows errors and warnings right below the title bar.
func (a *App) banner(c *mui.Context) {
	t := c.Theme()
	var lines []string
	if msg := a.errorLine(); msg != "" {
		lines = append(lines, msg)
	}
	if len(a.Env.Warnings) > 0 {
		lines = append(lines, strings.Join(a.Env.Warnings, "; "))
	}
	if a.SettingsWarning != "" {
		lines = append(lines, Tf("Settings: %s", a.SettingsWarning))
	}
	if len(lines) == 0 {
		return
	}
	mui.Column(c).Gap(3).Padding(6, 16).Children(func() {
		color := t.Warning
		if a.errorLine() != "" {
			color = t.Danger
		}
		for _, line := range lines {
			mui.Text(c, line).FontSize(11).TextColor(color).Selectable()
		}
	})
}

func (a *App) statusLine() string {
	chat := a.activeChat()
	switch {
	case a.Resolving:
		return T("Finding agents…")
	case chat != nil && chat.Connecting:
		return Tf("Connecting to %s…", chat.agentName())
	case chat != nil && chat.Session != nil:
		name := chat.agentName()
		version := strings.TrimSpace(chat.Agent.Version)
		if chat.Info.AgentInfo != nil {
			if !agent.IsBuiltinID(chat.Agent.ID) {
				// Custom agents report their own display name. Builtins use
				// their CLI name and version instead: the adapter's
				// agentInfo.version is not the installed CLI version.
				if chat.Info.AgentInfo.Title != "" {
					name = chat.Info.AgentInfo.Title
				} else if chat.Info.AgentInfo.Name != "" {
					name = chat.Info.AgentInfo.Name
				}
				version = chat.Info.AgentInfo.Version
			} else if version == "" && chat.Agent.ID == agent.CommandCodeID {
				version = chat.Info.AgentInfo.Version
			}
		}
		status := Tf("Connected to %s", name)
		if version != "" {
			status += " " + version
		}
		if chat.Info.SessionID == "" {
			return Tf("%s · no active session", status)
		}
		return status + " · " + chat.Info.SessionID
	case a.Env.Summary() != "":
		return a.Env.Summary()
	default:
		return ""
	}
}

func (a *App) errorLine() string {
	if chat := a.activeChat(); chat != nil {
		switch {
		case chat.ConnectError != "":
			return chat.ConnectError
		case chat.WorkspaceError != "":
			return chat.WorkspaceError
		}
	}
	switch {
	case a.ResolveError != "":
		return a.ResolveError
	case a.WorkspaceError != "":
		return a.WorkspaceError
	default:
		return ""
	}
}

func (a *App) emptyState(c *mui.Context) {
	chat := a.activeChat()
	switch {
	case chat != nil && chat.Connecting:
		centered(c, func() {
			busyLine(c, T("Connecting…"))
		})
	case a.Resolving:
		centered(c, func() {
			busyLine(c, T("Probing pi, Command Code, Codex, OpenCode and Antigravity…"))
		})
	default:
		glyph, title, text := emptyStateCopy(chat, len(a.Agents))
		centered(c, func() {
			emptyState(c, glyph, title, text)
		})
	}
}

// emptyStateCopy names the empty list's icon, title and body.
func emptyStateCopy(chat *Chat, agents int) (glyph *mui.SVG, title, text string) {
	switch {
	case chat != nil && chat.Session != nil && chat.Info.SessionID == "":
		return messageSquareIcon, T("No active session."), T("Create a new chat or open a saved session from the sidebar.")
	case chat != nil && chat.Session != nil:
		return messagesSquareIcon, T("Connected. Send a message to start."), T("Agent updates stream into this list.")
	case agents == 0:
		return unplugIcon, T("No ACP agent available"), T("Install pi, Command Code, Codex, OpenCode or Antigravity, then refresh discovery in the sidebar.")
	case chat != nil:
		return sparklesIcon, T("Start the conversation."), T("Type below and press Enter; the app connects on the first message.")
	default:
		return messageSquareIcon, T("New conversation"), T("Create one from the sidebar and type a message.")
	}
}

func (a *App) planPanel(c *mui.Context, chat *Chat) {
	plan, agents := splitPlan(chat.Plan)
	agents = append(agents, chat.listedSubagentEntries()...)
	if len(plan) > 0 {
		a.planSection(c, chat, T("Plan"), &chat.PlanOpen, plan)
	}
	if len(agents) > 0 {
		a.agentSection(c, chat, agents)
	}
}

// agentSection draws the Agents list as a tray attached to the composer.
// It is inset from the input card's edges, rounded on top and square where it
// meets the card, and it keeps the composer's surface and border so the list
// reads as part of the input rather than as another conversation row.
func (a *App) agentSection(c *mui.Context, chat *Chat, entries []session.PlanEntry) {
	t := c.Theme()
	_, windowHeight := c.Size()
	tray := mui.Column(c).Shrink(0).MarginX(t.Space(3)).
		Padding(t.Space(1), t.Space(2), t.Space(1), t.Space(2)).
		Background(t.Surface).BorderWidth(1, 1, 0, 1).BorderColor(t.Border).
		Radius(12, 12, 0, 0).
		Role(mui.RoleGroup).Label(T("Subagent list"))
	tray.Children(func() {
		mui.Collapsible(c, T("Agents"), &chat.AgentsOpen, func() {
			a.planEntries(c, chat, entries, &chat.agentsScroll, agentListMaxHeight(windowHeight))
		})
	})
}

// agentListMaxHeight bounds the Agents tray. The tray hangs off the composer
// and Shrink(0) takes whatever the rows need, so without a cap a small fleet
// of finished workers squeezes the conversation instead of scrolling. Two
// rows stay visible at the floor and the cap keeps the list from eating more
// than a quarter of a tall window.
func agentListMaxHeight(windowHeight float32) float32 {
	return min(float32(agentListHeightCap), max(float32(72), windowHeight*0.28))
}

// agentListHeightCap is the tallest the Agents tray may grow before the rows
// scroll. Six rows fit; past that the list stops taking conversation space.
const agentListHeightCap float32 = 240

// splitPlan separates pi-acp's combined plan update into the cribsheet plan
// and the pi-subagents fleet. Entries without a known section stay in the
// plan, as every other agent's plan does.
func splitPlan(entries []session.PlanEntry) (plan, agents []session.PlanEntry) {
	for _, entry := range entries {
		if entry.IsAgent() {
			agents = append(agents, entry)
		} else {
			plan = append(plan, entry)
		}
	}
	return plan, agents
}

func (a *App) planSection(c *mui.Context, chat *Chat, title string, open *bool, entries []session.PlanEntry) {
	mui.Collapsible(c, title, open, func() {
		a.planEntries(c, chat, entries, nil, 0)
	})
}

// planEntries draws the section's rows, inside a height-capped scroller when
// the caller passes one. The plan stays uncapped — a to-do list is short and
// reads better whole — while the Agents tray scrolls so a long fleet cannot
// push the conversation out of the window.
func (a *App) planEntries(c *mui.Context, chat *Chat, entries []session.PlanEntry, scroll *mui.ScrollState, maxHeight float32) {
	rows := func() {
		for _, entry := range entries {
			a.planRow(c, chat, entry)
		}
	}
	if scroll == nil || maxHeight <= 0 {
		mui.Column(c).Gap(3).Children(rows)
		return
	}
	mui.Scroll(c).TrackScroll(scroll).MaxHeight(maxHeight).Gap(3).Children(rows)
}

// planRow draws one plan entry. Agent rows stay a single status line; the
// result and task live in a dialog opened by clicking the row. The old inline
// result preview made every finished worker add a second, truncated line to
// the panel and was hard to read at conversation width.
func (a *App) planRow(c *mui.Context, chat *Chat, entry session.PlanEntry) {
	if entry.IsAgent() {
		a.planAgentRow(c, chat, entry)
		return
	}
	t := c.Theme()
	color := t.TextMuted
	switch entry.Status {
	case "completed":
		color = t.Success
	case "in_progress":
		color = t.Warning
	case "pending":
		color = t.TextMuted
	}

	text := "• " + entry.Content
	if entry.Status != "" {
		text += " · " + entry.Status
	}
	mui.Text(c, text).FontSize(a.chatFont(11)).TextColor(color)
}

// planAgentRow is the Agents section's one-line worker row. Its label names
// the click action for assistive technology and the row lifts to SurfaceHover,
// so the panel reads as a list of buttons rather than text. The only tooltip is
// the token breakdown on the muted tail: the count alone is ambiguous, and the
// rest of the row already reads on its own.
func (a *App) planAgentRow(c *mui.Context, chat *Chat, entry session.PlanEntry) {
	t := c.Theme()
	status := planAgentStatusLabel(entry)
	color := planAgentStatusColor(t, entry)
	title := planAgentRowTitle(entry)
	elapsed, live := planAgentElapsed(c.Now(), planAgentStarted(chat, entry), entry)
	row := mui.ButtonBase(c).FillWidth().Gap(6).Padding(1, 6).Radius(6).
		AlignItems(mui.Center).Label(Tf("Open the task and result for %s", title))
	if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		mui.Text(c, "•").FontSize(a.chatFont(11)).TextColor(color).Shrink(0)
		mui.Text(c, title).FontSize(a.chatFont(11)).TextColor(t.Text).Grow(1).MinWidth(0).SingleLine()
		if status != "" {
			mui.Text(c, "· "+status).FontSize(a.chatFont(10)).TextColor(color).Shrink(0)
		}
		if meta := planAgentMeta(elapsed, entry); meta != "" {
			tail := mutedText(c, "· "+meta, a.chatFont(10)).Shrink(1).MinWidth(0).SingleLine()
			// The row only has space for the total; the breakdown of what that
			// total is made of lives in the tooltip on the same tail.
			if tip := planAgentTokenTooltip(entry.Agent); tip != "" {
				tail.Tooltip(tip)
			}
		}
	})
	if live {
		// Nothing else redraws the row while the worker runs, so the clock
		// asks for the next frame itself.
		c.After(agentElapsedTick(elapsed))
	}
	if row.Clicked() && chat != nil {
		chat.AgentDetailKey = planAgentKey(entry)
		chat.AgentDetailOpen = true
	}
}

// agentElapsedTick is how often a running row repaints so its clock counts.
// Times under ten seconds keep one decimal, so the first seconds tick at
// 100 ms like the turn pill; past that a whole second is enough.
func agentElapsedTick(elapsed time.Duration) time.Duration {
	if elapsed < 10*time.Second {
		return 100 * time.Millisecond
	}
	return time.Second
}

// planAgentWorking reports whether the worker is running right now. A pending
// row is queued: its clock has not started, even though the row is live.
func planAgentWorking(entry session.PlanEntry) bool {
	return planAgentState(entry) == "in_progress"
}

// trackAgentStarts stamps the rows that just started running and forgets the
// ones outside the fleet or already finished, so the tray can count up a live
// worker and stop the redraws once it settles.
func trackAgentStarts(chat *Chat, now time.Time) {
	if chat == nil {
		return
	}
	starts := make(map[string]time.Time, len(chat.agentStarts)+1)
	for _, entry := range chat.agentEntries() {
		if !planAgentWorking(entry) {
			continue
		}
		key := planAgentKey(entry)
		started, ok := chat.agentStarts[key]
		if !ok || started.IsZero() {
			started = now
		}
		starts[key] = started
	}
	chat.agentStarts = starts
}

// planAgentStarted is when the row began running, or the zero time when it
// was never seen live (a restored conversation, a queued worker).
func planAgentStarted(chat *Chat, entry session.PlanEntry) time.Time {
	if chat == nil || !planAgentWorking(entry) {
		return time.Time{}
	}
	return chat.agentStarts[planAgentKey(entry)]
}

// planAgentElapsed is the runtime the row shows: the producer's final duration
// once the worker is done, and the live clock while it runs. live tells the row
// to keep repainting — it stays true for a row that was just stamped, because
// the first frame can land a few milliseconds before the stamp and a clock that
// stops before its first tick would never start.
func planAgentElapsed(now, started time.Time, entry session.PlanEntry) (elapsed time.Duration, live bool) {
	if entry.Agent != nil && entry.Agent.DurationMS > 0 {
		return time.Duration(entry.Agent.DurationMS) * time.Millisecond, false
	}
	if started.IsZero() {
		return 0, false
	}
	elapsed = now.Sub(started)
	if elapsed < 0 {
		elapsed = 0
	}
	return elapsed, true
}

// planAgentMeta is the muted tail of an Agents row: the runtime, the tokens
// the finished run burned and the model with the reasoning effort appended.
// The model comes last because it is the longest, so a narrow tray truncates
// it before the runtime or the counters.
func planAgentMeta(elapsed time.Duration, entry session.PlanEntry) string {
	parts := make([]string, 0, 3)
	// A row that was just stamped would otherwise open with a rounded-down
	// "0s"; the first tenth of a second is not worth a label.
	if elapsed >= 100*time.Millisecond {
		parts = append(parts, formatElapsed(elapsed))
	}
	if entry.Agent != nil {
		if entry.Agent.Tokens > 0 {
			parts = append(parts, Tf("%s tok", formatCount(int(entry.Agent.Tokens))))
		}
		if model := planAgentModelLabel(*entry.Agent); model != "" {
			parts = append(parts, model)
		}
	}
	return strings.Join(parts, " · ")
}

// planAgentRowTitle is the task name the tray shows, prefixed by the chat turn
// that dispatched the worker when the producer recorded one. The turn leads the
// row because the tray holds several rounds of workers and the tail is the part
// a narrow tray truncates first. A turn of zero — an old producer or an
// unreadable session branch — shows the bare name instead of a misleading
// "[0]".
func planAgentRowTitle(entry session.PlanEntry) string {
	title := planAgentTitle(entry)
	if entry.Agent == nil || entry.Agent.ParentTurn <= 0 {
		return title
	}
	return "[" + strconv.FormatInt(entry.Agent.ParentTurn, 10) + "] " + title
}

// planAgentTokenTooltip breaks the row's token total down into the counters pi
// reports. The format only carries them once the worker finished, so a running
// row has no tooltip. An agent that only reported a bare total gets none
// either, because listing zeros would say less than the row already does.
func planAgentTokenTooltip(agent *session.PlanAgent) string {
	if agent == nil || agent.Tokens <= 0 {
		return ""
	}
	parts := make([]string, 0, 4)
	if agent.InputTokens > 0 {
		parts = append(parts, Tf("%s in", formatCount(int(agent.InputTokens))))
	}
	if agent.CacheReadTokens > 0 {
		parts = append(parts, Tf("%s cache read", formatCount(int(agent.CacheReadTokens))))
	}
	if agent.CacheWriteTokens > 0 {
		parts = append(parts, Tf("%s cache write", formatCount(int(agent.CacheWriteTokens))))
	}
	if agent.OutputTokens > 0 {
		parts = append(parts, Tf("%s out", formatCount(int(agent.OutputTokens))))
	}
	return strings.Join(parts, " · ")
}

// planAgentModelLabel is the worker's provider and model as one label, the way
// pi names a model, with the reasoning effort appended after a middle dot:
// `deepseek/deepseek-chat·max`. Producers that only record a bare model keep
// the model as is; an agent that reported an effort but no model still shows
// the effort the old way rather than a dangling dot.
func planAgentModelLabel(agent session.PlanAgent) string {
	provider := strings.TrimSpace(agent.Provider)
	model := strings.TrimSpace(agent.Model)
	thinking := strings.TrimSpace(agent.Thinking)
	var label string
	switch {
	case model == "":
		label = provider
	case provider == "", strings.HasPrefix(model, provider+"/"):
		label = model
	default:
		label = provider + "/" + model
	}
	if thinking == "" {
		return label
	}
	if label == "" {
		return T("Thinking") + " " + thinking
	}
	return label + "·" + thinking
}

// planAgentState folds pi-acp's terminal suffixes and its explicit error
// preview back into one state, so the row and dialog agree on the outcome.
func planAgentState(entry session.PlanEntry) string {
	// The content suffix keeps aborted/stopped distinct even though those
	// records also carry an error preview; only a suffix-less error is a
	// plain failure.
	content := strings.TrimSpace(entry.Content)
	for _, suffix := range []string{"failed", "errored", "aborted", "stopped"} {
		if strings.HasSuffix(content, "("+suffix+")") {
			return suffix
		}
	}
	if entry.Agent != nil && entry.Agent.Error != "" {
		return "failed"
	}
	return strings.ToLower(strings.TrimSpace(entry.Status))
}

// planAgentTitle removes the terminal annotation and the generic type tag
// from the label the row shows. The status beside the title already carries
// the outcome, and the tag pi-acp prepends to a plain subagent only repeats
// the panel's own name. pi-subagents' [Explore] and [Plan] types still say
// which kind of worker ran, so they stay.
func planAgentTitle(entry session.PlanEntry) string {
	title := strings.TrimSpace(entry.Content)
	for _, suffix := range []string{"failed", "errored", "aborted", "stopped"} {
		title = strings.TrimSpace(strings.TrimSuffix(title, "("+suffix+")"))
	}
	return strings.TrimSpace(strings.TrimPrefix(title, "["+genericSubagentType+"]"))
}

// genericSubagentType is the type the built-in delegate extension reports. The
// tray is the subagent list already, so its rows drop the tag.
const genericSubagentType = "subagent"

func planAgentStatusLabel(entry session.PlanEntry) string {
	switch planAgentState(entry) {
	case "failed", "errored":
		return T("Failed")
	case "aborted":
		return T("Cancelled")
	case "stopped":
		return T("Stopped")
	default:
		return subagentStatusLabel(entry.Status)
	}
}

func planAgentStatusColor(t *mui.Theme, entry session.PlanEntry) mui.Color {
	switch planAgentState(entry) {
	case "failed", "errored":
		return t.Danger
	case "aborted", "stopped", "cancelled", "canceled", "pending", "in_progress", "starting":
		return t.Warning
	case "completed":
		return t.Success
	default:
		return t.TextMuted
	}
}

// chatMaxWidth is the measure of a conversation row: replies (including the
// thinking block), tool cards and notices stop at the same width instead of
// stretching across a wide window.
const chatMaxWidth float32 = 960

// conversationRows keeps child-session transcript rows out of the parent
// flow. A child's task, replies and tools belong to its subagent card, which
// draws them in its own scroller when expanded, or to the tray-only Agents
// row (OpenCode has no inline card at all). Unknown children still fall back
// to flat rows so a late or malformed update is never dropped.
func conversationRows(chat *Chat) []*Message {
	if chat == nil {
		return nil
	}
	cards := make(map[*Message]bool)
	for _, message := range chat.Messages {
		if message == nil || message.Role != RoleSubagent {
			continue
		}
		if sub := chat.subagent(message.SubagentID); sub != nil && sub.TrayOnly {
			continue
		}
		cards[message] = true
	}
	rows := make([]*Message, 0, len(chat.Messages))
	for _, message := range chat.Messages {
		if message == nil {
			continue
		}
		if message.Role == RoleSubagent {
			if sub := chat.subagent(message.SubagentID); sub != nil && sub.TrayOnly {
				continue
			}
			rows = append(rows, message)
			continue
		}
		if message.SubagentID != "" {
			if sub := chat.subagent(message.SubagentID); sub != nil && (sub.TrayOnly || cards[sub.Card]) {
				// The child's card or tray row owns these rows; its transcript
				// never enters the parent flow.
				continue
			}
		}
		rows = append(rows, message)
	}
	return foldTurnDetails(chat, rows)
}

// subagentTranscript returns one child session's rows in the order they
// arrived, without the announcement card itself. The card draws this list in
// a fixed-height window instead of letting it widen the parent conversation.
func subagentTranscript(chat *Chat, subagentID string) []*Message {
	if chat == nil || subagentID == "" {
		return nil
	}
	var rows []*Message
	for _, message := range chat.Messages {
		if message == nil || message.Role == RoleSubagent || message.SubagentID != subagentID {
			continue
		}
		rows = append(rows, message)
	}
	return rows
}

// foldTurnDetails replaces each run of thinking, tool and status rows with one
// summary row, so a reply reads as body text plus the final summary until the
// user opens the details. A run ends where the conversation shows something
// else — a reply's body text, an error notice, the runtime caption or the next
// prompt — so the counts row always sits next to the work it hides instead of
// summarizing a whole turn. Rows before the first prompt (startup notices,
// replay fragments) keep their flat shape, and so does a child row whose card
// is missing: the card draws an announced child's transcript in its own
// window, while this fallback keeps a late or malformed update visible.
func foldTurnDetails(chat *Chat, rows []*Message) []*Message {
	if chat == nil {
		return rows
	}
	out := make([]*Message, 0, len(rows)+4)
	var (
		key       int // first hidden row's id, 0 while no run is open
		thoughts  int
		tools     int
		notices   int
		firstHide = -1 // where the run starts in out, -1 while none is open
		open      bool
		started   bool // a prompt has been seen
	)
	// flush inserts the run's details row where its first folded row was, so
	// the label sits at the point in the conversation the rows it hides had.
	flush := func() {
		if key == 0 || firstHide < 0 {
			return
		}
		header := &Message{
			ID:            -key - 1,
			Role:          RoleDetails,
			Done:          true,
			GroupKey:      key,
			GroupThoughts: thoughts,
			GroupTools:    tools,
			GroupNotices:  notices,
		}
		out = append(out, nil)
		copy(out[firstHide+1:], out[firstHide:])
		out[firstHide] = header
		key, thoughts, tools, notices, firstHide = 0, 0, 0, 0, -1
	}
	start := func(message *Message) {
		if key != 0 {
			return
		}
		key, firstHide = message.ID, len(out)
		open = *chat.detailsOpen(key)
	}
	for _, message := range rows {
		if message == nil {
			continue
		}
		if message.Role == RoleUser && message.SubagentID == "" {
			flush()
			started = true
			out = append(out, message)
			continue
		}
		if !started || message.SubagentID != "" {
			out = append(out, message)
			continue
		}
		switch {
		case message.Role == RoleTool && message.ToolKind == "think":
			start(message)
			thoughts++
			if open {
				out = append(out, message)
			}
		case message.Role == RoleTool:
			start(message)
			tools++
			if open {
				out = append(out, message)
			}
		case message.Role == RoleAssistant && strings.TrimSpace(message.Thought) != "":
			start(message)
			thoughts++
			message.hideThought = !open
			hasBody := assistantHasBody(message)
			if open || hasBody {
				out = append(out, message)
			}
			// Only a visible answer (text or images) ends the run. A
			// whitespace-only text block is not a reply boundary.
			if hasBody {
				flush()
			}
		case message.Role == RoleAssistant && message.Done && !assistantHasBody(message):
			// Finished empty/whitespace rows have no visible content. Skip
			// them without flushing or leaving a blank list item. Keep the
			// original message for late chunks and replay identity.
			continue
		case statusNotice(message):
			start(message)
			notices++
			if open {
				out = append(out, message)
			}
		default:
			flush()
			out = append(out, message)
		}
	}
	flush()
	return out
}

// assistantHasBody checks visibility without trimming the stored chunk stream:
// spaces can still be meaningful when later text arrives. Images are a visible
// answer even before their asynchronous decode has completed.
func assistantHasBody(message *Message) bool {
	return strings.TrimSpace(message.Text) != "" || len(message.Attachments) > 0
}

// statusNotice reports whether a system row is a notice: retries, compaction,
// queue status, failure/abort turns, stop confirmation and extension messages.
// Every notice folds into the run like thinking and tool calls; opening the
// run restores its original color and text in order. Non-notice rows such as
// GUI errors and turn captions stay visible.
func statusNotice(message *Message) bool {
	if message.Role != RoleSystem || message.SubagentID != "" {
		return false
	}
	return message.NoticeKind != "" || message.NoticeLevel != ""
}

// detailsLabel is the count line of a folded run, for example
// "2 thoughts · 5 tool calls · 1 status notice". Only the counters that exist
// are named.
func detailsLabel(thoughts, tools, notices int) string {
	parts := make([]string, 0, 3)
	if thoughts > 0 {
		if thoughts == 1 {
			parts = append(parts, T("1 thought"))
		} else {
			parts = append(parts, Tf("%d thoughts", thoughts))
		}
	}
	if tools > 0 {
		if tools == 1 {
			parts = append(parts, T("1 tool call"))
		} else {
			parts = append(parts, Tf("%d tool calls", tools))
		}
	}
	if notices > 0 {
		if notices == 1 {
			parts = append(parts, T("1 status notice"))
		} else {
			parts = append(parts, Tf("%d status notices", notices))
		}
	}
	return strings.Join(parts, " · ")
}

// detailsRow is the disclosure that stands in for one run of thinking, tool
// and status rows. Clicking it inserts those rows under the same line; the
// body text and the final summary never move.
func (a *App) detailsRow(c *mui.Context, chat *Chat, m *Message) {
	t := c.Theme()
	open := chat.detailsOpen(m.GroupKey)
	label := detailsLabel(m.GroupThoughts, m.GroupTools, m.GroupNotices)
	parts := mui.CollapsibleBase(c, open)
	trigger := parts.Trigger.FillWidth().MaxWidth(chatMaxWidth).Gap(8).AlignItems(mui.Center).
		Padding(4, 8).Radius(8).Label(Tf("Toggle turn details: %s", label))
	if trigger.Hovered() {
		trigger.Background(t.SurfaceHover)
	}
	trigger.Children(func() {
		mui.Icon(c, sparklesIcon).Size(13, 13).Shrink(0).TextColor(t.TextMuted)
		mutedText(c, label, a.chatFont(11)).SingleLine().Grow(1).MinWidth(0)
		expandArrow(c, *open, a.chatFont(10))
	})
}

func (a *App) message(c *mui.Context, chat *Chat, m *Message) {
	t := c.Theme()
	switch m.Role {
	case RoleUser:
		a.userMessage(c, m)
	case RoleAssistant:
		mui.Column(c).MaxWidth(chatMaxWidth).Children(func() {
			if strings.TrimSpace(m.Thought) != "" && !m.hideThought {
				mui.Collapsible(c, T("Thinking"), &m.ShowThought, func() {
					mui.Column(c).Gap(6).Children(func() {
						mutedText(c, m.Thought, a.chatFont(12)).Selectable()
						a.thinkingSummary(c, m)
					})
				})
			}
			if !assistantHasBody(m) && !m.Done {
				mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
					mui.Spinner(c)
					mutedText(c, T("Waiting for the agent…"), a.chatFont(12))
				})
				return
			}
			if strings.TrimSpace(m.Text) != "" {
				md := a.chatMarkdown(chat)
				if m.Done {
					markdown.View(c, m.Text, md)
				} else {
					markdown.Stream(c, m.Text, md)
				}
			}
			a.messageAttachments(c, m.Attachments)
		})
	case RoleTool:
		a.toolMessage(c, m)
	case RoleDetails:
		a.detailsRow(c, chat, m)
	case RoleSubagent:
		a.subagentMessage(c, chat, m)
	case RoleError:
		mui.Text(c, "⚠ "+m.Text).MaxWidth(chatMaxWidth).FontSize(a.chatBodyFont(c)).
			TextColor(t.Danger).Selectable()
	case RoleSystem:
		color := t.TextMuted
		switch m.NoticeLevel {
		case "warning":
			color = t.Warning
		case "error":
			color = t.Danger
		}
		mui.Text(c, m.Text).MaxWidth(chatMaxWidth).FontSize(a.chatBodyFont(c)).
			TextColor(color).TextAlign(mui.Center)
	case RoleInbound:
		mui.Row(c).Children(func() {
			mui.Column(c).Gap(6).MaxWidth(720).Padding(8, 12).Radius(12).
				Background(t.Surface).Children(func() {
				if m.Text != "" {
					mui.Text(c, m.Text).FontSize(a.chatBodyFont(c)).Selectable()
				}
				a.messageFiles(c, m.FileRefs)
				a.messageAttachments(c, m.Attachments)
			})
			mui.Spacer(c)
		})
	case RoleTurn:
		if m.Elapsed > 0 {
			label, tooltip := turnSummaryText(m, c.Now())
			row := mui.Row(c).MaxWidth(chatMaxWidth).Gap(6).AlignItems(mui.Center)
			hovered := row.Hovered()
			row.Children(func() {
				mui.Spacer(c)
				// The branch action sits with the runtime caption because that
				// is where a turn ends. Only pi can fork a turn (see fork.go).
				if a.canForkTurn(chat, m) {
					a.turnForkAction(c, chat, m, hovered)
				}
				mutedText(c, label, a.chatFont(9)).Shrink(0).Tooltip(tooltip)
			})
		}
	}
}

// subagentMessage is the persistent announcement for one child session. It is
// deliberately separate from a tool card: the title names the worker, the
// status is user-facing, and session/workspace metadata stays collapsed.
func (a *App) subagentMessage(c *mui.Context, chat *Chat, m *Message) {
	t := c.Theme()
	status := subagentStatusLabel(m.Status)
	statusColor := t.TextMuted
	switch m.Status {
	case "in_progress", "pending", "starting":
		statusColor = t.Warning
	case "completed", "idle":
		statusColor = t.Success
	case "failed":
		statusColor = t.Danger
	case "disconnected":
		statusColor = t.Warning
	}
	sub := (*Subagent)(nil)
	if chat != nil {
		sub = chat.subagent(m.SubagentID)
	}
	title := strings.TrimPrefix(m.Title, "Subagent · ")
	if title == "" {
		title = T("Agent")
	}
	root := mui.Column(c).MaxWidth(chatMaxWidth).Padding(10).Radius(10).
		Background(t.Surface).Border(1, t.Border).
		Role(mui.RoleGroup).Label(subagentCardLabel(m.Title, status))
	root.Children(func() {
		// Build the collapsible inside the card subtree. Building it before
		// root.Children attaches the trigger to the conversation row instead.
		parts := mui.CollapsibleBase(c, &m.DetailOpen)
		parts.Trigger.Label(Tf("Toggle subagent details: %s", m.Title)).
			FillWidth().Gap(10).AlignItems(mui.Center).Children(func() {
			mui.Icon(c, gitBranchIcon).Size(15, 15).Shrink(0).TextColor(statusColor)
			mui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				sectionLabel(c, T("SUBAGENT"))
				mui.Text(c, title).FontSize(a.chatFont(12)).Bold().SingleLine().MinWidth(0)
			})
			mui.Text(c, status).FontSize(a.chatFont(10)).TextColor(statusColor).
				Background(statusColor.Alpha(0.1)).Padding(2, 7).Radius(999).Shrink(0)
			expandArrow(c, m.DetailOpen, a.chatFont(10))
		})
		if m.Text != "" {
			mutedText(c, m.Text, a.chatFont(11)).SingleLine().MinWidth(0)
		}
		if reply := lastSubagentReply(chat, m.SubagentID); reply != "" {
			mui.Row(c).Gap(5).AlignItems(mui.Center).MinWidth(0).Children(func() {
				sectionLabel(c, T("RESULT"))
				mui.Text(c, reply).FontSize(a.chatFont(11)).Grow(1).MinWidth(0).SingleLine()
			})
		}
		parts.Panel(func() {
			mui.Column(c).Gap(8).Children(func() {
				if m.Detail != "" || sub != nil && sub.ID != "" {
					mui.Column(c).Gap(3).PaddingStart(25).Children(func() {
						if m.Detail != "" {
							mutedText(c, m.Detail, a.chatFont(10)).Selectable()
						}
						if sub != nil && sub.ID != "" {
							mutedText(c, "Session: "+sub.ID, a.chatFont(10)).Selectable().Tooltip(T("ACP child session ID"))
						}
					})
				}
				a.subagentTranscriptWindow(c, chat, m.SubagentID, sub)
			})
		})
	})
}

// subagentTranscriptMaxHeight bounds the child transcript window. A child can
// produce any amount of text, reasoning and tool output; the card keeps that
// inside its own scroller instead of growing the parent's conversation.
const subagentTranscriptMaxHeight float32 = 340

// subagentTranscriptWindow draws one child session's transcript in a bordered
// window below its card header. The header, the status and the result stay
// outside the scroll area, and the wheel scrolls this window before the
// conversation list around it. While the transcript shows its end new child
// rows keep it there; scrolling up stops that until the user returns to it.
func (a *App) subagentTranscriptWindow(c *mui.Context, chat *Chat, subagentID string, sub *Subagent) {
	rows := subagentTranscript(chat, subagentID)
	if len(rows) == 0 {
		return
	}
	t := c.Theme()
	mui.Column(c).Gap(5).FillWidth().Children(func() {
		sectionLabel(c, T("TRANSCRIPT"))
		pane := mui.Column(c).FillWidth().Padding(8).Radius(8).
			Background(t.Background).Border(1, t.Border)
		pane.Children(func() {
			state := &mui.ListState{}
			if sub != nil {
				state = &sub.Transcript
			}
			state.Key = func(i int) any { return rows[i].ID }
			state.FollowEnd = true
			state.FollowAnimation = &mui.Smooth
			mui.List(c, state, len(rows), func(i int) {
				previous := a.suppressSubagentTag
				a.suppressSubagentTag = true
				a.message(c, chat, rows[i])
				a.suppressSubagentTag = previous
			}).MaxHeight(subagentTranscriptMaxHeight).Gap(10)
		})
	})
}

func subagentCardLabel(title, status string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = T("Subagent")
	}
	return Tf("%s, status %s", title, status)
}

func lastSubagentReply(chat *Chat, subagentID string) string {
	if chat == nil || subagentID == "" {
		return ""
	}
	for i := len(chat.Messages) - 1; i >= 0; i-- {
		message := chat.Messages[i]
		if message == nil || message.Role != RoleAssistant || message.SubagentID != subagentID {
			continue
		}
		text := singleLine(message.Text)
		if text != "" {
			text = strings.NewReplacer("`", "", "**", "", "__", "", "~~", "").Replace(text)
			return truncate(text, 240)
		}
	}
	return ""
}

// subagentCardTag is the attribution chip inside a child tool card header.
// The label scrolls horizontally instead of widening the card when the agent
// title is long, and the full child session id stays in the tooltip. It is
// skipped inside the child's own card: the card header names the worker, and
// repeating it on every row would squeeze the tool's own title. The chip
// remains for a child row drawn flat because its card never arrived.
func (a *App) subagentCardTag(c *mui.Context, m *Message) {
	if a.suppressSubagentTag || m == nil || strings.TrimSpace(m.SubagentName) == "" {
		return
	}
	label := Tf("Subagent · %s", singleLine(m.SubagentName))
	mui.ScrollHorizontal(c).MaxWidth(180).Shrink(1).Children(func() {
		element := mutedText(c, label, a.chatFont(9)).SingleLine().Shrink(0)
		if m.SubagentID != "" {
			element.Tooltip(m.SubagentID)
		}
	})
}

func toolStatusLabel(status string) string {
	normalized := strings.TrimSpace(status)
	switch strings.ToLower(normalized) {
	case "":
		return ""
	case "pending":
		return T("Pending")
	case "in_progress", "running":
		return T("In progress")
	case "completed", "complete":
		return T("Completed")
	case "failed", "error":
		return T("Failed")
	case "cancelled", "canceled":
		return T("Cancelled")
	default:
		return strings.ToUpper(normalized[:1]) + normalized[1:]
	}
}

func (a *App) addMessage(chat *Chat, m *Message) *Message {
	if chat == nil {
		return m
	}
	chat.Messages = append(chat.Messages, m)
	return m
}

// newTurnSummary builds the muted runtime row that closes one turn. doneAt is
// the clock time the turn closed, zero when only the runtime is known. tps is
// the final speed pi's extension reported (zero for agents without one). It is
// a real message so replay can place it at the same boundary as a live turn.
func (a *App) newTurnSummary(elapsed time.Duration, doneAt time.Time, tps float64) *Message {
	if elapsed <= 0 {
		return nil
	}
	return &Message{ID: a.nextID(), Role: RoleTurn, Elapsed: elapsed, DoneAt: doneAt, Done: true, TPS: tps}
}

// addTurnSummary appends the row closing a turn that just ended. The row keeps
// the local clock time it closed, so the caption shows both the runtime and
// when that happened.
func (a *App) addTurnSummary(chat *Chat, elapsed time.Duration, tps float64) *Message {
	message := a.newTurnSummary(elapsed, time.Now(), tps)
	if message == nil {
		return nil
	}
	return a.addMessage(chat, message)
}

// turnSummaryText is a RoleTurn row's caption and tooltip: the runtime, the
// clock time the turn ended (the same compact time the jump list uses) and,
// on hover, the full start and end stamps. now comes from the frame so a
// replayed session crossing midnight labels itself the same way each frame.
func turnSummaryText(m *Message, now time.Time) (label, tooltip string) {
	label = "Took " + formatElapsed(m.Elapsed)
	tooltip = T("Runtime of this turn")
	tps := formatTPS(m.TPS)
	if tps != "" {
		label += " · " + tps
		tooltip += " · " + tps
	}
	if m.DoneAt.IsZero() {
		return label, tooltip
	}
	const stamp = "2006-01-02 15:04:05"
	done := m.DoneAt.Local()
	start := done.Add(-m.Elapsed)
	label += " · " + formatJumpTime(done, now)
	tooltip = Tf("Runtime of this turn · %s – %s", start.Format(stamp), done.Format(stamp))
	if tps != "" {
		tooltip += " · " + tps
	}
	return label, tooltip
}

func (a *App) addError(chat *Chat, err error) {
	if chat == nil || err == nil {
		return
	}
	// The app's own errors (an attachment it refused) go through the
	// catalog; an agent's text finds no entry and is shown as it came.
	msg := T(err.Error())
	if strings.TrimSpace(msg) == "" {
		return
	}
	// Keep the chat readable when an agent crashes repeatedly.
	if n := len(chat.Messages); n > 0 {
		last := chat.Messages[n-1]
		if last.Role == RoleError && last.Text == msg {
			return
		}
	}
	a.addMessage(chat, &Message{ID: a.nextID(), Role: RoleError, Text: msg, Done: true})
	a.markChatUnread(chat)
}

func compactJSON(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	text := string(data)
	if len(text) > 240 {
		text = text[:240] + "…"
	}
	return text
}

// applyToolPresentation preserves partial tool updates while keeping an
// orchestration event readable once it has been recognized. Later updates may
// omit the payload that identified the call, so they must not reintroduce its
// raw title or JSON detail.
func applyToolPresentation(message *Message, call session.ToolCall) {
	if message == nil {
		return
	}
	if label, ok := subagentControlLabel(call); ok {
		message.Title = label
		message.Detail = ""
		message.ToolKind = ""
		message.ToolDiffs = nil
		message.ToolExit = nil
		return
	}
	if _, established := subagentControlLabel(session.ToolCall{Title: message.Title}); established {
		return
	}
	if call.Title != "" {
		message.Title = call.Title
	}
	view := parseToolCall(call)
	if view.Kind != "" {
		message.ToolKind = view.Kind
	}
	if len(view.Paths) > 0 {
		message.ToolPaths = view.Paths
	}
	if view.Exit != nil {
		message.ToolExit = view.Exit
	}
	if view.Cwd != "" {
		message.ToolCwd = view.Cwd
	}
	if view.Offset > 0 {
		message.ToolOffset = view.Offset
	}
	if view.Limit > 0 {
		message.ToolLimit = view.Limit
	}
	if view.Pattern != "" {
		message.ToolPattern = view.Pattern
	}
	if view.URL != "" {
		message.ToolURL = view.URL
	}
	if len(view.Diffs) > 0 && !slices.Equal(message.ToolDiffs, view.Diffs) {
		message.ToolDiffs = view.Diffs
	}
	if len(view.Images) > 0 && !slices.Equal(message.ToolImages, view.Images) {
		message.ToolImages = view.Images
		message.toolImageCache = nil
	}
	if len(view.Questions) > 0 && !toolQuestionsEqual(message.ToolQuestions, view.Questions) {
		message.ToolQuestions = view.Questions
	}
	switch {
	case view.Detail != "":
		message.Detail = view.Detail
	case len(view.Diffs) > 0 || len(view.Questions) > 0:
		// The diff or question card replaces the rawInput JSON the first
		// update showed.
		message.Detail = ""
	}
	if message.ToolStart.IsZero() {
		message.ToolStart = time.Now()
	}
	if message.ToolEnd.IsZero() && toolStatusTerminal(call.Status) {
		message.ToolEnd = time.Now()
	}
}

func subagentControlLabel(call session.ToolCall) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(call.Title))
	key = strings.NewReplacer("_", "", "-", "", " ", "").Replace(key)
	switch key {
	case "spawn", "spawnagent", "spawnsubagent":
		return T("Spawn subagent"), true
	case "sendinput", "sendmessagetosubagent":
		return T("Send message to subagent"), true
	case "followup", "followuptask", "continuesubagent":
		return T("Continue subagent"), true
	case "waitagent", "waitforsubagent":
		return T("Wait for subagent"), true
	case "listagents", "listsubagents":
		return T("List subagents"), true
	case "resumeagent", "resumesubagent":
		return T("Resume subagent"), true
	case "closeagent", "closesubagent":
		return T("Close subagent"), true
	}
	if key == "wait" && hasSubagentPayload(call) {
		return T("Wait for subagent"), true
	}
	return "", false
}

func hasSubagentPayload(call session.ToolCall) bool {
	payload := strings.ToLower(string(call.RawInput) + string(call.Content) + string(call.RawOutput))
	for _, marker := range []string{"agentsstates", "receiverthreadids", "senderthreadid", "agentid"} {
		if strings.Contains(payload, marker) {
			return true
		}
	}
	return false
}

func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var block acp.ContentBlock
	if json.Unmarshal(raw, &block) == nil && block.Text != "" {
		return block.Text
	}
	var blocks []acp.ContentBlock
	if json.Unmarshal(raw, &blocks) == nil {
		var b strings.Builder
		for _, block := range blocks {
			if block.Type == "text" || block.Type == "content" {
				b.WriteString(block.Text)
			}
		}
		if b.Len() > 0 {
			return b.String()
		}
	}
	var wrapped []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &wrapped) == nil {
		var b strings.Builder
		for _, item := range wrapped {
			b.WriteString(rawText(item.Content))
		}
		if b.Len() > 0 {
			return b.String()
		}
	}
	return ""
}
