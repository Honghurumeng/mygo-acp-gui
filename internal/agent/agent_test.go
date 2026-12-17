package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/reed/acp-gui/internal/agyprovider"
)

func TestValidateWorkspace(t *testing.T) {
	dir := t.TempDir()
	got, err := ValidateWorkspace(dir)
	if err != nil {
		t.Fatalf("valid workspace: %v", err)
	}
	if got != filepath.Clean(dir) {
		t.Errorf("workspace = %q, want %q", got, filepath.Clean(dir))
	}

	if _, err := ValidateWorkspace("relative/dir"); err == nil {
		t.Error("relative workspace was accepted")
	}
	if _, err := ValidateWorkspace(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing workspace was accepted")
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateWorkspace(file); err == nil {
		t.Error("file workspace was accepted")
	}
}

func TestPiLaunchSpec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	root := t.TempDir()
	bundleDir := filepath.Join(root, "agents", "pi-acp")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(bundleDir, "pi-acp.bundle.mjs")
	if err := os.WriteFile(bundle, []byte("// bundle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "VERSION"), []byte("0.4.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	node := fakeExecutable(t, bin, "node")
	pi := fakeExecutable(t, bin, "pi")
	env := Environment{
		Env:         []string{"PATH=/usr/bin:/bin"},
		NodePath:    node,
		PiPath:      pi,
		NodeMajor:   22,
		NodeVersion: "v22.20.0",
		PiVersion:   "1.5.2",
	}

	spec, err := PiLaunchSpec(root, env)
	if err != nil {
		t.Fatalf("PiLaunchSpec: %v", err)
	}
	if spec.Command != node {
		t.Errorf("command = %q, want %q", spec.Command, node)
	}
	if len(spec.Args) != 1 || spec.Args[0] != bundle {
		t.Errorf("args = %q, want the bundle", spec.Args)
	}
	if spec.Version != "1.5.2" {
		t.Errorf("version = %q, want the pi CLI version", spec.Version)
	}
	path := envValue(spec.Env, "PATH")
	for _, dir := range []string{bin, filepath.Dir(node), filepath.Dir(pi)} {
		if !strings.Contains(path, dir) {
			t.Errorf("PATH %q does not contain %q", path, dir)
		}
	}

	env.NodeMajor = 20
	if _, err := PiLaunchSpec(root, env); err == nil {
		t.Error("old Node was accepted")
	}
	env.NodeMajor = 22
	env.PiPath = ""
	if _, err := PiLaunchSpec(root, env); err == nil {
		t.Error("missing pi was accepted")
	}
}

func TestCodexLaunchSpec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	root := t.TempDir()
	bundleDir := filepath.Join(root, "agents", "codex-acp")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(bundleDir, "codex-acp.bundle.mjs")
	if err := os.WriteFile(bundle, []byte("// bundle\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	node := fakeExecutable(t, bin, "node")
	codex := fakeExecutable(t, bin, "codex")
	env := Environment{
		Env:          []string{"PATH=/usr/bin:/bin"},
		NodePath:     node,
		CodexPath:    codex,
		NodeMajor:    22,
		NodeVersion:  "v22.20.0",
		CodexVersion: "0.169.0",
	}

	spec, err := CodexLaunchSpec(root, env)
	if err != nil {
		t.Fatalf("CodexLaunchSpec: %v", err)
	}
	if spec.ID != CodexID || spec.Name != "Codex" {
		t.Errorf("spec = %+v", spec)
	}
	if spec.Command != node {
		t.Errorf("command = %q, want %q", spec.Command, node)
	}
	if len(spec.Args) != 1 || spec.Args[0] != bundle {
		t.Errorf("args = %q, want the bundle", spec.Args)
	}
	if spec.Source != SourceVendored || spec.Version != "0.169.0" {
		t.Errorf("source/version = %q / %q", spec.Source, spec.Version)
	}
	if spec.LoginHint != "codex login" {
		t.Errorf("login hint = %q", spec.LoginHint)
	}
	if got := envValue(spec.Env, "CODEX_PATH"); got != codex {
		t.Errorf("CODEX_PATH = %q, want %q", got, codex)
	}
	path := envValue(spec.Env, "PATH")
	for _, dir := range []string{bin, filepath.Dir(node), filepath.Dir(codex)} {
		if !strings.Contains(path, dir) {
			t.Errorf("PATH %q does not contain %q", path, dir)
		}
	}

	env.NodeMajor = 20
	if _, err := CodexLaunchSpec(root, env); err == nil {
		t.Error("old Node was accepted")
	}
	env.NodeMajor = 22
	env.CodexPath = ""
	if _, err := CodexLaunchSpec(root, env); err == nil {
		t.Error("missing Codex CLI was accepted")
	}
}

func TestCommandCodeLaunchSpec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	commandCode := fakeExecutable(t, bin, "command-code")
	env := Environment{
		Env:                []string{"PATH=/usr/bin:/bin"},
		NodePath:           fakeExecutable(t, bin, "node"),
		NodeMajor:          22,
		CommandCodePath:    commandCode,
		CommandCodeVersion: "1.88.5",
	}

	spec, err := CommandCodeLaunchSpec(env)
	if err != nil {
		t.Fatalf("CommandCodeLaunchSpec: %v", err)
	}
	if spec.ID != CommandCodeID {
		t.Errorf("id = %q", spec.ID)
	}
	if spec.Name != "Command Code" {
		t.Errorf("name = %q", spec.Name)
	}
	if spec.Command != commandCode {
		t.Errorf("command = %q, want %q", spec.Command, commandCode)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "acp" {
		t.Errorf("args = %q, want [acp]", spec.Args)
	}
	if spec.Source != SourceBuiltin {
		t.Errorf("source = %q", spec.Source)
	}
	if spec.Version != "1.88.5" {
		t.Errorf("version = %q", spec.Version)
	}
	if spec.LoginHint != "command-code login" {
		t.Errorf("login hint = %q", spec.LoginHint)
	}
	if !strings.Contains(envValue(spec.Env, "PATH"), bin) {
		t.Errorf("PATH %q does not contain %q", envValue(spec.Env, "PATH"), bin)
	}

	env.CommandCodePath = ""
	if _, err := CommandCodeLaunchSpec(env); err == nil {
		t.Error("missing command-code was accepted")
	}
}

func TestOpenCodeLaunchSpec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	openCode := fakeExecutable(t, bin, "opencode")
	// No Node in this environment: a self-contained OpenCode binary must
	// launch on its own.
	env := Environment{
		Env:             []string{"PATH=/usr/bin:/bin"},
		OpenCodePath:    openCode,
		OpenCodeVersion: "2.2.5",
	}

	spec, err := OpenCodeLaunchSpec(env)
	if err != nil {
		t.Fatalf("OpenCodeLaunchSpec: %v", err)
	}
	if spec.ID != OpenCodeID {
		t.Errorf("id = %q", spec.ID)
	}
	if spec.Name != "OpenCode" {
		t.Errorf("name = %q", spec.Name)
	}
	if spec.Command != openCode {
		t.Errorf("command = %q, want %q", spec.Command, openCode)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "acp" {
		t.Errorf("args = %q, want [acp]", spec.Args)
	}
	if spec.Source != SourceBuiltin {
		t.Errorf("source = %q", spec.Source)
	}
	if spec.Version != "2.2.5" {
		t.Errorf("version = %q", spec.Version)
	}
	if spec.LoginHint != "opencode auth login" {
		t.Errorf("login hint = %q", spec.LoginHint)
	}
	if !strings.Contains(envValue(spec.Env, "PATH"), bin) {
		t.Errorf("PATH %q does not contain %q", envValue(spec.Env, "PATH"), bin)
	}

	env.OpenCodePath = ""
	if _, err := OpenCodeLaunchSpec(env); err == nil {
		t.Error("missing opencode was accepted")
	}
}

func TestAgyLaunchSpec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	agy := fakeExecutable(t, bin, "agy")
	// No Node in this environment: agy is a self-contained binary.
	env := Environment{
		Env:        []string{"PATH=/usr/bin:/bin"},
		AgyPath:    agy,
		AgyVersion: "1.5.22",
	}

	spec, err := AgyLaunchSpec(env, nil)
	if err != nil {
		t.Fatalf("AgyLaunchSpec: %v", err)
	}
	if spec.ID != AgyID {
		t.Errorf("id = %q", spec.ID)
	}
	if spec.Name != "Antigravity" {
		t.Errorf("name = %q", spec.Name)
	}
	if spec.Command != agy {
		t.Errorf("command = %q, want %q", spec.Command, agy)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "acp" {
		t.Errorf("args = %q, want [acp]", spec.Args)
	}
	if spec.Source != SourceBuiltin {
		t.Errorf("source = %q", spec.Source)
	}
	if spec.Version != "1.5.22" {
		t.Errorf("version = %q", spec.Version)
	}
	if spec.LoginHint != "agy acp --login" {
		t.Errorf("login hint = %q", spec.LoginHint)
	}
	if !strings.Contains(envValue(spec.Env, "PATH"), bin) {
		t.Errorf("PATH %q does not contain %q", envValue(spec.Env, "PATH"), bin)
	}

	env.AgyPath = ""
	if _, err := AgyLaunchSpec(env, nil); err == nil {
		t.Error("missing agy was accepted")
	}
}

func TestAgyLaunchSpecProvider(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	agy := fakeExecutable(t, bin, "agy")
	envFile := filepath.Join(t.TempDir(), agyprovider.EnvFileName)
	if err := os.WriteFile(envFile, []byte("AGY_ACP_ENABLE_GATEWAY_AUTH=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := &agyprovider.Config{
		Enabled:     true,
		BaseURL:     "https://api.example.com/v1beta",
		APIKey:      "key-123",
		Headers:     "x-api-key: abc",
		EnvFilePath: envFile,
	}
	env := Environment{
		Env:        []string{"PATH=/usr/bin:/bin"},
		AgyPath:    agy,
		AgyVersion: "1.5.24",
	}

	// The build behind this fake has no --env-file flag: the variables still
	// reach the child, and the session authenticates with the gateway method.
	spec, err := AgyLaunchSpec(env, provider)
	if err != nil {
		t.Fatalf("AgyLaunchSpec: %v", err)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "acp" {
		t.Errorf("args = %q, want [acp]", spec.Args)
	}
	if spec.AuthMethod != agyprovider.AuthMethod {
		t.Errorf("auth method = %q, want %q", spec.AuthMethod, agyprovider.AuthMethod)
	}
	for key, want := range map[string]string{
		agyprovider.GatewayAuthEnv:   "1",
		agyprovider.GatewayURLEnv:    "https://api.example.com/v1beta",
		agyprovider.GatewayAPIKeyEnv: "key-123",
	} {
		if got := envValue(spec.Env, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if got := envValue(spec.Env, agyprovider.GatewayHeadersEnv); !strings.Contains(got, `"x-api-key":"abc"`) {
		t.Errorf("%s = %q", agyprovider.GatewayHeadersEnv, got)
	}
	if strings.Contains(spec.CommandLine(), "key-123") {
		t.Errorf("API key leaked into the command line: %s", spec.CommandLine())
	}

	// A build that lists the flag on its own help screen gets it before the
	// subcommand, the form the CLI documentation shows.
	global := writeAgyHelpScript(t, "#!/bin/sh\nif [ \"$1\" = \"--help\" ]; then echo \"  --env-file string  Load an .env file\"; else echo usage; fi\n")
	env.AgyPath = global
	spec, err = AgyLaunchSpec(env, provider)
	if err != nil {
		t.Fatalf("AgyLaunchSpec(global): %v", err)
	}
	want := []string{agyprovider.EnvFileFlag, envFile, "acp"}
	if strings.Join(spec.Args, " ") != strings.Join(want, " ") {
		t.Errorf("global args = %q, want %q", spec.Args, want)
	}

	// A build that lists it only on `agy acp --help` gets it after `acp`.
	subcommand := writeAgyHelpScript(t, "#!/bin/sh\nif [ \"$1\" = \"acp\" ] && [ \"$2\" = \"--help\" ]; then echo \"  --env-file string  Load an .env file\"; else echo usage; fi\n")
	env.AgyPath = subcommand
	spec, err = AgyLaunchSpec(env, provider)
	if err != nil {
		t.Fatalf("AgyLaunchSpec(subcommand): %v", err)
	}
	want = []string{"acp", agyprovider.EnvFileFlag, envFile}
	if strings.Join(spec.Args, " ") != strings.Join(want, " ") {
		t.Errorf("subcommand args = %q, want %q", spec.Args, want)
	}

	// A missing generated file is not passed, even on a supporting build.
	provider.EnvFilePath = filepath.Join(t.TempDir(), "missing.env")
	spec, err = AgyLaunchSpec(env, provider)
	if err != nil {
		t.Fatalf("AgyLaunchSpec(missing): %v", err)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "acp" {
		t.Errorf("missing env file args = %q, want [acp]", spec.Args)
	}

	// A disabled provider changes nothing.
	spec, err = AgyLaunchSpec(env, &agyprovider.Config{Enabled: false, BaseURL: "https://api.example.com"})
	if err != nil {
		t.Fatalf("AgyLaunchSpec(disabled): %v", err)
	}
	if got := envValue(spec.Env, agyprovider.GatewayAuthEnv); got != "" {
		t.Errorf("disabled provider exported %s=%q", agyprovider.GatewayAuthEnv, got)
	}
	if spec.AuthMethod != "" {
		t.Errorf("disabled provider set auth method %q", spec.AuthMethod)
	}
}

func writeAgyHelpScript(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAgyVersion(t *testing.T) {
	cases := map[string]string{
		"1.5.22":     "1.5.22",
		"v1.5.22":    "1.5.22",
		"agy 1.5.22": "1.5.22",
		"  1.5.22 ":  "1.5.22",
		"":           "",
	}
	for input, want := range cases {
		if got := agyVersion(input); got != want {
			t.Errorf("agyVersion(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestOpenCodeVersion(t *testing.T) {
	cases := map[string]string{
		"2.2.5":           "2.2.5",
		"v2.4.3":          "2.4.3",
		"opencode v2.4.3": "2.4.3",
		"opencode 2.4.3":  "2.4.3",
		"  2.4.3 ":        "2.4.3",
		"":                "",
	}
	for input, want := range cases {
		if got := openCodeVersion(input); got != want {
			t.Errorf("openCodeVersion(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestOpenCodeUpdatePackage(t *testing.T) {
	cases := map[string]string{
		"1.19.6": "opencode-ai",
		"1.0.0":  "opencode-ai",
		"0.9.3":  "opencode-ai",
		"2.0.0":  "@opencode/core",
		"2.4.3":  "@opencode/core",
		"3.1.0":  "@opencode/core",
		"v2.4.3": "@opencode/core",
		// Unknown versions keep the table's current package.
		"":        "",
		"nightly": "",
	}
	for input, want := range cases {
		if got := openCodeUpdatePackage(input); got != want {
			t.Errorf("openCodeUpdatePackage(%q) = %q, want %q", input, got, want)
		}
	}

	// A result without a resolvable version falls back to the 2.x package.
	result := LaunchResult{BuiltinAgent: BuiltinAgent{
		Package:           "@opencode/core",
		PackageForVersion: openCodeUpdatePackage,
	}}
	if got := result.UpdatePackage(); got != "@opencode/core" {
		t.Errorf("UpdatePackage() without version = %q", got)
	}
	result.Spec.Version = "1.19.6"
	if got := result.UpdatePackage(); got != "opencode-ai" {
		t.Errorf("UpdatePackage() for 1.19.6 = %q", got)
	}
	result.Spec.Version = "2.4.3"
	if got := result.UpdatePackage(); got != "@opencode/core" {
		t.Errorf("UpdatePackage() for 2.4.3 = %q", got)
	}
}

func TestBuiltinLaunchResultsKeepsAvailableAgents(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	root := t.TempDir()
	for _, name := range []string{"pi-acp", "codex-acp"} {
		bundleDir := filepath.Join(root, "agents", name)
		if err := os.MkdirAll(bundleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundleDir, name+".bundle.mjs"), []byte("// bundle\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	env := Environment{
		Env:                []string{"PATH=/usr/bin:/bin"},
		NodePath:           fakeExecutable(t, bin, "node"),
		PiPath:             fakeExecutable(t, bin, "pi"),
		NodeMajor:          22,
		CommandCodePath:    fakeExecutable(t, bin, "command-code"),
		CommandCodeVersion: "1.88.5",
		CodexPath:          fakeExecutable(t, bin, "codex"),
		CodexVersion:       "codex-cli 0.169.0",
		OpenCodePath:       fakeExecutable(t, bin, "opencode"),
		OpenCodeVersion:    "2.2.5",
		AgyPath:            fakeExecutable(t, bin, "agy"),
		AgyVersion:         "1.5.22",
	}

	results := BuiltinLaunchResults(root, env, nil)
	if len(results) != 5 {
		t.Fatalf("results = %+v, want pi, command-code, codex, opencode and agy", results)
	}
	for _, result := range results {
		if result.Err != nil {
			t.Errorf("%s: %v", result.Name, result.Err)
		}
		if result.Name == "" || result.InstallHint == "" {
			t.Errorf("missing metadata: %+v", result.BuiltinAgent)
		}
	}
	if results[0].ID != PiID || results[1].ID != CommandCodeID || results[2].ID != CodexID || results[3].ID != OpenCodeID || results[4].ID != AgyID {
		t.Errorf("order = %q, %q, %q, %q, %q", results[0].ID, results[1].ID, results[2].ID, results[3].ID, results[4].ID)
	}

	// A broken pi must not hide working Command Code, Codex, OpenCode and
	// Antigravity installs.
	env.PiPath = ""
	results = BuiltinLaunchResults(root, env, nil)
	if len(results) != 5 {
		t.Fatalf("results = %+v, want all rows", results)
	}
	if results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "pi") {
		t.Errorf("pi error = %v", results[0].Err)
	}
	if results[1].Err != nil || results[1].Spec.ID != CommandCodeID {
		t.Errorf("command-code = %+v", results[1])
	}
	if results[2].Err != nil || results[2].Spec.ID != CodexID {
		t.Errorf("codex = %+v", results[2])
	}
	if results[3].Err != nil || results[3].Spec.ID != OpenCodeID {
		t.Errorf("opencode = %+v", results[3])
	}
	if results[4].Err != nil || results[4].Spec.ID != AgyID {
		t.Errorf("agy = %+v", results[4])
	}
}

func TestResolveEnvironmentLoginShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("login-shell resolution is Unix-only")
	}
	bin := t.TempDir()
	fakeExecutable(t, bin, "node")
	fakeExecutable(t, bin, "pi")
	fakeExecutable(t, bin, "command-code")
	fakeExecutable(t, bin, "codex")
	fakeExecutable(t, bin, "opencode")
	fakeExecutable(t, bin, "agy")
	shell := filepath.Join(t.TempDir(), "fake-shell")
	script := "#!/bin/sh\nexec /bin/sh -c \"$2\"\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	env := ResolveEnvironment(ctx, ResolveOptions{
		Shell:   shell,
		Env:     []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()},
		Timeout: 2 * time.Second,
	})
	if env.NodePath != filepath.Join(bin, "node") {
		t.Errorf("node = %q, want fake node; warnings=%v", env.NodePath, env.Warnings)
	}
	if env.PiPath != filepath.Join(bin, "pi") {
		t.Errorf("pi = %q, want fake pi; warnings=%v", env.PiPath, env.Warnings)
	}
	if env.NodeMajor != 22 {
		t.Errorf("node major = %d (%s)", env.NodeMajor, env.NodeVersion)
	}
	if env.PiVersion != "9.9.9" {
		t.Errorf("pi version = %q", env.PiVersion)
	}
	if env.CommandCodePath != filepath.Join(bin, "command-code") {
		t.Errorf("command-code = %q, want fake command-code; warnings=%v", env.CommandCodePath, env.Warnings)
	}
	if env.CommandCodeVersion != "1.88.5" {
		t.Errorf("command-code version = %q", env.CommandCodeVersion)
	}
	if env.CodexPath != filepath.Join(bin, "codex") {
		t.Errorf("codex = %q, want fake codex; warnings=%v", env.CodexPath, env.Warnings)
	}
	if env.CodexVersion != "0.169.0" {
		t.Errorf("codex version = %q", env.CodexVersion)
	}
	if env.OpenCodePath != filepath.Join(bin, "opencode") {
		t.Errorf("opencode = %q, want fake opencode; warnings=%v", env.OpenCodePath, env.Warnings)
	}
	if env.OpenCodeVersion != "2.2.5" {
		t.Errorf("opencode version = %q", env.OpenCodeVersion)
	}
	if env.AgyPath != filepath.Join(bin, "agy") {
		t.Errorf("agy = %q, want fake agy; warnings=%v", env.AgyPath, env.Warnings)
	}
	if env.AgyVersion != "1.5.22" {
		t.Errorf("agy version = %q", env.AgyVersion)
	}
	if !strings.Contains(envValue(env.Env, "PATH"), bin) {
		t.Errorf("resolved PATH lost the fake bin: %q", envValue(env.Env, "PATH"))
	}

	rel := ResolveEnvironment(ctx, ResolveOptions{
		Shell:    shell,
		Env:      []string{"PATH=" + bin + ":/usr/bin:/bin"},
		NodePath: "./node",
		Timeout:  2 * time.Second,
	})
	if rel.NodePath != filepath.Join(bin, "node") {
		t.Errorf("invalid override discarded the shell result: %q; warnings=%v", rel.NodePath, rel.Warnings)
	}
	if len(rel.Warnings) == 0 {
		t.Error("relative node override produced no warning")
	}
}

// TestResolveEnvironmentPicksNewestCommandCodeInstall covers multiple
// command-code installs: the official package exposes both "command-code"
// and "commandcode" bin aliases, and PATH can contain an older copy first.
// The newest valid version wins, ties keep shell/PATH order, and an explicit
// override is never replaced.
func TestResolveEnvironmentPicksNewestCommandCodeInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	shell := filepath.Join(t.TempDir(), "fake-shell")
	writeExecutable(t, shell, "#!/bin/sh\nexec /bin/sh -c \"$2\"\n")

	resolve := func(t *testing.T, path string, override string) Environment {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return ResolveEnvironment(ctx, ResolveOptions{
			Shell:           shell,
			Env:             []string{"PATH=" + path + ":/usr/bin:/bin", "HOME=" + t.TempDir()},
			CommandCodePath: override,
			Timeout:         2 * time.Second,
		})
	}

	t.Run("newer alias in later PATH directory wins", func(t *testing.T) {
		oldBin, newBin := t.TempDir(), t.TempDir()
		fakeTools(t, oldBin)
		writeExecutable(t, filepath.Join(oldBin, "command-code"), "#!/bin/sh\necho 1.94.0\n")
		writeExecutable(t, filepath.Join(newBin, "commandcode"), "#!/bin/sh\necho 1.99.0\n")

		env := resolve(t, oldBin+":"+newBin, "")
		if env.CommandCodePath != filepath.Join(newBin, "commandcode") {
			t.Errorf("command-code path = %q, want newer alias; warnings=%v", env.CommandCodePath, env.Warnings)
		}
		if env.CommandCodeVersion != "1.99.0" {
			t.Errorf("command-code version = %q, want 1.99.0", env.CommandCodeVersion)
		}
		if len(env.Warnings) != 0 {
			t.Errorf("warnings = %v, want none", env.Warnings)
		}
	})

	t.Run("equal versions keep shell result", func(t *testing.T) {
		firstBin, secondBin := t.TempDir(), t.TempDir()
		fakeTools(t, firstBin)
		writeExecutable(t, filepath.Join(firstBin, "command-code"), "#!/bin/sh\necho 1.99.0\n")
		writeExecutable(t, filepath.Join(secondBin, "commandcode"), "#!/bin/sh\necho 1.99.0\n")

		env := resolve(t, firstBin+":"+secondBin, "")
		if env.CommandCodePath != filepath.Join(firstBin, "command-code") {
			t.Errorf("command-code path = %q, want earlier shell result", env.CommandCodePath)
		}
		if env.CommandCodeVersion != "1.99.0" {
			t.Errorf("command-code version = %q, want 1.99.0", env.CommandCodeVersion)
		}
	})

	t.Run("explicit override is not replaced", func(t *testing.T) {
		oldBin, newBin := t.TempDir(), t.TempDir()
		fakeTools(t, oldBin)
		oldPath := filepath.Join(oldBin, "command-code")
		writeExecutable(t, oldPath, "#!/bin/sh\necho 1.94.0\n")
		writeExecutable(t, filepath.Join(newBin, "commandcode"), "#!/bin/sh\necho 1.99.0\n")

		env := resolve(t, oldBin+":"+newBin, oldPath)
		if env.CommandCodePath != oldPath || env.CommandCodeVersion != "1.94.0" {
			t.Errorf("override = %q @ %q, want %q @ 1.94.0", env.CommandCodePath, env.CommandCodeVersion, oldPath)
		}
	})
}

func TestCommandCodeCandidatePathsIncludeAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	alias := filepath.Join(bin, "commandcode")
	writeExecutable(t, alias, "#!/bin/sh\necho 1.99.0\n")

	paths := commandCodeCandidatePaths(Environment{Path: bin}, false)
	if len(paths) != 1 || paths[0] != alias {
		t.Errorf("candidates = %v, want [%s]", paths, alias)
	}
}

// TestResolveEnvironmentProbesVersionsConcurrently uses a barrier instead of
// a stopwatch: every fake CLI waits until all five markers exist before it
// answers. Only concurrent probes can satisfy that; serial probing would let
// the first CLI run into its own timeout, which is exactly the starvation the
// shared discovery deadline used to cause.
func TestResolveEnvironmentProbesVersionsConcurrently(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	barrier := t.TempDir()
	versions := map[string]string{
		"node":         "v22.20.0",
		"pi":           "9.9.9",
		"command-code": "1.88.5",
		"codex":        "codex-cli 0.169.1",
		"agy":          "1.5.22",
	}
	for name, version := range versions {
		script := "#!/bin/sh\n" +
			": > \"$ACP_GUI_TEST_BARRIER/" + name + "\"\n" +
			"i=0\n" +
			"while [ \"$i\" -lt 200 ]; do\n" +
			"  ready=1\n" +
			"  for t in node pi command-code codex agy; do\n" +
			"    [ -f \"$ACP_GUI_TEST_BARRIER/$t\" ] || ready=0\n" +
			"  done\n" +
			"  if [ \"$ready\" = 1 ]; then\n" +
			"    echo '" + version + "'\n" +
			"    exit 0\n" +
			"  fi\n" +
			"  i=$((i + 1))\n" +
			"  sleep 0.02\n" +
			"done\n" +
			"exit 1\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shell := filepath.Join(t.TempDir(), "fake-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/sh -c \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	env := ResolveEnvironment(ctx, ResolveOptions{
		Shell: shell,
		Env: []string{
			"PATH=" + bin + ":/usr/bin:/bin",
			"HOME=" + t.TempDir(),
			"ACP_GUI_TEST_BARRIER=" + barrier,
		},
		Timeout: 2 * time.Second,
	})

	if len(env.Warnings) != 0 {
		t.Errorf("warnings = %v, want every version resolved together", env.Warnings)
	}
	if env.NodeVersion != "v22.20.0" || env.NodeMajor != 22 {
		t.Errorf("node version = %q (major %d)", env.NodeVersion, env.NodeMajor)
	}
	if env.PiVersion != "9.9.9" {
		t.Errorf("pi version = %q", env.PiVersion)
	}
	if env.CommandCodeVersion != "1.88.5" {
		t.Errorf("command-code version = %q", env.CommandCodeVersion)
	}
	if env.CodexVersion != "0.169.1" {
		t.Errorf("codex version = %q, want the CLI version without the prefix", env.CodexVersion)
	}
	if env.AgyVersion != "1.5.22" {
		t.Errorf("agy version = %q", env.AgyVersion)
	}
}

// TestResolveEnvironmentVersionWarningsKeepTableOrder keeps the banner text
// stable: warnings are collected after all probes finish, in builtin order,
// even when a later probe fails first.
func TestResolveEnvironmentVersionWarningsKeepTableOrder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake executables use a shebang")
	}
	bin := t.TempDir()
	scripts := map[string]string{
		// node fails slowly, pi fails at once: pi finishes first.
		"node":         "#!/bin/sh\nsleep 0.3\nexit 1\n",
		"pi":           "#!/bin/sh\nexit 1\n",
		"command-code": "#!/bin/sh\necho '1.88.5'\n",
		"codex":        "#!/bin/sh\necho 'codex-cli 0.169.1'\n",
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shell := filepath.Join(t.TempDir(), "fake-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/sh -c \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	env := ResolveEnvironment(ctx, ResolveOptions{
		Shell:   shell,
		Env:     []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()},
		Timeout: 2 * time.Second,
	})

	if len(env.Warnings) != 2 {
		t.Fatalf("warnings = %v, want one per failing tool", env.Warnings)
	}
	if !strings.HasPrefix(env.Warnings[0], "node --version: ") {
		t.Errorf("first warning = %q, want node", env.Warnings[0])
	}
	if !strings.HasPrefix(env.Warnings[1], "pi --version: ") {
		t.Errorf("second warning = %q, want pi", env.Warnings[1])
	}
	if env.CommandCodeVersion != "1.88.5" || env.CodexVersion != "0.169.1" {
		t.Errorf("codex/command-code lost their version by a failing peer: %q %q",
			env.CommandCodeVersion, env.CodexVersion)
	}
}

func fakeTools(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"node", "pi", "codex", "opencode", "agy"} {
		fakeExecutable(t, dir, name)
	}
}

func fakeExecutable(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	version := "v22.1.0"
	if name == "pi" {
		version = "9.9.9"
	}
	if name == "command-code" {
		version = "1.88.5"
	}
	if name == "codex" {
		version = "codex-cli 0.169.0"
	}
	if name == "opencode" {
		version = "2.2.5"
	}
	if name == "agy" {
		version = "1.5.22"
	}
	script := "#!/bin/sh\necho " + version + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveEnvironmentUsesTerminalPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("login-shell resolution is Unix-only")
	}
	for _, tc := range []struct {
		name               string
		interactiveFailure bool
		missingAgy         bool
		overrideCodex      bool
	}{
		{name: "interactive paths win even when login finds every tool"},
		{name: "explicit codex override wins", overrideCodex: true},
		{name: "failed interactive shell falls back", interactiveFailure: true},
		{name: "missing tool keeps interactive environment", missingAgy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loginBin, interactiveBin := t.TempDir(), t.TempDir()
			for _, name := range []string{"node", "pi", "command-code", "codex", "opencode", "agy"} {
				fakeExecutable(t, loginBin, name)
				if name != "agy" || !tc.missingAgy {
					fakeExecutable(t, interactiveBin, name)
				}
			}
			writeExecutable(t, filepath.Join(loginBin, "codex"), "#!/bin/sh\necho 'codex-cli 0.171.0'\n")
			writeExecutable(t, filepath.Join(interactiveBin, "codex"), "#!/bin/sh\necho 'codex-cli 0.174.0'\n")
			shell := filepath.Join(t.TempDir(), "fake-shell")
			writeExecutable(t, shell, `#!/bin/sh
if [ "$1" = "-ilc" ]; then
  if [ "$ACP_GUI_TEST_INTERACTIVE_FAILURE" = "true" ]; then exit 1; fi
  PATH="$ACP_GUI_TEST_INTERACTIVE_BIN:/usr/bin:/bin"
  ACP_GUI_TEST_SHELL=interactive
else
  PATH="$ACP_GUI_TEST_LOGIN_BIN:/usr/bin:/bin"
  ACP_GUI_TEST_SHELL=login
fi
export PATH ACP_GUI_TEST_SHELL
exec /bin/sh -c "$2"
`)
			opts := ResolveOptions{
				Shell: shell,
				Env: []string{
					"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(),
					"ACP_GUI_TEST_LOGIN_BIN=" + loginBin,
					"ACP_GUI_TEST_INTERACTIVE_BIN=" + interactiveBin,
				},
				Timeout: 2 * time.Second,
			}
			if tc.interactiveFailure {
				opts.Env = append(opts.Env, "ACP_GUI_TEST_INTERACTIVE_FAILURE=true")
			}
			if tc.overrideCodex {
				opts.CodexPath = filepath.Join(loginBin, "codex")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			env := ResolveEnvironment(ctx, opts)
			wantBin, wantShell := interactiveBin, "interactive"
			if tc.interactiveFailure {
				wantBin, wantShell = loginBin, "login"
			}
			wantCodex, wantVersion := filepath.Join(wantBin, "codex"), "0.174.0"
			if tc.interactiveFailure || tc.overrideCodex {
				wantCodex, wantVersion = filepath.Join(loginBin, "codex"), "0.171.0"
			}
			if env.CodexPath != wantCodex || env.CodexVersion != wantVersion {
				t.Errorf("codex = %q %q, want %q %q", env.CodexPath, env.CodexVersion, wantCodex, wantVersion)
			}
			if env.NodePath != filepath.Join(wantBin, "node") || envValue(env.Env, "ACP_GUI_TEST_SHELL") != wantShell {
				t.Errorf("node/environment did not follow %s shell: node=%q shell=%q", wantShell, env.NodePath, envValue(env.Env, "ACP_GUI_TEST_SHELL"))
			}
			wantAgy := filepath.Join(wantBin, "agy")
			if tc.missingAgy {
				wantAgy = filepath.Join(loginBin, "agy")
			}
			if env.AgyPath != wantAgy {
				t.Errorf("agy = %q, want %q", env.AgyPath, wantAgy)
			}
			if len(env.Warnings) != 0 {
				t.Errorf("warnings = %v", env.Warnings)
			}
		})
	}
}

func TestResolveEnvironmentInteractivePATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("login-shell resolution is Unix-only")
	}
	nodeBin := t.TempDir()
	piBin := t.TempDir()
	fakeExecutable(t, nodeBin, "node")
	fakeExecutable(t, piBin, "pi")
	shell := filepath.Join(t.TempDir(), "fake-shell")
	script := `#!/bin/sh
if [ "$1" = "-ilc" ]; then
  PATH="` + nodeBin + `:` + piBin + `:/usr/bin:/bin"
  export PATH
fi
exec /bin/sh -c "$2"
`
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	env := ResolveEnvironment(ctx, ResolveOptions{
		Shell:   shell,
		Env:     []string{"PATH=" + nodeBin + ":/usr/bin:/bin"},
		Timeout: 2 * time.Second,
	})
	if env.NodePath != filepath.Join(nodeBin, "node") {
		t.Errorf("node = %q", env.NodePath)
	}
	if env.PiPath != filepath.Join(piBin, "pi") {
		t.Errorf("pi = %q, want interactive fallback; warnings=%v", env.PiPath, env.Warnings)
	}
	if !strings.Contains(envValue(env.Env, "PATH"), piBin) {
		t.Errorf("interactive PATH was not kept: %q", envValue(env.Env, "PATH"))
	}
}

func TestResolveEnvironmentNPMGlobalFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake npm uses a shebang")
	}
	bin := t.TempDir()
	prefix := t.TempDir()
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(prefix, "bin", "pi"), "#!/bin/sh\necho 9.9.9\n")
	fakeExecutable(t, bin, "node")
	npm := filepath.Join(bin, "npm")
	writeExecutable(t, npm, "#!/bin/sh\nprintf '%s\\n' '"+prefix+"'\n")
	shell := filepath.Join(t.TempDir(), "fake-shell")
	writeExecutable(t, shell, "#!/bin/sh\nexec /bin/sh -c \"$2\"\n")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	env := ResolveEnvironment(ctx, ResolveOptions{
		Shell:   shell,
		Env:     []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()},
		Timeout: 2 * time.Second,
	})
	if env.PiPath != filepath.Join(prefix, "bin", "pi") {
		t.Errorf("pi = %q, want npm global fallback; warnings=%v", env.PiPath, env.Warnings)
	}
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}
