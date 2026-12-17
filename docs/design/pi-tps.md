# pi token 速度扩展（acp-gui-tps）

## 目标与结论

pi 终端里的 `tokens-per-second.ts` 在状态栏显示本轮输出速度。本仓库把它改名为 `acp-gui-tps.ts`，像 `acp-gui-subagent.ts` 一样作为内置扩展嵌进二进制，安装到 pi 的用户扩展目录，只在 pi agent 的 ACP 链路里生效（`PI_ACP=1`）。

与原扩展不同，这里**不做实时文本估算**：速度只按每条 assistant message 自己的生成窗口（`message_start` 到 `message_end`）用 provider 真实的 `usage.output` 计算，再按窗口时长加权汇总到整轮。工具执行、权限等待、重试间隔都不计入分母，所以显示的是上游模型的生成速度，而不是包含工具时间的整轮吞吐；代价是第一条 assistant message 结束前没有数字。

GUI 在运行中的浮动计时 pill 里显示 `Working 12s · ⚡ 38.2 tok/s`，回合结束时在 `Took` 行追加 `· ⚡ 42.1 tok/s`；最终速度写进 `sessions.json` 的 `userTurns[].tps`，重启或 `session/load` 重放后仍能显示。其他 agent 不安装这个扩展，也不显示速度。

不把 pi 的所有 `ctx.ui.setStatus` 都当界面文案：只有 key 为 `acp-gui-tps` 的结构化 JSON 会被消费。用户自己的 `tokens-per-second.ts` 仍会在 ACP 下加载并使用 key `tps`，两者按键隔离，不会把彩色文本混进 GUI 的解析。

## 安装与门禁

- 文件：`internal/agent/piextension/acp-gui-tps.ts`（`//go:embed` 到 `internal/agent/piextension.go`）。
- 发现流程开始、探测任何 agent 之前，`App.discover` 在找到 pi 时把两个内置扩展都写进 `<agent-dir>/extensions/`：
  - `acp-gui-subagent.ts`
  - `acp-gui-tps.ts`
- `<agent-dir>` 的解析顺序、`managed by ACP GUI` 文件头、同目录临时文件 + rename 原子写、内容相同不重写、拒绝覆盖非本应用文件、只清理自己前缀下带标记的旧命名文件，均复用子代理扩展的安装逻辑（`internal/agent/piextension.go` 的 `installPiExtension`）；每个扩展只清理自己的前缀。
- 安装失败只写 pi 的 agent 日志（`[tps] …`），不阻塞发现或连接。
- 扩展工厂最前面检查 `if (process.env.PI_ACP !== "1") return;`。终端直接运行的 pi 不加载它，仍用用户自己的 `tokens-per-second.ts`；只有 pi-acp 启动的 pi 子进程会注册事件处理器。

## 计算（每条 assistant message 的生成窗口）

- `agent_start`：如果上一轮已 `agent_settled`（新回合），清零累计；同一轮里重试或排队继续导致的再次 `agent_start` 继续累计同一轮。发出 `state: "running"` 的初始快照（速度 0）。
- `message_start`：assistant 消息开始时记录该条消息的生成起点。
- `message_end`：assistant 消息结束时，若 `usage.output > 0` 且记录了起点，则：
  - `totalOutput += usage.output`（含 thinking / tool call 等全部输出 token，与 provider 计量一致）；
  - `totalGenMs += max(1, now - messageStart)`；
  - 立即发一条 `state: "running"` 快照。
  - 没有 `usage`、`usage.output <= 0` 或没有起点的消息不参与累计。
- `message_update`：不监听，不做任何文本长度估算。
- `agent_settled`：发出 `state: "settled"` 的最终快照，并标记本轮结束（下一次 `agent_start` 重新计数）。
- `session_start` / `session_shutdown`：清空状态（`ctx.ui.setStatus` 传 `undefined`）。

速度 = `totalOutput / (totalGenMs / 1000)`，即各条 assistant message 的 `usage.output / 生成窗口时长` 按窗口时长加权平均。窗口是 pi 的 `message_start`（provider 响应流打开）到 `message_end`，包含该次请求自己的首 token 等待，但不包含消息之间的工具执行、权限等待和重试间隔。

与原扩展的差异：

- 不再给文本上 TUI 主题色：RPC 模式下的 GUI 自己决定颜色，payload 保持纯 JSON。
- 去掉 5 秒后变灰/追加“(上一轮)”的定时器：GUI 的 `Took` 行本身就是持久化的 muted 行，不需要在状态里区分上一轮。
- 去掉实时文本估算、100ms 节流和 `message_update` 监听：只在 `agent_start` / `message_end` / `agent_settled` 这些有真实数据变化的时刻发快照，相同 JSON 不重复发。
- `agent_start` 不再无条件清零：同一 ACP 回合可能包含多次 run（重试、溢出恢复、排队 continue），在 `agent_settled` 之前保持累计。

## 传输通道

1. 扩展调用 `ctx.ui.setStatus("acp-gui-tps", JSON.stringify(report))`。
2. pi 的 RPC 模式把 `setStatus` 输出成 `extension_ui_request`：`method: "setStatus"`、`statusKey`、`statusText`（清空时 `statusText` 缺失）。
3. vendored pi-acp fork 在 `handleExtensionUiRequest` 里对 `acp-gui-` 前缀的 `statusKey` 发一条只带私有 metadata 的 `session_info_update`（其他 key 被丢弃，避免第三方/用户旧扩展 `tps` 的消息洪泛）：

   ```json
   {"sessionUpdate":"session_info_update",
    "_meta":{"piAcp":{"status":{"key":"acp-gui-tps","text":"{\"state\":\"running\",...}"}}}}
   ```

   `statusText` 缺失时写 `"text": null`。`setStatus` 是 fire-and-forget，fork 不回 `extension_ui_response`。
4. `internal/session/events.go` 把 `_meta.piAcp.status` 解析成 `Event.Status{Key, Text}`；空文本表示清除。
5. `internal/ui/tps.go` 的 `applyPiStatus` 只接受 `agent.PiTPSStatusKey`（`acp-gui-tps`），解析 JSON；格式错误、未知 key、其他扩展的 `tps` 都安静忽略。

payload 结构：

```json
{"state":"running","tps":38.2,"tokens":1200,"elapsedMs":3100}
```

- `state`：`running` / `settled`。
- `tps`：保留一位小数的输出 token/秒，由本轮已结束的 assistant message 加权得出；没有任何已结束消息时为 0（GUI 隐藏）。
- `tokens`：本轮已计入的 `usage.output` 累计。
- `elapsedMs`：本轮已计入的生成窗口累计毫秒，**不是**从 `agent_start` 起的整轮墙钟时间；`tps ≈ tokens / (elapsedMs / 1000)`。

## GUI 显示与持久化

- **运行中**：`internal/ui/turntimer.go` 的浮动 pill 在 `Working 12s` 后追加一个 muted 文本 `· ⚡ 38.2 tok/s`；基础 `Working …` 文本仍是独立节点，既有测试和布局不受影响。第一条 assistant message 结束前 `tps` 为 0，pill 只显示 `Working …`；之后显示最近一次 `message_end` 的加权平均，直到下一次更新。
- **回合结束**：`internal/ui/app.go` 的 `turnSummaryText` 在 `Took 5.4s` 后、结束钟点前插入 `· ⚡ 42.1 tok/s`，tooltip 也带同一段。没有速度的 agent/回合保持原样，不显示占位。
- **状态竞争**：`agent_settled` 的状态可能先于或晚于 prompt 结果到达。先到时记在 `turnState.tps`，写 `Took` 行时带入；晚到且 `Took` 行已存在时，`applyPiStatus` 直接补写该行的 `TPS` 并更新存档。
- **存档**：`userTurns[].tps` 由 `recordUserTurnTPS` 写入（`internal/ui/archive.go`），读取时负数/NaN/Inf 归零（`internal/archive/archive.go`）。`applyReplayTimes` 把 `tps` 放回重放用的 `replayTurn`，`applyReplayDurations` 生成的 `Took` 行恢复同一数值。
- 清空状态只清当前 `turnState.tps`（隐藏运行中的 pill），不改已经写入的 `Took` 行。
- 只有 pi 会发送这个 key，其他 agent 的 `Took` 行和 pill 不显示速度。

## 测试

- `internal/agent/piextension_test.go`：`acp-gui-tps.ts` 的安装路径、受管标记、幂等、与子代理扩展及用户扩展并存、单文件与 `PI_ACP` 门禁、status key 与 Go 常量一致；`testdata/pi_tps_harness.mjs` 用假时钟加载真实扩展，断言 handler 集合不含 `message_update`/`turn_end`/`agent_end`、首条消息按 `message_start`→`message_end` 计算、工具间隔不计入、无 usage 消息不计入、同轮多次 `agent_start` 继续累计、`agent_settled` 最终值、settled 后新回合清零，以及未设 `PI_ACP` 时不注册处理器。
- `pi-acp-main/test/component/session-events.test.ts`：`setStatus` 转成 `session_info_update._meta.piAcp.status`，`null` 表示清除，且不回 `extension_ui_response`。
- `internal/session/events_test.go`：`_meta.piAcp.status` 的 key 修剪、文本保持、`null` 清空和缺失时为空。
- `internal/ui/tps_test.go`：`formatTPS`、只消费自己的 key、非法 JSON 忽略、清空状态、settled 状态补写 `Took` 行与 `sessions.json`、运行中 pill 显示速度、重放恢复速度；`turnsummary_test.go` 覆盖带速度的 label/tooltip；`internal/archive/archive_test.go` 覆盖 `tps` 清洗。
- 手工验证：pi 会话发送一轮，第一条 assistant message 结束后 pill 才出现 `⚡ … tok/s`，结束后 `Took` 行带速度且重启/打开存档仍保留；带工具调用的回合数字不被工具耗时拖低；终端 pi 或用户自己的 `tokens-per-second.ts` 不应覆盖 GUI 的数值；其他 agent 不出现速度。

## 已知限制

- 速度只来自这个内置扩展，其他 agent 没有数据；用户若删除或禁用 `acp-gui-tps.ts`，GUI 只是不显示速度。
- 生成窗口从 pi 的 `message_start`（provider 响应流打开）到 `message_end`，包含该条请求的首 token 等待；不包含工具执行、权限等待、请求前的重试/压缩/连接准备。
- 只有 `usage.output > 0` 且有完整窗口的 assistant message 参与加权；provider 不报告 usage 的消息会被跳过，整轮都为 0 时不显示速度。
- 同一 ACP 回合内若 pi 经过多次 run（重试、溢出恢复、排队继续），这些 assistant message 都计入同一轮直到 `agent_settled`。
- `_meta.piAcp.status` 是 fork 私有字段，其他 ACP 客户端会忽略；`session/load` 不重放临时状态，恢复依赖本地存档的 `tps`。
