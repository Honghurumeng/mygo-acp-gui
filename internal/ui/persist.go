package ui

import (
	"path/filepath"
	"strings"

	"github.com/reed/acp-gui/internal/settings"
)

// persistSettings writes the last agent, workspace and MCP defaults. It is
// called from UI events and again on shutdown, and does nothing when the app
// was started without a data directory (tests, portable runs).
func (a *App) persistSettings() error {
	if a.settings == nil {
		return nil
	}
	file := settings.File{
		Version:      settings.CurrentVersion,
		Paths:        a.settingsPaths,
		Appearance:   a.Appearance,
		Theme:        a.Theme,
		Language:     a.Language,
		Fonts:        normalizeFontScales(a.Fonts),
		ViewerWidth:  normalizeViewerWidth(a.ViewerWidth),
		SidebarWidth: normalizeSidebarWidth(a.SidebarWidth),
		// The right column keeps its built-in width when it was never dragged.
		RightPanelWidth:          normalizeRightPanelWidth(a.RightPanelWidth),
		Notifications:            a.NotificationsEnabled,
		DockBadge:                a.DockBadgeEnabled,
		Webhook:                  a.Webhook.Normalize(),
		OneOff:                   a.OneOff.Normalize(),
		QuickMessages:            a.QuickMessages,
		QuickMessageEditorHeight: normalizeQuickMessageEditorHeight(a.QuickMessageEditorHeight),
		AgyProvider:              a.AgyProvider.Normalize(),
		Subscriptions:            a.Subscriptions.Normalize(),
	}
	if len(a.lastSelections) > 0 {
		file.LastSelections = make(map[string]settings.Selection, len(a.lastSelections))
		for agentID, selection := range a.lastSelections {
			file.LastSelections[agentID] = selection
		}
	}
	file.Workspaces = a.savedWorkspaces()
	file.RemovedWorkspaces = a.removedWorkspaceList()
	file.CollapsedWorkspaces = a.collapsedWorkspaceList()
	if chat := a.activeChat(); chat != nil {
		file.LastAgent = chat.Agent.ID
		file.LastWorkspace = strings.TrimSpace(chat.Workspace)
	} else {
		if a.AgentIndex >= 0 && a.AgentIndex < len(a.Agents) {
			file.LastAgent = a.Agents[a.AgentIndex].ID
		}
		file.LastWorkspace = strings.TrimSpace(a.Workspace)
	}
	if err := a.settings.Save(file); err != nil {
		a.SettingsWarning = err.Error()
		return err
	}
	return nil
}

// savedWorkspaces returns the sidebar list plus any workspace currently in
// use, so a chat moved by opening a saved session is not lost on restart.
func (a *App) savedWorkspaces() []string {
	seen := make(map[string]bool, len(a.Workspaces)+len(a.Chats)+1)
	out := make([]string, 0, len(a.Workspaces)+len(a.Chats)+1)
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || !filepath.IsAbs(path) {
			return
		}
		path = filepath.Clean(path)
		if seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	for _, workspace := range a.Workspaces {
		add(workspace)
	}
	add(a.Workspace)
	for _, chat := range a.Chats {
		add(chat.Workspace)
	}
	return out
}
