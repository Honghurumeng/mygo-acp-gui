# pi-acp fork 修改清单

目标：fork `https://github.com/georgeharker/pi-acp`（vendored 0.4.0 的来源），让 pi 通过 ACP 发出上下文用量、整轮 prompt 用量（含工具循环的多个 assistant 响应），正确暴露当前模型的推理强度，在实时与历史回放里保留 thinking、图片、失败轮次和消息边界/时间，让工具调用标题带上具体目标，把子代理的 id/描述/任务/结果/耗时/供应商/模型/推理强度透传到 plan `_meta`，把扩展的 `ctx.ui.setStatus` 透传到 `session_info_update._meta`，并把 pi 的 `new_session` / `fork` / `clone` 暴露成私有会话控制方法，同时修好扩展命令（`disposition: handled`）、prompt 失败和排队/cancel 的回合结算。客户端仍然只运行 vendored bundle，不引入运行时 npm/npx。

状态：已实施。源码在仓库根目录的 `pi-acp-main/`（随主仓库提交；`node_modules/`、`dist/` 不提交），产物已重新打包到 `resources/agents/pi-acp/`。

- bundle sha256：`4668b484bb692d2b3c234af38f7e6255655ee2dcf24a81fdf184c530ee04aab0`
- 体积：478 KiB（489,687 B）
- 上游基线：`@geohar/pi-acp@0.4.0`

## 1. fork 源码

### `session/list` 的工作区语义

上游用 `params.cwd ?? lastSessionCwd` 决定过滤条件，导致客户端省略字段或传 `null` 时都只返回当前进程工作区的会话。GUI 需要一次导入所有工作区的历史，因此改为：

- `cwd` 缺失（undefined，Zed 的 `{}`）→ 仍回退到 `lastSessionCwd`，保留项目内 `/resume` 语义。
- `cwd: null` → 明确表示“全部工作区”，不再回退。
- `cwd: "<绝对路径>"` → 只过滤该工作区。

分页仍按 50 条一页、数字 offset 游标。`listSessions()` 每页原本都会重新扫描全部会话文件（O(n²)），现在用 10 秒 TTL 的进程内缓存复用同一次扫描，GUI 拉 460 条历史从约 14 秒降到约 4 秒（含进程启动）。缓存在 `newSession` / `closeSession` / `deleteSession`（以及失败新建的清理）后立即失效，刚建好或刚删掉的会话不会在 10 秒内继续出现在 `session/list` 里。

### 会话标题

pi 没有自动起名：JSONL 里的 `session_info` 只在用户显式命名（`/name`、`pi --name`）时出现，`session/list` 的标题是读取时用首条 user 消息算出的兜底值，不是事件。带图片的 prompt 会被 pi 写成 `<临时图片路径> <正文>`，兜底标题因此变成 `/var/folders/.../pi-clipboard-....png`；GUI 只能等下次 `session/list` 同步才更新本地存档。

fork 改动：

- 新增 `src/acp/fallback-title.ts`：去掉开头的附件路径（要求 `/` 或 `~/` 开头、至少两个斜杠，避免误伤 `/name` 和 URL），保留后面的正文；只有路径时返回 `[Image]`；标题按 80 个 Unicode code point 截断。
- `src/acp/pi-sessions.ts` 的 `pickFallbackTitleFromHead()` 改用 `fallbackTitleFromContent()`，同时识别 content 里的 `image` 块。它是全文件 `readFileSync` + 只解析前 2000 行（读取不设上限、扫描设上限）：首条 user 消息落在 2000 行之后就放弃，返回 `null`。
- `src/acp/session.ts` 新增 `announceFallbackTitle()`：仅新建会话（`newSession`）启用；首次 `session/prompt` 前用 `get_state.sessionName` 判断是否已有显式名字，没有就合成一条 `session_info_update`（标题来自 ACP prompt 文本，不含 pi 注入的图片路径）。恢复的会话不合成，避免用「继续」覆盖原有的首条消息标题。`get_state` 失败时下次 prompt 重试；已有显式名字时绝不覆盖。
- `announceFallbackTitle()` 在 `prompt()` 里 fire-and-forget，不再 `await`：查 `get_state` 会让 `prompt()` 在 `startTurn()` 前让出事件循环，紧跟其后的 cancel / agent 退出会看到空的 `pendingTurn`，turn 永远不结算（组件测试里表现为 cancel、排队、proc-exit 一组用例失败）。标题是元数据，晚一个微任务发不影响 UI。
- 测试：`test/unit/fallback-title.test.ts`、`test/unit/session-title-update.test.ts`。

GUI 侧收到 `session_info_update.title` 后会走 `applyUpdate → setArchivedTitle` 直接写 `sessions.json`；启动读存档时也会清洗旧版本留下的路径标题（见 `internal/ui/title.go`）。

### 工具调用标题

ACP 客户端折叠工具卡片时只显示 `title`，`rawInput` 要展开才看得到。上游只把 bash 的 title 设为命令（`bashCommand(args)`），其他工具统一发 `title: toolName`，于是 read/write/edit/grep 的卡片只有“read”“edit”，看不出动了哪个文件；GUI 的详情面板又优先显示输出，参数在完成后会被顶掉。

fork 改动（`src/acp/translate/pi-tools.ts`、`src/acp/session.ts`）：

- 新增 `toToolCallTitle(toolName, args)`：
  - `read` / `write` / `edit` → `<工具名> <path>`（如 `write notes/todo.md`，兼容 `file_path`）；
  - `grep` → `grep <pattern>`，带 `path` 时 `grep "<pattern>" in <path>`（pattern 含空白时加引号）；
  - `find` → `find <pattern>` / `find <pattern> in <path>`；
  - `ls` → `ls <path>`，缺省 `ls .`；
  - 其他工具（MCP、扩展自定义）返回 `undefined`，沿用工具名。
- 参数未流完时（`read`/`write`/`edit`/`grep`/`find`）返回 `undefined`，首次 `tool_call` 仍用工具名（`ls` 例外，缺省即 `ls .`）；`toolcall_delta` / `tool_execution_start` 的既有工具调用更新会补发 title，把卡片标题升级成带目标的版本（之前只在首次 `tool_call` 设 title，之后不再更新）。
- `loadSession` 回放同样带目标：pi 把参数存在 assistant 的 `toolCall` 块上，`toolResult` 里没有；回放前按 `toolCallId` 建参数索引，历史卡片用 `bashCommand(args)` / `toToolCallTitle(toolName, args)`，并把 `rawInput` 设为原始参数（之前是 `null`，非 bash 标题只有工具名）。
- 测试：`test/unit/tool-call-titles.test.ts`（纯函数映射 + 流式参数补齐 title 的会话级验证）、`test/component/session-load-toolresult.test.ts`（历史回放 title/rawInput）。

真实 pi 实测：实时 `read` 标题为 `read /Users/.../AGENTS.md`，`session/load` 回放的历史 `read` 也是同一标题且带 `rawInput`；bash 实时和回放都直接显示命令。

### 子代理任务与结果透传

GUI 的 Agents 行只在单行里显示 `[N] 任务名`（N 是派出它的父代理回合）、状态、耗时、完成后的 token 总数、模型和推理强度，详情弹窗需要发送给子代理的任务和它返回的结果。上游 `subagent-plan.ts` 只把 `result`/`error`/`durationMs` 放进 `_meta.piAcp.subagent`，没有任务、稳定 id、子代理实际用的模型和 token 计数器；`task`/`result`/`error` 的预览上限都是 8000 字符（本 fork 已去掉这三个上限）。

fork 改动（`src/acp/subagent-plan.ts`）：

- `BridgeSubagent` 新增可选 `task`、`provider`、`model`、`thinking` 与数值 `tokens`/`inputTokens`/`outputTokens`/`cacheReadTokens`/`cacheWriteTokens` 与 `parentTurn`；`parseSubagentEntry` / `parseSubagentRecord` 读取这些字段（数值走 `count()`：非负有限值截断，否则当未知），`mergeSubagent` 用 `PRESERVED_FIELDS` 在后续记录省略它们时保留前值。pi-subagents 自己的记录没有模型和计数器，合并后仍保留生命周期记录带来的值（若有）。
- `toPlanEntry` 的 `_meta.piAcp.subagent` 现在总是带 `id` 和可用的 `description`，并带 `task`、`result`/`error`（三者都**不截断**，详情弹窗显示的就是子代理收到的任务和返回的全部内容，与父模型看到的文本一致）、`durationMs`、`provider`/`model`/`thinking`、token 计数器与 `parentTurn`。`id` 让 GUI 在 plan 更新时稳定跟踪同一行；`description` 给没有 `task` 的旧 producer（如 pi-subagents 自己的 `subagents:record`）做回退；模型字段和计数器只在 producer 真的记录时才出现。
- 不改变 ACP 协议字段：仍是私有 `_meta`，不认识它的客户端只看到原来的 plan content。
- 测试：`test/unit/subagent-plan.test.ts` 覆盖 task/模型/计数器字段解析（含负数、NaN、非整数的归一）、合并保留，以及 id/description/task/result/error/模型/计数器透传与 task/result 原样透传（无预览截断）。

GUI 侧 `internal/session/events.go` 解析这些字段，`internal/ui/app.go` 的 Agents 行保持单行：行首是 `[N]` 父代理回合（`planAgentRowTitle`），其后是状态，状态之后依次是实时耗时（运行中按 `c.After` 自绘递增，结束后换 producer 报的 `durationMs`）、`M tok`、`provider/model·thinking`；token 尾段的 tooltip 给出 `in / cache read / cache write / out` 明细。回合、模型和计数器缺失（pi-subagents、旧 producer）时只是不显示对应的段（回合缺失时行首只有任务名，不画 `[0]`）。`internal/ui/subagentdetail.go` 的弹窗按 id 查当前 entry，展示 task 与 result/error，并随 plan 更新刷新。

### 会话恢复时的子代理与计划回放

pi 的 `session/load` 只重放消息，不会把历史里的 custom entry 作为 `entry_appended` 再发一遍；GUI 在重连时又会先清空 `Chat.Plan`，于是重载/休眠唤醒后 Agents 面板和计划都会消失。

fork 改动：

- `src/pi-rpc/process.ts`：新增 `get_entries` 命令类型和 `getEntries()`，返回 pi 的 `{entries, leafId}`。
- `src/acp/session.ts`：新增 `hydrateFromHistory()`，按 `leafId` 沿 `parentId` 取当前分支（与 pi 的 `getBranch()` 一致），把分支上的 `acp:subagents` / `subagents:record` / `acp:plan` 依次喂给 `handleSubagentEntry`，最后只发一条 `plan`。`handleSubagentEntry` 增加 `{history, quiet}` 选项：`history` 忽略 `{clear:true}` / `{op:'clear'}`（producer 在 `session_shutdown` 追加的运行时重置，重放会把要恢复的内容清空），`quiet` 跳过逐条 emit。回放后把仍是 `created/started/running/...` 的子代理标成 `aborted`：新进程里不可能还有旧进程的子代理在跑，避免僵尸运行行和错误的实时计时。
- `src/acp/agent.ts`：`restoreSession` 创建 pi 子进程后 `await session.hydrateFromHistory()`，失败只忽略、不影响会话恢复。`session/load` 和 prompt 的惰性恢复都走这里。
- `get_entries` 返回全部 entry 和当前 `leafId`（含消息），分支过滤在适配器内完成，是加载期的一次性开销；旧版 pi 没有该 RPC 时静默跳过。
- 测试：`test/component/session-load-subagents.test.ts`（分支过滤、clear 跳过、中断状态、旧 pi 无 `get_entries`）。

### 上下文用量

`src/acp/session.ts`（`PiAcpSession`）：

- 新增 `toAcpUsage()`：把 pi 的 `input` / `output` / `cacheRead` / `cacheWrite` / `reasoning` / `totalTokens` 映射成 ACP `Usage`。
- 新增 `emitContextUsage()`：调 pi RPC `get_session_stats`，把 `contextUsage.tokens/contextWindow` 发成 `usage_update`；`stats.cost > 0` 时附带 `{ amount, currency: 'USD' }`；`stats.tokens` 可用时在 `_meta.piAcp.sessionTokens` 里附带权威的会话总量 `{totalTokens,inputTokens,outputTokens,cachedReadTokens?,cachedWriteTokens?}`。`tokens` 为 `null`、字段缺失或查询失败时静默跳过。相同报告只发一次（去重键包含 token 总量）；查询串行化，突发调用合并成一次尾随查询，避免旧响应覆盖新值。客户端用这个私有字段覆盖本地累计；没有它的 agent 继续按 prompt 累加。
- `handlePiEvent` 的 `message_update` 读取顶层 `ev.usage`，只保存当前 assistant response 的最新非空 usage 作为兜底，不在这里发上下文用量。
- `turn_end` 时把该 assistant response 的 `message.usage` 累加进当前 prompt 的 `promptUsage`，并立即触发一次权威 `emitContextUsage()`。pi 的 `turn_end` 是「一个 assistant 响应 + 它的工具结果」的边界，所以工具循环里每一步都会进入 prompt 合计，也会刷新环，而不是等整个 prompt 结束。
- `auto_compaction_end` 也立即刷新；手动 `/compact` 仍由 `agent.ts` 在命令结束后调用。
- `startTurn()` 清空当前 usage；turn 结算时把 usage 快照推进 `settledTurnUsage` 队列。
- 新增 `consumeTurnUsage()`，按 prompt 结算顺序取出一份 usage。用队列而不是单个字段，避免排队 prompt 在下一轮 `startTurn()` 清空后丢上一轮结果。
- 测试：`test/component/session-context-usage.test.ts`（`turn_end` / 压缩刷新、重复报告去重、查询串行化）。

`src/acp/agent.ts`（`prompt()` 普通路径）：

```ts
const result = await session.prompt(message, images)
const usage = session.consumeTurnUsage()
await session.emitContextUsage()

const stopReason: StopReason = /* error -> cancelled/end_turn */
return { stopReason, ...(usage ? { usage } : {}) }
```

每个 `turn_end` 和 prompt 结束都会发权威上下文用量（重复报告去重）；`message_update` 期间不查 stats，也不发近似上下文值，避免把 RPC 和频繁写入拖进 token 流。`/compact` 结束后也调用一次 `emitContextUsage()`，压缩后立即刷新环。

### prompt usage

- `message_update.usage` 是 pi 当前 assistant response 的累计 usage；持续覆盖当前 response 的 `turnUsage`，provider 在完成前可能一直报 0，因此只在非空时覆盖。
- 每个 `turn_end` 把 `message.usage` 累加进 `promptUsage`；工具循环的多个 assistant response 都会进入合计。结算时 `takePromptUsage()` 优先返回 `promptUsage`，没有 `turn_end` usage 时才退回最后一个 `turnUsage`（测试和旧事件路径）。这样 `PromptResponse.usage` 覆盖整个 ACP prompt，作为客户端不支持 `sessionTokens` 时的累计兜底。
- GUI 优先使用 `usage_update._meta.piAcp.sessionTokens`（agent 权威的 session 总量），只在没有该字段时才把 `PromptResponse.usage` 加进本地 `tokens`；两者不会重复相加。
- ACP 映射：`input -> inputTokens`、`output -> outputTokens`、`reasoning -> thoughtTokens`、`cacheRead -> cachedReadTokens`、`cacheWrite -> cachedWriteTokens`、`totalTokens` 原样保留（缺失时按各项相加）；多个 response 的对应字段相加，可选的 thought/cache 字段为 0 时省略。
- 结算（`agent_settled`、prompt RPC 失败、进程退出）都会清空 `promptUsage`/`turnUsage`；`startTurn()` 与 `adoptSessionId()` 也会重置，避免排队 prompt 或会话切换串用。
- turn 结果没有有效 usage 时，`PromptResponse` 不带 `usage`，本轮不会加入会话累计；已有累计和 caption 保持不变。
- 测试：`test/component/session-events.test.ts` 新增「一个 prompt 内多个 assistant response 相加」用例；原有单 response / 排队 prompt 用例继续通过。

### 推理强度

- `src/pi-rpc/process.ts`：新增 `get_available_thinking_levels` 命令和 `getAvailableThinkingLevels()`；`ThinkingLevel` / `setThinkingLevel()` 补上 pi 1.5 的 `max`。
- `src/acp/agent.ts`：`getThinkingState()` 从 pi RPC 读取当前模型支持的真实 level 列表，不再写死 `off..xhigh`；当前值仍来自 `get_state.thinkingLevel`。
- 回退顺序：`get_available_thinking_levels` → `state.model.thinkingLevelMap` 中值为字符串的档位（`reasoning: false` 时直接只有 `off`）→ 旧版固定列表。当前值若不在列表中会补进去，避免 UI 显示空值。
- 切模型后 `emitConfigOptionsUpdate()` 会重新调用同一套逻辑，所以 thinking 选项和当前值跟着新模型变。
- 真实 pi 实测：默认 `deepseek-v4.1-flash` 返回 `low/high/max`、当前 `max`；切到 `opencode-go/hy4` 返回 `off/high`、当前 `high`；切到 `openai/gpt-5` 返回 `minimal/low/medium/high`、当前 `high`。

### 历史回放里的 thinking

上游 `loadSession` 回放 assistant 消息时只发文本块（`normalizePiAssistantText` 的注释就是 “only replay text blocks for MVP”），而 pi 把推理持久化成 `{ type: 'thinking', thinking: '…' }` 块，于是恢复历史后推理全部消失（实时流式路径本来就有 `thinking_delta → agent_thought_chunk`，不受影响）。

fork 改动：

- `src/acp/translate/pi-messages.ts`：新增 `normalizePiAssistantBlocks()`，把 assistant content 按顺序拆成 `{ kind: 'text' | 'thought', text }`；`normalizePiAssistantText()` 改为复用它的 text 部分。空块、`toolCall` 块、非数组 content 直接跳过。
- `src/acp/agent.ts`（`loadSession`）：按块顺序逐条发 `agent_thought_chunk` / `agent_message_chunk`，保持“先推理后回答”的消息顺序。
- 测试：`test/unit/pi-messages.test.ts`、`test/component/session-load-thinking.test.ts`。

GUI 侧不用改：`internal/session/events.go` 已解析 `agent_thought_chunk`，`ui.replayMessage` 把同角色连续 chunk 并进同一条消息，thought 仍显示在「Thinking」折叠块里。真实会话 `session/load` 实测：5 个 thinking 块（390 字符）全部回放，文本字节与改动前一致（无重复）。

### 历史回放里的图片

上游 `loadSession` 的 user 消息只取文本（`normalizePiMessageText`），而 pi 把用户粘贴的截图持久化成 `{ type: 'image', data, mimeType }` 块。恢复会话后这些图片全部消失。

fork 改动：

- `src/acp/translate/pi-messages.ts`：新增 `normalizePiUserBlocks()`，把 user content 按原顺序拆成 text / image 块；`normalizePiMessageText()` 复用它的 text 部分。
- `src/acp/agent.ts`（`loadSession`）：逐块发 `user_message_chunk`，图片块带 `mimeType` + base64 `data`，不再只发拼接后的文本。
- 测试：`test/unit/pi-messages.test.ts`、`test/component/session-load-images.test.ts`。

GUI 侧 `internal/session/events.go` 保留消息块的完整 `Content`，`internal/ui/attachments.go` 在 replay 时按 ACP image 块异步解码成缩略图，因此图片与文本顺序一致，且和 Command Code 的回放行为一致。

### 原始 transcript 与模型上下文

pi RPC `get_messages` 返回的是当前模型上下文投影，不是完整 transcript。pi 1.9 的自动恢复会追加
`context_edit {targetId, replacement: null}` 把失败尝试移出未来模型上下文；压缩也会让早期用户消息不再
出现在该投影中。原始消息、部分思考与错误仍保存在 JSONL，pi 的语义明确是「不改变 UI、导出和记账」。
过去直接重放 `get_messages` 会漏掉这些内容，甚至改变用户轮次和运行时间的匹配。

- 新增 `src/acp/replay-history.ts`：`loadReplayHistory()` 优先读已有 RPC `get_entries`，按 `leafId` 沿
  `parentId` 取当前分支的原始 `message` entry（user / assistant / toolResult 走既有渲染），不混入废弃分支，
  不应用 `context_edit` 的省略/替换，也不把压缩摘要冒充原始回答；计划恢复共用 `activeBranchEntries()`。
- 回放只影响展示，不修改 pi 会话文件、未来模型上下文或用量账本。仍用既有 ACP chunk/tool/notice 类型，
  不引入新的协议能力。
- 旧 pi 缺少 `get_entries`、查询失败或 leaf 未知时退回 `get_messages`；这个兼容路径仍可能缺少失败尝试和
  压缩前历史。没有可信 leaf 不把所有分支串成一段；空 session 的空 entries + null leaf 保持空。
- 测试：`test/unit/replay-history.test.ts`、`test/component/session-load-raw-history.test.ts`，覆盖原始失败
  思考/错误、上下文省略与替换、压缩前消息、分支过滤、旧 RPC 回退、稳定 key、时间及工具结果。
- 本地问题会话 `01a26020-afbb-70a0-841e-d94498a7b27b` 的第二轮只读核对：模型投影为 13 段思考、46 次
  调用；完整原始分支为 14 段思考（额外 1 段来自 socket 失败请求的部分输出）、46 次调用和 46 份结果，
  另有 socket / HTTP 502 错误与最终 aborted。正常响应的 13/46 不等于完整历史；错误不能静默消失。

### 历史回放的消息边界、时间与失败轮次

`_meta.piAcp.replay` 是 pi-acp fork 的私有扩展，不是 ACP 标准。稳定 v1 的 `ContentChunk` 已有标准 `messageId`；当前客户端仍优先使用 `_meta` 做 replay 键，`messageId` 的消费缺口见 [acp-conformance.md](acp-conformance.md)。

pi 把请求失败持久化成 assistant 消息：`content: []`、`stopReason: "error"`、`errorMessage: "..."`。上游 `loadSession` 只为 text/thinking 块发 chunk，因此失败轮次在回放里完全消失。GUI 过去按角色合并连续 chunk；两个相邻 user 消息（中间只有失败轮次）会被并成一条，用户轮次序号随之减少，`sessions.json` 里按序号匹配的 `sentAt` / `durationMs` 全部错位。真实会话里连续三次 `hello` 请求失败，重载后曾显示成一条消息且三组时间互相错位。

fork 改动（`src/acp/agent.ts` 的 `loadSession`）：

- 每条回放的 user / assistant chunk 带 `_meta.piAcp.replay = { key: "entry-<id>", timestamp: <pi message.timestamp, ms> }`；旧 `get_messages` 回退路径保留 `replay-<index>`。优先使用 pi 消息的数值时间，缺失时用原始 entry 的 ISO 时间。`key` 保留持久化消息边界，客户端据此换行，不再依赖角色变化。
- 空内容的 user 消息也发一个空 text chunk，保留轮次计数。
- `stopReason` 为 `error` / `aborted` 时，保留已有的部分思考/正文，再发一条 `agent_message_chunk`：正文为 `Turn failed: <errorMessage>` 或 `Turn aborted.`，带 `_meta.piAcp.notice = { kind: "turn_error", level: "error" | "warning" }`。失败原因不因已输出内容或后续 `context_edit` 而隐藏。
- 测试：`test/component/session-load-failed-turn.test.ts`、`session-load-raw-history.test.ts`。

### 实时失败轮次

只补回放不够：实时回合里 `agent_settled` 一律结算成 `end_turn`，失败请求没有任何 chunk，GUI 只显示一行 `Took …`，用户看到的是「没响应就结束了」。真实例子是 opencode-go 订阅失效：pi 持久化 `content: []` + `stopReason: "error"` + `errorMessage: 403 …`，界面完全静默。

fork 改动（`src/acp/translate/pi-messages.ts`、`src/acp/session.ts`）：

- 新增 `failedTurnNotice(message)`：`stopReason` 为 `error` / `aborted` 时返回 `{ text, level }`，即便已有部分 text/thinking 也保留失败原因；回放和实时共用同一段文案与 level 映射。
- `handlePiEvent` 在每条 assistant `message_end` 时立即发 `turn_error` notice；一次被自动重试的失败尝试也会保留自己的提示，不再被后续成功的 `message_end` 清掉。实时与回放都按「每条持久化 assistant 尝试」逐条对应。
- `startTurn()` 只清本轮 usage/取消状态；`agent_settled` 不再补发失败提示，避免重复。
- 测试：`test/component/session-live-failed-turn.test.ts`（失败、重试保留失败尝试、多次失败按顺序各有提示、aborted、部分思考/正文不隐藏终态失败、不跨轮泄漏）。

GUI 侧无需新增解析：`internal/ui/session.go` 已按 `_meta.piAcp.notice` 处理 `turn_error`，和其它 notice 一样按状态通知折叠（见 [toolcards.md](toolcards.md)）。

GUI 侧：

- `internal/session/events.go` 解析 `_meta.piAcp.replay` 为 `Event.Replay{Key, Timestamp}`。
- `internal/ui/session.go` 在 replay 时按 `Key` 强制新行；用户消息直接用 pi 的 `timestamp` 填 `Message.SentAt`，比按本地序号匹配更可靠。
- `sessions.json` 的 `durationMs` 仍按用户轮次恢复；因为边界不再丢失，`Took …` 行会回到正确位置。
- 测试：`internal/ui/replay_test.go`、`internal/session/events_test.go`。

### prompt 结算与排队

`prompt` 的 `success: true` 只表示 pi 接受/排队/消费了 prompt。扩展命令或 input hook 消费掉时 pi 返回 `data.disposition === "handled"`，既不启动 run，也**不发 `agent_settled`**：旧实现只等 `agent_settled`，`session/prompt` 永不返回（发送 `/ping` 这类扩展命令时 100% 复现）。

fork 改动（`src/pi-rpc/process.ts`、`src/acp/session.ts`）：

- `PiRpcProcess.prompt()` 返回 `disposition`（`started` / `queued` / `handled`，缺失或未知按 `undefined`）；`success: false` 仍然 throw。
- `PiAcpSession.startTurn()` 对 `handled`：先 `flushEmits()`，再用捕获的 pending 对象做身份校验（`this.pendingTurn === pending`）后立即以 `end_turn`（取消中为 `cancelled`）结算、清空 pending，然后与 `agent_settled` 同一套逻辑启动下一个排队 prompt（没有则发 `queueDepth: 0, running: false`）。`queued` 不会出现（适配器自己串行且不传 `streamingBehavior`），保持等事件。
- prompt RPC 失败时在收尾里 drain 队列：auth 错误对每个排队 turn `reject(authErr)`，其它错误按当前 turn 的同一 reason `settleTurn(t, 'error', undefined)`，并补发 `queueDepth: 0, running: false`；否则排队 prompt 的 promise 永不结算、`isBusy()` 永久为 true。同一路径也用身份校验，迟到的 rejection 不会误伤下一个 turn。
- `QueuedTurn.started`：cancel 掉还没开始的排队 prompt 不查也不占用 user entry id（此前会拿到运行中 turn 的 id，运行中的 turn 反而返回空），也不推进/清空游标。
- `QueuedTurn.handled`：`handled` 回合 `started === true` 但没有 user 消息，所以 `prompt()` 续体只在 `started && !handled` 时才查 entry，否则直接入队 `undefined` 且不动游标；否则 `startTurn()` 的 handled 分支先把下一个排队 turn B 启动，A 的续体随后会把 B 的 user entry 认成自己的，B 反而拿不到。
- usage 随 turn 走：`settleTurn()` 只写 `turn.usage`，由 `prompt()` 续体在返回前把 `usage` 和 `entry` 一起入队（同一段续体、紧跟 `return stopReason`）。续体的入队顺序就是 `session/prompt` 响应的顺序，因此崩溃/失败 drain 同时结算运行中 turn 和未开始的排队 turn 时，排队 turn 不会拿走运行中 turn 的 usage。
- 已知边界（未修）：pi 的 `agent_settled` 不带 turn id。扩展命令自己启动 run 时可能交叉结算下一个 turn（原有事件模型限制，本次不动）。
- 回退标题用用户原始输入（`announceFallbackTitle(message, …)`），pi 仍收到展开后的模板正文。
- 测试：`test/component/session-prompt-disposition.test.ts`、`test/component/session-turn-entry.test.ts`、`test/unit/session-title-update.test.ts`。

### pi 会话控制（私有 ACP 方法）

把 pi RPC 的 `new_session` / `fork` / `clone` 暴露成 ACP 扩展方法（SDK 的 `Agent.extMethod`，协议外的私有命名空间 `piAcp/*`）：

| 方法 | 参数 | 返回 |
| --- | --- | --- |
| `piAcp/session/new` | `{sessionId, parentSession?}` | `{kind, cancelled, sessionId, previousSessionId?, sessionFile?, message?}` |
| `piAcp/session/fork-messages` | `{sessionId}` | `{messages: [{entryId, text}]}`，`fork` 需要的 entry id |
| `piAcp/session/fork` | `{sessionId, entryId}` | 同上，`message` 是被 fork 的用户消息文本 |
| `piAcp/session/clone` | `{sessionId}` | 同上，无 `message` |

语义与边界：

- **不是 ACP `session/new`**：不新建 ACP 会话、不 spawn 新进程，只让同一个 pi 子进程换到另一个 pi 会话，所以 ACP `sessionId` 会变成返回的新 id，客户端必须 rekey。
- 校验：`sessionId` 必须已注册（否则 `-32602`）；有运行中或排队的回合时拒绝（`-32600`，`data.reason = "busy"`）；`fork` 缺 `entryId` 为 `-32602`；pi 命令级拒绝（如空会话 fork/clone 的 “has not been saved yet”）映射为 `-32600`，传输/超时失败为 `-32603`。
- 成功后清空会话作用域缓存（子代理 fleet、plan、工具与文件快照、usage），在**旧 id** 上发 `session_info_update`，`_meta.piAcp.rekey = {kind, sessionId, previousSessionId, sessionFile?}`；再在新 id 上发空 `plan` 清掉旧分支的计划。旧会话文件不动，`session/list` 仍能看到。
- 取消：pi 扩展的 `session_before_switch` / `session_before_fork` 取消切换时返回 `{cancelled: true, sessionId: <原 id>}`，不 rekey、不发公告。
- 能力公告：`initialize.agentCapabilities._meta.piAcp.sessionControl` 列出四个方法名；不认识的客户端忽略 `_meta`，其它未知方法仍回 `-32601`。
- 实现点：`PiRpcProcess.newSession/fork/clone/getForkMessages`、`SessionManager.rekey`、`PiAcpSession.adoptSessionId` / `beginSessionSwitch`（切换期间拒绝 prompt，避免更新落在旧 id）；测试在 `test/component/session-control.test.ts`。
- GUI 已接入 turn 级 fork（见 [features.md](features.md#回合分叉)）：只做 fork/clone，不调 `piAcp/session/new`。
- **每个 prompt 的 user entry id**：pi 的 `prompt` 响应不带 entry id，pi 也没有 user message 事件，所以适配器自己查：`PiAcpSession` 记一个 `lastEntryId` 游标（`hydrateFromHistory` 用最后一条 entry 播种），每次 turn 结算后调一次 `get_entries(since: cursor)`，取新增条目里第一条 `message.role === "user"` 的 id，游标停在 `found ?? newest`（找到 user 消息就停在它，否则停在新条目的最后一条）。结果按 `session/prompt` 响应顺序进入 `settledUserEntries` 队列（与 usage 队列同一段续体入队），由 `agent.ts` 的 `prompt()` 以 `_meta.piAcp.entryId` 返回；`session/load` 回放的 `user_message_chunk` 也带同一个字段（值来自 replay key 的 `entry-<id>`）。扩展命令/input hook 吞掉的 handled 回合和 cancel 掉、从未开始的排队回合都不写 user 消息，因此返回空且不移动游标；handled 回合抢下一轮 entry 的竞态已由 `QueuedTurn.handled` 标记消除。开销是每轮一次只含新增条目的 RPC，会话再长也不重读整个文件；`get_entries` 失败或 `seedEntryCursor` 失败会把游标标记为丢失（`cursorLost`），下一次结算先做一次全量 `get_entries` 补种并返回空（本轮 fork 不可用，但不会把会话首条 user 消息错当本轮），再下一轮恢复正常；`hydrateFromHistory` / `piAcp/session/{fork,clone}` 后的播种和 `piAcp/session/new` 切到新文件都会清掉该标记。测试在 `test/component/session-turn-entry.test.ts`、`test/component/session-prompt-disposition.test.ts`。
- **fork 点的语义**：`fork(entryId)` 是 `position: "before"`（pi RPC 固定），只接受 user message，新会话只保留该消息之前的分支；`clone` 是 `position: "at"` + 当前 leaf。所以“turn N 之后 fork” = 用 turn N+1 的 user entry id 调 fork（保留 1..N），“最后一个 turn 之后 fork” = clone。turn 内部的任意 entry 需要 pi 给 RPC `fork` 加可选 `position`（SDK 已支持，RPC 没有），当前不做。
- **会话文件落在哪个目录（pi CLI 1.8.0 起的语义）**：`SessionManager.open(path)` 不传 `sessionDir` 时，`/new`、`/fork`、`/clone` 写进「该会话 cwd 的默认目录」，不再写进「打开文件所在目录」；`usesDefaultSessionDir()` 的语义也改成「是否传了自定义目录」。对当前项目无影响，原因有三：
  - pi-acp 只执行 `pi --mode rpc --no-themes`（可选 `--session <abs path>`，MCP 配置或额外工作区目录时再追加 `--mcp-config` / `--append-system-prompt`），从不传 `--session-dir`，`usesDefaultSessionDir()` 在 bundle 里 0 引用；
  - `session/load` 传的 cwd 就是 workspace，而会话文件本身来自 `settings.sessionDir ?? $PI_CODING_AGENT_DIR/sessions` 下按 cwd 编码的子目录，新旧语义指向同一个目录；
  - GUI 已调用 `piAcp/session/fork` / `clone`（回合分叉），但不调用 `piAcp/session/new` / `fork-messages`。
  fork/clone 时这条差异反而是想要的：workspace 改名/移动后用新 cwd 恢复旧会话时，新会话写进当前 workspace 的目录，正是 `session/list` 会扫到的位置，不会出现「fork 出来的会话列表里看不见」。已知缺口与此无关：pi-acp 的 `getPiSessionsDir()` 只读 `settings.json`，不认 `PI_CODING_AGENT_SESSION_DIR`。

### ACP 状态文本

pi-acp 会自己生成一些状态文本，它们不是模型回答：

- startup prelude（pi 版本、Extensions、Skills、Prompts 等）仍通过 `agent_message_chunk` 发给不认识 `_meta` 的客户端，但带上 `_meta.piAcp.startupInfo: true`。
- 重试、自动压缩、排队、未支持的扩展 UI 请求和实时失败轮次统一走 `emitNotice()`，带 `_meta.piAcp.notice: { kind, level }`。`auto_retry` / `auto_compaction` / `queue` 的开始和结束使用同一 kind，但每个事件各自追加一行，不再原地覆盖上一行。
- 扩展 `ctx.ui.notify` 继续带 `_meta.piAcp.notify.level`；GUI 也把它当系统提示。
- 扩展 `ctx.ui.setStatus`（`extension_ui_request` method=setStatus）不进对话流：fork 在 `handleExtensionUiRequest` 里只对 `acp-gui-` 前缀的 `statusKey` 发一条只带私有 metadata 的 `session_info_update`（第三方 key 如用户自己扩展的 `tps` 被丢弃，避免消息洪泛），`_meta.piAcp.status = {key, text: string|null}`（清空时 `text: null`），fire-and-forget 不回 `extension_ui_response`。GUI 只消费 `acp-gui-tps` 的结构化 JSON；其他 key 和用户自己 `tokens-per-second.ts` 的 `tps` 被忽略（见 [pi-tps.md](pi-tps.md)）。测试在 `test/component/session-events.test.ts`。

GUI 侧丢弃 `startupInfo`（状态栏已有 pi 版本），把 notice 画成居中的系统行；notice 会关闭当前 assistant 行，后续文本另起一行，避免状态文字混进回答。这样 pi 的“Retrying…”和真正的回复不会粘在一起。所有 `RoleSystem` notice（重试、自动压缩、排队、未支持 UI 请求、`turn_error`、`force_stop`、扩展 `notify`、fork 提示）都按状态通知和思考、工具调用一起折进该回合的计数条（`RoleDetails`，计入 `1 status notice` / `%d status notices`），默认不占对话流；展开后按到达顺序显示原文和原 level 颜色（error 红 / warning 黄 / info 灰）。本地 `RoleError` 告警仍然始终可见。

## 2. 本仓库 vendor 接入

`scripts/vendor-pi-acp.sh` 支持两个变量：

```bash
PI_ACP_PACKAGE="${PI_ACP_PACKAGE:-@geohar/pi-acp}"
PI_ACP_SOURCE="${PI_ACP_SOURCE:-$PI_ACP_PACKAGE@$VERSION}"
```

替换了所有硬编码处：`npm install`、包版本/名称校验、esbuild 入口、LICENSE 路径、bundle 旁的 `package.json`、`THIRD_PARTY_NOTICES.md`。另外：

- 输出先在同级 staging 目录生成，冒烟通过后才替换 `resources/agents/pi-acp/`；失败保留旧 bundle。
- 本地 tarball 不会把 mktemp 路径写进 NOTICE；可用 `PI_ACP_SOURCE_LABEL` 固定来源文本。

日常使用本地 fork 直接跑固定脚本：

```bash
scripts/vendor-pi-acp-local.sh                 # npm ci -> build -> pack -> vendor
PI_ACP_SKIP_INSTALL=1 scripts/vendor-pi-acp-local.sh  # 复用 node_modules
```

脚本默认读 `./pi-acp-main`，也可传目录或设 `PI_ACP_SRC`。手动等价流程：

```bash
(cd pi-acp-main && npm ci && npm run build && npm pack --pack-destination /tmp)
PI_ACP_SOURCE=/tmp/geohar-pi-acp-0.4.0.tgz \
  PI_ACP_SOURCE_LABEL='local fork (pi-acp-main)' \
  scripts/vendor-pi-acp.sh 0.4.0
```

发布到自己的 npm scope 后用 `PI_ACP_SOURCE=@yourscope/pi-acp@版本`。不要手改 `resources/agents/pi-acp/pi-acp.bundle.mjs`；bundle、`VERSION`、`package.json`、`SHA256SUMS` 都由脚本重新生成。

## 3. 验证

```bash
cd pi-acp-main
npm run typecheck
npm run lint
npm test
cd ..
node scripts/pi-acp-smoke.mjs
ACP_REAL_PI=1 go test ./internal/session -run TestRealPi -v -count=1
go test ./... -race
```

`TestRealPi` 会断言三件事：收到可用的 `usage_update`（`used > 0`、`size > 0`）、`_meta.piAcp.sessionTokens.totalTokens > 0`，且 `PromptResponse.usage.totalTokens > 0`。`ACP_REAL_PI=1 go test ./internal/session -run TestRealPiFork -v` 额外验证 fork：两次 prompt 都返回 entry id，用第二个 prompt 的 id fork 后 ACP session id rekey 到新 id、新会话文件里只有 1 条 user 消息、同一进程继续回答问题并照常上报 usage。pi 1.9.1 实测通过（fork 后 3 秒内响应，usage `1770/1000000`）。本机 pi 1.7.0 实测用量：

```text
session tokens=&{TotalTokens:1609 InputTokens:1350 OutputTokens:3 ThoughtTokens:0 CachedReadTokens:256 CachedWriteTokens:0}
context=1609/1000000 turn={TotalTokens:1609 InputTokens:1350 OutputTokens:3 ThoughtTokens:0 CachedReadTokens:256 CachedWriteTokens:0}
```

真实会话中确认 composer 的上下文环显示 `x% · <会话合计>`，hover 后 panel 依次列出输入 / 缓存写入 / 缓存读取 / 输出 / 会话合计 / 上下文 / 额度，跑一轮带工具循环的 prompt，确认 composer 的会话累计接近 pi `/session` 的 `Total`，并检查 `logs/pi.log` 里没有协议错误。

## 4. 注意事项

- `$VERSION` 用于校验解析后的包版本；fork 版本号变化时同步修改参数或放宽脚本断言。
- 保持 `@agentclientprotocol/sdk@0.26.0`、`zod@3.25.76` 不变；升级 SDK 属于独立变更。
- `pi-acp-main` 缺少的 `LICENSE` 已从上游 0.4.0 补回；`.github` / `assets` 等发布用文件不需要。
- bundle 旁的 `package.json` 决定 `agentInfo.name/version`；包名改了会显示在新状态行/日志里，但 Agent 下拉仍是内置的 pi。
- 当前 `SessionManager.closeAllExcept` 让一个 ACP 进程只保留最新会话；如果未来要支持并发多会话，这是 fork 侧需要改的点（见 [multi-session.md](multi-session.md)）。`piAcp/session/*` 只提供会话内切换（同一 pi 进程换会话文件），不影响这个限制。
- 长期维护要 rebase 上游；若 usage / 推理强度映射是通用需求，优先给上游提 PR，届时可以直接回到 `scripts/vendor-pi-acp.sh` 的上游流程。
- 接入后同步更新 `docs/design/pi.md` 的版本表、sha256、来源和用量说明。
