# 会话能力与 UI

本文记录除基础聊天之外的 ACP 能力：多会话、发现探测、配置/模式、已保存会话、图片、命令面板、计划与用量、Git / Files 面板。

## 发现与状态

`internal/agent.BuiltinLaunchResults` 返回内置表每一行的结果（ID、名称、安装提示、launch spec 或错误）。UI 对每个成功解析的 spec 并行执行 `session.Probe`：

1. 在临时工作区 spawn agent。
2. 只发 `initialize`，5 秒超时。
3. 成功 → `ready`；超时 → `error`；stdout 非 JSON / 握手失败 / 进程立即退出 → `installed-not-acp`；路径/Node 缺失 → `not-installed`。
4. probe 进程总是关闭并清理进程组。

只有 `ready` 的 spec 进入 Agent 列表；侧栏底部显示所有内置 agent 及失败详情。`session/new` 要求登录时，该 agent 状态改为 `needs-auth`，只展示 `authMethods` + `loginHint`。

## 多会话

每个会话是一个独立的 `Chat`：拥有自己的 ACP session、工作区、消息、配置、草稿和权限请求。会话之间并行运行，切换只改变显示，不会暂停后台流式回复。

进程模型按 agent 能力分两种（见 [multi-session.md](multi-session.md)）：

- **每会话一个进程**：pi-acp、command-code、codex-acp、agy。进程级隔离让 cwd、取消、权限和崩溃互不影响，代价是每个会话各有一套 agent 运行时资源。
- **每个 agent 一个共享进程**：OpenCode。`opencode acp` 实测支持并发会话、跨 cwd、按会话 `set_config_option`/`cancel`/`close`，所以 `internal/ui/shared.go` 懒启动一个 `session.Shared`，每个 `Chat` 通过 `Attach` 拿到自己的 `*session.Session` 视图（同一 PID、独立回调/缓冲/prompting 状态）。`session/update` 按 envelope 的 `sessionId` 路由，`session/request_permission` 同样按 `sessionId` 落到所属会话；Attach 返回前到达的 update 按 id 暂存后补发，history replay 不会丢。
  - `Close`（Force stop / 休眠 / 断开）只 detach 该会话（`session/close`），共享进程继续服务其它会话；进程在共享进程崩溃、应用退出时关闭；Refresh agents 只关闭没有会话在用的共享进程，避免把已打开的对话踢下线。
  - 共享进程的 cwd 是第一个会话的工作区，其它会话的 `session/new`/`session/load` 各自带自己的 cwd（OpenCode 允许同进程多 cwd）。
  - 权衡：OpenCode 会话共享一个进程，崩溃会同时断开该 agent 的所有会话；`opencode serve --service` 后台守护进程仍为 OpenCode 自己管理。

- `App` 只保存全局状态（内置 agent、发现结果、工作区列表、会话列表、当前会话）和 `[]*Chat`。
- session 回调在创建时捕获所属 `*Chat`，按 session 指针路由，不读取“当前会话”，所以后台会话的 `session/update`、退出和权限都能落到正确位置。
- 左侧工作区栏按 `Chat.Workspace` 分组：打开会话与该目录的已保存会话合并成一张列表，按最后对话时间倒序（`Chat.createdAt` 与存档 `updatedAt` 取较新者），新建会话因此排在最前；发送消息和回合结束都会刷新存档时间把会话提到顶部，时间相同时打开会话优先、同组内 ID 大者在前。每行行尾显示该行的最后活动时间（与排序时间相同；今天显示 `15:04`，其他日期显示本地化的 `1月2日` / `Jan 2`），打开会话和已保存会话一致。打开会话的状态用行背景表达（`internal/ui/chatstatus.go`）：流式中是自左向右移动的绿色斜线，其他会话结束/报错是绿色底，当前会话结束是蓝色选区底，等待权限是蓝/白（深色主题为蓝/背景色）交替闪烁。两者合并计算，默认只显示前 5 条，超过时显示 `Show N more` 展开全部，展开后可 `Show less` 收回；展开状态只存在内存里，下次启动恢复为默认折叠。
- 会话名前的内联图标是 agent 标记：pi 用 `pi.dev` 的方块 mark，Command Code 用其扩展里的 `#` 徽标，Codex 用终端 mark，OpenCode 用其 favicon 方框 mark，Antigravity 用其 favicon mark（`internal/ui/agenticons.go` 嵌入 `internal/ui/icons/*.svg`）。`mui.Icon` 以文字颜色绘制，所以跟随主题；未知 agent（如测试的 fake）不画图标。已保存会话按存档 `agentId` 画图标，标题栏也显示当前会话的 agent 图标，hover 提示 “pi agent” / “Command Code agent” / “Codex agent” / “OpenCode agent” / “Antigravity agent”。
- 工作区头部右侧 `⋯` 提供 `Remove workspace`：软删除只隐藏该分组，已打开会话、已保存会话和目录本身都不动，记录仍在 `workspaces` 里。移除后侧栏出现 “Show removed (N)”，展开后分组显示为 `[removed]`，同一菜单可 `Restore workspace`；重新通过 `＋` 添加或打开该目录下的存档也会恢复。
- 会话右侧 `⋯` 打开复制 ID/重命名/删除；`Force stop` 只在会话 live 时可用：弹确认框，关闭该会话（共享进程的 agent 只 detach 自己的 ACP session）并中断当前回合，但保留 transcript、session id、配置和输入，标签页进入休眠状态（行首 `◷`），下次发送用 `session/load` 恢复；它不会把标签页重置成新草稿。删除会关闭该会话的进程，并把对应存档记录标为 `show=false`。工作区上的 `＋` 在该目录下新建独立会话，并先丢弃该目录里未使用的空草稿（没有进程、会话、消息、输入、附件、重命名或连接错误），避免反复新建后堆积空标签。
- 打开会话和已保存会话（含软删除项）的 `⋯` 菜单都提供 `Copy ID` / `复制 ID`：复制单行 `agentId:sessionId`，不带字段名、括号、空格或 workspace，不截断 ID，成功后关闭菜单。取菜单所属会话的 agent 和 session，不使用当前选中的会话；历史项无需连接 agent。打开会话优先使用 `Info.SessionID`，尚在加载历史时可用 `pendingSessionID`；任一 ID 为空时禁用（新草稿尚无 ACP session ID）。
- 空闲休眠（`internal/ui/hibernate.go`）：会话空闲 15 分钟后，后台 sleeper 关闭它的 agent 进程；共享进程的 agent（OpenCode）不休眠——进程本来就常驻，关闭单个会话不释放运行时，只会让下次发送走一遍 `session/load` 重放，但保留 transcript、session id、配置/mode 和输入框；列表行继续用存档行的 `◷` 图标表示进程未运行。下一次发送会用 `session/load` 重放历史，再发 prompt；休眠期间改的 model/thinking/mode 在唤醒后补发。休眠会话的 fork 也走这条唤醒路径：重放完成后再由 `finishReplay` 切换会话（见「回合分叉」）。连接中、流式中、等权限、重放中或有进行中回合时不休眠。
- 启动时默认创建一个草稿会话；在草稿里输入第一条消息时自动连接，成功后立即发送。

### 子代理

ACP v1 draft（unstable）子代理通过 `initialize.clientCapabilities.subagents = {}` 协商；稳定 ACP v1 没有这个能力，当前应用默认在 `initialize` 中发送它。应用把 agent 管理的 child session 挂在父 `Chat` 下，而不是新建侧栏会话：`subagent_update` 建立 child id、名称、描述、cwd、运行状态和取消能力；`session_message` 的 recipient 视图显示会话间任务/回传；后续 child `sessionId`（或 OpenCode `_meta.opencode/child-session` 标记的父信封）的文本、思考、工具调用与历史重放都进入父聊天。

每个 child 维护独立的流式文本和工具 map，因此子代理工具不会截断主代理当前回复。OpenCode 2.4.3 优先走私有 `opencode/session/child_update` 通道（initialize 的 `clientCapabilities._meta` 启用）：child 的文本、思考、工具终态和 created/running/completed/interrupted/failed 生命周期都会到达；未启用时退回父信封上的 `_meta.opencode/child-session` 工具路由，两条路径都不会关闭父回复行。OpenCode child 是托盘专属：不建 `RoleSubagent` 卡片，会话流只显示父代理原生 `subagent` 工具调用（按普通工具卡渲染），child 的隐藏行只供 Agents 行详情取结果；行内展示 `[N]` 父回合、状态、耗时、模型/推理强度（来自 ACP `configOptions`，导出可用时以 `session export` 的 model 为准）和失败 Error；OpenCode 子代理进入终态或历史 hydrate 时后台执行 `opencode session export --standalone <childSessionId>` 读取自身用量（`info.tokens/model`），把 reasoning 并入 output 后显示 `M tok` 与明细 tooltip，并写入 `subagents[]`，失败只写 agent 日志。其它 agent 的子代理公告使用专用 `RoleSubagent` 状态卡：名称、任务摘要、最终回复摘要与 Starting/Running/Waiting/Completed/Cancelled/Failed/Disconnected/Unknown 用户文案直接可见，workspace 和 ACP child session id 折叠在详情中；未知状态不再冒充 disconnected。child 的行按 `SubagentID` 收进卡片，不进主对话流；展开卡片时，该 child 的任务、回复和工具调用按原顺序显示在卡片内一个最大 340 DIP、可独立滚动的窗口里（`TRANSCRIPT`），窗口默认停在末尾并跟随实时输出，滚轮先在窗口内滚动、到末尾后再传给外层对话，避免并行子代理把主线程冲散；child 的 assistant 正文不单独加 `Subagent · name` 行；该标记只保留在没有卡片的孤儿 child 工具卡 header 上（超长时横向滚动），卡片窗口内由卡片标题负责归属。权限弹窗继续按父 Chat 排队，并额外显示子代理名称。`spawn/send_input/followup_task/wait_agent/list_agents/resume_agent/close_agent` 等编排调用映射为用户可读事件，不为 `wait`/`closeAgent` 展开 `agentsStates`、thread id 等传输 JSON；无 payload 的工具事件显示为紧凑行。后台子代理的父 prompt 先返回时，private 通道的 child 保持运行，浮动计时继续；最后一个 live child 结束后不立即结算，而是继续覆盖 OpenCode 自动续写的主会话回复：根会话每次 update 重置 2 秒静默窗口，安静满 2 秒才写 `Took` 行；child 结束后先给 5 秒宽限，宽限内没有根会话 update 也会结算（提前发下一条、Force stop 或进程退出时立即结算）。OpenCode 2.4.3 没有该自动回合的开始/结束通知（anomalyco/opencode#63855），这是当前可观测的兜底边界。child 终态会把仍为 pending/in_progress 的工具卡兜底收尾。非 private 通道的 child 以及取消/失败的回合仍在父回合结束时关闭，退出进程时标记为 disconnected。兼容旧版 `subagent_spawned` / `subagent_state_update`，但不实现 AIR 私有 native-subagent 扩展。OpenCode 的 child（实时私有通道和 `session/load` 历史回放的 `subagent` 工具调用）合成 Agents 托盘的 `Subagent list` 行并补齐 Task/Result 详情（无对话流子代理卡片，父工具卡按普通 tool card 渲染）；历史 child 的 transcript 通过共享进程上临时 view 的 `session/load` 后台重放获得，见 [opencode.md](opencode.md#子代理列表与历史回放)。

当前实现只覆盖 draft 的一部分：没有解析 `session_message_chunk`，`session_message` 没有按 `messageId` 做 upsert，`subagent_update` 的 `null` 清除语义未实现；`state.idle` 被当成完成态，非 private 通道的 child 在父回合结束时仍会被强制结束（OpenCode private 通道已按真实状态收尾）。完整差异、风险和待办见 [acp-conformance.md](acp-conformance.md)。
- 每个会话保留自己的消息列表滚动位置、输入草稿、图片附件、配置选择和计划面板。
- 顶部工具栏只保留侧栏开关、会话标题、标题后的「在终端中继续」图标按钮（仅内置 agent 且有 session id 时显示，点击在系统终端启动原生 CLI resume 当前会话，见 [terminal-resume.md](terminal-resume.md)）和 `Cancel`（仅连接中）；右侧面板的开关由窗口最右缘的窄图标栏完成，会话由工作区上的 `＋` 创建。
- 右侧 Files 面板按当前 workspace 懒加载文件树，显示 Git 状态，支持右键揭示/重命名/删除、新建文件和文件夹、拖动移动，点文件在共享卡片里查看/编辑；详见 [files.md](files.md)、[viewer.md](viewer.md)。
- 关闭窗口只是关闭窗口：应用留在后台，所有会话（包括流式中的回复）继续运行；macOS 再点 Dock 图标会按当前状态重新开窗。只有退出（⌘Q / Quit）才取消连接并关闭进程组。
- 应用退出时取消所有正在连接的会话，并关闭所有已登记 session 的进程组。

权限弹窗只显示当前会话的请求：后台会话请求权限或提问（`ask_user_question` / ACP elicitation）时只排队，并让侧栏该会话行蓝/白闪烁提醒，不会切换会话或弹窗；用户主动打开该会话后才显示，切走时弹窗隐藏并保留请求。回答按 `Chat` 路由。弹窗只能通过自身按钮作答，点遮罩或按 Esc 不会关闭，也不会回 `cancelled`。Antigravity、OpenCode 与 Command Code 会话可打开 composer 操作行的「自动确认」开关，由客户端自动回 `allow_once`（缺省时退回其它 allow 选项）；开关按 agent 持久化，切换会话或重启后保留。

Command Code 的 `ask_user_question` 被适配器桥接成权限请求，但使用 composer 上方的独立面板而不是权限弹窗：面板与输入框同宽、问题与选项自动换行，只列 agent 给出的选项和 `Skip`（回 `cancelled`），不展示传输 JSON；Command Code 的 ACP 桥没有自由文本答案通道。Antigravity 的 `ask_question` 走 ACP `elicitation/create`，复用同一位置和队列的提问面板，但额外支持多题、多选和每题的自由输入（Other）；所有题答完后 `Send answer` 才可用，`Skip` 回 `cancel`，文本输入框聚焦时不会被 composer 抢走焦点；自动确认开关不会跳过提问。回答后对话流里的 `ask_question` 工具卡片显示题目与所选/输入的回复（跳过显示已跳过），不再显示 rawInput JSON；回复按 `toolCallId` 存进 `sessions.json` 的 `askQuestions`，`session/load` 重放时恢复（agy 自己的会话 DB 虽保存答案，但 ACP 回放只带题目，不带回复）。组件细节见 [components.md](components.md)，工具卡片见 [toolcards.md](toolcards.md)，agy 协议形状与实测见 [agy.md](agy.md#ask_question-与提问表单elicitationcreate)。

## ACP 状态提示

pi-acp 的启动信息（pi 版本、Extensions、Skills 等）、重试、自动压缩和排队状态不是模型回答。fork 给这些 `agent_message_chunk` 打 `_meta.piAcp.startupInfo` 或 `_meta.piAcp.notice`；GUI 丢弃启动信息，把 notice 画成居中的系统行，同一次重试/压缩/排队的开始和结束更新同一行。扩展 `ctx.ui.notify` 也按系统提示显示。状态行会结束当前 assistant 行，状态之后的文本另起一行，不会把“Retrying…”和回答粘在一起。这些 `_meta.piAcp.*` 是 pi-acp fork 的私有扩展，不是 ACP 标准，其他 agent 不保证；完整清单见 [acp-conformance.md](acp-conformance.md)。

## 空回复告警

`session/prompt` 没有返回 RPC 错误、stop reason 为 `end_turn` 或缺省，但整轮没有正文、思考、图片、
工具调用或子代理活动时，GUI 显示错误：“agent 已结束本回合，但没有返回任何内容。请重试，或检查模型和供应商设置。”
英文/中文都走 i18n；移除空 assistant 占位行，不将 adapter 的 retry/usage/config 信息当成有效回复。
只检查当前 turn 的行，不使用历史回复判断。用户取消（包括取消已请求但 agent 回 `end_turn`）、
已有错误、后台子代理仍在运行时不误报。此告警是本地检测，不是 ACP 错误或具体上游失败原因；
保留原 stop reason，但把本地错误传给系统/Webhook 失败通知，避免空输出被当成成功。
诊断另写 `[prompt] session=<id> ended without output` 到 agent 日志，不记录 prompt 或凭据。
agy 1.5.24 的静默失败与 Gemini JSON/SSE 兼容细节见 [agy.md](agy.md#已知限制)。

## 系统通知

权限请求和一轮回答结束时会发系统通知（`internal/ui/notify.go`，`mygo.NewNotification`），只在用户看不到应用内提示时才发：窗口已关闭/失去焦点，或事件发生在非当前会话。当前会话 + 前台窗口里，权限弹窗、侧栏标记和 `Took` 行已经足够。

- 权限：标题 `Permission needed`，副标题是会话名，正文优先用工具的 `rawInput.description`，其次 `title`；同一会话复用通知 ID，后来的请求替换前者。
- 完成：标题 `Task complete`，失败（包括整轮空回复）为 `Task failed`；正文是最后一条 assistant 回答压成单行并截断，只有工具/思考等有效活动而没有正文时显示 `Finished in …`。用户自己 Stop 的 `cancelled` 回合不发通知。
- `Group` 按 agent + ACP session ID（草稿按 chat ID）分会话，完成和权限各自用稳定 ID，重复事件不会堆叠同一类通知。
- 通知在后台 goroutine 调 `Show`，不阻塞 UI；macOS 需要打包应用（`mygo dev` / `mygo build`），Linux 走 D-Bus，Windows 是通知气球；`NotificationsSupported` 为 false 时静默跳过。点击通知会打开/聚焦窗口，应用变为 active 时 `ClearNotifications` 清掉已看过的通知。
- 测试通过 `App.notify` 注入记录器，不启动桌面后端。
- 设置面板的开关持久化为 `notifications`，默认开启；关闭后 `canNotify` 直接返回 false，权限和完成通知都不再发送。

飞书 Webhook（`internal/feishu`，设置面板 `Notifications` 分类里的 `Feishu webhook`）是同一批事件的第二个通道：用户填飞书自定义机器人的 Webhook 地址（开启 `签名校验` 时再填密钥），勾选 `Permission requests` / `Finished turns`，事件到达时 POST 一张飞书卡片到群里，手机也能收到。卡片是 1.0 结构：标题按事件配色（完成绿、失败红、权限橙、测试蓝），副标题是会话名，正文是这一轮的用户消息（失败时是错误原因）/工具描述，note 页脚是 `agent · workspace · HH:MM`。Webhook 不受窗口焦点限制（窗口在前台也发），也不受 `notifications` 开关影响；发送在后台 goroutine，失败只写设置面板的 notice，不打断对话。持久化为 `webhook:{enabled,feishuURL,secret,skipPermission,skipFinished}`，默认关闭。详见 [webhook.md](webhook.md)。

Dock 角标（`internal/ui/badge.go`，`mygo.App.SetBadgeCount`）显示等待用户的会话数：权限待回答（`Attention`），或回合已结束且未读（`Unread && !Streaming`），每个会话最多算一个。流式中的后台会话先不计数，回合结束后才加入；选中会话、回答权限、关闭会话或删除标签都会减少，归零即清除。

回合结束时如果窗口已关闭或失去焦点，当前会话也会标记 `Unread`（`markChatUnread`），所以关窗后完成的回合同样会让角标亮起。重新打开或重新聚焦窗口会把当前会话视为已读并清掉它的角标，后台会话的未读仍保留；窗口关闭期间角标一直保留。

- 设置面板的 `Dock badge` 开关持久化为 `dockBadge`，默认开启；关闭时立即清空当前角标，之后不再更新。
- `updateDockBadge` 缓存上次发送的数字，session 事件再频繁也不会重复调用平台；`App.SetBadgeCount` 在 macOS 画在 Dock 图标上，Linux 走 Unity launcher API，Windows 不显示（无操作）。
- 测试通过 `App.setDockBadge` 注入记录器；没有窗口（测试环境）时不调用 MyGo。

## 用量统计

- 侧栏左下角 `Settings` 正下方的柱状图按钮（Lucide `chart-column`）打开 `Usage` 图表 modal；数字只读本地 `sessions.json`，`usage.json` 只存设置，不连 agent、不需要网络，离线或 agent 未安装时也能看。
- 账本就是会话存档：每回合结束把该回合的 `usage` 和模型写进 `userTurns`；子代理（pi delegate 与 OpenCode child，后者通过 CLI `session export` 读取）终态用量记在 `subagents[]`；一次性任务（思考块总结、设置问答测试）成功用量记在顶层 `oneOffs[]`，不属于任何会话。图按本地日/月和分组/未分组模型聚合；子代理/一次性任务各按自己的模型计 token 和运行数，不加用户回合数。会话累计（如 `_meta.piAcp.sessionTokens`）只用于 composer，不进统计，避免重复计数。没有 usage 的回合不补数。
- **旧 Today / Last 7 days / Last 30 days / All time 按钮已删除**。默认本月完整日历按天双柱堆叠，实际 28/29/30/31 天；本年按 1–12 月双柱堆叠。每个日/月左柱显示 Token、右柱显示估算花费，左右轴各用独立刻度；多货币时右柱可切换货币，不混加/换算，汇总与表格仍列全币种。空日/月和未来槽位保留；只汇总规范、有效且落在完整当前日历期内的本地日期，不猜无日期记录为今天。
- 每个堆叠系列是一个分组或未分组模型，颜色按 key 从主题取；图表、整期/日月桶总量及估算花费包含所有模型，不裁前 10。下方只显示 hover 日/月按 token 总量降序的最多前 10 **行**；行可包含多个原始模型，详情只读计数和全部完整模型值，不再编辑价格。
- 前 10 个模型下方显示同一 hover 日/月的 `Agent usage` 表，与模型表共用滚动区域；列为 Agent / Tokens / Input / Output / Cost，按 token 降序、不截前 10，汇总该 Agent 的全部模型。用户回合/子代理归属会话 Agent，一次性任务按自身 agentId 归属；成本复用完整值/组价/裸名优先级与多币种合计，空日/月有中英文提示。
- 初始选择今天（日图）/当前月（月图）；左右柱选择同一个日/月，日期合计同时显示 Token 和各货币花费，鼠标移到下方详情不清空。换桶收起旧详情，换 period 重置选择；换图中货币不改日期/详情，下拉覆盖图表和关闭后的静止鼠标不触发底层 hover。hover、索引、图中货币、展开行、设置标签和草稿只在内存里。
- 总览的 `Settings` 打开独立 `Usage settings` modal，替换总览，每帧只构建一个；`Back to usage` 回图、`Close` 关全部、Esc 仅关设置回图。设置只保留 `groups` / `assignments` 两个标签，与应用普通设置分类分开；独立 `Prices` 标签已移除，价格编辑统一放在模型分组内。
- `Model groups` 可先创建空组；组名、四个费率和货币一起编辑。改名迁移显式成员及精确组价 key；删除不删账本，显式成员置空，并对全历史当前记录的旧通配成员显式取消，防止落入其它通配组。编辑/改名仍保留旧 `Groups.Models`，剩余组的旧规则继续兼容。
- `Model assignments` 列出**全历史所有有用量的完整模型值**，不受 period、分组或 Merge 过滤，可搜索、逐行下拉分配/选择 `Ungrouped`。`modelGroups` 的完整值 key 去首尾空白、转小写；空字符串是显式取消，优先于旧通配规则，不删用量。Tokens 列也是全历史计数。
- `Merge same model names` 从总览移到 assignments：默认按裸名合并未分组模型，关闭时只将它们按供应商完整值拆开；自定义分组在两种模式下始终合并。
- `usage.json.prices` 继续保留已有完整模型值、裸模型名和组名 key 的每百万 token 输入/输出/缓存读取/缓存写入价格与货币；移除价格标签不删除历史价格数据，UI 只编辑组价。实际优先级是**完整值 → 分组 → 裸名**，合并行内每个完整值各自取价再相加；不同货币分列求和、不换算，无正花费时显示 `—`。`thought` 已含在 output，只作明细，不重复进合计或收费。
- 分组与价格共用旧 key 命名空间，UI 拒绝创建/改名到被独立价格占用的组名；费率必须有限、非负。组的可选价格全部空/0 时移除价格但保留组（已有独立模型价格仍可适用）；负数/NaN/Inf 拒绝，名称和费率先整体校验再提交。
- `usage.json` v2 只保存 prices/groups/modelGroups/mergeModels/period；旧时间范围及缺省值迁移为 month，旧 days 不导入。缓存包含本地月/年期首，archive/用量设置保存前显式失效，所以修改既有回合、nil store 或保存错误也能刷新内存图表，不以行数变化为条件。
- 已删除的会话**仍然计入其有效日期所在的日历期**：`show=false` 只是侧栏软删除，花掉的 token 不因隐藏会话退回；一次性任务从不参与会话可见性过滤。用量设置只写 usage.json，不改日期/token 账本；详见 [usage.md](usage.md)。

## 设置面板

- 侧栏左下角齿轮 `Settings` 按钮打开应用设置，也可以从代码调用 `openSettings`；其下 `Usage` 按钮只打开上述用量图，独立用量设置从图表标题行进入。应用设置左侧是分类列表，右侧是选中分类的内容，当前有 `Language`、`Appearance`、`Fonts`、`Notifications`、`One-off tasks`、`Quick messages` 和 `Antigravity provider`，后续分类在同一 `SettingsSection` 切换。
- `Appearance` 分类提供 `System`/`Light`/`Dark` 外观和 `Default`/`Nord`/`Solarized`/`Catppuccin`/`Claude`/`Green`/`Green Soft`/`VS Code`/`Everforest`/`One Dark`/`Tokyo Night` 配色，改动立即生效并写入 `settings.json`；详见 [themes.md](themes.md)。
- `Notifications` 分类除了系统通知和 Dock 角标开关，还有 `Feishu webhook`：开关、Webhook 地址、`Signature secret`（签名校验用，可留空）、`Permission requests` / `Finished turns` 事件复选框和 `Send test message`；地址不合法时在输入框下方警告，测试结果也显示在同一处（见 [webhook.md](webhook.md)）。
- `Fonts` 分类分别缩放 workspace 列表、对话流、输入框和 Git 面板，范围 80%–150%，改动立即生效并持久化；详见 [fonts.md](fonts.md)。
- `One-off tasks` 分类提供 OpenAI / Anthropic / Gemini 请求格式、URL、API Key 和模型，显式保存或清除；可按未保存草稿 **Fetch models** 并在下拉框选择，始终保留模型名自由输入，上游无目录/空目录不阻止手填、测试或保存。**Test API** 发送“2 加 3 等于多少？请用一句简短的话回答。”（英文界面用对应英文问题），展示实际回复与耗时/错误；测试可能消耗 token，但不自动保存配置。列表获取和测试均异步、禁用重复点击，编辑/重开/清除后丢弃旧结果。思考块总结和测试按原生格式直接请求 API，无 pi/Node/本地转换桥；结果不保存，成功用量记在顶层 `oneOffs`（`thought_summary` / `api_test`）并归属 `oneoff`（用量表显示一次性任务），GET 列表不记用量，旧 pi 用量保留原归属。详见 [one-off.md](one-off.md)。
- `Quick messages` 分类新增、编辑、删除自定义快捷消息；内置项显示 `Built-in` 标记、不可编辑，但可以删除。恢复内置消息只替换带标记的内置项，不改动自定义消息或其未保存草稿。表单要求标题和内容都非空，保存后立即出现在 composer 的消息列表中并写入 `settings.json`。表单里的消息输入框高度可由用户拖动（见下方快捷消息一节）。
- 开关改动立即生效并写入 `settings.json`；测试按钮发送一条标题为 `ACP GUI` 的桌面通知，不依赖窗口焦点，用于检查系统通知权限。通知关闭时测试按钮禁用，并提示先开启。
- `Dock badge` 开关与系统通知开关并列，独立持久化；切换后立即重算或清空角标。默认开启，不依赖通知开关。

## 配置与模式

`Info` 解析 `configOptions`（model、effort 等）和 `modes`，并兼容只有 `models` 的旧 agent（合成为 `model` 配置项；当前没有实现 `session/set_model` 回退，见 [acp-conformance.md](acp-conformance.md)）。ACP 的权威来源是 `configOptions`：agent 在 `session/new` / `session/load` 返回完整列表，在 `session/set_config_option` 的响应和 `config_option_update` 通知里返回**整个新列表**；客户端必须整份替换，不能沿用切换前的档位。

旧版 pi-acp 还把 thinking levels 塞进 `modes`（name 为 `Thinking: …`），同时提供 `thought_level` config option。这些不是权限/session mode，客户端在 `modes` 的每个 id 都命中 thinking 选项值时丢弃整个 `modes` 块及其 `currentModeId`，避免出现一份模型切换后不会刷新的重复“Session mode”菜单；Command Code 的 `default` / `plan` 等真实 mode 不受影响。

- composer 的模型 chip 打开面板，四列为 agent / provider / model / thinking；provider 由模型值的 `/` 或 `:` 前缀分组，没有前缀时归入 `Models`。可用 provider 只来自 agent 返回的 model `configOptions`：ACP 没有单独的 provider 可用性接口，模型选项就是 agent 对「当前可用模型」的声明。面板每列按内容取宽、内容左对齐，整个面板与 chip 右对齐，列表变宽时向左展开。chip 左侧画当前 agent 的品牌图标（未知 agent 不画），图标放在 chip 内部且只有 11pt，不改变 22pt 的控件行高。chip 不设固定最大宽度，完整显示模型名和 thinking 档位；动作行左侧控件组从左向右排，右侧控件组锚定右边向左排，按实际控件宽度填满一行后再新增下一行：右侧尾部控件（发送/停止按钮等）优先留在第一行右侧，放不下的其余右侧控件在下一行右对齐换行，chip 不缩略。
- 草稿（还没有 session）也能选 provider / model / thinking：面板数据来自发现阶段的配置探测（`AgentConfigs`），选择存在 `Chat.PendingConfig`，Connect 拿到 session 后按 model 优先的顺序调 `session/set_config_option` 补上；断开连接时把当前值回填为草稿选择，重连不丢。ACP 没有“查询某个未连接模型有哪些 thinking 档位”的接口，所以发现阶段会一个进程把模型列表里缺的模型逐个 `set_config_option` 扫一遍，把每个模型的 `configOptions` 存进 `<data>/model-config.json`；草稿切到已扫过的 model 时直接用它渲染 thinking，未扫到（首次运行、超时或切换失败）才隐藏旧档位并提示先 Connect，同时清掉旧 model 的 thinking 草稿。
- 草稿的 mode chip 也来自同一次配置探测（`AgentModes`），因此不用发第一条消息就能看到 agent 的 `default` / `plan` 等模式。草稿选择存在 `Chat.PendingMode`，Connect 后、首条 prompt 前调 `session/set_mode`；断开时把当前 mode 回填，重连不丢。切换 agent 时先清掉旧 agent 的草稿 mode，再填入新 agent 的上次选择。
- 每个 agent 的模型面板选择会持久化：`settings.json` 的 `lastSelections[agentId]` 保存所有 select 型配置项的当前值（model、thinking 及其他扩展 select）和 session mode。选择 model/thinking/mode 后立即写入（草稿与已连接会话都一样）；启动草稿、`＋` 新建会话、切换 agent 时先填入该 agent 的上次选择，Connect 仍按 `session/new` 返回的 `configOptions` / `modes` 校验，已下架的 model、档位或 mode 直接跳过。provider 不单独保存，由恢复后的 model 值推导。打开已保存会话走 `session/load`，不覆盖会话自己的配置；加载后实际返回的 model/thinking/mode 会作为该 agent 的最新选择写回，供下一个新草稿使用。
- 启动时的配置缓存不是永久事实：草稿每次打开模型面板都会异步重读 agent 的 model 列表（正常 30 秒节流，缓存为空时 5 秒重试；失败保留旧列表，读取中没有 session 也保留），所以登录/改配置后不再出现的 provider 会在刷新后消失；连接成功、`config_option_update`、切换配置和断开时都用真实 session 的 `configOptions` 更新缓存，并写回 `model-config.json`。启动时把 `session/new` 的模型列表和该文件对照，只扫新模型；缓存完整时只做一次 `session/new`。`PendingConfig` 里已被刷新掉的 model 在 Connect 时跳过，不会静默换用别的模型。每模型缓存只按“模型值是否已存在”判断，不设 TTL：模型档位变化（例如升级 pi 后同一模型多出 `xhigh`）不会自动刷新，需要删掉该文件重扫。
- agent 只在会话开始前可选；连接后锁定。切换 agent 后重新 Connect 才生效；切换瞬间清掉属于旧 agent 的草稿配置选择，并恢复新 agent 在 `lastSelections` 里的 model/thinking/mode。agent 本身仍由 `lastAgent` 恢复。
- 选择 model / thinking 调用 `session/set_config_option` `{sessionId, configId, value}`；其他 select 型配置追加显示在 thinking 列。thinking 选项以 agent 当前返回的 configOptions 为准，pi fork 会按当前模型重算（如 `low/high/max`，含 `max`）；响应或 `config_option_update` 里的 `thought_level` 会整组替换，已消失的档位立即从面板和 chip 中移除。选项标签一律取 agent 返回的 `name`，只有 thinking 类配置（`acp.IsThinkingOption`）会剥掉 `Thinking:` / `Thinking ` 前缀，所以 pi-acp 的 `Thinking: high` 显示成 `high`，插件化命名的 Codex `High` 原样保留；发给 agent 的仍是 `value`。
- 模式 chip 显示当前 mode；连接后点击调用 `session/set_mode` `{sessionId, modeId}`，草稿中点击只记录 `PendingMode`，由 Connect 在 `session/new` 之后统一应用。mode 只来自真实的 `modes`（或未来的 mode config option）；pi-acp v1 的 thinking 兼容块会被过滤，不会渲染成 mode。
- agent 是 pi 时动作行还多一个子代理模型 chip（`Subagent: inherit` / `Subagent: provider/model · high`）：决定 `acp_gui_delegate` 启动的子 pi 用哪个模型和推理强度。面板和父模型面板一样是多列，只有 Provider / Model / Thinking 三列（子代理不换 agent）；模型列表与父模型 chip 同源，Thinking 列跟着钉住的模型走（用 `<data>/model-config.json` 的该模型快照）。两半都可单独继承，继承与钉住都是用户选择，工具 `model` 参数不能覆盖；选择存在 `lastSelections.pi.subagentModel` / `subagentThinking`，并通过 `PI_ACP_SUBAGENT_STATE` 指向的每会话状态文件（`{model, thinking}`）传给扩展；改选择不需要重连，下次工具调用即生效。详见 [pi-subagent.md](pi-subagent.md#子代理模型选择器composer-chip)。
- 两者都更新 `Info`，并接收 agent 的 `config_option_update` / `current_mode_update` 通知。pi-acp 的 `current_mode_update` 在承载 thinking level 时，如果该值属于 thinking 选项，就不写入 `CurrentModeID`；真正的 thinking 当前值以 `thought_level.currentValue` 为准。
- 流式回合、连接中或即将切换会话时禁用，避免 agent 返回 `-32600`。
- Command Code 的 `effort` 和 Codex 的 `reasoning_effort` 可能随模型变化；选项一律以 agent 返回为准，不硬编码。

## 已保存会话与本地存档

本地存档 `<data>/sessions.json` 是侧栏历史列表的来源，由 `internal/archive` 读写。它把会话列表、session ID 和 agent 关联起来，并保存五个本地字段。注意：当前 `session/list`、`session/load`、`session/close` 没有按 agent capability 预检；不支持的 agent 会得到错误展示，见 [acp-conformance.md](acp-conformance.md)。

- `show`：`true` 正常显示；`false` 表示用户删除，只从侧栏隐藏，记录不删。
- `showName`：用户重命名后的显示名，优先于 agent 返回的 `title`；重命名输入框和存档值都限制在 15 个字符以内。
- `userTurns`：用户每条消息的本地发送时间和该轮运行时间，形如 `[{number, sentAt, durationMs}]`；`number` 是会话中从 1 开始的用户轮次。pi 的 fork 在回放里自带每条消息的时间，Command Code 没有；没有 agent 时间时 Jump 弹窗用这里的 `sentAt`，会话流用 `durationMs` 在重放后重现 `Took …`。
- `usage`：最近一次 `usage_update` 的上下文报告 `{used, size, cost:{amount, currency}}`。agent 在 `session/load` 时通常不重放 usage，重启或打开存档后先用这份本地快照显示 composer 的上下文环；新的 `usage_update` 到达后覆盖。读取时负值归零，`used`/`size` 都为 0 且没有费用的报告直接丢弃。
- `tokens`：会话 token 总量 `{total, input, output, thought, cachedRead, cachedWrite}`。pi 在 `usage_update._meta.piAcp.sessionTokens` 里报告权威总量时整体覆盖（包含应用外继续的轮次）；agent 不报告时退回把每轮 `PromptResponse.usage` 相加。`session/load` 不重放这些报告，所以重启后先用它恢复 composer 上下文环上的会话 token 合计与 hover panel 的明细。读取时负值归零，全零报告丢弃。

记录结构：`{agentId, sessionId, cwd, title, showName, createdAt, updatedAt, userTurns, subagents, usage, tokens, model, show}`，外加顶层 `oneOffs`；`userTurns` 条目为 `{number, sentAt, durationMs, tokens, model, tps}`；`subagents` 条目为 `{id, parentTurn, model, status, startedAt, durationMs, tokens}`（子代理终态的用量，按 `id` 幂等，见 [usage.md](usage.md)）；`oneOffs` 条目为 `{id, kind, agentId, model, startedAt, durationMs, tokens}`（不属于任何会话的一次性任务用量，按本次运行的 `id` 幂等，见 [one-off.md](one-off.md)）；`(agentId, sessionId)` 唯一，这样不同 agent 的相同 session ID 不会互相覆盖。

- 标题清洗：agent 常拿首条 user 消息当兜底标题；带图片的 prompt 会以图片临时路径开头（例如 `/var/folders/.../pi-clipboard-....png`）。`internal/ui/title.go` 先去掉开头的绝对路径（或 `~/`）、保留后面的正文，只有路径时显示 `[Image]`，再把标题截到 **15 个 rune**（含 `…`，按 rune 切分保证 UTF-8 合法）；截断是幂等的，`session/list` 再次同步不会继续变短。读存档、合并 `session/list`、接收 `session_info_update`、打开存档和重命名时都会清洗；旧存档里的路径标题和超长 `title`/`showName` 在启动时改写回 `sessions.json`。pi-acp 自己的兜底标题上限是 80 rune，GUI 收到后同样收口到 15。

- 启动时先读存档并立即按 `cwd` 分组展示，不等 agent 发现，也不自动调 `session/list`。已打开会话不重复显示。
- session/new / load 成功、标题更新和一轮结束后，自动把 session ID、agent、cwd、agent title 和 `updatedAt` 写进存档；不覆盖 `show/showName`。
- App 不在本地保存消息正文，只保存用户消息的发送时间、每轮运行时间、最近一次上下文用量和累计 token；右侧历史正文仍只能由 agent 重放。点击存档行按记录中的 `agentId` 启动/复用对应 agent，并执行 `session/load` 重放历史；当前会话已有消息、流式、目标 agent 与当前进程不同，或 `cwd` 与当前进程工作区不同时，在新标签页用该会话的 `cwd` 新建进程（Command Code 的 ACP 进程只服务启动时的工作区）。pi 回放时优先用 agent 给出的每条消息时间；其他 agent 或没有 replay 元数据时，按用户轮次把 `userTurns` 里的时间贴回对应消息。两者都没有的历史消息显示 `—`，不借用相邻消息的时间。
- 一轮结束后，从 prompt 发送到结果返回的耗时写入该轮 `durationMs`，并在会话流末尾追加一行右对齐的 muted `Took 1m 23s · 14:32`（pi 的 `acp-gui-tps.ts` 上报了速度时，`Took` 行与运行中 pill 会追加 `· ⚡ 38.2 tok/s`，最终值写入 `userTurns[].tps`，见 [pi-tps.md](pi-tps.md)）：前段是耗时，后段是该回合结束的钟点（`Message.DoneAt`），今天的回合只给 `15:04`，其他日期沿用 Jump 列表的 `formatJumpTime` 规则补上日期；hover 的 tooltip 给出开始和结束的完整时间戳（`2006-01-02 15:04:05`）。`DoneAt` 不写盘：实时回合取结算那一刻，重放时按 `sentAt + durationMs` 推算（pi 回放自带的消息时间优先）；没有发送时间的旧记录只显示耗时，不猜钟点。取消和错误也计算到结束为止。`session/load` 重放时按轮次把同样的行插到下一轮用户消息之前（最后一轮放在历史末尾）；没有本地记录的历史轮次不显示，也不猜测耗时。失败轮次也占一个用户轮次，不能被下一条用户消息吞并，否则后续时间和 `Took` 行会整体错位。
- 行尾 `⋯` 只提供 Rename、Delete；打开存档一律走 load。Rename 写 `showName`；Delete 只写 `show=false`，不关 agent 的外部历史。
- 默认不显示 `show=false` 的行；侧栏 “Show deleted (N)” 展开，`⋯` → Restore 恢复。
- discovery 完成后，每个 ready agent 会在后台自动拉一次 `session/list` 合并进存档；即使从未连接过该 agent，新增工作区也能看到它的历史。之后该 agent 首次连接成功时再同步一次，用来重试启动时失败的导入。请求显式发送 `cwd: null`（不是省略字段）表示全部工作区，并跟随 `nextCursor` 取完所有分页；否则 pi-acp 会回退到当前进程工作区，只导入一个工作区的历史。有该 agent 的已连接进程（后台标签页也算）时直接复用，否则临时 spawn 一次。同步失败（超时、进程退出）会清除该 agent 的已同步标记，下次连接重试。
- 导入只保留 `cwd` 属于已添加 workspace 的会话；其他项目的记录直接丢弃。导入和启动读存档都不会自动新增 workspace 分组，分组只来自用户显式添加、打开会话或选择目录。用户新增 workspace 时，对该目录按 `cwd` 过滤再同步一次，让已有历史立即出现。
- 合并只补 `cwd/title/updatedAt` 和新记录，不改变 `show/showName`，所以已删除/已重命名的会话不会在同步后复活或改名。合并不会用 `[Image]` 这种纯图片兜底覆盖已有的更具体标题。
- 从其他工作区打开时，把存档里的 `cwd` 传给 load、加入侧栏工作区列表；路径比较解析 symlink，避免同一目录出现两个分组。
- 存档写入是原子的（同目录临时文件 + rename，0600）。文件缺失视为空；损坏 JSON、未来版本、缺少 agentId/sessionId 或重复记录只产生侧栏警告，其余记录照常展示，不阻塞启动。
- 历史重放事件在 `Start` 阶段缓冲，UI 安装好 Session 后调用 `Activate` 按顺序消费，避免丢失。`user_message_chunk` 的 image 内容块按顺序解码成消息缩略图：pi、Command Code 和 codex 的 `session/load` 都会回放用户图片，不再只保留文本。
- 重放中的 `user_message_chunk`、`agent_message_chunk` 和 `agent_thought_chunk` 合并成连续的用户/助手行，结束后统一标记 Done。pi-acp 给每条持久化消息带 `_meta.piAcp.replay.key`；key 变化时强制新行，因此失败 assistant（空内容、无 chunk）两侧的 user 消息不会粘连。空的 user 消息也会保留一行，保证轮次计数。
- pi 的失败轮次在实时和回放里都显示成居中的 `Turn failed: …` / `Turn aborted.` 系统行：实时由每条 assistant `message_end` 发对应的 `turn_error` notice，自动重试保留更早的失败尝试；恢复时优先从 `get_entries` 的当前分支原始消息重放，保留被 `context_edit` 移出模型上下文的失败尝试及部分思考/正文。两边都按「每条持久化 assistant 尝试」逐条对应，有部分输出也不隐藏失败原因；旧 pi 不支持 `get_entries` 时退回 `get_messages`（可能缺少失败尝试和压缩前历史）。
- `agent_thought_chunk`（实时 `thinking_delta` 和历史回放都走这个类型）累积到当前助手行的 `Thought`，渲染为回答上方的「Thinking」折叠块，默认收起；只有推理没有正文的空行不会画出来。
- 片段折叠：连续的非空白思考、工具卡片和状态通知收进一行 `N 段思考 · M 个工具调用 · K 条状态通知`（`RoleDetails`，计数条出现在该段第一条被折叠行的位置，点开按原顺序插回）；所有 `RoleSystem` notice（包括 `Turn failed` / `Turn aborted`、`Stopped by user.`、扩展 notify、fork 提示）都算状态通知折叠，每条追加为独立行、不原地覆盖同 kind 的上一行。只有 assistant 的非空白正文或图片、本地 `RoleError` 告警、回合结尾或新 prompt 才断开并重新计数。已完成且只有空白正文/思考的助手行从显示列表跳过，不留空行、不切段、不虚增思考数；只检查可见性，不删改原始消息或空白 delta。实时的空白前缀仍显示等待提示，后续正文到达时保留原始拼接；图片即使尚未解码也作为正文边界保留。展开状态按该段首行 id 存在 `Chat.DetailsOpen`（内存，不落盘），相邻片段互不影响；没有 prompt 的前置行和子代理 transcript 保持原样（见 [toolcards.md](toolcards.md)）。

## 输入框焦点与光标

- 点击 composer 卡片内任何位置（chip、grip、空白 padding、模型/mode/分支 popover）都要把焦点还给输入框：MyGo 按下时会把焦点交给被按的控件，否则之后的按键会落空，光标也不再绘制。composer 在 `stack.PressedInside()` 后调用 `input.Focus()`（可覆盖 chip、grip、空白、popover 以及输入框上方的 question/mention/附件面板）；elicitation 的 Other 输入框聚焦时是例外（`questionInputFocused`），否则自由答案会失去焦点；Jump/权限等 modal 打开时 MyGo 把焦点移进弹窗，关闭后自动归还给打开前的输入框。
- 输入框获得焦点时 composer 每 530ms 主动请求一帧：MyGo 在最后一次输入 30 秒后停止调度光标闪烁帧，最后一帧可能停在隐藏相位，光标会一直不出现；主动续帧让光标像普通编辑器一样持续闪烁。
- 测试：`internal/ui/composer_test.go` 的 `TestComposerControlsKeepTheCaret`、`TestComposerCaretKeepsBlinking`。

## 图片

- 文件对话框选择 png/jpg/jpeg/gif/webp/bmp，最多 4 张、每张 15 MB。
- 读取后转 base64，`ContentBlock{type:"image", mimeType, data}` 与 text 一起发 `session/prompt`。
- 预览由 `ui.DecodeBitmap` 生成；composer 附件行和用户消息只显示缩略图，不显示文件名或 MIME 类型。composer 附件行固定 48×48 裁切；用户消息缩略图保持原始宽高比，缩到 240×180 内（小图不放大、不套固定方框、不补空白边），点击区域就是图片本身。点击缩略图打开图片预览 modal（`Close`、点击外部或 Esc 关闭），按窗口可用空间和图片原始尺寸缩放，不放大超过原图。
- 预览里滚轮以指针为锚点缩放（0.25×–6×，一格约 10%），触控板捏合走 `InputZoom`，拖动画布平移；缩放只按步进重画 SVG，停下后按精确比例重画（见 [mermaid.md](mermaid.md)）。工具栏是 `−`、当前百分比（点击重置）、`+`、`Download`、`Close`。`Download` 用 `mygo.Dialog.Save` 选路径，写出的字节就是附件原始数据（`Attachment.Data`），结果（`Saved to …` / `Could not save: …`）显示在工具栏下方。Mermaid 图用的是同一个 modal，见 [mermaid.md](mermaid.md)。
- composer 左侧 `＋` 打开图片选择；已连接且 `promptCapabilities.image` 为 false 时禁用，草稿阶段允许先选图。
- 输入框支持直接粘贴剪贴板图片：`OnPaste` 只在剪贴板文本为空时读取 `mygo.Clipboard.ReadImage()`，把 PNG 字节转 base64 后作为 image 块；不写临时文件、不把路径塞进文本。文本剪贴板仍走编辑器原生的文本粘贴，不会同时生成附件。
- 图片粘贴与 `＋` 共用数量、大小和 `promptCapabilities.image` 校验；剪贴板图片在后台解码，UI 线程只追加附件。
- 不做内嵌终端、不代传本地路径；图片字节直接进 ACP。
- Agent 正文里的 Markdown 图片（`![alt](地址)`）：`internal/ui/markdownimage.go` 的 `chatMarkdown` 给每个会话一份 `markdown.Options`，`LoadImage` 按该会话 workspace 解析地址。相对路径按 workspace 拼，绝对路径与 `~/` 直接用，`file:` 前缀和 `%20` 转义也认；`http(s)://`、`data:` 等远程地址不加载（不发网络请求），读不到、超过 15 MB 或符号链接的文件同样不加载，都回退成 MyGo 的 alt 占位框（深色小方块里显示 alt 文字，就是 agent 截图没显示时的样子）。
- 图片缓存按地址存在 `markdown.Options` 内部，所以每个会话各持一份：两个项目里同名的 `docs/pc/pc_menu.png` 不会串图，agent 重写同名截图后新开会话或重启应用即可重新加载。主题、mermaid 代码块、reveal 等设置每帧由 `syncMarkdownOptions` 从 `a.MD` 同步，`a.MD` 仍是唯一配置点。
- 测试：`internal/ui/attachments_test.go` 覆盖 MIME 识别、4 张/15 MB 限制、删除、文件选择器、剪贴板、agent 不支持图片的拒绝。
- 测试：`internal/ui/markdownimage_test.go` 覆盖相对/绝对/`~/`/`file:`/远程拒绝、loader 解码、两个 workspace 各自取图，以及一条带相对路径图片的 assistant 消息的真实渲染。

## @ 文件引用

- 在输入框的空白词首输入 `@` 打开文件面板；查询按 basename 优先、路径其次、最后 fuzzy subsequence 排序，最多显示 50 条。`↑`/`↓` 选择，`Enter`/`Tab` 插入，`Esc` 关闭。
- 条目布局和右侧 Git 面板一致：文件名在前，所在的 workspace 相对目录以更小号 muted 文字紧随其后，大小在最右；同名文件因此可凭目录区分。
- 文件索引在后台扫描当前会话 workspace：跳过 `.git`/`node_modules`/`vendor`/`build` 等目录，最多 20000 个文件，跳过带空白或 `@` 的名字（`@token` 以空白分隔）；每个会话缓存一次，切 workspace 后重建。扫描期间面板显示 `Indexing workspace files…`，失败只显示在面板里，不阻塞聊天。
- 选中后输入框插入 `@相对路径 `，光标移到插入内容之后，可以直接继续输入；@ 文件不是附件，composer 上方的附件行只显示粘贴/选择的图片，不显示 @ 文件（即使它是图片）。删掉文本里的 `@token` 就等于取消引用。
- 发送时只把 `@相对路径 ` 文本放进 `session/prompt` 的 text 块，不发送 `resource` / `resource_link`，也不内嵌文件正文：agent 以自己的 cwd 为 workspace，会按路径自行读取；不需要也不声明 `fs`/`terminal` 客户端能力。
- 用户消息下方仍显示文件 chip 作为可读提示（只保留文本里仍有对应 `@token` 的文件）；点选记录只在当前草稿/会话内存里，不写入 settings.json 或 sessions.json，历史重放以 agent 返回的 user/assistant 内容块为准（当前渲染文本和用户图片）。

## 用户消息复制

- 每条用户消息下方有一个小的复制图标（`internal/ui/usermessage.go`，只有图标不写文字，`Copy message` 只是无障碍名和 tooltip）：鼠标进入这条消息（气泡、@ 文件 chip、图片缩略图或动作所在的那一带都算）时出现，移出后隐藏。复制的是 `Message.Text`，即发给 agent 的正文原文（@ 路径已在文本里），不改写、不裁剪，也不带回合时间等本地信息。
- 按钮是正方形：`squareIconButton` 把文字按钮的横向 padding 换成四周同一内边距，宽度和高度都等于图标加两侧内边距，换任何分区字号都保持方正；图标 `Shrink(0)` 且 `AccessHidden(true)`。
- 动作在整块消息之下：先气泡，再 @ 文件 chip，再图片缩略图，最后才是复制行；有附件时不会把按钮插在文字和图片之间。
- 有附件时只复制文字，图片字节不会进入剪贴板（clipboard 只接收文本），tooltip 会说明「图片不会复制」。只有图片、没有文字的消息没有可复制内容，因此不画复制行，也不为它保留空位。
- 这一行始终参与布局，隐藏时只是 `Opacity(0)` + `IgnoreInput` + `AccessHidden`：鼠标靠近不会让消息或下面的对话跳动；隐藏状态下它不接受点击（`Tester.Click` 报 `not the input target`），也不会读给辅助技术。
- 反馈复用 code block 复制按钮的做法：点击后图标换成 check，2 秒后恢复；`copied/until` 用 `mui.Local` 存在按钮元素上，不写设置或存档。
- 测试：`internal/ui/usermessage_test.go` 覆盖悬停后才能点击、只画图标不画文字、按钮是正方形、复制正文、带附件时按钮位于图片之下且只复制文字、纯图片消息没有复制行。

## 回合分叉

已经结束的回合末尾（`RoleTurn` 的 “Took …” 行）在悬停时出现一个小的分支图标按钮（和用户消息复制按钮同一套 `squareIconButton` 正方形外观），把对话**在此回合之后**分叉成新会话（`internal/ui/fork.go`）。只有 pi 有这个能力：条件读 `initialize.agentCapabilities._meta.piAcp.sessionControl` 是否公告 `piAcp/session/fork`，其它 agent 不公告，因此完全不画按钮；旧 bundle 没公告也同样不画。

- **fork 点**：pi 的 `fork(entryId)` 只接受 user message 且保留它**之前**的分支，所以「turn N 之后」用 turn N+1 那条 prompt 的 entry id fork；最后一个回合没有后继 prompt，改用 `clone`（复制到当前 leaf）。GUI 的 prompt 行携带 agent 侧 entry id（实时来自 `PromptResponse._meta.piAcp.entryId`，回放来自 `user_message_chunk` 的同名字段），因此 fork 点按 id 找，不靠数行数。
- **不参与计数的行**：`/compact`、被扩展命令或 input hook 吞掉的 prompt、发送失败的行没有 entry id，既不是 fork 点也不会让 fork 点错位。若某个回合之后存在不带 id 的 prompt、因而无法证明 fork 点，按钮在该行不出现（不猜、不退化成 clone）。
- **何时不显示**：草稿（没有 agent 会话）、replaying、`Busy`、运行中/取消中都不画；点击时再校验一次。休眠的会话仍然画：点击先唤醒它（见下一条）。按钮同时受布局约束：隐藏时 `Opacity(0)` + `IgnoreInput` + `AccessHidden`，不改变行高。
- **休眠也能 fork**：休眠会话没有可切换的进程，因此点击后走和打字唤醒同一条 `pendingSession` 路径（`pendingSessionWake`）：先 `session/load` 重放历史，`finishReplay` 里再执行 fork。点击时只在内存 transcript 里解析 fork 点（`Message.EntryID` 休眠期间还在），真正的截断位置在重放完成后由 `forkCut` 按同一条 agent entry id 在重建的 transcript 里重新查找（clone 保留整条分支，即不截断）；重放里找不到该 entry id 时拒绝 fork（`The reloaded conversation does not contain this fork point.`），不猜、不截错行。唤醒未启动（没有 agent、工作区不可用）或唤醒失败时 `pendingFork` 直接丢弃，会话保持/回到休眠态。
- **切换语义**：与 pi 终端里的 `/fork` 一致——同一个 pi 子进程换到新会话文件，ACP `sessionId` rekey；当前 tab 变成新会话，原会话文件不动、仍留在侧栏。fork 后把对话流截到被点的回合、清空 plan/agents/usage/token/折叠状态和 deferred 状态，并加一条系统提示说明去向。
- **存档**：原会话记录不修改；新会话新建一条记录，继承标题/显示名/隐藏状态/工作区与会话的首条 prompt 时间、耗时（`UserTurns` 只保留前 N 条且清掉 `Tokens`/`Model`），token 与上下文留空，等 pi 下一轮 `usage_update` 报权威值——避免同一批 token 在用量面板里记两次。
- **失败与取消**：pi 扩展的 `session_before_fork` 取消时提示「A pi extension cancelled the fork.」；RPC 错误以 `Fork failed.` 前缀显示。pi 未落盘或会话切换忙时适配器回 `-32600`。
- **测试**：`internal/ui/fork_test.go` 覆盖 fork 点解析（后继 prompt、跳过无 id 的行、最后一个回合用 clone、无法证明时不提供）、能力门禁（未公告/运行中/replaying/草稿等都隐藏、休眠仍可用）、`forkCut` 的唤醒后重新定位、按钮为正方形、以及假 agent 的端到端流程（截断、新 id、存档两条记录、用量不重复、休眠唤醒后 fork、重放丢失 fork 点时拒绝）；`internal/session/real_pi_test.go` 的 `TestRealPiFork` 对真实 pi 验证 entry id、新会话文件只有 1 条 user 消息、rekey 后继续可用。

## MCP servers（未实现）

- 当前没有配置 UI，也不持久化服务器列表；`session/new` / `session/load` 只按 ACP 要求发送空 `mcpServers` 数组。
- 后续计划见 [plan.md](plan.md)。

## Git 面板

- 右侧可折叠面板，宽度可拖动（默认 300 DIP，见 [layout.md](layout.md)），跟随当前会话/草稿的 workspace；窗口最右缘的窄图标栏里 Git 图标按钮开关，当前 tab 的图标按钮高亮为 Accent 色。
- 异步探测 `git` 是否存在和 workspace 所属仓库根目录；没有 git 显示安装提示，没有仓库显示 “Initialize Git repository” 按钮（`git init`）。
- 有仓库时显示 commit message、Staged / Changes 列表、分支状态和提交图（`internal/ui/gitgraph.go` 自绘，结构化 log + lane，行高 22 DIP）；文件可逐项 stage/unstage，也可 Stage all / Unstage all。点文件名可打开 diff 预览，点提交行可展开该提交改动的文件列表，列表里的文件可打开该提交的 diff。提交行不再显示短 hash；hover 350 ms 弹出详情卡（subject、作者、时间、refs、修改文件数/代码增删行数（单行）、完整 hash），卡片位于图表左侧，卡内可复制完整 hash。
- 提交图工具栏右上角显示当前分支的提交总数（`N commits` / `N 个提交`）：用 `git rev-list --count HEAD` 统计可追溯的完整历史，包含合并历史，不受图表分页或其他分支影响；提交、撤销、切换分支和刷新后更新。窄面板或大字号时左侧按钮折行，总数仍固定在右上角。
- 标题行的 `repo · ⑂ 分支` 可点开本地分支选择器切换分支；提交行右键 `Create branch here…` 在目标提交创建分支（不切换）。composer 的分支芯片在草稿阶段同样可切换分支，已有会话时只显示当前分支。切换被本地修改挡住时 popover 完整显示 git 错误，并列出 `Stash & switch` 的 stash → switch → `stash pop --index` 三步；成功后关闭，恢复冲突时改动留在 `stash@{0}` 并给出 drop 提示。新分支没有 upstream 时首次 Push 自动设置到 origin 或唯一 remote；Pull 没有 upstream 时会匹配同名远端分支。
- Commit 只提交暂存内容；Fetch/Pull/Push 不等待凭据终端，Undo 用 soft reset 保留改动；所有命令有超时和 generation 校验，切换会话不会串仓库。
- 详细设计见 [git.md](git.md)。

## 设置持久化

- `internal/settings` 读写 `PathUserData/settings.json`；`ui.Options.DataDir` 为空时完全不落盘（测试、便携运行）。
- 保存内容：最后使用的 agent、工作区、侧栏工作区列表（`workspaces`）、软删除记录（`removedWorkspaces`）、折叠状态（`collapsedWorkspaces`）、每个 agent 的模型/thinking/mode（`lastSelections`）、左右分栏宽度（`sidebarWidth`/`rightPanelWidth`，见 [layout.md](layout.md)）、系统通知开关（`notifications`，默认 true）、Dock 角标开关（`dockBadge`，默认 true）、飞书 Webhook（`webhook`，默认关闭，见 [webhook.md](webhook.md)）、快捷消息（`quickMessages`，缺省用内置列表）与设置里快捷消息输入框的高度（`quickMessageEditorHeight`，缺省 0 = 默认高度），以及 `paths` 里的显式工具覆盖。
- 保存时机：切换会话、选择 agent/目录/model/thinking/mode、添加/移除/恢复工作区、折叠/展开工作区、切换系统通知/Dock 角标/飞书 Webhook、Connect 校验成功、退出。
- 启动恢复：工作区、侧栏工作区列表（含软删除分组）、折叠状态、上次 agent，以及该 agent 的模型/thinking/mode 草稿选择；显式传入的 `ui.Options.Workspace` 优先（测试用）。上次工作区已被软删除时，草稿改用第一个可见工作区（没有则用 home）。启动时创建的草稿不会展开已折叠的工作区。
- `paths` 只保存配置里的覆盖值；`ACP_GUI_*` 环境变量优先，且不会被写回文件。
- 容错：文件缺失用默认值；损坏 JSON、相对路径、未来版本只显示侧栏/标题栏警告，其余字段照常生效。
- 不保存会话布局、草稿文本、附件和消息；会话索引、用户消息发送时间和每轮运行时间在单独的 `sessions.json` 里（见“已保存会话与本地存档”）。

## 诊断与日志（未实现面板）

- 暂无 Diagnostics / Logs 查看面板。
- agent stderr、`[protocol]`、`[probe]`、`[exit]` 仍写入 `<data>/logs/<agent>.log`：连接头 + 原样 stderr，单文件 1 MiB，滚动为 `.1` 备份，模式 0600。
- 写日志失败或未设置数据目录时不影响聊天，只看不到文件副本。

## 命令面板

- 解析 `available_commands_update.availableCommands`。
- 输入框内容以 `/` 开头且还没有空格时，composer 上方出现命令面板，按前缀过滤，最大高度约 300 并滚动。
- 点击把 `/name` 插入输入框；有 `input` 的命令补一个空格，由用户继续填写。
- 不执行命令、不维护本地命令表；以 agent 通告为准。

## 消息跳转

- composer 底栏左下角（附件 `＋` 右侧）的 `Jump` 打开“Jump to a message”弹窗；当前会话还没有用户发言时按钮禁用。
- 列表直接读 `Chat.Messages` 里的 `RoleUser` 行，包括 `session/load` 重放的发言和正在回答的 prompt；助手、工具、系统提示和错误不进列表。
- 按时间正序显示（旧的在上、新的在下），序号按用户自己的发言轮次从 1 递增；每条显示单行预览（超过 180 个字符按 rune 截断）和发送时间，只有图片的发言显示图片数量。发送时间在今天就只显示 `15:04`，同年显示 `Jan 2 15:04`，跨年显示 `Jan 2, 2006 15:04`；没有 agent 时间或本地记录的历史消息显示 `—`（tooltip 说明来源），不猜测时间。点条目或打开弹窗不会重发 prompt、不改变会话。
- 列表区域最大高度 380 DIP，并按窗口高度收缩；超出时在弹窗内滚动。弹窗打开时先滚到最新一条（底部），再向上翻看旧发言。
- 点击条目关闭弹窗并调用 `chat.list.ScrollTo(row, Start)`，把该发言滚到消息区顶部；只影响当前会话的滚动位置。

## 快捷消息

- composer 底栏左下角、`Jump` 右侧的消息图标按钮（无障碍名 `Open quick message list`）打开快捷消息列表；按钮在输入框不可编辑时禁用。
- 列表每行是 `标题 + muted 内容`：标题是保存时填写的简短摘要，内容用浅色小号文字跟在同一行，两者都 `SingleLine` 溢出省略；标题过长按 rune 截断，内容 hover 显示完整文本。面板宽 380 DIP、最高约 300 DIP，条目多时内部滚动。标题经 `quickMessageTitle` 渲染：只有带 `builtIn` 标记的内置项标题走 `T(title)`；内置 7 条的标题是词典 key（`Continue`、`Summarize`、`Explain`、`Review`、`Write tests`、`Fix tests`、`Assistant mode`），英文界面显示英文、中文界面显示中文。用户自建消息的标题始终按原样显示，即使恰好与词典 key 相同也不翻译。
- 打开列表时记录输入框当前 caret（不是选区起点的 anchor）；点击条目把消息文本插入该位置，不删除任何已有内容，包括选中文本。前侧有正文时补足一行空行（两个 `\n`）分隔；插在最前或前侧只有空白时不添加开头空行。后侧始终补足一行空行，空草稿和末尾插入也保留这个续写间隔。已有换行（含只由空白字符组成的空行）计入间隔，不重复补齐，也不删除原草稿的换行或空格。光标停在下侧间隔之后（包括复用的原有换行），可直接续写或连续插入下一条。按钮 tooltip 与设置说明同步提示空行分隔，均提供中英文文案。
- 快捷消息是全局设置，所有会话共享；内置 7 条（标题见上，内容为中文提示词：`从上次停下的地方继续。`、`总结一下我们目前做了哪些事情，并列出下一步计划。`、`用简单的语言解释你刚才的修改。`、`审查当前改动中的 bug、边界情况以及缺失的测试。`、`为当前改动补充测试并运行。`、`找出并修复失败的测试。`、`当前的任务比较复杂，由你来进行规划，分配子代理进行探索和执行，对执行结果的疑问由子代理进行查证和修复。在分配任务时提供你的执行思路给子代理进行参考，帮助子代理提升执行效果。如果子代理遇到难以解决的问题，或者错误理解你的任务，需要进行建议和纠正。最后生成一个报告列表，告诉用户自己如何拆解任务，执行结果怎么样，遇到了什么问题是怎么解决的。`），首次启动或旧设置文件没有 `quickMessages` 字段时使用。内置内容是中文而不是英文：它是插进草稿、最终发给 agent 的提示词，不走 i18n，语言无关的用户提问统一用中文，英文界面只翻标题。内置项由 `DefaultQuickMessages` 写入 `builtIn: true`，设置列表显示 `Built-in`（中文「内置」）标记与不可编辑提示，编辑按钮禁用，`editQuickMessage` / `saveQuickMessage` 也拒绝编辑内置项；删除仍然允许。显式空数组表示用户删光了，重启后不会恢复内置消息。
- 新内置项 `Assistant mode` 的中文标题是「助理模式」，内容沿用原自定义提示词。它仅插入文本，不自动切换 ACP 会话模式或启动子代理。升级不会自动补充已有的 `quickMessages` 数组，可通过恢复内置消息加入；原自定义「助理模式」仍保留为自定义消息，可由用户自行删除。
- `Restore built-in messages` 先移除当前列表里所有 `builtIn: true` 的条目，再在保留的自定义消息之后追加完整的 7 条内置消息；自定义消息的内容和相对顺序不变，反复恢复不会重复追加内置项。恢复立即持久化，并保留新增消息的草稿或正在编辑的自定义消息草稿（移除内置项后同步调整编辑索引），不因恢复丢弃未保存的用户内容。
- `settings.json` 字段：`quickMessages: [{title, text, builtIn}]`。保存时内置项写 `builtIn: true`，自定义项也显式写 `builtIn: false`，即使用户自建的标题和内容与内置项完全相同也不会在下次读取时被误认成内置。旧文件缺少标记时，只对清洗后的标题和原始中/英文内容都匹配内置项的条目补标记；英文原文由 `legacyQuickMessages` 匹配后升级成中文。用户改过标题或内容的旧条目保持自定义，不按内容单独匹配、翻译或覆盖。读取时 trim 标题和内容、丢弃空内容，标题为空时从内容首行生成；保存时总是写数组，空列表写作 `[]`。详见设置面板与设置持久化两节。
- 设置面板里「Message」输入框的高度可由用户调整：标题行下方（输入框上缘）有一条 5 DIP 高的拖动热区（`CursorResizeNS`、`RoleNone`），向下拖变高、向上拖变矮，收起在 `quickMessageEditorMinHeight`（46 DIP）与 `quickMessageEditorMaxHeight`（288 DIP）之间，默认 62 DIP；双击恢复默认高度，与分栏拖动一致（拖动中不写盘，`DragEnded` 或双击才 `persistSettings`）。高度存在 `settings.json` 的 `quickMessageEditorHeight`（DIP，缺省 0 = 默认高度），加载时 `normalizeQuickMessageEditorHeight` 丢掉过小值、非有限值并收口到上限。输入框仍设 `Lines(2, 5)`，实际高度由 `.Height(...)` 决定，内容超出时输入框内部滚动。
- 测试：`internal/ui/quickmessages_test.go` 覆盖按钮位置、caret 插入与上下空行（最前/末尾/空草稿、已有换行复用、Unicode 光标、连续插入）、列表点击与自定义消息增删改、内置标记/编辑禁用/保存保护/允许删除、恢复时仅替换内置项且保留自定义消息及草稿、编辑索引迁移、恢复幂等与跨重启持久化、内置内容为中文且只有内置标题走词典，以及消息框高度的收口、拖动、双击恢复与持久化；`internal/settings/settings_test.go` 覆盖默认值、空列表、旧中/英文内置文案精确识别与标记迁移、用户改过的条目及显式自定义副本不变、字段清洗与标记 round trip。

## 滚动到底部

- 消息列表用 `ListState.FollowEnd` + `Smooth`：在底部时跟住新消息和正在变长的回答；滚离底部后停止跟随，不会被新输出拽回去。
- 不在底部时，消息区底部中央浮出 `↓ Latest` 按钮（可访问名为 `Jump to latest`，边框 + 阴影），读 `chat.list.AtEnd()`；MyGo 在滚动改变该状态时自动重绘一帧，所以按钮随滚动出现/消失。
- 点击调用 `chat.list.ScrollToEnd()`，列表回到底部并重新跟随。按钮绝对定位在消息列表外层的 `Box` 上（`LeftPercent(50)` + `TranslatePercent(-50, 0)`），不参与列布局，显示或隐藏都不会改变滚动位置。

## 实时运行时间

- 回答进行中，会话流右下角浮出不可点击的 `Working 1m 23s` 胶囊（`IgnoreInput`），样式与 `↓ Latest` 一致：Surface 背景、1px 边框、阴影，绝对定位 `Right(14).Bottom(14)`，不参与列布局。
- 计时读取 `chat.turn.startedAt` 和当前帧的 `Context.Now()`；每个活动帧用 `Context.After(100 * time.Millisecond)` 请求下一帧，所以 10 秒内按 0.1 秒刷新，之后按秒刷新。
- prompt 结果、取消、错误或 agent 退出后 `chat.Streaming`/`turn.startedAt` 清除，胶囊立即消失；持久化的 `Took …` 行仍按“已保存会话与本地存档”写入会话流。
- 后台子代理的父 prompt 先返回时，回合进入 deferred：`deferredTurn` 保留 `startedAt`，胶囊继续计时；最后一个 live child 结束后给 5 秒宽限，之后根会话每次 update 把 2 秒静默窗口推后，窗口到期才清除计时并写 `Took` 行。复用同一 child 的后续回合会把该 child 的运行重新绑定到当前 `spawnTurn` 并重置行计时/结束时间，避免等待 child 的父回合被提前结算。OpenCode 没有该自动续写回合的开始/结束通知（anomalyco/opencode#63855），这里用可观测的活动 + 静默兜底；下一 prompt、Force stop 或进程退出会立即结算。

## 计划、标题与用量

- `plan` → composer 上方的可折叠计划列表，显示状态。pi-acp 把 cribsheet 计划和 `pi-subagents` 的 fleet 合并在同一次 `plan` 更新里：条目带 `_meta.piAcp.section`（`plan` / `agents`），客户端按 section 拆成 `Plan` 和 `Agents` 两个折叠区；没有 section 的条目（其它 agent 的普通计划）归入 `Plan`。两个区首次出现时各自自动展开，内容清空时折叠；展开状态只存在内存里。pi-acp fork 在 `session/load`（打开存档、休眠唤醒）时用 pi 的 `get_entries` 回放当前分支里的 `acp:plan` / `acp:subagents`，所以计划与 Agents 列表不会因为重连而消失；历史里的 clear 条目会被跳过，未完成的子代理恢复成 `aborted`。详见 [pi-subagent.md](pi-subagent.md)。
- Agents 条目只显示一行：`[N] 任务名`（N 是派出该工作者的父代理回合）、状态、耗时、子代理完成后的 `M tok` 和 `provider/model·thinking`（如 `deepseek·max`），不再内联结果预览。回合放行首而不再挂在尾巴上：托盘常驻多轮派出的工作者，尾巴才是窄托盘最先截断的一段；`planAgentRowTitle` 在没有 `parentTurn`（旧 producer、读不出会话分支）时只画任务名，不画会误导的 `[0]`。耗时在运行中是实时的（`trackAgentStarts` 在 plan 到达时打点，行用 `c.After` 每 100ms/1s 自绘）→ 结束后换 producer 的 `durationMs`；父回合、token 与模型由内置子代理扩展记录：父回合取父会话分支里的 user 消息数（`parentTurn`），token 合计整次运行且只在结束时上报，行内只画总数、hover 尾巴看 in/cache read/cache write/out 明细；pi-subagents 等旧 producer 没有就不显示对应段。OpenCode child 共用同一行布局，token/模型在终态或历史 hydrate 时由 `opencode session export --standalone` 后台读取，失败时同样只省略对应段。详见 [pi-subagent.md](pi-subagent.md)、[opencode.md](opencode.md#子代理列表与历史回放)。点击行打开详情弹窗（`internal/ui/subagentdetail.go`），显示 `pi-acp` 放在 `_meta.piAcp.subagent` 的 `task` 和 `result`/`error`；弹窗按 `id` 跟踪同一 plan entry，运行中显示占位文案，完成后无需重开即可刷新。ACP `PlanEntryStatus` 没有 `failed`，pi-acp 把失败压成 `completed` 并在 content 后加 `(failed)`/`(errored)`/`(aborted)`/`(stopped)`，UI 用 error 字段和该后缀改显示 Failed/Cancelled/Stopped 并用危险/警告色。`internal/session.PlanEntry` 保留原始 `_meta`，解析出的 section/detail 只用于展示。
- Agents 折叠区画成贴在输入框上方的窄托盘：左右各内缩 `t.Space(3)`，使用输入卡同色的 `Surface` 背景和 1px 边框（底边让给输入卡），顶部 12 DIP 圆角、底部方角；这样它不会被看成又一段对话流。Plan 区保持原来的无容器列表。
- `session_info_update.title` → 标题显示在顶部会话栏和侧栏会话项。收到后清洗（去附件路径、限 15 个 rune）并立即写 `sessions.json`；pi-acp fork 在首次 prompt 用用户正文合成一条兜底标题，command-code 在首轮后生成标题，用户手动 rename 写入 `showName` 并始终优先。
- `usage_update` → composer 右侧的上下文环 + 百分比（有用量但四舍五入为 0 时显示 `<1%`）。pi-acp 在每个 `turn_end`、prompt 结束或压缩后发报告，每次报告同步写入 `sessions.json`；重启或 `session/load` 后先恢复上次的值。agent 不发时没有上下文数字；ACP 没有主动查询的方法。
- 计数的明细不再铺在输入框那一行：指针停在上下文环上时，环上方弹出一个 panel（`usageDetail`），每行一条、标签列对齐，依次是输入、缓存写入、缓存读取、输出、思考、会话合计、上下文用量、额度（费用）；agent 没报过的计数直接不显示，不画 0。`T(`Context usage: %s`)` 仍挂在 chip 上作无障碍描述。会话 token 用量优先使用 agent 自己在 `usage_update._meta.piAcp.sessionTokens` 里报告的权威 session 总量（pi-acp 从 pi `get_session_stats().tokens` 取得）：每个 `turn_end` / prompt 结束时**整体替换** `Chat.Tokens`，同时写入 `sessions.json` 的 `tokens`，composer 的上下文环显示 `2% · 3.2M`（上下文占比 · 会话 token 合计）。agent 不报告 session 总量时（Command Code/OpenCode/旧 bundle）退回累计：prompt 结果的 `usage` 解析为 `acp.PromptUsage`，每轮相加成 `acp.SessionUsage` 并落盘；两条路径不会重复相加。`in` 是未缓存输入，`cache read` / `cache write` 单列；三者相加即 pi `/session` 的 `Input`（`input + cacheRead + cacheWrite`）。`session/load` 不重放 token 报告，重启后用 `tokens` 存档恢复。`_meta` 的其它内容保留在 `acp.PromptResult`，不展示明细。
- 当前 command-code 和 vendored pi-acp fork（0.4.0 + usage 补丁）都会发 `usage_update` 并返回 prompt `usage`；上游 npm `@geohar/pi-acp@0.4.0` 没有这两处映射（见 [pi.md](pi.md#用量)）。

## 事件顺序与生命周期

- `internal/session.Start` 支持 `DeferUpdates`：`session/update` 先进缓冲区，UI 绑定 Session 后 `Activate` 再按顺序交付。
- 每个会话各自调用一次 `session.Start`；历史重放、退出和权限都以 `*session.Session` 指针归属到对应会话。
- `Info` 在 mutex 下更新；`config_option_update`、`current_mode_update`、`session_info_update` 同时写入 Info 和 UI。
- `Session.Close` 先尽力 `session/close`（1 秒），再关 stdin、SIGTERM/SIGKILL 进程组。
- `Session.ListSessions` / `Probe` 复用同一进程生命周期，不引入第二套 spawn 逻辑。

## 测试

```bash
go test ./... -race
go test ./internal/ui -run 'TestSessionConfig|TestSaved|TestDeleteSaved|TestDeleteOpen|TestCloseChat|TestSendImage|TestPasteImage|TestPasteText|TestImagePreview|Test.*Mention|TestSessionUsage|TestMultipleChats|TestBackgroundChat|TestPermissionFrom|TestCloseTab|TestFirstMessage|TestWorkspaceConversation|TestRename|TestGit|TestGitPanel|TestComposerHeight|TestRemoveWorkspace|TestRemovedWorkspace|TestAgentIcon|TestAgentBadges|TestDockBadge|TestBackgroundTurn|TestActiveChatIsUnread|TestUserMessage' -v
go test ./internal/archive -v
go test ./internal/git -v
go test ./internal/settings -v
go test ./internal/logs -v
go test ./internal/ui -run 'TestSettings|TestShutdownPersists|TestCorruptSettings|TestExplicitWorkspace|TestSessionWritesAgentLog' -v
ACP_REAL_COMMAND_CODE=1 go test ./internal/session -run '^TestRealCommandCode$' -v -count=1
```

`scripts/fake-agent.mjs` 支持 list/load/close、set_mode、set_config_option、图片计数、命令和计划事件。
