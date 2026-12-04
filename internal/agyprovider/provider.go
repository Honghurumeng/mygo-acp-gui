// Package agyprovider describes the optional custom provider the app can give
// to the Antigravity CLI (`agy`).
//
// The CLI has a gateway mode for Gemini-compatible endpoints: the ACP
// authenticate method "gateway" trusts AGY_LLM_GATEWAY_URL,
// AGY_LLM_GATEWAY_API_KEY and AGY_LLM_GATEWAY_HEADERS, and the CLI reads the
// model list from GET <url>/v1beta/models?pageSize=1000 and sends turns to
// POST <url>/v1beta/models/<model>:streamGenerateContent. Setting
// GEMINI_API_KEY alone is not enough: agy keeps resolving its OAuth/enterprise
// license and a custom provider still reports "You do not have a valid
// license". Gateway auth is the documented-by-code path for a custom endpoint
// (see docs/design/agy.md).
//
// The app writes the values configured in Settings into
// <data>/agy-provider.env (mode 0600) and gives them to the agy processes it
// starts: the file through --env-file when the installed build lists that flag,
// and always as environment variables. The user's own agy login and
// configuration are never read or written.
package agyprovider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// AuthMethod is the ACP authenticate method the app calls after
	// initialize to switch agy to the custom gateway.
	AuthMethod = "gateway"

	// GatewayAuthEnv enables the gateway auth method in the ACP server.
	GatewayAuthEnv = "AGY_ACP_ENABLE_GATEWAY_AUTH"
	// GatewayURLEnv is the endpoint root. The CLI appends /v1beta unless the
	// value already ends with it.
	GatewayURLEnv = "AGY_LLM_GATEWAY_URL"
	// GatewayAPIKeyEnv is sent as Authorization: Bearer.
	GatewayAPIKeyEnv = "AGY_LLM_GATEWAY_API_KEY"
	// GatewayHeadersEnv carries extra request headers. The app sends a JSON
	// object because an environment file cannot safely hold one header per
	// line; the CLI also accepts the newline form.
	GatewayHeadersEnv = "AGY_LLM_GATEWAY_HEADERS"

	// EnvFileName is the generated file in the app data directory. It is
	// recreated from settings on every start and save.
	EnvFileName = "agy-provider.env"
	// EnvFileFlag is the CLI flag that loads an .env file.
	EnvFileFlag = "--env-file"
)

// variableName is a POSIX environment variable name, the only name shape the
// generated file may carry.
var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// headerName is an HTTP header field name (RFC 9110 token).
var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

// Variable is one KEY=VALUE entry of the generated env file.
type Variable struct {
	Name  string
	Value string
}

// Config is the optional Antigravity gateway provider. The zero value keeps
// agy on the login and endpoint it uses on its own. APIKey is a credential: it
// lives in settings.json (mode 0600) and in the generated 0600 env file, never
// in a command line or a log.
type Config struct {
	Enabled bool `json:"enabled,omitempty"`
	// BaseURL is the Gemini-compatible API root, for example
	// https://provider.example.com/v1beta. It is required when enabled.
	BaseURL string `json:"baseURL,omitempty"`
	// APIKey is sent as Authorization: Bearer. Gateways that authenticate with
	// a header can leave it empty and put that header in Headers.
	APIKey string `json:"apiKey,omitempty"`
	// Headers holds extra request headers, one "Name: Value" per line.
	Headers string `json:"headers,omitempty"`
	// ExtraEnv holds further KEY=VALUE lines, one per line. A name that
	// repeats one of the gateway variables is ignored.
	ExtraEnv string `json:"extraEnv,omitempty"`
	// EnvFilePath is the generated env file the launch spec may pass with
	// --env-file. It is runtime-only: settings.json never stores it.
	EnvFilePath string `json:"-"`
}

// Normalize trims the fields, turns CRLF into LF and drops trailing slashes
// from the URL so a saved file is stable. It never disables an invalid entry;
// Validate does that so the settings loader can warn about it.
func (c Config) Normalize() Config {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.Headers = normalizeLines(c.Headers)
	c.ExtraEnv = normalizeLines(c.ExtraEnv)
	return c
}

func normalizeLines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// HasOverrides reports whether the provider changes how agy starts.
func (c Config) HasOverrides() bool {
	return c.Enabled && (c.BaseURL != "" || c.APIKey != "" || c.Headers != "" || c.ExtraEnv != "")
}

// HeaderLines parses the extra headers, one "Name: Value" per line. Blank
// lines and lines starting with '#' are ignored. The CLI accepts the result as
// a newline-separated environment variable.
func (c Config) HeaderLines() ([]string, error) {
	out := make([]string, 0, 2)
	for i, line := range strings.Split(c.Headers, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("headers line %d: expected Name: Value", i+1)
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if !headerName.MatchString(name) {
			return nil, fmt.Errorf("headers line %d: invalid header name %q", i+1, name)
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("headers line %d: value contains NUL", i+1)
		}
		out = append(out, name+": "+value)
	}
	return out, nil
}

// Validate checks an enabled provider: the endpoint must be an http(s)
// address, headers must be Name: Value lines and extra variables KEY=VALUE. A
// disabled provider is always valid because it is not applied at all.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	if c.BaseURL == "" {
		return errors.New("base URL is required")
	}
	if strings.ContainsAny(c.BaseURL, " \t\x00\r\n") {
		return errors.New("base URL contains whitespace")
	}
	parsed, err := url.Parse(c.BaseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("base URL must be an http(s) address: %q", c.BaseURL)
	}
	if strings.ContainsAny(c.APIKey, "\x00\r\n") {
		return errors.New("API key contains a line break")
	}
	if _, err := c.HeaderLines(); err != nil {
		return err
	}
	if _, err := c.Variables(); err != nil {
		return err
	}
	return nil
}

// Variables returns the environment entries in file order. It is empty for a
// disabled provider. Malformed extra lines name their line number so the
// settings panel can point at the typo.
func (c Config) Variables() ([]Variable, error) {
	if !c.Enabled {
		return nil, nil
	}
	out := make([]Variable, 0, 4)
	seen := make(map[string]bool, 4)
	add := func(name, value string) {
		seen[name] = true
		out = append(out, Variable{Name: name, Value: value})
	}
	add(GatewayAuthEnv, "1")
	if c.BaseURL != "" {
		add(GatewayURLEnv, c.BaseURL)
	}
	if c.APIKey != "" {
		add(GatewayAPIKeyEnv, c.APIKey)
	}
	headers, err := c.HeaderLines()
	if err != nil {
		return nil, err
	}
	if len(headers) > 0 {
		object := make(map[string]string, len(headers))
		for _, header := range headers {
			name, value, _ := strings.Cut(header, ":")
			object[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
		data, err := json.Marshal(object)
		if err != nil {
			return nil, fmt.Errorf("headers: %w", err)
		}
		add(GatewayHeadersEnv, string(data))
	}
	for i, raw := range strings.Split(c.ExtraEnv, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("extra variables line %d: expected KEY=VALUE", i+1)
		}
		name = strings.TrimSpace(name)
		if !variableName.MatchString(name) {
			return nil, fmt.Errorf("extra variables line %d: invalid variable name %q", i+1, name)
		}
		if seen[name] {
			// The gateway fields above are canonical.
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if strings.ContainsRune(value, 0) {
			return nil, fmt.Errorf("extra variables line %d: value contains NUL", i+1)
		}
		add(name, value)
	}
	return out, nil
}

// EnvFile renders the .env document. A disabled provider has no document,
// which makes SaveEnvFile remove a stale file.
func (c Config) EnvFile() ([]byte, error) {
	variables, err := c.Variables()
	if err != nil {
		return nil, err
	}
	if len(variables) == 0 {
		return nil, nil
	}
	var b strings.Builder
	b.WriteString("# Generated by ACP GUI from the Antigravity provider settings.\n")
	b.WriteString("# Change it in Settings; this file is rewritten on start and save.\n")
	for _, variable := range variables {
		b.WriteString(variable.Name)
		b.WriteByte('=')
		b.WriteString(quoteValue(variable.Value))
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}

// quoteValue keeps a value readable and safe for a dotenv-style parser: only
// whitespace, quotes, backslashes and '#' need the quoted form. Values never
// contain a newline: the headers variable is a one-line JSON object.
func quoteValue(value string) string {
	if value == "" {
		return ""
	}
	if !strings.ContainsAny(value, " \t\"'\\#") {
		return value
	}
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(value) + `"`
}

// SaveEnvFile writes the document atomically with mode 0600, or removes the
// file when no provider is configured so stale credentials do not survive a
// settings change.
func (c Config) SaveEnvFile(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	data, err := c.EnvFile()
	if err != nil {
		return fmt.Errorf("agyprovider: env file: %w", err)
	}
	if len(data) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("agyprovider: remove env file: %w", err)
		}
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("agyprovider: create env directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".agy-provider-*.env")
	if err != nil {
		return fmt.Errorf("agyprovider: create env file: %w", err)
	}
	name := tmp.Name()
	remove := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		remove()
		return fmt.Errorf("agyprovider: write env file: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		remove()
		return fmt.Errorf("agyprovider: chmod env file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		remove()
		return fmt.Errorf("agyprovider: sync env file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("agyprovider: close env file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("agyprovider: replace env file: %w", err)
	}
	return nil
}
