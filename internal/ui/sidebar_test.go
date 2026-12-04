package ui

import (
	"context"
	"testing"

	"github.com/reed/acp-gui/internal/agent"
	"github.com/reed/acp-gui/internal/i18n"
)

// TestAgentStatusTipTranslatesDiscovery checks the sidebar row tooltip: the
// reasons discovery writes are in the app's language, the version stays data,
// and an agent's own stderr is shown as it came.
func TestAgentStatusTipTranslatesDiscovery(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	i18n.Set(i18n.Chinese)

	cases := []struct {
		name   string
		status AgentStatus
		detail string
		want   string
	}{
		{
			name:   "detail that already names the agent keeps one name",
			status: AgentStatus{Name: "pi", Status: AgentMissing},
			detail: "pi: pi was not found in the login shell PATH",
			want:   "pi: 登录 shell 的 PATH 中未找到 pi",
		},
		{
			name:   "version found on the machine stays data",
			status: AgentStatus{Name: "Command Code", Status: AgentMissing},
			detail: "command-code needs Node.js 22+, found 20.11.0",
			want:   "Command Code: command-code 需要 Node.js 22+，当前为 20.11.0",
		},
		{
			name:   "agent stderr is not translated",
			status: AgentStatus{Name: "Codex", Status: AgentNotACP},
			detail: "codex: boom",
			want:   "codex: boom",
		},
		{
			name:   "app message keeps the row name",
			status: AgentStatus{Name: "OpenCode", Status: AgentError},
			detail: "initialize probe timed out after 5s",
			want:   "OpenCode: 初始化探测在 5 秒后超时",
		},
	}
	for _, tc := range cases {
		if got := agentStatusTip(tc.status, tc.detail); got != tc.want {
			t.Errorf("%s: tip = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestNotInstalledReasonsAreTranslated runs real launch resolution with every
// builtin tool missing and checks the reasons a not-installed row can show are
// in the catalog, so a new message cannot ship in English only.
func TestNotInstalledReasonsAreTranslated(t *testing.T) {
	resources, resolve, _ := fakeDiscoveryEnvironment(t,
		"node", "pi", "command-code", "codex", "opencode", "agy")
	env := agent.ResolveEnvironment(context.Background(), resolve)
	results := agent.BuiltinLaunchResults(resources, env, nil, nil)

	t.Cleanup(func() { i18n.Set(i18n.English) })
	i18n.Set(i18n.Chinese)

	for _, result := range results {
		if result.Err == nil {
			t.Errorf("%s resolved without its tools", result.ID)
			continue
		}
		detail := result.Err.Error()
		if got := agentDetailText(detail); got == detail {
			t.Errorf("%s: %q has no Chinese translation", result.ID, detail)
		}
	}
}
