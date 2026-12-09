package ui

import (
	"fmt"
	"math"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
	"github.com/reed/acp-gui/internal/session"
)

func TestSubagentDetailHeadingsFollowConversationFont(t *testing.T) {
	previous := i18n.Language()
	t.Cleanup(func() { i18n.Set(previous) })
	for _, language := range []struct {
		id       string
		headings [2]string
	}{
		{i18n.English, [2]string{"Task sent to the subagent", "Result returned by the subagent"}},
		{i18n.Chinese, [2]string{"发送给子代理的任务", "子代理返回的结果"}},
	} {
		for _, textScale := range []float32{1, 1.5} {
			t.Run(fmt.Sprintf("%s/textScale=%g", language.id, textScale), func(t *testing.T) {
				app := New(Options{Workspace: t.TempDir(), Agents: []agent.LaunchSpec{}})
				t.Cleanup(func() {
					app.Shutdown()
					app.Flush()
				})
				app.setLanguage(language.id)
				app.MD.Reveal = &markdown.Reveal{Unit: markdown.AtOnce}
				chat := current(app)
				chat.Plan = []session.PlanEntry{{
					Content: "[subagent] audit docs", Status: "completed", Section: session.PlanSectionAgents,
					Agent: &session.PlanAgent{ID: "audit", Task: "Audit the docs.", Result: "All links resolve."},
				}}
				chat.AgentDetailKey = planAgentKey(chat.Plan[0])
				chat.AgentDetailOpen = true

				var themeSize float32
				tt := mui.NewTesterWith(func(c *mui.Context) {
					app.View(c)
					themeSize = c.Theme().FontSize
				}, 1060, 900, mui.TesterOptions{Preferences: mui.Preferences{TextScale: textScale}})

				// Changing the setting must resize the already-open dialog.
				for _, scale := range []int{100, minFontScale, maxFontScale} {
					app.Fonts.Chat = scale
					tt.Frame()
					if !chat.AgentDetailOpen {
						t.Fatal("font change closed the detail dialog")
					}
					bodySize := scaleFont(themeSize, scale)
					if app.MD.Theme == nil || app.MD.Theme.FontSize != bodySize {
						t.Fatalf("Markdown font = %+v, want %v", app.MD.Theme, bodySize)
					}
					for _, heading := range language.headings {
						bounds, ok := tt.Find(heading)
						if !ok {
							t.Fatalf("missing heading %q; texts: %q", heading, tt.Texts())
						}
						_, wantHeight := mui.ShapeText(heading, mui.Font{Size: bodySize * 1.1, Weight: 700}, 0).Size()
						if math.Abs(float64(bounds.H-wantHeight)) > 0.1 {
							t.Errorf("%d%%: %q height = %v, want %v (body font %v × 1.1)", scale, heading, bounds.H, wantHeight, bodySize)
						}
					}
				}
			})
		}
	}
}
