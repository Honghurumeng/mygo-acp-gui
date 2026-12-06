package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/reed/acp-gui/internal/agybridge"
	"github.com/reed/acp-gui/internal/agyprovider"
)

// agyBridge runs the local Gemini gateway agy needs when the Antigravity
// provider speaks a different protocol than agy's own. The gateway lives as
// long as its settings do: one bridge serves every agy process the app starts
// from the same provider, and changing the provider replaces it. Sessions that
// are already running keep the URL they were started with; the bridge therefore
// stops only when the settings change or the app quits. `agyBridgeClose` ends
// the current one.
type agyBridge struct {
	mu     sync.Mutex
	key    string
	server *agybridge.Server
}

// gatewayURL returns the URL agy has to use for this provider. A Gemini
// endpoint is used directly; another protocol gets a loopback gateway, which is
// started on first use. An empty URL with a nil error means no bridge is
// needed.
func (a *App) agyGatewayURL(provider agyprovider.Config) (string, error) {
	if !provider.NeedsBridge() {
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
	}
	switch provider.EffectiveProtocol() {
	case agyprovider.ProtocolOpenAI:
		config.Protocol = agybridge.ProtocolOpenAI
	case agyprovider.ProtocolAnthropic:
		config.Protocol = agybridge.ProtocolAnthropic
	default:
		return agybridge.Config{}, fmt.Errorf("agybridge: the Gemini protocol needs no bridge")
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
	}, "\x00")
}
