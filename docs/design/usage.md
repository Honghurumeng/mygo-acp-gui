# 用量统计

## 目标

按模型统计 token 用量和估算花费，默认展示本月完整日历的按天双柱堆叠图，也可切到本年的按月双柱堆叠图；每个日/月左柱显示 Token 用量，右柱显示估算花费，左右坐标轴使用独立刻度。
所选日/月的前 10 个模型列表下方同时显示各 Agent 在相同范围的用量。
同一个模型通过不同供应商接入时（如 `openrouter/anthropic/claude-sonnet-4` 与
`direct/anthropic/claude-sonnet-4`），未分组模型默认按裸模型名合并，也可拆开；用户通过显式分配建立自定义分组，
每百万 token 的分组价格由用户在模型分组内填写。入口是侧栏左下角 `Settings` 正下方的柱状图按钮；图表展示用量与花费，编辑放在独立的 `Usage settings` 弹窗。

统计完全本地：数字只读 `<data>/sessions.json`，`<data>/usage.json` 只存设置。不向 agent 或任何服务查询，
离线、重启、agent 未安装时都能看。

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
- 统计来源是「本应用看到的、带 usage 的回合」，再加存档记下的子代理运行与一次性任务运行；本月/本年图只汇总
  日期有效且落在所选日历期内的记录，不从会话累计补数。应用外（终端里跑 pi）产生的回合用量不在其中，
  但恢复会话时被回放出来的子代理会被补记。

### 子代理用量

被父代理派出的子代理（pi 的 `acp_gui_delegate`、OpenCode 的 child session）也会烧 token。
它的用量单独记在 `session.subagents[]`，pi 的字段来源见 [pi-subagent.md](pi-subagent.md)，
OpenCode 的读取方式见下文；这里只说它怎么进面板：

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
- 子代理的模型是它自己实际跑的 `provider/model`（pi 报的值；OpenCode 取 `session export`
  的 `info.model`），因此它的数字会自动并进同名模型那一行，价目和分组规则完全不需要改。
- OpenCode child 的 ACP 流不带 token：子代理终态或历史 hydrate 时后台运行
  `opencode session export --standalone <childSessionId>` 读回 `info.tokens`/`info.model`，
  `reasoning` 按本项目约定并入 `output`（`thought` 仍保留为明细），total 与 OpenCode 自己的
  会话总量一致。`id` 是 child session id；同一 child 后续 follow-up 后再次终态会按同一个
  `id` 更新该行累计 token，而不是新增一行。导出失败只写 agent 日志，不写入无 token 的空行。

写入点（`internal/ui/archive.go`）：

| 时机 | 函数 | 写入内容 |
|---|---|---|
| 发送 prompt | `recordUserTurnSent` | `userTurns[].number/sentAt` |
| 回合结束 | `recordUserTurnUsage` | `userTurns[].model/tokens` |
| 回合结束 | `recordUserTurnDuration` | `userTurns[].durationMs` |
| 子代理终态（plan 更新 / OpenCode child 终态或 hydrate 后） | `recordSubagentUsages` | `subagents[]` |
| 一次性任务成功 | `recordOneOff` | 顶层 `oneOffs[]` |
| `usage_update` | `setArchivedUsage` | 会话级 `usage` / `tokens` / `model` |

子代理行的幂等键是 producer 的 `id`（OpenCode 为 child session id）：同一份计划更新会实时到达一次、
`session/load` 回放历史时再到达一次，按 id 去重后只记一次；同一 child 后续 follow-up 带来的累计 token
变化会更新原行而不是新增。`startedAt` 的日期按顺序取：`parentTurn` 对应回合的本地 `sentAt` → 本机记录的启动时刻
（`Chat.agentStarts`）→ 当前时刻；因为 ACP plan 更新本身不带绝对时间，只有 `durationMs`。
OpenCode 行在 hydrate 后由 `recordSubagentUsages` 同样写入，`Chat.agentStarts` 缺失时该顺序退回到当前时刻（或父回合发送时间）。

### 一次性任务用量

「一次性任务」的思考块总结与设置面板的简短问答测试，直接请求配置的 OpenAI / Anthropic / Gemini 原生 API，
不启动 pi、不走 ACP 或协议转换桥、不属于任何会话，但一样烧 token。它的用量单独记在 `sessions.json`
**顶层**的 `oneOffs[]`，和 `sessions[]` 并列：

```json
{"id": "oneoff-3f2a9c51b19d7e42", "kind": "thought_summary", "agentId": "oneoff",
 "model": "openai/vendor/model-id",
 "startedAt": "2026-01-02T08:31:00.123Z", "durationMs": 1200,
 "tokens": {"total": 450, "input": 447, "output": 3, "thought": 1}}
```

- **为什么不放 `Session`**：这类调用既没有会话 id 也没有第几个用户回合，`userTurns[].number` 的序号语义对它不成立
  （`cleanUserTurns` 按 number 去重，塞进去会被同号的真实回合吃掉）；它也不是被某个父回合派出的子代理，所以
  `subagents[]` 里的 `parentTurn` 与 `status` 都不适用。放在会话里还会让侧栏多出一条点不进去的会话记录。
- **幂等**：`id` 是每次运行现生成的 `oneoff-<hex>`，由 `internal/ui/archive.go` 的 `newOneOffID()` 独立生成，不引依赖；
  默认为 8 字节随机值的 16 位十六进制编码，随机读取失败时回退到当前 `UnixNano` 的十六进制值。写入前按 id 查重，
  `archive.cleanOneOffs` 读盘时同样按 id 去重、丢掉空 id / 无 tokens / 全零行、负 `durationMs` 归零。
- `kind` 是哪一种一次性任务（思考块总结为 `thought_summary`，设置问答测试为 `api_test`，将来可能有 `title`）；新调用的 `agentId` 固定为 `oneoff`，
  Agent usage 表显示本地化的 **One-off tasks**，不算到 pi 或当前会话。旧 pi 一次性调用保留其原 `agentId=pi`。
- `model` 是所选 API 格式加实际响应模型的 `protocol/model`，已带相同前缀就不重复；原生响应缺模型时回退请求模型。
- `tokens` 来自本次原生响应。OpenAI 的输入扣除缓存读，输出已含 reasoning；Anthropic 的输入/输出/缓存计数直取；
  Gemini 的输入扣除缓存读、输出合并 `candidatesTokenCount+thoughtsTokenCount`。归一化后 `thought` **已经含在 output 里**，
  只作明细，`total` 取上游总量，缺失/记账时为 0 按 `input+output+cachedRead+cachedWrite` 补，不再叠加 thought。
  具体映射与原生请求格式见 [one-off.md](one-off.md)。
- 失败（未配置、HTTP/JSON 错误、上游拒绝、超时/取消、空文本）不记，成功但没有 token 不补数；重试成功仅新增本次用量。
- 总结和测试回复本身都不落盘，落盘的只有用量。测试使用未保存配置也按实际响应模型记账；随后编辑使测试回复不再展示，不抹掉已完成调用的用量。模型列表 GET 不产生生成 token，也不记运行数。

读取点（`internal/ui/usagepanel.go`）：`usageEntries()` 遍历 `App.Archived` 的每个会话、每行 `userTurns`，
产出 `usage.Entry{Date, AgentID, Model, Tokens}`；图表交给 `usage.File.Series` 构建完整日历，再用 `Aggregate` 折叠各桶。
同一次遍历也会为每个 `subagents[]` 条目产出一行，`Subagent=true`：日期用该行的 `startedAt`，模型为空时同样
回退会话的 `model`，token 拆项照抄，`SubagentRuns` 记 1，**不加 `Turns`**（`Aggregate` 对 `Subagent` 的 entry
不调 `withTurn`，`SubagentRuns` 为 0 时补 1）。老用户回合没有 `model` 时也回退会话记录里的 `model`。
`sentAt` / `startedAt` 按 RFC3339Nano 解析后转本地日期；解析失败则 `Date` 为空，**不猜成今天**。
无日期行仍在账本里，也能进入设置的全历史模型列表，但不进入本月/本年图表及其总量；现在没有 All time 图表入口。

**已删除的会话仍然计入。** `usageEntries()` 有意不看 `Session.Show`：在应用里删掉一个会话只是侧栏的软删除
（`show=false`，会话记录和它的 `userTurns` / `subagents` 都留着，见 [features.md](features.md)），花掉的 token
与钱不会因为侧栏收起一行而退回。所以当前日历期总数包含该期内所有已记下的调用（日期须有效），而不是
「侧栏现在看得见的会话」之和——两者可以不一致。要连用量一起清掉，只能手工编辑 `sessions.json` 或者删掉
那条记录，面板不提供删除。同理，`oneOffs[]` 里的一次性任务从来不挂在任何会话上，也就永远不参与这类过滤。

紧接着遍历 `App.ArchivedOneOffs`（顶层 `oneOffs[]`），产出 `usage.Entry{..., OneOff: true}`：日期用 `startedAt`，
`OneOffRuns` 记 1，**不加 `Turns`**，token 拆项照抄，全零行跳过。`model` 为空时**不回退**任何会话的模型
（一次性任务没有会话可借），直接留空让面板显示 `unknown`。`Aggregate` 里 `Subagent` 与 `OneOff` 互斥且都
不调 `withTurn`，两者可以出现在同一行（同一个模型既跑过子代理又跑过一次性任务）。
图表和全历史模型列表各自缓存，刷新规则见下文「Go 接入与缓存」；切换设置标签不要求重新读取账本，更不需要连接 agent。

### Agent 归属与汇总

Agent 表与模型表读取同一个日/月桶的已校验 entries，不另查账本，也不从前 10 个模型行反推：

- 用户回合按会话的 `agentId` 归属，子代理同样归属父会话的 Agent；子代理的模型仍按它实际运行的模型取价。
- 一次性任务按顶层 `oneOffs[].agentId` 归属：新原生 API 调用为 `oneoff`（显示「一次性任务」），旧 pi 调用仍为 pi，不借用正在查看的会话。
- `AggregateAgents` 只去除 Agent ID 首尾空白，不根据模型、供应商或当前已安装 Agent 猜归属；缺失 ID 保留为未知行。
  只列所选桶里有统计记录的 Agent，按 token 总量降序、并列按 ID 排序，不截前 10。
- 每个 `AgentBucket.Models` 保留该 Agent 的全部模型/分组行及完整模型 parts，复用既有回合/运行计数与价格优先级。
  Agent 合计与同桶模型合计一致；成本也按完整模型各自取价、多货币分别求和，不将 Agent 表再加进顶部总量。

没有新的持久化字段或账本副本；日期无效、无日期、其它年月的记录与模型表一样不进入所选桶。

## 文件格式

`usage.json` **v2**（0600，同目录临时文件 + rename 原子写入，与 `settings.json` / `sessions.json` 同目录）只保存用户设置：

```json
{
  "version": 2,
  "prices": [
    {"model": "Claude", "input": 3, "output": 15, "cachedRead": 0.3, "currency": "USD"},
    {"model": "openrouter/anthropic/claude-sonnet-4", "input": 6, "output": 30, "currency": "USD"}
  ],
  "groups": [{"name": "Claude", "models": ["claude-*"]}, {"name": "Review", "models": null}],
  "modelGroups": {
    "openrouter/anthropic/claude-haiku-4.5": "Claude",
    "openrouter/anthropic/claude-sonnet-4": "Review",
    "direct/anthropic/claude-sonnet-4": ""
  },
  "mergeModels": true,
  "period": "month"
}
```

- `prices`：以 `model` 为 key 的每百万 token 价格；key 可以是完整模型值、裸模型名或分组名，共用旧命名空间。
- `groups`：有序的命名分组，允许空组（`models: null` 或 `[]`）。旧 `Groups.Models` 匹配规则继续保留、读取和保存；
  新组用 `modelGroups` 显式分配成员，不再通过表单输入通配规则。
- `modelGroups`：完整模型值 → 分组名。模型 key 去首尾空白并转小写，值规范化为实际分组名；**空字符串是显式取消分组**，
  不是删除 key，不会退回旧通配规则。引用不存在的组时警告并保留空值。大小写/空白冲突优先规范 key，否则取原始 key 字典序首项。
- `mergeModels` 只影响未分组模型，缺省 true（解码用 `*bool`，显式 false 保留）；`period` 只支持 `month` / `year`，缺省 `month`。
  两者改变时立即保存；分组和组价一起提交/保存，模型分配变更立即保存。
- 旧版本升级到 v2；旧 `today` / `7d` / `30d` / `all`、空值和未知时间范围统一迁移到 `month`，有效 `year` 保留。
  旧 `days` 列表**不导入、不计数**，下次保存也不写回：唯一账本已经是 archive，导入会重复统计。
- 文件缺失或 nil store 用默认设置；坏 JSON 返回默认空设置 + `SettingsWarning`，不阻塞启动，存档账本不受影响。
  清洗会去重并丢弃无效设置；未来版本保留版本号、读取已认识的字段并持续警告，未知字段不能由本版本保存。

## 分组与合并规则

「完整模型值」是 agent 报的原始值，例如 `openrouter/anthropic/claude-sonnet-4`；原始值没有供应商前缀时也算完整值。
`Provider(model)` / `Leaf(model)` 先去首尾空白，再按同一套分隔符规则解析，不根据标签、供应商名单或真实模型猜测：

- **含 `/` 时，只有斜线是供应商路径界限。** `Provider` 取第一个 `/` 之前的部分，`Leaf` 保留最后一个 `/` 之后的
  **全部模型 ID（含所有冒号标签）**。例如 `amazon-bedrock/amazon.nova-lite-v1:0` 的裸名是 `amazon.nova-lite-v1:0`，
  `openrouter/vendor/model:free` 的裸名是 `model:free`；`router:region/vendor/model:tag` 的供应商是 `router:region`，裸名是 `model:tag`。
- **不含 `/` 时，兼容 `provider:model`，仅第一个 `:` 是供应商分隔符。** `openai:gpt-5` 仍解析为供应商 `openai`、裸名 `gpt-5`；
  `provider:model:custom:tag` 的裸名是 `model:custom:tag`，后续冒号不再剥离，也不推断多层冒号供应商路径。
- 空值解析为空；无分隔符时供应商为空、裸名为原值。首个供应商界限位于开头时供应商为空，非空模型后缀照上述规则提取；
  选定界限之后没有模型时保留完整值（如 `trailing/`、`trailing:`），不造出空行名。缺少模型的记录由聚合层显示为 `unknown`。

**无斜线的固有歧义：** `model:tag` 与 `provider:model` 无法仅靠字符串区分。为保留旧供应商冒号格式，前者也按
供应商 `model`、裸名 `tag` 解析，不枚举 `free`、数字或其它标签来猜测。带标签模型要无歧义地保留 ID，应以
`provider/model:tag`（或空供应商的 `/model:tag`）提供；也可关闭 Merge 或显式分配来避免自动合并。
价目表中的裸名 `model:tag` 则是字面的保存 key，不会再次解析（见下文价格规则）。

`GroupFor` 的解析顺序（模型 key 和组名匹配忽略大小写）：

1. 有 `modelGroups` 显式记录时，以它为准；空值或悬空组名均表示未分组，**不继续匹配旧规则**；
2. 没有显式记录时，按 `groups` 顺序取第一个命中的旧 `Groups.Models` 规则；
3. 未命中分组的模型，`mergeModels=true` 时按 `Leaf(model)` 合并，false 时按完整模型值分开。

**自定义分组在两种 Merge 模式下都合并。** 关闭 Merge 不是「取消全部分组」，只拆开未分组的供应商完整值。
同一个完整模型值来自不同 agent 时也合入同一行，`AgentID` 不是图表的额外分组维度。
行 key 分别带 `group:` / `model:` / `full:` 前缀；行按 token 总量降序排列，同量再按名称/key 排序，
`Bucket.Parts` 保留行内完整原始模型值及各自计数，也按 token 总量降序排列。

旧规则（`usage.matches`）支持完整值相等、完整 `Leaf` 相等、完整值以 `/<token>` 结尾的斜线路径尾匹配，
或 token 以 `*` 结尾时匹配完整值/完整裸模型名的前缀；例如 `claude-*` 匹配 `openrouter/anthropic/claude-sonnet-4`。
`provider:model:tag` 通过完整裸名 `model:tag` 相等命中，**不再做任意 `:<token>` 尾匹配**，避免 `0` / `free` 捕获
不同的带标签模型。`openrouter/vendor/model:free` 可匹配 `model:free`、`vendor/model:free` 或 `model:*`，但不匹配
无通配的 `model`、`free`。标签属于解析所得的模型 ID：不同 ID 或不同标签不自动合并，同一完整 ID 才跨供应商合并。
显式分配只作用于一个完整值，不会把另一个供应商下的同名模型一起分配。

组名必须非空、单行、折叠连续空白，忽略大小写查重。改名迁移所有指向旧名的显式成员和旧名的精确价格 key；
编辑/改名保留旧 `Models` 规则。删除组不改 token 账本：UI 先把全历史已记录模型中当前解析到该组的成员显式置空
（包括旧通配规则成员，防止它们落入另一个通配组），再移除组及其精确价格 key，并将其余显式成员置空。
其它 key 的完整模型/裸模型价格、其它组及其规则不受影响；尚未记录的通配成员不会被逐一生成取消记录。

## 价格与花费

分组价格在 `Usage settings → Model groups` 与组名一起编辑，四个费率分别是输入、输出、缓存读取、缓存写入，每百万 token 计价。
独立 `Prices` 分页已移除；`usage.json` 中已有的完整模型值、裸模型名和组名价格仍读取、保存并参与估算，不提供独立模型价格增删改表单。
货币去首尾空白、转大写，空值默认 USD；只展示、不做汇率换算。`PriceFor` 的实际优先级是：

1. agent 原始完整模型值自己的价格；
2. 有所属分组时，分组名的价格；
3. 裸模型名 `Leaf(model)` 的价格。

未分组时就是「完整值 → 裸名」。若 agent 原始值本身就是裸名，它的同名价格已在第 1 步命中。
这不是「完整值 → 裸名 → 分组」；分组有价时优先于供应商模型的裸名后备价。
每个完整值选择一整条价格，不逐费率补后备值；该条价格的空费率就是 0。
合并行中每个完整值**各自**取价再相加（`File.Costs` / `File.CostLabel`），保留独立完整值和裸名价格覆盖能力。

`PriceKey` 在有组时返回组名，否则返回按上述规则得到的 `Leaf`；`PriceByKey` 对保存 key 只去首尾空白、忽略大小写，
不再次解析 key。斜线格式及 `provider:model:tag` 中，带标签 ID 只回退到其完整裸名，不回退到无标签模型名或标签本身的价格。
无斜线的 `model:tag` 仍有上述歧义：同名完整价格优先命中，否则按供应商冒号兼容规则回退到 `tag`，不猜成裸标签模型。
例如两个 Nova 完整值 `amazon-bedrock/amazon.nova-lite-v1:0` / `amazon-bedrock/amazon.nova-pro-v1:0`，
各用 100 万 input token，裸名价格分别为 1/M、3/M USD：默认合并模式仍是 **2 行、总计 4 USD**。
为 lite 的供应商完整值另设价格时只覆盖该 part，同名带标签模型在另一供应商下仍用完整裸名后备价。

分组和价格继续共享 `prices[].model` 的旧 key 命名空间（去首尾空白、忽略大小写），没有另建 group-price 命名空间。
同一 key 只有一条价格，不能同时保存组价与同名独立模型价，历史同名记录也不自动拆分。
UI 拒绝创建或改名到已被独立保存价格占用的组名，不静默接管/覆盖该价格；编辑当前组自己的 key 仍允许。
组价只在 `Model groups` 中编辑，清零该组的所有费率不会删除组或成员；移除价格分页不会删除或迁移已有价格记录。

费率表单要求每项都是**有限、非负数**，空值按 0；解析错误、负数、NaN、正/负 Inf 都拒绝，并在修改设置前完成校验。
分组价格可选：四项全部留空/为 0 时移除该组的价格，组仍存在；完整值或裸名的后备价格仍可能适用，不是强制免费。
价格数据的读写清洗仍要求至少一项费率 **> 0**，不会保留全零价格。

```
cost = (input*rate_in + cachedRead*rate_cacheRead + cachedWrite*rate_cacheWrite + output*rate_out)
       / 1_000_000
```

**思考 token 不单独加一次。** `thought` 是明细，不是额外的总量：本应用读到的 agent 都把 reasoning 算在
`output` 里（pi 的 `message.usage.reasoning` 已含在 `output` 中；codex-acp 把 `reasoningOutputTokens`
从 `outputTokens` 里切出来；ACP 的 draft `Usage` 也没有独立推理预算）。所以 `usage.Tokens.Total()`
`= input + output + cachedRead + cachedWrite`，`Price.Cost` 也只乘 `output`，避免重复计数/收费。
`thought` 仍然落盘，仍在汇总拆项和行详情里展示，只是不另加进合计。

顶部估算花费覆盖当前完整日历期的所有行，不只前 10 行；不同货币分别求和、按货币排序并用 `+` 连接，不做换算。
缺价模型按 0 计；没有正的估算花费（无价或适用费率为 0）时显示 `—`。

## 图表面板

侧栏 `Settings` 正下方的 `Usage` 柱状图按钮（Lucide `chart-column`，`internal/ui/icons.go`）打开图表总览。
`mui.Modal` 最大宽 880 DIP、最大高 650 DIP，随窗口收缩。标题行只有 `Usage`、`This month` / `This year`、
`Settings` 和 `Close`；**旧 Today / Last 7 days / Last 30 days / All time 按钮已删除**，没有 Models/Prices/Groups 总览标签和行内价格编辑。

- 默认 `month`：从本地月初到月末，按实际月长生成 **28/29/30/31 个日桶**；`year`：本地本年 **1–12 月共 12 桶**。
  不是滚动 30 天，也不只画「截至今天」；无记录及尚未来到的日/月保留空槽位，期内已有的合法未来日期记录照常计入。
- `Series` 只接受规范 `YYYY-MM-DD` 日期，并检查当前月/年的上下界；日期算术使用日历 `AddDate`，不累加 24 小时，
  避免闰月、DST 和跳过午夜的时区造成漂移。`Since` 只给期首，不能单靠它构造有上界的图表。
- 每个日/月并排显示两根柱子：**左柱 Token，右柱估算花费**。左轴以 token 计，右轴以当前显示货币计；两轴各按整期
  各自峰值取 nice ticks，不以 token 刻度缩放价格，也不把小于 1 分的花费强行缩到 0–1。图上方显示中英文左右柱说明及货币。
- 两柱每个堆叠系列都是同一个**分组或未分组模型**，不是输入/输出 token 类型。所有日/月、两种指标共用整期的系列顺序；
  颜色按系列 key 从当前主题派生，排名或月/年切换不会改变同一 key 的颜色。图表保留所有系列，不把第 11 个以后裁掉或改成 Other。
- 花费柱复用 `PriceFor` / `CostLabel` 的完整值 → 分组 → 裸名取价与缓存读写/输出费率，合并行内每个原始模型各自计价；
  未配置价格或适用费率为 0 时不画假花费柱。多货币**不直接相加、不换算**：右柱一次显示一种货币，整期只有一种时显示
  货币名称，多种时提供 `Cost currency` 下拉切换；保留仍有效的选择，否则优先 USD、再选字典序第一种。无正花费时不指定货币。
  汇总卡片、日期合计和下方模型/Agent 表继续列出所有货币的各自合计，不受图中货币选择过滤。
- 汇总卡片覆盖整期的 token、用户回合、子代理/一次性运行、计数器拆项和 `Estimated spend`；子代理和一次性任务只加各自运行数，
  不加 `Turns`。整期总量、每个日/月桶总量、堆叠高度和花费都不做 top-N 截断。
- 下方模型表格仅展示当前 hover 日/月的**最多前 10 行**，按 `Tokens.Total()` 降序；一行可以是一个组或合并模型，
  不等于只保留 10 个原始模型。列为 Model / Tokens / Input / Output / Cost，超出时显示 top-N 提示；桶总量仍包括隐藏行。
- 模型列表下方的 `Agent usage` 表与模型表共用一个滚动区域，列为 Agent / Tokens / Input / Output / Cost，内置 Agent
  显示品牌图标和名称，其它 ID 原样显示、空 ID 显示本地化的 Unknown。范围严格跟随同一 hover 日/月，包含全部模型，
  即使某 Agent 的模型都排在前 10 之外也不遗漏；总 token 的 tooltip 展示回合/子代理/一次性任务次数与 token 拆项。
  空桶显示对应日/月的 Agent 无用量提示；没有用量的 Agent 不补零行。
- 第一次打开/切换 period 时默认选今天（日图）或当前月（月图）；保留最后 hover 的 key，鼠标离开柱子去点下方行时不清空。
  同一日期的左右柱及空槽位选择同一个桶，日期合计同时显示 token 与各货币花费；两柱各有独立的无障碍 label/value，键盘
  仍按日期移动选择。货币下拉覆盖图表时及关闭后的静止鼠标不触发底层 hover，换货币不清空日期或模型详情；鼠标再次移动后恢复选择。
  hover 换桶时收起旧行详情；切换 period 重置 hover/图表索引/选中行并保存 period；跨期旧 key 失效时回退到当前日/月。
- 点击行在其下方展开**只读明细**：token 计数、Turns、非零 Subagents / One-off runs / 输入 / 输出 / 缓存 / Thought，
  以及全部 `Full model values` 和各自 token 总量（长值可通过 tooltip 看全）。不提供费率输入、编辑价格或删除账本。
- 空日/月仍有完整双柱命中区域，但不画假的用量/花费柱；显示对应无用量提示。整期没有行时使用统一无用量提示。

## 独立 Usage settings

总览的 `Settings` 打开另一张 `mui.Modal`（最大 880 × 530 DIP），**替换总览而不是叠在上面**。
`usageDialog` 优先构建设置后立即 return；每帧只构建一个 modal，使用不同的 `usage-overview` / `usage-settings` key。
`Back to usage` 只关闭设置、回到图；`Close` 同时关闭设置和总览；**Esc 只关设置、下一帧返回图**，不能把两层一起关掉。
回图保留最后 hover 选择；返回时鼠标若位于图内，会按当前鼠标位置更新选择。设置与应用的普通 `Settings` 分类面板不是同一个入口。

设置只保留 `groups` / `assignments` 两个标签，初始是 groups；独立 Prices 标签已移除，价格编辑统一放在 Model groups 内：

### Model groups（groups）

- 左侧已保存分组列表，显示组名、全历史已记录模型中实际属于该组的数量（含旧规则匹配）及已配置价格摘要，支持 New / Edit / Delete。
- 右侧将**组名、四个费率和货币一起编辑/保存**；可先创建空组，再去 assignments 分配成员。名称/费率/命名空间检查全部通过才提交。
- 已有 `Groups.Models` 随组载入草稿并继续保存，表单不再编辑通配文本；有旧规则时提示显式分配优先。
- 清零所有费率可移除组价而不删组；改名/删除的成员与价格迁移规则见上文。

### Model assignments（assignments）

- 使用全部历史的完整模型列表：来自用户回合、子代理和一次性任务的已记录用量，**不受当前 period、自定义分组或 Merge 过滤**，
  不取 agent 的可用模型目录，也不截断前 10；无日期记录的模型同样可列出。Tokens 列是全历史计数，按其降序排列。
- 文本搜索按完整模型值做忽略大小写的包含匹配；每行用组名下拉框选择组或 `Ungrouped`，立即显式分配/取消并保存。
  取消写入 `modelGroups[完整值] = ""`，覆盖旧通配匹配；不是移除记录，也不会删除任何用量。
- `Merge same model names` 开关从总览移到此处，只改变未分组模型按裸名合并/按完整值拆开，已分组模型始终在一起。

`UsageTab`、hover/索引、图表货币 `UsageChartCurrency`、展开行、搜索和分组表单草稿只在内存里；切换 groups/assignments 保留 `UsageGroupRates` 草稿，
打开设置时清搜索、重载分组草稿并保留有效标签，无效旧标签（如 prices）回退到 groups。独立价格列表、表单及 `UsagePrice*` 状态已删除。
重新打开总览会重新初始化 hover。只有设置文档（含 Merge/period）落盘，没有新的 token 数据副本。

## Go 接入与缓存

- `internal/archive`：唯一账本，仍保存 `Session.UserTurns[].Model/Tokens`、终态 `Session.Subagents[]` 与顶层 `File.OneOffs[]`。
  `Session.Tokens/Usage` 只是会话级展示值；不从它们补用户回合，不把子代理/一次性任务塞进 `userTurns`。
- `internal/usage/usage.go`：纯数据层（`Entry` / `Tokens` / `File` / `Price` / `Group` / `Bucket`）、`Aggregate`、
  显式分配/旧匹配规则、分组生命周期、`PriceFor` / `Costs`、v2 设置清洗与原子读写；不依赖 UI 或 archive。
  `Entry.Subagent` / `OneOff` 分别只计 `SubagentRuns` / `OneOffRuns`，不增加 `Turns`。
- `internal/usage/series.go`：`Series` / `Point`，构建完整本地月/年日历、校验日期上下界，按桶和整期聚合全部模型；
  `Point.Agents` 由同桶 entries 构建，随 Series 一起缓存。
- `internal/usage/agents.go`：`AgentBucket` / `AggregateAgents`，按 Agent ID 分开全部用量，保留完整模型 parts 供成本计算，
  复用 `Aggregate` 的分组和运行计数规则。
- `internal/ui/usagepanel.go`：`loadUsage` / `saveUsage`、只读 `usageEntries()`、`usageSeries()` 与 `usageRecordedModels()` 缓存、
  总览、默认/最后 hover 选择、top-10 模型表与只读详情、同范围 Agent 表；两张表共用列样式与数值格式。
- `internal/ui/usagechart.go`：整期统一系列顺序与 token / 各货币花费的堆叠几何缓存（`buildUsageChartData(file, series)`）、
  主题 key 配色、左右独立坐标轴、双柱命中与值、货币选择器及防 popup 穿透的 hover。
- `internal/ui/usagesettings.go`：独立设置 modal、groups/assignments 标签、空组/改名/删除与全历史模型下拉分配。
- `internal/ui/usagerates.go`：分组费率草稿、finite nonnegative 校验与组价表单；不包含独立价格分页。
- `internal/ui/archive.go`：用户回合/子代理/一次性任务的既有写入点和幂等规则不变；`loadArchive` / `saveArchive` 显式使缓存失效。
  `setArchivedUsage` / `addArchivedTokens` 的会话级更新也经过 `saveArchive`，但会话总量仍不参加用量汇总。
- `internal/ui/session.go`：回合结束用 `turnModel` 的启动快照调用 `recordUserTurnUsage`；plan 更新在 `trackAgentStarts` 之前
  调用 `recordSubagentUsages`，以保留启动时间的日期回退值。

日历缓存 key 是 `NormalizePeriod(period) | Since(period, now) | MergeModels`，包含**所选 period 的本地期首**，
月图跨月、年图跨年后在下一次绘制重建对应日历，不只以账本行数判断变化。
`invalidateUsage()` 清空 series key 和全历史模型缓存；`saveArchive()` / `saveUsage()` 都在 nil store 检查和磁盘 Save **之前**调用，
因此修改既有回合（entry 数量不变）、分组/分配/价格变更、内存模式以及保存失败后，图和模型列表都能读取最新内存值。
打开总览也失效缓存。设置的模型缓存用空 `usage.File{}`、`Aggregate(entries, false, "")`，刻意绕开现有组和时间过滤。
Token 和各货币的花费堆叠几何、日/月花费合计与峰值随 Series 重建，价格修正也触发失效；颜色每帧从主题取。
单纯 hover、切换图中货币或设置标签不需要重算账本；换货币只选择已缓存的花费系列和右轴刻度，不写设置或账本。

设置操作只写 `usage.json`，不修改 archive 的日期/token/记录；缓存失效也不写账本。
加载设置失败显示 `SettingsWarning`，保存用量设置失败显示 `UsageNotice`，存档保存失败显示 `SavedError`；均不阻塞使用，
内存刷新不代表保存成功，失败后的修改未保证能跨重启保留。客户端 `fs: false` / `terminal: false`、外部登录等边界不变。

## 测试与验证

```bash
go test ./internal/i18n             # AST 扫描全部 UI 的 T/Tf 字面量与格式动词；无需编译 UI
go test ./internal/usage -v         # 模型标签/日历/显式分配/旧分组/价格/迁移/清洗/原子写
go test -race ./internal/usage      # usage 数据层竞态回归
go vet ./internal/usage            # usage 静态检查
go test ./internal/archive -v       # 账本清洗、子代理/一次性任务去重与原子写
```

当前数据层测试包括：`series_test.go` 的 28/29/30/31 天、12 月、空/未来槽位、规范日期与上下界、本地 UTC 边界、DST、
分组/运行计数以及超过 10 个模型仍保留所有行和总量；`groups_test.go` 的显式分配优先、取消阻止通配回退、旧匹配、
空组/改名/删除与精确价格 key 迁移、不改 entry/token；`prices_test.go` 的有限非负校验与清洗；`store_test.go` 的 v1→v2、
旧 period→month、空组/分配 round-trip、悬空分配置空与未来版本警告；`TestOldDayRowsAreIgnored` 防止 days 重复导入。
`agents_test.go` 覆盖跨 Agent 同模型分离、回合/子代理/一次性计数、未知/空白 ID、排序及输入不变、分组与 Merge 不改
Agent 总量、完整值/组价/裸名优先级与多货币合计、日/月日期边界及空桶，以及超过 10 个模型和 Agent 仍全部汇总。
每个 `Point.Agents` 的 token 合计均验证与 `Point.Tokens` 一致。

带冒号模型回归集中在 `internal/usage/usage_test.go`：

- `TestLeafAndProvider`：斜线优先、任意/多冒号标签保留、`openai:gpt-5` 兼容、无斜线歧义规则、空/无分隔符/首尾分隔符边界。
- `TestTaggedModelGroupMatching`：完整裸名和斜线路径尾命中、通配前缀仍有效，带标签 ID 不按标签尾部误匹配，冒号格式及其歧义遵循同一规则。
- `TestTaggedModelsMergeOnlyForTheSameID`：不同模型/标签及有无标签不合并，同一带标签 ID 跨斜线/冒号供应商合并，OpenRouter `:free` 保留。
- `TestTaggedModelPricePriority`：完整值 → 分组 → 完整裸名优先级、字面 key、缺组价后的后备、无标签名/标签价不误用，空/裸值与冒号供应商正常取价。
- `TestNovaTaggedModelsUseBarePrices`：两个 Nova 各 100 万 input、裸价 1/M 和 3/M，在合并/拆开模式下均为 2 行、4 USD；
  同名模型跨供应商合并后，各 part 仍独立使用完整值覆盖价或裸名后备价。

账本来源既有回归继续保留：

- 用户回合：`TestFinishedTurnIsRecordedInTheUsageLedger`、`TestAuthoritativeUsageIsNotCountedTwice`、
  `TestUsageEntriesOnlyUseArchivedTurns`、`TestUsageEntriesFallBackToTheSessionModel`、`TestUsageTurnKeepsItsStartingModel`。
- 子代理：`TestSubagentUsageIsRecordedOnce`（终态、按 id 幂等、不污染 userTurns、落盘）、
  `TestSubagentUsageSkipsRunningAndUnidentifiedRuns`（运行中/无 id 不记、启动日期回退）、`TestUsageCountsArchivedSubagents`；
  `internal/usage.TestAggregateCountsSubagentRuns` 和 `internal/archive.TestCleanSubagents` 固定「加 token 不加 turn」。
- 一次性任务：`TestThoughtSummaryUsesNativeAPIsWithoutPi` 验证三种原生 API 的 UI → HTTP → 用量链路和 `agentId=oneoff`；
  `TestThoughtSummaryRecordsOneOffUsage` 验证顶层 oneOffs 的 kind/model/tokens/startedAt 与落盘、
  不污染 userTurns/subagents；`TestOneOffSettingsFetchSelectAndTestNativeAPI` 验证三协议 × 中英文的设置测试记为 `api_test`、不保存草稿，
  `TestOneOffSettingsChecksDuplicateClicksAndDraftSnapshots` 验证已完成但不再展示的测试仍保留实际用量；
  `TestThoughtSummarySkipsFailedOneOff`、`TestOneOffSettingsChecksValidateLocallyAndSkipFailedUsage`、`TestUsageCountsArchivedOneOffs`、
  `TestUsageOneOffWithoutAModelShowsUnknown`，以及 `TestAggregateCountsOneOffRuns` / `TestCleanOneOffs` 固定失败不记、无模型不借会话模型。

UI 回归已迁移，并新增以下覆盖；i18n AST 测试不代替这些交互测试：

- `usagechart_test.go`：`TestUsageHoverShowsTopTenModels`、`TestUsageChartStacksIncludeEveryModel`（两柱都不裁掉第 11 个以后的模型）、
  `TestUsageSeriesCacheFollowsCorrectionsSettingsAndCalendar`、`TestUsageChartsFitTheWindow`。
- `usagechart_cost_test.go`：完整值/组价/裸名、多货币分离与合并/拆分、日/月两柱和独立刻度的实际像素高度、
  小于 1 分的刻度、空/缺价柱、左右 hover 同桶与值、中英文货币下拉/键盘、保留日期/详情及账本不变、下拉关闭后纵向移动恢复 hover，
  以及价格/货币/回合修正、nil store 和保存失败时的成本缓存失效。
- `usageagents_test.go`：`TestUsageAgentUsageIncludesModelsOutsideTopTen` 验证下方表格位置、全部模型的 Agent 合计/花费与滚动可达；
  `TestUsageAgentUsageTracksDayAndMonth` 验证日/月 hover、离开图表保留选择、隐藏会话/子代理/一次性任务归属、组价与完整值覆盖、
  空桶清除旧 Agent；`TestUsageAgentUsageLocalizedNamesAndEmptyStates` 覆盖内置/自定义/未知名称和中英文空日/月提示。
- `usagesettings_test.go`：分组四费率载入/改名/清零/删除与持久化、账本不变、全历史与无日期模型分配、
  显式取消覆盖通配、旧通配组删除、名称/费率原子校验、价格 key 冲突、两标签切换保留组草稿、英文/中文均无独立价格分页、旧标签回退、Esc/Close。
- `usagepanel_test.go`：本月/本年切换与月 hover、设置独立于总览、Merge 与组价只在设置、既有模型价格仍生效并持久化、
  分组即图中模型，以及既有用户回合/子代理/一次性来源回归。

手动检查与预览重点：

1. 首开本月/今天、切本年/当前月；旧四按钮消失，完整空槽位保留；每个日/月左柱 Token、右柱花费，左右说明与独立刻度
   在中英文、浅深色和窄窗口下可见。移动到任一柱后离开图去点行，选择不丢；日期合计显示两种指标。
2. 至少 11 个模型/组：只截下方模型前 10 行，柱高、桶/整期总量和多货币花费不变；组详情仍列全原始模型且无价格输入。
   向下滚动查看 Agent 表，前 10 之外模型的 Agent 也出现；日/月 hover 切换同步更新 Agent 用量，空桶不保留上一桶的行。
3. 设置替换总览且每帧只构建一张 modal；仅模型分组/模型分配两页，没有独立价格页；Back 回图、Close 关全部、Esc 仅关设置；鼠标离开图时保留最后选择。
4. 空组创建；组名和四费率/货币一起保存；改名迁移显式成员/精确价格，独立价格 key 冲突和重复组名被拒绝且无部分修改。
5. 删除组不改账本/总 token；当前记录的旧通配成员显式取消，不滑入下一个通配组；剩余旧 Models 规则继续保留。
6. 历史上其它月/年及无日期的模型可搜索并通过下拉分配/取消，不受图表或组过滤；Merge 只拆未分组模型。
7. 已有完整值/裸名价格保留，完整值 → 分组 → 裸名取价不变；组全零费率移除组价但保留组；负数/NaN/Inf 拒绝且不污染已保存设置，两页切换保留组草稿。
8. 同行 token 修正、设置保存、nil store 与保存错误均失效缓存；跨所选本地 period 边界重建；坏 usage.json 和旧 days 不改变 archive 账本。
9. 无价/零花费时右柱空；小于 1 分的花费仍有合理高度和不同小数刻度。多币种右柱可切换，切换不混加/换算、不重算账本，
   顶部与日期/模型/Agent 表仍列全币种；下拉覆盖图时和关闭后的静止鼠标不切走所选日期，改价/货币后右柱及刻度刷新。

```bash
go test ./internal/ui -run 'TestUsage|TestSubagent|TestOneOff|TestThoughtSummary|TestFinishedTurnIsRecorded|TestAuthoritative' -count=5
go build ./... && go vet ./... && go tool mygo vet . && go test ./...
# 可选：输出英文浅/深色、中文深色的月图/年图/分组设置 headless PNG 预览。
ACP_USAGE_PREVIEW_DIR=/tmp/usage-previews go test ./internal/ui -run TestUsageChartsFitTheWindow -count=1
```
