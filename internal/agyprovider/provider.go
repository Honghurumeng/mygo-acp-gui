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

// Protocol is the wire format of the configured endpoint.
type Protocol string

const (
	// ProtocolGemini is a Gemini-compatible endpoint that agy can call
	// directly: GET <url>/v1beta/models and POST
	// <url>/v1beta/models/<model>:streamGenerateContent.
	ProtocolGemini Protocol = "gemini"
	// ProtocolOpenAI is an OpenAI-compatible endpoint
	// (POST <url>/chat/completions). The app runs a local Gemini gateway in
	// front of it.
	ProtocolOpenAI Protocol = "openai"
	// ProtocolAnthropic is an Anthropic-compatible endpoint
	// (POST <url>/messages). The app runs a local Gemini gateway in front of
	// it.
	ProtocolAnthropic Protocol = "anthropic"
)

// StreamingMode says how the bridge asks the endpoint for a turn.
type StreamingMode string

const (
	// StreamingAuto keeps the endpoint's own mode: a streamed response is
	// relayed frame by frame, a complete one is replayed as frames.
	StreamingAuto StreamingMode = "auto"
	// StreamingAlways always asks for a complete response and replays it as a
	// Gemini SSE stream. Some endpoints only implement the non-streaming call.
	StreamingAlways StreamingMode = "always"
)

// ToolPolicy says what the bridge does with the tools agy declares.
type ToolPolicy string

const (
	// ToolPassthrough forwards agy's tool declarations and returns the
	// model's function calls, so agy runs the tools in its own process. It is
	// the default: it keeps agy's own editing, search and terminal tools.
	ToolPassthrough ToolPolicy = "passthrough"
	// ToolDrop hides the tool declarations from the endpoint. The model can
	// only chat, which is the safe choice for endpoints whose tool calling
	// does not converge.
	ToolDrop ToolPolicy = "drop"
)

// Config is the optional Antigravity gateway provider. The zero value keeps
// agy on the login and endpoint it uses on its own. APIKey is a credential: it
// lives in settings.json (mode 0600) and in the generated 0600 env file, never
// in a command line or a log.
type Config struct {
	Enabled bool `json:"enabled,omitempty"`
	// Protocol is the endpoint's wire format. Empty means Gemini, the only
	// format an enabled gateway has always required.
	Protocol Protocol `json:"protocol,omitempty"`
	// Streaming says whether the bridge always asks for a complete response
	// and replays it as SSE. Empty means auto.
	Streaming StreamingMode `json:"streaming,omitempty"`
	// Tools says whether agy's tool declarations reach the endpoint. Empty
	// means passthrough.
	Tools ToolPolicy `json:"tools,omitempty"`
	// Models is the model list agy shows. When it is not empty agy gets exactly
	// these ids and the endpoint's own catalog is not read, which is the way to
	// pin a picker on an endpoint that lists nothing useful. Empty means ask
	// the endpoint (Gemini) or the local bridge.
	Models []string `json:"models,omitempty"`
	// ModelEntries holds the curated model list and per-model reasoning efforts.
	// Models stays written for tools that only understand the id list.
	ModelEntries []ModelEntry `json:"modelEntries,omitempty"`
	// BaseURL is the endpoint root: a Gemini-compatible API root such as
	// https://provider.example.com/v1beta, or an OpenAI/Anthropic base URL
	// such as https://api.openai.com/v1. It is required when enabled.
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

// NeedsBridge reports whether the endpoint speaks another protocol than agy's
// gateway does, so the app has to run its local bridge in front of it.
func (c Config) NeedsBridge() bool {
	if !c.Enabled {
		return false
	}
	switch c.EffectiveProtocol() {
	case ProtocolOpenAI, ProtocolAnthropic:
		return true
	}
	return false
}

// EffectiveProtocol is the configured protocol; Gemini when it was never set.
func (c Config) EffectiveProtocol() Protocol {
	switch Protocol(strings.TrimSpace(string(c.Protocol))) {
	case ProtocolOpenAI:
		return ProtocolOpenAI
	case ProtocolAnthropic:
		return ProtocolAnthropic
	}
	return ProtocolGemini
}

// EffectiveStreaming is the configured streaming mode; auto when unset.
func (c Config) EffectiveStreaming() StreamingMode {
	if StreamingMode(strings.TrimSpace(string(c.Streaming))) == StreamingAlways {
		return StreamingAlways
	}
	return StreamingAuto
}

// EffectiveTools is the configured tool policy; passthrough when unset.
func (c Config) EffectiveTools() ToolPolicy {
	if ToolPolicy(strings.TrimSpace(string(c.Tools))) == ToolDrop {
		return ToolDrop
	}
	return ToolPassthrough
}

// ProtocolOptions lists the protocols the settings panel offers, in display
// order.
func ProtocolOptions() []Protocol {
	return []Protocol{ProtocolGemini, ProtocolOpenAI, ProtocolAnthropic}
}

// StreamingOptions lists the streaming modes the settings panel offers.
func StreamingOptions() []StreamingMode {
	return []StreamingMode{StreamingAuto, StreamingAlways}
}

// ToolOptions lists the tool policies the settings panel offers.
func ToolOptions() []ToolPolicy {
	return []ToolPolicy{ToolPassthrough, ToolDrop}
}

// Normalize trims the fields, turns CRLF into LF and drops trailing slashes
// from the URL so a saved file is stable. It never disables an invalid entry;
// Validate does that so the settings loader can warn about it. A protocol,
// streaming mode or tool policy it does not recognize is cleared, which makes
// the Effective* accessors fall back instead of failing the launch.
func (c Config) Normalize() Config {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.Protocol = normalizeProtocol(c.Protocol)
	c.Streaming = normalizeStreaming(c.Streaming)
	c.Tools = normalizeTools(c.Tools)
	c.ModelEntries = c.entriesWithLegacyIDs()
	if len(c.ModelEntries) > 0 || c.Models != nil {
		c.Models = ModelIDs(c.ModelEntries)
	}
	c.Headers = normalizeLines(c.Headers)
	c.ExtraEnv = normalizeLines(c.ExtraEnv)
	return c
}

// entriesWithLegacyIDs returns the model entries, adopting the plain id list
// when the file was written before entries existed. The entries are canonical
// once they are present, because they also carry the reasoning efforts.
func (c Config) entriesWithLegacyIDs() []ModelEntry {
	if len(c.ModelEntries) > 0 {
		return NormalizeModelEntries(c.ModelEntries)
	}
	return ModelEntries(c.Models)
}

// NormalizeModels trims the ids, drops blanks and duplicates and keeps the
// user's order, so the model picker shows the list as it was edited and a
// saved file is stable.
func NormalizeModels(models []string) []string {
	return ModelIDs(ModelEntries(models))
}

// legacyReasoningLevels defines the migration order for old picker settings.
// It does not constrain the current free-text reasoning field.
var legacyReasoningLevels = [...]string{"low", "medium", "high", "xhigh"}

// ModelEntry is one model agy shows plus the reasoning effort the bridge forces
// on its turns. Reasoning is free text, not a pick from a list: the endpoint
// accepts whatever spelling it accepts, and a non-empty value is sent as is on
// every turn of that model. Empty means agy's own setting applies.
//
// ContextWindow and MaxOutputTokens are optional token limits. agy reads them
// from the gateway model list as inputTokenLimit and outputTokenLimit, which
// set its context window (usage ring and compaction) and request output cap.
// The bridge also enforces MaxOutputTokens on every turn so an already running
// session picks it up on its next request. Zero leaves agy's own default.
//
// ReasoningMapping keeps a level-to-value mapping from an earlier version
// readable; the first value becomes Reasoning.
type ModelEntry struct {
	ID               string            `json:"id"`
	Reasoning        string            `json:"reasoning,omitempty"`
	ContextWindow    int               `json:"contextWindow,omitempty"`
	MaxOutputTokens  int               `json:"maxOutputTokens,omitempty"`
	ReasoningMapping map[string]string `json:"reasoningMapping,omitempty"`
	Levels           []string          `json:"levels,omitempty"`
}

// NormalizeModelEntries trims the ids and reasoning values, drops empty entries
// and duplicates (the first entry wins, so the user's order is kept), and
// clears negative token limits so they mean agy's default.
func NormalizeModelEntries(entries []ModelEntry) []ModelEntry {
	out := make([]ModelEntry, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		entry.ID = strings.TrimSpace(entry.ID)
		if entry.ID == "" || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true
		entry.Reasoning = strings.TrimSpace(entry.Reasoning)
		if entry.ContextWindow < 0 {
			entry.ContextWindow = 0
		}
		if entry.MaxOutputTokens < 0 {
			entry.MaxOutputTokens = 0
		}
		// The legacy fields are read before they are cleared: a file written by
		// the level picker keeps its value this way.
		entry = adoptLegacyReasoning(entry)
		entry.ReasoningMapping = nil
		entry.Levels = nil
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// adoptLegacyReasoning turns an entry written before Reasoning existed into the
// current shape. An explicitly configured effort takes priority; otherwise the
// first legacy value in display order becomes the forced effort.
func adoptLegacyReasoning(entry ModelEntry) ModelEntry {
	if entry.Reasoning != "" {
		return entry
	}
	for _, level := range legacyReasoningLevels {
		if value := strings.TrimSpace(entry.ReasoningMapping[level]); value != "" {
			entry.Reasoning = value
			return entry
		}
	}
	// The oldest form was a plain level list.
	for _, level := range entry.Levels {
		level = strings.ToLower(strings.TrimSpace(level))
		for _, known := range legacyReasoningLevels {
			if level == known {
				entry.Reasoning = level
				return entry
			}
		}
	}
	return entry
}

// ModelEntries converts an id list into entries without levels, so a file
// written before this field existed keeps working.
func ModelEntries(models []string) []ModelEntry {
	entries := make([]ModelEntry, 0, len(models))
	for _, model := range models {
		entries = append(entries, ModelEntry{ID: model})
	}
	return NormalizeModelEntries(entries)
}

// ModelIDs lists the ids of the entries, in order.
func ModelIDs(entries []ModelEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

// EntryFor returns the configured entry for a model id.
func EntryFor(entries []ModelEntry, model string) (ModelEntry, bool) {
	for _, entry := range entries {
		if entry.ID == model {
			return entry, true
		}
	}
	return ModelEntry{}, false
}

// ReasoningFor returns the reasoning effort the bridge forces on a model's
// turns, and whether it forces one at all. The value is sent verbatim, so the
// endpoint receives exactly what the settings panel holds.
func ReasoningFor(entries []ModelEntry, model string) (string, bool) {
	if entry, ok := EntryFor(entries, model); ok && entry.Reasoning != "" {
		return entry.Reasoning, true
	}
	return "", false
}

// LimitsFor returns a model's configured context window and max output tokens.
// Zero means the setting is left empty and agy's own default applies.
func LimitsFor(entries []ModelEntry, model string) (contextWindow, maxOutputTokens int) {
	if entry, ok := EntryFor(entries, model); ok {
		return entry.ContextWindow, entry.MaxOutputTokens
	}
	return 0, 0
}

// WithReasoning returns the entry with its forced effort replaced. An empty
// value disarms it, so agy's own setting applies to that model.
func (e ModelEntry) WithReasoning(reasoning string) ModelEntry {
	e.Reasoning = strings.TrimSpace(reasoning)
	e.ReasoningMapping = nil
	e.Levels = nil
	return e
}

// ForcedCount reports how many models force a reasoning effort, which is what
// decides whether the app needs a gateway in front of a Gemini endpoint at all.
func ForcedCount(entries []ModelEntry) int {
	count := 0
	for _, entry := range entries {
		if entry.Reasoning != "" {
			count++
		}
	}
	return count
}

// normalizeProtocol keeps a known protocol and clears anything else, so an
// unset field stays unset in settings.json instead of being stamped with a
// default.
func normalizeProtocol(protocol Protocol) Protocol {
	switch Protocol(strings.TrimSpace(string(protocol))) {
	case ProtocolGemini:
		return ProtocolGemini
	case ProtocolOpenAI:
		return ProtocolOpenAI
	case ProtocolAnthropic:
		return ProtocolAnthropic
	}
	return ""
}

func normalizeStreaming(mode StreamingMode) StreamingMode {
	switch StreamingMode(strings.TrimSpace(string(mode))) {
	case StreamingAlways:
		return StreamingAlways
	case StreamingAuto:
		return StreamingAuto
	}
	return ""
}

func normalizeTools(policy ToolPolicy) ToolPolicy {
	switch ToolPolicy(strings.TrimSpace(string(policy))) {
	case ToolDrop:
		return ToolDrop
	case ToolPassthrough:
		return ToolPassthrough
	}
	return ""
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
	for _, entry := range c.ModelEntries {
		if entry.Reasoning != "" && !ValidReasoningValue(c.EffectiveProtocol(), entry.Reasoning) {
			return &ReasoningMappingError{Model: entry.ID, Value: entry.Reasoning}
		}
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
