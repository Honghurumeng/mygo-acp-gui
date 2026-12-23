// Package settings loads and saves the app's preferences file.
//
// The file lives in the app data directory (see
// docs/design/architecture.md) and is written atomically. Load is tolerant:
// a corrupt file, a bad MCP list or a relative path yields warnings and
// defaults instead of blocking startup.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/feishu"
	"github.com/reed/acp-gui/internal/oneshot"
)

// CurrentVersion is the schema version this build writes.
const CurrentVersion = 1

// DefaultFontScale is the percentage at which every area starts. Fonts are
// stored as percentages of the app's built-in sizes so the settings file
// stays independent of the layout metrics.
const DefaultFontScale = 100

// Fonts holds the text scale of each UI area as a percentage. A missing
// field means DefaultFontScale, so older files keep their previous sizes.
type Fonts struct {
	// WorkspaceList scales the sidebar's groups, conversations and saved
	// sessions, together with its status area.
	WorkspaceList int `json:"workspaceList,omitempty"`
	// Chat scales the conversation: messages, tool cards and Markdown.
	Chat int `json:"chat,omitempty"`
	// Composer scales the message box and its chips, menus and buttons.
	Composer int `json:"composer,omitempty"`
	// Git scales the Git panel, its history and the diff card.
	Git int `json:"git,omitempty"`
}

// DefaultFonts returns the font scales of a new settings file.
func DefaultFonts() Fonts {
	return Fonts{}.withDefaults()
}

// withDefaults fills every missing scale. A zero cannot be a valid percentage,
// so it means the field was absent in an older file.
func (f Fonts) withDefaults() Fonts {
	if f.WorkspaceList <= 0 {
		f.WorkspaceList = DefaultFontScale
	}
	if f.Chat <= 0 {
		f.Chat = DefaultFontScale
	}
	if f.Composer <= 0 {
		f.Composer = DefaultFontScale
	}
	if f.Git <= 0 {
		f.Git = DefaultFontScale
	}
	return f
}

// Paths are explicit tool overrides. Node, Pi, CommandCode, Codex, OpenCode
// and Agy must be absolute paths; Shell may be a name resolved from PATH.
type Paths struct {
	Shell       string `json:"shell,omitempty"`
	Node        string `json:"node,omitempty"`
	Pi          string `json:"pi,omitempty"`
	CommandCode string `json:"commandCode,omitempty"`
	Codex       string `json:"codex,omitempty"`
	OpenCode    string `json:"openCode,omitempty"`
	Agy         string `json:"agy,omitempty"`
}

// OneOff configures direct API calls for small UI tasks. It is independent of
// ACP selections and agent credentials; an empty value requires configuration
// before a task can run. Legacy pi "thinking" fields are ignored on load.
// APIKey is stored only in the application's mode-0600 settings file.
type OneOff = oneshot.Config

// Subscriptions holds the API keys used by the sidebar's subscription panel.
// Each provider may have several keys, because one user can own multiple
// subscriptions of the same plan. Keys are optional and stored only in the
// mode-0600 settings file; an empty list means no key is configured for that
// provider.
type Subscriptions struct {
	OpenCodeGoKeys  []string `json:"openCodeGoKeys,omitempty"`
	CommandCodeKeys []string `json:"commandCodeKeys,omitempty"`
}

// UnmarshalJSON accepts both the current list fields and the single-key
// fields written by older versions, so saved keys survive the upgrade.
func (s *Subscriptions) UnmarshalJSON(data []byte) error {
	var raw struct {
		OpenCodeGoKeys  []string `json:"openCodeGoKeys"`
		CommandCodeKeys []string `json:"commandCodeKeys"`
		OpenCodeGoKey   string   `json:"openCodeGoKey"`
		CommandCodeKey  string   `json:"commandCodeKey"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	openCode := append([]string(nil), raw.OpenCodeGoKeys...)
	if strings.TrimSpace(raw.OpenCodeGoKey) != "" {
		openCode = append([]string{raw.OpenCodeGoKey}, openCode...)
	}
	command := append([]string(nil), raw.CommandCodeKeys...)
	if strings.TrimSpace(raw.CommandCodeKey) != "" {
		command = append([]string{raw.CommandCodeKey}, command...)
	}
	s.OpenCodeGoKeys = openCode
	s.CommandCodeKeys = command
	return nil
}

// Normalize trims every key, drops blank entries and removes duplicates while
// keeping the saved order. Validation of a key's characters happens in the
// subscription panel, which reports the problem before saving.
func (s Subscriptions) Normalize() Subscriptions {
	return Subscriptions{
		OpenCodeGoKeys:  normalizeSubscriptionKeys(s.OpenCodeGoKeys),
		CommandCodeKeys: normalizeSubscriptionKeys(s.CommandCodeKeys),
	}
}

func normalizeSubscriptionKeys(keys []string) []string {
	var out []string
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}

// QuickMessage is one reusable prompt offered by the composer's quick message
// button. Title is the short label the list shows; Text is inserted into the
// message box at the caret.
type QuickMessage struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	// BuiltIn marks a read-only app prompt. It can still be deleted; restoring
	// defaults replaces only marked entries. Write false too, so a new custom
	// copy of a built-in is not mistaken for an unmarked legacy entry on load.
	BuiltIn bool `json:"builtIn"`
}

// DefaultQuickMessages returns the marked, read-only prompts a new settings
// file starts with. The text is Chinese because it is what the agent reads,
// not UI copy that i18n could translate per frame; the title stays a key into
// the Chinese catalog so an English UI shows the titles in English.
func DefaultQuickMessages() []QuickMessage {
	return []QuickMessage{
		{Title: "Continue", Text: "从上次停下的地方继续。", BuiltIn: true},
		{Title: "Summarize", Text: "总结一下我们目前做了哪些事情，并列出下一步计划。", BuiltIn: true},
		{Title: "Explain", Text: "用简单的语言解释你刚才的修改。", BuiltIn: true},
		{Title: "Review", Text: "审查当前改动中的 bug、边界情况以及缺失的测试。", BuiltIn: true},
		{Title: "Write tests", Text: "为当前改动补充测试并运行。", BuiltIn: true},
		{Title: "Fix tests", Text: "找出并修复失败的测试。", BuiltIn: true},
		{Title: "Assistant mode", Text: "当前的任务比较复杂，由你来进行规划，分配子代理进行探索和执行，对执行结果的疑问由子代理进行查证和修复。在分配任务时提供你的执行思路给子代理进行参考，帮助子代理提升执行效果。如果子代理遇到难以解决的问题，或者错误理解你的任务，需要进行建议和纠正。最后生成一个报告列表，告诉用户自己如何拆解任务，执行结果怎么样，遇到了什么问题是怎么解决的。", BuiltIn: true},
	}
}

// legacyQuickMessages maps built-in titles to the English prompts shipped
// before they were written in Chinese. Only an unmarked entry with both its
// original title and text is migrated; user edits and explicit custom copies
// are left alone.
var legacyQuickMessages = map[string]string{
	"Continue":    "Continue from where you left off.",
	"Summarize":   "Summarize what we have done so far and list the next steps.",
	"Explain":     "Explain your last change in simple terms.",
	"Review":      "Review the current changes for bugs, edge cases and missing tests.",
	"Write tests": "Add tests for the current change and run them.",
	"Fix tests":   "Find and fix the failing tests.",
}

// sanitizeQuickMessages trims the entries and drops those without text. A
// hand-edited entry without a title gets one from its first line, so every
// list row still has a label. The result is never nil: Save writes an empty
// list as [], which keeps it distinct from a file that predates the field and
// should use the built-in messages.
func sanitizeQuickMessages(messages []QuickMessage) []QuickMessage {
	clean := make([]QuickMessage, 0, len(messages))
	for _, message := range messages {
		title := strings.Join(strings.Fields(message.Title), " ")
		text := strings.TrimSpace(message.Text)
		if text == "" {
			continue
		}
		// The one-line fallback title of a hand-edited entry.
		if title == "" {
			title = quickMessageTitle(text)
		}
		message.Title = title
		message.Text = text
		clean = append(clean, message)
	}
	return clean
}

// quickMessageTitle builds a one-line fallback title from a message's first
// words, bounded so a long paragraph does not become the row label.
func quickMessageTitle(text string) string {
	line := []rune(strings.Join(strings.Fields(text), " "))
	if len(line) > 40 {
		return string(line[:40]) + "…"
	}
	return string(line)
}

// Webhook posts notifications into a Feishu (Lark) group through a custom
// bot, so a phone hears about a finished turn while the app is elsewhere. The
// zero value is off, which keeps a file without the object quiet.
//
// The two Skip flags turn one event off; they read as "skip" so a file that
// predates them keeps both events on. Neither flag implies the other: a
// webhook can carry finished turns only, or permission requests only.
type Webhook struct {
	// Enabled posts the selected events. It does not depend on the desktop
	// notification switch: the message reaches another device.
	Enabled bool `json:"enabled,omitempty"`
	// FeishuURL is the incoming webhook of a custom bot, the address its
	// settings show: https://open.feishu.cn/open-apis/bot/v2/hook/…
	FeishuURL string `json:"feishuURL,omitempty"`
	// Secret is the bot's signature secret, from the 签名校验 security
	// setting. Empty posts unsigned, which a bot without 签名校验 accepts.
	Secret string `json:"secret,omitempty"`
	// SkipPermission and SkipFinished turn off one event.
	SkipPermission bool `json:"skipPermission,omitempty"`
	SkipFinished   bool `json:"skipFinished,omitempty"`
}

// Normalize trims the address and secret. Validation stays with the caller so
// a broken address keeps its place in the file and can be fixed in the panel.
func (w Webhook) Normalize() Webhook {
	return Webhook{
		Enabled:        w.Enabled,
		FeishuURL:      strings.TrimSpace(w.FeishuURL),
		Secret:         strings.TrimSpace(w.Secret),
		SkipPermission: w.SkipPermission,
		SkipFinished:   w.SkipFinished,
	}
}

// Selection is the last model-panel choice for one agent: the current value
// of every select config option (model, thinking, ...) plus the session mode.
// A new draft starts from these values, and Connect skips any the agent no
// longer advertises.
type Selection struct {
	ConfigOptions map[string]string `json:"configOptions,omitempty"`
	Mode          string            `json:"mode,omitempty"`
	// SubagentModel and SubagentThinking are what the composer picked for pi's
	// delegate tool children: a `provider/id` pattern and a pi thinking level.
	// Empty inherits the parent's value. Only pi exposes the tool, so other
	// agents never write them.
	SubagentModel    string `json:"subagentModel,omitempty"`
	SubagentThinking string `json:"subagentThinking,omitempty"`
	// AutoApprove automatically approves permission requests for Antigravity
	// (agy), OpenCode and Command Code chats instead of opening the permission
	// dialog.
	AutoApprove bool `json:"autoApprove,omitempty"`
}

// File is the on-disk settings document. Workspaces keeps every known folder
// in sidebar order; RemovedWorkspaces holds the soft-deleted ones, which stay
// in the list so they can be restored later. CollapsedWorkspaces lists the
// groups whose session lists are folded in the sidebar.
type File struct {
	Version             int      `json:"version"`
	LastAgent           string   `json:"lastAgent,omitempty"`
	LastWorkspace       string   `json:"lastWorkspace,omitempty"`
	Workspaces          []string `json:"workspaces,omitempty"`
	RemovedWorkspaces   []string `json:"removedWorkspaces,omitempty"`
	CollapsedWorkspaces []string `json:"collapsedWorkspaces,omitempty"`
	Paths               Paths    `json:"paths,omitempty"`
	// Appearance is the light/dark choice: system, light or dark. An empty
	// value means system, so older files keep following the desktop.
	Appearance string `json:"appearance,omitempty"`
	// Theme names the colors: default, nord, solarized, catppuccin, claude,
	// green, green-soft, vscode, everforest, one-dark or tokyo-night. An
	// empty value means default.
	Theme string `json:"theme,omitempty"`
	// Language is the language the app shows: system (the desktop's
	// preference, the default), en or zh-Hans. An empty value means system,
	// so older files keep following the desktop.
	Language string `json:"language,omitempty"`
	// Notifications enables desktop notifications. It defaults to true so
	// older files without the field keep the previous behavior; the field is
	// written even when false so turning notifications off survives a restart.
	Notifications bool `json:"notifications"`
	// DockBadge enables the icon badge for conversations waiting for the user.
	// Like Notifications, it defaults to true for older files and is written
	// even when false.
	DockBadge bool `json:"dockBadge"`
	// Fonts scales the four text areas. A missing object keeps the default
	// 100% everywhere.
	Fonts Fonts `json:"fonts"`
	// ViewerWidth is the width in DIPs the user dragged the floating file
	// viewer to. Zero means the responsive default, so older files keep the
	// old behavior.
	ViewerWidth float32 `json:"viewerWidth,omitempty"`
	// SidebarWidth and RightPanelWidth are the widths in DIPs the user
	// dragged the sidebar and the right column to. Zero means the built-in
	// width, so older files keep the old layout; both are clamped again to
	// the room the current window has.
	SidebarWidth    float32 `json:"sidebarWidth,omitempty"`
	RightPanelWidth float32 `json:"rightPanelWidth,omitempty"`
	// LastSelections maps an agent ID to the config values and session mode
	// last used with it, so a new draft opens with the same model, thinking
	// level and mode instead of the agent's defaults.
	LastSelections map[string]Selection `json:"lastSelections,omitempty"`
	// AgyProvider is the optional Gemini-compatible gateway the app gives to
	// Antigravity. Its values are written to the app's own env file and are
	// applied to agy child processes only.
	AgyProvider agyprovider.Config `json:"agyProvider,omitzero"`
	// OneOff is the native API configuration for one-off tasks, such as
	// summarizing a thinking block. An empty object leaves them unconfigured.
	OneOff OneOff `json:"oneOff,omitzero"`
	// QuickMessages are the prompts the composer's message button offers.
	// An empty list is a real choice; a file without the field gets the
	// built-in messages.
	QuickMessages []QuickMessage `json:"quickMessages"`
	// QuickMessageEditorHeight is the height in DIPs the user dragged the
	// settings editor's message box to. Zero keeps its built-in height, so
	// older files keep the old form.
	QuickMessageEditorHeight float32 `json:"quickMessageEditorHeight,omitempty"`
	// Webhook, when enabled, posts notification events to a Feishu custom bot.
	// It is independent of the desktop switches above.
	Webhook Webhook `json:"webhook,omitzero"`
	// Subscriptions stores the optional OpenCode Go and Command Code API keys
	// the sidebar's subscription panel queries. Nothing else is persisted:
	// usage is fetched live and held in memory.
	Subscriptions Subscriptions `json:"subscriptions,omitzero"`
}

// Store reads and writes one settings file. A nil Store or an empty path is
// a no-op, which keeps tests and `-settings` runs free of side effects.
type Store struct {
	mu   sync.Mutex
	path string
}

// Open returns a store for path. The file is not read until Load.
func Open(path string) *Store {
	return &Store{path: strings.TrimSpace(path)}
}

// Path is the settings file location. It is empty when persistence is off.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Load reads the file. A missing file is not an error: it returns defaults
// at the current version. Other problems are returned together with whatever
// fields could be decoded, so the caller can warn and continue.
func defaults() File {
	return File{
		Version:       CurrentVersion,
		Notifications: true,
		DockBadge:     true,
		Fonts:         DefaultFonts(),
		QuickMessages: DefaultQuickMessages(),
	}
}

func (s *Store) Load() (File, error) {
	if s == nil || s.path == "" {
		return defaults(), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file := defaults()
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return file, nil
		}
		return file, fmt.Errorf("settings: read %s: %w", s.path, err)
	}
	return decode(data)
}

// Save writes the file atomically. Parent directories are created as needed
// and the file is mode 0600 because it records local paths and API credentials.
func (s *Store) Save(file File) error {
	if s == nil || s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if file.Version <= 0 {
		file.Version = CurrentVersion
	}
	file.Fonts = file.Fonts.withDefaults()
	file.LastSelections = sanitizeSelections(file.LastSelections)
	file.AgyProvider = file.AgyProvider.Normalize()
	file.OneOff = file.OneOff.Normalize()
	file.QuickMessages = sanitizeQuickMessages(file.QuickMessages)
	file.Webhook = file.Webhook.Normalize()
	file.Subscriptions = file.Subscriptions.Normalize()
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("settings: encode: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("settings: create data directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return fmt.Errorf("settings: create temporary file: %w", err)
	}
	name := tmp.Name()
	remove := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		remove()
		return fmt.Errorf("settings: write temporary file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		remove()
		return fmt.Errorf("settings: sync temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("settings: close temporary file: %w", err)
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("settings: chmod temporary file: %w", err)
	}
	if err := os.Rename(name, s.path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("settings: replace %s: %w", s.path, err)
	}
	return nil
}

// rawFile keeps the workspace lists undecoded so one malformed list does not
// discard the other fields.
type rawFile struct {
	Version             int             `json:"version"`
	LastAgent           string          `json:"lastAgent"`
	LastWorkspace       string          `json:"lastWorkspace"`
	Workspaces          json.RawMessage `json:"workspaces"`
	RemovedWorkspaces   json.RawMessage `json:"removedWorkspaces"`
	CollapsedWorkspaces json.RawMessage `json:"collapsedWorkspaces"`
	Paths               Paths           `json:"paths"`
	Appearance          string          `json:"appearance"`
	Theme               string          `json:"theme"`
	Language            string          `json:"language"`
	// Pointers distinguish an older file without the setting (default on)
	// from an explicit false.
	Notifications *bool `json:"notifications"`
	DockBadge     *bool `json:"dockBadge"`
	// A pointer tells an older file without fonts apart from an explicit
	// object whose fields are still defaults.
	Fonts *Fonts `json:"fonts"`
	// ViewerWidth is the floating viewer width the user dragged to; zero in
	// an older file keeps the responsive default.
	ViewerWidth float32 `json:"viewerWidth"`
	// SidebarWidth and RightPanelWidth are the dragged column widths; zero
	// keeps the built-in width.
	SidebarWidth    float32 `json:"sidebarWidth"`
	RightPanelWidth float32 `json:"rightPanelWidth"`
	// Raw keeps one malformed selection from discarding the other fields.
	LastSelections json.RawMessage `json:"lastSelections"`
	// AgyProvider is a pointer so a missing object keeps the zero value.
	AgyProvider *agyprovider.Config `json:"agyProvider"`
	OneOff      *OneOff             `json:"oneOff"`
	// QuickMessages stays raw so an absent field (old file) can differ from
	// an empty list (the user deleted every message).
	QuickMessages json.RawMessage `json:"quickMessages"`
	// QuickMessageEditorHeight is the dragged message box height; zero in an
	// older file keeps the built-in height.
	QuickMessageEditorHeight float32        `json:"quickMessageEditorHeight"`
	Webhook                  *Webhook       `json:"webhook"`
	Subscriptions            *Subscriptions `json:"subscriptions"`
}

func decode(data []byte) (File, error) {
	file := defaults()
	var raw rawFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return file, fmt.Errorf("settings: invalid JSON: %w", err)
	}

	var problems []error
	if raw.Version > CurrentVersion {
		problems = append(problems, fmt.Errorf("settings: version %d is newer than %d; unknown fields are ignored", raw.Version, CurrentVersion))
	}
	file.LastAgent = strings.TrimSpace(raw.LastAgent)
	file.LastWorkspace = strings.TrimSpace(raw.LastWorkspace)
	if file.LastWorkspace != "" && !filepath.IsAbs(file.LastWorkspace) {
		problems = append(problems, fmt.Errorf("settings: ignoring relative lastWorkspace %q", file.LastWorkspace))
		file.LastWorkspace = ""
	}
	file.Workspaces = decodeWorkspaceList(raw.Workspaces, "workspaces", &problems)
	file.RemovedWorkspaces = decodeWorkspaceList(raw.RemovedWorkspaces, "removedWorkspaces", &problems)
	file.CollapsedWorkspaces = decodeWorkspaceList(raw.CollapsedWorkspaces, "collapsedWorkspaces", &problems)
	file.Paths = sanitizePaths(raw.Paths, &problems)
	file.Appearance = strings.TrimSpace(raw.Appearance)
	file.Theme = strings.TrimSpace(raw.Theme)
	file.Language = strings.TrimSpace(raw.Language)
	if raw.Notifications != nil {
		file.Notifications = *raw.Notifications
	}
	if raw.DockBadge != nil {
		file.DockBadge = *raw.DockBadge
	}
	if raw.Fonts != nil {
		file.Fonts = raw.Fonts.withDefaults()
	}
	if raw.ViewerWidth > 0 {
		file.ViewerWidth = raw.ViewerWidth
	}
	if raw.SidebarWidth > 0 {
		file.SidebarWidth = raw.SidebarWidth
	}
	if raw.RightPanelWidth > 0 {
		file.RightPanelWidth = raw.RightPanelWidth
	}
	file.LastSelections = decodeSelections(raw.LastSelections, &problems)
	if raw.OneOff != nil {
		file.OneOff = raw.OneOff.Normalize()
	}
	file.QuickMessages = decodeQuickMessages(raw.QuickMessages, &problems)
	if raw.QuickMessageEditorHeight > 0 {
		file.QuickMessageEditorHeight = raw.QuickMessageEditorHeight
	}
	if raw.AgyProvider != nil {
		provider := raw.AgyProvider.Normalize()
		if err := provider.Validate(); err != nil {
			problems = append(problems, fmt.Errorf("settings: ignoring agyProvider: %w", err))
			provider.Enabled = false
		}
		file.AgyProvider = provider
	}
	if raw.Webhook != nil {
		// A broken address is reported but kept as saved, so the panel shows
		// what the user wrote; delivery skips a webhook that does not
		// validate.
		webhook := raw.Webhook.Normalize()
		if err := feishu.ValidateWebhook(webhook.FeishuURL); webhook.Enabled && err != nil {
			problems = append(problems, fmt.Errorf("settings: feishu webhook: %w", err))
		}
		file.Webhook = webhook
	}
	if raw.Subscriptions != nil {
		file.Subscriptions = raw.Subscriptions.Normalize()
	}
	return file, errors.Join(problems...)
}

// decodeQuickMessages keeps an explicit empty list, and falls back to the
// built-in prompts only when the field is absent or malformed. A missing
// per-message marker identifies legacy files, where only unchanged built-ins
// acquire the marker (and the current Chinese text).
func decodeQuickMessages(raw json.RawMessage, problems *[]error) []QuickMessage {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return DefaultQuickMessages()
	}
	var entries []struct {
		Title   string `json:"title"`
		Text    string `json:"text"`
		BuiltIn *bool  `json:"builtIn"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		*problems = append(*problems, fmt.Errorf("settings: ignoring quickMessages: %w", err))
		return DefaultQuickMessages()
	}
	messages := make([]QuickMessage, 0, len(entries))
	for _, entry := range entries {
		message := QuickMessage{Title: entry.Title, Text: entry.Text}
		if entry.BuiltIn != nil {
			message.BuiltIn = *entry.BuiltIn
		} else {
			title := strings.Join(strings.Fields(message.Title), " ")
			text := strings.TrimSpace(message.Text)
			// A new built-in need not have an English legacy prompt.
			legacyText, hasLegacyText := legacyQuickMessages[title]
			for _, builtIn := range DefaultQuickMessages() {
				if title == builtIn.Title && (text == builtIn.Text || hasLegacyText && text == legacyText) {
					message = builtIn
					break
				}
			}
		}
		messages = append(messages, message)
	}
	return sanitizeQuickMessages(messages)
}

func decodeSelections(raw json.RawMessage, problems *[]error) map[string]Selection {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var selections map[string]Selection
	if err := json.Unmarshal(raw, &selections); err != nil {
		*problems = append(*problems, fmt.Errorf("settings: ignoring lastSelections: %w", err))
		return nil
	}
	return sanitizeSelections(selections)
}

// sanitizeSelections drops empty agent IDs, option IDs and values so a
// generated or hand-edited file cannot make the model panel submit blanks.
func sanitizeSelections(selections map[string]Selection) map[string]Selection {
	if len(selections) == 0 {
		return nil
	}
	clean := make(map[string]Selection, len(selections))
	for agentID, selection := range selections {
		agentID = strings.TrimSpace(agentID)
		if agentID == "" {
			continue
		}
		out := Selection{
			Mode:             strings.TrimSpace(selection.Mode),
			SubagentModel:    strings.TrimSpace(selection.SubagentModel),
			SubagentThinking: strings.TrimSpace(selection.SubagentThinking),
			AutoApprove:      selection.AutoApprove,
		}
		for id, value := range selection.ConfigOptions {
			id = strings.TrimSpace(id)
			value = strings.TrimSpace(value)
			if id == "" || value == "" {
				continue
			}
			if out.ConfigOptions == nil {
				out.ConfigOptions = make(map[string]string, len(selection.ConfigOptions))
			}
			out.ConfigOptions[id] = value
		}
		if len(out.ConfigOptions) == 0 && out.Mode == "" &&
			out.SubagentModel == "" && out.SubagentThinking == "" && !out.AutoApprove {
			continue
		}
		clean[agentID] = out
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}

func decodeWorkspaceList(raw json.RawMessage, name string, problems *[]error) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var workspaces []string
	if err := json.Unmarshal(raw, &workspaces); err != nil {
		*problems = append(*problems, fmt.Errorf("settings: ignoring %s: %w", name, err))
		return nil
	}
	return sanitizeWorkspaces(workspaces, problems)
}

func sanitizeWorkspaces(workspaces []string, problems *[]error) []string {
	seen := make(map[string]bool, len(workspaces))
	clean := make([]string, 0, len(workspaces))
	for _, workspace := range workspaces {
		workspace = strings.TrimSpace(workspace)
		if workspace == "" {
			continue
		}
		if !filepath.IsAbs(workspace) {
			*problems = append(*problems, fmt.Errorf("settings: ignoring relative workspace %q", workspace))
			continue
		}
		workspace = filepath.Clean(workspace)
		if seen[workspace] {
			continue
		}
		seen[workspace] = true
		clean = append(clean, workspace)
	}
	return clean
}

func sanitizePaths(paths Paths, problems *[]error) Paths {
	clean := func(name, value string) string {
		value = strings.TrimSpace(value)
		if value == "" {
			return ""
		}
		if !filepath.IsAbs(value) {
			*problems = append(*problems, fmt.Errorf("settings: ignoring relative %s path %q", name, value))
			return ""
		}
		return filepath.Clean(value)
	}
	return Paths{
		Shell:       strings.TrimSpace(paths.Shell),
		Node:        clean("node", paths.Node),
		Pi:          clean("pi", paths.Pi),
		CommandCode: clean("commandCode", paths.CommandCode),
		Codex:       clean("codex", paths.Codex),
		OpenCode:    clean("openCode", paths.OpenCode),
		Agy:         clean("agy", paths.Agy),
	}
}
