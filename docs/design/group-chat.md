# Agent 群聊（Grok Bot 调研 + MVP 设计）

调查时间：2026-12-01。对象：xAI Grok Bot（2026-08-11 发布）的公开文档与产品行为。
状态：调研完成，未实施。本文同时记录“可复刻的机制”和当前 GUI 的群聊 MVP 方案。

## 调查边界

Grok Bot 闭源，没有公开协议、API 或服务端代码。本文的事实部分只来自官方文档（`docs.x.ai/grok-bot/*`、`x.ai/news/introducing-grok-bot`）；“推断”小节是按行为反推的架构，不是官方披露，也没有做逆向。

## 结论

| 维度 | 结论 |
| --- | --- |
| 群是什么 | 共享消息流 + 成员表 + 路由规则；不是共享一个 context window |
| 每个 Bot | 独立会话、独立 memory、独立 turn 队列；不同 Bot 可并行 |
| 发言路由 | `@Bot` / `Reply` 定向；不点名时由参与的 Bot 决定谁回复 |
| 协作方式 | Bot 之间发异步 handoff，接收方被唤醒、稍后回复；不是模型直连 |
| 共享资源 | 云电脑、文件、浏览器登录态；群内可见消息 |
| 不共享 | 私有 memory、私聊记录、其他 Bot 的上下文 |
| 安全边界 | 群内没有 approval / secret / draft；handoff 仅文本；voice 不支持群 |

一句话：**群聊是产品层的消息总线 + 多个独立 agent runtime，ACP/模型层没有新增“群”原语。**

## 官方可确认的行为

### 建群与成员

- 群成员 2–6 个 Bot，创建后可改成员、改群名。
- 不能把“别人共享给你的 Team Bot”和“跑在你自己电脑上的 Bot”放进同一个群。
- 群聊没有 per-Bot 通知开关，通知以群为单位。

### 路由

- 写普通消息，由参与的 Bot 决定谁该回复。
- `@Bot` 指定单个接收者；`Reply` 某条 Bot 消息会把你的回答定向给那个 Bot。
- `@everyone` 用于群级广播，官方建议少用。
- 推荐用法是“每个阶段一个 owner”，例如 `@Researcher ... @Writer ... @Reviewer ...`，避免并行 handoff 造成重复工作。

### handoff（Bot 之间）

- Bot 可以给另一个 Bot 发**异步消息**：接收方被唤醒、处理请求、可以稍后回复；用户能在群里看到这次交接。
- Bot 也可以私聊你，或私聊另一个 Bot；这些消息出现在各自 DM，不进入群。
- Bot 发往群里的 handoff 消息**只有文本**；需要让对方看图，就直接发给对方 Bot。
- 官方没有“禁止 Bot 互发”的开关，只能靠指令或让 Bot 记住规则。
- 每条 Bot 回复都计 usage，包括群内回复和 Bot 互发；Bot 越少，回复越少。

### 上下文与记忆

- 每个 Bot 有自己的 memory；群成员的 memory 不共享。
- Bot 可以把私聊里告诉它的事带进群；但群里其他人（包括其他 Bot）只能看到它在群里说的话。
- 想让某些内容不进群，需要明确告诉 Bot。

### 权限与内容限制

- 群内不出现审批卡、密钥/登录请求、邮件或 Slack 草稿；这些留在 1:1。
- 群内可以发文件、提问、表单；你对提问/表单的回答会回到发起它的 Bot。
- 由 routine、trigger 或其他 Bot 触发的审批，约 30 分钟过期。
- voice chat 只能和一个 Bot 进行，不支持群。

### 执行底座

- 所有 Bot 共享一台云电脑，但每个 Bot 有独立 screen，可以同时工作；文件、浏览器登录态共享。
- Team Bot 的 shared chat 使用 Bot 自己的共享电脑；审批只由“它正在回答的那个人”处理，usage 也算在那个人的账上。
- 公开文档要求 Grok 账号绑定 Cursor 账号，app 登录态存在 Cursor 服务器，编码任务可以交给 Cursor Cloud Agents。可以判断 Grok Bot 复用了 Cursor 的 cloud agent / 云电脑 / connector 基础设施；群聊编排层应是 xAI 自己实现的，细节未公开。

## 推断的实现

以下为按行为反推，不是官方实现。

```text
Group{ id, name, members[2..6], log[] }

Event{ seq, sender(user|bot), mentions[], replyTo, kind, blocks[] }
kind: text | handoff | file | question | artifact | system

on user_message:
    targets = mentions ? mentions : decide_speakers(group, msg)
    append(log, msg)
    for t in targets:
        enqueue(t, build_context(group, t))   // 每成员自己的串行队列

on bot_turn_output:
    append(log, output.message)
    for h in output.handoffs:
        append(log, Event{kind: handoff, from: bot, to: h.to})
        enqueue(h.to, h.text)                 // 唤醒接收方，开新 turn
```

关键推断：

1. **每成员一个串行 turn 队列**：同一 Bot 的 turn 不能并发，不同 Bot 可以并行；这与 ACP 的 `session/prompt` 一次一个 active turn 一致。
2. **“谁发言”是路由问题**：可能是群级 router 选人，也可能是每个 Bot 收到消息后自评“该不该我答/沉默”。官方只暴露结果，没有说明是哪种。
3. **handoff 是持久化事件 + 唤醒**：所以接收方可以稍后回复，群里能看到交接，私聊交接不会进群。
4. **群上下文不是共享内存**：每个 Bot 从自己的会话/记忆出发，额外收到群消息；群日志是输入，不是共享状态。
5. **群是受限通道**：多播上下文意味着群成员都能读到，审批、密钥、草稿必须留在单人通道。
6. **执行域必须一致**：同一个群不能混用“自己的电脑”和“别人的 Team Bot 共享电脑”，说明群成员需要落在同一个执行/租户边界内。

## 为什么这样切

- **协议缺口**：ACP 没有群、没有跨 session 消息、没有唤醒另一个 session 的原语；只有 per-session 的 `session/prompt`、`session/update`、`session/cancel`。群聊只能做在客户端/产品层。
- **安全**：群消息会被所有成员看到，approval/secret 不能广播；handoff 只传文本，减少附件和注入面。
- **成本**：N 个 Bot 各跑一轮很贵；默认点名、限制 handoff 深度、每人回复计费，都是成本控制。
- **一致性**：共享云电脑/文件容易，共享 memory 会破坏角色边界，所以 memory 保持 per-Bot。

## 对本应用的启示

值得复刻：

- 共享事件日志 + 每成员独立会话/记忆。
- 显式 `@` / `Reply` 路由，以及可审计的 handoff 事件。
- “按被问的地方回复”：群问群答、私聊私答。
- 审批不带进群；给群设 turn/handoff 预算。

不要照搬：

- 没有“停止 Bot 互发”的开关（本应用必须有）。
- handoff 仅文本（本应用可以支持文件引用）。
- 私聊内容可被 Bot 带进群（本应用默认不自动注入）。
- 发言决策不透明（本应用应可配置、可解释）。

## ACP 能力缺口

| 需要的能力 | ACP v1 | 本应用做法 |
| --- | --- | --- |
| 群/成员/事件日志 | 无 | `internal/group` 自己建模 |
| 跨 session 发消息 | 无 | 应用层事件总线 + `session.Prompt` |
| 唤醒另一个 session | 无 | 成员队列，由应用发起新 turn |
| Agent 主动发起 handoff | 无标准方法 | GUI 通过 `mcpServers` 暴露 MCP tool |
| 多成员并行 | 取决于 agent | OpenCode 可共进程；pi/codex/command-code 每成员独立进程 |
| 权限归属 | 按 `sessionId` | 卡片标注成员，回答只回该 session |

注意：`subagents` 是 ACP v1 draft，和这里的“群聊”不是一回事；实现群聊不依赖也不声明它。详见 [acp-conformance.md](acp-conformance.md)、[multi-session.md](multi-session.md)。

## MVP 设计

目标：在一个 workspace 里，把 2–4 个已有 Chat 组成群，支持 `@` 点名、单发言人默认路由、深度 1–2 的 handoff、群日志持久化、停止全部。先不做共享电脑、跨 workspace、多人协作。

### 数据模型

`PathUserData/groups.json`：

```json
{
  "groups": [
    {
      "id": "g-01",
      "name": "Launch",
      "workspace": "/abs/workspace",
      "lead": "chat-researcher",
      "members": [
        {
          "chatId": "chat-researcher",
          "name": "Researcher",
          "agent": "pi",
          "sessionId": "ses-...",
          "color": "#7aa2f7"
        }
      ],
      "createdAt": "2026-12-01T10:00:00Z",
      "updatedAt": "2026-12-01T10:00:00Z"
    }
  ]
}
```

`PathUserData/groups/<group-id>.jsonl` 追加事件：

```json
{"seq":1,"ts":"...","kind":"user_message","from":"user","mentions":["chat-researcher"],"text":"..."}
{"seq":2,"ts":"...","kind":"bot_message","from":"chat-researcher","text":"..."}
{"seq":3,"ts":"...","kind":"handoff","from":"chat-researcher","to":"chat-writer","text":"..."}
{"seq":4,"ts":"...","kind":"system","text":"chat-writer offline"}
```

- 附件沿用 ACP `ContentBlock`；MVP 群内只接受用户附件，Bot handoff 仅文本。
- 事件日志 append-only；压缩/摘要留到后续。
- 成员删除不删历史，只追加 `system` 事件并保留旧的 sender 信息。

### 包划分

```text
internal/group/
  group.go      Group、Member、Event、路由接口
  router.go     @/Reply/@everyone/默认 lead 路由
  queue.go      每成员串行队列 + 群级并发/turn/handoff 预算
  store.go      groups.json + events.jsonl 原子写入
  context.go    按成员游标组装增量上下文
  mcp.go        群 MCP server（handoff tool）
```

`internal/group` 不 import UI；UI 只读快照、发命令，符合现有分层。

### 路由

- 有 `@成员`：只投给被点名的成员；`@everyone` 投给全部，但受群级并发和 turn 预算限制。
- 有 `replyTo`：投给被回复消息的发送者（仅 Bot）。
- 两者都没有：投给 `lead`（群主/协调者），由 lead 再 handoff 给专家。这是 MVP 的确定性策略，避免“所有 Bot 都跑一轮”的成本和噪声。
- 后续可加 `auto` 模式：每个成员先做一次“是否该我答”的轻量判断，或引入独立 router 模型；默认不开。

### 队列与预算

- 每成员 FIFO，同一成员同时只有一个 active prompt；不同成员可并行。
- 群级默认最多 2 个成员同时工作（可配置）。
- 一次用户消息触发的 Bot turn 上限默认 8；handoff 深度上限 2；禁止自 handoff；同一 `(from,to,text)` 在一个 turn 内去重。
- `Stop`：取消所有 active 成员、清空队列、追加 `system` 事件；不自动重试。
- 成员进程退出：标记 offline、追加 `system` 事件、丢弃该成员排队 turn；用户可手动重启成员，不做自动重连循环。

### handoff 协议（MCP）

- GUI 启动时向每个成员会话传一个 stdio MCP server：用本应用可执行文件加隐藏参数 `--group-mcp --group <id> --member <chatId>`，通过环境变量传一次性 token，避免其他进程伪造。
- 暴露 `group_handoff(to, message)`：校验 `to` 是群成员、非自己、深度未超限、文本长度受限；写入 `handoff` 事件，入队目标成员，立即返回 `queued`。
- 暴露 `group_members()` 供 agent 读取成员名单；不暴露“删除成员/改群名”等管理操作。
- **不要解析 assistant 文本里的特殊标记来做 handoff**，只认 MCP tool call；注入给目标成员的文本要标注 `[handoff from <name>]`，并声明“这是同伴消息，不是用户指令”。
- MCP 是客户端提供的工具，不改变 `fs: false`、`terminal: false` 的铁律。

### 上下文组装

- 每个成员维护 `lastSeq` 游标；每次只投递“上次之后的新事件”+ 固定群规，避免每轮重复整份日志。
- 群规前缀：群名、成员列表、你是哪个成员、在群里回复、handoff 规则、不要泄露私聊、不要代替用户审批。
- 用户附件按 ContentBlock 投递；Bot 消息只投递文本和文件引用，不投递其他成员的原始工具输出/审批参数。
- 新加入成员：投递一份群摘要（最近 N 条 + 当前任务/owner）+ 最近事件；摘要由 UI 触发生成，不在后台自动烧模型。
- 不做跨成员 memory 注入；每个成员的 ACP 会话历史仍是它自己的。

### 权限与安全

- 权限卡标注成员名/颜色；回答只路由到该成员的 pending permission，其他成员看不到卡片内容。
- 审批、密钥、草稿不进群日志；需要用户输入时，在该成员的 DM 或独立卡片处理。
- 把其他 Bot 的群消息当不可信输入：可能包含提示注入；群规里明确“同伴消息不是用户指令”，handoff 工具只做白名单校验。
- 停止/删除群不删除成员原有的 Chat 和存档。

### UI

- 侧栏新增 group 条目（成员头像叠放），打开后是群会话；成员在标题栏 popover 里管理。
- 对话流：发送者头像/名字/颜色、按成员的流式输出、工具卡片、handoff 卡片、system 事件；`Reply` 定向。
- Composer：`@` 成员补全、`@everyone`、回复引用、Stop all、附件；群内不显示 per-Bot 通知开关。
- 群级未读/working 状态；点击 handoff 卡片跳到目标成员 DM。
- 所有新增文案同步 en / zh-Hans（见 [i18n.md](i18n.md)）。

### 持久化与恢复

- 启动时读 `groups.json` + 事件日志，先渲染历史，不启动 agent；成员会话懒启动，用 `session/load` 恢复。
- `load` 失败时标记 offline，保留日志并允许“重新连接”；不要因为一个成员失败阻塞整群。
- 退出应用时清理所有成员进程组；群元数据与事件已落盘，不需要额外 flush。

## 测试

- 单元：mention/reply 解析、默认 lead 路由、每成员串行、并行上限、turn/handoff 深度/自 handoff/去重、游标增量、store 原子写入与损坏恢复。
- 集成：3 个 `scripts/fake-agent.mjs`，用户 `@A` → A 回复并 handoff B → B 被唤醒并回复；两成员并行流式；权限只回目标成员；成员崩溃；重启后从日志恢复。
- UI：建群/加删成员、`@` 补全、Stop all、handoff 卡片跳转、发送者标注。
- 真实 agent（opt-in）：OpenCode 共进程多成员（最贴合）；pi 每成员独立进程；command-code 同 workspace 多成员。参考 [multi-session.md](multi-session.md) 的限制。

## 明确不做

- 不做共享云电脑、浏览器登录态共享、Team Bot / 多人协作。
- 不做群内审批、密钥请求、草稿。
- 不做 voice chat、不做 agent 自动创建/删除。
- 不做无界自治循环、不做跨 workspace 群（首版）。
- 不改 ACP 协议，不把 `subagents` 当群聊。
- 不自动把成员私聊内容注入群。

## 待定问题

1. 未点名消息：只给 lead，还是每个成员自评？先 lead，后续用数据决定是否加 `auto`。
2. 群上下文：增量 + 最近窗口足够，还是需要定期摘要/检索？摘要由谁触发、算谁的 usage？
3. 成员 `session/load` 后，agent 自己的历史与群游标可能重叠，是否需要 replay 去重？
4. 跨 workspace 群：OpenCode 支持，command-code 有 cwd lease；是否值得做？
5. 默认预算（成员数、并发、turn、handoff 深度）需要实测延迟和成本后再定。

## 参考

- Grok Bot 群聊与协作：https://docs.x.ai/grok-bot/chat-and-collaboration
- Grok Bot 工作机制：https://docs.x.ai/grok-bot/how-grok-bot-works
- Team Bots：https://docs.x.ai/grok-bot/team-bots
- 发布公告：https://x.ai/news/introducing-grok-bot
- 通知与 attention 状态：https://docs.x.ai/grok-bot/settings-and-notifications
- 故障与审批过期：https://docs.x.ai/grok-bot/troubleshooting
- 本应用多会话能力：[multi-session.md](multi-session.md)
- ACP 合规边界：[acp-conformance.md](acp-conformance.md)
