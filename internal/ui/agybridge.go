package ui

import (
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/reed/acp-gui/internal/agybridge"
	"github.com/reed/acp-gui/internal/agyprovider"
)

// agyBridge runs the local Gemini gateway for every custom Antigravity
// provider, including native Gemini streaming compatibility. Its address
// stays valid until shutdown. Saves update its configuration atomically so
// existing processes keep working and use the saved effort on their next call.
type agyBridge struct {
	mu     sync.Mutex
	key    string
	server *agybridge.Server
}

// agyGatewayURL returns the loopback gateway URL for an enabled provider.
// An empty URL with a nil error means the provider is disabled.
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

// needsAgyBridge includes plain Gemini providers so Auto can adapt JSON replies
// and Always can request generateContent even without a local model list.
func needsAgyBridge(provider agyprovider.Config) bool {
	return provider.Enabled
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
// sends the value configured for that model. Per-model token limits travel
// too: contextWindow becomes inputTokenLimit in the catalog, maxOutputTokens
// is both advertised and enforced on requests.
func agyBridgeConfig(provider agyprovider.Config) (agybridge.Config, error) {
	config := agybridge.Config{
		BaseURL: provider.BaseURL,
		APIKey:  provider.APIKey,
		Headers: provider.Headers,
		Models:  provider.Models,
	}
	for _, entry := range provider.ModelEntries {
		if entry.Reasoning != "" {
			if config.Reasoning == nil {
				config.Reasoning = make(map[string]string, len(provider.ModelEntries))
			}
			config.Reasoning[entry.ID] = entry.Reasoning
		}
		if entry.ContextWindow > 0 || entry.MaxOutputTokens > 0 {
			if config.Limits == nil {
				config.Limits = make(map[string]agybridge.ModelLimits, len(provider.ModelEntries))
			}
			config.Limits[entry.ID] = agybridge.ModelLimits{
				ContextWindow:   entry.ContextWindow,
				MaxOutputTokens: entry.MaxOutputTokens,
			}
		}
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
// efforts and token limits are part of it so a save updates the next request's
// configuration.
func bridgeKey(config agybridge.Config) string {
	seen := make(map[string]bool, len(config.Reasoning)+len(config.Limits))
	models := make([]string, 0, len(config.Reasoning)+len(config.Limits))
	for model := range config.Reasoning {
		if !seen[model] {
			seen[model] = true
			models = append(models, model)
		}
	}
	for model := range config.Limits {
		if !seen[model] {
			seen[model] = true
			models = append(models, model)
		}
	}
	sort.Strings(models)
	var overrides strings.Builder
	for _, model := range models {
		limits := config.Limits[model]
		overrides.WriteString(model)
		overrides.WriteByte('\x00')
		overrides.WriteString(config.Reasoning[model])
		overrides.WriteByte('\x00')
		overrides.WriteString(strconv.Itoa(limits.ContextWindow))
		overrides.WriteByte('\x00')
		overrides.WriteString(strconv.Itoa(limits.MaxOutputTokens))
		overrides.WriteByte('\x01')
	}
	return strings.Join([]string{
		string(config.Protocol),
		string(config.Streaming),
		string(config.Tools),
		config.BaseURL,
		config.APIKey,
		config.Headers,
		strings.Join(config.Models, "\x00"),
		overrides.String(),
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
	a.syncAgyProviderModelText()
	a.AgyProviderNotice = ""
}

// agySetModelReasoning replaces one model's forced reasoning effort. An empty
// value disarms the override, so agy's own setting applies to that model.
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

// agySetModelContextWindow updates one model's context window from the editor
// text. An empty or invalid value stores zero (agy's default); saveAgyProvider
// checks the raw editor text again so a typo is reported instead of silently
// dropped.
func (a *App) agySetModelContextWindow(index int, text string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	if index < 0 || index >= len(entries) {
		return
	}
	value, _ := parseAgyTokenLimit(text)
	entries[index].ContextWindow = value
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// agySetModelMaxOutputTokens updates one model's max output from the editor
// text, using the same empty/invalid handling as the context field.
func (a *App) agySetModelMaxOutputTokens(index int, text string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	if index < 0 || index >= len(entries) {
		return
	}
	value, _ := parseAgyTokenLimit(text)
	entries[index].MaxOutputTokens = value
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// parseAgyTokenLimit parses an editor token limit. Empty means zero (leave the
// limit to agy); any other value must be a positive whole number.
func parseAgyTokenLimit(text string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true
	}
	value, err := strconv.Atoi(text)
	if err != nil || value <= 0 {
		return 0, false
	}
	return value, true
}

// agyTokenLimitText formats a saved limit for a text field; zero shows empty.
func agyTokenLimitText(value int) string {
	if value <= 0 {
		return ""
	}
	return strconv.Itoa(value)
}

// applyAgyProviderTokenTexts commits the raw token-limit editor fields into
// the draft. It validates every non-empty field so save cannot silently store
// zero for a typo.
func (a *App) applyAgyProviderTokenTexts(draft agyprovider.Config) (agyprovider.Config, string) {
	entries := append([]agyprovider.ModelEntry(nil), draft.ModelEntries...)
	for i := range entries {
		if text, ok := a.AgyProviderContextWindow[entries[i].ID]; ok {
			value, valid := parseAgyTokenLimit(text)
			if !valid {
				return draft, Tf("%s: %s must be a positive whole number of tokens", entries[i].ID, T("Context window"))
			}
			entries[i].ContextWindow = value
		}
		if text, ok := a.AgyProviderMaxOutputTokens[entries[i].ID]; ok {
			value, valid := parseAgyTokenLimit(text)
			if !valid {
				return draft, Tf("%s: %s must be a positive whole number of tokens", entries[i].ID, T("Max output"))
			}
			entries[i].MaxOutputTokens = value
		}
	}
	draft.ModelEntries = entries
	draft.Models = agyprovider.ModelIDs(entries)
	return draft, ""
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
				// Limits reported by the endpoint fill the fields; an older
				// saved value stays when the catalog does not report one.
				entries := make([]agyprovider.ModelEntry, 0, len(models))
				for _, model := range models {
					entry := agyprovider.ModelEntry{
						ID:              model.ID,
						ContextWindow:   model.ContextWindow,
						MaxOutputTokens: model.MaxOutputTokens,
					}
					if existing, ok := agyprovider.EntryFor(a.AgyProviderDraft.ModelEntries, model.ID); ok {
						entry = entry.WithReasoning(existing.Reasoning)
						if entry.ContextWindow == 0 {
							entry.ContextWindow = existing.ContextWindow
						}
						if entry.MaxOutputTokens == 0 {
							entry.MaxOutputTokens = existing.MaxOutputTokens
						}
					}
					entries = append(entries, entry)
				}
				a.setAgyDraftModels(entries)
				a.syncAgyProviderModelText()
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
