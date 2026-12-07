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
// serves a model list the settings panel curates. Once started, its address
// stays valid until shutdown. Saves update its configuration atomically so
// existing processes keep working and use the saved effort on their next call.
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
	if !provider.Enabled {
		// Existing processes still need their gateway after the provider is
		// disabled for new launches. Keep its last valid configuration.
		return "", nil
	}
	config, err := agyBridgeConfig(provider)
	if err != nil {
		return "", err
	}
	key := bridgeKey(config)
	a.agyBridge.mu.Lock()
	defer a.agyBridge.mu.Unlock()
	if a.agyBridge.server == nil {
		if !needsAgyBridge(provider) {
			return "", nil
		}
		server, err := agybridge.Start(config)
		if err != nil {
			return "", err
		}
		a.agyBridge.server = server
	} else if a.agyBridge.key != key {
		if err := a.agyBridge.server.Update(config); err != nil {
			return "", err
		}
	}
	a.agyBridge.key = key
	if !needsAgyBridge(provider) {
		return "", nil
	}
	return a.agyBridge.server.URL, nil
}

// needsAgyBridge reports whether agy must talk to a local gateway. A translated
// protocol always needs one. A Gemini endpoint needs one to serve the model list
// the settings panel curated, and to force a reasoning effort on a model: agy
// picks the effort itself there, so only a listener in between can replace it.
func needsAgyBridge(provider agyprovider.Config) bool {
	if !provider.Enabled {
		return false
	}
	if provider.NeedsBridge() {
		return true
	}
	return len(provider.Models) > 0 || agyprovider.ForcedCount(provider.ModelEntries) > 0
}

// closeAgyBridge stops the gateway at application shutdown.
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

// agyBridgeConfig translates the settings into the gateway's own config. The
// forced reasoning efforts travel with it, because agy never transmits the
// selected thought_level in gateway mode: whatever the CLI asks for, the bridge
// sends the value configured for that model.
func agyBridgeConfig(provider agyprovider.Config) (agybridge.Config, error) {
	config := agybridge.Config{
		BaseURL: provider.BaseURL,
		APIKey:  provider.APIKey,
		Headers: provider.Headers,
		Models:  provider.Models,
	}
	for _, entry := range provider.ModelEntries {
		if entry.Reasoning == "" {
			continue
		}
		if config.Reasoning == nil {
			config.Reasoning = make(map[string]string, len(provider.ModelEntries))
		}
		config.Reasoning[entry.ID] = entry.Reasoning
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
// relevant keeps serving the agy processes already pointed at it. The forced
// efforts are part of it so a save updates the next request's configuration.
func bridgeKey(config agybridge.Config) string {
	models := make([]string, 0, len(config.Reasoning))
	for model := range config.Reasoning {
		models = append(models, model)
	}
	sort.Strings(models)
	var reasoning strings.Builder
	for _, model := range models {
		reasoning.WriteString(model)
		reasoning.WriteByte('\x00')
		reasoning.WriteString(config.Reasoning[model])
		reasoning.WriteByte('\x01')
	}
	return strings.Join([]string{
		string(config.Protocol),
		string(config.Streaming),
		string(config.Tools),
		config.BaseURL,
		config.APIKey,
		config.Headers,
		strings.Join(config.Models, "\x00"),
		reasoning.String(),
	}, "\x00")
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
	a.syncAgyProviderReasoningText()
	a.AgyProviderNotice = ""
}

// agySetModelReasoning replaces one model's forced reasoning effort. An empty
// value disarms the override, so the endpoint keeps deciding for that model.
func (a *App) agySetModelReasoning(index int, reasoning string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	if index < 0 || index >= len(entries) {
		return
	}
	entries[index] = entries[index].WithReasoning(reasoning)
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// agySetAllModelReasoning copies one model's value to every declared model,
// which is the quick way to give an endpoint that takes a single effort the
// same setting everywhere.
func (a *App) agySetAllModelReasoning(reasoning string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	for i := range entries {
		entries[i] = entries[i].WithReasoning(reasoning)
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
				// Keep what is already configured for an id the endpoint also
				// serves, so fetching does not discard the reasoning setup.
				entries := make([]agyprovider.ModelEntry, 0, len(models))
				for _, model := range models {
					entry := agyprovider.ModelEntry{ID: model}
					if reasoning, ok := agyprovider.ReasoningFor(a.AgyProviderDraft.ModelEntries, model); ok {
						entry = entry.WithReasoning(reasoning)
					}
					entries = append(entries, entry)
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
