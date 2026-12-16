package ui

import (
	"sort"
	"strings"

	"github.com/reed/acp-gui/internal/session"
)

// markSubagentListed puts an OpenCode child session into the Agents tray. The
// tray opens automatically when this is the first agent row; later rows keep
// whatever fold state the user chose. OpenCode children are created listed in
// ensureSubagent; this stays the idempotent entry point for the update paths.
func markSubagentListed(chat *Chat, sub *Subagent) {
	if chat == nil || sub == nil || sub.Listed {
		return
	}
	hadAgents := len(chat.agentEntries()) > 0
	sub.Listed = true
	if !hadAgents {
		chat.AgentsOpen = true
	}
}

// agentEntries returns every row that belongs in the Agents tray: pi-acp's
// plan agents plus OpenCode child sessions restored from history or streamed
// on the private child channel. It does not modify Chat.Plan.
func (c *Chat) agentEntries() []session.PlanEntry {
	if c == nil {
		return nil
	}
	var out []session.PlanEntry
	for _, entry := range c.Plan {
		if entry.IsAgent() {
			out = append(out, entry)
		}
	}
	out = append(out, c.listedSubagentEntries()...)
	return out
}

// listedSubagentEntries builds Agents-section rows for OpenCode's child
// sessions. The rows are synthesized on each frame so live status, task and
// result stay current without copying them into Chat.Plan, where a later agent
// plan update would overwrite them.
func (c *Chat) listedSubagentEntries() []session.PlanEntry {
	if c == nil || len(c.Subagents) == 0 {
		return nil
	}
	subs := make([]*Subagent, 0, len(c.Subagents))
	for _, sub := range c.Subagents {
		if sub != nil && sub.Listed {
			subs = append(subs, sub)
		}
	}
	if len(subs) == 0 {
		return nil
	}
	sort.SliceStable(subs, func(i, j int) bool {
		if subs[i].order != subs[j].order {
			return subs[i].order < subs[j].order
		}
		left, right := 0, 0
		if subs[i].Card != nil {
			left = subs[i].Card.ID
		}
		if subs[j].Card != nil {
			right = subs[j].Card.ID
		}
		if left != right {
			return left < right
		}
		return subs[i].ID < subs[j].ID
	})
	entries := make([]session.PlanEntry, 0, len(subs))
	for _, sub := range subs {
		status := subagentStatus(sub)
		title := strings.TrimSpace(sub.Title)
		if title == "" {
			title = strings.TrimSpace(sub.Description)
		}
		if title == "" {
			title = subagentName(sub)
		}
		agent := &session.PlanAgent{
			ID:               sub.ID,
			Description:      sub.Description,
			Task:             c.subagentTask(sub),
			Result:           c.subagentResult(sub.ID),
			Error:            sub.Error,
			Model:            strings.TrimSpace(sub.Model),
			Thinking:         strings.TrimSpace(sub.Thinking),
			ParentTurn:       sub.ParentTurn,
			Tokens:           sub.Tokens,
			InputTokens:      sub.InputTokens,
			OutputTokens:     sub.OutputTokens,
			ThoughtTokens:    sub.ThoughtTokens,
			CacheReadTokens:  sub.CacheReadTokens,
			CacheWriteTokens: sub.CacheWriteTokens,
		}
		if !sub.StartedAt.IsZero() && !sub.EndedAt.IsZero() {
			if elapsed := sub.EndedAt.Sub(sub.StartedAt); elapsed > 0 {
				agent.DurationMS = elapsed.Milliseconds()
			}
		}
		entries = append(entries, session.PlanEntry{
			Content:  title,
			Status:   status,
			Priority: "medium",
			Section:  session.PlanSectionAgents,
			Agent:    agent,
		})
	}
	return entries
}

// subagentTask is the prompt shown in the detail dialog: the native tool
// call's prompt when known, otherwise the child's first inbound message.
func (c *Chat) subagentTask(sub *Subagent) string {
	if sub == nil {
		return ""
	}
	if task := strings.TrimSpace(sub.Task); task != "" {
		return task
	}
	if c == nil {
		return ""
	}
	for _, message := range c.Messages {
		if message == nil || message.Role != RoleInbound || message.SubagentID != sub.ID {
			continue
		}
		if text := strings.TrimSpace(message.Text); text != "" {
			return text
		}
	}
	return ""
}

// subagentResult is the child's final assistant reply in full, as returned to
// the parent.
func (c *Chat) subagentResult(subagentID string) string {
	if c == nil || subagentID == "" {
		return ""
	}
	for i := len(c.Messages) - 1; i >= 0; i-- {
		message := c.Messages[i]
		if message == nil || message.Role != RoleAssistant || message.SubagentID != subagentID {
			continue
		}
		if text := strings.TrimSpace(message.Text); text != "" {
			return text
		}
	}
	return ""
}
