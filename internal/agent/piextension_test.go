package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testHomeEnv(t *testing.T) Environment {
	t.Helper()
	home := t.TempDir()
	return Environment{Env: []string{"HOME=" + home, "PATH=/usr/bin:/bin"}, PiPath: "/usr/bin/pi"}
}

func TestInstallPiSubagentExtensionWritesManagedFile(t *testing.T) {
	env := testHomeEnv(t)
	path, changed, err := InstallPiSubagentExtension(env)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if !changed {
		t.Fatal("first install did not report a change")
	}
	want := filepath.Join(envValue(env.Env, "HOME"), ".pi", "agent", "extensions", piSubagentFileName)
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read installed file: %v", err)
	}
	if !bytes.Contains(data, []byte(piExtensionMarker)) {
		t.Error("installed file has no managed marker")
	}
	for _, needle := range []string{"PI_ACP", "acp_gui_delegate", "acp:subagents", "subagents:record", "childModelInfo(requestedModel)", "PI_ACP_SUBAGENT_STATE", "pinnedState()"} {
		if !bytes.Contains(data, []byte(needle)) {
			t.Errorf("installed file is missing %q", needle)
		}
	}
}

func TestInstallPiSubagentExtensionIsIdempotent(t *testing.T) {
	env := testHomeEnv(t)
	path, _, err := InstallPiSubagentExtension(env)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// A second write would change the mtime and make pi reload the module.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	again, changed, err := InstallPiSubagentExtension(env)
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if changed {
		t.Error("second install rewrote an identical file")
	}
	if again != path {
		t.Fatalf("path = %q, want %q", again, path)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("mod time changed: %s, want %s", info.ModTime(), old)
	}
}

func TestInstallPiSubagentExtensionHonorsAgentDirOverride(t *testing.T) {
	env := testHomeEnv(t)
	override := t.TempDir()
	env.Env = append(env.Env, "PI_CODING_AGENT_DIR="+override)

	path, _, err := InstallPiSubagentExtension(env)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	want := filepath.Join(override, "extensions", piSubagentFileName)
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("read override path: %v", err)
	}
}

func TestPiAgentDirRejectsRelativeOverride(t *testing.T) {
	env := testHomeEnv(t)
	env.Env = append(env.Env, "PI_CODING_AGENT_DIR=relative/dir")
	if _, err := PiAgentDir(env); err == nil {
		t.Fatal("relative PI_CODING_AGENT_DIR was accepted")
	}
}

func TestInstallPiSubagentExtensionRefusesForeignFile(t *testing.T) {
	env := testHomeEnv(t)
	dir := filepath.Join(envValue(env.Env, "HOME"), ".pi", "agent", "extensions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, piSubagentFileName)
	const foreign = "// a user extension with the same name\n"
	if err := os.WriteFile(target, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := InstallPiSubagentExtension(env); err == nil {
		t.Fatal("foreign file was replaced")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != foreign {
		t.Errorf("foreign file changed to %q", string(data))
	}
}

func TestInstallPiSubagentExtensionRemovesStaleManagedFiles(t *testing.T) {
	env := testHomeEnv(t)
	path, _, err := InstallPiSubagentExtension(env)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	dir := filepath.Dir(path)

	stale := filepath.Join(dir, "acp-gui-subagent-0.4.0.ts")
	if err := os.WriteFile(stale, []byte("// "+piExtensionMarker+" v0.4.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	foreignPrefixed := filepath.Join(dir, "acp-gui-subagent-user.ts")
	if err := os.WriteFile(foreignPrefixed, []byte("// user file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(dir, "."+piSubagentPrefix+"-123456.ts")
	if err := os.WriteFile(temp, []byte("// leftover\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Cleanup only reaps old temp files, so leave this one looking abandoned.
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(temp, old, old); err != nil {
		t.Fatal(err)
	}
	freshTemp := filepath.Join(dir, "."+piSubagentPrefix+"-abcdef.ts")
	if err := os.WriteFile(freshTemp, []byte("// in flight\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := InstallPiSubagentExtension(env); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale managed file was not removed: %v", err)
	}
	if _, err := os.Stat(foreignPrefixed); err != nil {
		t.Errorf("foreign prefixed file was removed: %v", err)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Errorf("stale temp file was not removed: %v", err)
	}
	if _, err := os.Stat(freshTemp); err != nil {
		t.Errorf("fresh temp file was removed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("managed file missing: %v", err)
	}
}

func TestWritePiSubagentState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "chat-1.json")
	if err := WritePiSubagentState(path, "demo/large", "high"); err != nil {
		t.Fatalf("write: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var state PiSubagentState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("state is not JSON: %v (%s)", err, data)
	}
	if state.Model != "demo/large" || state.Thinking != "high" {
		t.Fatalf("state = %+v, want demo/large + high", state)
	}

	// Either half can be pinned alone: an effort with the parent's model.
	if err := WritePiSubagentState(path, "", "max"); err != nil {
		t.Fatalf("write thinking only: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"thinking":"max"`) {
		t.Fatalf("thinking-only state = %s, %v", data, err)
	}

	// Both empty means inherit, so the file must disappear rather than keep
	// the previous pick.
	if err := WritePiSubagentState(path, "  ", ""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("state file survived a cleared pick: %v", err)
	}
	if err := WritePiSubagentState(path, "", ""); err != nil {
		t.Fatalf("clearing a missing file: %v", err)
	}
	if err := WritePiSubagentState("", "demo/large", "high"); err != nil {
		t.Fatalf("empty path: %v", err)
	}
}

// prepareSubagentHarness writes the installed extension and a stub typebox
// module into a temp dir, so the Node harness can import the real extension
// without a full pi install.
func prepareSubagentHarness(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	extension := filepath.Join(dir, piSubagentFileName)
	if err := os.WriteFile(extension, piSubagentSource, 0o644); err != nil {
		t.Fatal(err)
	}
	typeboxDir := filepath.Join(dir, "node_modules", "typebox")
	if err := os.MkdirAll(typeboxDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(typeboxDir, "package.json"), []byte(`{"name":"typebox","version":"0.0.0","type":"module","main":"index.js"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(typeboxDir, "index.js"), []byte(`export const Type = { Object: (s) => s, String: (o) => o, Optional: (o) => o };`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, extension
}

func runNodeHarness(t *testing.T, dir string, env []string, name string) []byte {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	harness := filepath.Join(filepath.Dir(file), "testdata", name)
	if _, err := os.Stat(harness); err != nil {
		t.Fatalf("harness %s: %v", name, err)
	}
	cmd := exec.Command(node, harness)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 77 {
			t.Skipf("node cannot load TypeScript extensions: %s", out)
		}
		t.Fatalf("harness %s failed: %v\n%s", name, err, out)
	}
	if !strings.Contains(string(out), `"ok":true`) {
		t.Fatalf("harness %s did not report success:\n%s", name, out)
	}
	return out
}

// The extension used to cap the parent result at 40k chars and the panel
// task/result at 8k. Run the real extension against a fake child pi NDJSON
// stream and verify the whole task and >40k result reach both the parent and
// the panel records while live progress stays bounded.
func TestPiSubagentExtensionPassesLongContentWhole(t *testing.T) {
	dir, extension := prepareSubagentHarness(t)
	runNodeHarness(t, dir, []string{
		"PI_SUBAGENT_TEST_EXTENSION=" + extension,
		"PI_SUBAGENT_TEST_RESULT_CHARS=45000",
	}, "pi_subagent_harness.mjs")
}

// Inherit is one of the composer's choices, not "no choice": once the GUI
// bound a state file the child must follow the parent's current model and the
// model argument must not override it. Only without a bound state file (other
// ACP clients, an older GUI) does the model argument remain a fallback.
func TestPiSubagentModelChoicePrecedence(t *testing.T) {
	cases := []struct {
		name      string
		bound     bool
		state     string
		modelArg  string
		wantModel string
		wantThink string
	}{
		{
			name:      "inherit bound ignores model argument",
			bound:     true,
			modelArg:  "override/x",
			wantModel: "fake/parent",
			wantThink: "low",
		},
		{
			name:      "pinned model and thinking",
			bound:     true,
			state:     `{"model":"demo/large","thinking":"high"}`,
			modelArg:  "override/x",
			wantModel: "demo/large",
			wantThink: "high",
		},
		{
			name:      "pinned model inherits thinking",
			bound:     true,
			state:     `{"model":"demo/large"}`,
			modelArg:  "override/x",
			wantModel: "demo/large",
			wantThink: "low",
		},
		{
			name:      "malformed state still inherits",
			bound:     true,
			state:     `{broken`,
			modelArg:  "override/x",
			wantModel: "fake/parent",
			wantThink: "low",
		},
		{
			name:      "unbound falls back to model argument",
			modelArg:  "override/x",
			wantModel: "override/x",
			wantThink: "low",
		},
		{
			name:      "unbound without argument inherits",
			wantModel: "fake/parent",
			wantThink: "low",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, extension := prepareSubagentHarness(t)
			argsFile := filepath.Join(dir, "args.json")
			statePath := filepath.Join(dir, "state.json")
			if tc.bound && tc.state != "" {
				if err := os.WriteFile(statePath, []byte(tc.state), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			boundPath := ""
			if tc.bound {
				boundPath = statePath
			}
			out := runNodeHarness(t, dir, []string{
				"PI_SUBAGENT_TEST_EXTENSION=" + extension,
				"PI_SUBAGENT_TEST_ARGS_FILE=" + argsFile,
				"PI_SUBAGENT_TEST_STATE_PATH=" + boundPath,
				"PI_SUBAGENT_TEST_MODEL_ARG=" + tc.modelArg,
			}, "pi_subagent_model_harness.mjs")

			lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
			var parsed struct {
				Args []string `json:"args"`
			}
			if err := json.Unmarshal(lines[len(lines)-1], &parsed); err != nil {
				t.Fatalf("parse harness output: %v\n%s", err, out)
			}
			if got := flagValue(parsed.Args, "--model"); got != tc.wantModel {
				t.Errorf("--model = %q, want %q (args: %v)", got, tc.wantModel, parsed.Args)
			}
			if got := flagValue(parsed.Args, "--thinking"); got != tc.wantThink {
				t.Errorf("--thinking = %q, want %q (args: %v)", got, tc.wantThink, parsed.Args)
			}
		})
	}
}

func flagValue(args []string, flag string) string {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func TestInstallPiTPSExtensionWritesManagedFile(t *testing.T) {
	env := testHomeEnv(t)
	path, changed, err := InstallPiTPSExtension(env)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if !changed {
		t.Fatal("first install did not report a change")
	}
	want := filepath.Join(envValue(env.Env, "HOME"), ".pi", "agent", "extensions", piTPSFileName)
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read installed file: %v", err)
	}
	if !bytes.Contains(data, []byte(piExtensionMarker)) {
		t.Error("installed file has no managed marker")
	}
	for _, needle := range []string{"process.env.PI_ACP", "acp-gui-tps", "setStatus", "message_start", "elapsedMs", "tokens", "agent_settled"} {
		if !bytes.Contains(data, []byte(needle)) {
			t.Errorf("installed file is missing %q", needle)
		}
	}

	// It coexists with the subagent extension and with a user's own extension.
	if _, _, err := InstallPiSubagentExtension(env); err != nil {
		t.Fatalf("install subagent: %v", err)
	}
	user := filepath.Join(filepath.Dir(path), "tokens-per-second.ts")
	if err := os.WriteFile(user, []byte("// user extension\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := InstallPiTPSExtension(env); err != nil || changed {
		t.Fatalf("reinstall changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), piSubagentFileName)); err != nil {
		t.Errorf("subagent extension disappeared: %v", err)
	}
	if data, err := os.ReadFile(user); err != nil || string(data) != "// user extension\n" {
		t.Errorf("user extension was touched: %q, %v", data, err)
	}
}

func TestPiTPSExtensionHarness(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	harness := filepath.Join(filepath.Dir(file), "testdata", "pi_tps_harness.mjs")
	if _, err := os.Stat(harness); err != nil {
		t.Fatalf("tps harness: %v", err)
	}
	dir := t.TempDir()
	extension := filepath.Join(dir, piTPSFileName)
	if err := os.WriteFile(extension, piTPSSource, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, harness)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PI_TPS_TEST_EXTENSION="+extension)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 77 {
			t.Skipf("node cannot load TypeScript extensions: %s", out)
		}
		t.Fatalf("tps extension harness failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), `"ok":true`) {
		t.Fatalf("tps extension harness did not report success:\n%s", out)
	}
}

func TestPiTPSSourceIsSingleFile(t *testing.T) {
	source := string(piTPSSource)
	if strings.Contains(source, "from \"./") || strings.Contains(source, "from './") {
		t.Error("extension imports a sibling file; -e/discovery loads only this module")
	}
	if !strings.Contains(source, "process.env.PI_ACP") {
		t.Error("extension does not gate on PI_ACP, so a terminal pi would double-load it")
	}
	if !strings.Contains(source, `STATUS_KEY = "`+PiTPSStatusKey+`"`) {
		t.Errorf("extension status key no longer matches PiTPSStatusKey %q", PiTPSStatusKey)
	}
	if strings.Contains(source, `setStatus("tps"`) {
		t.Error("extension uses the shared tps key, colliding with a user's tokens-per-second.ts")
	}
}

func TestPiSubagentSourceIsSingleFile(t *testing.T) {
	source := string(piSubagentSource)
	if strings.Contains(source, "from \"./") || strings.Contains(source, "from './") {
		t.Error("extension imports a sibling file; -e/discovery loads only this module")
	}
	if !strings.Contains(source, "process.env.PI_ACP") {
		t.Error("extension does not gate on PI_ACP, so a terminal pi would load it")
	}
}

// The child pi must stay in the agent's process group: that group is what the
// GUI kills on quit, on a forced stop, and when pi dies on its own.
func TestPiSubagentStaysInAgentProcessGroup(t *testing.T) {
	source := string(piSubagentSource)
	for _, needle := range []string{"detached: true", "detached: process.platform"} {
		if strings.Contains(source, needle) {
			t.Errorf("extension detaches the child pi (%q); the GUI's process-group kill can no longer reach it", needle)
		}
	}
	if !strings.Contains(source, "detached: false") {
		t.Error("extension no longer pins the child pi to the agent's process group")
	}
	if !strings.Contains(source, "collectDescendants") {
		t.Error("cancel path does not walk the child tree, so bash descendants would survive a cancel")
	}
}
