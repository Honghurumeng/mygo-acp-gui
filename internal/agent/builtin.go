package agent

import (
	"fmt"
	"strings"

	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/codexprovider"
)

// BuiltinAgent is the hand-maintained agent table. Adding an agent is a code
// change plus a release, never runtime discovery.
type BuiltinAgent struct {
	ID          string
	Name        string
	InstallHint string
	// Package is the npm package that publishes the installed CLI. It is
	// only used to look up the latest version for a notice; an empty value
	// disables the check. It is not a catalog and is never installed by the
	// app.
	Package string
	// PackageForVersion picks the npm package from the installed CLI version
	// when one agent spans several npm lines. OpenCode publishes 1.x as
	// opencode-ai and 2.x as @opencode/core, so the lookup has to follow the
	// installed major. Nil means the fixed Package.
	PackageForVersion func(version string) string
	// LatestVersionURL is an agent's own plain-text update manifest, used
	// only when Package is empty (CLIs that are not published on npm). A
	// response without a version is reported to the user instead of being
	// ignored, because the endpoint is undocumented (see docs/design/agy.md).
	LatestVersionURL string
	// SharedProcess spawns one agent process and attaches several ACP
	// sessions to it instead of starting a process per conversation. Only set
	// it for agents whose adapter keeps concurrent sessions alive (OpenCode).
	SharedProcess bool
}

// Builtins is the fixed list this app supports.
var Builtins = []BuiltinAgent{
	{
		ID:          PiID,
		Name:        "pi",
		InstallHint: "Install Node.js 22+, pi, and the vendored pi-acp bundle (see docs/design/pi.md).",
		Package:     "@earendil-works/pi-coding-agent",
	},
	{
		ID:          CommandCodeID,
		Name:        "Command Code",
		InstallHint: "Install command-code with Node.js 22+, then run: command-code login",
		Package:     "command-code",
	},
	{
		ID:          CodexID,
		Name:        "Codex",
		InstallHint: "Install Node.js 22+ and the Codex CLI, then run: codex login (see docs/design/codex.md).",
		Package:     "@openai/codex",
	},
	{
		ID:          OpenCodeID,
		Name:        "OpenCode",
		InstallHint: "Install OpenCode, then run: opencode auth login (see docs/design/opencode.md).",
		// OpenCode spans two npm lines: opencode-ai publishes 1.x, and
		// @opencode/core is released in lockstep with the 2.x CLI. The lookup
		// follows the installed major; @opencode/core is the fallback when the
		// version cannot be parsed.
		Package:           "@opencode/core",
		PackageForVersion: openCodeUpdatePackage,
		// opencode acp keeps concurrent sessions in one process, including
		// sessions from different workspaces (see docs/design/multi-session.md).
		SharedProcess: true,
	},
	{
		ID:          AgyID,
		Name:        "Antigravity",
		InstallHint: "Install the Antigravity CLI (agy) from antigravity.google, then run: agy acp --login",
		// agy is not on npm: its own auto-updater answers with one plain-text
		// line naming the stable version. That endpoint is undocumented, so a
		// changed or unreadable answer is shown in the sidebar rather than
		// silently ignored (see docs/design/agy.md).
		LatestVersionURL: "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app",
	},
}

// IsBuiltinID reports whether id belongs to the hand-maintained table.
func IsBuiltinID(id string) bool {
	for _, builtin := range Builtins {
		if builtin.ID == id {
			return true
		}
	}
	return false
}

// LaunchResult is one builtin agent's resolved launch spec or the reason it
// could not be built.
type LaunchResult struct {
	BuiltinAgent
	Spec LaunchSpec
	Err  error
}

// UpdatePackage is the npm package to ask about for this install. It follows
// the installed CLI version when the builtin spans several npm lines and is
// empty when the agent has no update source.
func (r LaunchResult) UpdatePackage() string {
	if r.PackageForVersion != nil {
		if pkg := r.PackageForVersion(strings.TrimSpace(r.Spec.Version)); pkg != "" {
			return pkg
		}
	}
	return r.Package
}

// BuiltinLaunchResults resolves every builtin agent independently. A
// missing or invalid agent does not hide the others.
func BuiltinLaunchResults(resourcesDir string, env Environment, codexProvider *codexprovider.Config, agyProvider *agyprovider.Config) []LaunchResult {
	results := make([]LaunchResult, 0, len(Builtins))
	for _, builtin := range Builtins {
		var spec LaunchSpec
		var err error
		switch builtin.ID {
		case PiID:
			spec, err = PiLaunchSpec(resourcesDir, env)
		case CommandCodeID:
			spec, err = CommandCodeLaunchSpec(env)
		case CodexID:
			spec, err = CodexLaunchSpec(resourcesDir, env, codexProvider)
		case OpenCodeID:
			spec, err = OpenCodeLaunchSpec(env)
		case AgyID:
			spec, err = AgyLaunchSpec(env, agyProvider)
		default:
			err = fmt.Errorf("unknown builtin agent: %s", builtin.ID)
		}
		results = append(results, LaunchResult{BuiltinAgent: builtin, Spec: spec, Err: err})
	}
	return results
}
