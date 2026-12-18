# Agent 发现

## 范围

**不做 ACP registry 全量发现**，也不扫描本机所有可能的 agent。应用只支持**内置表**里的 agent，目前五个：

| id | 名称 | 启动方式 |
| --- | --- | --- |
| `pi` | pi | vendored `pi-acp` bundle；需要系统 Node 22+ 和 PATH 上的 `pi`（见 [pi.md](pi.md)） |
| `command-code` | Command Code | `command-code acp` |
| `codex` | Codex | vendored `codex-acp` bundle + `CODEX_PATH` 指向系统 `codex`；需要 Node 22+（见 [codex.md](codex.md)） |
| `opencode` | OpenCode | `opencode acp`；不需要 Node（见 [opencode.md](opencode.md)） |
| `agy` | Antigravity | `agy acp`；不需要 Node；供应商开启时注入 gateway 变量并 `authenticate("gateway")`（见 [agy.md](agy.md)） |

- 不联网拉取/刷新 agent 目录，不内置 `registry.json`；只为内置表里已定位到的 CLI 查询版本来源（npm 或 agent 自己的纯文本 manifest），结果仅用于“有新版本”提示（见下文“更新检测”）。
- 不扫描 npm / pnpm / bun / uv 全局包，不导入 Zed `agent_servers`。
- 不自动安装 agent；未安装时只显示安装提示。
- 新增 agent = 修改内置表 + 测试 + 发版；运行时不会发现表外的 agent。

`command-code`、`codex`、`opencode` 和 `agy` 是本机已验证的另外四个 agent；其余 agent 不进入默认实现范围。

## 内置表

内置表是编译进 `internal/agent` 的 Go 常量，不读资源文件，也不合并用户覆盖。每条需要：

```go
type BuiltinAgent struct {
	ID          string
	Name        string
	InstallHint string
}
```

具体 command/args/version 在 `BuiltinLaunchResults` 里按 ID 分派（pi / codex 是 vendored 特例）。示意：

| id | command | args | versionArgs | installHint |
| --- | --- | --- | --- | --- |
| `pi` | （vendored，不走 command） | — | `pi --version` / `node --version` | 见 pi.md |
| `command-code` | `command-code` | `acp` | `--version` | 以官方安装文档为准；需要 Node 22+ |
| `codex` | （vendored，不走 command） | — | `codex --version` / `node --version` | 安装 Node 22+ 和 Codex CLI，然后 `codex login`；见 codex.md |
| `opencode` | `opencode` | `acp` | `--version` | 以官方安装文档为准；不需要 Node；见 opencode.md |
| `agy` | `agy` | `acp`（可选 `--env-file`） | `--version` | 安装 Antigravity CLI，然后 `agy acp --login`；不需要 Node；供应商走 gateway 模式；见 agy.md |

pi / codex 是特例：命令由解析后的 `node` + 各自的 vendored bundle 拼成，不使用 `Command` 字段；codex 还要把系统 `codex` 的绝对路径写进 `CODEX_PATH`。Codex 的供应商和模型元数据使用 CLI 自己的配置，应用不注入自定义覆盖。若设置了 Antigravity 供应商，`AgyLaunchSpec` 会注入 gateway 变量、设置 `AuthMethod: "gateway"`（initialize 后调用 ACP `authenticate`），并在安装的 CLI 帮助列出 `--env-file` 时附上生成的 env 文件；探测顺序不变，仍是先 initialize（见 [agy.md](agy.md)）。Node/pi 的定位与版本要求见 [pi.md](pi.md)，Codex 见 [codex.md](codex.md)。

只有五个 agent，所以表保持手写、可读；不引入 JSON 目录、registry 解析或 catalog 包。

## 启动检测

对内置表逐条执行：

1. 解析绝对路径：优先继承交互式登录 shell（`-ilc`）的环境和 `command -v` 结果，使 `.zshrc` / nvm 选择的安装与终端一致；即使非交互 shell 也能找到同名旧版本，仍采用交互结果。交互启动失败或个别工具缺失时，用非交互登录 shell（`-lc`）补齐；已有交互环境不被回退环境覆盖。仍缺失时再查 `PATH`、npm 全局 bin 和常见目录。pi 需要 node、bundle 和 `pi`，command-code 用 `command -v command-code`，codex 需要 node、bundle 和 `codex`，opencode 用 `command -v opencode`（兜底 `~/.opencode/bin`），agy 用 `command -v agy`（兜底 `~/.local/bin`）。command-code 有多份安装时，会扫描 `PATH` 中 `command-code` 与官方包的 `commandcode` bin 别名并并发执行 `--version`，选最高 semver 的候选；版本相同或不可解析时保留登录 shell/`PATH` 顺序靠前的候选。显式 `ACP_GUI_COMMAND_CODE` / `settings.json` 路径覆盖仍是单一候选，不参与改选。
2. 版本：node / pi / command-code / codex / opencode / agy 的 `--version` **并发**执行，每个 3 秒上限；失败只影响版本显示。并发让这段耗时约等于最慢的一个而不是相加，排在最后探测的 agent 也不会因为前面几步慢就丢掉版本号（六个探测共用启动探测的 20 秒预算）。warning 在所有探测结束后按表内顺序追加，文本顺序稳定。
3. `initialize` 探测（5 秒），确认它真的是 ACP agent。
4. 结果写入内存状态；启动异步执行，不阻塞窗口。
5. “重新检测”重跑以上流程。

当前实现：`agent.BuiltinLaunchResults` 解析 pi、command-code、codex、opencode 和 agy 的路径/版本；对每个成功的 spec 并行执行 `session.Probe`（仅 `initialize`，5 秒）。单个 agent 失败只记录状态，不隐藏另一个。侧栏状态行显示 agent 名称、CLI 版本和 `ready` / `not-installed` / `installed-not-acp` / `needs-auth` / `error`；状态行 tooltip 显示不可用原因，发现阶段自己产生的英文提示在 UI 侧翻译（`Node.js 22+ required, found <版本>` 这类句子只翻译固定部分，版本保持数据），agent 自己的 stderr 保持原文；pi 用 `pi --version`，codex 用 `codex --version`，opencode 用 `opencode --version`，agy 用 `agy --version`，不显示 vendored bundle 的 `VERSION`（`initialize.agentInfo.version` 是适配器版本）。状态行右侧的齿轮打开设置面板。

状态定下之后再跑一轮**配置探测**（`session.ProbeConfigModels`）：用临时工作区做 `initialize` + 一次用完即弃的 `session/new`，把 `configOptions` 和 `modes` 分别缓存到内存的 `AgentConfigs[agentID]` / `AgentModes[agentID]`，让输入框在连接前就能选 provider / model / thinking / mode。`session/new` 一返回就先发布模型列表和当前模型的档位，同一个进程再继续扫其余模型。这一轮 30 秒总预算（`session/new` 12 秒、每次模型切换 5 秒）、异步执行，失败只丢缓存，既不延迟启动也不改变状态。

`AgentConfigs` 只是“当前模型”的快照；每个模型自己的 thinking 档位单独存在 `<data>/model-config.json`（`internal/modelconfig`，agent → model → 那次切换后返回的完整 `configOptions`）。启动扫模型时先读这个文件，用 `session/new` 返回的模型列表和它对照：已在文件里的模型不再发 `set_config_option`，只对缺的模型逐个切换并读取，读到一条就落盘一条。缓存完整时启动只做 `session/new`；agent 发了新模型才多花几次切换。超时或切换失败的模型保持缺失，下次启动继续补。

ACP 没有独立的 provider 可用性查询；`session/new` 返回的 model `configOptions` 是 agent 对当前可用模型的声明（例如 pi-acp 只列出已配置凭据的 provider）。因此缓存会持续更新：草稿打开模型面板时异步重读（正常 30 秒节流，缓存为空时 5 秒重试；失败或无 session 时保留旧列表），连接成功后用真实 session 的选项和 modes 覆盖，`config_option_update` / `current_mode_update` / `set_config_option` / `set_mode` / 断开时也同步。刷新后不存在的 provider 或 mode 不再展示。pi-acp v1 把 thinking levels 放在 `modes` 的兼容块，如果全部命中 `thought_level` 选项值，读取时直接丢弃，避免草稿或已连接时出现 stale 的重复 mode。

草稿切到另一个 model 时，优先用 `model-config.json` 里该模型的快照渲染 thinking 和其他随模型变化的选项；模型列表本身仍取最新一次 `session/new` 的结果（新模型可能刚出现）。只有快照缺失（首次启动还没扫到、或切换失败）时才隐藏旧档位并提示 `Connect to load levels`，同时清掉该 model 的 thinking 草稿；Connect 后由真实 session 的 `config_option_update` 给出新档位。已连接会话每次 `set_config_option` / `config_option_update` 也把结果写回这张表，所以手动切过一次的模型不必等下一次启动。

路径覆盖：`ACP_GUI_NODE`、`ACP_GUI_PI`、`ACP_GUI_COMMAND_CODE`、`ACP_GUI_CODEX`、`ACP_GUI_OPENCODE`、`ACP_GUI_AGY` 必须是绝对路径；`ACP_GUI_SHELL` 可换登录 shell。优先级为环境变量 > `settings.json` 的 `paths` > 登录 shell 解析；无效覆盖保留 shell 结果并警告。

## 更新检测（只提示）

发现流程发布状态后，对每个已解析出启动 spec 且有 CLI 版本的内置 agent 并行查一次版本来源：npm registry 的 `dist-tag latest`，或 agent 自己的纯文本更新 manifest：

| id | 版本来源 |
| --- | --- |
| `pi` | `@earendil-works/pi-coding-agent` |
| `command-code` | `command-code` |
| `codex` | `@openai/codex` |
| `opencode` | 按已安装版本分流：`0.x`/`1.x` → `opencode-ai`，`2.x+` → `@opencode/core`（与 CLI 同步发布） |
| `agy` | 官方 auto-updater 的纯文本响应：`https://antigravity-cli-auto-updater-974169037036.us-central1.run.app`（形如 `Stable Version: 1.5.24`） |

- npm 请求 `GET https://registry.npmjs.org/<url.PathEscape(package)>/latest`；`agy` 请求 `GET <manifest URL>` 并按 `version: x.y.z` 解析纯文本。单个请求 5 秒、整轮 8 秒；并发执行，且位于状态发布之后，不阻塞窗口打开。
- 用本地 `--version` 与查到的版本做 semver 比较；只有来源上的版本更新时，才在侧栏状态行下显示 `Update available: vX`，tooltip 提醒由用户自行更新。
- npm 来源的离线、超时、非 JSON、包不存在或版本不可解析都静默忽略：不改变 `AgentStatus.Status`，不写日志，也不把 agent 标成不可用。
- `agy` 的 manifest 没有 API 契约，失败（离线、超时、HTTP 错误、格式变化或没有版本号）会在侧栏该 agent 下显示 `Update check failed`，tooltip 带原因；同样不改变 `AgentStatus.Status`。成功且无新版本时这行消失。
- 只读元数据：不下载包、不安装、不执行更新命令，也不读写本地安装。`Refresh agents` 会随重新发现再查一轮。
- 只检查内置表里 `Package`/`PackageForVersion` 或 `LatestVersionURL` 给出了来源、且已定位到版本的 CLI；不搜索 registry、不发现表外 agent。vendored `pi-acp` / `codex-acp` bundle 的版本不在此列，它们只跟随应用发版。OpenCode 横跨两条 npm 线，先按本地 CLI 的 major 选包（`opencode-ai` 或 `@opencode/core`）再比较（见 [opencode.md](opencode.md#更新检测)）。
- `agy` 不在 npm 上发布（npm 上的 `antigravity` / `antigravity-cli` 是无关占位包），版本来源是它自己的 auto-updater 纯文本响应；这个地址来自二进制字符串，不是官方 API，所以解析失败要显式提示（见 [agy.md](agy.md#版本与更新)）。
- npm 的 `dist-tags.latest` 和 `agy` 的 manifest 都只是提示来源；本地 fork 或比来源更新的版本不会出现提示。

## 探测（probe）

“是不是 ACP agent”的唯一可靠判断是握手。探测流程：

1. spawn 候选进程（cwd 用用户工作区或临时目录），继承登录 shell 环境。
2. 写一行：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}
```

3. 等待 stdout 上的一行 JSON，超时默认 **5 秒**。
4. 判定：
   - 有 `result.protocolVersion` / `result.agentInfo` / `result.agentCapabilities` → **ACP OK**
   - 返回 JSON-RPC `error` → 记录错误，标记失败
   - stdout 出现非 JSON → 标记“不是 ACP / 输出污染”
   - 超时 / 退出 → 标记失败，保留 stderr 末尾
5. 关闭 stdin，先 SIGTERM，宽限后杀**进程组**。

探测时声明 `fs: false`、`terminal: false`，与本应用实际能力一致；不要为了“探测成功”而声明用不到的能力。实际的 `DefaultClientCapabilities` 还会带 `subagents:{}`（ACP v1 draft，不是稳定 v1，见 [acp-conformance.md](acp-conformance.md)）；手写命令行示例省略它不影响 initialize。

`session/new` 是第二层验证（能否真正开会话），用户点“连接”时做；`session/new` 返回 `-32000` 或 `auth_required` 时进入“需要登录”状态，只展示 agent 的 `authMethods`（名称、描述、可复制命令）；应用不代登录、不内嵌终端，由用户自己在外部终端解决后重连。

配置探测同样走 `session/new`，但它只读 `configOptions` 和 `modes`：失败被忽略（需要登录的 agent 本来就拿不到），不影响状态机；探测出的选项用于草稿的模型面板和 mode chip，草稿上的选择在真正 Connect 后由 `session/set_config_option` / `session/set_mode` 补齐。

## 状态模型

| 状态 | 含义 | 动作 |
| --- | --- | --- |
| `ready` | 路径解析成功，`initialize` 探测通过 | 可连接 |
| `needs-auth` | `initialize` 成功，但 `session/new` 要求认证 | 展示 `authMethods`/命令，用户自行在终端登录后重连 |
| `installed-not-acp` | 命令存在但握手失败 | 显示 stderr，提示不是 ACP |
| `not-installed` | 内置表有，但本机没找到 | 显示安装提示 |
| `error` | `initialize` 探测超时（连接阶段非认证失败也会置为 error） | 重试、查看日志 |

实现：`ready` 通过 initialize 探测；路径解析失败为 `not-installed`；握手失败/非 JSON/进程立即退出为 `installed-not-acp`；探测超时为 `error`；`needs-auth` 在用户点 Connect 后由 `session/new` 触发，并更新该 agent 状态。只有 `ready` 的 agent 进入可连接下拉框。`AgentStatus.LatestVersion` 只是侧栏的更新提示，不属于状态机，不影响可连接列表和 `AgentStatus.Status`。

自动测试：`internal/ui/discovery_test.go` 用注入的 probe 和 update checker 断言每个状态、缺 agent 不阻塞、draft 补选、保存 agent 回退、Refresh agents 和更新提示；`internal/updatecheck` 用 httptest 覆盖并发查询、semver 比较、HTTP 错误和 context 取消；`internal/session/probe_errors_test.go` 用 POSIX shell 覆盖非 JSON stdout、立即退出、stderr tail、上下文超时；`TestStartReportsAuthRequired` + fake agent `FAKE_AGENT_NO_SESSION` 覆盖 `-32000`/`authMethods`；UI 连接失败路径断言状态变为 `needs-auth`。

## 手动命令行测试

macOS/Linux（需有 `timeout`；否则用 probe 脚本）：

```bash
# command-code
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | timeout 5 command-code acp
```

```bash
# pi（路径按实际资源目录替换）
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | timeout 5 node resources/agents/pi-acp/pi-acp.bundle.mjs

# opencode
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | timeout 6 opencode acp

# agy（Antigravity CLI）
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | timeout 5 agy acp

# codex（CODEX_PATH 指向本机 Codex CLI；需要保持 stdin 打开才能收到 initialize 响应）
{ printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}'; sleep 5; } \
  | CODEX_PATH="$(command -v codex)" timeout 10 node resources/agents/codex-acp/codex-acp.bundle.mjs
```

Windows PowerShell：

```powershell
'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' `
  | & command-code acp
```

预期看到一行 JSON：

```json
{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"Command Code","version":"1.88.5"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"audio":false,"image":true,"embeddedContext":true}},"authMethods":[{"id":"command-code-cli","name":"Command Code CLI login","description":"Sign in once with `cmd login` in a terminal; this session reuses that account."}]}}
```

Codex 的响应（`codex-acp@2.6.0` + `codex-cli 0.169.0`，可能先多一行 `_auth/status_update` 通知）：

```json
{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"@agentclientprotocol/codex-acp","title":"Codex","version":"2.6.0"},"agentCapabilities":{"auth":{"logout":{}},"providers":{},"loadSession":true,"promptCapabilities":{"embeddedContext":true,"image":true},"sessionCapabilities":{"resume":{},"list":{},"close":{},"delete":{},"fork":{},"title":{},"additionalDirectories":{},"systemPrompt":{}},"mcpCapabilities":{"acp":false,"http":true,"sse":false}},"authMethods":[{"id":"api-key","name":"API Key"},{"id":"chat-gpt","name":"ChatGPT"}]}}
```

上面是 Codex `initialize` 的主要字段（2026-11-17 实测，省略 `_meta`）；`sessionCapabilities` 没有 `subagents`。客户端类型里历史误加的 `SessionCapabilities.Subagents` 不是 ACP 字段，已记录在 [acp-conformance.md](acp-conformance.md)；子代理只通过 **client → agent** 的 `ClientCapabilities.subagents` 协商。

OpenCode 的响应（`opencode 2.2.5`，2026-11-30 实测）：

```json
{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"OpenCode","version":"2.2.5"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"embeddedContext":true,"image":true},"sessionCapabilities":{"additionalDirectories":{},"close":{},"delete":{},"fork":{},"list":{},"resume":{}},"mcpCapabilities":{"http":true,"sse":false},"_meta":{"opencode/child-session-updates":true}},"authMethods":[{"id":"opencode-login","name":"Login with opencode","description":"Run `opencode auth login` in the terminal"}]}}
```

OpenCode 的 `agentCapabilities` 不带 `fs` / `terminal`，也不要求 Node（`opencode acp` 会自己拉起 `opencode serve --stdio`）；响应里的 `_meta["opencode/child-session-updates"]` 是 agent 侧能力提示，实际启用还要客户端在 initialize 里发送同名 `clientCapabilities._meta` 标志（本应用默认发送），见 [opencode.md](opencode.md#子代理与消息分组)。

Antigravity 的响应（`agy 1.5.22`，2026-12-04 实测）主要字段：

```json
{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.22"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},"sessionCapabilities":{"resume":{},"close":{},"load":{},"list":{},"additionalDirectories":{}},"auth":{"logout":{}},"_meta":{"antigravity":{"tier":true,"systemPrompt":{"append":true}}}},"authMethods":[{"id":"oauth-personal","name":"Log in with Google"},{"id":"gemini-api-key","name":"Gemini API key"}]}}
```

`agy acp` 同样不需要 Node，`agentCapabilities` 不带 `fs` / `terminal`；完整实测、登录方式和模型/模式字段见 [agy.md](agy.md)。

`command-code` 会把 `[acp] initialize: ...` 写到 stderr。stdout 必须只有协议 JSON；探测时 stderr 单独收集，不能当作响应。Codex 会先启动 `codex app-server`，响应前可能推送 `_auth/status_update` 通知。OpenCode 会先启动后台服务并可能先输出服务日志到 stderr。Antigravity 的 initialize 很快，stderr 通常为空。Command Code 的完整实测流程见 [command-code.md](command-code.md)，Codex 的 bundle、`CODEX_PATH` 和登录说明见 [codex.md](codex.md)，OpenCode 的启动/清理/更新说明见 [opencode.md](opencode.md)，Antigravity 见 [agy.md](agy.md)。

跨平台探测已由 `internal/session.Probe` 提供：发送 `initialize`、5 秒超时、收集 stderr、关闭进程组；UI 在发现阶段并行调用。Codex 的 initialize 需要启动 `codex app-server`，本机实测在 5 秒内完成；若机器较慢会显示 `error`，可点侧栏 `Refresh agents` 重试。OpenCode 首次启动会拉起自己的后台服务，也可能逼近 5 秒预算，同样用 `Refresh agents` 重试。

## 安全

- 只探测内置表里的五个 agent，不遍历全盘，不接受运行时的表外 agent。
- 更新检测只 GET npm registry 上四个已知包的 `/latest` 和 `agy` 的官方 auto-updater manifest，只发送 User-Agent，不发送本地路径、版本列表或凭据；不下载包内容，也不安装/执行更新。
- 每次探测都必须能杀掉进程组。
- 不自动安装 agent；MVP 只展示安装提示/命令。
- 不把 API key 写入应用配置或日志。
