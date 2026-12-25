package ui

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
)

const (
	workspacePreviewLimit = 5
)

// syncWorkspaces makes sure the workspace list covers the current draft and
// every open conversation.
func (a *App) syncWorkspaces() {
	if a.WorkspaceCollapsed == nil {
		a.WorkspaceCollapsed = make(map[string]bool)
	}
	if a.WorkspaceExpanded == nil {
		a.WorkspaceExpanded = make(map[string]bool)
	}
	a.ensureWorkspace(a.Workspace)
	for _, chat := range a.chatsSnapshot() {
		a.ensureWorkspace(chat.Workspace)
	}
}

// ensureWorkspace appends an absolute path to the sidebar list once. Symlink
// aliases of an existing workspace are not added as a second group.
func (a *App) ensureWorkspace(path string) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) {
		return
	}
	path = filepath.Clean(path)
	target := canonicalWorkspace(path)
	for _, existing := range a.Workspaces {
		if existing == path || sameWorkspace(canonicalWorkspace(existing), target) {
			return
		}
	}
	a.Workspaces = append(a.Workspaces, path)
}

func sameWorkspace(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return a == b
	}
	if filepath.IsAbs(a) && filepath.IsAbs(b) {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return a == b
}

func (a *App) chatsInWorkspace(workspace string) []*Chat {
	var chats []*Chat
	for _, chat := range a.Chats {
		if sameWorkspace(chat.Workspace, workspace) {
			chats = append(chats, chat)
		}
	}
	return chats
}

// workspaceRow is one entry of a workspace group: an open conversation or a
// saved session that has no open tab.
type workspaceRow struct {
	chat  *Chat
	saved *savedSession
	at    time.Time
}

// workspaceRows merges open conversations and saved sessions into one list
// ordered by last activity, newest first. A draft conversation uses its
// creation time, so clicking ＋ puts it on top instead of below older rows.
func (a *App) workspaceRows(workspace string) []workspaceRow {
	chats := a.chatsInWorkspace(workspace)
	rows := make([]workspaceRow, 0, len(chats))
	for _, chat := range chats {
		rows = append(rows, workspaceRow{chat: chat, at: a.chatActivityAt(chat)})
	}
	saved := a.savedSessionsFor(workspace)
	for i := range saved {
		rows = append(rows, workspaceRow{saved: &saved[i], at: savedUpdatedAt(saved[i].SessionSummary)})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].at.Equal(rows[j].at) {
			return rows[i].at.After(rows[j].at)
		}
		switch {
		case rows[i].chat != nil && rows[j].chat != nil:
			// Same clock tick: the newer conversation has the larger ID.
			return rows[i].chat.ID > rows[j].chat.ID
		case rows[i].chat != nil, rows[j].chat != nil:
			// Open conversations outrank saved history on a tie.
			return rows[i].chat != nil
		}
		return false
	})
	return rows
}

func (a *App) sidebar(c *mui.Context) {
	t := c.Theme()
	windowW, _ := c.Size()
	mui.Column(c).Width(a.sidebarPaneWidth(windowW)).FillHeight().
		Background(t.Surface).
		BorderWidth(0, 1, 0, 0).BorderColor(t.Border).
		Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Padding(14, 14, 8, 14).Children(func() {
				mui.Text(c, "ACP GUI").FontSize(a.workspaceFont(16)).Bold().Grow(1)
				mutedText(c, "v"+a.Version, a.workspaceFont(10))
			})

			mui.Column(c).Gap(8).Padding(0, 0, 10, 0).Grow(1).Children(func() {
				mui.Row(c).Gap(6).AlignItems(mui.Center).Padding(0, 14, 0, 12).Children(func() {
					mui.Text(c, T("Workspaces")).FontSize(a.workspaceFont(10)).Bold().TextColor(t.TextMuted).Grow(1)
					if signButton(c, T("Add workspace"), true, a.workspaceFont(13)).Clicked() {
						a.addWorkspace()
					}
				})
				mui.Column(c).Gap(8).Padding(0, 12).Children(func() {
					a.savedSessionsStatus(c)
					a.sidebarFilters(c)
				})
				// The scroll view runs to the sidebar's right edge so its overlay
				// scrollbar sits near the border, not inside the content gutter.
				// Rows keep a matching inset that also clears the scrollbar.
				mui.Scroll(c).Grow(1).Children(func() {
					mui.Column(c).Gap(2).Padding(0, 14, 0, 12).Children(func() {
						for _, workspace := range a.shownWorkspaces() {
							a.workspaceGroup(c, workspace)
						}
					})
				})
			})
			a.sidebarStatus(c)
		})
}

func (a *App) savedSessionsStatus(c *mui.Context) {
	t := c.Theme()
	switch {
	case a.SavedLoading:
		mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
			mui.Spinner(c)
			a.workspaceCaption(c, T("Syncing saved sessions from agent…"))
		})
	case a.SavedError != "":
		mui.Text(c, truncate(Tf("Saved sessions: %s", a.SavedError), 120)).
			FontSize(a.workspaceFont(9)).TextColor(t.Danger).Tooltip(a.SavedError)
	}
}

// sidebarFilters expose locally removed rows: sessions stay in the archive and
// workspaces stay in settings, so both need a visible restore affordance.
func (a *App) sidebarFilters(c *mui.Context) {
	hiddenSessions := a.hiddenArchivedCount()
	removedWorkspaces := a.removedWorkspaceCount()
	if hiddenSessions == 0 && !a.ShowDeleted && removedWorkspaces == 0 && !a.ShowRemovedWorkspaces {
		return
	}
	mui.Row(c).Gap(6).AlignItems(mui.Center).Children(func() {
		if hiddenSessions > 0 || a.ShowDeleted {
			label := Tf("Show deleted (%s)", strconv.Itoa(hiddenSessions))
			tip := T("Show locally deleted saved sessions")
			if a.ShowDeleted {
				label = T("Hide deleted")
				tip = T("Hide locally deleted saved sessions")
			}
			if quietButton(c, label).Label(tip).FontSize(a.workspaceFont(9)).Clicked() {
				a.ShowDeleted = !a.ShowDeleted
			}
		}
		if removedWorkspaces > 0 || a.ShowRemovedWorkspaces {
			label := Tf("Show removed (%s)", strconv.Itoa(removedWorkspaces))
			tip := T("Show locally removed workspaces")
			if a.ShowRemovedWorkspaces {
				label = T("Hide removed")
				tip = T("Hide locally removed workspaces")
			}
			if quietButton(c, label).Label(tip).FontSize(a.workspaceFont(9)).Clicked() {
				a.ShowRemovedWorkspaces = !a.ShowRemovedWorkspaces
			}
		}
	})
}

func (a *App) workspaceGroup(c *mui.Context, workspace string) {
	t := c.Theme()
	collapsed := a.WorkspaceCollapsed[workspace]
	removed := a.workspaceRemoved(workspace)
	label := filepath.Base(workspace)
	if label == "" || label == "." || label == string(filepath.Separator) {
		label = workspace
	}
	display := label
	if removed {
		display = "[removed] " + label
	}
	rows := a.workspaceRows(workspace)
	total := len(rows)

	mui.Row(c).Gap(2).AlignItems(mui.Center).Children(func() {
		head := mui.ButtonBase(c).Grow(1).Gap(5).Padding(4, 8).Radius(8).
			Background(t.Background)
		head.Children(func() {
			expandArrow(c, !collapsed, a.workspaceFont(10))
			title := mui.Text(c, display).FontSize(a.workspaceFont(11)).Bold().Grow(1).SingleLine()
			if removed {
				title.TextColor(t.TextMuted)
			}
			if total > 0 {
				mutedText(c, formatCount(total), a.workspaceFont(9))
			}
		})
		if head.Clicked() {
			a.toggleWorkspaceCollapsed(workspace)
		}

		menu := menuTrigger(c, Tf("Workspace actions for %s", label), t.Background, a.workspaceFont(11))
		if menu.Clicked() {
			if a.WorkspaceMenuOpen == workspace {
				a.WorkspaceMenuOpen = ""
			} else {
				a.WorkspaceMenuOpen = workspace
			}
		}
		open := a.WorkspaceMenuOpen == workspace
		mui.Popover(c, menu, &open, func() {
			mui.Column(c).Width(168).Gap(2).Children(func() {
				if removed {
					if quietButton(c, T("Restore workspace")).FillWidth().FontSize(a.workspaceFont(11)).Clicked() {
						open = false
						a.restoreWorkspace(workspace)
					}
					return
				}
				if dangerButton(c, T("Remove workspace")).FillWidth().FontSize(a.workspaceFont(11)).Clicked() {
					open = false
					a.removeWorkspace(workspace)
				}
			})
		})
		if !open && a.WorkspaceMenuOpen == workspace {
			a.WorkspaceMenuOpen = ""
		}

		if !removed {
			plus := signButton(c, Tf("New conversation in %s", label), true, a.workspaceFont(12))
			if plus.Clicked() {
				a.newConversationIn(workspace)
			}
		}
	})

	if collapsed {
		return
	}

	// The header's ＋ and menu can add or reopen rows while it is built, so
	// rebuild the list before drawing it (as the old chats/saved split did).
	rows = a.workspaceRows(workspace)
	total = len(rows)
	if total == 0 {
		a.workspaceCaption(c, T("No conversations yet")).Padding(2, 16)
		return
	}

	expanded := a.WorkspaceExpanded[workspace]
	limit := total
	if !expanded && limit > workspacePreviewLimit {
		limit = workspacePreviewLimit
	}
	mui.Column(c).Gap(1).Padding(0, 0, 0, 12).Children(func() {
		for i := 0; i < limit; i++ {
			// Rows are ordered by last activity; the preview limit applies to
			// open conversations and saved history together.
			if row := rows[i]; row.chat != nil {
				a.conversationRow(c, row.chat)
			} else {
				a.savedSessionRow(c, *row.saved)
			}
		}
		if total > workspacePreviewLimit {
			if expanded {
				if quietButton(c, T("Show less")).Label(Tf("Show less in %s", label)).FontSize(a.workspaceFont(9)).Clicked() {
					a.WorkspaceExpanded[workspace] = false
				}
			} else {
				more := total - workspacePreviewLimit
				if quietButton(c, Tf("Show %s more", formatCount(more))).Label(Tf("Show more in %s", label)).FontSize(a.workspaceFont(9)).Clicked() {
					a.WorkspaceExpanded[workspace] = true
				}
			}
		}
	})
}

func (a *App) conversationRow(c *mui.Context, chat *Chat) {
	t := c.Theme()
	state := chatRowStateOf(chat, chat == a.activeChat())
	background := chatRowBackground(t, state)
	mui.Row(c).Gap(2).AlignItems(mui.Center).Children(func() {
		button := mui.ButtonBase(c).Grow(1).Gap(5).Padding(4, 10).Radius(chatRowRadius).
			Background(background).
			Draw(func(p *mui.Painter, r mui.Rect) { chatRowOverlay(p, r, state) })
		button.Children(func() {
			if chat.sleeping() {
				// Same quiet marker as saved sessions: the process is not
				// running, but the tab keeps its transcript until the next prompt.
				mutedText(c, "◷", a.workspaceFont(9))
			}
			agentBadge(c, chat.Agent.ID, 11)
			mui.Text(c, chat.name()).FontSize(a.workspaceFont(11)).Grow(1).MinWidth(0).SingleLine()
			if stamp := savedTimeLabel(a.chatActivityAt(chat)); stamp != "" {
				mutedText(c, stamp, a.workspaceFont(8))
			}
		})
		if button.Clicked() {
			a.selectChat(chat)
		}

		// Keep the row's selection/finished tint in the menu fill, but the
		// menu is the row button's sibling: its actual exterior is Surface.
		menu := tintedMenuTrigger(c, Tf("Conversation actions for %s", chat.name()), background.Over(t.Surface), t.Surface, a.workspaceFont(11))
		if menu.Clicked() {
			chat.MenuOpen = !chat.MenuOpen
		}
		mui.Popover(c, menu, &chat.MenuOpen, func() {
			mui.Column(c).Width(132).Gap(2).Children(func() {
				if a.copySessionIDMenuItem(c, chat.Agent.ID, chat.resumableSessionID()) {
					chat.MenuOpen = false
				}
				if quietButton(c, T("Rename")).FillWidth().FontSize(a.workspaceFont(11)).Clicked() {
					chat.MenuOpen = false
					a.openRename(chat)
				}
				forceStop := dangerButton(c, T("Force stop")).FillWidth().FontSize(a.workspaceFont(11))
				forceStop.Disabled(!chat.canForceStop())
				if forceStop.Clicked() {
					chat.MenuOpen = false
					a.openForceStop(chat)
				}
				if dangerButton(c, T("Delete")).FillWidth().FontSize(a.workspaceFont(11)).Clicked() {
					chat.MenuOpen = false
					a.removeChat(chat)
				}
			})
		})
	})
}

// copySessionIDMenuItem shares the compact identity format between open and
// saved conversations. Drafts without an agent-side session cannot copy an ID.
func (a *App) copySessionIDMenuItem(c *mui.Context, agentID, sessionID string) bool {
	agentID, sessionID = strings.TrimSpace(agentID), strings.TrimSpace(sessionID)
	copy := quietButton(c, T("Copy ID")).FillWidth().FontSize(a.workspaceFont(11))
	copy.Disabled(agentID == "" || sessionID == "")
	if copy.Clicked() {
		c.WriteClipboard(agentID + ":" + sessionID)
		return true
	}
	return false
}

func (a *App) openRename(chat *Chat) {
	if chat == nil {
		return
	}
	a.RenameChat = chat
	a.RenameSaved = false
	a.RenameAgentID = ""
	a.RenameSessionID = ""
	a.RenameText = a.archivedShowName(chat.Agent.ID, chat.Info.SessionID)
	if strings.TrimSpace(a.RenameText) == "" {
		a.RenameText = chat.Title
	}
	if strings.TrimSpace(a.RenameText) == "" {
		a.RenameText = chat.name()
	}
	a.RenameOpen = true
}

func (a *App) renameDialog(c *mui.Context) {
	if !a.RenameOpen || (a.RenameChat == nil && !a.RenameSaved) {
		return
	}
	chat := a.RenameChat
	mui.Modal(c, &a.RenameOpen, func() {
		mui.Column(c).Gap(10).Width(360).Children(func() {
			mui.Text(c, T("Rename conversation")).FontSize(a.workspaceFont(16)).Bold()
			mui.TextInput(c, &a.RenameText).
				Label(T("Conversation name")).
				Placeholder(T("Conversation name")).
				MaxLength(maxSessionTitleRunes)
			mutedText(c, Tf("Up to %d characters", maxSessionTitleRunes), a.workspaceFont(9))
			mui.Row(c).Gap(8).Justify(mui.End).Children(func() {
				if quietButton(c, T("Cancel")).Clicked() {
					a.RenameOpen = false
					a.RenameChat = nil
					a.RenameSaved = false
				}
				if primaryButton(c, T("Save")).Clicked() {
					if title := limitSessionTitle(a.RenameText); title != "" {
						switch {
						case a.RenameSaved:
							a.setArchivedShowName(a.RenameAgentID, a.RenameSessionID, title)
						case chat != nil:
							chat.Title = title
							if strings.TrimSpace(chat.Info.SessionID) != "" {
								a.setArchivedShowName(chat.Agent.ID, chat.Info.SessionID, title)
							}
						}
					}
					a.RenameOpen = false
					a.RenameChat = nil
					a.RenameSaved = false
				}
			})
		})
	})
	if !a.RenameOpen {
		a.RenameChat = nil
		a.RenameSaved = false
	}
}

func (a *App) sidebarStatus(c *mui.Context) {
	t := c.Theme()
	mui.Column(c).Gap(3).Padding(8, 12).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
		mui.Row(c).Gap(8).AlignItems(mui.Start).Children(func() {
			mui.Column(c).Grow(1).Gap(3).Children(func() {
				for _, status := range a.AgentStatuses {
					color := t.TextMuted
					switch status.Status {
					case AgentReady:
						color = t.Success
					case AgentProbing, AgentNeedsAuth:
						color = t.Warning
					case AgentMissing, AgentNotACP, AgentError:
						color = t.Danger
					}
					row := mui.Row(c).Gap(5).AlignItems(mui.Center)
					row.Children(func() {
						dot := mui.Box(c).Size(5, 5).Radius(3).Background(color)
						_ = dot
						label := status.Name
						if version := agentVersionLabel(status.Version); version != "" {
							label += " " + version
						}
						mutedText(c, label, a.workspaceFont(9)).Grow(1).SingleLine()
						mui.Text(c, T(status.Status)).FontSize(a.workspaceFont(9)).TextColor(color).SingleLine()
					})
					detail := strings.TrimSpace(status.Detail)
					if detail != "" {
						row.Tooltip(agentStatusTip(status, detail))
					}
					if latest := strings.TrimSpace(status.LatestVersion); latest != "" {
						mutedText(c, Tf("Update available: %s", agentVersionLabel(latest)), a.workspaceFont(9)).
							TextColor(t.Warning).SingleLine().
							Tooltip(Tf("%s %s is installed; the latest version is %s. Update it yourself; ACP GUI does not update agents.",
								status.Name, agentVersionLabel(status.Version), agentVersionLabel(latest)))
					}
					if note := strings.TrimSpace(status.UpdateError); note != "" {
						// The agent's own update manifest is undocumented; surface a
						// changed or unreachable response instead of staying silent
						// like the npm checks.
						mutedText(c, T("Update check failed"), a.workspaceFont(9)).
							TextColor(t.Warning).SingleLine().
							Tooltip(status.Name + ": " + note)
					}
				}
				if !a.Resolving && !a.anyLiveChat() && !a.injectedAgents {
					if quietButton(c, T("Refresh agents")).FontSize(a.workspaceFont(9)).Clicked() {
						a.retryDiscovery()
					}
				}
				if a.SettingsWarning != "" {
					mui.Text(c, Tf("Settings: %s", truncate(a.SettingsWarning, 80))).
						FontSize(a.workspaceFont(9)).TextColor(t.Warning).Tooltip(a.SettingsWarning)
				}
			})

			// The footer actions stack, settings first: the usage and
			// subscription buttons sit below the gear, so the gear keeps the
			// place it had.
			mui.Column(c).Gap(2).Shrink(0).Children(func() {
				a.sidebarFooterButton(c, settingsIcon, T("Settings"), a.openSettings)
				a.sidebarFooterButton(c, chartColumnIcon, T("Usage"), a.openUsage)
				a.sidebarFooterButton(c, creditCardIcon, T("Subscriptions"), a.openSubscriptions)
			})
		})
	})
}

// sidebarFooterButton is one outlined quiet icon button of the sidebar's
// footer. It is a square 26 × 26 box (5 DIP padding plus the 1 DIP border on
// every side of the 14 DIP icon); label remains both the tooltip and
// accessible name.
func (a *App) sidebarFooterButton(c *mui.Context, icon *mui.SVG, label string, action func()) {
	b := buttonBase(c, label).Padding(5, 5).Radius(8).Shrink(0)
	styleQuietButton(c, b, c.Theme().Surface)
	b.Label(label).Tooltip(label)
	b.Children(func() {
		mui.Icon(c, icon).Size(14, 14)
	})
	if b.Clicked() {
		action()
	}
}

// agentStatusTip is a sidebar agent row's tooltip: the agent's name and the
// reason it cannot be used. Discovery writes its own reasons in English and
// they are translated here; an agent's stderr is shown as it came.
func agentStatusTip(status AgentStatus, detail string) string {
	text := agentDetailText(detail)
	name := strings.TrimSpace(status.Name)
	// The launch errors already name their agent, in lower case ("pi:",
	// "codex:"), so the row's name is only added when it is missing.
	if name == "" || strings.HasPrefix(strings.ToLower(text), strings.ToLower(name)+": ") {
		return text
	}
	return name + ": " + text
}

// agentDetailText translates one discovery reason. The sentences that carry
// the version found on the machine are matched by their fixed prefix, so the
// version itself stays data; anything else, agent stderr included, is left in
// English and shown as written.
func agentDetailText(detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return ""
	}
	if text := T(detail); text != detail {
		return text
	}
	for _, prefix := range []string{
		"pi: Node.js 22+ required, found ",
		"codex: Node.js 22+ required, found ",
		"command-code needs Node.js 22+, found ",
	} {
		if version, ok := strings.CutPrefix(detail, prefix); ok {
			return Tf(prefix+"%s", version)
		}
	}
	return detail
}

// agentVersionLabel prefixes a CLI version for the sidebar without doubling
// an existing leading v.
func agentVersionLabel(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return ""
	}
	if strings.HasPrefix(version, "v") || strings.HasPrefix(version, "V") {
		return version
	}
	return "v" + version
}
