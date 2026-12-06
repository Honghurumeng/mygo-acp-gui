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
	if needsAgyBridge(config) {
		url, err := a.agyGatewayURL(config)
		if err != nil {
			return nil
		}
		config.BaseURL = url
	} else {
		a.closeAgyBridge()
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
	if needsAgyBridge(config) {
		url, err := a.agyGatewayURL(config)
		if err != nil {
			return err
		}
		config.BaseURL = url
	}
	return config.SaveEnvFile(path)
}

// loadAgyProviderDraft copies the saved provider into the settings editor.
// Closing and reopening the panel therefore discards unsaved edits.
func (a *App) loadAgyProviderDraft() {
	a.AgyProviderDraft = a.AgyProvider.Normalize()
	a.AgyProviderModelEditing = -1
	a.AgyProviderModelInput = ""
	a.AgyProviderModelsFetch = ""
	a.AgyProviderNotice = ""
}

// saveAgyProvider validates the editor, persists it, rewrites the env file and
// rebuilds the agy launch spec. Only new agy processes use the change; an
// already connected session keeps the environment it started with.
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
	if needsAgyBridge(draft) {
		if _, err := a.agyGatewayURL(draft); err != nil {
			a.AgyProviderNotice = "⚠ " + Tf("The local gateway did not start: %s", err.Error())
			return
		}
	} else {
		a.closeAgyBridge()
	}
	a.AgyProviderDraft = draft
	a.AgyProvider = draft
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
		a.AgyProviderNotice = T("Saved. New Antigravity sessions use this provider.")
	} else {
		a.AgyProviderNotice = T("Saved. Antigravity uses your own login again.")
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
		mutedText(c, T("Run Antigravity against a Gemini-compatible gateway instead of its own login. The app starts agy with the gateway variables and authenticates the ACP session with its gateway method; your Antigravity login and settings are not changed. The model list comes from the endpoint's /v1beta/models."), 10)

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
			settingsHeading(c, T("Protocol"), T("Gemini: agy calls the endpoint directly, so it must implement GET <base>/v1beta/models and POST <base>/v1beta/models/<model>:streamGenerateContent. OpenAI and Anthropic: the app runs a loopback Gemini gateway in front of the endpoint and translates every turn, including models agy cannot list."))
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
				mutedText(c, T("A Gemini endpoint is called by agy itself, so Streaming and Tools only apply to the OpenAI and Anthropic protocols."), 9)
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

		settingsHeading(c, T("Base URL"), T("Gemini: the API root, for example https://your-custom-provider.com/v1beta. OpenAI: the OpenAI base URL, for example https://api.openai.com/v1. Anthropic: the Anthropic base URL, for example https://api.anthropic.com/v1. agy reads the model list from this endpoint, so the model picker follows what it serves."))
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
					a.AgyProviderModelEditing = -1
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
			caption(c, T("Saving updates new Antigravity processes only."))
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

// agyProviderModelList draws the model list as rows: the id, a levels line and
// per-row actions. A row expands into the thinking levels the model accepts,
// which are what the bridge forwards as the endpoint's reasoning effort.
func (a *App) agyProviderModelList(c *mui.Context) {
	t := c.Theme()
	entries := a.AgyProviderDraft.ModelEntries
	mui.Column(c).Gap(1).Children(func() {
		if len(entries) == 0 {
			mutedText(c, T("No models yet. Add one below, or fetch the endpoint's catalog."), 9)
		}
		for i, entry := range entries {
			i, entry := i, entry
			row := mui.Column(c).Gap(2).FillWidth().Padding(6, 8).Radius(6)
			if i == a.AgyProviderModelEditing {
				row.Background(t.Surface)
			}
			row.Children(func() {
				mui.Row(c).FillWidth().Gap(8).AlignItems(mui.Center).Children(func() {
					mui.Text(c, entry.ID).
						FontSize(10).Bold().Grow(1).MinWidth(0).Shrink(1).SingleLine().
						Tooltip(entry.ID)
					levels := quietButton(c, T("Thinking levels")).FontSize(9)
					levels.Label(Tf("Edit thinking levels for %s", entry.ID))
					if len(entry.Levels) > 0 {
						levels.Border(1, t.Accent)
					} else {
						levels.Border(1, t.Border)
					}
					if levels.Clicked() {
						if a.AgyProviderModelEditing == i {
							a.AgyProviderModelEditing = -1
						} else {
							a.AgyProviderModelEditing = i
						}
					}
					remove := quietButton(c, T("Remove")).FontSize(9).TextColor(t.Danger)
					remove.Label(Tf("Remove %s from the model list", entry.ID))
					if remove.Clicked() {
						a.agyRemoveModel(i)
					}
				})
				mutedText(c, agyModelLevelsLabel(entry), 9)
				if i == a.AgyProviderModelEditing {
					a.agyProviderModelLevels(c, i, entry)
				}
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

// agyProviderModelLevels draws one model's thinking levels as toggles. An empty
// selection means the endpoint decides, which is what a model the endpoint does
// not report levels for needs.
func (a *App) agyProviderModelLevels(c *mui.Context, index int, entry agyprovider.ModelEntry) {
	t := c.Theme()
	mui.Row(c).Gap(6).Wrap().AlignItems(mui.Center).Children(func() {
		for _, level := range agyprovider.ReasoningLevels {
			level := level
			selected := containsLevel(entry.Levels, level)
			choice := quietButton(c, agyReasoningTitle(level)).FontSize(9).Role(mui.RoleCheckBox).AccessSelected(selected)
			if selected {
				choice.Background(t.Accent).TextColor(t.AccentText)
			} else {
				choice.Border(1, t.Border)
			}
			if choice.Clicked() {
				a.agyToggleModelLevel(index, level)
			}
		}
	})
	mui.Row(c).Gap(8).AlignItems(mui.Center).Children(func() {
		all := quietButton(c, T("Use for every model")).FontSize(9)
		all.Disabled(len(a.AgyProviderDraft.ModelEntries) == 0)
		if all.Clicked() {
			a.agySetAllModelLevels(entry.Levels)
		}
		clear := quietButton(c, T("Endpoint default")).FontSize(9)
		clear.Disabled(len(entry.Levels) == 0)
		if clear.Clicked() {
			a.agySetModelLevels(index, nil)
		}
		caption(c, T("The picked level is what the endpoint receives as its reasoning effort."))
	})
}

// agySetModelLevels replaces one model's level list.
func (a *App) agySetModelLevels(index int, levels []string) {
	entries := append([]agyprovider.ModelEntry(nil), a.AgyProviderDraft.ModelEntries...)
	if index < 0 || index >= len(entries) {
		return
	}
	entries[index].Levels = agyprovider.NormalizeReasons(levels)
	a.setAgyDraftModels(entries)
	a.AgyProviderNotice = ""
}

// containsLevel reports whether one level list already holds a level.
func containsLevel(levels []string, want string) bool {
	for _, level := range levels {
		if level == want {
			return true
		}
	}
	return false
}
