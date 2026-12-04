package agent

import (
	"fmt"
	"os"
)

// AgyID is the stable id of Google's Antigravity CLI (`agy`).
const AgyID = "agy"

// AgyLaunchSpec builds the launch spec for the user's installed Antigravity
// CLI. `agy acp` starts the agent's ACP v1 server ("Antigravity ACP Server").
//
// agy ships as a self-contained binary (its installer puts it in
// ~/.local/bin), so this spec does not require Node. Credentials come from the
// CLI's own sign-in (Google OAuth, a Gemini API key or ADC); this app only
// shows the login command and never logs in for the user.
func AgyLaunchSpec(env Environment) (LaunchSpec, error) {
	if env.AgyPath == "" {
		return LaunchSpec{}, fmt.Errorf("agy was not found in the login shell PATH")
	}
	baseEnv := env.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	spec := LaunchSpec{
		ID:        AgyID,
		Name:      "Antigravity",
		Command:   env.AgyPath,
		Args:      []string{"acp"},
		Env:       ensurePath(baseEnv, dirsOf(env.AgyPath)...),
		Source:    SourceBuiltin,
		Version:   env.AgyVersion,
		LoginHint: "agy acp --login",
	}
	if err := spec.Validate(); err != nil {
		return LaunchSpec{}, err
	}
	return spec, nil
}
