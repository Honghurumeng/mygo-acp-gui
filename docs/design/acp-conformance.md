# ACP 规范符合性

审计基线：ACP v1 稳定 schema `1.32.0`（2026-11-14）。项目在 `initialize` 中声明 `protocolVersion: 1`，所以本文的“稳定规范”特指上游 `schema/v1/schema.json`；`schema/v1/schema.unstable.json`、RFD 和 `_meta` 私有字段都只算 draft/扩展，不能写成“标准 ACP v1”。

## 结论

| 类别 | 现状 |
| --- | --- |
| 基础 ACP v1 链路 | 合规：`initialize`、`session/new`、`session/prompt`、`session/cancel`、`session/update`、`session/request_permission` |
| 客户端能力 | `fs: false` / `terminal: false` 合规；`elicitation.form` 按稳定 v1 声明并处理 `elicitation/create`；`subagents` 属于 v1 draft，且默认发送；OpenCode child 通道由 `clientCapabilities._meta` 私有标志启用 |
| 子代理语义 | ACP draft 部分实现；OpenCode 私有 child 通道已启用完整文本/工具/状态；仍缺 `session_message_chunk`、upsert、`null` 清除、idle 语义 |
| pi-acp 状态/回放/会话控制 | `_meta.piAcp.*` 与 `piAcp/session/*` 都是 fork 私有扩展，不是 ACP 标准 |
| 旧 codex-acp | `subagent_spawned` / `subagent_state_update` 是历史私有事件 |
| 可选方法 | 未按 `loadSession` / `sessionCapabilities.list` / `close` 做能力预检 |
| 稳定字段覆盖 | `ContentChunk.messageId` 已用于 live 分组；replay 行身份、grouped/boolean config option、`title: null` 清除尚未实现 |

## 稳定 v1 合规项

- `initialize` 发送 `protocolVersion: 1`、`clientInfo`、`fs`/`terminal = false`；不声明 `fs/*`、`terminal/*`。
- `session/new` / `session/load` 使用绝对 `cwd`，始终发送 `mcpServers`（当前为空数组）。
- `session/prompt` 使用 `text` / `image` 内容块；发送图片前检查 `promptCapabilities.image`。
- `session/cancel` 作为 notification 发送；权限回执使用 `selected` + `optionId` 或 `cancelled`。
- `elicitation/create`：客户端声明 `clientCapabilities.elicitation.form = {}`（不声明 url），
  接受 `mode: "form"` 的 `requestedSchema`（`oneOf`/`anyOf`/`enum` 单多选 + `*_other` 文本），
  回 `{"action":"accept","content":{…}}` 或 `{"action":"cancel"}`；未知表单回退到只显示
  message 和 `Skip` 的兜底面板（仍回 `cancel`，不挂死请求）。Antigravity 的
  `ask_question` 走这一稳定方法。注意 `session/load` 只重放 `tool_call` 的
  `rawInput.questions`，不回放 elicitation 答案；GUI 把用户回复存进本地
  `sessions.json` 的 `askQuestions` 并在回放时按 `toolCallId` 恢复。
- JSON-RPC 错误保留 `code` / `data`；`-32000` 按认证错误处理。
- `session/update` 的稳定类型已覆盖：message/thought chunk、tool call、plan、`available_commands_update`、`current_mode_update`、`config_option_update`、`session_info_update`（标题非空时）、`usage_update`。
- 未知 `sessionUpdate` 安静忽略；`session/request_permission` / `elicitation/create` 之外的
  未知 agent → client 请求回 `-32601`。

## 超出稳定 v1：子代理

### 默认发送 `clientCapabilities.subagents`

`internal/acp.DefaultClientCapabilities` 无条件设置 `Subagents: &SubagentCapabilities{}`，因此每次 `initialize` 都发送 `"subagents": {}`；`internal/acp/client_test.go` 的 `TestCall` 也强制要求它存在。

上游 v1 稳定 schema 的 `ClientCapabilities` 只有 `fs`、`terminal`、`session`、`auth`、`elicitation`（随版本略有增减），没有 `subagents`。`subagents` 只存在于 `schema/v1/schema.unstable.json`，对应尚未稳定的 Subagent Sessions RFD。因此：

- 它可以作为 draft 能力使用，但文档不能称为“标准 ACP v1 子代理”。
- 如果目标改为严格稳定 v1，应默认不发送，或做成设置项；`TestCall` 也要同步调整。

### `subagents: {}` 的语义大于当前实现

上游 draft 对这个 capability 的定义是：客户端理解 child association、work-state 快照、session-directed messages **和 chunks**、以及 restricted-session 语义。当前只完成了一部分：

| Draft 要求 | 当前实现 | 影响 |
| --- | --- | --- |
| `session_message_chunk` | `internal/session/events.go` 没有该常量和解析分支 | 流式会话间消息会丢失内容 |
| `session_message` upsert | 每收到一条就新建 UI 行；`MessageID` 解析后未用于身份 | 同一 `messageId` 的后续 patch 会重复显示 |
| 字段省略=保持、`null`=清除 | `parseSubagentUpdate` 用 `*string` / `Known` 标志，无法区分省略和 `null`；`applySubagentUpdate` 只应用非 nil / Known 字段 | `title`、`description`、`cwd`、`state`、`capabilities` 无法被清空 |
| `state.idle` 可复用、不是终态 | `subagentStatusLabel` 把 idle 显示为 Completed，`subagentStateTerminal` 把 idle 算终态 | UI 把可继续接收任务的 child 显示成已完成 |
| child 可跨父回合复用 | OpenCode 私有 child 通道（`ChildSession.Live`）的 child 在父 prompt 返回后保持运行，由通道的终态收尾；其它 agent 的 child 仍在父 prompt 结束时被强制改为 completed/failed/cancelled | 私有通道已符合；draft 通用语义仍不完整 |

结论：保留 `subagents: {}` 就必须补齐上述 draft 语义；否则这个 capability 的声明不真实。

### `SessionCapabilities.Subagents` 不存在

`internal/acp.SessionCapabilities` 里有 `Subagents json.RawMessage`，但上游 v1 stable 和 unstable 的 `SessionCapabilities` 都没有 `subagents`。只有 **client → agent** 的 `ClientCapabilities.subagents`；没有 agent 侧的 `sessionCapabilities.subagents`。该字段目前未被使用，应删除；`docs/design/discovery.md` 的旧示例已同步删掉 `sessionCapabilities.subagents`。

## 规范外的兼容/私有扩展

这些不是稳定 ACP，但都有明确用途；文档和代码注释必须标明来源。

### pi-acp `_meta.piAcp`

`internal/session/events.go` 读取以下私有字段：

- `_meta.piAcp.startupInfo`：pi 启动信息，属于 fork 生成的伪消息。
- `_meta.piAcp.notice` / `_meta.piAcp.notify`：重试、压缩、排队、实时失败轮次（`turn_error`）、扩展通知。
- `_meta.piAcp.replay`：`session/load` 时每条持久化消息的 key 和时间戳。
- `_meta.piAcp.entryId`：pi 会话文件里这条 user 消息的 entry id（回放时挂在 `user_message_chunk` 上；实时 `session/prompt` 的 `_meta.piAcp.entryId` 是本次 prompt 新写入的 user 消息 id）。GUI 用它把显示出来的 prompt 行对应到 pi 的条目，fork 点就落在这个 entry 之前。
- `_meta.piAcp.rekey`：私有会话切换（`piAcp/session/{new,fork,clone}`）后，在**旧** session id 上发出的 `session_info_update`，携带新 id、旧 id、kind 和 session file。
- `_meta.piAcp.sessionTokens`：`usage_update` 上附带 pi `get_session_stats().tokens` 的权威 session 总量；GUI 优先用它覆盖本地累计，缺失时退回相加 `PromptResponse.usage`。
- `_meta.piAcp.status`：`session_info_update` 上转发 pi `ctx.ui.setStatus` 的临时状态 `{key, text}`，`text: null` 表示清除；fire-and-forget，不回 `extension_ui_response`。fork 只转发 `acp-gui-` 前缀的 key，GUI 只消费 `acp-gui-tps` 的结构化 token 速度 JSON（见 [pi-tps.md](pi-tps.md)），其他 key 忽略。

`_meta` 本身是 ACP 允许的扩展点，但这些字段的语义是 pi-acp fork 私有的，其他 agent 不保证。稳定 v1 的 `ContentChunk` 已经有标准 `messageId`；客户端现在用它把同一消息的流式文本/思考固定到一行（OpenCode 的思考 id 带 `:reasoning:<n>` 后缀，解析时归一化），replay 行身份仍优先用 `_meta.piAcp.replay`。

### pi-acp 私有会话控制方法

fork 把 pi RPC 的 `new_session` / `fork` / `clone` 暴露成 ACP 扩展方法（SDK 的 `Agent.extMethod`，不在任何上游 schema 里）：

| 方法 | 参数 | 返回 |
| --- | --- | --- |
| `piAcp/session/new` | `{sessionId, parentSession?}` | `{kind, cancelled, sessionId, previousSessionId?, sessionFile?, message?}` |
| `piAcp/session/fork-messages` | `{sessionId}` | `{messages: [{entryId, text}]}` |
| `piAcp/session/fork` | `{sessionId, entryId}` | 同上 + `message` |
| `piAcp/session/clone` | `{sessionId}` | 同上，无 `message` |

它们是**会话内切换**，不是 ACP `session/new`：不新建 ACP 会话、不 spawn 新进程，只让同一个 pi 子进程换到另一个 pi 会话，所以 ACP `sessionId` 改为返回值，客户端必须按旧 id 上的 `session_info_update._meta.piAcp.rekey` rekey。能力在 `initialize.agentCapabilities._meta.piAcp.sessionControl` 公告；其它未知方法仍回 `-32601`。文档不得把这组方法写成 ACP 标准，也不能拿它证明“pi 支持并发会话”——`closeAllExcept` 限制不变。

### OpenCode child-session 扩展

OpenCode 2.4.3 有两条 child-session 路径，都是私有扩展，不是 ACP v1 draft 的 `subagent_update`：

- **兼容回退**：child 工具调用复用父会话的 `session/update` 信封，子会话身份只在 `_meta`：

  ```json
  {"sessionUpdate":"tool_call","toolCallId":"ses_child:call_...",
   "_meta":{"opencode/child-session":{"id":"ses_child","parentID":"ses_parent","depth":1,"title":"..."}}}
  ```

  回退路径覆盖不全，结束时可能收不到工具终态和 child 生命周期。

- **私有 child 通道（客户端主动启用）**：`initialize` 的
  `clientCapabilities._meta["opencode/child-session-updates"] = true` 后，OpenCode
  发送扩展通知 `opencode/session/child_update`，`type` 为 `status`
  （`created`/`running`/`completed`/`interrupted`/`failed`）或 `update`（一条完整
  `sessionUpdate`）。这条通道有 child 文本、思考、工具终态和生命周期。

`internal/acp.DefaultClientCapabilities` 默认发送该 `_meta` 标志；`internal/session`
同时处理 `session/update` 和 `opencode/session/child_update`，统一解析为
`Event.ChildSession`（`Live: true` 表示私有通道）。它是 OpenCode 私有字段：其它
agent 会忽略未知 `_meta`，文档不能把它写成 ACP 标准。回退路径的
`_meta.opencode/child-session` 仍然保留，用于旧版本或未启用通道的会话。

### Antigravity `models` / `mode` 重复

`agy acp` 1.5.22 的 `session/new` 同时返回两套模型/模式信息：

- `models`（`availableModels` / `currentModelId`）是较新的 ACP draft 字段，`availableModels`
  的 `modelId` 把 effort 拼进去（`gemini-4-hydrogen-high`）；
- `configOptions` 里另有 `model`（不带 effort）、`thought_level` 和 `mode` 三个 select。

本应用以 `configOptions` 为界面来源：`internal/session.applySessionState` 只在没有 model
config option 时才用 `models` 合成一个（[legacy `models`](#legacy-models-与-sessionset_model)），
所以 Antigravity 不会出现四份带 effort 的重复模型，thinking 仍由 `thought_level` 控制。
`configOptions.mode` 与 `modes` 是同一份数据：composer 的 mode chip 用 `modes`，模型面板
在有 `modes` 时通过 `withoutModeOptions` 隐去重复的 `mode` select（OpenCode 只发
`configOptions.mode`，不受影响）。`agentCapabilities._meta.antigravity`（`tier`、
`systemPrompt.append`）是 Antigravity 私有扩展，本应用不解析。

### 旧 codex-acp 事件

`subagent_spawned` / `subagent_state_update` 是旧版 codex-acp 的私有 child 通知，`internal/session/events.go` 把它们归一化为 `subagent_update`。它们不在 ACP 规范中，保留只是为了兼容旧 bundle。

### legacy `models` 与 `session/set_model`

`internal/session.applySessionState` 会把旧 agent 的 `models` 块合成一个 `id=model` 的 `configOptions` 项，之后仍然调用 `session/set_config_option`。文档曾写“旧适配器回退 `session/set_model`”，但代码没有这个回退；只支持 legacy `models` 的 agent 在切换模型时会失败。

可选处理：

- 补 `session/set_model` 兼容路径；或
- 删除“回退”承诺，并明确 legacy `models` 只用于展示，切换模型需要 `session/set_config_option`。

### `dropLegacyThinkingModes`

`internal/session.dropLegacyThinkingModes` 用于过滤 pi-acp v1 把 thinking levels 塞进 `modes` 的非标准行为。它是 pi 兼容补丁，不是 ACP 模式语义；如果真实 mode id 恰好与 thinking 选项值重合，可能误删合法 modes。

### 宽容读取

以下行为只影响读取，不会向 agent 发送非标准字段：

- `content` 被编码成字符串（`internal/session/events.go` 的 `contentBlocks`）。
- `session/update` 的 update 放在 envelope 顶层而不是 `update` 字段。
- `models`、`subagent_spawned`、`subagent_state_update` 等旧字段/事件。

## 能力协商缺口

ACP 规定可选方法只有在 agent 声明对应 capability 后才可用。以下调用目前没有预检：

| 方法 | 当前调用点 | 需要 |
| --- | --- | --- |
| `session/load` | `internal/session.Start` / `LoadSessionAt`、`internal/ui` 打开存档 | 检查 `agentCapabilities.loadSession`；不支持时隐藏 load 入口或提示不可用 |
| `session/list` | `internal/session.ListSessions` / `ListSessionsIn`（probe.go）、`internal/ui` 启动同步 | 检查 `agentCapabilities.sessionCapabilities.list`；不支持时跳过而不是报错 |
| `session/close` | `Session.Close` / `CloseSessionID`、UI 关闭会话 | 检查 `agentCapabilities.sessionCapabilities.close`；不支持时直接关进程/忽略 |

`session/set_mode` 和 `session/set_config_option` 通常由返回的 `modes` / `configOptions` 隐式表明可用；当前 UI 也只在有选项时展示。`session/delete`、`session/resume` 等可选方法没有使用，不属于缺口。

## 稳定字段覆盖不足

这些方向不是“超出规范”，而是规范内字段没有消费完整：

### `ContentChunk.messageId`

稳定 v1 的 `agent_message_chunk` / `user_message_chunk` / `agent_thought_chunk` 可以带 `messageId`。`internal/session.Event` 已经解析它；`ui.applyUpdate` 用规范化后的 id（OpenCode 的思考 id 带 `:reasoning:<n>` 后缀）把同一消息的文本/思考固定到同一行，不同消息各自成行。没有 `messageId` 的 agent 保持原来的按角色/当前行合并。

replay 仍用 `Event.Replay`（pi 私有 `_meta`）判断新行；codex-acp 使用标准 `messageId`，因此 codex 的 `session/load` 重放仍可能把同角色的相邻消息合并错。建议 replay 行身份也优先用 `messageId`，`_meta.piAcp.replay` 只作为没有 `messageId` 时的 fallback。

### `SessionConfigOption` 的完整联合类型

稳定 v1 的 `SessionConfigOption` 是 `select` / `boolean` 的联合，`select` 的 `options` 还支持 grouped（`{group, name, options}`）和 flat 两种形式。当前 `internal/acp.ConfigOption` 只按 flat select 解码：

- `CurrentValue string` 遇到 `boolean` 的 `currentValue: true` 会让整个 `session/new`/`session/load` 解码失败。
- grouped select 会被解成空 `value` 的选项，UI 显示空白项。
- `ui.composer` 只把 `Type` 为空或 `select` 的选项当 select。

当前客户端没有声明 `session.configOptions.boolean`，所以 agent 不应发 boolean；但 grouped select 是 `select` 的合法形式，应该支持。至少应按 schema 的 `x-deserialize-skip-invalid-items` 思路逐项容错，而不是整份失败。

### `SessionInfoUpdate` 的 `null`

稳定 v1 的 `session_info_update.title` / `updatedAt` 为 nullable，`null` 表示清除。当前 parser 用 `string`，UI 只在标题非空时更新，所以 `null` 被当成“没更新”。需要保留“字段是否存在/是否为 null”的信息。

### `PromptResponse.usage`

`usage` 在 v1 stable 的 `PromptResponse` 中不存在，属于 `schema.unstable.json`。当前 `internal/acp.PromptResult.Tokens()` 解析为单个 ACP prompt 的 `acp.PromptUsage`，UI 在 agent 没有提供权威 session 总量时才把它累加进 `acp.SessionUsage`（并写入 `sessions.json` 的 `tokens`）；pi-acp 的 `usage_update._meta.piAcp.sessionTokens` 会优先整体覆盖。schema 的字段描述写的是“across all turns”，但 pi-acp/codex-acp 实际返回 prompt 级用量（pi-acp 已把该 prompt 内所有 assistant response 相加），所以客户端不能把 single response 当成会话总数。文档必须标注为 draft 字段，不能写成“ACP 标准用量”；`usage_update` 仍只表示上下文 used/size。

### 未处理的稳定/通知扩展

`notice`、`compaction_update`、`compaction_summary_chunk`、`plan_update`、`plan_removed` 等当前未解析，但客户端也没有声明对应 capability（`session.notices`、`session.compaction`、`plan` 等），所以这是“没接”而不是协议违规；启用前需要先声明能力并补解析。

## 待办

- [ ] 明确子代理目标：严格稳定 v1（默认关闭 `subagents`、删除 `SessionCapabilities.Subagents`、修正文档）或继续完整实现 v1 draft。
- [ ] 若保留 draft：处理 `session_message_chunk`、`session_message` upsert、`subagent_update` 的 `null` 清除、idle 可复用语义；父回合结束时的 child 收尾已按 `ChildSession.Live` 区分（私有通道保留运行，其余 agent 仍强制结束）。
- [ ] 给 `session/load` / `session/list` / `session/close` 加 capability 预检，不支持时静默降级。
- [ ] 用稳定 `ContentChunk.messageId` 作为 replay 行身份，`_meta.piAcp.replay` 仅作 fallback。
- [ ] 支持 grouped select / boolean config option，或至少逐项跳过坏选项，避免整份 `session/new` 失败。
- [ ] 支持 `session_info_update.title = null` / `updatedAt = null` 的清除。
- [ ] 补 legacy `models` → `session/set_model` 兼容，或删除相关文档承诺。

## 相关测试

- `internal/acp/client_test.go`：`TestCall` 强制 `subagents` 和 OpenCode child 通道的 `_meta` 标志存在。
- `internal/session/events_test.go`：`TestParseEventSubagentUpdate` 覆盖 `subagent_update` 的基本解析（不覆盖 `null` 清除 / chunk / upsert）；`TestParseChildUpdate` 覆盖私有通道的 status/update。
- `internal/ui/subagent_test.go`：`TestLiveSubagentKeepsTurnOpenUntilItFinishes` 用一个父回合先结束的真实假 agent 覆盖计时、终态和工具收尾。
- `internal/acp/usage_test.go`：`PromptResponse.usage` 解析。
- `internal/ui/replay_test.go`：replay 行合并（目前主要覆盖 pi `_meta` 路径）。
- `internal/session/real_agy_test.go`：opt-in 验证 Antigravity 的 initialize / session/new / configOptions / set_mode / list / load（`TestRealAgyProtocol` 不发 prompt；同文件 `TestRealAgyGateway` 会发 prompt 并断言 usage）。
