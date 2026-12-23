# 架构

## 目标

原生桌面 ACP GUI：Go + [MyGo](https://github.com/egoist/mygo) 写界面，检测内置 agent（目前 pi、command-code、codex、opencode、agy）是否可用，选择 agent 和工作区后聊天；右侧还有 Git 与 Files 文件面板。

早期 Node 原型（`server/` + `public/`）已移除，只保留在 git 历史中；当前实现是仓库根目录的 Go + MyGo 工程。

## 整体架构

```
MyGo 原生窗口 (Go + ui)
  ├─ 左侧工作区/会话栏（宽度可拖动，默认 292 DIP；每个会话一个 ACP session，OpenCode 共享一个 agent 进程，agy 每会话独立进程）
  ├─ 顶部会话标题栏：侧栏开关 + 标题 + 终端继续按钮（内置 agent 且有 session id 时），连接中显示 Cancel
  ├─ 消息区 + 可拖动高度的 composer
  ├─ composer 底栏：附件、Jump、git 分支、mode、上下文环、agent/model/thinking、发送
  ├─ @ 文件面板：workspace 索引 → 只把 @相对路径 文本写进 prompt（agent 自读）
  ├─ 右侧面板（可折叠、宽度可拖动，默认 300 DIP；Git / Files 两个 tab 共用）
  │    ├─ Git：提交、暂存/更改、分支图、分支创建/切换与 fetch/pull/push
  │    └─ Files：workspace 文件树、Git 状态、查看/编辑文本、新建/重命名/删除、拖动移动
  ├─ 共享浮动查看卡片：Diff / View / Edit，可拖动左缘改宽度
  ├─ 用量：Settings 下方入口 → 本月每日/本年每月双柱堆叠图（左 Token / 右花费）→ 独立 Usage settings（模型分组含价格/模型分配两页，替换总览）
  ├─ 订阅：Usage 下方入口 → OpenCode Go / Command Code 多个 key 的设置面板与实时用量、限额与到期/重置时间（见 subscriptions.md）
  ├─ 窗口最右缘 38 DIP 图标栏：Git / Files / Protolab 无文字图标按钮，切换或关闭面板
  ├─ Protolab 全宽面板：原生标题栏（返回对话）+ 内嵌 WebView；页面走绑定服务 Protolab，无 HTTP/端口（见 protolab.md）
  ├─ ui/markdown.Stream / View      ← agent_message_chunk
  ├─ ui.List(FollowEnd)             ← 消息列表
  ├─ ui.Collapsible                 ← thought / tool_call
  ├─ ui.Popover / PopoverBase       ← 模型/provider/thinking、mode、会话操作
  └─ ACP client (Go)
        ↕ newline-delimited JSON-RPC 2.0 (stdin/stdout)
     agent 子进程（pi-acp、command-code、codex-acp、opencode acp、agy acp）
        ↕
     agent 自己的模型/工具运行时
```

## Go 包划分

```
仓库根/
  main.go                  MyGo 应用入口、窗口重建与退出清理
  main_test.go             UI 冒烟测试
  mygo.json                App 元数据与打包配置
  internal/acp/            JSON-RPC、请求/通知、权限、行分帧（已实现）
  internal/agent/          内置 agent 表、launch spec、登录 shell 路径解析、工作区校验、状态探测、内置 pi 扩展（subagent/tps）安装
  internal/agyprovider/    Antigravity 供应商（自定义 Gemini 端点）：校验、KEY=VALUE 解析、0600 env 文件原子生成
  internal/session/        进程组 + ACP 会话生命周期 + update/permission 分发；Shared 单进程多会话视图（OpenCode，见 multi-session.md）
  internal/settings/       settings.json 读写、容错与原子落盘（已实现）
  internal/terminal/       打开系统终端窗口运行一条命令（临时 .command 脚本、平台终端选择）
  internal/archive/        sessions.json 本地会话存档（agent/session 关系、show/showName、最近上下文用量、累计 token、每回合 token 与模型、子代理运行、不属于任何会话的一次性任务用量）
  internal/oneshot/        一次性任务直接请求 OpenAI / Anthropic / Gemini 原生 HTTP API（无 agent / ACP / 协议转换；正文与 usage、显式模型列表和问答测试，见 one-off.md）
  internal/usage/          用量数据层：只读 archive 的用户回合/子代理/一次性 token，构建完整月/年日历 Series、分组/模型合并与估算花费；usage.json v2 只存价格/分组/显式 modelGroups/显示设置（见 usage.md）
  internal/subscriptions/  OpenCode Go / Command Code 订阅用量客户端：key 校验、Bearer 请求、组织/周期参数、窗口与方案解析、时间兼容和错误脱敏（见 subscriptions.md）
  internal/files/          workspace 文件树、文本读取/保存与新建/重命名/移动/删除（不经过 shell）
  internal/logs/           每个 agent 的滚动日志文件（已实现）
  internal/updatecheck/   查内置 CLI 的 npm latest 或 agy 的纯文本 manifest，供“有新版本/检查失败”提示（不安装）
  internal/feishu/        飞书自定义机器人 Webhook：地址校验 + 纯文本消息（设置里的通知通道，见 webhook.md）
  internal/i18n/           应用文案词典（英文原文为 key，zh-Hans.json 内置）、语言解析与 Set/T/Tf（见 i18n.md）
  internal/git/            Git 探测、status 解析、提交、本地分支创建/切换、远端操作（不经过 shell）
  internal/protolab/       原型设计器：store/service/内嵌 web UI，作为 Protolab 绑定服务与 app frontend（无端口，见 protolab.md）
  internal/ui/             多会话侧栏、聊天、流式 Markdown（含 Mermaid 图表）、权限队列、系统通知、Dock 角标、用量日历图与独立设置、Git / Files 面板、主题系统、窗口更新（已实现）
  internal/ui/icons/       pi / Command Code / Codex / OpenCode / Antigravity 图标（SVG，侧栏 + 标题栏）
  resources/
    agents/pi-acp/
      pi-acp.bundle.mjs    单文件 bundle，启动时直接 node 执行（见 pi.md）
      package.json/VERSION/LICENSE/licenses/THIRD_PARTY_NOTICES.md/SHA256SUMS
    agents/codex-acp/
      codex-acp.bundle.mjs 本地源码构建的 codex-acp 单文件 bundle，CODEX_PATH 指向系统 codex（见 codex.md）
      VERSION/LICENSE/licenses/THIRD_PARTY_NOTICES.md/SHA256SUMS
```

分层原则：`internal/acp` 不 import UI；探测逻辑可独立测试；UI 只读状态、发命令。

## 工程与构建

- `go.mod`：module `github.com/reed/acp-gui`，Go 1.27.3（`GOTOOLCHAIN=auto` 会自动拉取）。
- 直接依赖：MyGo（UI/编辑器/Markdown）、`github.com/momaek/streameraid`（flowchart/sequenceDiagram 纯 Go 布局与 SVG）、`github.com/zkrebbekx/go-mermaid`（其他 Mermaid 类型，见 [mermaid.md](mermaid.md)）和 `github.com/Token-360/llm-protocol-translator`（agy 桥协议翻译，见 [agy.md](agy.md)）；其余是间接依赖。
- MyGo CLI 通过 `tool github.com/egoist/mygo/cmd/mygo` 固定在 `go.mod`，统一用 `go tool mygo`。
- 原生 UI 无前端构建：入口 `main.go`，配置在 `mygo.json`；Protolab 的内嵌 web 资源通过 `mygo.SetFrontend` 提供，页面调用 `mygo.BindAs("Protolab", ...)` 的绑定方法（见 protolab.md）。
- App：name `ACP GUI`、slug `acp-gui`、identifier `dev.reed.acp-gui`、version `0.9.0`。
- `go tool mygo build` 产物在 `build/<os>-<arch>/`（已 gitignore）；`resources/` 整目录进 `.app`。
- 当前已实现 `internal/acp`、`internal/agent`、`internal/session`、`internal/archive`、`internal/ui` 的 MVP 链路（见下方“当前链路”）。

## 当前链路

```
启动 app
  → internal/settings 读取 PathUserData/settings.json（上次 agent/工作区、外观/主题、分区字号、左右分栏宽度、查看卡片宽度、路径覆盖、Antigravity 供应商、一次性任务 API）
  → internal/archive 读取 PathUserData/sessions.json，立即按 cwd 展示已保存会话（不等 agent）
  → internal/usage 读 PathUserData/usage.json v2 的价格/分组/显式分配/显示设置，只读 sessions.json 的 userTurns/subagents/oneOffs 构建本月/本年用量图，入口在侧栏 Settings 下方（见 usage.md）
  → internal/subscriptions 读 PathUserData/settings.json 的 OpenCode Go / Command Code key 列表，按需逐个查询各自用量接口，入口在侧栏 Usage 下方（结果不落盘，见 subscriptions.md）
  → internal/agent.ResolveEnvironment（环境变量 > settings paths > 登录 shell；node/pi/command-code/codex/opencode/agy 绝对路径）
  → internal/agent.BuiltinLaunchResults
      pi: vendored bundle + Node 22+
      command-code: <绝对路径>/command-code acp
      codex: vendored bundle + CODEX_PATH=<绝对路径>/codex + Node 22+
      opencode: <绝对路径>/opencode acp（不需要 Node；见 opencode.md）
      agy: <绝对路径>/agy acp（不需要 Node；见 agy.md）
  → internal/session.Probe（initialize，5 秒，逐 agent 并行）
  → internal/updatecheck（状态发布后并行查 npm latest / agy manifest；仅侧栏提示，不自动更新）
  → 侧栏工作区/会话 + 工作区 ＋：pi / command-code / codex / agy 每个会话各自 internal/session.Start；OpenCode 走 internal/ui/shared.go 的 Shared.Attach（一个进程多个会话）
      session/new | session/load（DeferUpdates 缓冲历史）
  → session/prompt（文本 + 图片；@ 文件以路径文本出现）
  → session/update → 所属 *Chat → Window.Update → root / subagent markdown / tool / plan / usage
  → prompt 结果 usage → 写进 sessions.json 对应用户回合的 tokens/model（用量面板据此汇总；会话累计另存，不重复计算）
  → 一次性任务设置 → oneshot.ListModels（显式获取上游目录，下拉选择或手填模型；列表不落盘、不记用量）
  → 思考块总结 / 设置问答测试（一次性任务）→ oneshot.RunResult（直连所选格式的原生 API，不走 ACP / 转换桥）→ 成功用量写进 sessions.json 顶层 oneOffs[]（agentId=oneoff）
  → session/set_config_option / set_mode
  → 点击存档行 → 按记录里的 agent + sessionId 执行 session/load 重放历史；cwd 不同则新建进程
  → 右侧 Git 面板 → 异步探测 workspace 仓库 → status/log 展示与 stage/commit/fetch/pull/push
  → 右侧 Files 面板 → 懒加载 workspace 文件树 + 只读 Git status → 查看/编辑文本、新建/重命名/删除/拖动移动
  → 首次连接成功 → session/list 合并进存档（保留 show/showName）
  → Stop → session/cancel
  → 删除会话 → 存档 show=false（软删除）+ Session.Close → kill(-pgid)
  → 关闭窗口 → 只销毁窗口：App 留在后台，会话与 agent 进程继续运行
  → 退出（⌘Q / Quit）→ 关闭所有会话的进程组
```

- 解析并探测 pi、command-code、codex、opencode、agy；单个 agent 缺失不会隐藏另一个，侧栏状态展示 `ready` / `not-installed` / `installed-not-acp` / `needs-auth` / `error`。内置 agent 表固定为 pi、command-code、codex、opencode、agy，不做 registry 发现。发现完成后只对已定位的 CLI 查 npm `latest` 并在侧栏提示新版本，不下载、不安装、不改变状态（见 [discovery.md](discovery.md#更新检测只提示)）；OpenCode 按已安装 major 选包（1.x → `opencode-ai`，2.x → `@opencode/core`，见 [opencode.md](opencode.md#更新检测)）；agy 不在 npm 上发布，改读它自己的纯文本 manifest，读不到时侧栏显示 `Update check failed`（见 [agy.md](agy.md#版本与更新)）。
- 路径解析优先使用 `ACP_GUI_NODE` / `ACP_GUI_PI` / `ACP_GUI_COMMAND_CODE` / `ACP_GUI_CODEX` / `ACP_GUI_OPENCODE` / `ACP_GUI_AGY` 的绝对路径覆盖，其次是 `settings.json` 的 `paths`，否则用登录 shell 的 `PATH`。只定位已有安装，不安装、不捆绑 Node。
- UI 状态只在主线程修改。session 回调通过 `Window.Update`（测试中通过队列）提交，不直接改状态。
- 每个会话是一个 `ui.Chat`，保存自己的 Session、Info、消息、输入草稿、配置、附件和连接代数；App 持有 `Chats`、`Active`、工作区列表和侧栏折叠状态。回调捕获 chat 指针，因此后台会话仍能流式更新。
- `App.Archived` 是本地会话索引，按 `(agentId, sessionId)` 去重；`SavedSessions` 只是它排序后的 UI 视图。启动时侧栏不调用 `session/list`，因此 agent 慢、未登录或未安装不影响历史列表。
- 测试用 `scripts/fake-agent.mjs`：prompt 流式输出、`/slow` + cancel、`/permission`、`/subagent` 子会话、config/mode、list/load/close、图片/MCP 计数、命令/plan/usage、`/exit` 中途退出、权限挂起时退出、子进程清理。

## ACP 客户端

- 分帧：严格按 `\n` 切分；允许行尾 `\r`；**不要**按 `U+2028` / `U+2029` 切分。单行上限 64 MiB，超限按读错误关闭客户端（防止异常输出耗尽内存）。
- 两向消息：
  - 客户端 → agent：request（有 `id`）、notification（无 `id`）
  - agent → 客户端：notification（`session/update`）、request（`session/request_permission`）
  - 未知 agent→client 请求：回 `-32601 method not supported`
- pi / codex 用 vendored 单文件 bundle 启动，不经过 npx，也不在启动时构建（见 [pi.md](pi.md)、[codex.md](codex.md)）
- 稳定 v1、v1 draft、pi/codex 私有扩展和能力协商缺口的边界见 [acp-conformance.md](acp-conformance.md)。`protocolVersion: 1` 下只有 `schema/v1/schema.json` 的字段算稳定规范；`subagents` 在 `schema/v1/schema.unstable.json` 中。
- 必备方法：
  - `initialize`（声明 `clientCapabilities`）
  - `session/new`（cwd 必须是绝对路径）
  - `session/prompt`（在 goroutine 中调用，一轮结束才 resolve）
  - `session/cancel`（notification）
  - `session/set_config_option`（model / thought_level）和 `session/set_mode`；legacy `models` 块只合成 `model` 选项，代码尚未实现 `session/set_model` 回退
  - 权限响应：`{"outcome":{"outcome":"selected","optionId":"..."}}`；取消：`{"outcome":{"outcome":"cancelled"}}`
- `session/update` 需要处理：
  - `agent_message_chunk`、`agent_thought_chunk`
  - `tool_call`、`tool_call_update`（pending → in_progress → completed/failed）
  - `subagent_update`（ACP v1 draft/unstable 子会话公告/状态，不是稳定 v1）；子消息、思考和工具调用使用 child `sessionId`；OpenCode 的 `opencode/session/child_update` 是私有扩展，单独解析
  - `session_message`（ACP v1 draft/unstable 会话间消息）；只渲染 recipient envelope，子任务和子代理回传进入父聊天
  - `session_message_chunk`（同一 draft 的流式消息块）；当前尚未处理，见 [acp-conformance.md](acp-conformance.md)
  - `plan`
  - `current_mode_update`、`config_option_update`、`available_commands_update`
  - 未知 `sessionUpdate`：安静忽略，不要崩
- 错误：
  - JSON-RPC error 保留 `code` / `data`；`-32000` 或 `authMethods` → 展示登录指引，不代登录
  - stdout 非 JSON → 协议错误日志
  - stderr 单独收集，写入 agent 日志文件
- 当前发送的能力声明（`subagents` 属于 ACP v1 draft）：

```go
ClientCapabilities{
  Fs:        FileSystemCapabilities{ReadTextFile: false, WriteTextFile: false},
  Terminal:  false,
  Subagents: &SubagentCapabilities{},
}
```

`fs: false` / `terminal: false` 仍表示客户端不代读文件、不提供终端。`subagents: {}` 在当前 draft 中声明客户端理解 child association、work-state、session-directed messages/chunks 和受限会话语义；当前实现只覆盖了一部分（没有 `session_message_chunk`、没有 upsert、`null` 清除未实现），完整差异见 [acp-conformance.md](acp-conformance.md)。pi 自己的工具在工作区内读写执行；客户端只负责展示和审批。

pi-acp fork 另有私有扩展方法 `piAcp/session/*`（`new`/`fork-messages`/`fork`/`clone`）（SDK 的 `Agent.extMethod`）：在同一个 pi 子进程内切换会话，返回新的 `sessionId`，并用旧 id 上的 `_meta.piAcp.rekey` 通知客户端 rekey。它们不是 ACP 标准；GUI 已通过回合分叉调用 `fork` / `clone`，不调用 `new` / `fork-messages`。语义与错误码见 [pi-fork.md](pi-fork.md) 与 [acp-conformance.md](acp-conformance.md)。

## 进程管理

- Unix：`Setpgid: true`，退出时 `kill(-pid, SIGTERM)`，宽限 1.5 秒后 `SIGKILL`。
- Windows：新进程组 + `taskkill /PID <pid> /T /F`。
- 先关 stdin 请求优雅退出；agent 意外退出时也对残留进程组发 SIGTERM。
- 应用退出时必须清理所有 agent 进程；`Session.Close` 幂等，`App.Shutdown` 取消所有会话的连接并关闭 sessions 中登记的全部进程组。`App.Shutdown` 并发关闭所有会话，并只等待一个有界总时间（5s），不随会话数线性阻塞退出。
- 关闭窗口不是退出：窗口销毁后 `App` 继续在后台运行（macOS 保留 Dock 图标），`App.Detach` 只解除窗口，`Post` 仍通过已关闭窗口的 `Window.Update` 在主线程落地（不重绘），所以后台会话继续流式、权限继续排队，状态不丢。
- 重新打开窗口：macOS 点 Dock 图标触发 `OnActivate(hasVisibleWindows=false)`，`main.go` 用同一个 `App` 新建窗口并 `App.Attach`，先补上关闭期间排队的更新，再画第一帧。
- 非 macOS 平台没有 Dock 图标可恢复窗口，关闭最后一个窗口时仍走 `App.Quit()`，避免留下无界面的进程。
- stderr 单独收集，保留末尾 64 KiB；初始化/会话失败时附在错误里（截断展示）。

## MyGo UI

- 消息流：`markdown.Stream` 显示进行中的回复，结束后切换 `markdown.View`（同一位置）。chunk 带 `messageId` 时按归一化后的 id（去掉 OpenCode 的 `:reasoning:<n>` 后缀）固定到同一 assistant 行，不同消息各自成行，避免子代理/思考事件交错时把一段正文切开；没有 `messageId` 的 agent 保持单行流式行为。
- 聊天列表：`ui.List`，`FollowEnd` + `FollowAnimation = &ui.Smooth`；用户上滑后停止跟随。
- 空回复：成功 `end_turn`/缺省结果但整轮没有正文/思考/图片/工具/子代理活动时，移除空占位行并显示本地错误，发送系统/Webhook 失败通知；保留 agent 原 stop reason，不猜上游原因。取消、已有错误、后台子代理运行时不误报，见 [features.md](features.md#空回复告警)。
- 思考/工具/状态：连续的思考、工具调用和所有系统 notice（`queue` / `auto_retry` / `auto_compaction` / `unsupported` / `turn_error` / `force_stop` / 扩展 `notify` / fork 提示）折进一行计数条（`2 thoughts · 1 tool call · 1 status notice`，`RoleDetails`），每条通知各自成行、不原地覆盖同 kind 的上一行——遇到正文、`RoleError` 告警、回合结尾或新 prompt 就断开，下一段重新计数；计数条插在该段第一条被折叠行的位置，按该行 id 把展开状态记在 `Chat.DetailsOpen`（默认收起、仅内存）。因此对话流默认只留正文和最终总结；没有 prompt 的前置行（启动提示、重放碎片）与子代理 transcript 不参与折叠。点开后按原顺序插回，展开的系统通知保留原 level 颜色，思考块和工具卡片仍各自折叠。工具卡片用 `ui.CollapsibleBase` 做成整卡可点击，默认折叠，再次点击重新折叠。卡片按 ACP `kind` 分类型渲染：edit/write/delete/move 内联 `editor.DiffView`（`+N −M`、hunk 隐藏行号），execute 等宽命令 + exit 徽章 + 输出块，read 高亮代码（offset 起行号），search 命中统计与 pattern 高亮，think 无卡片表面，fetch 主机与链接，Antigravity `ask_question` 显示题目和用户回复（回复存本地 `sessions.json.askQuestions` 供 `session/load` 回放恢复），其余按高亮 JSON 或文本。解析、兜底与各 kind 形态见 [toolcards.md](toolcards.md)。
- 子代理（ACP v1 draft）：`Chat.Subagents` 按 child `sessionId` 保存独立状态卡、流式行和工具 map；父 envelope 上的 `subagent_update` 建立映射，子 envelope 的 update 仍落到父聊天。OpenCode 在 `clientCapabilities._meta["opencode/child-session-updates"]` 启用后走 `opencode/session/child_update` 私有通道（完整 child 文本、工具终态和 created→running→completed 生命周期），未启用时退回父信封上的 `_meta.opencode/child-session` 工具路由；UI 都收进 child transcript，不截断父回复：child 的行不进入主对话流，展开子代理卡片后显示在卡片内一个最大 340 DIP、可独立滚动的窗口里。OpenCode child 是托盘专属（不建 `RoleSubagent` 对话流卡片，父会话里的原生 `subagent` 工具调用按普通工具卡渲染），合成 Agents 托盘（`Subagent list`）行并展示 `[N]` 父回合、耗时、模型/推理强度与失败 Error（child token 由终态/历史 hydrate 时后台执行 `opencode session export --standalone` 读回并归一化，写入行与 `subagents[]`）；历史回放从父会话原生 `subagent` 工具调用的 `rawOutput.metadata.sessionID` 发现 child，并通过共享进程上临时 view 的 `session/load` 后台补齐 child transcript、configOptions 与结果；`session/list` 返回的 child 行按 `_meta` 过滤，不进入侧栏会话列表，旧版本已导入的 child 存档行也会在同步时删除（见 [opencode.md](opencode.md#子代理列表与历史回放)）。child 工具卡只在没有卡片兜底时显示 `Subagent · <name>`（超长横向滚动），卡片窗口内不逐行重复；assistant 正文不单独加标记。后台 child 的父 prompt 先返回时，浮动计时和 `Took` 行延后到最后一个 live child 结束、且主会话自动续写安静一个窗口之后，child 终态兜底收尾 pending 工具；子权限沿用父 Chat 队列并标注 `Subagent`，退出/重放结束时统一关闭未完成的 child 流。
- 权限与提问：`session/request_permission` 与 `elicitation/create` 回调都阻塞；权限弹窗用 MyGo `ui.DialogBase` + 本地 `arrive`/`shade` 做遮罩与入场，展示工具名、入参和 agent 给出的 `options`；`rawInput.toolSummary`（Antigravity）或 `rawInput.description`（Command Code）存在时作为主标题，工具 `title` 降为次行；只有弹窗按钮会作答（选项回 `optionId`，`Cancel` 回 `cancelled`），点遮罩或按 Esc 被吞掉，避免误拒绝。Antigravity、OpenCode 与 Command Code 会话在 composer 操作行额外提供客户端侧「自动确认」开关（仅这三个 agent 显示，按 agent 记入 `lastSelections.<id>.autoApprove`），开启后优先以 `allow_once` 自动应答非提问类权限请求，缺省时退回其它 `allow` 选项。两类提问共用权限队列和 composer 上方与输入框同宽的独立面板：Command Code 的 `ask_user_question` 由 `internal/ui/question.go` 识别 `kind=other` + `rawInput.question/options` + `option_N`，只列选项和 `Skip`（回 `cancelled`）；Antigravity 的 `ask_question` 由 `internal/acp` 声明 `elicitation.form`、`internal/session` 接入 `OnElicitation`，`internal/ui/elicitquestion.go` 解析 `requestedSchema` 的 `qN`/`qN_other`，支持多题、单选/多选和自由输入 `Other`，提交回 `accept` + `content`，`Skip` 回 `cancel`，无法解析的 form 只显示 message 和 `Skip`；两者都不展示传输 JSON，自动确认永不跳过提问，见 [components.md](components.md) 与 [agy.md](agy.md#ask_question-与提问表单elicitationcreate)。
- 通用外观（按钮、弹窗、空状态、代码块、图标）都在 `internal/ui` 的 `widgets.go` 与 `components.go`，不依赖第三方 UI 库；见 [components.md](components.md)。
- 配置：模型面板按 agent → provider → model → thinking 选择；模型/思考来自 `configOptions`（切换模型时由响应/`config_option_update` 整组替换），mode 来自真实 `modes`，不硬编码。Antigravity 也可在设置里配置网关，应用用 agy 的 gateway 模式启动：注入 `AGY_LLM_GATEWAY_*`、在 initialize 后调用 ACP `authenticate("gateway")`，模型列表由设置里的 `modelEntries`（id + 每模型手动输入的 `reasoning`）决定，为空时才读端点 `/v1beta/models`，并生成 `<data>/agy-provider.env`；所有自定义供应商都使用同一个 loopback 桥，包括 Models 为空的 Gemini；Gemini Always 改调非流式并回放原生 JSON 为 SSE，Auto 兼容 JSON 响应且实时 Flush 真正的 SSE，不改变原生工具策略。桥在每次请求中按模型覆盖 agy 自带的推理参数；保存时在同一监听地址原子更新配置，在途请求继续完成，后续请求使用新值。不补本地 Thinking 选择器，也不创建会话独立桥（见 [agy.md](agy.md)）。pi-acp v1 把 thinking levels 同时放进 `modes` 的兼容块会被过滤。agent 只在会话开始前可选；未连接的草稿用发现阶段的配置探测缓存显示模型、thinking 和 mode，选择在 Connect 后补发。每个 agent 的 model/thinking/mode 存入 `settings.json` 的 `lastSelections`，新建草稿和切换 agent 时恢复，Connect 时用 agent 返回的列表校验。ACP 只报告当前模型的档位，所以配置探测会在同一个临时进程里把未缓存模型逐个切换并存入 `<data>/model-config.json`（`internal/modelconfig`）；下次启动用模型列表对照该文件，只扫新模型。草稿切到已缓存的 model 直接显示其档位，未缓存时才隐藏并等 Connect 后由 agent 给出。
- 输入：`ui.TextAreaBase` 嵌在可拖动高度的 composer 卡片中；Enter 发送、Shift+Enter 换行；流式期间 Send 切换为 Stop；支持图片附件。
- 多会话：左侧栏按 workspace 分组（右缘可拖动改宽度，双击恢复默认），先显示打开会话，再显示该目录的已保存会话；打开会话的状态用行背景表达：流式为移动的绿色斜线，其他会话结束/报错为绿底，当前会话结束为蓝底，权限请求为蓝/白闪烁。两类会话合并后默认只列前 5 条，`Show N more` / `Show less` 展开收起，展开状态不落盘（启动时默认折叠）。会话名前的内联图标标明 agent（pi 的方块 mark、Command Code 的 # 徽标、Codex 的终端 mark、OpenCode 的方框 mark，`internal/ui/agenticons.go`，随主题变色）；已保存会话用存档里的 `agentId` 画同一个图标，标题栏也用同一图标标当前会话，模型 chip 左侧也用它标当前 agent。工作区头部 `⋯` 可移除该分组（软删除，只隐藏不删记录/会话），移除项通过 “Show removed (N)” 查看并从同一菜单恢复。工作区的 `＋` 新建独立进程；连接在首条消息或打开存档时自动发生。打开会话的 `⋯` 菜单还可 `Force stop`：确认后关闭该会话的 agent 进程并中断当前回合，保留 transcript/session id/配置/输入，标签页进入休眠；没有已连接或连接中的进程时该项置灰。`＋` 在同一目录新建前会丢弃未使用的空草稿。空闲会话 15 分钟后由后台 sleeper 自动关闭进程，但保留 transcript、session id 和输入，行继续用 `◷` 图标标记；发送时用 `session/load` 唤醒，见 [features.md](features.md)。
- 权限与提问：模态/提问面板只显示当前会话的请求，权限模态标注 `Chat: …`；后台请求只排队，由侧栏该会话行的蓝/白闪烁提醒，用户切到该会话时才显示，切走时隐藏但保留；回答按所属 `Chat` 路由；遮罩/Esc 不关闭权限弹窗，提问面板的文本输入框聚焦时 composer 不抢焦点。
- 历史：启动直接从 `sessions.json` 展示；点击存档行按记录的 agent + sessionId 执行 `session/load` 重放历史。已打开会话不重复显示，当前会话已有消息或流式时在新标签页打开。`⋯` 可复制完整的 `agentId:sessionId`、重命名（showName）或软删除（show=false），删除项通过 “Show deleted” 恢复。
- MCP：尚未提供配置 UI；`session/new` / `session/load` 仍按 ACP 要求发送空 `mcpServers` 数组。输入 `/` 时 composer 上方出现命令面板，解析 `available_commands_update`。
- Git 面板：右侧可折叠、宽度可拖动（默认 300 DIP，见 [layout.md](layout.md)），跟随当前会话 workspace；`internal/git` 异步执行 status/log 与 stage/commit/fetch/pull/push，无 git 或非仓库时只显示安装/`git init` 提示（见 [git.md](git.md)）。
- Files 面板与 Git 共用右侧列：懒加载 workspace 文件树，用 `internal/git.LoadStatus` 读取只读状态，支持新建/重命名/删除、右键揭示和拖动移动；只操作当前 workspace，不经过 shell（见 [files.md](files.md)）。
- 诊断：暂无查看面板；agent stderr、协议错误、探测失败与本地空回复告警仍写入 `logs/<agent>.log`。
- 计划/会话用量：composer 上方 plan；上下文环形进度 + 会话 token 合计（`2% · 3.2M`）在 composer 右下角，hover 后上方弹出明细 panel（输入 / 缓存写入 / 缓存读取 / 输出 / 思考 / 会话合计 / 上下文 / 额度），会话标题在标题栏显示。
- 用量图：侧栏 Settings 下方的 Usage modal 默认本月完整日历、按实际 28/29/30/31 天双柱堆叠，可切本年 12 月；每个日/月左柱 Token、右柱估算花费，左右轴各用独立刻度，多币种右柱可切换查看而不混加/换算，汇总与表格仍列全币种。旧 Today/7d/30d/All time 按钮删除。每个系列是分组或未分组模型，图、日/月及整期总量、花费包含全部模型，只有下方 hover 日/月模型表按 token 总量截前 10 行；其下 Agent 表汇总同一日/月的全部模型用量与花费，用户回合/子代理归属会话 Agent、一次性任务归属其 agentId，两张表共用滚动区域。初始今天/当前月，保留最后 hover 方便点行；展开只读计数和全部原始完整模型值，不编辑价格。
- 用量设置：Usage 标题行 Settings 打开独立 modal，替换总览且每帧只构建一张；Back 回图、Close 关全部、Esc 仅关设置回图。只保留 groups/assignments 两个标签，分别管理空组及组名+四费率+货币、可搜索的全历史完整模型下拉分配；独立 Prices 标签及其表单已移除，已有完整值/裸名/组名价格保留并继续参与估算。Merge 开关只影响未分组模型，放在 assignments；旧 Groups.Models 保留兼容，详见 [usage.md](usage.md)、[components.md](components.md)。
- 跨 goroutine 改状态：`win.Update(func(){ ... })`；没有窗口的测试用 `App.Flush` 排队应用。
- 资源：`mygo.App.Path(mygo.PathResources)`；数据与设置：`mygo.App.Path(mygo.PathUserData)`。
- 登录：只展示 agent 的 `authMethods` / 命令，由用户在外部终端自行解决；不内嵌终端。
- 参考 MyGo 示例：`examples/markdown-chat`。

## 数据与配置

存储在 `mygo.App.Path(mygo.PathUserData)`：

```
settings.json        lastAgent、lastWorkspace、workspaces、removedWorkspaces、lastSelections（每个 agent 的模型/thinking/mode）、appearance、theme、fonts、viewerWidth、sidebarWidth、rightPanelWidth、notifications、dockBadge、webhook（飞书通知）、paths 覆盖、agyProvider（可选供应商网关）、oneOff（独立原生 API 的 protocol/baseURL/apiKey/model）
agy-provider.env    agyProvider 生成的 0600 env 文件（AGY_ACP_ENABLE_GATEWAY_AUTH / AGY_LLM_GATEWAY_URL / AGY_LLM_GATEWAY_API_KEY / AGY_LLM_GATEWAY_HEADERS / 额外变量）
sessions.json        唯一用量账本及本地会话存档：agentId、sessionId、cwd、title、showName、show、会话时间、用户消息发送时间/运行时间/token/模型、子代理运行、最近一次上下文用量；顶层还存不属于任何会话的一次性任务用量（oneOffs）
usage.json           v2 用量设置：prices、groups（保留旧 Models 规则）、modelGroups（完整模型显式分配/取消）、mergeModels、period（month/year）；不存 token 数字
logs/                每个 agent 的 stderr / 协议日志（1 MiB 滚动，保留一个 .1 备份）
```

旧版 Tasks 串行队列已移除；应用不再读写 `<data>/tasks.json`，也不迁移或主动删除该文件及 `<workspace>/tasks/` 下的既有总结。总结仍可通过 Files 面板作为普通 Markdown 文件查看，一次性任务与子代理功能不受影响。

`settings.json` 由 `internal/settings` 读写：

- 结构：`{version, lastAgent, lastWorkspace, workspaces, removedWorkspaces, lastSelections, appearance, theme, language, fonts, viewerWidth, sidebarWidth, rightPanelWidth, notifications, dockBadge, webhook:{enabled,feishuURL,skipPermission,skipFinished}, paths:{shell,node,pi,commandCode,codex,openCode,agy}, agyProvider:{enabled,baseURL,apiKey,headers,extraEnv}, oneOff:{protocol,baseURL,apiKey,model}}`。`workspaces` 保留全部已知目录（含软删除项），`removedWorkspaces` 是软删除标记，二者都按侧栏顺序保存；`lastSelections` 按 agent ID 保存 `{configOptions:{id:value}, mode}`（模型、thinking、其他 select 和 session mode，见 [features.md](features.md)）；`appearance`/`theme` 缺省为 `system`/`default`（见 [themes.md](themes.md)）；`language` 缺省为空（跟随系统），可选 `system`/`en`/`zh-Hans`（见 [i18n.md](i18n.md)）；`notifications` 和 `dockBadge` 缺省为 true，显式 false 会持久化；`sidebarWidth`/`rightPanelWidth` 是拖动后的左右分栏宽度，缺省 0 表示内置宽度（292/300 DIP，见 [layout.md](layout.md)）。
- 保存时机：切换会话、选择 agent/目录/model/thinking/mode、添加/移除/恢复工作区、切换设置面板里的语言/外观/主题/系统通知/Dock 角标、修改飞书 Webhook 开关/地址/事件、保存 Antigravity 供应商、保存/清除一次性任务 API 设置、Connect 校验成功、退出。写入是原子的（同目录临时文件 + rename，0600），父目录不存在时创建。
- `webhook` 是可选的通知通道：只向用户填写的飞书自定义机器人地址发一张 1.0 结构卡片（事件标题配色 + 会话名 + 本轮提问或截断正文 + `agent · workspace · 时间` 页脚），可填写 `签名校验` 的密钥给每次请求签名；不重试、不排队，失败只写设置面板的 notice；地址在加载和发送前校验（https + `/open-apis/bot/v2/hook/`），非法时只警告、保留原值。详见 [webhook.md](webhook.md)。
- 加载容错：文件缺失用默认值；JSON 损坏、相对路径、未来版本只产生警告（标题栏/侧栏显示），其余字段照常使用，绝不阻塞启动。
- 路径优先级：`ACP_GUI_*` 环境变量 > `settings.json` 的 `paths` > 登录 shell 解析。显式覆盖无效时保留 shell 结果并警告，不会把可用的路径清空。
- Codex 使用 CLI 自己的供应商与模型配置；旧版 `codexProvider` 设置会被忽略并在下次保存时移除，旧的模型 catalog 文件不再被引用。详见 [codex.md](codex.md)。
- `agyProvider` 不读写 `agy` 自己的登录和 settings.json；`protocol`/`streaming`/`tools`/`baseURL`/`apiKey`/`headers`/`modelEntries`/额外变量保存在 0600 的 settings.json 中，并原子生成 `<data>/agy-provider.env`（0600），关闭供应商或清空字段时删除。`modelEntries.reasoning` 是每模型的固定推理值，由用户手动输入，留空不覆盖；旧 `reasoningMapping` / `levels` 仅用于迁移，规范化后清除。应用注入 `AGY_ACP_ENABLE_GATEWAY_AUTH=1` 与 `AGY_LLM_GATEWAY_*`，并在 initialize 后调用 ACP `authenticate("gateway")`；模型列表来自网关 `/v1beta/models`（有 `modelEntries` 时由桥直接返回）。子进程环境只在启动时注入，但已连接的桥会话在下一次请求使用保存后的配置；关闭供应商时，已有桥地址保留到应用退出供旧会话使用；切换协议或清空模型列表不绕过桥。安装的 agy 帮助里列出 `--env-file` 时再按位置附加 `agy --env-file <path> acp` 或 `agy acp --env-file <path>`（帮助探测按路径+版本缓存、2 秒超时，超时按不支持处理）。非法 Base URL、请求头、推理值格式或额外变量在加载时警告并禁用该条，保存时拒绝。详见 [agy.md](agy.md)。
- `oneOff` 是一次性任务的独立 API 配置：表单参考 agy 供应商的显式保存/密码框，仍只持久化请求格式、URL、Key 和模型。可显式获取上游原生模型列表并下拉选择，模型输入始终可编辑、不要求目录接口或列表成员身份；可用未保存草稿发简短问答测试，列表与测试回复仅内存保留，Save 仍只本地校验。OpenAI Chat Completions / Anthropic Messages / Gemini generateContent 各自直接 HTTP 请求，不依赖 pi/Node 或本地协议转换桥；不读 agent 的凭据、不生成 env 文件。旧 `thinking` 字段忽略，旧模型保留文字但需用户补 URL 和正确 API 模型；清除设置取消面板检查、但不取消思考块总结或删除历史用量。详见 [one-off.md](one-off.md)。
- 保存最后一次状态（当前会话的 agent/工作区）、每个 agent 的模型/thinking/mode、侧栏工作区列表和每个工作区的折叠状态；不保存会话布局、图片草稿或消息。
- 会话索引单独放在 `sessions.json`，由 `internal/archive` 读写：`{version, sessions:[{agentId,sessionId,cwd,title,showName,createdAt,updatedAt,userTurns:[{number,sentAt,durationMs,tokens:{total,input,output,thought,cachedRead,cachedWrite},model,tps}],subagents:[{id,parentTurn,model,status,startedAt,durationMs,tokens:{total,input,output,thought,cachedRead,cachedWrite}}],usage:{used,size,cost:{amount,currency}},tokens:{total,input,output,thought,cachedRead,cachedWrite},show}], oneOffs:[{id,kind,agentId,model,startedAt,durationMs,tokens:{total,input,output,thought,cachedRead,cachedWrite}}]}`。`(agentId, sessionId)` 唯一；`show=false` 是软删除，`showName` 是本地重命名；`userTurns` 按用户轮次保存本地发送时间和该轮运行时间（prompt 发送到结果返回），供 Jump 和会话流在 `session/load` 重放后显示。pi 的 fork 回放会带每条消息的发送时间；Command Code 和旧 bundle 没有时间元数据，退回本地 `userTurns`（ACP 本身不提供消息时间或耗时）。`userTurns` 每行还带该回合的 `tokens` 与运行的 `model`，用量面板只读这些行，按本地日/月与分组或未分组模型汇总（见 [usage.md](usage.md)）；`tps` 是 pi 内置 token 速度扩展报告的最终输出速度，供 `Took` 行在重放后恢复（见 [pi-tps.md](pi-tps.md)）。`subagents` 是已到终态的子代理运行的用量（pi 在 plan 的 `_meta.piAcp.subagent` 里上报，OpenCode child 在终态或历史 hydrate 时通过 `opencode session export --standalone` 读回并归一化；`id` 是 producer/child 的幂等键，OpenCode 同一 child 的 follow-up 更新原行，`startedAt` 取父回合发送时间或本机启动时刻），面板把它的 token 按自己的 `model` 并入同名行、只计子代理次数不计回合（见 [pi-subagent.md](pi-subagent.md)、[usage.md](usage.md)）。顶层 `oneOffs` 是跑在任何会话之外的一次性任务调用（思考块总结或设置问答测试；`kind=thought_summary/api_test` 说明是哪种任务，`id` 是每次运行的幂等键），它不属于任何会话，所以不放进 `Session`：既无 sessionId 也无用户回合序号，新 API 调用按 `protocol/model` 并入同名行、`agentId=oneoff` 显示为一次性任务，旧 pi 调用保留 `provider/model` 和原归属；只计 `OneOffRuns` 不计回合（见 [one-off.md](one-off.md)）。`model` 是会话最近一次报告 usage 时的模型值。`usage` 是最近一次 `usage_update` 的上下文快照；agent 在 `session/load` 时通常不重放 usage，所以重启后先用它显示上下文环，新报告到达后覆盖。`tokens` 是会话 token 总量：pi 通过 `usage_update._meta.piAcp.sessionTokens` 报告权威 session 统计时整体覆盖；其它 agent 把每轮 `PromptResponse.usage` 相加作为兜底。`session/load` 不重放这些报告，重启后同样先用存档恢复 composer 上下文环上的会话 token 合计。
- 存档写入时机：session/new、load 成功，标题/轮次/上下文用量/累计 token 更新，重命名、删除/恢复。启动只读存档，且不会从存档补建 workspace；discovery 完成后，每个 ready agent 在后台自动调一次 `session/list` 合并（`cwd: null` 表示全部工作区并走完分页；有已连接进程时复用，否则临时 spawn；失败下次连接重试），之后该 agent 连接成功时再补一次。合并只保留 cwd 属于已添加 workspace 的会话，且绝不覆盖 `show/showName`。`session_info_update.title` 会立即写入存档；启动读存档时会把旧版本用首条 user 消息生成的图片临时路径标题清洗成正文或 `[Image]`，并把超过 15 个 rune 的 `title`/`showName` 截断（`internal/ui/title.go`，含 `…`、按 rune 切分），避免侧栏、标题栏和通知副标题被超长标题撑开。新增 workspace 时按该 cwd 过滤同步一次。文件为原子写入、0600；损坏 JSON 只在侧栏提示，不阻塞启动。
- 用量设置单独放在 `usage.json`，由 `internal/usage` 读写：`{version:2, prices, groups, modelGroups, mergeModels, period}`，0600 原子保存；默认 Merge=true、period=month，旧 today/7d/30d/all 和未知范围迁移到 month，旧 days 不导入，坏设置不影响 archive 账本。`modelGroups` 以去首尾空白、转小写的完整模型值为 key，空值是显式未分组、优先于旧通配规则；完整模型列表从全历史用量生成，不受图表 period/分组过滤。
  组改名迁移显式成员和精确价格 key；删除不删账本，并显式取消当前已记录的旧通配成员，保留其它组的旧 Models 规则。价格仍共用完整值/裸名/组名的旧 key 命名空间，UI 拒绝创建/改名到独立价格占用的组名；取价顺序是完整值 → 分组 → 裸名。价格编辑只在模型分组内提供；四费率必须有限非负，组价可清零移除而保留组。已有独立模型价格继续读取和保存，不提供独立增删改 UI；thought 已含在 output，不重复计数/收费。
- 用量缓存：Series key 包含 period、本地月初/年初边界和 Merge；`loadArchive` 及 archive/用量设置保存前显式失效（先于 nil store 检查和磁盘保存），因此修改既有回合而行数不变、内存模式或保存错误也能刷新图与全历史模型列表，跨本地 period 边界在下一次绘制重建。只读 archive 聚合，不从会话累计补数、不写第二份账本；hover/展开/标签/草稿不落盘。
- 不存 registry 快照，也不缓存探测结果：启动时重新检测。

`main.go` 把 `mygo.App.Path(mygo.PathUserData)` 传给 `ui.Options.DataDir`；`DataDir` 为空时完全不落盘（测试、便携运行）。

日志由 `internal/logs` 写入 `<data>/logs/<agent>.log`：

- 记录连接头（时间、agent、动作、工作区、命令行）、agent stderr 原样输出、`[protocol]` 错误、`[probe]` 发现失败和 `[exit]` 退出原因。
- 单文件上限 1 MiB；写满时旧文件改名为 `<agent>.log.1`（覆盖上一份备份），新文件继续写。文件模式 0600。
- 日志可能包含 agent 输出里的敏感信息，不在主界面展开，仅以文件形式保存。
- 写日志失败不影响会话，只丢掉文件副本。

## 安全与边界

- 只探测内置表里的 pi / command-code / codex / opencode / agy，不遍历可执行文件，也不接受表外 agent。
- 探测超时 5 秒；每次探测都要能杀掉进程组，不能残留。
- 不静默安装任何 agent；未安装时只展示安装提示/命令。
- agent 继承用户环境；不在日志里主动打印 API key。stderr 可能含敏感信息：主界面不展开，日志文件 0600。
- 不声明 `fs/*`、`terminal/*` 能力；未知 agent→client 请求一律拒绝。
- 应用自身的出站 HTTP 请求（agy 桥/上游与模型列表、一次性任务、更新检查、飞书 Webhook）使用 MyGo `netproxy.Transport()` 跟随系统代理与环境代理变量，回环地址直连（见 [agy.md](agy.md)）。
- 本地存档含 cwd 和 session id，只写用户数据目录（0600），不上传、不跨设备同步。
- 唯一的出站通知是用户自己填的飞书 Webhook（`settings.json` 的 `webhook`）：地址含 token、签名密钥也是凭据，都存 0600 文件、不进日志；卡片只发事件标题 + 截断正文 + agent/workspace 末级目录，不发完整 transcript、绝对路径或模型凭据，不内置地址、不做发现。
- 一次性任务仅向用户填写的原生 API 获取目录、发送简短测试问题或固定提示和选中的思考文本；Key 用对应协议请求头，保存在本应用的 0600 settings.json，不进日志/会话账本。生成请求 60 秒超时，目录请求总超时 20 秒且最多 32 页/10000 条，body（目录为累计）8 MiB 上限、错误脱敏、禁止重定向；设置面板异步执行、编辑/重开/清除后忽略旧结果，不使用 agent 登录或上传整个会话/工作区。
- 不代管 agent 登录与模型可用性：不自动检测凭据/配额，不代跑登录命令，不在应用内打开终端；一次性任务的模型获取和问答测试只在用户显式操作时执行。
- 不管理 Node 运行时（不捆绑、不安装、不升级），只定位用户已有的 Node。
- Git 面板只调用用户已有的 git，不经过 shell、不代登录、不弹出凭据提示；不执行 force push / hard reset / clean。
- vendored pi-acp / codex-acp 固定版本并附 LICENSE；更新走显式脚本，不自动跟随 npm。系统 CLI（pi / command-code / codex / opencode）的 npm 新版本只在侧栏提示；不下载、不安装、不执行更新。OpenCode 的版本来源按安装的 major 分流（1.x → `opencode-ai`，2.x → `@opencode/core`），升级由 `opencode upgrade` 或 CLI 自更新完成。agy 不在 npm 上发布，侧栏读它自己的纯文本 manifest；格式变化或不可达时显示 `Update check failed`，升级由用户执行 `agy update`（见 [agy.md](agy.md#版本与更新)）。

## 相关文档

- [ACP 规范符合性](acp-conformance.md)
- [Agent 发现](discovery.md)
- [pi 集成](pi.md)
- [Command Code 集成](command-code.md)
- [OpenCode 集成](opencode.md)
- [Codex 集成](codex.md)
- [会话能力与 UI](features.md)
- [一次性任务原生 API](one-off.md)
- [用量日历图与独立设置](usage.md)
- [飞书 Webhook 通知](webhook.md)
- [UI 组件库](components.md)
- [右侧 Git 面板](git.md)
- [Protolab 面板](protolab.md)
- [右侧 Files 文件面板](files.md)
- [测试与计划](plan.md)
