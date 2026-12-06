package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/reed/acp-gui/internal/agyprovider"
)

// AgyID is the stable id of Google's Antigravity CLI (`agy`).
const AgyID = "agy"

// AgyLaunchSpec builds the launch spec for the user's installed Antigravity
// CLI. `agy acp` starts the agent's ACP v1 server ("Antigravity ACP Server").
//
// agy ships as a self-contained binary (its installer puts it in
// ~/.local/bin), so this spec does not require Node. Credentials normally come
// from the CLI's own sign-in (Google OAuth, a Gemini API key or ADC); this app
// only shows the login command and never logs in for the user.
//
// An enabled provider starts agy in its gateway mode: the child gets the
// AGY_LLM_GATEWAY_* variables, the ACP session authenticates with the
// "gateway" method, and the model list comes from the endpoint instead of the
// Antigravity catalog. The variables are exported to the child environment
// and, when the generated env file exists and the installed agy accepts the
// flag, also passed with --env-file (see docs/design/agy.md).
func AgyLaunchSpec(env Environment, provider *agyprovider.Config) (LaunchSpec, error) {
	if env.AgyPath == "" {
		return LaunchSpec{}, fmt.Errorf("agy was not found in the login shell PATH")
	}
	baseEnv := env.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	childEnv := ensurePath(baseEnv, dirsOf(env.AgyPath)...)
	args := []string{"acp"}
	authMethod := ""
	if provider != nil {
		variables, err := provider.Variables()
		if err != nil {
			return LaunchSpec{}, fmt.Errorf("agy: custom provider: %w", err)
		}
		for _, variable := range variables {
			childEnv = setEnv(childEnv, variable.Name, variable.Value)
		}
		if len(variables) > 0 {
			authMethod = agyprovider.AuthMethod
		}
		if path := strings.TrimSpace(provider.EnvFilePath); path != "" && len(variables) > 0 && fileExists(path) {
			switch AgyEnvFileMode(env.AgyPath, env.AgyVersion) {
			case EnvFileGlobal:
				args = []string{agyprovider.EnvFileFlag, path, "acp"}
			case EnvFileSubcommand:
				args = []string{"acp", agyprovider.EnvFileFlag, path}
			}
		}
	}
	spec := LaunchSpec{
		ID:         AgyID,
		Name:       "Antigravity",
		Command:    env.AgyPath,
		Args:       args,
		Env:        childEnv,
		Source:     SourceBuiltin,
		Version:    env.AgyVersion,
		LoginHint:  "agy acp --login",
		AuthMethod: authMethod,
	}
	if err := spec.Validate(); err != nil {
		return LaunchSpec{}, err
	}
	return spec, nil
}

// WithAgyGatewayURL points a single launch at its conversation's bridge.
// The launch already contains the provider variables, so drop the shared
// env file to keep it from replacing the conversation-specific URL.
func WithAgyGatewayURL(spec LaunchSpec, gatewayURL string) LaunchSpec {
	spec.Env = setEnv(append([]string(nil), spec.Env...), agyprovider.GatewayURLEnv, gatewayURL)
	spec.Args = []string{"acp"}
	return spec
}

// EnvFileMode says where an agy build accepts the --env-file flag. The flag is
// not in every release (1.5.24 rejects it and exits with its usage), so the
// app asks the installed binary once per version instead of breaking its
// launch by passing an unknown flag.
type EnvFileMode int

const (
	// EnvFileUnsupported means the build has no --env-file flag; the provider
	// variables still reach the child through its environment.
	EnvFileUnsupported EnvFileMode = iota
	// EnvFileGlobal puts the flag before the subcommand:
	// `agy --env-file <path> acp`.
	EnvFileGlobal
	// EnvFileSubcommand puts the flag on the ACP subcommand:
	// `agy acp --env-file <path>`.
	EnvFileSubcommand
)

// agyEnvFileModes caches the help probe per binary and version, so discovery
// and saving the settings panel ask at most twice per installed build.
var agyEnvFileModes sync.Map

// AgyEnvFileMode reports where path accepts --env-file. An empty path or an
// unknown build is EnvFileUnsupported, which keeps the launch unchanged.
func AgyEnvFileMode(path, version string) EnvFileMode {
	path = strings.TrimSpace(path)
	if path == "" {
		return EnvFileUnsupported
	}
	key := path + "\x00" + strings.TrimSpace(version)
	if cached, ok := agyEnvFileModes.Load(key); ok {
		return cached.(EnvFileMode)
	}
	mode := detectAgyEnvFileMode(path)
	agyEnvFileModes.Store(key, mode)
	return mode
}

// detectAgyEnvFileMode asks the CLI's own help screens. The documented form
// puts the flag before the subcommand; a build may also accept it on `acp`.
// Help has to answer within a short budget, and a timeout means unsupported so
// a hanging CLI cannot delay the launch.
func detectAgyEnvFileMode(path string) EnvFileMode {
	if agyHelpMentionsEnvFile(path) {
		return EnvFileGlobal
	}
	if agyHelpMentionsEnvFile(path, "acp") {
		return EnvFileSubcommand
	}
	return EnvFileUnsupported
}

func agyHelpMentionsEnvFile(path string, args ...string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append(args, "--help")...)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return false
	}
	return strings.Contains(string(out), agyprovider.EnvFileFlag)
}
