# 单进程多会话调查

调查时间：2026-11-13（pi / command-code），2026-11-30 补 OpenCode 实测，2026-12-04 补 Antigravity 协议摸底。对象：ACP 协议、Command Code `1.88.5`（本机 `command-code acp`）、vendored pi-acp `0.4.0` fork（`resources/agents/pi-acp/pi-acp.bundle.mjs`）、OpenCode `2.4.3`（本机 `opencode acp`）。command-code / pi 的结论来自静态检查源码；OpenCode 的结论来自运行时并发测试（单进程多会话、并发 prompt、跨 cwd、cancel、close、load、list）。

## 结论

| 层级 | 一个进程多个 ACP 会话 | 限制 |
| --- | --- | --- |
| ACP 协议 / SDK | 支持 | 每个请求自带 `sessionId`，协议本身不限制数量 |
| Command Code 1.88.5 | 支持，可并发 prompt | 所有活动会话必须共用同一个 cwd；换工作区要新起进程 |
| vendored pi-acp 0.4.0 fork | 不支持并发 | `session/new` / `load` / `resume` 会关闭此前所有会话，只保留最新一个；`piAcp/session/*` 只是同进程内换会话（要 rekey），不是并发 |
| OpenCode 2.4.3 | 支持，可并发 prompt，**可跨 cwd** | `session/close` 会丢弃从未发过 prompt 的空会话（之后 `load` 报 not found） |
| Antigravity 1.5.22 | 未做并发测试；`agy acp` 有 `--process-per-session` 开关 | 本应用按每会话独立进程接入，不共享 |
| 当前 GUI | pi / command-code / codex / agy 每会话独立进程；OpenCode 每个 agent 一个共享进程 | 见 [features.md](features.md#多会话)；OpenCode 走 `session.Shared` |

## ACP 协议

- `session/new` 每次返回新的 `sessionId`，之后的 `session/prompt`、`session/cancel`、`session/update`、`session/request_permission` 都用它区分会话。
- SDK 的 `AgentSideConnection` 只是把每次 `session/new` 交给 agent 的 `newSession()`，没有“一个连接只能一个会话”的约束。
- 多会话能否并行，取决于 agent 实现；客户端不应假设一定支持。

## Command Code

`command-code/dist/cli.mjs` 的 `createAcpServer()`：

- 用 `Map<sessionId, session>`（`n`）保存活动会话；`openSession()` 创建 agent session 后 `n.set(id, session)`，`handleNewSession()` 不清空已有会话，`handleCloseSession()` 只删指定 id。
- 每个会话有独立的 `agent`、`prompting`、`activeTurn`、权限集合和 usage；`handlePrompt()` 只检查该会话自己的 `prompting`，所以不同会话可以同时跑 prompt。
- cwd 由模块级 `createCwdLease()` 约束：同一时刻只允许一个规范化后的 cwd，但允许多个会话共享它（引用计数）。跨 cwd 创建/加载会返回 `-32602`：

  ```text
  This cmd acp process serves <heldCwd>; start another for <cwd>
  ```

  所有会话关闭后 lease 归零，进程可以换到新 cwd。已有 session id 在 `attachSession()` 里还会校验 load 的 cwd 必须与打开时一致。
- `session/list` 由 CLI 自己扫描磁盘，与活动会话无关；`session/close` 会 dispose 该会话的 agent。

因此同一 workspace 可以在一个 `command-code acp` 进程里开多个会话；跨 workspace 必须另起进程。这与 [command-code.md](command-code.md) 中“进程只服务一个工作区”的现有记录一致。

## pi-acp（vendored 0.4.0 fork）

`pi-acp.bundle.mjs` 的 `PiAcpAgent`：

- `sessions = new SessionManager`，内部 `sessions = new Map`；每个会话各自 spawn 一个 `pi --mode rpc` 子进程（`PiRpcProcess`），持有独立的 pi 会话文件和 cwd。
- 但 `newSession()`、`loadSession()`、`resumeSession()` 在创建/恢复目标会话后都会调用：

  ```js
  this.sessions.closeAllExcept(session.sessionId, preexistingSessionIds)
  ```

  `preexistingSessionIds` 是调用前的会话列表，所以结果是：**新会话保留，此前所有会话被 dispose 并从 Map 删除**。
- `session/close` 可以单独关闭指定会话（`this.sessions.close(id)`）；`dispose()` 关闭全部。
- `lastSessionCwd` 是进程级字段，会被最近一次 `new/load/resume` 改写；只有 `session/list` 省略 cwd 时才作为默认过滤条件，不影响已有会话的 cwd。

实际语义是“可以反复创建会话，但同一进程同时只有一个活会话”：第二次 `session/new` 会让第一个会话的 pi 子进程退出，之后只能靠 `session/load` 重新拉起。pi 的会话文件仍保存在磁盘上，因此历史不会丢。

fork 额外把 pi 的 `new_session` / `fork` / `clone` 暴露成私有 ACP 方法 `piAcp/session/new`、`piAcp/session/fork-messages`、`piAcp/session/fork`、`piAcp/session/clone`（`Agent.extMethod`，`initialize.agentCapabilities._meta.piAcp.sessionControl` 公告）。它们在同一 pi 子进程内切换会话文件，返回新的 pi 会话 id；ACP 的 `sessionId` 随之改变，客户端必须按旧 id 上的 `_meta.piAcp.rekey` rekey。它们**不**改变 `closeAllExcept` 的限制：同一进程仍只有一个活会话，也不能并发 prompt。详见 [pi-fork.md](pi-fork.md) 与 [acp-conformance.md](acp-conformance.md)。

## OpenCode（2.4.3 实测）

单个 `opencode acp` 进程可以同时持有多个会话，实测全部通过：

- **并发 prompt**：同一进程里两个 `session/new`（一个指向 `wsA`，一个指向 `wsB`）同时 `session/prompt`，两次请求在 0 ms 内先后发出，`session/update` 按 `sessionId` 交错到达，两边都返回 `stopReason: end_turn`，证明是真正的并行而不是串行排队。
- **没有 cwd lease**：与 Command Code 不同，同一进程里不同 cwd 的会话可以共存；不需要按工作区分进程。
- **per-session cancel**：`session/cancel` 是通知（无 `id`），只作用于指定 `sessionId`：取消侧返回 `stopReason: "cancelled"`，另一个会话继续跑到 `end_turn`。
- **per-session close**：`session/close` 只关闭指定会话，其它会话的流不受影响；已发过 prompt 的会话关闭后仍可 `session/load`（同进程和重启进程都实测成功）。
- **load / list 互不阻塞**：一个会话正在 prompt 时，`session/new`、`session/load`、`session/list` 均可并发调用；`session/list` 返回的是磁盘/服务层的全部会话（本例 100 条），与活动会话无关。
- **模型/effort/mode 按会话隔离**：`session/set_config_option` 只改目标会话；同一进程里
  A 用 `opencode-go/hy4`+`high`+`plan`、B 用 `opencode/big-pickle`+`default`+`build` 并发跑，
  磁盘记录（`session_v2.model`、`session_message` 的 `model-switched` 与 assistant
  `modelID/providerID`）证实每次请求用的是各自会话的模型。`session/load` 保留各会话的选择，
  新会话回到默认值。
- `session/request_permission` 带 `sessionId`，权限分发与 Command Code 相同，按会话路由。

两个坑：

- `session/cancel` 必须按 ACP v1 发成**通知**；发成带 `id` 的请求会得到 `-32601 "Method not found": session/cancel`。本应用 `internal/session` 已按通知发送。
- `session/close` 会丢弃从未发过 prompt 的空会话，之后 `session/load` 返回 `-32602 "session not found"`；发过消息的会话不受影响。GUI 关闭空草稿时不要依赖之后的 `load` 复活它。

架构上 `opencode acp` 只是 stdio 适配层，会拉起 `opencode serve --stdio --port 0` 子进程；会话实际由 OpenCode 自己的服务管理，所以多会话是服务层能力，不是 ACP 适配层临时凑的（见 [opencode.md](opencode.md#进程与清理)）。

## 对 GUI 的影响

- 当前实现：pi / command-code / codex / agy 每个 `Chat` 执行一次 `session.Start`（每会话一个进程）。
- OpenCode 已改为共享进程（`internal/session/shared.go` + `internal/ui/shared.go`）：
  - `StartShared` 只做 spawn + initialize，是进程容器（anchor）；`Shared.Attach` 用 `session/new` 或 `session/load` 创建会话并返回一个 `*Session` 视图，视图的 `Close` 只 detach 自己（`session/close`），`Shared.Close` 才杀进程组。
  - `session/update` 按 envelope 的 `sessionId` 路由到视图；Attach 返回前到达的更新按 id 缓存（上限 256）并在注册时补发，`available_commands_update` 和 load 重放不会丢。
  - `session/request_permission` 按请求的 `sessionId` 路由（OpenCode 用父会话 id，子代理工具也落在父会话）。子代理流优先走 `opencode/session/child_update` 私有通知，按 `rootSessionId` 路由到拥有该会话的视图（Attach 前的通知同样缓存）；未启用私有通道时仍按父信封上的 `_meta.opencode/child-session` 路由工具调用（见 [opencode.md](opencode.md#子代理与消息分组)）。
  - `session/load` / `session/new` 换了 id 时重新登记（rekey）；同一 id 二次 Attach 会被拒绝（避免两个视图争同一会话）。
  - OpenCode 在 `session/load` 响应之前就重放完整历史（例如 80+ 条消息可产生 400+ 条 `session/update`）；共享进程按目标 session id 标记 in-flight `session/load`，期间缓存完整重放，不受普通 orphan 缓冲的 256 条上限截断，加载失败时丢弃。否则早期用户消息和工具卡会静默丢失（见 [opencode.md](opencode.md)）。
  - 生命周期：共享进程崩溃、应用退出时关闭；Refresh agents 只关闭没有视图在用的进程（有会话时保留，避免踢下线）；单个会话 Force stop 只 detach。
  - 空闲 sleeper 不处理共享会话（`canHibernate` 直接返回 false）：共享进程已经常驻，关闭单个会话不释放运行时，只会让下次发送重放 `session/load`。共享进程的 cwd 是第一个会话的工作区，其它会话各带自己的 cwd。
  - 崩溃影响：OpenCode 进程挂掉会一起断开该 agent 的所有会话（`OnExit` 逐个通知视图）；这是共享进程的取舍。
- 若未来想共享进程：
  - Command Code：可按 workspace 复用进程（同一 cwd），跨 workspace 继续新建；需要把进程按路由归属到会话，并处理一个进程内多会话的权限/取消/usage 分发。
  - pi：需要修改 pi-acp（去掉或放宽 `closeAllExcept`）才能并发；否则共享进程只能串行切会话。私有 `piAcp/session/*` 已能在同一进程内换会话，但仍是单活会话。
  - OpenCode：不需要改 agent、也不需要按 cwd 分组，可以直接尝试一个 agent 进程承载多个会话；但要处理 `session/close` 空会话不可恢复、以及进程内多会话的权限/取消/usage 分发。
- 不要仅凭协议支持就假设 pi 能并发；以 vendored bundle 的实际行为为准。

## 复核方法

```bash
# Command Code：查 createAcpServer / openSession / createCwdLease
python3 - <<'PY'
import re
s=open('/Users/reed/.npm-global/lib/node_modules/command-code/dist/cli.mjs').read()
for pat in ['createAcpServer','createCwdLease','handleNewSession']:
    print(pat, [m.start() for m in re.finditer(pat,s)])
PY

# pi-acp：查 SessionManager / closeAllExcept
python3 - <<'PY'
import re
s=open('resources/agents/pi-acp/pi-acp.bundle.mjs').read()
for pat in ['SessionManager','closeAllExcept','async newSession']:
    print(pat, [m.start() for m in re.finditer(pat,s)])
PY
```

## Antigravity（1.5.22 协议摸底，未做并发）

`agy acp` 的 subcommand 带 `--process-per-session`（"Serve each session from an isolated
worker process"），说明它有多会话形态（每会话一个 worker）。本应用没有验证同进程并发
prompt。本次只验证了单会话的 `session/new` / `set_config_option` / `set_mode` /
`session/list` / `session/load`（见 [agy.md](agy.md)），没有跑两个会话的并发 prompt，
因此不把 Antigravity 列进“已验证多会话”的 agent，也不启用 `session.Shared`。

本应用对 `agy` 使用 `SharedProcess: false`：每个 Chat 一个 `agy acp` 进程，崩溃只影响
自己的会话，休眠/唤醒走通用的 `session/load` 路径。
