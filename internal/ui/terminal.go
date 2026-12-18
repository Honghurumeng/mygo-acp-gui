package ui

import (
	"errors"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/terminal"
)

// resumeInTerminalAction is the title-bar button after the conversation title.
// It appears only for a built-in agent whose session id a native CLI can
// resume; a draft has nothing to continue yet.
func (a *App) resumeInTerminalAction(c *mui.Context, chat *Chat) {
	if chat == nil || !agent.SupportsTerminalResume(chat.Agent.ID) || chat.resumableSessionID() == "" {
		return
	}
	label := T("Resume in terminal")
	button := squareIconButton(c, label, 13).
		Tooltip(T("Open this session in a terminal and resume it with the agent's own CLI"))
	if button.Clicked() {
		a.resumeInTerminal(chat)
	}
	button.Children(func() {
		mui.Icon(c, terminalIcon).Size(13, 13).Shrink(0).AccessHidden(true)
	})
}

// resumeInTerminal runs the chat's agent CLI in a new terminal window on the
// session this chat owns. The GUI keeps its ACP process; the terminal program
// reads the agent's own session store, so the user chooses which one to keep
// talking to.
func (a *App) resumeInTerminal(chat *Chat) {
	if chat == nil {
		return
	}
	sessionID := chat.resumableSessionID()
	if sessionID == "" {
		return
	}
	var provider *agyprovider.Config
	if strings.TrimSpace(chat.Agent.ID) == agent.AgyID {
		provider = a.agyProvider()
	}
	request, err := agent.TerminalResumeSpec(chat.Agent, a.Env, provider, sessionID, chat.Workspace)
	if err != nil {
		a.terminalError(chat, err)
		return
	}
	open := a.openTerminal
	if open == nil {
		open = terminal.Open
	}
	if err := open(request); err != nil {
		a.terminalError(chat, err)
	}
}

// terminalError reports a failed terminal launch as the same error row the
// conversation already uses for attachment and fork failures.
func (a *App) terminalError(chat *Chat, err error) {
	if chat == nil || err == nil {
		return
	}
	a.addError(chat, errors.New(Tf("Could not open a terminal: %s", singleLine(err.Error()))))
}
