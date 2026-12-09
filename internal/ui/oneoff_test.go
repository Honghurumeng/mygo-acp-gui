package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/archive"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/oneshot"
	"github.com/reed/acp-gui/internal/settings"
)

func testOneOffConfig() settings.OneOff {
	return settings.OneOff{Protocol: oneshot.ProtocolOpenAI, BaseURL: "https://api.example.com/v1",
		APIKey: "one-off-key", Model: "deepseek/deepseek-v4.1-flash"}
}

// No installed agent, Node runtime or login is needed for the API settings.
func newOneOffSettingsApp(t *testing.T) (*App, *mui.Tester) {
	t.Helper()
	app := New(Options{Version: "test", DataDir: t.TempDir(), Workspace: t.TempDir(),
		Agents: []agent.LaunchSpec{{ID: "not-pi", Name: "Unavailable agent"}}})
	tt := mui.NewTester(app.View, 1060, 760)
	t.Cleanup(func() { app.Shutdown(); app.Flush() })
	return app, tt
}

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
	app.OneOff = testOneOffConfig()
	app.OneOffDraft = settings.OneOff{Model: "unsaved-model"}
	app.Env.PiPath = ""
	var request oneshot.Request
	var calls atomic.Int32
	release := make(chan struct{})
	var released sync.Once
	unblock := func() { released.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	const summary = "我已经确认了 hello 的意图，准备直接回复。"
	app.oneOffRun = func(ctx context.Context, req oneshot.Request) (oneshot.Result, error) {
		calls.Add(1)
		request = req
		select {
		case <-release:
		case <-ctx.Done():
			return oneshot.Result{}, ctx.Err()
		}
		return oneshot.Result{Text: "  " + summary + "\n", Provider: "openai",
			Model: "deepseek/deepseek-v4.1-flash", DurationMs: 1200,
			Tokens: oneshot.Tokens{Total: 450, Input: 447, Output: 3, Thought: 1}}, nil
	}
	message := runThoughtSummary(t, app, tt)
	if message == nil || !message.SummaryBusy {
		t.Fatal("summary did not become busy")
	}
	app.startThoughtSummary(message) // A second click during a run is ignored.
	unblock()
	waitFor(t, app, tt, func() bool { return tt.HasText(summary) })
	if calls.Load() != 1 || message.Summary != summary || message.SummaryBusy || message.SummaryErr != "" {
		t.Fatalf("summary state: calls=%d, message=%+v", calls.Load(), message)
	}
	if request.Config != app.OneOff || request.SystemPrompt != oneOffSummarySystem || request.Timeout != oneOffSummaryTimeout {
		t.Fatalf("one-off did not use the saved API settings and summary prompt: %+v", request)
	}
	if request.Job != oneshot.JobThoughtSummary || !strings.Contains(request.Prompt, "Let me think about that") ||
		!strings.Contains(request.Prompt, "一句简体中文") || !strings.Contains(request.Prompt, "第一人称") {
		t.Fatalf("one-off request = %+v", request)
	}
	dataDir := app.DataDir
	app.Shutdown()
	app.Flush()
	for _, name := range []string{archiveFileName, "settings.json"} {
		data, err := os.ReadFile(filepath.Join(dataDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), summary) || strings.Contains(string(data), "unsaved-model") {
			t.Fatalf("%s persisted a summary or unsaved draft", name)
		}
		if name == archiveFileName && strings.Contains(string(data), app.OneOff.APIKey) {
			t.Fatal("API key leaked into the usage archive")
		}
	}
}

func oneOffSetField(t *testing.T, tt *mui.Tester, label, value string) {
	t.Helper()
	field, ok := tt.AccessByRole(mui.RoleTextField, label)
	for step := 0; ok && (field.Offscreen || field.Bounds.H < 16) && step < 30; step++ {
		tt.Scroll(650, 400, 0, 40)
		tt.Frame()
		field, ok = tt.AccessByRole(mui.RoleTextField, label)
	}
	if !ok || field.Offscreen || field.Bounds.H < 16 {
		t.Fatalf("field %q is not reachable: %+v; texts: %q", label, field, tt.Texts())
	}
	tt.ClickAt(field.Bounds.X+6, field.Bounds.Y+field.Bounds.H/2)
	tt.Key(mui.Cmd, mui.KeyA)
	if value == "" {
		tt.Key(0, mui.KeyBackspace)
	} else {
		tt.Type(value)
	}
	tt.Frame()
}

func TestOneOffSettingsConfigureNativeAPI(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		for _, protocol := range oneshot.ProtocolOptions() {
			t.Run(language+"/"+string(protocol), func(t *testing.T) {
				app, tt := newOneOffSettingsApp(t)
				app.Language = language
				app.applyLanguage()
				tt.Frame()
				if err := tt.Click(T("Settings")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if err := tt.Click(T("One-off tasks")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				for _, label := range []string{"Request format", "Base URL", "API key", "Model", "Fetch models", "API test", "Test API", "Save one-off settings", "Clear configuration"} {
					if !tt.HasText(T(label)) {
						t.Errorf("settings missing %q; texts: %q", T(label), tt.Texts())
					}
				}
				for _, old := range []string{"Use pi's default", "Using pi's default model", "pi is not available. Install pi, then reopen Settings."} {
					if tt.HasText(T(old)) {
						t.Fatalf("settings still depend on pi: %q", T(old))
					}
				}
				if err := tt.Click(oneOffProtocolLabel(protocol)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				for _, option := range oneshot.ProtocolOptions() {
					info, ok := tt.AccessByRole(mui.RoleRadio, oneOffProtocolLabel(option))
					if !ok || info.Checked != (option == protocol) {
						t.Fatalf("format %q selection = %+v", option, info)
					}
				}
				oneOffSetField(t, tt, T("Base URL"), "  https://api.example.com/native///?channel=work/  ")
				oneOffSetField(t, tt, T("API key"), "  secret-api-key  ")
				oneOffSetField(t, tt, T("Model"), "  vendor/custom-model  ")
				if app.OneOff != (settings.OneOff{}) {
					t.Fatal("editing a draft changed the saved config")
				}
				if tt.HasText("secret-api-key") || tt.HasText("  secret-api-key  ") {
					t.Fatal("API key is not masked")
				}
				tt.Scroll(650, 400, 0, 10000)
				tt.Frame()
				if err := tt.Click(T("Save one-off settings")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				want := settings.OneOff{Protocol: protocol, BaseURL: "https://api.example.com/native?channel=work/",
					APIKey: "secret-api-key", Model: "vendor/custom-model"}
				// Empty is the persisted default OpenAI selection unless changed.
				if protocol == oneshot.ProtocolOpenAI {
					want.Protocol = ""
				}
				if app.OneOff != want || app.OneOffDraft != want || strings.HasPrefix(app.OneOffNotice, "⚠") {
					t.Fatalf("saved config = %+v, notice = %q", app.OneOff, app.OneOffNotice)
				}
				if file := loadPersistedSettings(t, app.DataDir); file.OneOff != want {
					t.Fatalf("persisted config = %+v", file.OneOff)
				}
				if app.agyBridge.server != nil || len(app.AgentConfigs[agent.PiID]) != 0 || app.Env.PiPath != "" {
					t.Fatal("saving started an agent probe or conversion bridge")
				}
				// Unsaved edits are discarded when Settings is reopened.
				app.OneOffDraft.Model = "unsaved-edit"
				app.SettingsOpen = false
				app.openSettings()
				tt.Frame()
				if app.OneOffDraft != want {
					t.Fatal("reopening did not restore the saved config")
				}
				tt.Scroll(650, 400, 0, 10000)
				tt.Frame()
				if err := tt.Click(T("Clear configuration")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if app.OneOff != (settings.OneOff{}) || app.OneOffDraft != (settings.OneOff{}) ||
					loadPersistedSettings(t, app.DataDir).OneOff != (settings.OneOff{}) {
					t.Fatal("clear did not remove the API configuration")
				}
				data, err := os.ReadFile(filepath.Join(app.DataDir, "settings.json"))
				if err != nil || strings.Contains(string(data), "secret-api-key") {
					t.Fatalf("cleared key survived saving: %v", err)
				}
			})
		}
	}
}

func TestOneOffSettingsRejectInvalidDraft(t *testing.T) {
	app, _ := newOneOffSettingsApp(t)
	app.OneOff = testOneOffConfig()
	if err := app.persistSettings(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*settings.OneOff){
		func(c *settings.OneOff) { c.BaseURL = "" },
		func(c *settings.OneOff) { c.Model = "" },
		func(c *settings.OneOff) { c.BaseURL = "file:///tmp/request" },
		func(c *settings.OneOff) { c.APIKey = "bad-key\n" },
		func(c *settings.OneOff) { c.Model = "../other-model" },
		func(c *settings.OneOff) { c.Protocol = "unknown" },
	} {
		app.OneOffDraft = testOneOffConfig()
		change(&app.OneOffDraft)
		app.saveOneOffSettings()
		if !strings.HasPrefix(app.OneOffNotice, "⚠") || app.OneOff != testOneOffConfig() ||
			loadPersistedSettings(t, app.DataDir).OneOff != testOneOffConfig() {
			t.Fatalf("invalid draft was saved: %+v, notice %q", app.OneOffDraft, app.OneOffNotice)
		}
	}
}

func TestOneOffSettingsReportPersistenceFailure(t *testing.T) {
	app, _ := newOneOffSettingsApp(t)
	parent := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(parent, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.settings = settings.Open(filepath.Join(parent, "settings.json"))
	app.OneOffDraft = testOneOffConfig()
	app.saveOneOffSettings()
	if !strings.HasPrefix(app.OneOffNotice, "⚠") || !strings.Contains(app.OneOffNotice, "Could not save") ||
		strings.Contains(app.OneOffNotice, app.OneOff.APIKey) {
		t.Fatalf("persistence failure notice = %q", app.OneOffNotice)
	}
	app.settings = nil
}

func TestThoughtSummaryUnconfiguredThenRetry(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			app, _ := newOneOffSettingsApp(t)
			i18n.Set(language)
			message := &Message{Role: RoleTool, ToolKind: "think", Detail: "先检查实现，再补测试。", Done: true}
			var calls atomic.Int32
			app.oneOffRun = func(_ context.Context, req oneshot.Request) (oneshot.Result, error) {
				calls.Add(1)
				if req.Config != testOneOffConfig() || !strings.Contains(req.Prompt, message.Detail) {
					return oneshot.Result{}, errors.New("wrong retry request")
				}
				return oneshot.Result{Text: "我会先检查实现，再补测试。"}, nil
			}
			app.startThoughtSummary(message)
			if message.SummaryBusy || calls.Load() != 0 || message.SummaryErr != T("Configure an API URL and model in Settings → One-off tasks first.") {
				t.Fatalf("unconfigured task = %+v, calls=%d", message, calls.Load())
			}
			tt := mui.NewTester(func(c *mui.Context) { app.thinkingSummary(c, message) }, 700, 120)
			if !tt.HasText(message.SummaryErr) || !tt.HasText(T("Retry")) {
				t.Fatal("localized configuration hint or retry action is missing")
			}
			app.OneOffDraft = testOneOffConfig()
			app.saveOneOffSettings()
			if err := tt.Click(T("Retry")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, app, tt, func() bool { return message.Summary != "" })
			if calls.Load() != 1 || message.SummaryBusy || message.SummaryErr != "" {
				t.Fatalf("retry state = %+v, calls=%d", message, calls.Load())
			}
		})
	}
}

func TestThoughtSummaryPromptAndClip(t *testing.T) {
	short := "先看设置页，再直接请求 API。"
	prompt := thoughtSummaryPrompt(short)
	if !strings.Contains(prompt, "<thought>\n"+short+"\n</thought>") ||
		!strings.Contains(prompt, "一句简体中文") || !strings.Contains(prompt, "第一人称") ||
		!strings.Contains(oneOffSummarySystem, "第一人称") {
		t.Fatalf("summary prompt = %q", prompt)
	}
	long := strings.Repeat("开头", oneOffSummaryHead/2) + strings.Repeat("中间", 5000) +
		strings.Repeat("结尾", oneOffSummaryTail/2)
	clipped := clipThought(long)
	if len([]rune(clipped)) >= len([]rune(long)) || !strings.HasPrefix(clipped, "开头") ||
		!strings.HasSuffix(clipped, "结尾") || !strings.Contains(clipped, "中间省略") {
		t.Fatal("oversized thought did not keep its head and tail")
	}
	if got := oneLineSummary("  第一行\n\n第二行\t 空格  "); got != "第一行 第二行 空格" {
		t.Fatalf("oneLineSummary = %q", got)
	}
}

func summaryRunner(app *App, result oneshot.Result) *oneshot.Request {
	seen := &oneshot.Request{}
	app.oneOffRun = func(_ context.Context, req oneshot.Request) (oneshot.Result, error) {
		*seen = req
		return result, nil
	}
	return seen
}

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

func TestThoughtSummaryRecordsOneOffUsage(t *testing.T) {
	app, tt := newFakeApp(t)
	app.OneOff = testOneOffConfig()
	summaryRunner(app, oneshot.Result{Text: "我已经确认了 hello 的意图，准备直接回复。", Provider: "openai",
		Model: "deepseek/deepseek-v4.1-flash", DurationMs: 1500,
		Tokens: oneshot.Tokens{Total: 450, Input: 447, Output: 3, Thought: 1}})
	message := runThoughtSummary(t, app, tt)
	waitFor(t, app, tt, func() bool { return message != nil && message.Summary != "" })
	if len(app.ArchivedOneOffs) != 1 {
		t.Fatalf("oneOffs = %+v, want exactly one run", app.ArchivedOneOffs)
	}
	off := app.ArchivedOneOffs[0]
	if off.Kind != oneshot.JobThoughtSummary || off.AgentID != oneOffUsageAgentID ||
		off.Model != "openai/deepseek/deepseek-v4.1-flash" || off.DurationMs != 1500 ||
		off.Tokens == nil || *off.Tokens != (archive.Tokens{Total: 450, Input: 447, Output: 3, Thought: 1}) {
		t.Fatalf("one-off usage = %+v, tokens = %+v", off, off.Tokens)
	}
	if !strings.HasPrefix(off.ID, "oneoff-") || len(off.ID) <= len("oneoff-") {
		t.Errorf("id = %q, want a per-run oneoff id", off.ID)
	}
	if at, err := time.Parse(time.RFC3339Nano, off.StartedAt); err != nil || at.IsZero() {
		t.Errorf("invalid startedAt %q: %v", off.StartedAt, err)
	}
	loaded, err := archive.Open(app.archive.Path()).Load()
	if err != nil || len(loaded.OneOffs) != 1 || !reflect.DeepEqual(loaded.OneOffs[0], off) {
		t.Fatalf("persisted one-off usage = %+v, err %v", loaded.OneOffs, err)
	}
	for _, record := range loaded.Sessions {
		for _, turn := range record.UserTurns {
			if turn.Tokens != nil && turn.Tokens.Total == 450 {
				t.Errorf("one-off leaked into user turns: %+v", turn)
			}
		}
		if len(record.Subagents) != 0 {
			t.Errorf("one-off was booked as a subagent: %+v", record.Subagents)
		}
	}
	entries := app.usageEntries()
	found := false
	for _, entry := range entries {
		if entry.OneOff {
			found = true
			if entry.AgentID != oneOffUsageAgentID || entry.Tokens.Turns != 0 || entry.Tokens.OneOffRuns != 1 {
				t.Fatalf("one-off usage entry = %+v", entry)
			}
		}
	}
	if !found || usageAgentName(oneOffUsageAgentID) != T("One-off tasks") {
		t.Fatal("direct API usage is not attributed to One-off tasks")
	}
}

func TestThoughtSummarySkipsFailedOneOff(t *testing.T) {
	for _, runErr := range []error{errors.New("one-off openai HTTP 401: invalid key"), context.DeadlineExceeded, nil} {
		t.Run(fmt.Sprint(runErr), func(t *testing.T) {
			app, tt := newOneOffSettingsApp(t)
			app.OneOff = testOneOffConfig()
			app.oneOffRun = func(context.Context, oneshot.Request) (oneshot.Result, error) {
				return oneshot.Result{Tokens: oneshot.Tokens{Total: 450, Input: 447, Output: 3}}, runErr
			}
			message := &Message{Thought: "先检查设置。", Done: true}
			app.startThoughtSummary(message)
			waitFor(t, app, tt, func() bool { return !message.SummaryBusy })
			if message.SummaryErr == "" || message.Summary != "" || len(app.ArchivedOneOffs) != 0 {
				t.Fatalf("failed or empty task was booked: %+v", message)
			}
			if loaded, err := archive.Open(app.archive.Path()).Load(); err != nil || len(loaded.OneOffs) != 0 {
				t.Fatalf("persisted failed usage = %+v, err %v", loaded.OneOffs, err)
			}
		})
	}
}

func TestThoughtSummaryCapturesSettingsAndSurvivesChatClose(t *testing.T) {
	app, tt := newOneOffSettingsApp(t)
	app.OneOff = testOneOffConfig()
	started := make(chan oneshot.Request, 2)
	release := make(chan struct{})
	var released sync.Once
	unblock := func() { released.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	app.oneOffRun = func(ctx context.Context, req oneshot.Request) (oneshot.Result, error) {
		started <- req
		select {
		case <-release:
		case <-ctx.Done():
			return oneshot.Result{}, ctx.Err()
		}
		return oneshot.Result{Text: "我会先检查实现。", Provider: string(req.EffectiveProtocol()), Model: req.Model,
			Tokens: oneshot.Tokens{Total: 12, Input: 10, Output: 2}}, nil
	}
	first := &Message{Thought: "第一段思考。", Done: true}
	app.startThoughtSummary(first)
	select {
	case req := <-started:
		if req.Config != testOneOffConfig() {
			t.Fatalf("first request config = %+v", req.Config)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first summary did not start")
	}
	updated := settings.OneOff{Protocol: oneshot.ProtocolAnthropic, BaseURL: "https://api.example.com/other/v1",
		APIKey: "new-key", Model: "next-model"}
	app.OneOffDraft = updated
	app.saveOneOffSettings()
	app.OneOffDraft.Model = "not-saved"
	second := &Message{Thought: "第二段思考。", Done: true}
	app.startThoughtSummary(second)
	select {
	case req := <-started:
		if req.Config != updated {
			t.Fatalf("second request config = %+v", req.Config)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second summary did not start")
	}
	app.startThoughtSummary(first)
	app.Chats = nil // Neither completion nor usage needs the originating chat.
	unblock()
	waitFor(t, app, tt, func() bool { return first.Summary != "" && second.Summary != "" })
	if len(started) != 0 || len(app.ArchivedOneOffs) != 2 || first.SummaryErr != "" || second.SummaryErr != "" {
		t.Fatalf("in-flight tasks changed or failed: first=%+v, second=%+v, usage=%+v", first, second, app.ArchivedOneOffs)
	}
	models := map[string]bool{}
	for _, off := range app.ArchivedOneOffs {
		models[off.Model] = true
		if off.AgentID != oneOffUsageAgentID {
			t.Fatalf("one-off acquired a chat agent: %+v", off)
		}
	}
	if !models["openai/deepseek/deepseek-v4.1-flash"] || !models["anthropic/next-model"] {
		t.Fatalf("in-flight model snapshots = %v", models)
	}
}

func TestThoughtSummaryShutdownCancelsNativeHTTP(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, " ")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer endpoint.Close()
	app, _ := newOneOffSettingsApp(t)
	app.OneOff = settings.OneOff{BaseURL: endpoint.URL + "/v1", Model: "model"}
	message := &Message{Thought: "检查退出清理。", Done: true}
	app.startThoughtSummary(message)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("HTTP request did not start")
	}
	at := time.Now()
	app.Shutdown()
	app.Flush()
	if elapsed := time.Since(at); elapsed > 2*time.Second {
		t.Fatalf("shutdown waited for the summary timeout: %s", elapsed)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not cancel the upstream request")
	}
	if len(app.ArchivedOneOffs) != 0 || message.Summary != "" {
		t.Fatal("shutdown booked or displayed a canceled summary")
	}
}

func TestOneOffModelValue(t *testing.T) {
	for _, fixture := range []struct {
		provider, model, want string
	}{
		{" openai ", " vendor/model ", "openai/vendor/model"},
		{"openai", "openai/vendor/model", "openai/vendor/model"},
		{"", "vendor/model", "vendor/model"},
		{"openai", "", ""},
		{"", "", ""},
	} {
		if got := oneOffModelValue(oneshot.Result{Provider: fixture.provider, Model: fixture.model}); got != fixture.want {
			t.Errorf("model value %q/%q = %q, want %q", fixture.provider, fixture.model, got, fixture.want)
		}
	}
}

// End-to-end UI -> default HTTP runner -> ledger, with local native API mocks
// and no pi or agy installation, ACP session, model catalog or conversion bridge.
func TestThoughtSummaryUsesNativeAPIsWithoutPi(t *testing.T) {
	for _, fixture := range []struct {
		protocol                    oneshot.Protocol
		path, header, key, response string
	}{
		{oneshot.ProtocolOpenAI, "/v1/chat/completions", "Authorization", "Bearer local-key",
			`{"model":"actual-api-model","choices":[{"message":{"content":"我会先检查实现，再补测试。"}}],"usage":{"prompt_tokens":447,"completion_tokens":3,"total_tokens":450}}`},
		{oneshot.ProtocolAnthropic, "/v1/messages", "x-api-key", "local-key",
			`{"model":"actual-api-model","content":[{"type":"text","text":"我会先检查实现，再补测试。"}],"usage":{"input_tokens":447,"output_tokens":3}}`},
		{oneshot.ProtocolGemini, "/v1beta/models/vendor/model:generateContent", "x-goog-api-key", "local-key",
			`{"modelVersion":"actual-api-model","candidates":[{"content":{"parts":[{"text":"我会先检查实现，再补测试。"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":447,"candidatesTokenCount":3,"totalTokenCount":450}}`},
	} {
		t.Run(string(fixture.protocol), func(t *testing.T) {
			var calls atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != fixture.path || r.Header.Get(fixture.header) != fixture.key {
					t.Errorf("wrong native API request: %s %s, headers %v", r.Method, r.URL.Path, r.Header)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || !strings.Contains(string(body), "先检查实现，再补测试。") ||
					!strings.Contains(string(body), oneOffSummarySystem) || strings.Contains(string(body), `"tools"`) {
					t.Errorf("wrong summary body: %s, err %v", body, err)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, fixture.response)
			}))
			defer endpoint.Close()
			app, tt := newOneOffSettingsApp(t)
			version := "/v1"
			if fixture.protocol == oneshot.ProtocolGemini {
				version = "/v1beta"
			}
			app.OneOff = settings.OneOff{Protocol: fixture.protocol, BaseURL: endpoint.URL + version,
				APIKey: "local-key", Model: "vendor/model"}
			message := &Message{Thought: "先检查实现，再补测试。", Done: true}
			app.startThoughtSummary(message)
			waitFor(t, app, tt, func() bool { return !message.SummaryBusy })
			if message.Summary != "我会先检查实现，再补测试。" || message.SummaryErr != "" || calls.Load() != 1 ||
				len(app.ArchivedOneOffs) != 1 || app.agyBridge.server != nil || app.Env.PiPath != "" {
				t.Fatalf("native summary failed: message=%+v, calls=%d, usage=%+v", message, calls.Load(), app.ArchivedOneOffs)
			}
			off := app.ArchivedOneOffs[0]
			if off.AgentID != oneOffUsageAgentID || off.Model != string(fixture.protocol)+"/actual-api-model" || off.Tokens.Total != 450 {
				t.Fatalf("native API ledger row = %+v, tokens = %+v", off, off.Tokens)
			}
		})
	}
}
