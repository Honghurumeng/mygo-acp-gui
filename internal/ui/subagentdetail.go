package ui

import (
	"strings"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/session"
)

// planAgentKey identifies an Agents-section entry across plan updates. pi-acp
// sends the producer's id; older entries fall back to their content, which is
// stable while the row runs because the failure suffix only appears once.
func planAgentKey(entry session.PlanEntry) string {
	if entry.Agent != nil && strings.TrimSpace(entry.Agent.ID) != "" {
		return entry.Agent.ID
	}
	return entry.Content
}

// planAgentEntry returns the entry the detail dialog was opened for, or nil
// when a later plan update dropped it.
func planAgentEntry(chat *Chat, key string) *session.PlanEntry {
	if chat == nil || key == "" {
		return nil
	}
	for i := range chat.Plan {
		entry := &chat.Plan[i]
		if !entry.IsAgent() || planAgentKey(*entry) != key {
			continue
		}
		return entry
	}
	return nil
}

// planAgentRunning reports whether the worker has not reached a terminal state
// yet, so the dialog can say why it has no result instead of implying one.
func planAgentRunning(entry session.PlanEntry) bool {
	switch planAgentState(entry) {
	case "", "pending", "in_progress", "starting":
		return true
	default:
		return false
	}
}

// subagentDetailDialog shows what was sent to one subagent and what it
// returned. The panel row keeps only the status; this is where the full prompt
// and result live. The entry is looked up by planAgentKey on every frame, so a
// running worker's result appears without reopening the dialog.
func (a *App) subagentDetailDialog(c *mui.Context, chat *Chat) {
	if chat == nil || !chat.AgentDetailOpen {
		return
	}
	entry := planAgentEntry(chat, chat.AgentDetailKey)
	if entry == nil {
		chat.AgentDetailOpen = false
		chat.AgentDetailKey = ""
		return
	}

	t := c.Theme()
	md := a.chatMarkdown(chat)
	status := planAgentStatusLabel(*entry)
	statusColor := planAgentStatusColor(t, *entry)
	title := planAgentTitle(*entry)
	if title == "" {
		title = T("Subagent")
	}
	task := ""
	result := ""
	errorText := ""
	if entry.Agent != nil {
		task = strings.TrimSpace(entry.Agent.Task)
		if task == "" {
			task = strings.TrimSpace(entry.Agent.Description)
		}
		result = strings.TrimSpace(entry.Agent.Result)
		errorText = strings.TrimSpace(entry.Agent.Error)
	}
	emptyResult := T("No result was recorded.")
	if planAgentRunning(*entry) {
		emptyResult = T("The subagent is still running.")
	}

	windowW, windowH := c.Size()
	width := min(float32(720), max(float32(360), windowW-80))
	bodyMax := min(float32(520), max(float32(160), windowH-280))

	mui.Modal(c, &chat.AgentDetailOpen, func() {
		mui.Column(c).Width(width).Gap(10).Children(func() {
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				sectionLabel(c, T("SUBAGENT"))
				mui.Spacer(c)
				if entry.Agent != nil && entry.Agent.DurationMS > 0 {
					a.chatCaption(c, formatElapsed(time.Duration(entry.Agent.DurationMS)*time.Millisecond))
				}
				mui.Text(c, status).FontSize(a.chatFont(10)).TextColor(statusColor).
					Background(statusColor.Alpha(0.1)).Padding(2, 7).Radius(999).Shrink(0)
			})
			mui.Text(c, title).FontSize(a.chatFont(15)).Bold().
				SingleLine().MinWidth(0).Tooltip(entry.Content)
			mui.Scroll(c).MaxHeight(bodyMax).Gap(14).Children(func() {
				a.subagentDetailSection(c, md, T("Task sent to the subagent"), task,
					T("No task content was recorded."))
				mui.Column(c).Gap(4).Children(func() {
					a.subagentDetailHeading(c, T("Result returned by the subagent"))
					switch {
					case errorText != "":
						dangerAlert(c, T("Error"), errorText)
					case result != "":
						markdown.View(c, result, md)
					default:
						mutedText(c, emptyResult, a.chatFont(10)).Selectable()
					}
				})
			})
			mui.Row(c).Justify(mui.End).Gap(6).Children(func() {
				a.subagentContinueButton(c, chat, *entry)
				if quietButton(c, T("Close")).Clicked() {
					chat.AgentDetailOpen = false
				}
			})
		})
	})
	if !chat.AgentDetailOpen {
		chat.AgentDetailKey = ""
	}
}

// subagentDetailHeading follows the conversation's body size, including the
// system text scale, while keeping task and result headings slightly larger.
func (a *App) subagentDetailHeading(c *mui.Context, title string) mui.Element {
	return mui.Text(c, title).FontSize(a.chatBodyFont(c) * 1.1).Bold().TextColor(c.Theme().TextMuted)
}

// subagentDetailSection is one titled body of the dialog. The body is
// rendered as Markdown because both prompts and replies often carry lists or
// code fences.
func (a *App) subagentDetailSection(c *mui.Context, md *markdown.Options, title, body, empty string) {
	mui.Column(c).Gap(4).Children(func() {
		a.subagentDetailHeading(c, title)
		if strings.TrimSpace(body) != "" {
			markdown.View(c, body, md)
			return
		}
		mutedText(c, empty, a.chatFont(10)).Selectable()
	})
}
