package agent

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// OpenCodeID is the stable id of the OpenCode CLI agent.
const OpenCodeID = "opencode"

// OpenCodeLaunchSpec builds the launch spec for the user's installed
// OpenCode CLI. `opencode acp` starts the agent's ACP v1 server.
//
// OpenCode ships as a self-contained binary (its own installer puts it in
// ~/.opencode/bin) and as an npm package whose bin is a Node shim, so this
// spec does not require Node: a native install runs on its own, and an npm
// shim finds `node` through the inherited login PATH.
func OpenCodeLaunchSpec(env Environment) (LaunchSpec, error) {
	if env.OpenCodePath == "" {
		return LaunchSpec{}, fmt.Errorf("opencode was not found in the login shell PATH")
	}
	baseEnv := env.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	spec := LaunchSpec{
		ID:        OpenCodeID,
		Name:      "OpenCode",
		Command:   env.OpenCodePath,
		Args:      []string{"acp"},
		Env:       ensurePath(baseEnv, dirsOf(env.OpenCodePath)...),
		Source:    SourceBuiltin,
		Version:   env.OpenCodeVersion,
		LoginHint: "opencode auth login",
	}
	if err := spec.Validate(); err != nil {
		return LaunchSpec{}, err
	}
	return spec, nil
}

// openCodeUpdatePackage picks the npm line that matches the installed CLI.
// OpenCode 0.x/1.x ship as opencode-ai, 2.x as @opencode/core, which is
// released in lockstep with the CLI and therefore carries the same version.
// An empty or unparseable version returns "" so LaunchResult falls back to the
// table's Package.
func openCodeUpdatePackage(version string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "" {
		return ""
	}
	majorText, _, _ := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil {
		return ""
	}
	if major >= 2 {
		return "@opencode/core"
	}
	return "opencode-ai"
}
