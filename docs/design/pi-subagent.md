# pi 子代理（GUI 内置扩展）

## 目标与结论

父代理通过 `acp_gui_delegate` 工具把一个自包含任务交给隔离子代理，子代理完成后只回一段总结；GUI 的 Agents 折叠区每行显示 `[N] 任务名`（N 是派出它的父代理回合，例如 `[3] audit docs`）、状态、耗时（运行中实时递增）、子代理完成后的 token 总数与该子代理的 `provider/model·推理强度`（例如 `deepseek·max`），token 尾段的 tooltip 给出输入/缓存读取/输出明细；点击该行弹出详情，展示发送给子代理的完整任务和子代理返回的结果/错误。

实现方式是 GUI 在发现流程开始时把内置扩展写到 pi 的用户扩展目录，pi 正常发现并加载它。**扩展不通过 `-e` 注入，也不改 pi-acp 的启动参数**；vendored pi-acp fork 只把 custom entry 里的 `task` 等字段透传到 ACP plan 的 `_meta`（见 [pi-fork.md](pi-fork.md)）。

## 为什么写扩展目录而不是 tmp + `-e`

- vendored pi-acp 的启动参数是硬编码的（`pi-acp-main/src/pi-rpc/process.ts` 的 `args` 只有 `--mode rpc --no-themes` 加按需参数），没有透传入口；走 `-e` 必须给 pi-acp 打补丁并重打 bundle。
- 自动发现目录零补丁、可被 `/reload`、崩溃不留临时文件、用户可打开审计。
- 代价是持久修改用户配置，所以安装逻辑必须可重复、可解释、可退出：
  - 文件名带 `acp-gui-subagent` 前缀，避免和用户扩展重名；
  - 文件头有 `managed by ACP GUI` 标记；
  - 同目录原子写（临时文件 + rename），内容相同不重写；
  - 只清理带同一标记的旧命名文件，绝不覆盖或删除用户的同名文件；
  - 目录不可写等错误只写 pi 的 agent 日志，不阻塞发现。

## 安装位置

```
<agent-dir>/extensions/acp-gui-subagent.ts
```

`<agent-dir>` 的解析顺序与 pi 一致：

1. 登录 shell 环境里的 `PI_CODING_AGENT_DIR`（必须是绝对路径）；
2. 登录 shell 的 `HOME` 下的 `.pi/agent`；
3. 最后才退回 `os.UserHomeDir()`。

使用登录 shell 的 `HOME` 而不是应用自身进程的，是为了和 pi 实际看到的目录一致；测试也因此不会写到真实主目录。

安装发生在 `App.discover` 解析完环境、探测任何 agent 之前（`internal/ui/session.go`），只有找到 `pi` 时才写。发现可能因设置变化重复执行，写入是幂等的。

## 门禁：只在该应用的 ACP 链路里生效

pi-acp 启动 pi 时注入 `PI_ACP=1`（`process.ts`），扩展在工厂函数最前面检查：

```ts
if (process.env.PI_ACP !== "1") return;
```

因此用户终端里直接运行的 pi 不会注册这个工具，也不会出现同名冲突。

## 工具行为

`acp_gui_delegate` 参数：

| 参数 | 必填 | 说明 |
| --- | --- | --- |
| `task` | 是 | 完整任务：目标、范围、约束、完成标准。子进程看不到父会话上下文 |
| `title` | 否 | Agents 面板里的短标签，默认取任务首行 |
| `tools` | 否 | 子进程工具子集，默认 `read,grep,find,ls,bash`；白名单另含 `edit,write` |
| `model` | 否 | 子进程模型 pattern；默认继承父会话的 `provider/id`，但 composer 里钉住子代理模型/推理强度时以那个选择为准（见下文「子代理模型选择器」） |
| `resume` | 否 | 续跑某次运行：传那次结果里的 id（`gui-<uuid>` 或 `gui-<uuid>.rN`）。子进程用 `--session` 打开原会话，`task` 变成下一句指令 |

子进程命令：

```
pi --mode json -p -ne --tools <list> [--model provider/id] [--thinking <level>] \
   --session-dir <userData>/subagents/<父会话 ID> --session-id gui-<uuid> "Task: <text>"
```

续跑把 `--session-id` 换成 `--session gui-<uuid>`，其余参数原样重传。

- `--session-dir` + `--session-id`：子会话落盘在 `<userData>/subagents/<父会话 ID>/`，父会话 ID 取自 `ctx.sessionManager.getSessionId()`（不是 chat id，重启后仍能对上）。这些会话不在 pi 默认的 sessions 目录里，所以不会出现在侧栏会话列表；同时保留完整历史与工具结果，可以用 `--session` 续跑。
- `PI_ACP_SUBAGENT_HOME` 由 Connect 追加进 `LaunchSpec.Env`（和 `PI_ACP_SUBAGENT_STATE` 同一处）；`ui.Options.DataDir` 为空时没有这个变量，扩展退回 `--no-session`，子代理不可续跑。
- `-ne`：不加载扩展，切断递归（子进程里没有 `delegate`）；
- `cwd` 用父会话的 `ctx.cwd`；
- 进程归属：子进程**不** `detached`，留在 agent 自己的进程组里。GUI 退出、强制停止、以及 pi 自己异常退出（`waitLoop` 补发 `signalGroup`）都会整组清掉它，不会留下继续消耗 token 的孤儿子 pi；
- 取消：整组信号会打到 ACP agent 自身，所以取消改为遍历子孙 pid（`ps -A -o pid=,ppid=`）逐个 SIGTERM，5 秒后 SIGKILL；遍历到的 pid 会记下来，因为子进程一退出它们就被 init 收养、再遍历就找不到了。Windows 没有进程组与信号，直接用 `taskkill /pid <pid> /T /F` 杀掉整棵树；
- 结果：子进程最后一条助手文本 + 一行运行摘要（状态、耗时、轮次、工具调用数、涉及文件数、模型）。失败时附 stderr 尾部或 `errorMessage`。结果**不截断**：父模型收到全文，写入面板 `subagents:record` 的也是同一份全文，详情弹窗显示的内容与父模型看到的一致（只有 `onUpdate` 的运行中进度文本仍按 2k 截断，见下）。
- 面板里的任务：`task` 与工具调用一样是全文。同一段 prompt 会因此在 `acp:subagents`、`subagents:record` 两条 custom entry 和 pi-acp 的 `_meta` 里各存一份，超长 prompt 会让会话文件变大；这是为了弹窗能显示完整任务而选定的取舍。
- 不截断的代价：全文同时进父上下文、`subagents:record` 和 pi-acp 的 `_meta.piAcp.subagent`，而 plan 更新会把整个 fleet 重发一次（每次子代理生命周期变化一次），所以一个几百 KB 的结果（或任务）会在后续几次 plan 更新里反复穿越 RPC。父会话里的工具卡片仍受自己的显示上限影响（`toolTextLimit`，256 KiB，只影响绘制，不影响父模型收到的文本）。

默认工具集不含 `edit/write`：pi 的文件变更队列只在单进程内生效，父子并发写同一文件没有保护。需要写文件时由父代理在 `tools` 里显式开启。

续跑入口：失败/中断的结果多一行 `Resume: acp_gui_delegate({"resume":"…"})`，`details.resume` / `details.sessionId` 也给父代理；完成的运行同样能续跑，只是不主动提示。

## 中断与续跑

目标：取消、供应商抖动或进程被杀之后，不重跑已经完成的工具调用。

- **自动续跑**在同一个工具调用里完成：子进程失败后，如果它的会话文件存在、用户没有点停止、失败原因不像配置/配额问题（`insufficient|quota|credit|401|403|unauthorized|invalid api key|no such model`），扩展用 `--session` 在同一子会话上再发一次「继续」指令；最多一轮（`MAX_RESUME_ATTEMPTS = 1`）。面板始终是一行，token 是各次运行的合计。
- **手动续跑**走 `resume` 参数；扩展解析出父级子会话 id 与第 N 次运行后 `--session` 续上，`task` 是这次要它做的事。
- **记账按运行分 id**：续跑用 `gui-<uuid>.rN` 作为记录 id（共享同一个 pi 子会话），所以 pi-acp 的 plan 合并、GUI 的用量去重各记一行。描述不带英文后缀：行标题由 GUI 从 id 解析出运行次数，按当前语言追加续跑次数（`Tf("· run %d")`，即 `· 第 2 次`，见 `planAgentAttempt` / `planAgentRowTitle`）。复用同一个 id 会让 `recordSubagentUsages` 把后续 token 当重复丢掉。
- **一致性**：pi 收到 SIGTERM 会先把正在跑的工具结果写成 `Command aborted` 再退出，所以取消/退出后的会话文件可以直接 `--session` 打开；实测手写的悬空 tool call 也能恢复。
- **磁盘**：`<userData>/subagents/` 只有文本与工具结果，随会话增长；应用启动时清掉已删除会话与无主目录（`pruneSubagentSessions`，见「已知限制」）。
- **限制**：`resume` 只认本应用数据目录、同一父会话下的子代理；续跑需要重传原来的 `tools`，否则子进程按默认工具集跑。

### 面板里的「继续」按钮

ACP 只有 `session/prompt`，客户端无法调用扩展工具，所以按钮不走 prompt（那会花掉一个父回合，还得靠模型配合），而是复用「状态文件」那条链路：

- 详情弹窗底部多一个 `Continue subagent`（i18n）按钮，只在子代理以非完成状态（失败/取消/停止）结束、会话在线（`chat.live()`）、且会话有状态文件路径时可点；完成的子代理没有按钮（没有指令可续，恢复不值当），会话关闭时禁用并说明原因。
- 点下去写 `<state 目录>/chat-<id>-resume.json`（原子写，`internal/ui/subagentresume.go`）：`{id, attempt, title}`。`attempt` 取当前行 id 的 `.rN` + 1。
- 扩展在每个 pi 进程的 `session_start` 后起一个 1 秒轮询（`RESUME_POLL_MS`），`session_shutdown` 停掉；读到请求就删文件、用 `--session` 续跑同一个子会话，再 `appendEntry` 写 `acp:subagents` / `subagents:record`。于是面板多一行 `.rN`，历史也会在 `session/load` 时回放。
- 同一子会话同时只跑一个（`runningSessions`）；两次快速点击用 `getBranch()` 里已有的 `.rN` 修正 attempt，不会撞 id。
- 工具集：按钮不提供工具选择，沿用默认只读集（`DEFAULT_TOOLS`）；要写文件的续跑让父代理用 `resume` + `tools`。
- 取消：这条链路不经过父回合，`session/cancel` 打不到它；要停就 Force stop 会话（进程组清理会带走子进程）。
- 会话休眠/关闭后扩展进程不在了，按钮不可用；先唤醒会话（发一条消息，或用父代理续跑）再点。

## 子代理模型选择器（composer chip）

目标：用户能像选父会话模型一样，直接决定子代理跑在哪个模型、哪个推理强度上，不必靠父代理在 `model` 参数里挑。

**界面**：agent 是 pi 时，composer 动作行多一个 chip（`internal/ui/subagentmodel.go` 的 `subagentModelChip`），放在右侧控件组里、父模型 chip 左边（`用量 · 子代理模型 · 父模型 · Send`），窄窗口由这一组整体换行；其他 agent 不安装这个工具，所以不显示。

- 文案 `Subagent: inherit` / `Subagent: provider/model` / `Subagent: provider/model · high`，tooltip 说明它影响 `acp_gui_delegate` 启动的子 pi；无障碍名是 `Subagent model: …`。
- 面板和父模型面板同样是多列，但只有 **Provider / Model / Thinking** 三列，没有 Agent 列：子代理固定跑同一个 pi，应用也没有“给子代理换 agent”的能力。provider 只管浏览分组：点它会把该列的 ✓ 移到它上面（`Inherit parent` 的 ✓ 随之消失），Model 列换成这个 provider 的模型，但 chip 不变——真正钉住的是模型和强度。面板保持打开，可以一次点完三列。
- Provider 列首项 `Inherit parent` 是清除：模型和推理强度一起回到继承（同时清掉浏览中的 provider）。Thinking 列首项 `Inherit parent thinking` 只清强度、保留已钉住的模型，所以“同模型、更强推理”也是合法组合（chip 显示 `Subagent: inherit · high`）。
- 模型列表来源和父模型 chip 相同：已连接会话的 `configOptions`，草稿则用发现阶段的缓存（`chatConfigOptions`），打开面板时按既有节流重读一次，登录或升级后新增的模型会跟上。子进程和父进程是同一个 pi、同一份凭据，所以父会话的模型列表就是子进程能用的全集。
- Thinking 列跟着**子代理的模型**走，不是父模型：钉住的模型等于父模型当前值时用会话返回的实时档位，否则用启动扫描存进 `<data>/model-config.json` 的该模型快照（`configOptionsForModel`），从没扫到时显示 `No thinking options`，只能继承。换模型时如果新模型没有当前档位就自动清掉（`keepSubagentThinking`），避免 chip 显示一个子进程实际不会用的档位；pi 侧本来就按 `clampThinkingLevel` 兜底，这里只是让显示不撒谎。
- 选择立即生效、不重启 agent：写文件后下一次工具调用就读到新值。运行中改选择是合法的，托盘里已完成的行仍显示各自实际用过的模型与强度。

**传递方式**：扩展在 `~/.pi/agent/extensions/` 里，pi-acp 不接受透传参数，ACP 也没有 GUI → 扩展的通道，所以用一个状态文件 + 环境变量：

1. Connect 时（`internal/ui/session.go`）把 `<temp>/acp-gui-subagent-*/chat-<chatID>.json` 写一份，并把 `PI_ACP_SUBAGENT_STATE=<path>` 追加进本会话 pi 进程的 `LaunchSpec.Env`（复制切片，不改发现缓存的 spec）。
2. pi-acp 用 `{...process.env, PI_ACP: '1'}` 启动 pi（`src/pi-rpc/process.ts`），环境变量自然继承到跑扩展的那一层。
3. 扩展在每次 `execute` 里读这个文件（`pinnedState()`，上限 4k 字符），读到 `{"model":"provider/id","thinking":"high"}` 就把有值的字段用作 `--model` / `--thinking`（两半可以只写一个）。

文件按会话隔离（每个 chat 一个路径），所以两个 pi 会话可以同时用不同的子代理模型；OpenCode 那种共享进程不涉及（pi 每会话独立进程）。

**优先级**：模型是 composer 选择 > 工具 `model` 参数 > 父会话当前 `provider/id`；推理强度是 composer 选择 > 父会话的 `ctx.thinkingLevel`。composer 的选择是用户的成本/质量设置，允许模型自己覆盖会让它变得不可靠，所以钉住时工具参数被忽略（工具描述里也写明了）。两半独立继承，可以只钉模型、只钉强度，或都钉。

**生命周期与失败处理**：

- 状态文件只是运行时数据，目录用 `os.MkdirTemp` 建一次，应用退出时整目录删除，关闭标签时删掉自己的文件；选择本身存在 `settings.json` 的 `lastSelections.pi.subagentModel` / `subagentThinking`（见 `docs/design/features.md` 的持久化段落），重启后新草稿沿用它。
- 写入是同目录临时文件 + rename，工具调用不会读到半个 JSON；文件缺失、内容损坏、超过上限或环境变量不存在都按「继承父模型」处理，所以终端里的 pi、旧版本、临时目录不可写都不会坏掉功能，只是没有钉住。
- 钉住的模型如果已被移除（取消订阅、改配置），GUI 不自动换模型也不清除选择：子进程的 `--model` 会失败，错误出现在 Agents 行与详情弹窗里，重新选一个即可。只在列表里才生效会让“先选好、后登录”这类用法静默失效。
- 写失败只写 pi 的 agent 日志（`[subagent] …`），不阻塞连接。
- 切换 agent 时 `clearDraftConfig` 清掉内存里的选择，再由新 agent 的上次选择填回；非 pi 的 agent 不会写入这个字段。

**测试**：`internal/ui/subagentmodel_test.go` 覆盖 chip 只对 pi 出现、三列都存在、点 provider 后 ✓ 与 Model 列一起移动且不产生钉住选择、选模型后 Thinking 列换成该模型的档位、选强度后 `Chat.SubagentModel`/`SubagentThinking` / `settings` 选择 / 状态文件三处一致、`Inherit parent thinking` 只清强度、`Inherit parent` 清空并删文件、两个会话拿到不同路径且互不串值、关闭会话删文件；`TestConnectPassesSubagentStateToTheAgent` 用一个把 `env` 写到文件的 shell 假 agent，断言 Connect 后的进程环境里真的有 `PI_ACP_SUBAGENT_STATE=<path>`（不是只写了文件）；`internal/agent/piextension_test.go` 的 `TestWritePiSubagentState` 钉住原子写入与空值删除，安装测试还检查扩展源码里仍有 `PI_ACP_SUBAGENT_STATE` 与 `pinnedState()`。

## 流程信息如何到 GUI

pi-acp 未安装的情况下没有 `src/pi-extension.ts` 那个桥，所以扩展**不依赖** `subagents:*` 事件总线，直接 append 两类 custom entry：

| custom entry | 内容 | 时机 |
| --- | --- | --- |
| `acp:subagents` | `{id, type, description, status, task, provider?, model?, thinking?, parentTurn?, tokens?, inputTokens?, …}`，状态 `started` / `completed` / `failed` / `aborted` | 开始、结束；token 只在结束那条带 |
| `subagents:record` | `{id, type, description, status, task, result?, error?, startedAt, completedAt, provider?, model?, thinking?, parentTurn?, tokens?, …}` | 结束（供详情弹窗、耗时与用量） |

`provider` / `model` / `thinking` 是子进程实际使用的供应商、模型 id 和推理强度：模型取 composer 里钉住的选择，没有时取 `model` 参数，再退回父会话当前 `provider/model`；`thinking` 取 composer 钉住的强度，没有时继承父会话的 `ctx.thinkingLevel`（这时子进程和父进程用同一个 `--thinking`）。子进程 `message_end` 里报出真实模型时再覆盖，任一为空就不写进 entry。

`tokens` 是子进程整次运行的累计总量，其余是拆开的计数器；计数器只在大于 0 时写入，行上就只画有值的段。累计来自子进程 stdout 的每条 assistant `message_end` 的 `usage`（`totalTokens` 优先，回退 `input+output+cacheRead+cacheWrite`，与 pi-ai / pi-acp 的口径一致），但**只在结束那条 entry 里上报**——运行中的行不显示用量，避免因个别 provider 的 usage 延迟归零而跳动（工具卡片里的 `onUpdate` 仍逐条流式显示子代理文本）。pi-acp 的 `mergeSubagent` 对「后来的记录缺这个字段」做保留。

`parentTurn` 是派出该子代理的父代理回合，取值方式是 `ctx.sessionManager.getBranch()` 里 **user 消息的条数**：1 表示父会话的第 1 轮用户请求派出的。它不用 pi 的 `turn_start.turnIndex`，因为那个索引在每次 `agent_start` 归零、只数单次请求内的 LLM 轮，第一次派出永远是 1，跨会话恢复后也没有意义。分支读不到时省略该字段（行上不显示），不写 0。

子代理的 usage 不属于父会话的 `userTurns`，但**现在会落盘**：终态的那次 `plan` 更新到达时，
`internal/ui/archive.go` 的 `recordSubagentUsages` 把这一行写进 `sessions.json` 的 `subagents[]`
（`{id, parentTurn, model, status, startedAt, durationMs, tokens}`）。因此面板按子代理自己的
`provider/model` 统计，价钱和分组规则不变，数字会自动并进同名模型那一行；它是 `usage.Entry.Subagent`，
只加 `Tokens.SubagentRuns` 不加 `Turns`，所以子代理不会被当成用户回合。

- 幂等靠 producer 的 `id`（`gui-<uuid>`）：同一份计划更新实时到一次、`session/load` 回放历史时再到一次，
  按 id 去重后只记一次。
- 日期：plan 更新只有 `durationMs`、没有绝对开始时间，所以 `startedAt` 按 `parentTurn` 对应回合的本地
  `sentAt` → 本机记录的启动时刻（`Chat.agentStarts`）→ 当前时刻的顺序取值。恢复一个在应用外跑过的会话时，
  回放出来的终态行会补记上去，日期就落在父回合发送那天。
- 只有真结束的行才有 token（运行中的行不报用量），所以运行中不会写半条记录；没有 `id` 的旧 producer
  无法去重，就不记。

pi-acp 的 `handleSubagentEntry`（`src/acp/session.ts`）无条件解析这两个类型，合成 ACP `plan`，条目带 `_meta.piAcp.section = "agents"` 与 `_meta.piAcp.subagent = {id, description, task?, result?, error?, durationMs?, provider?, model?, thinking?, parentTurn?, tokens?, inputTokens?, outputTokens?, cacheReadTokens?, cacheWriteTokens?}`；GUI 的 `internal/ui/app.go` 已按 section 拆出 Agents 折叠区。id 统一带 `gui-` 前缀，避免和 pi-subagents 的记录合并错乱。这些字段由 fork 的 `src/acp/subagent-plan.ts` 转发，改字段要同时重打 bundle。

pi-acp 给每条 Agents 条目拼的 `[type] label` 只在 `Content` 里；GUI 渲染时 `planAgentTitle` 去掉通用的 `[subagent]` 标签（面板本身就是子代理列表，标签只是重复），pi-subagents 的 `[Explore]` / `[Plan]` 之类有信息量的类型保留。端到端改文案需要重打 pi-acp bundle，所以不在 fork 里改。

## 重载 / 休眠后的恢复

custom entry 会随 pi 的 JSONL 会话文件持久化，但 pi 的 `session/load` 只重放消息，不会再发 `entry_appended`。不额外处理时，打开存档会话、休眠后再次发送（都会走 `session/load`），GUI 的 `resetConversation` 会先清空 `Chat.Plan`，Agents 面板就空了。

vendored pi-acp 在 `restoreSession` 里额外调用 pi 的 `get_entries`（`src/acp/session.ts` 的 `hydrateFromHistory`）：

- 只取当前分支：从返回的 `leafId` 沿 `parentId` 回溯，fork/编辑后留下的旁支不会把废弃的子代理带回来；拿不到 leaf 时退回文件顺序。
- 只回放 `acp:subagents` / `subagents:record` / `acp:plan`，合并规则与实时一致（`mergeSubagent` 保持单调、字段不丢），最后只发一次 `plan`，不是每条 entry 发一次。
- **跳过 `{clear:true}` / `{op:'clear'}`**：两个 producer 都在 `session_shutdown` 追加 clear，休眠/关闭进程也会把它写进会话文件；回放它会把刚恢复的列表清空。clear 只对实时会话生效。
- 历史里只有 `started`、没有最终 record 的子代理（旧进程被休眠/退出杀掉）恢复成 `aborted`，行显示 `Cancelled` / `(aborted)`，不会变成永远在跑的僵尸行，也不会从重连时刻重新计时。
- `get_entries` 不可用（旧版 pi）或调用失败时静默跳过，不阻塞会话恢复，只是没有 Agents/Plan 历史。

所以打开存档会话和休眠唤醒都能恢复 Agents 列表与计划；详情弹窗里的 `task` / `result` 也来自这些 entry。`get_entries` 会返回全部 entry（含消息）和当前 `leafId`，适配器再按 `parentId` 过滤出当前分支；这属于一次性的加载期开销。

GUI 侧：`internal/session/events.go` 把 `subagent` 解析成 `PlanAgent`；Agents 行的标题是 `planAgentRowTitle` 拼的 `[N] 任务名`（回合放行首，尾巴是窄托盘先截断的一段；没有 `parentTurn` 时只画任务名），行里只画状态和一条尾巴，尾巴按 `formatElapsed · M tok · provider/model·thinking` 拼接，hover 用 `t.SurfaceHover`（托盘底是 `t.Surface`）。行上只放 token 总数，`planAgentTokenTooltip` 把 `in / cache read / cache write / out` 拼成 tooltip 挂在同一段尾巴上；只有总数没有计数器（旧 producer）时不加 tooltip，避免一排 0。推理强度跟模型名用 `·` 相连（`deepseek·max`），只有强度没有模型时才退回旧的 `Thinking <level>` 独立标签。点击后 `internal/ui/subagentdetail.go` 按 id（旧条目退化为 content）找到当前 plan entry，弹窗显示 `task` 与 `result`/`error`。

行内耗时：plan 更新本身不带开始时间，`trackAgentStarts` 在每条 `plan` 到达时给刚进入 `in_progress` 的 id 打一个本机时间戳（同一个 id 不重启计时，离开 fleet 或结束后清掉），行用 `c.Now()` 减去它显示实时耗时，并在运行时 `c.After(agentElapsedTick(...))` 主动要求下一帧（10 秒内 100ms，之后 1s），所以没有事件也会自己走表。producer 报出 `durationMs` 后改用最终值，比如 `2.3s`；排队中的 `pending` 行不打表。跨会话恢复的 plan 都是终态（未完成的会在回放时改成 `aborted`），不会从重连时刻重新计时；有 producer 的 `durationMs` 就显示最终耗时，否则只显示状态、父回合、token 与模型。token 只在子代理结束后出现，运行中的行只有耗时、父回合和模型。

托盘高度有上界：`agentSection` 把行列表放进 `mui.Scroll`，`agentListMaxHeight(windowHeight)` 取窗口高度的 28%，夹在 72px（至少两行）与 `agentListHeightCap`（240px，约六行）之间，滚动位置存在 `Chat.agentsScroll`。托盘用 `Shrink(0)` 挂在 composer 上方，不封顶的子代理一多就会把对话区挤到没有位置，尾部行也点不到。Plan 折叠区不封顶：计划一般很短，整段更好读。plan 更新时弹窗内容跟着刷新。pi-subagents 自己产生的记录没有 `task` 字段，弹窗回退到 `description`。`task`/`result`/`error` 不设上限：pi-acp 原样放行，扩展写记录时也不截断，弹窗看到的就是原文。

## 给父模型 vs 给界面

- **父模型**只收到工具最终返回的文本（结果全文 + 摘要），`details` 只有元数据；中间过程通过 `onUpdate` 流式显示在工具卡片里，不进父上下文，只有那段进度文本仍是 2k 预览。
- **界面**通过上面的 custom entry 得到粗粒度状态，以及详情弹窗里的任务和结果，**没有**子代理逐条消息/工具流。要做到 OpenCode 那种逐行归属，需要新的 custom entry 类型 + pi-acp 映射成 `subagent_update` / `session_message_chunk`，属于第二阶段。

## 已知限制

- **用量**：子代理的 token 已按自己的模型记进 `sessions.json` 的 `subagents[]` 并进用量面板（见
  [usage.md](usage.md)），但那份记录只有结束时上报的总数与分项，**没有**子代理逐条消息的成本、也没有
  父回合时的实时成本；父回合的 composer 成本数字仍只算父会话自己。
- **子会话清理**：启动时（`New` → `pruneSubagentSessions`）扫 `<userData>/subagents/`，只保留 archive 里 `Show` 的会话目录；删除的会话和别处来的残留目录在认领不到且超过 `subagentDirTTL`（7 天）后删除。TTL 保护“刚连上还没进 archive”的会话。要立即释放就手工删目录（之后 `resume` 会明确报错，不会静默重跑）。
- 子进程看不到父会话的 workspace roots（父进程的 `--append-system-prompt` 不会继承），任务描述要自带路径说明。
- `-ne` 同时让子进程失去用户的 MCP 和项目扩展；需要那些能力时应改回继承扩展并显式排除本扩展。
- 用户若已安装 `pi-subagents`，两套能力并存：工具名不同不冲突，面板条目按 `gui-` / 对方 id 区分。
- 扩展依赖 `pi.registerTool`、`pi.appendEntry`、`ctx.model`、`ctx.thinkingLevel`；旧版 pi 缺少 `appendEntry` 时只在工具结果上降级，面板为空。旧版 pi 若没有 `get_entries`，重载/休眠唤醒后仍无法回放历史里的 Agents 与 Plan。
- Windows 无进程组：退出清理依赖 `taskkill /T` 的 ppid 链，agent 已经退出后再清理就找不到子代理，这一条与 pi 自己的工具进程同源，属于平台限制。

## 测试

- 单元测试（`internal/agent/piextension_test.go`）：安装路径、`PI_CODING_AGENT_DIR` 覆盖、幂等（mtime 不变）、拒绝覆盖非本应用文件、清理旧命名与临时文件、单文件自包含与 `PI_ACP` 门禁、子进程留在 agent 进程组（`detached: false`）且取消走子孙遍历，并检查源码里仍有 `PI_ACP_SUBAGENT_HOME`、`parseResumeId`、`MAX_RESUME_ATTEMPTS`、`--session-dir` 与 `--no-session` 两条分支。
- 加载冒烟：`PI_ACP=1 pi -ne -e <file> --mode rpc < /dev/null`，要求退出码 0 且 stderr 为空。
- pi-acp 组件测试（`pi-acp-main/test/component/session-load-subagents.test.ts`）：`session/load` 只恢复当前分支的子代理与计划、忽略历史里的 clear、丢弃旁支条目、把只有 started 的子代理恢复成 `aborted`，且 `get_entries` 失败时加载会话不受影响。
- 单元测试（`internal/ui/plan_test.go`）：`TestAgentRowShowsProviderModelAndThinking` 钉住行内的 `provider/model·thinking`、`turn N`、`M tok` 与 hover 后的 token 明细 tooltip，`TestAgentRowCountsUpWhileRunning` 断言运行中自动走表并在结束后换成 `durationMs`，`TestTrackAgentStarts` / `TestPlanAgentModelLabel` / `TestPlanAgentMetaOrder` 覆盖计时表与尾巴字段；`TestAgentsTrayCapsItsHeightAndScrolls` 断言两个子代理不出现滚动、24 个时托盘不高于封顶 + 外壳内边距，且滚轮能把尾部行滚到窗口内；`TestAgentListMaxHeight` 钉住上限/下限。
- 用量落盘（`internal/ui/subagentusage_test.go`）：`TestSubagentUsageIsRecordedOnce` 发一条终态 plan，断言 `sessions.json` 的 `subagents[]` 恰好一行、`model` 是 `provider/model`（不带 `·thinking`）、tokens 与日期（父回合的 `sentAt`）正确，再发同一条仍然只有一行，且该会话的 `userTurns[].tokens` 没有被写；`TestSubagentUsageSkipsRunningAndUnidentifiedRuns` 断言运行中不记、无 `id` 不记、日期回退本机启动时刻。面板侧 `internal/ui/usagepanel_test.go` 的 `TestUsageCountsArchivedSubagents` 断言汇总尾段与选中行的 `Subagents` 明细；`internal/usage` 的 `TestAggregateCountsSubagentRuns` 与 `internal/archive` 的 `TestCleanSubagents` 钉住折叠与清洗规则。
- 续跑请求与清理：`internal/ui/subagentresume_test.go` 钉住请求文档（`{id, attempt, title}`）、首跑续跑为第 2 次、原子写不留临时文件、关闭的会话拒绝请求，以及详情弹窗只在非完成状态的行上出现按钮、点击后写请求并关闭弹窗；`internal/ui/subagentprune_test.go` 断言保留可见会话目录，删除已删会话、无主目录和未过期目录的取舍。
- GUI 手工验证：让父代理派一个只读任务，Agents 行应从 started 变为 completed，行内不出现结果预览；派完后重新打开该会话（或等 15 分钟休眠后再发一条），Agents 列表与详情应原样恢复；点击该行，弹窗应显示发送的任务和返回结果，运行中显示占位文案，结束后无需重开即可刷新；取消父回合时子进程应立即退出（含它的 bash 后代）。退出清理：派一个跑得久的子代理后直接退出应用（或 `kill -TERM` agent 进程组），`ps` 里不应再有子 pi 及其 `sleep`/`bash` 后代。单个回合派 10 个以上子代理时，托盘应停在封顶高度并可以滚轮滚动，对话区不被挤掉。续跑：`<userData>/subagents/<父会话 ID>/` 应出现 `…_gui-<uuid>.jsonl`；对一个失败的结果调用 `resume`（或让父代理按 `Resume:` 行续跑），只追加同一个文件、不新建子代理，`sessions.json` 里两次运行各有一行 token。面板按钮：打开失败行的详情点 `Continue subagent`，约一秒后出现 `· 第 2 次` 的新行；重复点击不会撞 id；Force stop 后子进程消失。清理：删掉一个旧会话（或把它的目录 mtime 改到 8 天前）后重启应用，无主目录消失。
