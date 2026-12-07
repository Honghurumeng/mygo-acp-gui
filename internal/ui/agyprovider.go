package ui

import (
	"path/filepath"
	"strings"

	mui "github.com/egoist/mygo/ui"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agyprovider"
)

const settingsSectionAgyProvider = "agy-provider"

// agyProvider returns the saved provider when it is enabled and valid. A
// disabled or broken entry keeps agy on its own login and endpoint.
//
// An endpoint that speaks another protocol than agy's gateway, or one whose
// model list the panel curates, gets a loopback bridge: the returned config
// carries the bridge's URL, so the launch spec, the generated env file and the
// discovery probe all point agy at it.
func (a *App) agyProvider() *agyprovider.Config {
	if !a.AgyProvider.HasOverrides() {
		return nil
	}
	config := a.AgyProvider.Normalize()
	if err := config.Validate(); err != nil {
		return nil
	}
	url, err := a.agyGatewayURL(config)
	if err != nil {
		return nil
	}
	if url != "" {
		config.BaseURL = url
	}
	if path := a.agyEnvFilePath(); path != "" {
		config.EnvFilePath = path
	}
	return &config
}

// agyEnvFilePath is the generated env file location. It is empty when the app
// runs without a data directory (tests, portable runs); the variables still
// reach the child through its environment.
func (a *App) agyEnvFilePath() string {
	if strings.TrimSpace(a.DataDir) == "" {
		return ""
	}
	return filepath.Join(a.DataDir, agyprovider.EnvFileName)
}

// refreshAgyEnvFile rewrites the env file from the saved provider. A disabled
// provider removes it so stale credentials do not survive a settings change.
// The file carries the bridge URL when one is running, exactly like the launch
// environment, so a --env-file launch reaches the same gateway.
func (a *App) refreshAgyEnvFile() error {
	path := a.agyEnvFilePath()
	if path == "" {
		return nil
	}
	config := a.AgyProvider.Normalize()
	url, err := a.agyGatewayURL(config)
	if err != nil {
		return err
	}
	if url != "" {
		config.BaseURL = url
	}
	return config.SaveEnvFile(path)
}

// loadAgyProviderDraft copies the saved provider into the settings editor.
// Closing and reopening the panel therefore discards unsaved edits.
func (a *App) loadAgyProviderDraft() {
	a.AgyProviderDraft = a.AgyProvider.Normalize()
	a.AgyProviderModelInput = ""
	a.AgyProviderModelsFetch = ""
	a.AgyProviderNotice = ""
	a.syncAgyProviderReasoningText()
}

// saveAgyProvider validates the editor, persists it, rewrites the env file and
// rebuilds the agy launch spec. Existing gateway connections use the updated
// bridge configuration on their next request; child environments stay intact.
func (a *App) saveAgyProvider() {
	draft := a.AgyProviderDraft.Normalize()
	// The editor owns the entries; Models is derived from them.
	draft.Models = agyprovider.ModelIDs(draft.ModelEntries)
	if err := draft.Validate(); err != nil {
		a.AgyProviderNotice = "⚠ " + err.Error()
		return
	}
	// A provider that newly needs a bridge starts one before the settings are
	// saved, so a broken base URL or header is reported here instead of at the
	// next launch. The bridge is reused when nothing relevant changed.
	if _, err := a.agyGatewayURL(draft); err != nil {
		a.AgyProviderNotice = "⚠ " + Tf("The local gateway did not start: %s", err.Error())
		return
	}
	a.AgyProviderDraft = draft
	a.AgyProvider = draft
	a.syncAgyProviderReasoningText()
	a.persistSettings()
	fileErr := a.refreshAgyEnvFile()
	if err := a.applyAgyProvider(); err != nil {
		a.AgyProviderNotice = "⚠ " + Tf("Saved, but the Antigravity launch spec failed: %s", err.Error())
		return
	}
	if fileErr != nil {
		a.AgyProviderNotice = "⚠ " + Tf("Saved, but the Antigravity env file failed: %s", fileErr.Error())
		return
	}
	if draft.Enabled {
		a.AgyProviderNotice = T("Saved. Connected gateway sessions use these settings on their next request; new Antigravity sessions use this provider.")
	} else {
		a.AgyProviderNotice = T("Saved. New Antigravity sessions use your own login.")
	}
}

// applyAgyProvider rebuilds the catalog entry for Antigravity from the
// pristine login environment. Discovery applies the provider when discovery
// later completes; an injected-agent test or a not-yet-resolved environment
// simply keeps the saved settings for the next launch.
func (a *App) applyAgyProvider() error {
	if a.injectedAgents || a.Env.AgyPath == "" {
		return nil
	}
	spec, err := agent.AgyLaunchSpec(a.Env, a.agyProvider())
	if err != nil {
		return err
	}
	found := false
	for i := range a.Agents {
		if a.Agents[i].ID == agent.AgyID {
			a.Agents[i] = spec
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	for _, chat := range a.Chats {
		if chat.Session == nil && chat.Agent.ID == agent.AgyID {
			chat.Agent = spec
		}
	}
	// The endpoint decides which models and thinking levels exist, so cached
	// options no longer describe this agent.
	delete(a.AgentConfigs, agent.AgyID)
	delete(a.AgentModes, agent.AgyID)
	if _, ok := a.AgentModelConfigs[agent.AgyID]; ok {
		delete(a.AgentModelConfigs, agent.AgyID)
		a.saveModelConfigs()
	}
	if a.agentConfigAt != nil {
		delete(a.agentConfigAt, agent.AgyID)
	}
	a.probeAgentConfig(spec, true)
	return nil
}

// agyProviderChoice draws one radio-style choice of a settings field and saves
// the field's value in the draft. The values are small enums, so the settings
// panel writes them straight into the draft and the Save button persists it.
func (a *App) agyProviderChoice(c *mui.Context, field, value, label string) {
	var selected bool
	switch field {
	case "protocol":
		selected = string(a.AgyProviderDraft.EffectiveProtocol()) == value
	case "streaming":
		selected = string(a.AgyProviderDraft.EffectiveStreaming()) == value
	case "tools":
		selected = string(a.AgyProviderDraft.EffectiveTools()) == value
	}
	t := c.Theme()
	choice := quietButton(c, label).FontSize(11).Role(mui.RoleRadio).AccessSelected(selected)
	if selected {
		choice.Background(t.Accent).TextColor(t.AccentText)
	} else {
		choice.Border(1, t.Border)
	}
	if !choice.Clicked() {
		return
	}
	switch field {
	case "protocol":
		a.AgyProviderDraft.Protocol = agyprovider.Protocol(value)
	case "streaming":
		a.AgyProviderDraft.Streaming = agyprovider.StreamingMode(value)
	case "tools":
		a.AgyProviderDraft.Tools = agyprovider.ToolPolicy(value)
	}
	a.AgyProviderNotice = ""
}

// agyProviderBasePlaceholder suggests the URL shape of the selected protocol.
func (a *App) agyProviderBasePlaceholder() string {
	switch a.AgyProviderDraft.EffectiveProtocol() {
	case agyprovider.ProtocolOpenAI:
		return "https://api.openai.com/v1"
	case agyprovider.ProtocolAnthropic:
		return "https://api.anthropic.com/v1"
	}
	return "https://your-custom-provider.com/v1beta"
}

// agyProviderModelNote explains where an empty model list comes from.
func (a *App) agyProviderModelNote() string {
	if len(a.agyDraftModels()) > 0 {
		return T("agy is served exactly this list. The endpoint's own catalog is not read, so a model that is not here cannot be picked.")
	}
	switch a.AgyProviderDraft.EffectiveProtocol() {
	case agyprovider.ProtocolOpenAI:
		return T("Model list: with the editor empty, the local gateway reads GET <base>/models and hands it to agy. If that call fails, agy keeps its three built-in gateway models, so fetching or typing the ids here is the reliable choice.")
	case agyprovider.ProtocolAnthropic:
		return T("Model list: Anthropic's API has no catalog call, so type the model ids here. With the editor empty agy keeps its three built-in gateway models.")
	}
	return T("Model list: with the editor empty, agy reads GET <base>/models itself. Fetching here fills the editor from the same endpoint, and saving serves that list instead. If the endpoint lists nothing, agy offers three built-in gateway models.")
}

func agyProviderProtocolLabel(protocol agyprovider.Protocol) string {
	switch protocol {
	case agyprovider.ProtocolOpenAI:
		return T("OpenAI compatible")
	case agyprovider.ProtocolAnthropic:
		return T("Anthropic compatible")
	}
	return T("Gemini compatible")
}

func agyProviderStreamingLabel(mode agyprovider.StreamingMode) string {
	if mode == agyprovider.StreamingAlways {
		return T("Always (non-streaming upstream)")
	}
	return T("Auto")
}

func agyProviderToolsLabel(policy agyprovider.ToolPolicy) string {
	if policy == agyprovider.ToolDrop {
		return T("Drop")
	}
	return T("Passthrough")
}

func (a *App) agyProviderSettings(c *mui.Context) {
	t := c.Theme()
	mui.Column(c).Gap(10).Children(func() {
		mui.Text(c, T("Antigravity provider")).FontSize(15).Bold()
		mutedText(c, T("Use a custom Gemini, OpenAI or Anthropic endpoint. Configure model ids and reasoning efforts below. Your Antigravity login and settings are not changed."), 10)

		mui.Row(c).Gap(12).AlignItems(mui.Center).Padding(10, 12).Radius(8).
			Background(t.Surface).Children(func() {
			mui.Column(c).Gap(3).Grow(1).Children(func() {
				settingsHeading(c, T("Custom provider"), T("Off keeps the login and endpoint agy uses on its own."))
			})
			sw := mui.Switch(c, &a.AgyProviderDraft.Enabled).Label(T("Toggle custom Antigravity provider"))
			if sw.Changed() {
				a.AgyProviderNotice = ""
			}
		})

		mui.Column(c).Gap(4).Children(func() {
			settingsHeading(c, T("Protocol"), T("Gemini requires a Gemini-compatible API. OpenAI and Anthropic requests are translated by a local gateway. The reasoning effort you enter for each model overrides agy's own settings."))
			mui.Row(c).Gap(8).Wrap().Children(func() {
				for _, protocol := range agyprovider.ProtocolOptions() {
					a.agyProviderChoice(c, "protocol", string(protocol), agyProviderProtocolLabel(protocol))
				}
			})
		})

		mui.Column(c).Gap(4).Children(func() {
			settingsHeading(c, T("Streaming"), T("Auto relays the endpoint's own stream and replays a complete answer as frames when the endpoint cannot stream. Always asks for a complete answer and replays it as Gemini frames, which an endpoint that only implements the non-streaming call needs."))
			mui.Row(c).Gap(8).Wrap().Children(func() {
				for _, mode := range agyprovider.StreamingOptions() {
					a.agyProviderChoice(c, "streaming", string(mode), agyProviderStreamingLabel(mode))
				}
			})
			if a.AgyProviderDraft.EffectiveProtocol() == agyprovider.ProtocolGemini && a.AgyProviderDraft.EffectiveStreaming() == agyprovider.StreamingAlways {
				mutedText(c, T("Streaming and Tools only apply to the OpenAI and Anthropic protocols."), 9)
			}
		})

		mui.Column(c).Gap(4).Children(func() {
			settingsHeading(c, T("Tools"), T("Passthrough sends agy's own tools (read, write, search, command, tasks) and returns the model's function calls, so agy runs them in its own process. Drop hides them: the model can only chat, which is the safe choice for an endpoint whose tool calls never converge."))
			mui.Row(c).Gap(8).Wrap().Children(func() {
				for _, policy := range agyprovider.ToolOptions() {
					a.agyProviderChoice(c, "tools", string(policy), agyProviderToolsLabel(policy))
				}
			})
			if a.AgyProviderDraft.EffectiveTools() == agyprovider.ToolDrop {
				mutedText(c, T("With tools dropped a turn can only answer in text; agy's editing, search and terminal tools are unavailable."), 9)
			}
		})

		settingsHeading(c, T("Base URL"), T("Gemini: for example https://your-custom-provider.com/v1beta. OpenAI: for example https://api.openai.com/v1. Anthropic: for example https://api.anthropic.com/v1. The endpoint's model catalog is used only when the list below is empty."))
		base := mui.TextInput(c, &a.AgyProviderDraft.BaseURL).
			Label(T("Base URL")).
			Placeholder(a.agyProviderBasePlaceholder())
		if base.Changed() {
			a.AgyProviderNotice = ""
		}

		mui.Column(c).Gap(4).Children(func() {
			settingsHeading(c, T("Models"), T("The list agy shows in its model picker. When it is not empty, agy gets exactly these ids and this endpoint's own catalog is not read; when it is empty, agy asks the endpoint (Gemini) or the local gateway (OpenAI, Anthropic). Fetch fills the list from the endpoint once, so you can start from what it serves and then remove entries."))
			a.agyProviderModelList(c)
			mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
				fetching := a.fetchingAgyModels()
				fetch := quietButton(c, T("Fetch models"))
				fetch.Disabled(fetching)
				if fetch.Clicked() && !fetching {
					a.fetchAgyModels()
				}
				clear := quietButton(c, T("Clear list"))
				clear.Disabled(len(a.AgyProviderDraft.ModelEntries) == 0)
				if clear.Clicked() {
					a.setAgyDraftModels(nil)
					a.syncAgyProviderReasoningText()
					a.AgyProviderNotice = ""
				}
				if status := a.agyModelFetchStatus(); status != "" {
					caption(c, status)
				}
			})
			mutedText(c, a.agyProviderModelNote(), 9)
		})

		settingsHeading(c, T("API key"), T("Sent as Authorization: Bearer. Optional when the gateway authenticates with a header instead. It is stored in settings.json (mode 0600) and in the generated env file, never in a command line."))
		key := mui.TextInput(c, &a.AgyProviderDraft.APIKey).
			Label(T("API key")).
			Placeholder(T("Optional when the gateway uses a header instead")).
			Password()
		if key.Changed() {
			a.AgyProviderNotice = ""
		}

		settingsHeading(c, T("Extra headers"), T("One Name: Value per line, sent with every gateway request. Use this for gateways that expect their own key header, for example x-api-key."))
		headers := mui.TextAreaBase(c, &a.AgyProviderDraft.Headers).
			Label(T("Extra headers")).
			Placeholder(T("One Name: Value per line, for example:\nx-api-key: your-key")).
			Lines(2, 5).
			Padding(6, 8).
			FontSize(11).
			Radius(t.Radius).
			Border(1, t.Border).
			Background(t.Background)
		if headers.Changed() {
			a.AgyProviderNotice = ""
		}

		settingsHeading(c, T("Extra variables"), T("Other environment variables for the agy process, one KEY=VALUE per line. A line that repeats a gateway variable is ignored."))
		extra := mui.TextAreaBase(c, &a.AgyProviderDraft.ExtraEnv).
			Label(T("Extra variables")).
			Placeholder(T("One KEY=VALUE per line, for example:\nHTTP_PROXY=http://127.0.0.1:7890")).
			Lines(2, 5).
			Padding(6, 8).
			FontSize(11).
			Radius(t.Radius).
			Border(1, t.Border).
			Background(t.Background)
		if extra.Changed() {
			a.AgyProviderNotice = ""
		}

		mutedText(c, T("New agy processes read the generated env file with --env-file when the installed CLI supports it; otherwise the same variables are exported to their environment. Delete the provider to remove the file."), 9)
		if path := a.agyEnvFilePath(); path != "" {
			mutedText(c, Tf("Env file: %s", path), 9).Selectable()
		}

		mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
			if primaryButton(c, T("Save provider")).Clicked() {
				a.saveAgyProvider()
			}
			caption(c, T("Saving updates connected gateway sessions on their next request. Disabling applies to new sessions."))
		})
		if notice := strings.TrimSpace(a.AgyProviderNotice); notice != "" {
			if strings.HasPrefix(notice, "⚠") {
				mui.Text(c, notice).FontSize(10).TextColor(t.Danger).Selectable()
			} else {
				mutedText(c, notice, 10).Selectable()
			}
		}
	})
}

// agyProviderModelList draws the model ids and their reasoning input fields.
func (a *App) agyProviderModelList(c *mui.Context) {
	t := c.Theme()
	entries := a.AgyProviderDraft.ModelEntries
	mui.Column(c).Gap(1).Children(func() {
		if len(entries) == 0 {
			mutedText(c, T("No models yet. Add one below, or fetch the endpoint's catalog."), 9)
		}
		for i, entry := range entries {
			i, entry := i, entry
			row := mui.Column(c).Gap(4).FillWidth().Padding(6, 8).Radius(6)
			row.Children(func() {
				mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Children(func() {
					mui.Text(c, entry.ID).
						FontSize(10).Bold().Grow(1).MinWidth(0).Shrink(1).SingleLine().
						Tooltip(entry.ID)
					remove := quietButton(c, T("Remove")).FontSize(9).TextColor(t.Danger)
					remove.Label(Tf("Remove %s from the model list", entry.ID))
					if remove.Clicked() {
						a.agyRemoveModel(i)
					}
				})
				a.agyProviderModelReasoning(c, i, entry)
			})
		}
	})
	mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
		input := mui.TextInput(c, &a.AgyProviderModelInput).
			Label(T("Model id")).
			Placeholder("vendor/model-id")
		if input.Changed() {
			a.AgyProviderNotice = ""
		}
		if input.Submitted() && strings.TrimSpace(a.AgyProviderModelInput) != "" {
			a.agyAddModel()
		}
		add := quietButton(c, T("Add model"))
		add.Disabled(strings.TrimSpace(a.AgyProviderModelInput) == "")
		if add.Clicked() {
			a.agyAddModel()
		}
	})
}

// agyProviderModelReasoning draws one model's reasoning effort as a free-text
// field. The user supplies the value their endpoint accepts.
func (a *App) agyProviderModelReasoning(c *mui.Context, index int, entry agyprovider.ModelEntry) {
	if a.AgyProviderReasoning == nil {
		a.AgyProviderReasoning = make(map[string]string)
	}
	if _, ok := a.AgyProviderReasoning[entry.ID]; !ok {
		a.AgyProviderReasoning[entry.ID] = entry.Reasoning
	}
	// Keep the untrimmed editor text while the normalized draft is updated.
	text := a.AgyProviderReasoning[entry.ID]
	input := mui.TextInput(c, &text).
		Label(T("Reasoning effort")).
		Placeholder(T("Empty: the endpoint decides"))
	if input.Changed() && text != a.AgyProviderReasoning[entry.ID] {
		a.AgyProviderReasoning[entry.ID] = text
		a.agySetModelReasoning(index, text)
	}
	if index >= 0 && index < len(a.AgyProviderDraft.ModelEntries) {
		entry = a.AgyProviderDraft.ModelEntries[index]
	}
	mui.Row(c).Gap(6).Wrap().AlignItems(mui.Center).Children(func() {
		all := quietButton(c, T("Use for every model")).FontSize(9)
		all.Disabled(len(a.AgyProviderDraft.ModelEntries) < 2 || entry.Reasoning == "")
		if all.Clicked() {
			a.agySetAllModelReasoning(entry.Reasoning)
			a.syncAgyProviderReasoningText()
		}
		clear := quietButton(c, T("Endpoint default")).FontSize(9)
		clear.Disabled(entry.Reasoning == "")
		if clear.Clicked() {
			a.AgyProviderReasoning[entry.ID] = ""
			a.agySetModelReasoning(index, "")
		}
	})
	caption(c, T("Enter the reasoning effort your endpoint accepts. This value overrides agy's reasoning settings on every request."))
}

// syncAgyProviderReasoningText refreshes the per-model editor fields from the
// draft, for the edits made on all rows at once.
func (a *App) syncAgyProviderReasoningText() {
	a.AgyProviderReasoning = make(map[string]string, len(a.AgyProviderDraft.ModelEntries))
	for _, entry := range a.AgyProviderDraft.ModelEntries {
		a.AgyProviderReasoning[entry.ID] = entry.Reasoning
	}
}
