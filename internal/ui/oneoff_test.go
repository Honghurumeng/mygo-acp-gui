package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/modelconfig"
	"github.com/reed/acp-gui/internal/oneshot"
	"github.com/reed/acp-gui/internal/settings"
)

func assistantWithThought(app *App) *Message {
	for _, message := range current(app).Messages {
		if message.Role == RoleAssistant && message.Thought != "" {
			return message
		}
	}
	return nil
}

func TestThinkingSummaryRunsOneOffOnceAndDoesNotPersist(t *testing.T) {
	app, tt := newFakeApp(t)
	app.OneOff = settings.OneOff{Model: "command/deepseek-v4.1-flash", Thinking: "high"}
	var request oneshot.Request
	app.oneOffRun = func(ctx context.Context, req oneshot.Request) (oneshot.Result, error) {
		request = req
		return oneshot.Result{
			Text:       "我已经确认了 hello 的意图，准备直接回复。",
			Provider:   "command",
			Model:      "deepseek/deepseek-v4.1-flash",
			DurationMs: 1200,
			Tokens:     oneshot.Tokens{Total: 450, Input: 447, Output: 3, Thought: 1},
		}, nil
	}
	connect(t, app, tt)
	current(app).Input = "/thought hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return !current(app).Streaming && lastAssistantHas(app, "收到") })

	if err := tt.Click("1 thought"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Thinking"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("Summarize this thought"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return tt.HasText("我已经确认了 hello 的意图，准备直接回复。") })

	message := assistantWithThought(app)
	if message == nil || message.Summary != "我已经确认了 hello 的意图，准备直接回复。" {
		t.Fatalf("summary not stored on the thinking row: %+v", message)
	}
	if message.SummaryBusy || message.SummaryErr != "" {
		t.Fatalf("summary state = busy %v, err %q", message.SummaryBusy, message.SummaryErr)
	}
	if request.Model != "command/deepseek-v4.1-flash" || request.Thinking != "high" {
		t.Fatalf("one-off used %q/%q", request.Model, request.Thinking)
	}
	if request.Job != oneshot.JobThoughtSummary {
		t.Fatalf("one-off job = %q, want %q", request.Job, oneshot.JobThoughtSummary)
	}
	if !strings.Contains(request.Prompt, "Let me think about that") ||
		!strings.Contains(request.Prompt, "一句简体中文") ||
		!strings.Contains(request.Prompt, "第一人称") {
		t.Fatalf("prompt = %q", request.Prompt)
	}

	// The summary is window state only: neither the session archive nor the
	// settings file may mention it.
	dataDir := app.DataDir
	app.Shutdown()
	app.Flush()
	for _, name := range []string{archiveFileName, "settings.json"} {
		data, err := os.ReadFile(filepath.Join(dataDir, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatal(err)
		}
		if strings.Contains(string(data), "准备回复") {
			t.Fatalf("%s persisted the one-off summary: %s", name, data)
		}
	}
}

func TestOneOffSettingsPicksProviderModelAndThinking(t *testing.T) {
	dataDir := t.TempDir()
	app := New(Options{
		Version:   "test",
		Workspace: t.TempDir(),
		DataDir:   dataDir,
		Agents: []agent.LaunchSpec{
			{ID: agent.PiID, Name: "pi", Version: "1.0"},
		},
	})
	app.AgentConfigs[agent.PiID] = []acp.ConfigOption{
		{
			ID: "model", Name: "Model", Type: "select",
			CurrentValue: "command/deepseek-v4.1-flash",
			Options: []acp.ConfigOptionValue{
				{Value: "command/deepseek-v4.1-flash", Name: "DeepSeek"},
				{Value: "openai/gpt-5", Name: "GPT-5"},
			},
		},
		{
			ID: "thought_level", Name: "Thinking", Type: "select",
			CurrentValue: "high",
			Options: []acp.ConfigOptionValue{
				{Value: "low", Name: "low"},
				{Value: "high", Name: "high"},
			},
		},
	}
	app.AgentModelConfigs[agent.PiID] = map[string]modelconfig.Model{
		"openai/gpt-5": {
			ConfigOptions: []acp.ConfigOption{
				{
					ID: "model", Name: "Model", Type: "select",
					CurrentValue: "openai/gpt-5",
					Options: []acp.ConfigOptionValue{
						{Value: "command/deepseek-v4.1-flash", Name: "DeepSeek"},
						{Value: "openai/gpt-5", Name: "GPT-5"},
					},
				},
				{
					ID: "thought_level", Name: "Thinking", Type: "select",
					CurrentValue: "medium",
					Options: []acp.ConfigOptionValue{
						{Value: "low", Name: "low"},
						{Value: "medium", Name: "medium"},
					},
				},
			},
		},
	}
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("One-off tasks"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Using pi's default model") {
		t.Fatalf("default model hint missing; texts: %q", tt.Texts())
	}

	if err := tt.Click("openai"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("GPT-5"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.OneOff.Model != "openai/gpt-5" {
		t.Fatalf("model = %q", app.OneOff.Model)
	}
	// The per-model cache's own thinking default comes with the new model.
	if app.OneOff.Thinking != "medium" {
		t.Fatalf("thinking = %q, want the cached default medium", app.OneOff.Thinking)
	}
	if !tt.HasText("medium") {
		t.Fatalf("thinking levels not shown; texts: %q", tt.Texts())
	}
	if err := tt.Click("low"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.OneOff.Thinking != "low" {
		t.Fatalf("thinking after click = %q", app.OneOff.Thinking)
	}
	file := loadPersistedSettings(t, dataDir)
	if file.OneOff.Model != "openai/gpt-5" || file.OneOff.Thinking != "low" {
		t.Fatalf("persisted oneOff = %+v", file.OneOff)
	}

	if err := tt.Click("Use pi's default"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.OneOff.Model != "" || app.OneOff.Thinking != "" {
		t.Fatalf("reset left %+v", app.OneOff)
	}
	file = loadPersistedSettings(t, dataDir)
	if file.OneOff.Model != "" || file.OneOff.Thinking != "" {
		t.Fatalf("reset was not persisted: %+v", file.OneOff)
	}
}

func TestThoughtSummaryPromptAndClip(t *testing.T) {
	short := "先看设置页，再复用模型选择器。"
	prompt := thoughtSummaryPrompt(short)
	if !strings.Contains(prompt, "<thought>\n"+short+"\n</thought>") {
		t.Fatalf("prompt = %q", prompt)
	}
	if !strings.Contains(prompt, "一句简体中文") || !strings.Contains(prompt, "第一人称") {
		t.Fatalf("prompt does not ask for one first-person Chinese sentence: %q", prompt)
	}
	if !strings.Contains(oneOffSummarySystem, "第一人称") {
		t.Fatalf("system prompt does not ask for first person: %q", oneOffSummarySystem)
	}

	long := strings.Repeat("开头", oneOffSummaryHead/2) + strings.Repeat("中间", 5000) +
		strings.Repeat("结尾", oneOffSummaryTail/2)
	clipped := clipThought(long)
	if len([]rune(clipped)) >= len([]rune(long)) {
		t.Fatalf("clip did not shorten: %d >= %d", len([]rune(clipped)), len([]rune(long)))
	}
	if !strings.HasPrefix(clipped, "开头") || !strings.HasSuffix(clipped, "结尾") ||
		!strings.Contains(clipped, "中间省略") {
		t.Fatalf("clip kept the wrong parts: %.20q ... %.20q", clipped, clipped)
	}

	if got := oneLineSummary("  第一行\n\n第二行\t 空格  "); got != "第一行 第二行 空格" {
		t.Fatalf("oneLineSummary = %q", got)
	}
}

// summaryRunner installs a one-off runner that answers with result, and
// returns a pointer to the request it saw.
func summaryRunner(app *App, result oneshot.Result) *oneshot.Request {
	seen := &oneshot.Request{}
	app.oneOffRun = func(ctx context.Context, req oneshot.Request) (oneshot.Result, error) {
		*seen = req
		return result, nil
	}
	return seen
}

// runThoughtSummary drives the UI up to a finished summary of the first
// thinking block and returns the assistant row that owns it.
func runThoughtSummary(t *testing.T, app *App, tt *mui.Tester) *Message {
	t.Helper()
	connect(t, app, tt)
	current(app).Input = "/thought hello"
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, tt, func() bool { return !current(app).Streaming && lastAssistantHas(app, "收到") })
	if err := tt.Click("1 thought"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Thinking"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(250 * time.Millisecond)
	if err := tt.Click("Summarize this thought"); err != nil {
		t.Fatal(err)
	}
	return assistantWithThought(app)
}

// A one-off call runs outside every session, so its usage is booked at the
// archive's top level under the model it actually used, and it never touches a
// session's user turns.
func TestThoughtSummaryRecordsOneOffUsage(t *testing.T) {
	app, tt := newFakeApp(t)
	app.OneOff = settings.OneOff{Model: "command/deepseek-v4.1-flash", Thinking: "high"}
	summaryRunner(app, oneshot.Result{
		Text:       "我已经确认了 hello 的意图，准备直接回复。",
		Provider:   "command",
		Model:      "deepseek/deepseek-v4.1-flash",
		DurationMs: 1500,
		Tokens:     oneshot.Tokens{Total: 450, Input: 447, Output: 3, Thought: 1, CachedRead: 0},
	})
	message := runThoughtSummary(t, app, tt)
	waitFor(t, app, tt, func() bool { return message != nil && message.Summary != "" })

	if len(app.ArchivedOneOffs) != 1 {
		t.Fatalf("oneOffs = %+v, want exactly one recorded run", app.ArchivedOneOffs)
	}
	off := app.ArchivedOneOffs[0]
	if off.Kind != oneshot.JobThoughtSummary {
		t.Errorf("kind = %q, want %q", off.Kind, oneshot.JobThoughtSummary)
	}
	if off.AgentID != "pi" {
		t.Errorf("agentId = %q, want pi", off.AgentID)
	}
	if off.Model != "command/deepseek/deepseek-v4.1-flash" {
		t.Errorf("model = %q, want provider/model", off.Model)
	}
	if off.DurationMs != 1500 {
		t.Errorf("durationMs = %d, want 1500", off.DurationMs)
	}
	if off.Tokens == nil || off.Tokens.Total != 450 || off.Tokens.Input != 447 ||
		off.Tokens.Output != 3 || off.Tokens.Thought != 1 {
		t.Errorf("tokens = %+v, want pi's counters", off.Tokens)
	}
	if !strings.HasPrefix(off.ID, "oneoff-") || len(off.ID) <= len("oneoff-") {
		t.Errorf("id = %q, want an oneoff- prefixed run id", off.ID)
	}
	if at, err := time.Parse(time.RFC3339Nano, off.StartedAt); err != nil || at.IsZero() {
		t.Errorf("startedAt %q is not a timestamp: %v", off.StartedAt, err)
	}

	// The ledger must not leak into the session rows: a summary is not a turn.
	for _, record := range app.Archived {
		for _, turn := range record.UserTurns {
			if turn.Tokens != nil && turn.Tokens.Total == 450 {
				t.Errorf("the one-off leaked into user turns: %+v", turn)
			}
		}
		if len(record.Subagents) != 0 {
			t.Errorf("the one-off was booked as a subagent: %+v", record.Subagents)
		}
	}

	// It survives a restart through the top-level oneOffs list.
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.OneOffs) != 1 {
		t.Fatalf("persisted oneOffs = %+v, want one row", loaded.OneOffs)
	}
	if got := loaded.OneOffs[0]; got.Kind != oneshot.JobThoughtSummary ||
		got.Model != "command/deepseek/deepseek-v4.1-flash" || got.Tokens == nil || got.Tokens.Input != 447 {
		t.Errorf("persisted one-off = %+v", got)
	}
	for _, record := range loaded.Sessions {
		if len(record.UserTurns) > 0 && record.UserTurns[len(record.UserTurns)-1].Tokens != nil &&
			record.UserTurns[len(record.UserTurns)-1].Tokens.Total == 450 {
			t.Errorf("the one-off was persisted as a user turn: %+v", record.UserTurns)
		}
	}
}

// A failed or still-running call books nothing: the panel only counts a run
// that produced a real answer.
func TestThoughtSummarySkipsFailedOneOff(t *testing.T) {
	app, tt := newFakeApp(t)
	app.oneOffRun = func(ctx context.Context, req oneshot.Request) (oneshot.Result, error) {
		return oneshot.Result{Tokens: oneshot.Tokens{Total: 450, Input: 447, Output: 3}}, errors.New("pi timed out after 1m0s")
	}
	message := runThoughtSummary(t, app, tt)
	waitFor(t, app, tt, func() bool { return message != nil && message.SummaryErr != "" })

	if len(app.ArchivedOneOffs) != 0 {
		t.Fatalf("a failed call was booked: %+v", app.ArchivedOneOffs)
	}
	if loaded, err := archive.Open(app.archive.Path()).Load(); err != nil || len(loaded.OneOffs) != 0 {
		t.Errorf("persisted oneOffs = %+v, err %v", loaded.OneOffs, err)
	}
}
