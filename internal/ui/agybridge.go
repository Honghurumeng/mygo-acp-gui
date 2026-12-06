package ui

import (
	"sort"
	"strings"
	"sync"

	"github.com/reed/acp-gui/internal/agybridge"
	"github.com/reed/acp-gui/internal/agyprovider"
)

// agyBridge runs the local Gemini gateway agy needs when the Antigravity
// provider speaks a different protocol than agy's own, or when the provider
// serves a model list the settings panel curates. The gateway lives as long as
// its settings do: one bridge serves every agy process the app starts from the
// same provider, and changing the provider replaces it. Sessions that are
// already running keep the URL they were started with; the bridge therefore
// stops only when the settings change or the app quits. `closeAgyBridge` ends
// the current one.
type agyBridge struct {
	mu     sync.Mutex
	key    string
	server *agybridge.Server
}

// agyGatewayURL returns the URL agy has to use for this provider. A Gemini
// endpoint with no curated model list is used directly; anything else gets a
// loopback gateway, which is started on first use. An empty URL with a nil
// error means no bridge is needed.
func (a *App) agyGatewayURL(provider agyprovider.Config) (string, error) {
	if !needsAgyBridge(provider) {
		a.closeAgyBridge()
		return "", nil
	}
	config, err := agyBridgeConfig(provider)
	if err != nil {
		return "", err
	}
	key := bridgeKey(config)
	a.agyBridge.mu.Lock()
	defer a.agyBridge.mu.Unlock()
	if a.agyBridge.server != nil && a.agyBridge.key == key {
		return a.agyBridge.server.URL, nil
	}
	server, err := agybridge.Start(config)
	if err != nil {
		return "", err
	}
	if a.agyBridge.server != nil {
		_ = a.agyBridge.server.Close()
	}
	a.agyBridge.key = key
	a.agyBridge.server = server
	return server.URL, nil
}

// needsAgyBridge reports whether agy must talk to a local gateway. A translated
// protocol always needs one; a Gemini endpoint needs one only to serve the model
// list the settings panel curated.
func needsAgyBridge(provider agyprovider.Config) bool {
	if !provider.Enabled {
		return false
	}
	if provider.NeedsBridge() {
		return true
	}
	return len(provider.Models) > 0
}

// closeAgyBridge stops the gateway when the provider no longer needs one.
func (a *App) closeAgyBridge() {
	a.agyBridge.mu.Lock()
	server := a.agyBridge.server
	a.agyBridge.server = nil
	a.agyBridge.key = ""
	a.agyBridge.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
}

// agyBridgeConfig translates the settings into the gateway's own config.
func agyBridgeConfig(provider agyprovider.Config) (agybridge.Config, error) {
	config := agybridge.Config{
		BaseURL: provider.BaseURL,
		APIKey:  provider.APIKey,
		Headers: provider.Headers,
		Models:  provider.Models,
	}
	// The declared thinking levels are the only ones a gateway turn can use:
	// agy reports no thought_level for a gateway catalog (see agyLevelsFor).
	for _, entry := range provider.ModelEntries {
		if len(entry.Levels) == 0 {
			continue
		}
		if config.Reasoning == nil {
			config.Reasoning = make(map[string][]string, len(provider.ModelEntries))
		}
		config.Reasoning[entry.ID] = append([]string(nil), entry.Levels...)
	}
	switch provider.EffectiveProtocol() {
	case agyprovider.ProtocolOpenAI:
		config.Protocol = agybridge.ProtocolOpenAI
	case agyprovider.ProtocolAnthropic:
		config.Protocol = agybridge.ProtocolAnthropic
	case agyprovider.ProtocolGemini:
		config.Protocol = agybridge.ProtocolGemini
	}
	switch provider.EffectiveStreaming() {
	case agyprovider.StreamingAlways:
		config.Streaming = agybridge.StreamingAlways
	default:
		config.Streaming = agybridge.StreamingAuto
	}
	switch provider.EffectiveTools() {
	case agyprovider.ToolDrop:
		config.Tools = agybridge.ToolDrop
	default:
		config.Tools = agybridge.ToolPassthrough
	}
	return config, nil
}

// bridgeKey identifies one bridge configuration, so a save that changes nothing
// relevant keeps serving the agy processes already pointed at it.
func bridgeKey(config agybridge.Config) string {
	return strings.Join([]string{
		string(config.Protocol),
		string(config.Streaming),
		string(config.Tools),
		config.BaseURL,
		config.APIKey,
		config.Headers,
		strings.Join(config.Models, "\x00"),
		reasoningKey(config.Reasoning),
	}, "\x00")
}

// reasoningKey renders the declared levels so a save that changes one rebuilds
// the bridge the next turn uses.
func reasoningKey(reasoning map[string][]string) string {
	if len(reasoning) == 0 {
		return ""
	}
	models := make([]string, 0, len(reasoning))
	for model := range reasoning {
		models = append(models, model)
	}
	sort.Strings(models)
	var b strings.Builder
	for _, model := range models {
		b.WriteString(model)
		b.WriteByte('\x00')
		b.WriteString(strings.Join(reasoning[model], ","))
		b.WriteByte('\x01')
	}
	return b.String()
}

// agyModelLevelsLabel names the thinking levels of one declared model, or says
// that the endpoint decides when it declares none.
func agyModelLevelsLabel(entry agyprovider.ModelEntry) string {
	if len(entry.Levels) == 0 {
		return T("Levels: endpoint default")
	}
	titles := make([]string, 0, len(entry.Levels))
	for _, level := range entry.Levels {
		titles = append(titles, agyReasoningTitle(level))
	}
	return Tf("Levels: %s", strings.Join(titles, ", "))
}

// agyReasoningTitle is how a thinking level is shown; the value is the wire
// spelling the bridge sends.
func agyReasoningTitle(level string) string {
	if title, ok := agyprovider.ReasoningLevelTitles[level]; ok {
		return T(title)
	}
	return level
}

// agyAddModel appends the id typed in the add field. A duplicate is ignored so
// the list cannot declare one model twice.
func (a *App) agyAddModel() {
	id := strings.TrimSpace(a.AgyProviderModelInput)
	if id == "" {
		return
	}
	a.AgyProviderModelInput = ""
	entries := a.AgyProviderDraft.ModelEntries
	for _, entry := range entries {
		if entry.ID == id {
			a.AgyProviderNotice = Tf("%s is already in the list.", id)
			return
		}
	}
	entries = append(entries, agyprovider.ModelEntry{ID: id})
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// agyRemoveModel drops one entry from the draft list.
func (a *App) agyRemoveModel(index int) {
	entries := a.AgyProviderDraft.ModelEntries
	if index < 0 || index >= len(entries) {
		return
	}
	a.setAgyDraftModels(append(append([]agyprovider.ModelEntry(nil), entries[:index]...), entries[index+1:]...))
	a.AgyProviderModelEditing = -1
	a.AgyProviderNotice = ""
}

// agyToggleModelLevel adds or removes one thinking level of a declared model.
// The list keeps display order because NormalizeReasons sorts it.
func (a *App) agyToggleModelLevel(index int, level string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	if index < 0 || index >= len(entries) {
		return
	}
	levels := append([]string(nil), entries[index].Levels...)
	removed := false
	for i, existing := range levels {
		if existing == level {
			levels = append(levels[:i], levels[i+1:]...)
			removed = true
			break
		}
	}
	if !removed {
		levels = append(levels, level)
	}
	entries[index].Levels = agyprovider.NormalizeReasons(levels)
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// agySetAllModelLevels gives every declared model the same level list, which is
// the quick way to enable thinking for an endpoint that accepts one set.
func (a *App) agySetAllModelLevels(levels []string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	for i := range entries {
		entries[i].Levels = agyprovider.NormalizeReasons(levels)
	}
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// setAgyDraftModels normalizes the draft list and keeps both the entries and
// the plain id list in step, so the saved file and the bridge agree.
func (a *App) setAgyDraftModels(entries []agyprovider.ModelEntry) {
	entries = agyprovider.NormalizeModelEntries(entries)
	a.AgyProviderDraft.ModelEntries = entries
	a.AgyProviderDraft.Models = agyprovider.ModelIDs(entries)
	if a.fetchingAgyModels() {
		return
	}
	a.AgyProviderModelsFetch = ""
}

// fetchAgyModels reads the endpoint's catalog for the settings panel. It runs
// off the UI thread: a slow endpoint must not freeze the window, and the list
// is only a convenience next to the editor.
func (a *App) fetchAgyModels() {
	provider := a.AgyProviderDraft.Normalize()
	if err := provider.Validate(); err != nil {
		a.AgyProviderNotice = "⚠ " + err.Error()
		return
	}
	a.AgyProviderModelsFetch = T("Fetching models…")
	config, err := agyBridgeConfig(provider)
	if err != nil {
		a.AgyProviderNotice = "⚠ " + err.Error()
		a.AgyProviderModelsFetch = ""
		return
	}
	// The fetch talks to the endpoint directly; it neither listens nor disturbs
	// the bridge the running sessions use.
	config.Models = nil
	go func() {
		models, err := agybridge.ListModels(config)
		a.Post(func() {
			a.AgyProviderModelsFetch = ""
			switch {
			case err != nil:
				a.AgyProviderNotice = "⚠ " + Tf("The endpoint's model list failed: %s", err.Error())
			case len(models) == 0:
				a.AgyProviderNotice = T("The endpoint listed no models. Add the ids yourself; agy shows exactly this list.")
			default:
				// Keep the levels already declared for an id the endpoint also
				// serves, so fetching does not discard the thinking setup.
				entries := make([]agyprovider.ModelEntry, 0, len(models))
				for _, model := range models {
					entries = append(entries, agyprovider.ModelEntry{
						ID:     model,
						Levels: agyprovider.LevelsFor(a.AgyProviderDraft.ModelEntries, model),
					})
				}
				a.setAgyDraftModels(entries)
				a.AgyProviderNotice = Tf("Loaded %d models from the endpoint. Edit the list and save to keep it.", len(models))
			}
		})
	}()
}

// modelFetchStatus is the panel's one-line status under the model editor.
func (a *App) agyModelFetchStatus() string {
	if strings.TrimSpace(a.AgyProviderModelsFetch) != "" {
		return a.AgyProviderModelsFetch
	}
	if count := len(a.AgyProviderDraft.ModelEntries); count > 0 {
		return Tf("agy is served these %d models instead of the endpoint's own list.", count)
	}
	return ""
}

// agyDraftModels is the editor's current list. The draft is the only source
// while the panel is open, so an entry the user just added counts before
// saving.
func (a *App) agyDraftModels() []string {
	return agyprovider.ModelIDs(a.AgyProviderDraft.ModelEntries)
}

// fetchingAgyModels reports whether the Fetch button is waiting for an answer.
func (a *App) fetchingAgyModels() bool {
	return strings.TrimSpace(a.AgyProviderModelsFetch) != ""
}
