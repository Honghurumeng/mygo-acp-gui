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
| `model` | 否 | 子进程模型 pattern，默认继承父会话的 `provider/id` |

子进程命令：

```
pi --mode json -p --no-session -ne --tools <list> [--model provider/id] [--thinking <level>] "Task: <text>"
```

- `--no-session`：不落盘子会话；
- `-ne`：不加载扩展，切断递归（子进程里没有 `delegate`）；
- `cwd` 用父会话的 `ctx.cwd`；
- 进程归属：子进程**不** `detached`，留在 agent 自己的进程组里。GUI 退出、强制停止、以及 pi 自己异常退出（`waitLoop` 补发 `signalGroup`）都会整组清掉它，不会留下继续消耗 token 的孤儿子 pi；
- 取消：整组信号会打到 ACP agent 自身，所以取消改为遍历子孙 pid（`ps -A -o pid=,ppid=`）逐个 SIGTERM，5 秒后 SIGKILL；遍历到的 pid 会记下来，因为子进程一退出它们就被 init 收养、再遍历就找不到了。Windows 没有进程组与信号，直接用 `taskkill /pid <pid> /T /F` 杀掉整棵树；
- 结果：子进程最后一条助手文本 + 一行运行摘要（状态、耗时、轮次、工具调用数、涉及文件数、模型）。失败时附 stderr 尾部或 `errorMessage`。工具返回值超长按 40k 字符截断并注明；写入面板 `subagents:record` 的结果再按 8k 字符截断，只用于详情弹窗。
- 面板里的任务：`task` 最多带 8k 字符，避免把超长 prompt 重复写进每条 custom entry；工具调用本身仍保留完整任务。

默认工具集不含 `edit/write`：pi 的文件变更队列只在单进程内生效，父子并发写同一文件没有保护。需要写文件时由父代理在 `tools` 里显式开启。

## 流程信息如何到 GUI

pi-acp 未安装的情况下没有 `src/pi-extension.ts` 那个桥，所以扩展**不依赖** `subagents:*` 事件总线，直接 append 两类 custom entry：

| custom entry | 内容 | 时机 |
| --- | --- | --- |
| `acp:subagents` | `{id, type, description, status, task, provider?, model?, thinking?, parentTurn?, tokens?, inputTokens?, …}`，状态 `started` / `completed` / `failed` / `aborted` | 开始、结束；token 只在结束那条带 |
| `subagents:record` | `{id, type, description, status, task, result?, error?, startedAt, completedAt, provider?, model?, thinking?, parentTurn?, tokens?, …}` | 结束（供详情弹窗、耗时与用量） |

`provider` / `model` / `thinking` 是子进程实际使用的供应商、模型 id 和推理强度：`thinking` 取父会话的 `ctx.thinkingLevel`（子进程继承同一个 `--thinking`），模型优先取 `model` 参数，否则取父会话当前 `provider/model`，子进程 `message_end` 里报出真实模型时再覆盖。任一为空就不写进 entry。

`tokens` 是子进程整次运行的累计总量，其余是拆开的计数器；计数器只在大于 0 时写入，行上就只画有值的段。累计来自子进程 stdout 的每条 assistant `message_end` 的 `usage`（`totalTokens` 优先，回退 `input+output+cacheRead+cacheWrite`，与 pi-ai / pi-acp 的口径一致），但**只在结束那条 entry 里上报**——运行中的行不显示用量，避免因个别 provider 的 usage 延迟归零而跳动（工具卡片里的 `onUpdate` 仍逐条流式显示子代理文本）。pi-acp 的 `mergeSubagent` 对「后来的记录缺这个字段」做保留。

`parentTurn` 是派出该子代理的父代理回合，取值方式是 `ctx.sessionManager.getBranch()` 里 **user 消息的条数**：1 表示父会话的第 1 轮用户请求派出的。它不用 pi 的 `turn_start.turnIndex`，因为那个索引在每次 `agent_start` 归零、只数单次请求内的 LLM 轮，第一次派出永远是 1，跨会话恢复后也没有意义。分支读不到时省略该字段（行上不显示），不写 0。

子代理的 usage 仍不计入父会话，这里的数字只是面板展示，不改变 GUI footer 的成本统计。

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

托盘高度有上界：`agentSection` 把行列表放进 `mui.Scroll`，`agentListMaxHeight(windowHeight)` 取窗口高度的 28%，夹在 72px（至少两行）与 `agentListHeightCap`（240px，约六行）之间，滚动位置存在 `Chat.agentsScroll`。托盘用 `Shrink(0)` 挂在 composer 上方，不封顶的子代理一多就会把对话区挤到没有位置，尾部行也点不到。Plan 折叠区不封顶：计划一般很短，整段更好读。plan 更新时弹窗内容跟着刷新。pi-subagents 自己产生的记录没有 `task` 字段，弹窗回退到 `description`。`result`/`error` 在 pi-acp 里最多 8k 字符，`task` 最多 8k 字符；这是面板预览，不是完整记录。

## 给父模型 vs 给界面

- **父模型**只收到工具最终返回的文本（总结 + 摘要）。中间过程通过 `onUpdate` 流式显示在工具卡片里，不进父上下文。
- **界面**通过上面的 custom entry 得到粗粒度状态，以及详情弹窗里的任务和结果，**没有**子代理逐条消息/工具流。要做到 OpenCode 那种逐行归属，需要新的 custom entry 类型 + pi-acp 映射成 `subagent_update` / `session_message_chunk`，属于第二阶段。

## 已知限制

- 子会话的 usage 不计入父会话，GUI 的 token/成本会低估子代理开销。
- 子进程看不到父会话的 workspace roots（父进程的 `--append-system-prompt` 不会继承），任务描述要自带路径说明。
- `-ne` 同时让子进程失去用户的 MCP 和项目扩展；需要那些能力时应改回继承扩展并显式排除本扩展。
- 用户若已安装 `pi-subagents`，两套能力并存：工具名不同不冲突，面板条目按 `gui-` / 对方 id 区分。
- 扩展依赖 `pi.registerTool`、`pi.appendEntry`、`ctx.model`、`ctx.thinkingLevel`；旧版 pi 缺少 `appendEntry` 时只在工具结果上降级，面板为空。旧版 pi 若没有 `get_entries`，重载/休眠唤醒后仍无法回放历史里的 Agents 与 Plan。
- Windows 无进程组：退出清理依赖 `taskkill /T` 的 ppid 链，agent 已经退出后再清理就找不到子代理，这一条与 pi 自己的工具进程同源，属于平台限制。

## 测试

- 单元测试（`internal/agent/piextension_test.go`）：安装路径、`PI_CODING_AGENT_DIR` 覆盖、幂等（mtime 不变）、拒绝覆盖非本应用文件、清理旧命名与临时文件、单文件自包含与 `PI_ACP` 门禁、子进程留在 agent 进程组（`detached: false`）且取消走子孙遍历。
- 加载冒烟：`PI_ACP=1 pi -ne -e <file> --mode rpc < /dev/null`，要求退出码 0 且 stderr 为空。
- pi-acp 组件测试（`pi-acp-main/test/component/session-load-subagents.test.ts`）：`session/load` 只恢复当前分支的子代理与计划、忽略历史里的 clear、丢弃旁支条目、把只有 started 的子代理恢复成 `aborted`，且 `get_entries` 失败时加载会话不受影响。
- 单元测试（`internal/ui/plan_test.go`）：`TestAgentRowShowsProviderModelAndThinking` 钉住行内的 `provider/model·thinking`、`turn N`、`M tok` 与 hover 后的 token 明细 tooltip，`TestAgentRowCountsUpWhileRunning` 断言运行中自动走表并在结束后换成 `durationMs`，`TestTrackAgentStarts` / `TestPlanAgentModelLabel` / `TestPlanAgentMetaOrder` 覆盖计时表与尾巴字段；`TestAgentsTrayCapsItsHeightAndScrolls` 断言两个子代理不出现滚动、24 个时托盘不高于封顶 + 外壳内边距，且滚轮能把尾部行滚到窗口内；`TestAgentListMaxHeight` 钉住上限/下限。
- GUI 手工验证：让父代理派一个只读任务，Agents 行应从 started 变为 completed，行内不出现结果预览；派完后重新打开该会话（或等 15 分钟休眠后再发一条），Agents 列表与详情应原样恢复；点击该行，弹窗应显示发送的任务和返回结果，运行中显示占位文案，结束后无需重开即可刷新；取消父回合时子进程应立即退出（含它的 bash 后代）。退出清理：派一个跑得久的子代理后直接退出应用（或 `kill -TERM` agent 进程组），`ps` 里不应再有子 pi 及其 `sleep`/`bash` 后代。单个回合派 10 个以上子代理时，托盘应停在封顶高度并可以滚轮滚动，对话区不被挤掉。
