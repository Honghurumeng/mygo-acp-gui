package ui

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/session"
)

func TestOpenCodeHistorySubagentReachesTrayAndDetail(t *testing.T) {
	workspace := t.TempDir()
	parentSession := &session.Session{}
	var loadedChild, loadedCwd string
	app := New(Options{
		Version:   "test",
		Workspace: workspace,
		Agents:    []agent.LaunchSpec{},
		LoadSubagentUsage: func(ctx context.Context, s *session.Session, sessionID, cwd string) (session.OpenCodeChildUsage, error) {
			if s != parentSession || cwd != workspace {
				t.Errorf("usage loader got session %p cwd %q", s, cwd)
			}
			return session.OpenCodeChildUsage{
				Tokens: 135, InputTokens: 100, OutputTokens: 15, ThoughtTokens: 10, CacheReadTokens: 20,
			}, nil
		},
		LoadSubagentTranscript: func(ctx context.Context, s *session.Session, sessionID, cwd string) (session.Info, []session.Event, error) {
			loadedChild, loadedCwd = sessionID, cwd
			if s != parentSession {
				t.Errorf("loader got session %p, want parent %p", s, parentSession)
			}
			return session.Info{
					SessionID: sessionID,
					ConfigOptions: []acp.ConfigOption{
						{ID: "model", Name: "Model", Category: "model", CurrentValue: "opencode/deepseek-v4.1-flash-free"},
						{ID: "effort", Name: "Effort", Category: "thought_level", CurrentValue: "low"},
					},
				}, []session.Event{
					{
						Kind:      session.UpdateUserChunk,
						SessionID: sessionID,
						Text:      "You are a subagent spawned by another session.\n你是一个测试用子代理。请只回复一句\"你好\"。",
					},
					{
						Kind:      session.UpdateMessageChunk,
						SessionID: sessionID,
						Text:      "你好",
						MessageID: "msg_child",
					},
				}, nil
		},
	})
	app.MD.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt := mui.NewTester(app.View, 1060, 760)
	chat := current(app)
	chat.Agent = agent.LaunchSpec{ID: agent.OpenCodeID, Name: "OpenCode"}
	chat.Session = parentSession
	chat.Info.SessionID = "ses_parent"
	chat.Workspace = workspace
	chat.replaying = true
	chat.Info.ConfigOptions = []acp.ConfigOption{
		{ID: "model", Name: "Model", Category: "model", CurrentValue: "opencode-go/parent-model"},
		{ID: "effort", Name: "Effort", Category: "thought_level", CurrentValue: "high"},
	}
	app.applyUpdate(chat, session.Event{
		Session: parentSession,
		Kind:    session.UpdateUserChunk,
		Text:    "检查一下子代理",
	})

	app.applyUpdate(chat, session.Event{
		Session: parentSession,
		Kind:    session.UpdateToolCall,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_spawn",
			Name:       "subagent",
			Title:      "subagent",
			Kind:       "think",
			Status:     "pending",
			RawInput:   json.RawMessage(`{"agent":"general","description":"发送你好","prompt":"你是一个测试用子代理。请只回复一句\"你好\"。"}`),
		},
	})
	if len(chat.Subagents) != 0 {
		t.Fatalf("subagent appeared before the child id arrived: %+v", chat.Subagents)
	}
	app.applyUpdate(chat, session.Event{
		Session: parentSession,
		Kind:    session.UpdateToolCallDone,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_spawn",
			Status:     "completed",
			RawOutput:  json.RawMessage(`{"metadata":{"sessionID":"ses_child","status":"running"}}`),
		},
	})

	sub := chat.subagent("ses_child")
	if sub == nil {
		t.Fatalf("restored subagent missing: %+v", chat.Subagents)
	}
	if !sub.Listed || sub.Task == "" || sub.Title != "发送你好" || sub.ParentTurn != 1 {
		t.Fatalf("restored subagent = %+v", sub)
	}
	if sub.Card != nil {
		t.Fatalf("tray-only OpenCode child kept an inline card: %+v", sub.Card)
	}
	waitFor(t, app, tt, func() bool { return sub.Hydrated })
	if loadedChild != "ses_child" || loadedCwd != workspace {
		t.Fatalf("loader called with child=%q cwd=%q", loadedChild, loadedCwd)
	}
	if sub.Model != "opencode/deepseek-v4.1-flash-free" || sub.Thinking != "low" {
		t.Fatalf("hydrated config = %q / %q", sub.Model, sub.Thinking)
	}
	if sub.Tokens != 135 || sub.InputTokens != 100 || sub.OutputTokens != 15 ||
		sub.ThoughtTokens != 10 || sub.CacheReadTokens != 20 {
		t.Fatalf("hydrated usage = %+v", sub)
	}
	tt.Frame()
	if !chat.AgentsOpen {
		t.Fatal("Agents tray did not open for the OpenCode subagent")
	}
	tray, ok := tt.AccessByRole(mui.RoleGroup, T("Subagent list"))
	if !ok || tray.Bounds.W <= 0 || tray.Bounds.H <= 0 {
		t.Fatalf("subagent list missing; texts: %q", tt.Texts())
	}
	rowLabel := "Open the task and result for [1] 发送你好"
	if _, ok := tt.Find(rowLabel); !ok {
		t.Fatalf("tray row missing; texts: %q", tt.Texts())
	}
	if !tt.HasText("Completed") || !tt.HasText("opencode/deepseek-v4.1-flash-free·low") || !tt.HasText("135 tok") {
		t.Errorf("restored subagent row is missing metadata; texts: %q", tt.Texts())
	}
	// The conversation flow has no subagent card: only the parent's native
	// tool call renders, styled as an ordinary tool card.
	var spawn *Message
	subagentCards := 0
	for _, message := range chat.Messages {
		if message == nil {
			continue
		}
		if message.Role == RoleSubagent {
			subagentCards++
		}
		if message.Role == RoleTool && message.ToolCallID == "call_spawn" {
			spawn = message
		}
	}
	if subagentCards != 0 {
		t.Errorf("OpenCode subagent cards in conversation = %d, want none", subagentCards)
	}
	if spawn == nil || spawn.ToolKind != "other" {
		t.Fatalf("parent spawn tool card = %+v, want ordinary tool card", spawn)
	}
	for _, row := range conversationRows(chat) {
		if row.SubagentID != "" || row.Role == RoleSubagent {
			t.Fatalf("child row leaked into the parent conversation: %+v", row)
		}
	}
	rows := subagentTranscript(chat, "ses_child")
	var transcript string
	for _, row := range rows {
		transcript += row.Text
	}
	if !strings.Contains(transcript, "你是一个测试用子代理") || !strings.Contains(transcript, "你好") {
		t.Fatalf("restored child transcript = %q", transcript)
	}
	if strings.Contains(transcript, "You are a subagent spawned by another session") {
		t.Errorf("child transcript kept the transport prelude: %q", transcript)
	}

	if err := tt.Click(rowLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		"Task sent to the subagent",
		"你是一个测试用子代理。请只回复一句\"你好\"。",
		"Result returned by the subagent",
		"你好",
	} {
		if !tt.HasText(want) {
			t.Errorf("detail dialog missing %q; texts: %q", want, tt.Texts())
		}
	}
}

func TestOpenCodeLiveSubagentLinksToolCallAndTray(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{},
		LoadSubagentUsage: func(context.Context, *session.Session, string, string) (session.OpenCodeChildUsage, error) {
			return session.OpenCodeChildUsage{}, nil
		},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt := mui.NewTester(app.View, 1060, 760)
	chat := current(app)
	chat.Agent = agent.LaunchSpec{ID: agent.OpenCodeID, Name: "OpenCode"}
	chat.Session = &session.Session{}
	chat.Info.SessionID = "ses_parent"
	chat.Info.ConfigOptions = []acp.ConfigOption{
		{ID: "model", Name: "Model", Category: "model", CurrentValue: "opencode/deepseek-v4.1-flash-free"},
		{ID: "effort", Name: "Effort", Category: "thought_level", CurrentValue: "high"},
	}
	app.addMessage(chat, &Message{ID: app.nextID(), Role: RoleUser, Text: "帮我派个子代理", Done: true})

	title := "发送你好"
	app.applyUpdate(chat, session.Event{
		Session:   chat.Session,
		SessionID: "ses_parent",
		Kind:      session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID:  "ses_live",
			Title:      &title,
			State:      "running",
			StateKnown: true,
			Live:       true,
		},
	})
	sub := chat.subagent("ses_live")
	if sub == nil || !sub.Listed || sub.Card != nil {
		t.Fatalf("live subagent = %+v", sub)
	}
	if sub.Model != "opencode/deepseek-v4.1-flash-free" || sub.Thinking != "high" || sub.ParentTurn != 1 {
		t.Fatalf("live subagent metadata = %+v", sub)
	}
	if !chat.AgentsOpen {
		t.Fatal("Agents tray did not open for the live child")
	}
	if started := chat.agentStarts[sub.ID]; started.IsZero() {
		t.Fatalf("live child has no start stamp: %+v", chat.agentStarts)
	}

	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdateToolCall,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_spawn",
			Name:       "subagent",
			Title:      "subagent",
			Status:     "pending",
			RawInput:   json.RawMessage(`{"agent":"general","description":"发送你好","prompt":"只回复你好"}`),
		},
	})
	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdateToolCallDone,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_spawn",
			Status:     "completed",
			RawOutput:  json.RawMessage(`{"metadata":{"sessionID":"ses_live"}}`),
		},
	})
	if len(chat.Subagents) != 1 {
		t.Fatalf("tool call created a duplicate subagent: %+v", chat.Subagents)
	}
	if sub.Task != "只回复你好" || sub.Description != "发送你好" {
		t.Errorf("live subagent task/description = %q / %q", sub.Task, sub.Description)
	}
	cards := 0
	var spawnCard *Message
	for _, message := range chat.Messages {
		if message == nil {
			continue
		}
		if message.Role == RoleSubagent {
			cards++
		}
		if message.Role == RoleTool && message.ToolCallID == "call_spawn" {
			spawnCard = message
		}
	}
	if cards != 0 {
		t.Errorf("subagent cards = %d, want none in the conversation", cards)
	}
	if spawnCard == nil || spawnCard.ToolKind != "other" {
		t.Errorf("spawn tool card = %+v, want ordinary tool card", spawnCard)
	}

	app.applyUpdate(chat, session.Event{
		Session:   chat.Session,
		SessionID: "ses_live",
		Kind:      session.UpdateMessageChunk,
		Text:      "子代理完成",
		ChildSession: &session.ChildSession{
			ID: "ses_live", ParentID: "ses_parent", Live: true,
		},
	})
	time.Sleep(2 * time.Millisecond)
	app.applyUpdate(chat, session.Event{
		Session:   chat.Session,
		SessionID: "ses_parent",
		Kind:      session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID:  "ses_live",
			State:      "completed",
			StateKnown: true,
			Live:       true,
		},
	})
	tt.Frame()

	entries := chat.listedSubagentEntries()
	if len(entries) != 1 {
		t.Fatalf("listed entries = %+v", entries)
	}
	entry := entries[0]
	if entry.Agent == nil || entry.Agent.ID != "ses_live" || entry.Agent.Task != "只回复你好" ||
		entry.Agent.Result != "子代理完成" || planAgentState(entry) != "completed" ||
		entry.Agent.Model != "opencode/deepseek-v4.1-flash-free" || entry.Agent.Thinking != "high" ||
		entry.Agent.ParentTurn != 1 {
		t.Fatalf("listed entry = %+v agent=%+v", entry, entry.Agent)
	}
	if entry.Agent.DurationMS <= 0 {
		t.Errorf("live child duration = %d, want positive", entry.Agent.DurationMS)
	}
	if _, ok := chat.agentStarts[sub.ID]; ok {
		t.Errorf("finished child kept its clock: %+v", chat.agentStarts)
	}
	for _, want := range []string{
		"发送你好",
		"[1] 发送你好",
		"Completed",
		"opencode/deepseek-v4.1-flash-free·high",
	} {
		if !tt.HasText(want) {
			t.Errorf("tray row missing %q after completion; texts: %q", want, tt.Texts())
		}
	}
}

func TestMergeArchivedSessionsSkipsOpenCodeChildren(t *testing.T) {
	workspace := t.TempDir()
	app := New(Options{Version: "test", Workspace: workspace, Agents: []agent.LaunchSpec{}})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	// Simulate a child row imported by an older build before the marker was
	// recognized.
	app.Archived = append(app.Archived, archive.Session{
		AgentID: agent.OpenCodeID, SessionID: "ses_child", Cwd: workspace,
		Title: "Child", UpdatedAt: "2026-12-15T07:01:00Z", Show: true,
	})
	app.syncArchiveRows()
	app.mergeArchivedSessions(agent.OpenCodeID, []acp.SessionSummary{
		{SessionID: "ses_parent", Cwd: workspace, Title: "Parent", UpdatedAt: "2026-12-15T07:00:00Z"},
		{
			SessionID: "ses_child", Cwd: workspace, Title: "Child", UpdatedAt: "2026-12-15T07:01:00Z",
			Meta: json.RawMessage(`{"opencode/child-session":{"id":"ses_child","parentID":"ses_parent","title":"Child"}}`),
		},
	})
	if app.archiveIndex(agent.OpenCodeID, "ses_parent") < 0 {
		t.Fatalf("top-level session missing: %+v", app.Archived)
	}
	if app.archiveIndex(agent.OpenCodeID, "ses_child") >= 0 {
		t.Fatalf("OpenCode child was imported into the sidebar: %+v", app.Archived)
	}
	if len(app.savedSessionsFor(workspace)) != 1 {
		t.Fatalf("stale OpenCode child still listed: %+v", app.SavedSessions)
	}
}

func TestOpenCodeRestoredSubagentStillCompletesWhenHydrationFails(t *testing.T) {
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		Agents:    []agent.LaunchSpec{},
		LoadSubagentTranscript: func(context.Context, *session.Session, string, string) (session.Info, []session.Event, error) {
			return session.Info{}, nil, context.DeadlineExceeded
		},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt := mui.NewTester(app.View, 1060, 760)
	chat := current(app)
	chat.Agent = agent.LaunchSpec{ID: agent.OpenCodeID}
	chat.Session = &session.Session{}
	chat.Info.SessionID = "ses_parent"
	chat.replaying = true
	app.applyUpdate(chat, session.Event{
		Session: chat.Session,
		Kind:    session.UpdateToolCall,
		ToolCall: &session.ToolCall{
			ToolCallID: "call_spawn", Name: "subagent", Title: "subagent", Status: "completed",
			RawInput:  json.RawMessage(`{"agent":"general","description":"probe","prompt":"do it"}`),
			RawOutput: json.RawMessage(`{"metadata":{"sessionID":"ses_child"}}`),
		},
	})
	sub := chat.subagent("ses_child")
	if sub == nil {
		t.Fatal("subagent missing")
	}
	waitFor(t, app, tt, func() bool { return sub.Hydrated })
	tt.Frame()
	if planAgentState(chat.listedSubagentEntries()[0]) != "completed" {
		t.Errorf("failed hydration left the row running: %+v", chat.listedSubagentEntries()[0])
	}
}

func TestOpenCodeSubagentUsageReachesRowArchiveAndUpdatesOnFollowup(t *testing.T) {
	workspace := t.TempDir()
	dataDir := t.TempDir()
	seedSessionArchive(t, dataDir, archive.Session{
		AgentID: agent.OpenCodeID, SessionID: "ses_parent", Cwd: workspace,
		Title: "Parent", UpdatedAt: "2026-12-16T00:00:00Z", Show: true,
	})
	var calls atomic.Int32
	app := New(Options{
		Version:   "test",
		Workspace: workspace,
		DataDir:   dataDir,
		Agents:    []agent.LaunchSpec{},
		LoadSubagentUsage: func(ctx context.Context, s *session.Session, sessionID, cwd string) (session.OpenCodeChildUsage, error) {
			if sessionID != "ses_live" || cwd != workspace {
				t.Errorf("usage loader got child=%q cwd=%q", sessionID, cwd)
			}
			if calls.Add(1) == 1 {
				return session.OpenCodeChildUsage{
					Model: "opencode-go/deepseek-v4.1-flash", Thinking: "max",
					Tokens: 5043, InputTokens: 3597, OutputTokens: 38,
					ThoughtTokens: 35, CacheReadTokens: 1408,
				}, nil
			}
			return session.OpenCodeChildUsage{
				Model: "opencode-go/deepseek-v4.1-flash", Thinking: "max",
				Tokens: 8000, InputTokens: 5000, OutputTokens: 56,
				ThoughtTokens: 50, CacheReadTokens: 2944,
			}, nil
		},
	})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt := mui.NewTester(app.View, 1060, 760)
	chat := current(app)
	chat.Agent = agent.LaunchSpec{ID: agent.OpenCodeID, Name: "OpenCode"}
	chat.Session = &session.Session{}
	chat.Info.SessionID = "ses_parent"
	app.addMessage(chat, &Message{ID: app.nextID(), Role: RoleUser, Text: "派个子代理", Done: true})

	title := "审计"
	app.applyUpdate(chat, session.Event{
		Session: chat.Session, SessionID: "ses_parent", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID: "ses_live", Title: &title, State: "running", StateKnown: true, Live: true,
		},
	})
	sub := chat.subagent("ses_live")
	if sub == nil {
		t.Fatal("live subagent missing")
	}
	if calls.Load() != 0 {
		t.Fatalf("usage was fetched while the child was still running")
	}

	app.applyUpdate(chat, session.Event{
		Session: chat.Session, SessionID: "ses_parent", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID: "ses_live", State: "completed", StateKnown: true, Live: true,
		},
	})
	waitFor(t, app, tt, func() bool { return sub.Tokens == 5043 && !sub.usageLoading })
	if calls.Load() != 1 {
		t.Fatalf("usage calls = %d, want 1", calls.Load())
	}
	if sub.Model != "opencode-go/deepseek-v4.1-flash" || sub.Thinking != "max" ||
		sub.InputTokens != 3597 || sub.OutputTokens != 38 || sub.ThoughtTokens != 35 ||
		sub.CacheReadTokens != 1408 {
		t.Fatalf("subagent usage = %+v", sub)
	}
	entries := chat.listedSubagentEntries()
	if len(entries) != 1 || entries[0].Agent == nil || entries[0].Agent.Tokens != 5043 ||
		entries[0].Agent.ThoughtTokens != 35 {
		t.Fatalf("listed entries = %+v", entries)
	}
	if tip := planAgentTokenTooltip(entries[0].Agent); tip != "3.6k in · 1.4k cache read · 38 out" {
		t.Errorf("tooltip = %q", tip)
	}
	if !tt.HasText("5k tok") || !tt.HasText("opencode-go/deepseek-v4.1-flash·max") {
		t.Errorf("tray row missing usage/model; texts: %q", tt.Texts())
	}
	record := app.Archived[app.archiveIndex(agent.OpenCodeID, "ses_parent")]
	if len(record.Subagents) != 1 {
		t.Fatalf("archived subagents = %+v", record.Subagents)
	}
	archived := record.Subagents[0]
	if archived.ID != "ses_live" || archived.Model != "opencode-go/deepseek-v4.1-flash" ||
		archived.Status != "completed" || archived.ParentTurn != 1 ||
		archived.Tokens == nil || archived.Tokens.Total != 5043 ||
		archived.Tokens.Input != 3597 || archived.Tokens.Output != 38 ||
		archived.Tokens.Thought != 35 || archived.Tokens.CachedRead != 1408 {
		t.Fatalf("archived subagent = %+v tokens=%+v", archived, archived.Tokens)
	}

	// A follow-up to the same OpenCode child runs and finishes again: the row
	// and archived entry update to the child session's new cumulative totals
	// instead of creating a second entry.
	app.applyUpdate(chat, session.Event{
		Session: chat.Session, SessionID: "ses_parent", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID: "ses_live", State: "running", StateKnown: true, Live: true,
		},
	})
	app.applyUpdate(chat, session.Event{
		Session: chat.Session, SessionID: "ses_parent", Kind: session.UpdateSubagent,
		Subagent: &session.SubagentUpdate{
			SessionID: "ses_live", State: "completed", StateKnown: true, Live: true,
		},
	})
	waitFor(t, app, tt, func() bool {
		return sub.Tokens == 8000 && !sub.usageLoading && calls.Load() == 2
	})
	record = app.Archived[app.archiveIndex(agent.OpenCodeID, "ses_parent")]
	if len(record.Subagents) != 1 || record.Subagents[0].Tokens == nil ||
		record.Subagents[0].Tokens.Total != 8000 || record.Subagents[0].Tokens.Thought != 50 {
		t.Fatalf("updated archived subagents = %+v", record.Subagents)
	}
}
