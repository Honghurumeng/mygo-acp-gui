package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/reed/acp-gui/internal/agyprovider"
)

func TestTerminalResumeSpecBuiltinCommands(t *testing.T) {
	env := Environment{
		Path:            "/usr/bin:/bin",
		NodePath:        "/opt/node/bin/node",
		PiPath:          "/opt/pi/bin/pi",
		CommandCodePath: "/opt/cc/bin/command-code",
		CodexPath:       "/opt/codex/bin/codex",
		OpenCodePath:    "/opt/oc/bin/opencode",
		AgyPath:         "/opt/agy/bin/agy",
	}
	cases := []struct {
		id       string
		wantCmd  string
		wantArgs []string
	}{
		{PiID, "/opt/pi/bin/pi", []string{"--session", "session-1"}},
		{CommandCodeID, "/opt/cc/bin/command-code", []string{"--resume", "session-1"}},
		{CodexID, "/opt/codex/bin/codex", []string{"resume", "session-1"}},
		{OpenCodeID, "/opt/oc/bin/opencode", []string{"--session", "session-1"}},
		{AgyID, "/opt/agy/bin/agy", []string{"--conversation", "session-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			spec := LaunchSpec{ID: tc.id, Command: "/wrong/path"}
			req, err := TerminalResumeSpec(spec, env, nil, " session-1 ", "/work/project")
			if err != nil {
				t.Fatalf("TerminalResumeSpec: %v", err)
			}
			if req.Command != tc.wantCmd {
				t.Errorf("command = %q, want %q", req.Command, tc.wantCmd)
			}
			if !reflect.DeepEqual(req.Args, tc.wantArgs) {
				t.Errorf("args = %v, want %v", req.Args, tc.wantArgs)
			}
			if req.Dir != "/work/project" {
				t.Errorf("dir = %q, want /work/project", req.Dir)
			}
			if len(req.Env) == 0 || req.Env[0].Name != "PATH" {
				t.Fatalf("env = %+v, want PATH first", req.Env)
			}
			path := req.Env[0].Value
			parts := filepath.SplitList(path)
			cmdDir := filepath.Dir(tc.wantCmd)
			if len(parts) < 3 || parts[0] != cmdDir || parts[1] != filepath.Dir(env.NodePath) || !strings.Contains(path, "/usr/bin") {
				t.Errorf("PATH = %q, want command dir %q and node dir before the login PATH", path, cmdDir)
			}
			if got := os.Getenv("PATH"); got != "" && !strings.Contains(path, got) {
				// The login PATH stays after the prepended dirs.
				t.Logf("PATH %q does not contain inherited PATH %q", path, got)
			}
		})
	}
}

func TestTerminalResumeSpecFallsBackToLaunchSpec(t *testing.T) {
	t.Run("pi spec path", func(t *testing.T) {
		spec := LaunchSpec{ID: PiID, PiPath: "/opt/pi/bin/pi"}
		req, err := TerminalResumeSpec(spec, Environment{}, nil, "id", "/work")
		if err != nil {
			t.Fatal(err)
		}
		if req.Command != "/opt/pi/bin/pi" {
			t.Errorf("command = %q", req.Command)
		}
	})
	t.Run("codex CODEX_PATH", func(t *testing.T) {
		spec := LaunchSpec{ID: CodexID, Command: "/bundle/node", Env: []string{"CODEX_PATH=/opt/codex/bin/codex"}}
		req, err := TerminalResumeSpec(spec, Environment{}, nil, "id", "/work")
		if err != nil {
			t.Fatal(err)
		}
		if req.Command != "/opt/codex/bin/codex" {
			t.Errorf("command = %q", req.Command)
		}
	})
	t.Run("spec command for installed CLIs", func(t *testing.T) {
		for _, id := range []string{CommandCodeID, OpenCodeID, AgyID} {
			spec := LaunchSpec{ID: id, Command: "/opt/" + id}
			req, err := TerminalResumeSpec(spec, Environment{}, nil, "id", "/work")
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			if req.Command != "/opt/"+id {
				t.Errorf("%s command = %q", id, req.Command)
			}
		}
	})
}

func TestTerminalResumeSpecAgyProviderEnv(t *testing.T) {
	provider := &agyprovider.Config{
		Enabled:  true,
		BaseURL:  "http://127.0.0.1:8765",
		APIKey:   "secret-key",
		Headers:  "X-Test: yes",
		ExtraEnv: "FOO=bar",
	}
	req, err := TerminalResumeSpec(LaunchSpec{ID: AgyID, Command: "/opt/agy/bin/agy"}, Environment{}, provider, "session-1", "/work")
	if err != nil {
		t.Fatalf("TerminalResumeSpec: %v", err)
	}
	values := make(map[string]string, len(req.Env))
	for _, env := range req.Env {
		values[env.Name] = env.Value
	}
	if !strings.HasPrefix(values["PATH"], "/opt/agy/bin") {
		t.Errorf("PATH = %q, want it to start with /opt/agy/bin", values["PATH"])
	}
	want := map[string]string{
		agyprovider.GatewayAuthEnv:    "1",
		agyprovider.GatewayURLEnv:     "http://127.0.0.1:8765",
		agyprovider.GatewayAPIKeyEnv:  "secret-key",
		agyprovider.GatewayHeadersEnv: `{"X-Test":"yes"}`,
		"FOO":                         "bar",
	}
	for name, value := range want {
		if values[name] != value {
			t.Errorf("env %s = %q, want %q", name, values[name], value)
		}
	}
}

func TestTerminalResumeSpecErrors(t *testing.T) {
	env := Environment{PiPath: "/opt/pi/bin/pi"}
	cases := []struct {
		name string
		spec LaunchSpec
		env  Environment
		id   string
		dir  string
	}{
		{name: "empty session", spec: LaunchSpec{ID: PiID}, env: env, id: " \n ", dir: "/work"},
		{name: "empty workspace", spec: LaunchSpec{ID: PiID}, env: env, id: "id", dir: " "},
		{name: "unsupported agent", spec: LaunchSpec{ID: "fake"}, env: env, id: "id", dir: "/work"},
		{name: "missing CLI", spec: LaunchSpec{ID: PiID}, env: Environment{}, id: "id", dir: "/work"},
		{name: "relative CLI", spec: LaunchSpec{ID: OpenCodeID, Command: "opencode"}, env: Environment{}, id: "id", dir: "/work"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := TerminalResumeSpec(tc.spec, tc.env, nil, tc.id, tc.dir); err == nil {
				t.Fatal("TerminalResumeSpec succeeded, want an error")
			}
		})
	}
}

func TestSupportsTerminalResume(t *testing.T) {
	for _, id := range []string{PiID, CommandCodeID, CodexID, OpenCodeID, AgyID} {
		if !SupportsTerminalResume(id) {
			t.Errorf("SupportsTerminalResume(%q) = false", id)
		}
	}
	for _, id := range []string{"", "fake", " claude "} {
		if SupportsTerminalResume(id) {
			t.Errorf("SupportsTerminalResume(%q) = true", id)
		}
	}
}
