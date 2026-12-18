# OpenCode 集成

## 结论

OpenCode 支持 ACP。`opencode acp` 是一个 ACP v1 server（`protocolVersion: 1`），
本机 2026-11-30 用 `opencode 2.2.5` / `2.4.3` 完整跑通：`initialize` → `session/new` →
`session/set_config_option` → `session/prompt` → `session/load`。

| 项 | 值 |
| --- | --- |
| agent id | `opencode` |
| 显示名 | OpenCode |
| 启动 | `<opencode> acp` |
| 登录 | `opencode auth login`（只展示，不代登录） |
| Node | 不需要（见下文“安装形态”） |
| npm 更新检测 | 按已安装 major 选包比较 npm latest（1.x → `opencode-ai`，2.x+ → `@opencode/core`；只在侧栏提示，见下文“更新检测”） |

## initialize 实测

请求（与本应用 `DefaultClientCapabilities` 一致的能力，`fs`/`terminal` 关闭）：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false,"subagents":{},"_meta":{"opencode/child-session-updates":true}}}}
```

响应（2026-11-30，opencode 2.4.3；2.2.5 同样的字段，后者没有顶层 `_meta`）：

```json
{"jsonrpc":"2.0","id":1,"result":{
  "protocolVersion":1,
  "agentCapabilities":{
    "loadSession":true,
    "mcpCapabilities":{"http":true,"sse":false},
    "promptCapabilities":{"embeddedContext":true,"image":true},
    "sessionCapabilities":{"additionalDirectories":{},"close":{},"delete":{},"fork":{},"list":{},"resume":{}},
    "_meta":{"opencode/child-session-updates":true}},
  "authMethods":[{"id":"opencode-login","name":"Login with opencode",
                  "description":"Run `opencode auth login` in the terminal"}],
  "agentInfo":{"name":"OpenCode","version":"2.4.3"},
  "_meta":{"steering":{"supported":true}}}}
```

要点：

- `agentCapabilities` 里没有 `fs` / `terminal`：OpenCode 不要求客户端读写文件或开终端，
  与本应用 `fs: false`、`terminal: false` 的铁律兼容。
- `loadSession: true`：存档会话可用 `session/load` 唤醒（实测重放 3 条 `session/update`），
  休眠/唤醒和会话存档导入都走通用路径。
- `promptCapabilities.image` / `embeddedContext`：支持图片和嵌入上下文，走通用 composer。
- `sessionCapabilities` 的 `list` / `fork` / `resume` / `delete` / `close` / `additionalDirectories`
  是 v1 会话管理能力；本应用已调用 `list`（侧栏存档同步，过滤 child）和 `close`（detach 时关闭会话），
  `load` 走通用重放路径；没有 `fork` / `resume` / `delete` / `additionalDirectories` 的专用 UI。
- 顶层 `_meta.steering` 与 `agentCapabilities._meta["opencode/child-session-updates"]` 都是
  OpenCode 私有扩展（2.4.3 起新增 `steering`）；前者不解析，后者表示 agent 支持私有
  child 通道。客户端实际启用靠 initialize 里的 `clientCapabilities._meta` 同名标志，
  见下文“子代理与消息分组”。
- 认证只有一个方法 `opencode-login`，`description` 已给出终端命令；本应用只在
  “需要登录”状态里展示 `authMethods` 和 `LoginHint`，不代登录。

## 会话与模型

`session/new` 返回 `sessionId`、`configOptions` 和 `available_commands_update` 通知
（`init`、`review`、`goal` 等）。2.4.3 实测 `configOptions` 是三个 select：

| id | 样例/数量 | 本应用映射 |
| --- | --- | --- |
| `model` | 45 个，`opencode/*`、`opencode-go/*`、`ollama/*` | 模型面板 |
| `effort` | `minimal/low/medium/high/xhigh/max/default` | Thinking（`acp.ThinkingOption` 已认 `effort`） |
| `mode` | `build/plan` | 模型面板的额外 select |

2.2.5 只有 `model`，`effort`/`mode` 是 2.4.x 加的。OpenCode 不返回 `modes` 数组，所以没有
mode chip；`mode` 作为普通 select 出现在模型面板里，不需要特判。

- 模型/思考档位完全走通用 `configOptions` 路径：`session/set_config_option` 的响应
  整组替换选项，本应用已有逻辑即可（模型面板、`lastSelections`、
  `<data>/model-config.json` 扫描）。
- **模型/effort/mode 是 per-session 的**：同一进程里给会话 A 切到
  `opencode-go/hy4`、effort `high`、mode `plan`，会话 B 仍是创建时的默认值
  （`opencode/seaglass-alpha-free`、`default`、`build`），新会话也回到默认；
  两个会话并发 prompt 时各用各的模型（磁盘上 `session_v2.model` 与 assistant
  message 的 `modelID`/`providerID` 分别是 `hy4/opencode-go` 和 `big-pickle/opencode`），
  `session/load` 后 A 仍保留自己的三组选择。
- `session/prompt` 返回 `stopReason` 和 `usage`（`inputTokens`/`outputTokens`/
  `thoughtTokens`/`cachedReadTokens`）：上下文环仍走 `usage_update`，prompt `usage`
  通过通用 `acp.PromptUsage` 路径累加进会话 `acp.SessionUsage`，显示为
  上下文环的会话合计（hover panel 列出计数明细）并写入 `sessions.json`（OpenCode 不报告权威 session
  总量，因此走累计兜底；pi 有 `_meta.piAcp.sessionTokens` 时直接覆盖）。
- 单进程多会话：一个 `opencode acp` 可以同时持有多个会话、并发 prompt，且允许不同 cwd；
  `session/cancel`（通知）和 `session/close` 都按 `sessionId` 只影响目标会话。实测细节和
  两个坑（cancel 必须发通知、close 空会话后 load 会 not found）见
  [multi-session.md](multi-session.md#opencode243-实测)。
- 本应用已使用该能力：OpenCode 的会话共享一个 `opencode acp` 进程（`session.Shared` +
  `Shared.Attach`），`session/update`/`session/request_permission` 按 `sessionId` 路由到
  对应会话视图；进程 cwd 是第一个会话的工作区，其它会话在 `session/new`/`session/load`
  里各带自己的 cwd。Force stop / 休眠只 detach 自己的会话；进程在崩溃、应用退出时关闭，
  Refresh agents 只关闭没有会话在用的进程。空闲 sleeper 不会休眠 OpenCode 会话（进程常驻，关闭会话只会换来一次
  `session/load` 重放）。实现与生命周期见 [multi-session.md](multi-session.md)。

注意首次启动的模型扫尾：本机 `session/new` 返回 45 个 model（含 `ollama/*` 本地模型）。
配置探测会把 `<data>/model-config.json` 里缺的模型逐个 `set_config_option`，受 30 秒总预算
约束，首轮可能扫不完；每次启动只补缺的，扫到一条就落盘一条。扫不到的模型在草稿里只隐藏
thinking 档位（提示 `Connect to load levels`），Connect 后由真实 session 补齐，不影响聊天。
`ollama/*` 没有本地服务时切换会报错，该模型记作“缺快照”，下次启动重试。

## 子代理与消息分组

OpenCode 2.4.3 有两个 child-session 通道，2026-12-01 用真实 `opencode acp` + 子代理
回合实测：

1. **私有 child 通道（本应用已启用）**：initialize 时在
   `clientCapabilities._meta` 里发送 `"opencode/child-session-updates": true`，之后
   OpenCode 用扩展通知 `opencode/session/child_update` 发送完整子会话流：

   ```json
   {"method":"opencode/session/child_update","params":{
     "rootSessionId":"ses_parent","childSessionId":"ses_child",
     "parentSessionId":"ses_parent","depth":1,"title":"Read README.md and report",
     "type":"status","status":"running"}}
   ```

   `type:"status"` 的取值为 `created` / `running` / `completed` / `interrupted` /
   `failed`；`type:"update"` 携带一条普通 `sessionUpdate`（文本、思考、工具调用、
   usage 等）。update 里的 `toolCallId` 带 `ses_child:` 前缀、title 带
   `<child title>: ` 前缀，并带 `_meta.opencode/child-session`。
2. **兼容回退（不启用私有通道时）**：child 工具调用复用父会话的
   `session/update` 信封，子会话身份只放在 `_meta`：

   ```json
   {"sessionUpdate":"tool_call",
    "toolCallId":"ses_child:call_...",
    "_meta":{"opencode/child-session":{"id":"ses_child","parentID":"ses_parent",
             "depth":1,"title":"Read README.md and report"}}}
   ```

   回退路径只覆盖部分 update，子代理结束时的最终工具状态和生命周期可能收不到，
   UI 会留下“待处理”卡片；私有通道没有这个问题。

`internal/session/events.go` 把两种来源都归一化为 `Event.ChildSession`，并用
`ChildSession.Live` 标出私有通道。`internal/ui` 的 `applyUpdate` 把 child update
路由到对应 `Subagent` 的 transcript；OpenCode 的 child 只在 composer 上方的 Agents
托盘（`Subagent list`）里出现，不在主对话流里建 `RoleSubagent` 卡片（子文本、思考和
工具卡仍留在 `Chat.Messages` 中带 `SubagentID` 的隐藏行里，供详情弹窗取最终结果，
`conversationRows` 不会显示它们）。会话流里只有父代理原生的 `subagent` 工具调用：
它被 `styleOpenCodeSubagentToolCall` 从 OpenCode 上报的 `kind:"think"` 改成普通
工具调用卡片（折叠展开、标题/状态/耗时/JSON 输入或启动摘要），与 pi 的委托工具调用
一致。文本、思考和工具卡不进入主对话流（见 [toolcards.md](toolcards.md)）。

后台子代理的父 `session/prompt` 会先返回，child 继续运行并稍后把结果作为新的
assistant 消息注入父会话。因此：

- 私有通道的 child 是 `Live` 的：父 prompt 结束时 UI 不再强制把它标成完成；
  子代理状态卡以通道里的 `status` 为准。
- 同一 child 被后续回合复用（父代理的 `subagent` 工具带已有 sessionID 发送后续消息）时，
  child 的 `running` 状态或父工具结果 `rawOutput.metadata.status:"running"` 会把它的运行
  重新绑定到当前父回合（`spawnTurn`），同时重置行计时、结束时间和用量缓存；否则旧回合的
  `spawnTurn` 会让新回合的父 prompt 在开始等待 child 时被误判结束、提前写 `Took` 行，
  而 child 结束后父代理才继续自动续写。后续 `completed` 仍按原路径收尾。
- 父回合保留为 deferred：浮动计时继续走，child 结束后继续覆盖主会话自动续写的回复；根会话每次 update 重置 2 秒静默窗口，安静满 2 秒才写 `Took` 行。OpenCode 2.4.3 没有该自动回合的开始/结束通知（anomalyco/opencode#63855）：最后一个 live child 结束后先给 5 秒宽限，宽限内没有根会话 update 也会结算；用户提前发送下一条消息、Force stop 或 agent 退出时立即结算。
- 子代理进入终态时，仍处于 `pending`/`in_progress` 的工具卡会兜底改成
  completed/cancelled/failed，避免卡片永远停在“待处理”。
- 权限请求仍按父会话 id 进入父 Chat 的权限队列（见 [multi-session.md](multi-session.md)）。

### 子代理列表与历史回放

OpenCode 的子代理不再在对话流里显示状态卡，只出现在 composer 上方的 Agents 托盘
（即 `Subagent list`）里，和 pi 的委托行共用同一套行布局、耗时、字段与详情弹窗
（`internal/ui/subagentlist.go`、`subagentdetail.go`）：

- 实时子代理：私有 `child_update` 通道建立/更新 `Subagent` 后，`Subagent` 直接以
  `Listed=true` 创建（OpenCode child 没有 `Card`，也不往 `Chat.Messages` 加 `RoleSubagent`
  行），`Chat.listedSubagentEntries()` 按 child 创建顺序合成 `PlanEntry`，不改写
  `Chat.Plan`（避免被后续 plan 更新覆盖）。行状态来自 child 生命周期，运行中的行用本机
  开始时间走表，结束后换为 `EndedAt-StartedAt`；父代理的 OpenCode 原生 `subagent` 工具
  调用把 `rawInput.prompt/description/agent` 与 `rawOutput.metadata.sessionID` 关联到该
  child，填入详情弹窗的 Task/Result（Result 取子会话最后一条 assistant 正文）。父工具
  调用本身在会话流里按普通工具卡显示。
- 行信息：标题前缀 `[N]` 是派出该 child 的父对话用户回合（按父 `Chat`
  `userMessageCount()` 记录）；模型/推理强度取 ACP 会话的 `configOptions`（实时 child
  沿父会话创建时的 `model` / `effort`，历史 hydrate 用 child `session/load` 返回的自身
  `configOptions` 覆盖，`effort=default` 视为未钉住而不显示）；失败状态里的 `error`
  载荷解析成详情弹窗的 Error。OpenCode 的 ACP child 流不携带子代理 token 用量
  （`usage_update` 只有根会话上下文与总 cost）；子代理进入终态（completed/failed/cancelled）
  或历史 hydrate 时，GUI 在后台用同一 LaunchSpec 的 opencode 命令和环境执行
  `opencode session export --standalone <childSessionId>`（独立进程组，只解码输出开头的
  `info` 对象，读完即结束导出进程；使用 `--standalone` 私有 server，不连接后台 service，
  也不走 HTTP API）。
  `info.tokens` 归一化为行用量：OpenCode 的 `reasoning` 按本项目约定并入 `output` 并保留
  `thought` 明细，total = input + (output + reasoning) + cache read + cache write；
  `info.model` 补全/覆盖 provider/model 与 variant（effort，`default` 视为未钉住）。
  读取成功后行显示 `M tok` 与明细 tooltip，并把用量写入 `sessions.json` 的 `subagents[]`
  （见 [usage.md](usage.md)）；读取失败只写 agent 日志，行保持无 token，不阻塞列表。
  同一 child 会话后续再次 follow-up 进入终态时会重新读取，更新同一行与存档累计值。
  其余字段与 pi 行同源同布局。
- 历史回放：`session/load` 只重放父会话消息，不重放 child 更新。父回放里的原生
  `subagent` 工具调用在 `tool_call` 带 `rawInput`、在 `tool_call_update` 带
  `rawOutput.metadata.sessionID`，`internal/ui/opencode_subagent.go` 把这两条事件拼起来，
  建立托盘行（不建对话流卡片）并在后台调用 `(*session.Session).LoadChildTranscript`：
  在同一个 OpenCode 共享进程上用临时 view 执行 `session/load` 重放 child 会话，收集完
  事件后 `session/close` 该临时 view（不影响父会话）；同一轮后台还会并行执行
  `opencode session export --standalone <childSessionId>` 读取 child 自身用量和模型，
  回放返回的 `configOptions` 更新子代理的模型/推理强度，回放事件进入 child transcript，
  去掉 OpenCode 自动加的 `You are a subagent spawned by another session.` 前缀；
  末条 assistant 正文作为结果。历史回放没有真实开始时间，行不显示耗时；transcript
  或用量读取失败只写 agent 日志，行仍按已完成展示（用量失败时无 tok）。
- 历史回放期间会话切换使用 `Chat.replayCwd`（`loadHistory` 在跨 workspace 切换时
  `Chat.Workspace` 要等 load 返回才更新），保证 child 的 `session/load` 用对 cwd。
- `session/list` 会把 child 会话和顶层会话一起返回，带
  `_meta["opencode/child-session"]`；`acp.SessionSummary.IsOpenCodeChild()` 识别后，
  `mergeArchivedSessions` 不再把 child 导入侧栏，它们只属于父会话的子代理列表。
  旧版本在识别该标记前已导入 `sessions.json` 的 child 行，会在下一次 `session/list`
  同步时从存档中删除（旧行没有任何本地状态，不会误删顶层会话）。

### `messageId` 分组

OpenCode 的每个 `agent_message_chunk` / `agent_thought_chunk` 带顶层 `messageId`：
同一模型 step 的正文是 `msg_...`，思考是 `msg_...:reasoning:<n>`。不同 step 的
chunk 可能交错到达（后台子代理运行时尤其明显）。

- `internal/ui` 用规范化后的 `messageId`（去掉 `:reasoning:<n>`）把同一消息的
  文本和思考固定到同一个 assistant 行；不同 `messageId` 各自成行。
- 同一段正文不会因为中间插入的思考/工具事件被拆成多行，不同消息的 chunk 也不会
  被错误合并到“当前行”。
- 没有 `messageId` 的 agent（pi、Command Code、现有 codex 适配器）保持原来的
  单行流式行为：新工具调用关闭当前行，后续文本另起一行。

## 权限与自动确认

OpenCode 通过 ACP `session/request_permission` 请求工具权限，选项是标准的
`allow_once` / `allow_always` / `reject_once` / `reject_always`（2026-12-16 用
`opencode v2.5.1` 确认，2.4.x 相同）。因此和 Antigravity 共用客户端侧的
「自动确认 / Auto-approve」开关：

- 选中 OpenCode 时，composer 操作行显示与 agy 相同的紧凑开关；选择记入
  `lastSelections.opencode.autoApprove`，和该 agent 的模型/mode 选择一起持久化。
- 开启后，权限请求在进入弹窗队列前自动回 `allow_once`；没有 `allow_once` 时退回
  第一个其它 `allow` 选项。不弹窗、不发权限通知，也不让侧栏该会话行闪烁。
- 没有 allow 选项的请求仍然手动处理；`ask_user_question` 永不自动确认（OpenCode
  当前不产生该形状）。
- 开启时已经排队的权限请求会立即结算；关闭后下一条请求恢复手动确认。
- 只改变客户端的应答方式，不写 `opencode.json` 的 `permission` 配置，也不使用
  OpenCode 自己的 always-allow 规则，所以关闭开关后不会留下 agent 侧永久放行。

## 安装形态与 Node

OpenCode 有两种安装方式，本应用都不捆绑：

1. **自包含二进制**（官方安装脚本）：`~/.opencode/bin/opencode`，Mach-O/ELF 单文件，
   `opencode --version` 输出 `opencode v2.4.3`（2.2.5 输出裸 `2.2.5`，CLI 会自更新）。不需要 Node。
2. **npm 包 `opencode-ai`**：全局 bin 是 Node shim。此时子进程继承登录 shell 的 PATH，
   `node` 由用户自备；本应用不检查 Node 版本，缺失时由探测如实报错。

因此 `OpenCodeLaunchSpec` 与 command-code 不同：**不要求 Node**，只要求能解析出
`opencode` 绝对路径。

## 路径解析

与其它内置 agent 同一条链路（见 [discovery.md](discovery.md)）：

- 登录 shell 的 `command -v opencode`；交互式兜底一次（`~/.zshrc` 里加 PATH 的安装脚本很常见）。
- 兜底目录 `~/.opencode/bin`（官方安装脚本），以及 npm 全局 bin、`~/.local/bin` 等通用目录。
- 覆盖项：`ACP_GUI_OPENCODE` 环境变量 > `settings.json` 的 `paths.openCode` > 登录 shell；
  非绝对路径会被拒绝并保留 shell 结果。
- 版本：`opencode --version`，与其他 CLI 并发探测（3 秒上限），失败只影响版本显示。
  输出可能是 `2.2.5`（裸版本）或 `opencode v2.4.3`（2.4.x 起带产品名和 `v`）；
  `openCodeVersion` 取最后一个字段并去掉 `v`，侧栏统一显示 `v2.4.3`。

## 进程与清理

实测（macOS）：

- `opencode acp` 会再拉起一个子进程 `opencode serve --stdio --port 0`，与 ACP 进程同组；
  退出时按进程组 SIGTERM/强杀，两者一起结束。本应用的 OpenCode 会话都挂在这一个 ACP
  进程下；单个会话关闭不会结束它。
- OpenCode CLI 自身还会在首次运行时启动一个 **detached** 的后台服务
  `opencode serve --service`（PPID 1，`opencode --version` 也会触发）。它不属于本应用的
  进程组，退出时不会被清理；需要时由用户执行 `opencode service stop`。这是 OpenCode 的
  既有设计，不是本应用要清理的 agent 进程。
- 不传 `--standalone`：该 flag 只属于顶层 `opencode`，`opencode acp` 不接受；ACP 本身已
  使用私有 stdio server。

## 更新检测

OpenCode 横跨两条 npm 线，所以先看**实际装的是哪个版本**，再决定查哪个包：

| 本地 `opencode --version` major | npm 包 | 实测 latest（2026-11-30） |
| --- | --- | --- |
| `0.x` / `1.x` | `opencode-ai` | `1.19.6` |
| `2.x` 及以上 | `@opencode/core` | `2.4.3`（与 CLI 同步发布） |

- 判断来源是发现阶段的 CLI 版本（`opencode --version`，已归一化成 `2.4.3` 这种裸 semver）；
  分发在 `BuiltinAgent.PackageForVersion`（`agent.openCodeUpdatePackage`），UI 的
  `LaunchResult.UpdatePackage()` 在组装更新目标时调用。
- 版本为空或解析不出 major 时回退到内置表的 `Package`（`@opencode/core`），不猜 1.x。
- `@opencode/core` 没有 `bin`（核心运行时包），这里只读它的 `dist-tags.latest` 做 semver
  比较；`opencode-ai` 仍是 1.x 的官方 npm 入口。两者都只读，不下载、不安装、不执行。
- 1.x 用户看到 `Update available: v1.19.6`；升级仍由用户执行 `opencode upgrade`
  （官方 CLI 会自行升到 2.x 线）。本应用只提示，不判断升级路径。
- 离线、超时、包不存在都静默忽略，不改变 agent 状态。
- 不用 1.x 包去比 2.x 安装，也不把 `opencode-ai` 的 `1.x` 版本当成 2.x 的“旧版本”。

## 状态与测试

- 内置表第 4 项（顺序：pi、command-code、codex、opencode、agy），状态机与其它 agent 相同：
  `ready` / `not-installed` / `installed-not-acp` / `needs-auth` / `error`。
- `internal/agent/agent_test.go`：`TestOpenCodeLaunchSpec`（无 Node 也能构建 spec、args、
  login hint、PATH 注入、缺失报错）、`TestBuiltinLaunchResultsKeepsAvailableAgents`
  （四行、坏 pi 不隐藏其它）、`TestResolveEnvironmentLoginShell`（路径与版本）。
- `internal/ui/discovery_test.go`：四行状态、可连接列表、缺 agent 汇总、更新检测按已安装
  major 选包（`TestDiscoveryChecksOpenCodePackageForInstalledMajor`）、非 ACP/超时分类。
- `internal/session/opencode_usage_test.go`：`session export` 只读 `info`、token 归一化、
  参数透传、stderr 报错与超时清理；`internal/ui/opencode_subagent_test.go` 覆盖实时终态
  拉取用量、托盘 `M tok`/tooltip、写入 `subagents[]` 以及同一 child follow-up 后更新。
- `internal/ui/agenticons_test.go` 自动要求内置 agent 有图标：`icons/opencode.svg` 取自
  <https://opencode.ai/favicon.svg>，去掉深色背景和灰色填充，改成 `currentColor`。

## 手动测试

```bash
# 握手
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | timeout 6 opencode acp

# 版本
opencode --version     # opencode v2.4.3

# 登录（用户自己执行）
opencode auth login
```

`opencode acp` 的 stderr 可能带服务端日志；stdout 必须只有协议 JSON，探测失败时按通用规则
收集 stderr 末尾。若机器较慢、`initialize` 超过 5 秒，会显示 `error`，点侧栏
`Refresh agents` 重试。

## 非目标

- 不实现 OpenCode 的 `session/list` / `fork` / `resume` / `delete` 专用 UI；`session/list` 只用于通用侧栏同步，并过滤带 `_meta["opencode/child-session"]` 的 child 行。
- 只解析 `_meta.opencode/child-session`、`opencode/session/child_update`（子代理流与状态）、原生 `subagent` 工具调用的 `rawInput`/`rawOutput.metadata.sessionID` 和 chunk `messageId`；其它 `_meta` 私有字段不解析，不接 `opencode serve` 的 HTTP API。
- 不代登录、不捆绑 OpenCode、不自动安装或升级。
- 不做 npm 更新下载/安装；只按上文“更新检测”在侧栏提示新版本。
