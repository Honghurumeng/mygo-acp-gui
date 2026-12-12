package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
)

// subagentModelChip pins the model and reasoning effort pi's acp_gui_delegate
// tool starts its child pi with. Only pi installs that tool, so other agents
// never show the chip.
//
// The pick is per conversation, not per app: two pi chats can run children on
// different models. It travels to the installed extension through a state file
// whose path the conversation's pi process receives in PI_ACP_SUBAGENT_STATE;
// the file is rewritten on every change, so a pick made mid-conversation
// applies to the next delegate call without restarting the agent.
func (a *App) subagentModelChip(c *mui.Context, chat *Chat) {
	if chat == nil || chat.Agent.ID != agent.PiID {
		return
	}
	detail := a.subagentSelectionLabel(chat)
	chip := a.composerControl(chipBase(c)).Shrink(0).Label(Tf("Subagent model: %s", detail))
	chip.Children(func() {
		mui.Text(c, Tf("Subagent: %s", detail)).FontSize(a.composerFont(9)).SingleLine().Shrink(0)
	})
	chip.Tooltip(T("Model and reasoning effort the acp_gui_delegate tool starts its child pi with"))
	if chip.Clicked() {
		chat.SubagentOpen = !chat.SubagentOpen
		if chat.SubagentOpen {
			// The list is the agent's advertised models; a login or an update
			// since startup can have added some, so re-read them as the model
			// panel does (throttled).
			a.refreshAgentConfig(chat)
		}
	}
	mui.PopoverBase(c, chip, &chat.SubagentOpen, func(panel mui.Element) {
		chipPanel(c, chip, panel)
		a.subagentModelPanel(c, chat)
	})
}

// subagentSelectionLabel is the chip's text: the pinned model and effort, or
// "inherit" for each setting that follows the parent.
func (a *App) subagentSelectionLabel(chat *Chat) string {
	options := a.chatConfigOptions(chat)
	label := T("inherit")
	if chat.SubagentModel != "" {
		label = configChoiceName(modelOptionOf(options), chat.SubagentModel)
	}
	if chat.SubagentThinking != "" {
		label += " · " + configChoiceName(a.subagentThinkingOption(chat, chat.SubagentModel), chat.SubagentThinking)
	}
	return label
}

// subagentModelPanel offers the same provider / model / thinking columns as
// the parent's model panel, without the agent column: the child always runs
// the same agent, and the app cannot pick another one for it. The child runs
// on the same pi binary and credentials, so the parent's model list is exactly
// the set it can start with.
func (a *App) subagentModelPanel(c *mui.Context, chat *Chat) {
	options := a.chatConfigOptions(chat)
	option := modelOptionOf(options)
	thinking := a.subagentThinkingOption(chat, chat.SubagentModel)
	provider := a.subagentProvider(chat, option)

	// The check marks what the column is showing: the inherit row while
	// nothing is pinned or browsed, the chosen provider after either. Every
	// click therefore moves a check, as in the parent's model panel.
	inherited := chat.SubagentModel == "" && chat.SubagentThinking == "" && chat.SubagentProvider == ""

	mui.Row(c).Height(252).Gap(1).Children(func() {
		a.modelColumn(c, T("Provider"), func(inner *mui.Context) {
			inherit := a.modelItem(inner, T("Inherit parent"), inherited, false)
			if inherit.Clicked() {
				a.setSubagentSelection(chat, "", "")
			}
			if option == nil {
				a.composerCaption(inner, T("No options yet"))
				return
			}
			for _, name := range modelProviders(option) {
				name := name
				item := a.modelItem(inner, name, !inherited && name == provider, false)
				if item.Clicked() {
					chat.SubagentProvider = name
				}
			}
		})

		a.modelColumn(c, T("Model"), func(inner *mui.Context) {
			if option == nil {
				a.composerCaption(inner, T("No options yet"))
				return
			}
			choices := modelChoices(option, provider)
			if len(choices) == 0 {
				a.composerCaption(inner, T("No models"))
				return
			}
			for _, choice := range choices {
				choice := choice
				selected := chat.SubagentModel == choice.Value
				item := a.modelItem(inner, configChoiceName(option, choice.Value), selected, false)
				if item.Clicked() && !selected {
					// Levels belong to the model, so a level the new model does
					// not offer is dropped instead of shown as the child's effort.
					a.setSubagentSelection(chat, choice.Value, a.keepSubagentThinking(chat, choice.Value))
				}
			}
		})

		a.modelColumn(c, T("Thinking"), func(inner *mui.Context) {
			inherit := a.modelItem(inner, T("Inherit parent thinking"), chat.SubagentThinking == "", false)
			if inherit.Clicked() && chat.SubagentThinking != "" {
				a.setSubagentSelection(chat, chat.SubagentModel, "")
			}
			if thinking == nil || len(thinking.Options) == 0 {
				label := T("No thinking options")
				if thinking == nil && chat.SubagentModel == "" && chat.Session == nil {
					label = T("No options yet")
				}
				a.composerCaption(inner, label)
				return
			}
			for _, choice := range thinking.Options {
				choice := choice
				selected := chat.SubagentThinking == choice.Value
				item := a.modelItem(inner, configChoiceName(thinking, choice.Value), selected, false)
				if item.Clicked() && !selected {
					a.setSubagentSelection(chat, chat.SubagentModel, choice.Value)
				}
			}
		})
	})
}

// keepSubagentThinking keeps the pinned level for a new model when that model
// offers it, and drops it otherwise. pi clamps an unknown level at run time,
// but the chip would then name an effort the child does not use.
func (a *App) keepSubagentThinking(chat *Chat, model string) string {
	if chat.SubagentThinking == "" {
		return ""
	}
	option := a.subagentThinkingOption(chat, model)
	if option == nil {
		return ""
	}
	for _, choice := range option.Options {
		if choice.Value == chat.SubagentThinking {
			return chat.SubagentThinking
		}
	}
	return ""
}

// subagentThinkingOption returns the reasoning levels that belong to the model
// the children will run: the pinned model's cached snapshot, the parent's own
// levels while inheriting, or nil when that model has never been swept.
func (a *App) subagentThinkingOption(chat *Chat, model string) *acp.ConfigOption {
	options := a.chatConfigOptions(chat)
	model = strings.TrimSpace(model)
	if model == "" {
		return thinkingOptionOf(options)
	}
	if current := modelOptionOf(options); current != nil && current.CurrentValue == model {
		return thinkingOptionOf(options)
	}
	if snapshot := a.modelConfigOptions(chat.Agent.ID, model); len(snapshot) > 0 {
		return thinkingOptionOf(configOptionsForModel(snapshot, options, model))
	}
	return nil
}

// subagentProvider is the provider column's selection: the one the user is
// browsing, else the pinned model's provider, else where the parent runs.
func (a *App) subagentProvider(chat *Chat, option *acp.ConfigOption) string {
	providers := modelProviders(option)
	if chat.SubagentProvider != "" && containsString(providers, chat.SubagentProvider) {
		return chat.SubagentProvider
	}
	if provider := providerOf(chat.SubagentModel); provider != "" && containsString(providers, provider) {
		return provider
	}
	return chat.currentProvider(a.chatConfigOptions(chat))
}

// setSubagentSelection records the pick in the chat, the per-agent selection
// that a new draft starts from, and the state file a running agent reads. The
// panel stays open so the three columns can be used in one visit.
func (a *App) setSubagentSelection(chat *Chat, model, thinking string) {
	if chat == nil {
		return
	}
	model = strings.TrimSpace(model)
	thinking = strings.TrimSpace(thinking)
	if model == "" && thinking == "" {
		// Fully inherited: the browsed provider belonged to the old pick, and
		// clearing the browse state is the panel's own feedback for the click.
		chat.SubagentProvider = ""
	}
	if chat.SubagentModel == model && chat.SubagentThinking == thinking {
		return
	}
	chat.SubagentModel = model
	chat.SubagentThinking = thinking
	a.rememberSelection(chat)
	a.syncPiSubagentState(chat)
}

// bindPiSubagentState writes the conversation's pick and returns the
// environment entry that points the extension at it. Connect calls it before
// the process starts, so the first tool call already sees the pick.
func (a *App) bindPiSubagentState(chat *Chat) (string, bool) {
	path := a.piSubagentStatePath(chat)
	if path == "" {
		return "", false
	}
	a.syncPiSubagentState(chat)
	return agent.PiSubagentStateEnv + "=" + path, true
}

// bindPiSubagentHome returns the environment entry that points the delegate
// extension at the directory where it persists children's pi sessions. Without
// it a child is ephemeral and an interrupted run can only be started over, so
// Connect sets it whenever the app has a data directory.
func (a *App) bindPiSubagentHome(chat *Chat) (string, bool) {
	if chat == nil || chat.Agent.ID != agent.PiID {
		return "", false
	}
	dir := a.piSubagentHomeDir()
	if dir == "" {
		return "", false
	}
	return agent.PiSubagentHomeEnv + "=" + dir, true
}

// piSubagentHomeDir is the per-app root of children's pi sessions. The
// extension adds one directory per parent session under it, which keeps those
// sessions out of pi's own session list.
func (a *App) piSubagentHomeDir() string {
	root := strings.TrimSpace(a.DataDir)
	if root == "" {
		return ""
	}
	return filepath.Join(root, "subagents")
}

// syncPiSubagentState rewrites the state file the extension reads on every
// delegate call, so a pick made after the process started still applies. A
// failed write only costs the pick: the extension falls back to the parent's
// model and effort.
func (a *App) syncPiSubagentState(chat *Chat) {
	path := a.piSubagentStatePath(chat)
	if path == "" {
		return
	}
	if err := agent.WritePiSubagentState(path, chat.SubagentModel, chat.SubagentThinking); err != nil {
		a.appendAgentLog(agent.PiID, []byte("[subagent] "+err.Error()+"\n"))
	}
}

// piSubagentStatePath is one conversation's state file, or "" when the chat
// cannot have one: another agent, no id yet, or no writable temp directory.
func (a *App) piSubagentStatePath(chat *Chat) string {
	if chat == nil || chat.Agent.ID != agent.PiID || chat.ID <= 0 {
		return ""
	}
	dir := a.piSubagentStateDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, piSubagentStateFile(chat.ID))
}

// piSubagentStateFile is one conversation's file name in the runtime
// directory. Chat ids are unique for the run and only reused after a restart,
// when Connect rewrites the file before the process reads it.
func piSubagentStateFile(chatID int) string {
	return fmt.Sprintf("chat-%d.json", chatID)
}

// piSubagentStateDir creates the per-run directory once. It lives in the
// system temp directory because the files are runtime state: the settings file
// already remembers the pick, so a leftover directory only wastes a few bytes.
func (a *App) piSubagentStateDir() string {
	a.subagentDirOnce.Do(func() {
		dir, err := os.MkdirTemp("", "acp-gui-subagent-*")
		if err != nil {
			a.appendAgentLog(agent.PiID, []byte("[subagent] state dir: "+err.Error()+"\n"))
			return
		}
		a.subagentDir = dir
	})
	return a.subagentDir
}

// releasePiSubagentState drops a closed conversation's file. The directory
// itself goes on shutdown, or with the next reboot of the temp directory.
func (a *App) releasePiSubagentState(chat *Chat) {
	if chat == nil || chat.ID <= 0 || a.subagentDir == "" {
		return
	}
	_ = os.Remove(filepath.Join(a.subagentDir, piSubagentStateFile(chat.ID)))
}

// releasePiSubagentStates removes the whole runtime directory on shutdown.
func (a *App) releasePiSubagentStates() {
	if a.subagentDir == "" {
		return
	}
	_ = os.RemoveAll(a.subagentDir)
	a.subagentDir = ""
}
