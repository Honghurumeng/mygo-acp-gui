package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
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
	if !bytes.Contains(data, []byte(piSubagentMarker)) {
		t.Error("installed file has no managed marker")
	}
	for _, needle := range []string{"PI_ACP", "acp_gui_delegate", "acp:subagents", "subagents:record", "const panelTask = task || CONTINUE_PROMPT", "childModelInfo(requestedModel)", "PI_ACP_SUBAGENT_STATE", "PI_ACP_SUBAGENT_HOME", "pinnedState()", "parseResumeId", "MAX_RESUME_ATTEMPTS", "\"--session-dir\"", "\"--no-session\"", "resumeRequestPath", "attemptForRequest", "RESUME_POLL_MS", "\"session_start\""} {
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
	if err := os.WriteFile(stale, []byte("// "+piSubagentMarker+" v0.4.0\n"), 0o644); err != nil {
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
