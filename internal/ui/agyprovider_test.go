package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/session"
)

func TestSaveAgyProviderWritesEnvFileAndRebuildsSpec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake agy uses a shebang")
	}
	bin := t.TempDir()
	agy := filepath.Join(bin, "agy")
	// A build like 1.5.24: it has no --env-file flag, so the provider must
	// reach it through the child environment.
	if err := os.WriteFile(agy, []byte("#!/bin/sh\necho 1.5.24\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: dataDir})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	app.Env = agent.Environment{Env: env, AgyPath: agy, AgyVersion: "1.5.24"}
	old := agent.LaunchSpec{ID: agent.AgyID, Name: "Antigravity", Command: agy, Args: []string{"acp"}, Env: env}
	app.Agents = []agent.LaunchSpec{old}
	app.AgentIndex = 0
	chat := app.activeChat()
	chat.Agent = old
	app.AgentConfigs[agent.AgyID] = []acp.ConfigOption{{ID: "model", Type: "select"}}
	app.AgentModes[agent.AgyID] = AgentModeState{CurrentModeID: "default"}

	// Keep the post-save config probe in-process; only the launch spec rebuild
	// is under test here.
	app.probeConfig = func(context.Context, agent.LaunchSpec) (session.Info, error) {
		return session.Info{}, nil
	}
	app.probeModels = nil

	app.AgyProviderDraft = agyprovider.Config{
		Enabled:  true,
		APIKey:   "key-123",
		BaseURL:  "https://api.example.com/v1beta",
		Headers:  "x-api-key: abc",
		ExtraEnv: "HTTP_PROXY=http://127.0.0.1:7890",
	}
	app.saveAgyProvider()
	app.Flush()

	if notice := app.AgyProviderNotice; notice == "" || strings.HasPrefix(notice, "⚠") {
		t.Errorf("notice = %q", notice)
	}
	if len(app.Agents) != 1 || app.Agents[0].ID != agent.AgyID {
		t.Fatalf("agents after save = %+v", app.Agents)
	}
	spec := app.Agents[0]
	if app.agyBridge.server == nil {
		t.Fatal("plain Gemini provider needs a streaming bridge")
	}
	gatewayURL := app.agyBridge.server.URL
	for key, want := range map[string]string{
		agyprovider.GatewayAuthEnv:   "1",
		agyprovider.GatewayAPIKeyEnv: "key-123",
		agyprovider.GatewayURLEnv:    gatewayURL,
		"HTTP_PROXY":                 "http://127.0.0.1:7890",
	} {
		if got := envEntry(spec.Env, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if spec.AuthMethod != agyprovider.AuthMethod {
		t.Errorf("auth method = %q, want %q", spec.AuthMethod, agyprovider.AuthMethod)
	}
	if got := envEntry(spec.Env, agyprovider.GatewayHeadersEnv); !strings.Contains(got, `"x-api-key":"abc"`) {
		t.Errorf("%s = %q", agyprovider.GatewayHeadersEnv, got)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "acp" {
		t.Errorf("args = %q, want [acp] for a build without --env-file", spec.Args)
	}
	if chat.Agent.Env == nil || envEntry(chat.Agent.Env, agyprovider.GatewayAPIKeyEnv) != "key-123" {
		t.Errorf("draft chat kept the old launch spec: %+v", chat.Agent)
	}
	if len(app.AgentConfigs[agent.AgyID]) != 0 || len(app.AgentModes[agent.AgyID].Modes) != 0 {
		t.Errorf("cached config/modes were not cleared: %+v %+v", app.AgentConfigs, app.AgentModes)
	}

	path := filepath.Join(dataDir, agyprovider.EnvFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("env file was not written: %v", err)
	}
	if !strings.Contains(string(data), agyprovider.GatewayAPIKeyEnv+"=key-123\n") ||
		!strings.Contains(string(data), agyprovider.GatewayURLEnv+"="+gatewayURL+"\n") {
		t.Errorf("env file = %q", data)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("env file mode = %v, %v", info, err)
	}
	file := loadPersistedSettings(t, dataDir)
	if !file.AgyProvider.Enabled || file.AgyProvider.APIKey != "key-123" ||
		file.AgyProvider.BaseURL != "https://api.example.com/v1beta" {
		t.Fatalf("persisted provider = %+v", file.AgyProvider)
	}

	// Turning the provider off removes the file and the child variables; only
	// the saved text in settings.json stays so it can be enabled again.
	app.AgyProviderDraft.Enabled = false
	app.saveAgyProvider()
	app.Flush()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("env file survived disabling the provider: %v", err)
	}
	if got := envEntry(app.Agents[0].Env, agyprovider.GatewayAuthEnv); got != "" {
		t.Errorf("disabled provider still exports %s=%q", agyprovider.GatewayAuthEnv, got)
	}
}

func TestSettingsAgyProviderPanel(t *testing.T) {
	app, tt := newSettingsApp(t, t.TempDir(), t.TempDir())
	tt.Frame()
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Antigravity provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{"Antigravity provider", "Custom provider", "API key", "Base URL", "Extra variables", "Save provider"} {
		if !tt.HasText(want) {
			t.Errorf("Antigravity provider settings missing %q; texts: %q", want, tt.Texts())
		}
	}

	app.AgyProviderDraft = agyprovider.Config{Enabled: true, APIKey: "key"}
	tt.Frame()
	tt.Scroll(650, 400, 0, 600)
	tt.Frame()
	if err := tt.Click("Save provider"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.AgyProvider.Enabled {
		t.Fatal("invalid provider was saved")
	}
	if !strings.HasPrefix(app.AgyProviderNotice, "⚠") {
		t.Errorf("notice = %q, want an error", app.AgyProviderNotice)
	}
}

func TestSaveAgyProviderRejectsBrokenExtraEnv(t *testing.T) {
	app := New(Options{Version: "test", Workspace: t.TempDir(), DataDir: t.TempDir()})
	t.Cleanup(func() {
		app.Shutdown()
		app.Flush()
	})
	app.AgyProviderDraft = agyprovider.Config{Enabled: true, BaseURL: "https://api.example.com", ExtraEnv: "NOT A VARIABLE"}
	app.saveAgyProvider()
	if app.AgyProvider.Enabled {
		t.Fatal("invalid provider was saved")
	}
	if !strings.HasPrefix(app.AgyProviderNotice, "⚠") || !strings.Contains(app.AgyProviderNotice, "line 1") {
		t.Errorf("notice = %q, want an extra-variables error", app.AgyProviderNotice)
	}
}

func envEntry(env []string, key string) string {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return entry[len(prefix):]
		}
	}
	return ""
}
