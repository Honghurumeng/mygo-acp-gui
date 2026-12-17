package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reed/acp-gui/internal/updatecheck"
)

const (
	defaultShellTimeout = 5 * time.Second
	defaultToolTimeout  = 3 * time.Second
)

// ResolveOptions configures login-shell and explicit path resolution.
type ResolveOptions struct {
	// Shell is the login shell to ask, usually $SHELL. Empty picks zsh,
	// bash or sh.
	Shell string
	// NodePath, PiPath, CommandCodePath, CodexPath, OpenCodePath and
	// AgyPath override the shell's answers. They must be absolute paths.
	NodePath        string
	PiPath          string
	CommandCodePath string
	CodexPath       string
	OpenCodePath    string
	AgyPath         string
	// Env is the base environment. Nil inherits the app's environment.
	Env []string
	// Timeout bounds each shell call. Zero uses 5 seconds.
	Timeout time.Duration
}

// Environment is the resolved login environment plus the tools the builtin
// launch specs need.
type Environment struct {
	Shell              string
	Env                []string
	Path               string
	NodePath           string
	PiPath             string
	CommandCodePath    string
	CodexPath          string
	OpenCodePath       string
	AgyPath            string
	NodeVersion        string
	PiVersion          string
	CommandCodeVersion string
	CodexVersion       string
	OpenCodeVersion    string
	AgyVersion         string
	NodeMajor          int
	Warnings           []string
}

// Summary is a short line for the UI.
func (e Environment) Summary() string {
	if e.NodePath == "" && e.PiPath == "" && e.NodeVersion == "" && e.PiVersion == "" &&
		e.CommandCodePath == "" && e.CommandCodeVersion == "" &&
		e.CodexPath == "" && e.CodexVersion == "" &&
		e.OpenCodePath == "" && e.OpenCodeVersion == "" &&
		e.AgyPath == "" && e.AgyVersion == "" {
		return ""
	}
	var parts []string
	if e.NodePath == "" {
		parts = append(parts, "Node not found")
	} else if e.NodeVersion != "" {
		parts = append(parts, "Node "+e.NodeVersion)
	} else {
		parts = append(parts, "Node "+e.NodePath)
	}
	if e.PiPath == "" {
		parts = append(parts, "pi not found")
	} else if e.PiVersion != "" {
		parts = append(parts, "pi "+e.PiVersion)
	} else {
		parts = append(parts, "pi "+e.PiPath)
	}
	if e.CommandCodePath != "" {
		if e.CommandCodeVersion != "" {
			parts = append(parts, "command-code "+e.CommandCodeVersion)
		} else {
			parts = append(parts, "command-code "+e.CommandCodePath)
		}
	}
	if e.CodexPath != "" {
		if e.CodexVersion != "" {
			parts = append(parts, "codex "+e.CodexVersion)
		} else {
			parts = append(parts, "codex "+e.CodexPath)
		}
	}
	if e.OpenCodePath != "" {
		if e.OpenCodeVersion != "" {
			parts = append(parts, "opencode "+e.OpenCodeVersion)
		} else {
			parts = append(parts, "opencode "+e.OpenCodePath)
		}
	}
	if e.AgyPath != "" {
		if e.AgyVersion != "" {
			parts = append(parts, "agy "+e.AgyVersion)
		} else {
			parts = append(parts, "agy "+e.AgyPath)
		}
	}
	return strings.Join(parts, " · ")
}

// ResolveEnvironment asks the user's login shell for its environment and for
// node/pi/command-code/codex/opencode/agy, so a Finder-launched app sees the
// same PATH as a terminal. The interactive login shell takes priority because
// rc files (common with nvm and custom npm prefixes) can select a different
// installation even when the non-interactive shell finds every tool. Missing
// tools fall back to the non-interactive login shell, then common install
// locations. Explicit absolute overrides win.
func ResolveEnvironment(ctx context.Context, opts ResolveOptions) Environment {
	base := append([]string(nil), opts.Env...)
	if base == nil {
		base = os.Environ()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultShellTimeout
	}

	env := Environment{Env: base}
	if runtime.GOOS == "windows" {
		env.Path = envValue(base, "PATH")
		env.NodePath = findExecutable("node", env.Path)
		env.PiPath = findExecutable("pi", env.Path)
		env.CommandCodePath = findExecutable("command-code", env.Path)
		env.CodexPath = findExecutable("codex", env.Path)
		env.OpenCodePath = findExecutable("opencode", env.Path)
		env.AgyPath = findExecutable("agy", env.Path)
	} else {
		shell, warning := resolveShell(opts.Shell)
		env.Shell = shell
		if warning != "" {
			env.Warnings = append(env.Warnings, warning)
		}
		if shell != "" {
			result := shellEnvDump(ctx, shell, base, timeout, "-ilc")
			if result.node == "" || result.pi == "" || result.commandCode == "" || result.codex == "" || result.openCode == "" || result.agy == "" {
				// Interactive startup may fail without a terminal. Only fill
				// missing paths; keep the terminal's environment when available.
				alt := shellEnvDump(ctx, shell, base, timeout, "-lc")
				if result.node == "" {
					result.node = alt.node
				}
				if result.pi == "" {
					result.pi = alt.pi
				}
				if result.commandCode == "" {
					result.commandCode = alt.commandCode
				}
				if result.codex == "" {
					result.codex = alt.codex
				}
				if result.openCode == "" {
					result.openCode = alt.openCode
				}
				if result.agy == "" {
					result.agy = alt.agy
				}
				if result.env == nil && alt.env != nil {
					result.env = alt.env
					result.warning = alt.warning
				}
			}
			if result.env != nil {
				env.Env = result.env
			}
			if result.warning != "" {
				env.Warnings = append(env.Warnings, result.warning)
			}
			env.NodePath = result.node
			env.PiPath = result.pi
			env.CommandCodePath = result.commandCode
			env.CodexPath = result.codex
			env.OpenCodePath = result.openCode
			env.AgyPath = result.agy
		}
		env.Path = envValue(env.Env, "PATH")
		if env.NodePath == "" {
			env.NodePath = fallbackTool(ctx, "node", env.Env)
		}
		if env.PiPath == "" {
			env.PiPath = fallbackTool(ctx, "pi", env.Env)
		}
		if env.CommandCodePath == "" {
			env.CommandCodePath = fallbackTool(ctx, "command-code", env.Env)
		}
		if env.CodexPath == "" {
			env.CodexPath = fallbackTool(ctx, "codex", env.Env)
		}
		if env.OpenCodePath == "" {
			env.OpenCodePath = fallbackTool(ctx, "opencode", env.Env)
		}
		if env.AgyPath == "" {
			env.AgyPath = fallbackTool(ctx, "agy", env.Env)
		}
	}

	if opts.NodePath != "" {
		path, err := absoluteExecutable(opts.NodePath, "node")
		if err != nil {
			warning := err.Error()
			if env.NodePath != "" {
				warning += "; using " + env.NodePath
			}
			env.Warnings = append(env.Warnings, warning)
		} else {
			env.NodePath = path
		}
	}
	if opts.PiPath != "" {
		path, err := absoluteExecutable(opts.PiPath, "pi")
		if err != nil {
			warning := err.Error()
			if env.PiPath != "" {
				warning += "; using " + env.PiPath
			}
			env.Warnings = append(env.Warnings, warning)
		} else {
			env.PiPath = path
		}
	}
	commandCodePinned := false
	if opts.CommandCodePath != "" {
		path, err := absoluteExecutable(opts.CommandCodePath, "command-code")
		if err != nil {
			warning := err.Error()
			if env.CommandCodePath != "" {
				warning += "; using " + env.CommandCodePath
			}
			env.Warnings = append(env.Warnings, warning)
		} else {
			env.CommandCodePath = path
			commandCodePinned = true
		}
	}
	if opts.CodexPath != "" {
		path, err := absoluteExecutable(opts.CodexPath, "codex")
		if err != nil {
			warning := err.Error()
			if env.CodexPath != "" {
				warning += "; using " + env.CodexPath
			}
			env.Warnings = append(env.Warnings, warning)
		} else {
			env.CodexPath = path
		}
	}
	if opts.OpenCodePath != "" {
		path, err := absoluteExecutable(opts.OpenCodePath, "opencode")
		if err != nil {
			warning := err.Error()
			if env.OpenCodePath != "" {
				warning += "; using " + env.OpenCodePath
			}
			env.Warnings = append(env.Warnings, warning)
		} else {
			env.OpenCodePath = path
		}
	}
	if opts.AgyPath != "" {
		path, err := absoluteExecutable(opts.AgyPath, "agy")
		if err != nil {
			warning := err.Error()
			if env.AgyPath != "" {
				warning += "; using " + env.AgyPath
			}
			env.Warnings = append(env.Warnings, warning)
		} else {
			env.AgyPath = path
		}
	}

	commandCodePaths := commandCodeCandidatePaths(env, commandCodePinned)

	env.Env = ensurePath(env.Env, dirsOf(env.NodePath, env.PiPath, env.CommandCodePath, env.CodexPath, env.OpenCodePath, env.AgyPath)...)
	env.Path = envValue(env.Env, "PATH")

	// The version probes are independent, so they run together: discovery
	// waits for the slowest CLI instead of the sum, and a CLI that answers
	// last can no longer lose its version because the earlier ones used up
	// the shared discovery deadline. Results and warnings are applied after
	// every probe finished, in table order, so the UI text stays stable.
	type versionProbe struct {
		label string
		paths []string
		apply func(path, version string)
	}
	probes := make([]versionProbe, 0, 6)
	if env.NodePath != "" {
		probes = append(probes, versionProbe{"node", []string{env.NodePath}, func(_, version string) {
			env.NodeVersion = version
			env.NodeMajor = majorVersion(version)
		}})
	}
	if env.PiPath != "" {
		probes = append(probes, versionProbe{"pi", []string{env.PiPath}, func(_, version string) {
			env.PiVersion = version
		}})
	}
	if len(commandCodePaths) > 0 {
		probes = append(probes, versionProbe{"command-code", commandCodePaths, func(path, version string) {
			env.CommandCodePath = path
			env.CommandCodeVersion = version
		}})
	}
	if env.CodexPath != "" {
		probes = append(probes, versionProbe{"codex", []string{env.CodexPath}, func(_, version string) {
			env.CodexVersion = codexVersion(version)
		}})
	}
	if env.OpenCodePath != "" {
		probes = append(probes, versionProbe{"opencode", []string{env.OpenCodePath}, func(_, version string) {
			env.OpenCodeVersion = openCodeVersion(version)
		}})
	}
	if env.AgyPath != "" {
		probes = append(probes, versionProbe{"agy", []string{env.AgyPath}, func(_, version string) {
			env.AgyVersion = agyVersion(version)
		}})
	}
	outcomes := make([]probeOutcome, len(probes))
	var wg sync.WaitGroup
	for i := range probes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			outcomes[i] = probeVersions(ctx, probes[i].paths, env.Env)
		}(i)
	}
	wg.Wait()
	for i, probe := range probes {
		if outcomes[i].err != nil {
			env.Warnings = append(env.Warnings, probe.label+" --version: "+outcomes[i].err.Error())
			continue
		}
		probe.apply(outcomes[i].path, outcomes[i].version)
	}
	return env
}

// commandCodeCandidatePaths returns the command-code executables worth
// probing. The official package installs both "command-code" and
// "commandcode" bin aliases, and a machine can have copies in several
// prefixes (Homebrew, npm/nvm global). Scanning every PATH directory finds
// them; unique resolved targets and shell/PATH order keep ties stable. An
// explicit path override is used alone and never replaced.
func commandCodeCandidatePaths(env Environment, pinned bool) []string {
	if pinned {
		if env.CommandCodePath == "" {
			return nil
		}
		return []string{env.CommandCodePath}
	}
	var paths []string
	seen := make(map[string]bool)
	add := func(candidate string) {
		if candidate == "" {
			return
		}
		if err := checkExecutable(candidate); err != nil {
			return
		}
		key, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			key = candidate
		}
		key = filepath.Clean(key)
		if seen[key] {
			return
		}
		seen[key] = true
		paths = append(paths, filepath.Clean(candidate))
	}
	add(env.CommandCodePath)
	for _, dir := range filepath.SplitList(env.Path) {
		if dir == "" {
			continue
		}
		for _, name := range []string{"command-code", "commandcode"} {
			for _, candidate := range executableNames(dir, name) {
				add(candidate)
			}
		}
	}
	return paths
}

// probeOutcome is the version answer for the selected executable path.
// When several candidates are probed, the highest valid semver wins and the
// first path keeps the tie for equal or unparseable versions.
type probeOutcome struct {
	path    string
	version string
	err     error
}

func probeVersions(ctx context.Context, paths []string, env []string) probeOutcome {
	if len(paths) == 0 {
		return probeOutcome{err: errors.New("no executable")}
	}
	if len(paths) == 1 {
		version, err := toolVersion(ctx, paths[0], env)
		return probeOutcome{path: paths[0], version: version, err: err}
	}
	outcomes := make([]probeOutcome, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Add(1)
		go func(i int, path string) {
			defer wg.Done()
			version, err := toolVersion(ctx, path, env)
			outcomes[i] = probeOutcome{path: path, version: version, err: err}
		}(i, path)
	}
	wg.Wait()
	best := -1
	bestValid := false
	for i, outcome := range outcomes {
		if outcome.err != nil {
			continue
		}
		valid := updatecheck.ValidVersion(outcome.version)
		if best < 0 {
			best, bestValid = i, valid
			continue
		}
		switch {
		case valid && !bestValid:
			best, bestValid = i, true
		case valid && bestValid && updatecheck.CompareVersions(outcome.version, outcomes[best].version) > 0:
			best = i
		}
	}
	if best >= 0 {
		return outcomes[best]
	}
	return outcomes[0]
}

func resolveShell(requested string) (shell, warning string) {
	shell = requested
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		for _, candidate := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
			if fileExists(candidate) {
				shell = candidate
				break
			}
		}
	}
	if shell == "" {
		return "", "no login shell found"
	}
	if !filepath.IsAbs(shell) {
		if path, err := exec.LookPath(shell); err == nil {
			shell = path
		} else {
			return shell, fmt.Sprintf("login shell %q: %v", shell, err)
		}
	}
	if err := checkExecutable(shell); err != nil {
		return shell, "login shell: " + err.Error()
	}
	return shell, ""
}

type shellDump struct {
	env         []string
	node        string
	pi          string
	commandCode string
	codex       string
	openCode    string
	agy         string
	warning     string
}

// shellEnvDump dumps the shell's environment as NUL-separated entries, then
// asks command -v where node, pi, command-code, codex, opencode and agy are.
// The dump goes to a temporary file so that noisy shell startup scripts cannot
// corrupt it.
func shellEnvDump(ctx context.Context, shell string, base []string, timeout time.Duration, flags ...string) shellDump {
	f, err := os.CreateTemp("", "acp-gui-env-*")
	if err != nil {
		return shellDump{warning: "environment: " + err.Error()}
	}
	name := f.Name()
	_ = f.Close()
	defer os.Remove(name)

	script := `env -0 > "$ACP_GUI_ENV_FILE"
printf '\001NODE=%s\0' "$(command -v node 2>/dev/null)" >> "$ACP_GUI_ENV_FILE"
printf '\001PI=%s\0' "$(command -v pi 2>/dev/null)" >> "$ACP_GUI_ENV_FILE"
printf '\001COMMAND_CODE=%s\0' "$(command -v command-code 2>/dev/null)" >> "$ACP_GUI_ENV_FILE"
printf '\001CODEX=%s\0' "$(command -v codex 2>/dev/null)" >> "$ACP_GUI_ENV_FILE"
printf '\001OPENCODE=%s\0' "$(command -v opencode 2>/dev/null)" >> "$ACP_GUI_ENV_FILE"
printf '\001AGY=%s\0' "$(command -v agy 2>/dev/null)" >> "$ACP_GUI_ENV_FILE"
`
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := append(append([]string(nil), flags...), script)
	cmd := exec.CommandContext(runCtx, shell, args...)
	cmd.Env = append(append([]string(nil), base...), "ACP_GUI_ENV_FILE="+name)
	runErr := cmd.Run()

	data, readErr := os.ReadFile(name)
	if readErr != nil || len(data) == 0 {
		msg := "login shell produced no environment"
		if runErr != nil {
			msg += ": " + runErr.Error()
		}
		return shellDump{warning: msg}
	}
	env, node, pi, commandCode, codex, openCode, agy := parseEnvDump(data)
	result := shellDump{env: env, node: node, pi: pi, commandCode: commandCode, codex: codex, openCode: openCode, agy: agy}
	if runCtx.Err() != nil {
		result.warning = "login shell timed out"
	}
	if len(env) == 0 {
		result.warning = "login shell produced no environment entries"
	}
	return result
}

// parseEnvDump reads the NUL-separated output. Entries starting with 0x01
// are our markers; everything else is an environment entry. Shell startup
// noise before the first NUL would be ignored safely.
func parseEnvDump(data []byte) (env []string, node, pi, commandCode, codex, openCode, agy string) {
	const marker = 0x01
	for _, entry := range bytes.Split(data, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		if entry[0] == marker {
			key, value, ok := bytes.Cut(entry[1:], []byte("="))
			if !ok {
				continue
			}
			switch string(key) {
			case "NODE":
				node = string(value)
			case "PI":
				pi = string(value)
			case "COMMAND_CODE":
				commandCode = string(value)
			case "CODEX":
				codex = string(value)
			case "OPENCODE":
				openCode = string(value)
			case "AGY":
				agy = string(value)
			}
			continue
		}
		if bytes.IndexByte(entry, '=') <= 0 {
			continue
		}
		text := string(entry)
		if strings.HasPrefix(text, "ACP_GUI_ENV_FILE=") {
			continue
		}
		env = append(env, text)
	}
	return env, absoluteOrEmpty(node), absoluteOrEmpty(pi), absoluteOrEmpty(commandCode), absoluteOrEmpty(codex), absoluteOrEmpty(openCode), absoluteOrEmpty(agy)
}

func absoluteOrEmpty(path string) string {
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Clean(path)
}

func absoluteExecutable(path, name string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s path must be absolute: %q", name, path)
	}
	if err := checkExecutable(path); err != nil {
		return "", fmt.Errorf("%s path: %w", name, err)
	}
	return filepath.Clean(path), nil
}

func toolVersion(ctx context.Context, path string, env []string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, defaultToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, path, "--version")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	if line == "" {
		return "", errors.New("empty version output")
	}
	return line, nil
}

// codexVersion trims the CLI's "codex-cli " prefix. The UI and sidebar
// version labels show a plain semver like the other agents.
func codexVersion(version string) string {
	fields := strings.Fields(strings.TrimSpace(version))
	if len(fields) > 1 {
		return fields[len(fields)-1]
	}
	if len(fields) == 1 {
		return fields[0]
	}
	return strings.TrimSpace(version)
}

// agyVersion keeps the CLI's bare semver. It only trims a leading "v" and an
// "agy " prefix should a build start printing one.
func agyVersion(version string) string {
	fields := strings.Fields(strings.TrimSpace(version))
	if len(fields) == 0 {
		return ""
	}
	value := strings.TrimSpace(strings.TrimPrefix(fields[len(fields)-1], "agy"))
	return strings.TrimPrefix(strings.TrimPrefix(value, "v"), "V")
}

// openCodeVersion trims the "opencode " prefix and a leading "v" so the
// sidebar shows "v2.4.3" rather than "vopencode v2.4.3". Older builds print a
// bare version, newer ones prefix the product name.
func openCodeVersion(version string) string {
	fields := strings.Fields(strings.TrimSpace(version))
	if len(fields) == 0 {
		return ""
	}
	value := fields[len(fields)-1]
	value = strings.TrimSpace(strings.TrimPrefix(value, "opencode"))
	return strings.TrimPrefix(strings.TrimPrefix(value, "v"), "V")
}

func majorVersion(version string) int {
	version = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(version), "v"))
	if i := strings.IndexAny(version, ".-+ "); i >= 0 {
		version = version[:i]
	}
	n, _ := strconv.Atoi(version)
	return n
}

// fallbackTool looks in the shell PATH, npm's global bin and the locations
// package managers commonly use when their PATH setup is only interactive.
func fallbackTool(ctx context.Context, name string, env []string) string {
	if path := findExecutable(name, envValue(env, "PATH")); path != "" {
		return path
	}
	home := envValue(env, "HOME")
	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".codex", "bin"),
			filepath.Join(home, ".opencode", "bin"),
			filepath.Join(home, "Library", "pnpm"),
			filepath.Join(home, ".local", "share", "pnpm"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".asdf", "shims"),
		)
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	if name == "pi" || name == "command-code" || name == "codex" {
		if bin := npmGlobalBin(ctx, env); bin != "" {
			dirs = append([]string{bin}, dirs...)
		}
	}
	for _, dir := range dirs {
		for _, candidate := range executableNames(dir, name) {
			if err := checkExecutable(candidate); err == nil {
				return filepath.Clean(candidate)
			}
		}
	}
	return ""
}

func npmGlobalBin(ctx context.Context, env []string) string {
	npm := findExecutable("npm", envValue(env, "PATH"))
	if npm == "" {
		return ""
	}
	runCtx, cancel := context.WithTimeout(ctx, defaultToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, npm, "prefix", "-g")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	prefix := strings.TrimSpace(string(out))
	if prefix == "" || !filepath.IsAbs(prefix) {
		return ""
	}
	if runtime.GOOS == "windows" {
		return prefix
	}
	return filepath.Join(prefix, "bin")
}

func executableNames(dir, name string) []string {
	if runtime.GOOS != "windows" {
		return []string{filepath.Join(dir, name)}
	}
	return []string{
		filepath.Join(dir, name+".exe"),
		filepath.Join(dir, name+".cmd"),
		filepath.Join(dir, name+".bat"),
		filepath.Join(dir, name),
	}
}

func findExecutable(name, path string) string {
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		for _, candidate := range executableNames(dir, name) {
			if err := checkExecutable(candidate); err == nil {
				return filepath.Clean(candidate)
			}
		}
	}
	return ""
}

func envValue(env []string, key string) string {
	prefix := key + "="
	value := ""
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			value = entry[len(prefix):]
		}
	}
	return value
}

// ensurePath prepends dirs that are not already in PATH, preserving all
// other environment entries. dirsOf skips empty entries.
func ensurePath(env []string, dirs ...string) []string {
	path := envValue(env, "PATH")
	current := filepath.SplitList(path)
	seen := make(map[string]bool, len(current)+len(dirs))
	for _, dir := range current {
		seen[dir] = true
	}
	var add []string
	for _, dir := range dirs {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		add = append(add, dir)
	}
	if len(add) == 0 {
		return env
	}
	if len(current) > 0 {
		add = append(add, current...)
	}
	return setEnv(env, "PATH", strings.Join(add, string(os.PathListSeparator)))
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}

func dirsOf(paths ...string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if path != "" {
			out = append(out, filepath.Dir(path))
		}
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
