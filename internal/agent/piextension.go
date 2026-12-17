package agent

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The pi extensions ship inside the binary and are written to pi's user
// extensions directory, where pi's normal discovery finds them. That keeps
// the vendored pi-acp bundle unpatched: every `pi --mode rpc` it starts loads
// the files without an `-e` argument. Both extensions are inert outside the
// adapter because pi-acp exports PI_ACP=1 and a terminal pi does not.
//
//go:embed piextension/acp-gui-subagent.ts
var piSubagentSource []byte

//go:embed piextension/acp-gui-tps.ts
var piTPSSource []byte

const (
	// The managed file names. The prefixes keep them apart from user
	// extensions, and the marker keeps us from overwriting anything the user
	// wrote at the same path.
	piSubagentFileName = "acp-gui-subagent.ts"
	piSubagentPrefix   = "acp-gui-subagent"
	piTPSFileName      = "acp-gui-tps.ts"
	piTPSPrefix        = "acp-gui-tps"
	piExtensionMarker  = "managed by ACP GUI"
	piExtensionExt     = ".ts"
)

// PiTPSStatusKey is the ctx.ui.setStatus key the bundled tokens-per-second
// extension reports through. pi-acp forwards it as the private
// `_meta.piAcp.status` update; the GUI only reads this key. The extension's
// payload is a JSON document described in docs/design/pi-tps.md.
const PiTPSStatusKey = "acp-gui-tps"

// piExtension describes one bundled extension installed into pi's user
// extensions directory.
type piExtension struct {
	fileName string
	prefix   string
	source   []byte
}

// PiSubagentStateEnv names the environment variable that points the installed
// extension at the file holding the composer's subagent model pick. The GUI
// sets it on each conversation's pi process, so two pi chats with different
// picks never read one another's file.
const PiSubagentStateEnv = "PI_ACP_SUBAGENT_STATE"

// PiSubagentState is the document the installed extension reads before it
// starts a child. Model is pi's `provider/id` pattern and Thinking a pi
// thinking level; an absent or empty value means the child inherits that
// setting from the parent.
type PiSubagentState struct {
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

// WritePiSubagentState writes the pick atomically, or removes the file when
// both settings are "inherit the parent". The extension treats a missing file
// as inherit, so an error here only costs the pick; the caller logs it.
func WritePiSubagentState(path, model, thinking string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	state := PiSubagentState{
		Model:    strings.TrimSpace(model),
		Thinking: strings.TrimSpace(thinking),
	}
	if state.Model == "" && state.Thinking == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("pi subagent state: %w", err)
		}
		return nil
	}
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("pi subagent state: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("pi subagent state dir: %w", err)
	}
	// Same directory and rename, so a tool call that reads mid-write sees the
	// previous pick instead of half a JSON document.
	tmp, err := os.CreateTemp(dir, "."+piSubagentPrefix+"-state-*.json")
	if err != nil {
		return fmt.Errorf("pi subagent state: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("pi subagent state: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("pi subagent state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("pi subagent state: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("pi subagent state: %w", err)
	}
	return nil
}

// PiAgentDir is pi's config directory for this environment: the
// PI_CODING_AGENT_DIR override, else $HOME/.pi/agent. The login shell's HOME
// wins over the app's own so discovery and installation agree with what pi
// sees when pi-acp starts it.
func PiAgentDir(env Environment) (string, error) {
	if dir := strings.TrimSpace(envValue(env.Env, "PI_CODING_AGENT_DIR")); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("PI_CODING_AGENT_DIR must be absolute: %q", dir)
		}
		return filepath.Clean(dir), nil
	}
	home := strings.TrimSpace(envValue(env.Env, "HOME"))
	if home == "" {
		resolved, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("pi agent dir: %w", err)
		}
		home = resolved
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("home directory must be absolute: %q", home)
	}
	return filepath.Join(home, ".pi", "agent"), nil
}

// InstallPiSubagentExtension writes the bundled subagent extension into pi's
// extensions directory and returns its path and whether the installed file
// changed. It is idempotent: an identical file is left untouched, and files
// this app wrote under an older name are removed. A file at the target path
// that we did not write is never replaced.
func InstallPiSubagentExtension(env Environment) (string, bool, error) {
	return installPiExtension(env, piExtension{
		fileName: piSubagentFileName,
		prefix:   piSubagentPrefix,
		source:   piSubagentSource,
	})
}

// InstallPiTPSExtension writes the bundled tokens-per-second extension into
// pi's extensions directory. Its idempotency, ownership and stale-file rules
// are the same as InstallPiSubagentExtension; each extension only cleans up
// files under its own prefix.
func InstallPiTPSExtension(env Environment) (string, bool, error) {
	return installPiExtension(env, piExtension{
		fileName: piTPSFileName,
		prefix:   piTPSPrefix,
		source:   piTPSSource,
	})
}

func installPiExtension(env Environment, ext piExtension) (string, bool, error) {
	agentDir, err := PiAgentDir(env)
	if err != nil {
		return "", false, err
	}
	extDir := filepath.Join(agentDir, "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		return "", false, fmt.Errorf("pi extensions dir: %w", err)
	}

	target := filepath.Join(extDir, ext.fileName)
	if existing, readErr := os.ReadFile(target); readErr == nil {
		if bytes.Equal(existing, ext.source) {
			removeStalePiExtensions(extDir, target, ext.prefix)
			return target, false, nil
		}
		if !bytes.Contains(existing, []byte(piExtensionMarker)) {
			return "", false, fmt.Errorf("pi extensions: %s exists and is not managed by ACP GUI; leaving it alone", target)
		}
	}

	// Write in the same directory and rename, so pi never loads a half-written
	// module when a session starts while the app is updating the file.
	tmp, err := os.CreateTemp(extDir, "."+ext.prefix+"-*.ts")
	if err != nil {
		return "", false, fmt.Errorf("pi extensions dir: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(ext.source); err != nil {
		cleanup()
		return "", false, fmt.Errorf("write %s: %w", target, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return "", false, fmt.Errorf("chmod %s: %w", target, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", false, fmt.Errorf("close %s: %w", target, err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return "", false, fmt.Errorf("install %s: %w", target, err)
	}

	removeStalePiExtensions(extDir, target, ext.prefix)
	return target, true, nil
}

// removeStalePiExtensions deletes files this app wrote under an older
// versioned name for one extension prefix. Foreign files, even ones that
// match the prefix, stay: two loaded modules would register the same tool
// twice.
func removeStalePiExtensions(extDir, keep, prefix string) {
	entries, err := os.ReadDir(extDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		// A leftover atomic-write temp file from a crash is ours too. Only
		// remove an old one: a concurrent install may be between CreateTemp
		// and Rename, and deleting its file would make that install fail.
		if strings.HasPrefix(name, "."+prefix) && strings.HasSuffix(name, piExtensionExt) {
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(extDir, name))
			}
			continue
		}
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, piExtensionExt) {
			continue
		}
		path := filepath.Join(extDir, name)
		if path == keep {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(data, []byte(piExtensionMarker)) {
			continue
		}
		_ = os.Remove(path)
	}
}
