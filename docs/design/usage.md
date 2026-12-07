# 用量统计

## 目标

按模型统计 token 用量和估算花费。同一个模型通过不同供应商接入时（如 `openrouter/anthropic/claude-sonnet-4` 与
`direct/anthropic/claude-sonnet-4`），默认合并成一行显示，也可以拆开分别查看；哪些模型算「同一个」由用户自定义，
每百万 token 的价格同样由用户填写。入口是侧栏左下角 `Settings` 上方的柱状图按钮，点击后打开面板。

统计完全本地：`<data>/usage.json`。不向 agent 或任何服务查询，离线、重启、agent 未安装时都能看。

## 数据来源：会话存档

**账本只有一个：`sessions.json`（`internal/archive`）。** `usage.json` 只存价格、分组和面板显示设置，不再存数字。

每个会话记录里的 `userTurns` 是应用自己按回合写的行，现在每行带两段用量信息：

```json
{"number": 3, "sentAt": "2026-01-02T08:31:00Z", "durationMs": 5120,
 "model": "openrouter/anthropic/claude-sonnet-4",
 "tokens": {"total": 2200, "input": 1200, "output": 100, "thought": 40, "cachedRead": 900}}
```

- `agentId` / `sessionId` 来自会话记录本身，`model` 是这一回合运行的模型（回合开始时快照进 `turnState.model`，
  中途切换模型、报告晚到也不会记错），`sentAt` 给出本地日期，`tokens` 是该回合 `session/prompt` 返回的 `usage`。
- 会话记录整体还有 `tokens`（会话累计）和 `usage`（最近上下文），它们继续只服务 composer 的上下文环和存档展示，
  **不进统计**：会话累计包含已经记过的回合，再加一遍就重复了。
- 因此面板的数字 = 「本应用看到的、带 usage 的回合」之和（再加上下文记下的子代理运行与一次性任务运行）之和，与会话存档完全一致；
  应用外（终端里跑 pi）产生的回合用量不在其中，但恢复会话时被回放出来的子代理会被补记。

### 子代理用量

被父代理派出的子代理（pi 的 `acp_gui_delegate`）也会烧 token。它的用量单独记在
`session.subagents[]`，理由和字段都在 [pi-subagent.md](pi-subagent.md)；这里只说它怎么进面板：

```json
{"id": "gui-3f2a…", "parentTurn": 3, "model": "openrouter/anthropic/claude-haiku-4.5",
 "status": "completed", "startedAt": "2026-01-02T08:31:05Z", "durationMs": 22000,
 "tokens": {"total": 4000, "input": 1000, "output": 500, "cachedRead": 2500}}
```

- 一条子代理不是一次用户回合：`userTurns[].number` 是可见用户消息的序号（从 1 开始），子代理没有这个语义；
  而且 `cleanUserTurns` 按 `number` 去重，塞进去会被同号的真实回合吃掉，或者反过来吃掉真实回合。
- 面板用 `usage.Tokens.SubagentRuns` 区分：子代理 entry（`usage.Entry.Subagent = true`）只增加
  `SubagentRuns` 和各项 token，**不增加 `Turns`**；用户回合照旧是 `Turns`。所以汇总行可以同时读到
  「12 turns · 3 subagents」。
- 子代理的模型是它自己实际跑的 `provider/model`（pi 报的值），因此它的数字会自动并进同名模型那一行，
  价目和分组规则完全不需要改。

写入点（`internal/ui/archive.go`）：

| 时机 | 函数 | 写入内容 |
|---|---|---|
| 发送 prompt | `recordUserTurnSent` | `userTurns[].number/sentAt` |
| 回合结束 | `recordUserTurnUsage` | `userTurns[].model/tokens` |
| 回合结束 | `recordUserTurnDuration` | `userTurns[].durationMs` |
| 子代理终态（plan 更新） | `recordSubagentUsages` | `subagents[]` |
| 一次性任务成功 | `recordOneOff` | 顶层 `oneOffs[]` |
| `usage_update` | `setArchivedUsage` | 会话级 `usage` / `tokens` / `model` |

子代理行的幂等键是 producer 的 `id`：同一份计划更新会实时到达一次、`session/load` 回放历史时再到达一次，
按 id 去重后只记一次。`startedAt` 的日期按顺序取：`parentTurn` 对应回合的本地 `sentAt` → 本机记录的启动时刻
（`Chat.agentStarts`）→ 当前时刻；因为 ACP plan 更新本身不带绝对时间，只有 `durationMs`。

### 一次性任务用量

设置里的「一次性任务」（目前只有思考块总结）跑的是 `pi --mode json` 的一次性进程，不走 ACP、不属于任何会话，
但一样烧 token。它的用量单独记在 `sessions.json` **顶层**的 `oneOffs[]`，和 `sessions[]` 并列：

```json
{"id": "oneoff-3f2a9c51b1", "kind": "thought_summary", "agentId": "pi",
 "model": "command/deepseek/deepseek-v4.1-flash",
 "startedAt": "2026-01-02T08:31:00.123Z", "durationMs": 1200,
 "tokens": {"total": 450, "input": 447, "output": 3, "thought": 1}}
```

- **为什么不放 `Session`**：这类调用既没有会话 id 也没有第几个用户回合，`userTurns[].number` 的序号语义对它不成立
  （`cleanUserTurns` 按 number 去重，塞进去会被同号的真实回合吃掉）；它也不是被某个父回合派出的子代理，所以
  `subagents[]` 里的 `parentTurn` 与 `status` 都不适用。放在会话里还会让侧栏多出一条点不进去的会话记录。
- **幂等**：`id` 是每次运行现生成的 `oneoff-<hex>`（复用 `internal/tasks.NewID`，不引依赖），写入前按 id 查重，
  `archive.cleanOneOffs` 读盘时同样按 id 去重、丢掉空 id / 无 tokens / 全零行、负 `durationMs` 归零。
- `kind` 是哪一种一次性任务（`thought_summary`，将来可能有 `title`），`agentId` 目前恒为 `pi`（只有 pi 有这条路）。
- `model` 是子进程 `message_end` 报的 `provider/model`；`tokens` 来自同一条事件，`thought` 是 pi 的 `reasoning`，
  **已经含在 `output` 里**，`total` 用 pi 的 `totalTokens`，缺失时按 `input+output+cachedRead+cachedWrite` 补，
  不再叠加 `thought`。这条口径对整个面板都成立（见上文「价格与花费」），所以一次性任务的行合计与 pi 自报的
  `totalTokens` 一致。
- 失败（`ErrNoPi`、超时、非零退出、空文本）不记：没有可信的用量，也不该让一次重试变成两行。
- 总结结果本身仍然不落盘，落盘的只有用量。

读取点（`internal/ui/usagepanel.go`）：`usageEntries()` 遍历 `App.Archived` 的每个会话、每行 `userTurns`，
产出 `usage.Entry{Date, AgentID, Model, Tokens}`，再交给 `usage.File.Aggregate` 折叠成面板行。
同一次遍历也会为每个 `subagents[]` 条目产出一行，`Subagent=true`：日期用该行的 `startedAt`，模型为空时同样
回退会话的 `model`，token 拆项照抄，`SubagentRuns` 记 1，**不加 `Turns`**（`Aggregate` 对 `Subagent` 的 entry
不调 `withTurn`，`SubagentRuns` 为 0 时补 1）。`sentAt` / `startedAt` 解析失败的行 `Date` 为空：全部时间范围内
仍然计入，但按时间段（Today 等）过滤时不会算到某一天。老数据行没有 `model` 时回退用会话记录里的 `model`。

**已删除的会话仍然计入。** `usageEntries()` 有意不看 `Session.Show`：在应用里删掉一个会话只是侧栏的软删除
（`show=false`，会话记录和它的 `userTurns` / `subagents` 都留着，见 [features.md](features.md)），花掉的 token
与钱不会因为侧栏收起一行而退回。所以面板的时间范围总数是「这台机器上本应用实际发出的调用」之和，而不是
「侧栏现在看得见的会话」之和——两者可以不一致。要连用量一起清掉，只能手工编辑 `sessions.json` 或者删掉
那条记录，面板不提供删除。同理，`oneOffs[]` 里的一次性任务从来不挂在任何会话上，也就永远不参与这类过滤。

紧接着遍历 `App.ArchivedOneOffs`（顶层 `oneOffs[]`），产出 `usage.Entry{..., OneOff: true}`：日期用 `startedAt`，
`OneOffRuns` 记 1，**不加 `Turns`**，token 拆项照抄，全零行跳过。`model` 为空时**不回退**任何会话的模型
（一次性任务没有会话可借），直接留空让面板显示 `unknown`。`Aggregate` 里 `Subagent` 与 `OneOff` 互斥且都
不调 `withTurn`，两者可以出现在同一行（同一个模型既跑过子代理又跑过一次性任务）。
面板每次打开或切换标签都重算（带缓存键），不需要连接 agent。

## 文件格式

`usage.json`（0600，原子写入，与 `settings.json` / `sessions.json` 同目录）只保存用户设置：

```json
{
  "version": 1,
  "prices": [{"model": "Claude", "input": 3, "output": 15, "cachedRead": 0.3, "currency": "USD"}],
  "groups": [{"name": "Claude", "models": ["claude-*", "openrouter/anthropic/claude"]}],
  "mergeModels": true,
  "period": "all"
}
```

- `prices`：按 `model` 名字保存的每百万 token 价格。名字可以是完整模型值、模型名或分组名。
- `groups`：用户自定义的合并规则。
- `mergeModels` / `period`：面板的显示模式与时间范围，面板切换时立即写盘；文件里缺这两个字段时按「合并 / 全部时间」打开
  （`mergeModels` 用 `*bool` 解码，缺省为 true）。
- 加载容错：坏 JSON 返回空设置 + 警告（`SettingsWarning`），不阻塞启动，账本（存档）不受影响。
- 老版本写的 `days` 列表会被忽略，不会导入：存档回放同样的用量，两边都算就重复了。

## 合并规则

「完整模型值」是 agent 报的原始值，例如 `openrouter/anthropic/claude-sonnet-4`：

- `Provider(model)`：第一个 `/` 或 `:` 之前的部分（`openrouter`），没有前缀时为空。
- `Leaf(model)`：最后一个 `/` 或 `:` 之后的模型名（`claude-sonnet-4`）。

合并显示（`mergeModels=true`）时，行的名字按以下顺序决定：

1. 命中用户的某个分组（`groups` 按顺序取第一个），用分组名；
2. 否则用 `Leaf(model)`，因此不同供应商的同名模型自动并成一行；
3. 没有任何字段可用的模型归为 `unknown`。

分开显示时每行就是一个完整模型值，不做任何合并。

分组的匹配规则（`usage.matches`，忽略大小写）：完整值相等、`Leaf` 相等、完整值以 `/<token>` 或 `:<token>` 结尾，
或以 `*` 结尾时按前缀匹配（`claude-*` 匹配 `openrouter/anthropic/claude-sonnet-4`，也匹配裸名 `claude-*` 开头的模型）。
一条 entry 可以写完整值、模型名或前缀，所以既能精确点名某个供应商，也能一次覆盖一整个模型家族。

## 价格与花费

价格是每百万 token 的费率，面板里输入，货币默认 USD（只做展示，不做汇率换算）。匹配顺序：

1. 完整模型值自己的价格；
2. 该模型所属分组名（或 `Leaf`）的价格；
3. 裸模型名的价格。

合并行里每个完整模型值**各自**按上面的顺序取价再相加（`File.Costs` / `File.CostLabel`），所以一个合并行可以同时包含
「有价」和「无价」的模型，也可以用不同的供应商价格；缺少价格的模型按 0 计，不显示在行花费里。
输入/缓存读取/缓存写入分别用各自费率：

```
cost = input*rate_in + cachedRead*rate_cacheRead + cachedWrite*rate_cacheWrite + output*rate_out
       / 1_000_000
```

**思考 token 不再单独加一次。** `thought` 是明细，不是第六个计数器：本应用读到的 agent 都把 reasoning 算在
`output` 里（pi 的 `message.usage.reasoning` 明写已含在 `output` 中；codex-acp 把 `reasoningOutputTokens`
从 `outputTokens` 里切出来；ACP 的 draft `Usage` 也没有独立的推理预算）。所以 `usage.Tokens.Total()`
`= input + output + cachedRead + cachedWrite`，`Price.Cost` 也只乘 `output`。把 `thought` 再加一遍会让
合计比 agent 自己的 `totalTokens` 大、并且按输出价重复计费一次。`thought` 仍然落盘、仍然在 hover/详情里单独显示，
只是不进合计。

面板顶部显示当前时间范围的总花费，一行有多个货币时以 `+` 连接；某行没有可用价格时显示 `—`。

## 面板

侧栏左下角，`Settings` 正下方一个柱状图图标按钮（Lucide `chart-column`，`internal/ui/icons.go`），
标题与 tooltip 都是 `Usage`。它是 `mui.Modal`，宽 880 DIP，打开时只读本地账本，不需要连接任何 agent。

顶部一行：标题、四个时间范围按钮（`Today` / `Last 7 days` / `Last 30 days` / `All time`）、`Close`。
范围只影响过滤，从不删除账本行（`usage.Since` 给出起始日期，`File.Aggregate(merge, since)` 过滤）。

三个标签页（`UsageTab`，纯 UI 状态）：

### Models

- 汇总卡片：`N tokens · M turns`、各计数器明细、`Estimated spend`。有子代理运行时行尾巴再追加
  ` · K subagents`（子代理不是回合，所以单独计数）；有一次性任务时继续追加 ` · J one-off runs`，两个都只在 > 0 时出现。
- `Merge same model names` 开关：切换合并/分开显示，立即写盘。
- 左侧表格：模型、`Tokens`、`Input`、`Output`、`Cost`。合并行有多个完整值时，模型名下方显示 `N models`；
  单独一行且名字与完整值不同时，下方显示完整值。子代理与一次性任务的数字已经并进同名模型，表格不额外加列。
- 右侧详情：选中行的计数器（有子代理运行时多一行 `Subagents`，有一次性任务时在它后面多一行 `One-off runs`）、
  `Full model values`（每个完整值及其用量）、以及价格编辑器。
  价格字段的 key 是该行的 `PriceKey`（分组名或裸模型名），保存后作用于该行覆盖的所有完整值。
- 删除行不提供：账本行是历史记录，删只能改文件。

### Prices

- 左侧：已保存价格列表，每条显示四个费率和货币，带 `Edit` / `Delete`。
- 右侧：新增/编辑表单（模型名、输入、输出、缓存读取、缓存写入、货币）。模型名可改，改名时旧名字的价格被替换。
  表单由 `UsagePriceOwner` 决定何时加载草稿：`models:<key>` 对应 Models 标签的行，`prices` 是这一页的固定实例，
  所以切标签或换行不会把正在输入的内容写进另一条价格。
- 费率为空视为 0；至少一项费率 > 0 才保存；非数字在表单下方报错。

### Model groups

- 左侧：已保存分组，显示名字和模型列表，带 `Edit` / `Delete`。
- 右侧：新增/编辑表单。模型列表每行一条或用逗号分隔，保存时去重、去首尾空格。
- 价格不在这一页输入：分组的名字本身就是价格 key，所以到 `Prices` 页输入同名价格即可。

## Go 接入

- `internal/archive`：账本本身。`Session.UserTurns[].Model/Tokens` 是每回合的用量，`Session.Subagents[]` 是
  已到终态的子代理运行（`id` / `parentTurn` / `model` / `status` / `startedAt` / `durationMs` / `tokens`），
  顶层 `File.OneOffs[]` 是跑在会话之外的一次性调用（`id` / `kind` / `agentId` / `model` / `startedAt` /
  `durationMs` / `tokens`）：它没有 `Session` 可挂，因为既无 sessionId 也无用户回合序号。
  `Session.Tokens/Usage` 仍是会话级展示值；这几组不互相推导。
- `internal/usage`：纯数据层（`Entry`/`Tokens`/`File`/`Price`/`Group`/`Bucket`、`Aggregate`、`PriceFor`、`Costs`、
  合并与清洗、设置文件原子读写）。不依赖 UI，也不依赖 archive（`Entry` 就是它要的形状），可单独测试。
  `Entry.Subagent` 标记子代理行，`Entry.OneOff` 标记一次性任务行；`Tokens.SubagentRuns` / `Tokens.OneOffRuns`
  分别计这个行里包含多少次子代理运行和一次性调用，两者都不动 `Turns`。
- `internal/ui/usagepanel.go`：`usageEntries()` 从 `App.Archived` 与 `App.ArchivedOneOffs` 读账本，`usageRows()` 折叠并缓存；面板绘制与
  价格/分组编辑草稿也在这里。面板状态（标签页、选中行、草稿）只在内存，`Usage.MergeModels` / `Usage.Period` 进文件。
- `internal/ui/archive.go`：`recordUserTurnUsage` 在回合结束时把该回合的 usage 与模型写进对应的 `userTurns` 行，
  `recordSubagentUsages` 在 plan 更新里把刚结束的子代理写进 `subagents[]`（按 id 幂等），
  `recordOneOff` 在一次性任务成功后往顶层 `oneOffs[]` 追加一行（按本次运行的 `id` 幂等，`chat` 可为 nil），
  `setArchivedUsage` / `addArchivedTokens` 顺手把 `Session.Model` 更新成当前模型。
- `internal/ui/session.go`：`applyPromptResult` 在 `hasUsage &&` 时调用 `recordUserTurnUsage`；模型由 `turnModel`
  给出（回合开始时的快照，回退到当前配置）。`applyUpdate` 的 `UpdatePlan` 分支在 `trackAgentStarts` **之前**
  调用 `recordSubagentUsages`，因为后者会清掉已结束行的启动时间戳，而它就是子代理日期的一个回退值。
- `App.SettingsWarning` 会显示设置文件加载失败的原因（侧栏底部），但不会阻止任何功能。

## 测试

```bash
go test ./internal/usage/ -v          # 合并/分组/价格/时间范围/清洗/原子写
go test ./internal/archive/ -v        # 存档清洗（含子代理与一次性任务去重）与原子写
go test ./internal/ui -run 'TestUsage|TestSubagent|TestOneOff|TestThoughtSummary|TestFinishedTurnIsRecorded|TestAuthoritative' -count=5
```

UI 测试覆盖：按钮开面板与空账本文案、回合结束把 usage 写进 `userTurns`（含日期、agent、模型与落盘）、
authoritative session total 不重复计、合并开关与价格、分组与分组价格、时间范围过滤、坏设置文件警告、
只按存档回合统计（不读会话累计）、老数据回退会话模型；子代理部分：`TestSubagentUsageIsRecordedOnce`
（终态计划把子代理写进 `subagents[]`、按 id 幂等、不污染 `userTurns`、落盘并按模型进面板）、
`TestSubagentUsageSkipsRunningAndUnidentifiedRuns`（运行中不记、无 id 不记、日期回退本机启动时刻）、
`TestUsageCountsArchivedSubagents`（汇总尾段的 `N subagents` 与选中行的 `Subagents` 一行）；
`internal/usage` 的 `TestAggregateCountsSubagentRuns` 钉住「加 token 不加 turn、并入同名模型、价格照旧」，
`internal/archive` 的 `TestCleanSubagents` 钉住清洗与 round-trip。

一次性任务部分：`TestThoughtSummaryRecordsOneOffUsage`（`internal/ui/oneoff_test.go`）跑一次真实的思考块总结，断言
`App.ArchivedOneOffs` 恰好一行、`kind == "thought_summary"`、`model` 是 `provider/model`、tokens 与 `StartedAt` 正确，
且没污染 `userTurns` / `subagents[]`，再用 `archive.Open(app.archive.Path()).Load()` 读回顶层 `oneOffs[]`；
`TestThoughtSummarySkipsFailedOneOff` 钉住失败不记；`TestUsageCountsArchivedOneOffs` 断言汇总尾段的
`N one-off runs` 与选中行的 `One-off runs` 一行；`TestUsageOneOffWithoutAModelShowsUnknown` 钉住「不回退会话 model」；
`internal/usage` 的 `TestAggregateCountsOneOffRuns` 与 `internal/archive` 的 `TestCleanOneOffs` 钉住折叠与清洗。
