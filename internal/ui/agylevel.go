package ui

import (
	"github.com/reed/acp-gui/internal/acp"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/agybridge"
	"github.com/reed/acp-gui/internal/agyprovider"
	"github.com/reed/acp-gui/internal/archive"
)

const (
	agyReasoningID      = "agy_gateway_effort"
	agyReasoningDefault = "default"
)

type agyChatGateway struct {
	server   *agybridge.Server
	provider agyprovider.Config
}

// Only launches that use reasoning mappings need a private listener. agy
// doesn't transmit a session id or a selected thought_level in gateway mode.
func (a *App) startAgyChatGateway(spec agent.LaunchSpec) (*agyChatGateway, error) {
	if spec.ID != agent.AgyID || spec.AuthMethod != agyprovider.AuthMethod {
		return nil, nil
	}
	provider := a.AgyProvider.Normalize()
	if !provider.Enabled {
		return nil, nil
	}
	for _, entry := range provider.ModelEntries {
		if len(entry.ReasoningMapping) > 0 {
			config := agyBridgeConfig(provider)
			server, err := agybridge.Start(config)
			if err != nil {
				return nil, err
			}
			return &agyChatGateway{server: server, provider: provider}, nil
		}
	}
	return nil, nil
}

func modelConfigValue(options []acp.ConfigOption) string {
	if option := acp.ModelOption(options); option != nil {
		return option.CurrentValue
	}
	return ""
}

// withAgyReasoning adds a local picker when the gateway has a mapping for
// this model and the agent doesn't expose a native Thinking option.
func (a *App) withAgyReasoning(chat *Chat, options []acp.ConfigOption) []acp.ConfigOption {
	if chat.Agent.ID != agent.AgyID {
		return options
	}
	if native := acp.ThinkingOption(options); native != nil && len(native.Options) > 0 {
		return options
	}
	provider := a.AgyProvider
	if chat.Session != nil {
		if chat.agyGateway == nil {
			return options
		}
		provider = chat.agyGateway.provider
	}
	if !provider.Enabled {
		return options
	}
	model := modelConfigValue(options)
	mapping := agyprovider.MappingFor(provider.ModelEntries, model)
	choices := []acp.ConfigOptionValue{{Value: agyReasoningDefault, Name: T("Endpoint default")}}
	current := agyReasoningDefault
	for _, level := range agyprovider.ReasoningLevels {
		if value := mapping[level]; value != "" {
			choices = append(choices, acp.ConfigOptionValue{Value: level, Name: agyReasoningTitle(level) + " → " + value})
			if chat.agyReasoning.Model == model && chat.agyReasoning.Level == level {
				current = level
			}
		}
	}
	if len(choices) == 1 {
		return options
	}
	out := make([]acp.ConfigOption, 0, len(options)+1)
	for _, option := range options {
		if !acp.IsThinkingOption(option) {
			out = append(out, option)
		}
	}
	return append(out, acp.ConfigOption{
		ID: agyReasoningID, Name: T("Thinking"), Category: "thought_level", Type: "select",
		CurrentValue: current, Options: choices,
	})
}

func (a *App) setAgyReasoning(chat *Chat, level string) {
	options := a.chatConfigOptions(chat)
	thinking := acp.ThinkingOption(options)
	if thinking == nil || thinking.ID != agyReasoningID || !configHasChoice(*thinking, level) {
		return
	}
	chat.agyReasoning = archive.ReasoningChoice{}
	if level != agyReasoningDefault {
		chat.agyReasoning = archive.ReasoningChoice{Model: modelConfigValue(options), Level: level}
	}
	a.rememberSelection(chat)
	a.rememberAgyReasoning(chat)
}

func (a *App) rememberAgyReasoning(chat *Chat) {
	if chat.Agent.ID == agent.AgyID {
		if index := a.archiveIndex(chat.Agent.ID, chat.Info.SessionID); index >= 0 && a.Archived[index].AgyReasoning != chat.agyReasoning {
			a.Archived[index].AgyReasoning = chat.agyReasoning
			a.saveArchive()
		}
	}
}

func (a *App) archivedAgyReasoning(chat *Chat, sessionID string) archive.ReasoningChoice {
	if chat.Agent.ID == agent.AgyID {
		if index := a.archiveIndex(chat.Agent.ID, sessionID); index >= 0 {
			return a.Archived[index].AgyReasoning
		}
	}
	return archive.ReasoningChoice{}
}

// prepareAgyReasoning resolves the displayed slot against the launch's
// mapping before sending the turn. The bridge also checks the request model.
func (a *App) prepareAgyReasoning(chat *Chat) {
	if chat.agyGateway == nil {
		return
	}
	options := a.chatConfigOptions(chat)
	model := modelConfigValue(options)
	var effort string
	if thinking := acp.ThinkingOption(options); thinking != nil && thinking.CurrentValue != agyReasoningDefault {
		effort = agyprovider.MappingFor(chat.agyGateway.provider.ModelEntries, model)[thinking.CurrentValue]
	}
	chat.agyGateway.server.SetReasoning(model, effort)
}
