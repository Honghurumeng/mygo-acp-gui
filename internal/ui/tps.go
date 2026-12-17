package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/session"
)

// piTPSReport is the JSON document the bundled acp-gui-tps extension writes
// through ctx.ui.setStatus. State is "running" or "settled"; a cleared status
// has an empty Text instead. Tokens and ElapsedMs describe the cumulative
// assistant-message generation windows the extension counted (ElapsedMs is
// not the turn's wall clock) and stay in the payload for diagnostics even
// though the GUI draws the speed beside its own elapsed clock.
type piTPSReport struct {
	State     string  `json:"state"`
	TPS       float64 `json:"tps"`
	Tokens    int64   `json:"tokens"`
	ElapsedMs int64   `json:"elapsedMs"`
}

// applyPiStatus consumes the transient extension status pi-acp forwards on
// session_info_update. Only the bundled tokens-per-second extension's key is
// used; a user's own tokens-per-second.ts writes key "tps" and is ignored.
func (a *App) applyPiStatus(chat *Chat, status *session.Status) {
	if chat == nil || status == nil || status.Key != agent.PiTPSStatusKey {
		return
	}
	text := strings.TrimSpace(status.Text)
	if text == "" {
		if chat.turn != nil {
			chat.turn.tps = 0
		}
		return
	}
	var report piTPSReport
	if json.Unmarshal([]byte(text), &report) != nil {
		return
	}
	switch report.State {
	case "running", "settled":
		if !validTPS(report.TPS) || chat.turn == nil {
			return
		}
		chat.turn.tps = report.TPS
		if report.State == "settled" && !chat.Streaming && chat.turn.summary != nil {
			// The extension's settled event can race the prompt result that
			// already wrote the Took row; stamp that row once it exists.
			chat.turn.summary.TPS = report.TPS
			a.recordUserTurnTPS(chat, chat.turn.number, report.TPS)
		}
	case "idle":
		if chat.turn != nil {
			chat.turn.tps = 0
		}
	}
}

func validTPS(tps float64) bool {
	return tps >= 0 && !math.IsNaN(tps) && !math.IsInf(tps, 0)
}

// formatTPS renders a reported output speed as `⚡ 42.1 tok/s`. Unknown,
// zero or corrupt values render empty so other agents show nothing.
func formatTPS(tps float64) string {
	if !validTPS(tps) || tps <= 0 {
		return ""
	}
	return fmt.Sprintf("⚡ %.1f tok/s", tps)
}
