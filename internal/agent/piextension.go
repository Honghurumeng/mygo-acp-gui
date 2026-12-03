package agent

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The pi subagent extension ships inside the binary and is written to pi's
// user extensions directory, where pi's normal discovery finds it. That keeps
// the vendored pi-acp bundle unpatched: every `pi --mode rpc` it starts loads
// the file without an `-e` argument. The extension is inert outside the
// adapter because pi-acp exports PI_ACP=1 and a terminal pi does not.
//
//go:embed piextension/acp-gui-subagent.ts
var piSubagentSource []byte

const (
	// piSubagentFileName is the managed file. The prefix keeps it apart from
	// user extensions, and the marker keeps us from overwriting anything the
	// user wrote at the same path.
	piSubagentFileName = "acp-gui-subagent.ts"
	piSubagentMarker   = "managed by ACP GUI"
	piSubagentPrefix   = "acp-gui-subagent"
	piSubagentExt      = ".ts"
)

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

// InstallPiSubagentExtension writes the embedded extension into pi's
// extensions directory and returns its path and whether the installed file
// changed. It is idempotent: an identical file is left untouched, and files
// this app wrote under an older name are removed. A file at the target path
// that we did not write is never replaced.
func InstallPiSubagentExtension(env Environment) (string, bool, error) {
	agentDir, err := PiAgentDir(env)
	if err != nil {
		return "", false, err
	}
	extDir := filepath.Join(agentDir, "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		return "", false, fmt.Errorf("pi extensions dir: %w", err)
	}

	target := filepath.Join(extDir, piSubagentFileName)
	if existing, readErr := os.ReadFile(target); readErr == nil {
		if bytes.Equal(existing, piSubagentSource) {
			removeStalePiSubagentExtensions(extDir, target)
			return target, false, nil
		}
		if !bytes.Contains(existing, []byte(piSubagentMarker)) {
			return "", false, fmt.Errorf("pi extensions: %s exists and is not managed by ACP GUI; leaving it alone", target)
		}
	}

	// Write in the same directory and rename, so pi never loads a half-written
	// module when a session starts while the app is updating the file.
	tmp, err := os.CreateTemp(extDir, "."+piSubagentPrefix+"-*.ts")
	if err != nil {
		return "", false, fmt.Errorf("pi extensions dir: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(piSubagentSource); err != nil {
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

	removeStalePiSubagentExtensions(extDir, target)
	return target, true, nil
}

// removeStalePiSubagentExtensions deletes files this app wrote under an older
// versioned name. Foreign files, even ones that match the prefix, stay: two
// loaded modules would register the same tool twice.
func removeStalePiSubagentExtensions(extDir, keep string) {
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
		if strings.HasPrefix(name, "."+piSubagentPrefix) && strings.HasSuffix(name, piSubagentExt) {
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(extDir, name))
			}
			continue
		}
		if !strings.HasPrefix(name, piSubagentPrefix) || !strings.HasSuffix(name, piSubagentExt) {
			continue
		}
		path := filepath.Join(extDir, name)
		if path == keep {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(data, []byte(piSubagentMarker)) {
			continue
		}
		_ = os.Remove(path)
	}
}
