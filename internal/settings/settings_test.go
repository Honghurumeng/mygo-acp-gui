package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/oneshot"
)

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	file, err := Open(path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if file.Version != CurrentVersion {
		t.Errorf("version = %d, want %d", file.Version, CurrentVersion)
	}
	if file.LastAgent != "" || file.LastWorkspace != "" {
		t.Errorf("missing file returned data: %+v", file)
	}
	if !file.Notifications {
		t.Error("notifications should default to on")
	}
	if !file.DockBadge {
		t.Error("the Dock badge should default to on")
	}
	if file.Fonts != DefaultFonts() {
		t.Errorf("fonts = %+v, want %+v", file.Fonts, DefaultFonts())
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "settings.json")
	store := Open(path)
	workspace := t.TempDir()
	want := File{
		Version:             CurrentVersion,
		LastAgent:           "command-code",
		LastWorkspace:       workspace,
		Workspaces:          []string{workspace},
		RemovedWorkspaces:   []string{workspace},
		CollapsedWorkspaces: []string{workspace},
		Paths:               Paths{Shell: "/bin/zsh", Node: "/usr/local/bin/node"},
		Appearance:          "dark",
		Theme:               "solarized",
		Fonts:               Fonts{WorkspaceList: 110, Chat: 125, Composer: 90, Git: 140},
		ViewerWidth:         720,
		Notifications:       true,
		DockBadge:           true,
		OneOff: OneOff{Protocol: oneshot.ProtocolOpenAI, BaseURL: "https://api.example.com/v1",
			APIKey: "one-off-key", Model: "deepseek/deepseek-v4.1-flash"},
		AgyProvider: agyprovider.Config{
			Enabled:  true,
			APIKey:   "key-123",
			BaseURL:  "https://api.example.com/v1beta",
			Headers:  "x-api-key: abc",
			ExtraEnv: "HTTP_PROXY=http://127.0.0.1:7890",
		},
	}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}
	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".settings-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) > 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.LastAgent != want.LastAgent || got.LastWorkspace != want.LastWorkspace {
		t.Errorf("round trip = %+v", got)
	}
	if len(got.Workspaces) != 1 || got.Workspaces[0] != workspace {
		t.Errorf("workspaces = %+v", got.Workspaces)
	}
	if len(got.RemovedWorkspaces) != 1 || got.RemovedWorkspaces[0] != workspace {
		t.Errorf("removedWorkspaces = %+v", got.RemovedWorkspaces)
	}
	if len(got.CollapsedWorkspaces) != 1 || got.CollapsedWorkspaces[0] != workspace {
		t.Errorf("collapsedWorkspaces = %+v", got.CollapsedWorkspaces)
	}
	if got.Paths != want.Paths {
		t.Errorf("paths = %+v, want %+v", got.Paths, want.Paths)
	}
	if got.Appearance != want.Appearance || got.Theme != want.Theme {
		t.Errorf("appearance/theme = %q/%q, want %q/%q", got.Appearance, got.Theme, want.Appearance, want.Theme)
	}
	if !got.Notifications {
		t.Error("notifications were not restored")
	}
	if !got.DockBadge {
		t.Error("the Dock badge was not restored")
	}
	if got.Fonts != want.Fonts {
		t.Errorf("fonts = %+v, want %+v", got.Fonts, want.Fonts)
	}
	if got.ViewerWidth != want.ViewerWidth {
		t.Errorf("viewerWidth = %v, want %v", got.ViewerWidth, want.ViewerWidth)
	}
	if got.OneOff != want.OneOff {
		t.Errorf("oneOff = %+v, want %+v", got.OneOff, want.OneOff)
	}
	if !reflect.DeepEqual(got.AgyProvider, want.AgyProvider) {
		t.Errorf("agyProvider = %+v, want %+v", got.AgyProvider, want.AgyProvider)
	}
}

func TestOneOffNormalizesWhitespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := store.Save(File{Version: CurrentVersion, OneOff: OneOff{
		Protocol: " OpenAI ", BaseURL: "  https://api.example.com/v1///?channel=work/  ",
		APIKey: "  secret  ", Model: "  deepseek/deepseek-v4.1-flash  ",
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	want := OneOff{Protocol: oneshot.ProtocolOpenAI, BaseURL: "https://api.example.com/v1?channel=work/",
		APIKey: "secret", Model: "deepseek/deepseek-v4.1-flash"}
	if got.OneOff != want {
		t.Fatalf("oneOff = %+v, want %+v", got.OneOff, want)
	}
}

func TestOneOffLoadsLegacyPiModelWithoutGuessingEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"theme":"nord","oneOff":{"model":"command/deepseek-v4.1-flash","thinking":"high"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := Open(path)
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Theme != "nord" || file.OneOff != (OneOff{Model: "command/deepseek-v4.1-flash"}) {
		t.Fatalf("legacy settings changed: %+v", file)
	}
	if err := file.OneOff.Validate(); !errors.Is(err, oneshot.ErrNotConfigured) {
		t.Fatalf("legacy config must require an explicit endpoint: %v", err)
	}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "thinking") {
		t.Fatal("removed pi thinking field survived saving")
	}
}

func TestOneOffClearOmitsConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := store.Save(File{OneOff: OneOff{BaseURL: "https://api.example.com/v1", APIKey: "removed-key", Model: "model"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(File{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "oneOff") || strings.Contains(string(data), "removed-key") {
		t.Fatal("cleared configuration or credential survived saving")
	}
}

func TestLoadDropsLegacyCodexProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	document := []byte(`{"version": 1, "lastAgent": "codex", "theme": "nord", "codexProvider": {"enabled": true, "baseURL": "https://api.example.com/v1", "apiKey": "old-key", "models": ["custom-model"], "contextWindow": 262144, "autoCompactPercent": 75, "reasoningEfforts": ["high"], "titleModel": "custom-title"}}`)
	if err := os.WriteFile(path, document, 0o600); err != nil {
		t.Fatal(err)
	}
	store := Open(path)
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.LastAgent != "codex" || file.Theme != "nord" {
		t.Fatalf("unrelated settings were lost: agent=%q theme=%q", file.LastAgent, file.Theme)
	}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(saved, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["codexProvider"]; ok {
		t.Fatal("removed Codex provider settings survived saving")
	}
}

func TestAgyProviderInvalidEntryIsDisabledWithWarning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	document, err := json.Marshal(map[string]any{
		"version": CurrentVersion,
		"agyProvider": map[string]any{
			"enabled": true,
			"baseURL": "api.example.com",
			"apiKey":  "key-123",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, document, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := Open(path).Load()
	if err == nil || !strings.Contains(err.Error(), "agyProvider") {
		t.Fatalf("Load error = %v, want an agyProvider warning", err)
	}
	if file.AgyProvider.Enabled {
		t.Fatal("invalid provider stayed enabled")
	}
	if file.AgyProvider.BaseURL != "api.example.com" || file.AgyProvider.APIKey != "key-123" {
		t.Errorf("provider fields were lost: %+v", file.AgyProvider)
	}
}

func TestFontsDefaultForOlderFilesAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Fonts != DefaultFonts() {
		t.Fatalf("a file without fonts should default to 100%%: %+v", file.Fonts)
	}

	file.Fonts = Fonts{WorkspaceList: 120, Chat: 130, Composer: 80, Git: 150}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Fonts != (Fonts{WorkspaceList: 120, Chat: 130, Composer: 80, Git: 150}) {
		t.Fatalf("fonts did not round trip: %+v", file.Fonts)
	}
}

func TestNotificationsDefaultOnAndPersistOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !file.Notifications {
		t.Fatal("a file without notifications should default to on")
	}

	file.Notifications = false
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Notifications {
		t.Fatal("an explicit off setting was not persisted")
	}
}

func TestDockBadgeDefaultOnAndPersistOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !file.DockBadge {
		t.Fatal("a file without dockBadge should default to on")
	}

	file.DockBadge = false
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.DockBadge {
		t.Fatal("an explicit off setting was not persisted")
	}
}

func TestLoadCorruptFileReturnsDefaultsAndError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err == nil {
		t.Fatal("corrupt file did not produce an error")
	}
	if !strings.Contains(err.Error(), "invalid JSON") {
		t.Errorf("error = %v", err)
	}
	if file.Version != CurrentVersion || file.LastWorkspace != "" {
		t.Errorf("defaults not returned: %+v", file)
	}
}

func TestLoadIgnoresLegacyMCPField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	workspace := t.TempDir()
	document, err := json.Marshal(map[string]any{
		"version":       CurrentVersion,
		"lastAgent":     "pi",
		"lastWorkspace": workspace,
		"mcpServers":    map[string]any{"name": "not-an-array"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, document, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := Open(path).Load()
	if err != nil {
		t.Fatalf("legacy mcpServers should be ignored: %v", err)
	}
	if file.LastAgent != "pi" || file.LastWorkspace != workspace {
		t.Errorf("good fields lost: %+v", file)
	}
}

func TestLoadDropsRelativePaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	document, err := json.Marshal(map[string]any{
		"version": CurrentVersion,
		"paths": map[string]string{
			"shell": "/bin/zsh",
			"node":  "bin/node",
			"pi":    "/usr/local/bin/pi",
			"codex": "/usr/local/bin/codex",
			"agy":   "bin/agy",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, document, 0o600); err != nil {
		t.Fatal(err)
	}

	file, err := Open(path).Load()
	if err == nil || !strings.Contains(err.Error(), "relative node path") {
		t.Fatalf("error = %v", err)
	}
	if file.Paths.Node != "" || file.Paths.Pi != "/usr/local/bin/pi" ||
		file.Paths.Codex != "/usr/local/bin/codex" || file.Paths.Shell != "/bin/zsh" ||
		file.Paths.Agy != "" {
		t.Errorf("paths = %+v", file.Paths)
	}
}

func TestLoadNewerVersionWarns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 99, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("error = %v", err)
	}
	if file.LastAgent != "pi" {
		t.Errorf("lastAgent = %q", file.LastAgent)
	}
}

func TestEmptyStoreIsNoOp(t *testing.T) {
	var nilStore *Store
	if err := nilStore.Save(File{LastAgent: "pi"}); err != nil {
		t.Errorf("nil Save: %v", err)
	}
	if file, err := nilStore.Load(); err != nil || file.Version != CurrentVersion {
		t.Errorf("nil Load = %+v, %v", file, err)
	}
	if path := Open("").Path(); path != "" {
		t.Errorf("path = %q", path)
	}
	if err := Open("").Save(File{LastAgent: "pi"}); err != nil {
		t.Errorf("empty Save: %v", err)
	}
}

func TestLoadSanitizesWorkspaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	workspace := t.TempDir()
	document, err := json.Marshal(map[string]any{
		"version":           CurrentVersion,
		"workspaces":        []string{workspace, "relative/dir", workspace, ""},
		"removedWorkspaces": []string{workspace, "relative/dir", workspace},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, document, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err == nil || !strings.Contains(err.Error(), "relative workspace") {
		t.Fatalf("error = %v", err)
	}
	if len(file.Workspaces) != 1 || file.Workspaces[0] != workspace {
		t.Errorf("workspaces = %+v", file.Workspaces)
	}
	if len(file.RemovedWorkspaces) != 1 || file.RemovedWorkspaces[0] != workspace {
		t.Errorf("removedWorkspaces = %+v", file.RemovedWorkspaces)
	}
}

func TestLastSelectionsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	want := map[string]Selection{
		"pi": {
			ConfigOptions:    map[string]string{"model": "anthropic/claude", "thought_level": "high"},
			Mode:             "plan",
			SubagentModel:    "demo/large",
			SubagentThinking: "xhigh",
		},
		"codex": {
			// Only the subagent pick is set, which must survive on its own.
			SubagentModel: "demo/large",
		},
		"agy": {
			// AutoApprove alone keeps the selection entry.
			AutoApprove: true,
		},
	}
	if err := store.Save(File{LastSelections: want}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.LastSelections) != 3 {
		t.Fatalf("lastSelections = %+v", got.LastSelections)
	}
	pi := got.LastSelections["pi"]
	if pi.Mode != "plan" || pi.ConfigOptions["model"] != "anthropic/claude" || pi.ConfigOptions["thought_level"] != "high" {
		t.Errorf("lastSelections[pi] = %+v", pi)
	}
	if pi.SubagentModel != "demo/large" || pi.SubagentThinking != "xhigh" {
		t.Errorf("lastSelections[pi] lost the subagent pick: %+v", pi)
	}
	if codex := got.LastSelections["codex"]; codex.SubagentModel != "demo/large" {
		t.Errorf("subagent-only selection was dropped: %+v", got.LastSelections)
	}
	if agy := got.LastSelections["agy"]; !agy.AutoApprove {
		t.Errorf("autoApprove-only selection was dropped: %+v", got.LastSelections)
	}
}

func TestLastSelectionsDropEmptyEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	document := `{"version": 1, "lastSelections": {
		" pi ": {"configOptions": {"model": " demo/large ", "": "x", "thought_level": " "}, "mode": " plan "},
		"": {"mode": "plan"},
		"other": {"configOptions": {}},
		"pi-agent": {"subagentModel": " demo/large ", "subagentThinking": " "}
	}}`
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(file.LastSelections) != 2 {
		t.Fatalf("lastSelections = %+v", file.LastSelections)
	}
	pi := file.LastSelections["pi"]
	if pi.Mode != "plan" || len(pi.ConfigOptions) != 1 || pi.ConfigOptions["model"] != "demo/large" {
		t.Errorf("lastSelections[pi] = %+v", pi)
	}
	// A subagent pick alone keeps its entry, and the effort is trimmed away
	// when it is blank.
	if sub := file.LastSelections["pi-agent"]; sub.SubagentModel != "demo/large" || sub.SubagentThinking != "" {
		t.Errorf("lastSelections[pi-agent] = %+v", sub)
	}
}

func TestInvalidLastSelectionsKeepOtherFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi", "lastSelections": {"pi": "bad"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err == nil || !strings.Contains(err.Error(), "lastSelections") {
		t.Fatalf("error = %v", err)
	}
	if file.LastAgent != "pi" {
		t.Errorf("lastAgent = %q, want pi", file.LastAgent)
	}
	if file.LastSelections != nil {
		t.Errorf("lastSelections = %+v, want nil", file.LastSelections)
	}
}

func TestLanguageDefaultsToSystemAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Language != "" {
		t.Fatalf("a file without language = %q, want the zero value (system)", file.Language)
	}

	file.Language = "zh-Hans"
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Language != "zh-Hans" {
		t.Fatalf("language = %q, want zh-Hans", file.Language)
	}
}

func TestWebhookDefaultsOffAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.Webhook != (Webhook{}) {
		t.Fatalf("a file without webhook = %+v, want it off and empty", file.Webhook)
	}

	file.Webhook = Webhook{
		Enabled:      true,
		FeishuURL:    " https://open.feishu.cn/open-apis/bot/v2/hook/abc \n",
		SkipFinished: true,
	}
	if err := store.Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = store.Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Webhook{Enabled: true, FeishuURL: "https://open.feishu.cn/open-apis/bot/v2/hook/abc", SkipFinished: true}
	if file.Webhook != want {
		t.Fatalf("webhook = %+v, want %+v", file.Webhook, want)
	}
}

func TestWebhookWithBadAddressWarnsAndKeepsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 1, "webhook": {"enabled": true, "feishuURL": "https://example.com/chat/abc"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err == nil || !strings.Contains(err.Error(), "custom-bot webhook") {
		t.Fatalf("error = %v, want a webhook warning", err)
	}
	if !file.Webhook.Enabled || file.Webhook.FeishuURL != "https://example.com/chat/abc" {
		t.Errorf("webhook = %+v, want the saved values kept", file.Webhook)
	}
}

// A disabled webhook keeps whatever address the user left in the field without
// a warning: nothing is posted, and the panel can fix it later.
func TestDisabledWebhookIsNotValidated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 1, "webhook": {"feishuURL": "later"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if file.Webhook.FeishuURL != "later" {
		t.Errorf("webhook address = %q, want it kept", file.Webhook.FeishuURL)
	}
}

func TestDefaultQuickMessagesIncludesAssistantMode(t *testing.T) {
	want := QuickMessage{
		Title:   "Assistant mode",
		Text:    "当前的任务比较复杂，由你来进行规划，分配子代理进行探索和执行，对执行结果的疑问由子代理进行查证和修复。在分配任务时提供你的执行思路给子代理进行参考，帮助子代理提升执行效果。如果子代理遇到难以解决的问题，或者错误理解你的任务，需要进行建议和纠正。最后生成一个报告列表，告诉用户自己如何拆解任务，执行结果怎么样，遇到了什么问题是怎么解决的。",
		BuiltIn: true,
	}
	count := 0
	for _, message := range DefaultQuickMessages() {
		if message.Title == want.Title {
			count++
			if message != want {
				t.Errorf("assistant mode = %+v, want %+v", message, want)
			}
		}
	}
	if count != 1 {
		t.Fatalf("assistant mode entries = %d, want 1", count)
	}
}

func TestQuickMessagesDefaultForOlderFilesAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version": 1, "lastAgent": "pi"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(file.QuickMessages, DefaultQuickMessages()) {
		t.Fatalf("a file without quickMessages should start with the built-ins: %+v", file.QuickMessages)
	}

	want := []QuickMessage{
		{Title: "Explain", Text: "Explain this.\nKeep it short."},
		{Title: "Continue", Text: "Continue from here."},
	}
	file.QuickMessages = want
	if err := Open(path).Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(file.QuickMessages, want) {
		t.Fatalf("quickMessages did not round trip: %+v", file.QuickMessages)
	}
	if file.QuickMessageEditorHeight != 0 {
		t.Fatalf("an untouched editor height = %v, want the built-in 0", file.QuickMessageEditorHeight)
	}

	// The settings editor's dragged height is its own field, so it survives
	// with the prompts; a file without it keeps the built-in height.
	file.QuickMessageEditorHeight = 180
	if err := Open(path).Save(file); err != nil {
		t.Fatal(err)
	}
	file, err = Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if file.QuickMessageEditorHeight != 180 {
		t.Fatalf("quickMessageEditorHeight did not round trip: %v", file.QuickMessageEditorHeight)
	}
}

// An explicit empty list is the user deleting every saved prompt. It must not
// come back as the built-in list on the next start.
func TestQuickMessagesEmptyListIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file := File{Version: CurrentVersion, QuickMessages: []QuickMessage{}}
	if err := Open(path).Save(file); err != nil {
		t.Fatal(err)
	}
	got, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.QuickMessages == nil || len(got.QuickMessages) != 0 {
		t.Fatalf("empty quickMessages = %+v, want an empty list", got.QuickMessages)
	}
}

// A file saved before the built-in prompts were written in Chinese keeps its
// own messages, but the built-in ones it copied verbatim follow the new text.
func TestLegacyEnglishQuickMessagesAreUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	document := `{"version": 1, "quickMessages": [
		{"title": "Continue", "text": "Continue from where you left off."},
		{"title": "Custom", "text": "Find and fix the failing tests, please."},
		{"title": "Fix tests", "text": "Find and fix the failing tests."}
	]}`
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Open(path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []QuickMessage{
		{Title: "Continue", Text: "从上次停下的地方继续。", BuiltIn: true},
		// An edited message is not a built-in one: it stays as written.
		{Title: "Custom", Text: "Find and fix the failing tests, please."},
		{Title: "Fix tests", Text: "找出并修复失败的测试。", BuiltIn: true},
	}
	if !reflect.DeepEqual(got.QuickMessages, want) {
		t.Fatalf("quickMessages = %+v, want %+v", got.QuickMessages, want)
	}
	for _, message := range DefaultQuickMessages() {
		if !strings.ContainsAny(message.Text, "。，、") {
			t.Errorf("built-in %q does not read as Chinese: %q", message.Title, message.Text)
		}
	}
}

func TestLegacyQuickMessagesOnlyMarkUnchangedBuiltIns(t *testing.T) {
	type testCase struct {
		name           string
		message        QuickMessage
		explicitCustom bool
		want           QuickMessage
	}
	for _, builtIn := range DefaultQuickMessages() {
		customCopy := builtIn
		customCopy.BuiltIn = false
		renamed := QuickMessage{Title: "My " + builtIn.Title, Text: builtIn.Text}
		edited := QuickMessage{Title: builtIn.Title, Text: "My own prompt."}
		cases := []testCase{
			{"Chinese built-in", customCopy, false, builtIn},
			{"renamed Chinese", renamed, false, renamed},
			{"edited text", edited, false, edited},
			{"explicit custom Chinese copy", customCopy, true, customCopy},
		}
		if legacyText, ok := legacyQuickMessages[builtIn.Title]; ok {
			english := QuickMessage{Title: builtIn.Title, Text: legacyText}
			renamedEnglish := QuickMessage{Title: renamed.Title, Text: legacyText}
			cases = append(cases,
				testCase{"English built-in", english, false, builtIn},
				testCase{"renamed English", renamedEnglish, false, renamedEnglish},
				testCase{"explicit custom English copy", english, true, english},
			)
		}
		for _, tc := range cases {
			t.Run(builtIn.Title+"/"+tc.name, func(t *testing.T) {
				entry := map[string]any{"title": tc.message.Title, "text": tc.message.Text}
				if tc.explicitCustom {
					entry["builtIn"] = false
				}
				data, err := json.Marshal(map[string]any{"quickMessages": []any{entry}})
				if err != nil {
					t.Fatal(err)
				}
				file, err := decode(data)
				if err != nil {
					t.Fatal(err)
				}
				if len(file.QuickMessages) != 1 || file.QuickMessages[0] != tc.want {
					t.Fatalf("quickMessages = %+v, want %+v", file.QuickMessages, tc.want)
				}
			})
		}
	}
}

func TestQuickMessageBuiltInMarkersRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	want := DefaultQuickMessages()
	customCopy := want[0]
	customCopy.BuiltIn = false
	want = append(want, customCopy, QuickMessage{
		Title: "Continue", Text: "Continue from where you left off.",
	})
	store := Open(path)
	if err := store.Save(File{Version: CurrentVersion, QuickMessages: want}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		QuickMessages []struct {
			BuiltIn *bool `json:"builtIn"`
		} `json:"quickMessages"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.QuickMessages) != len(want) {
		t.Fatalf("saved %d messages, want %d", len(raw.QuickMessages), len(want))
	}
	for i, message := range raw.QuickMessages {
		if message.BuiltIn == nil || *message.BuiltIn != want[i].BuiltIn {
			t.Errorf("message %d did not persist its builtIn marker: %+v", i, message)
		}
	}
	file, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(file.QuickMessages, want) {
		t.Fatalf("quickMessages = %+v, want %+v", file.QuickMessages, want)
	}
}

func TestQuickMessagesDropBlankTextAndFillMissingTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	document := `{"version": 1, "quickMessages": [
		{"title": "  Keep   this  ", "text": "  message text  "},
		{"title": "No text", "text": "   "},
		{"title": "Assistant mode", "text": "   "},
		{"title": "Assistant mode"},
		{"title": "   ", "text": "first line\nsecond line"},
		{"text": "` + strings.Repeat("a", 50) + `"}
	]}`
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Open(path).Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.QuickMessages) != 3 {
		t.Fatalf("quickMessages = %+v, want the blank entry dropped", got.QuickMessages)
	}
	if got.QuickMessages[0] != (QuickMessage{Title: "Keep this", Text: "message text"}) {
		t.Errorf("first message = %+v", got.QuickMessages[0])
	}
	if got.QuickMessages[1].Title != "first line second line" ||
		got.QuickMessages[1].Text != "first line\nsecond line" {
		t.Errorf("missing title was not filled from the text: %+v", got.QuickMessages[1])
	}
	if title := got.QuickMessages[2].Title; !strings.HasSuffix(title, "…") || len([]rune(title)) != 41 {
		t.Errorf("long fallback title = %q", title)
	}
}

func TestSubscriptionsRoundTripAndNormalize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := Open(path)
	want := Subscriptions{
		OpenCodeGoKeys:  []string{"sk-go-one", "sk-go-two"},
		CommandCodeKeys: []string{"user-code-key"},
	}
	if err := store.Save(File{Version: CurrentVersion, Subscriptions: Subscriptions{
		OpenCodeGoKeys:  []string{"  sk-go-one  ", "", "sk-go-two", "sk-go-one"},
		CommandCodeKeys: []string{"\tuser-code-key\n", "   "},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Subscriptions, want) {
		t.Fatalf("subscriptions = %+v, want %+v", got.Subscriptions, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode = %o, want 600", info.Mode().Perm())
	}
}

func TestSubscriptionsLoadLegacySingleKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"subscriptions":{"openCodeGoKey":"sk-old","commandCodeKey":"user-old"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Open(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Subscriptions{
		OpenCodeGoKeys:  []string{"sk-old"},
		CommandCodeKeys: []string{"user-old"},
	}
	if !reflect.DeepEqual(got.Subscriptions, want) {
		t.Fatalf("subscriptions = %+v, want %+v", got.Subscriptions, want)
	}
}
