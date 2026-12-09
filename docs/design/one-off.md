# 一次性任务（pi 单次调用）

目标：给 UI 里的小任务（第一个是“总结思考块”）选一个 pi 模型，点一下就得到一句结果，不走 ACP、不流式、结果不落盘。
状态：已实施。设置项、pi 单次调用和思考块总结按钮都已接入；成功的调用会把 token 用量记进 `sessions.json`。

## 设置

`settings.json` 新增一个独立对象，和 ACP 会话的 `lastSelections` 分开：

```json
{
  "oneOff": {
    "model": "command/deepseek-v4.1-flash",
    "thinking": "high"
  }
}
```

- `model` 是 pi CLI 的 `provider/model`，空值表示用 pi 的默认模型。
- `thinking` 是 pi 的思考等级，空值表示用模型默认；pi 会按模型能力钳制。
- 字段只 trim，不校验目录：模型可能被移除或未登录，错误在点击任务时展示，不让旧设置阻塞设置页。
- `persistSettings` 每次选择立即写入；`Use pi's default` 清空两个字段。

设置分类叫 **One-off tasks**（`settingsSectionOneOff`），位置在 Notifications 和 Quick messages 之间。

## 模型选择器

复用输入框的同一套组件和数据，不另建模型目录：

- 模型列表来自 pi 的 ACP 发现缓存 `AgentConfigs[agent.PiID]`；每个模型的思考等级来自 `AgentModelConfigs[pi][model]`（启动/打开模型面板时已有的探测）。
- 绘制直接调 `modelColumn`、`modelItem`、`modelProviders`、`modelChoices`、`configChoiceName`，外观和输入框的模型面板一致，只有 Provider / Model / Thinking 三列，没有 Agent、Mode。
- 切换模型时，若新模型有缓存就用缓存里的默认思考等级；没有缓存就清空思考等级，避免把上一个模型的等级套到新模型上（与 composer 的 stale thinking 处理一致）。
- Provider 列只是过滤器（`oneOffProvider`，仅绘制期状态，不持久化）。
- 三列选择器共用一圈 1 DIP 边框和 8 DIP 圆角，列与列之间用 1 DIP 分割线分开；`Refresh` 与 `Use pi's default` 两个按钮也带边框，避免在设置页里看起来像纯文字。
- 顶部显示当前选择（模型名用 ACP 的显示名），没有选择时显示 “Using pi's default model”。
- `Refresh` 调 `probeAgentConfig(pi, true)`；空列表时提示“登录 pi 后刷新”。设置页打开时不主动探测，避免重复启动进程。

## 单次调用

新增 `internal/oneshot`，不依赖 ACP 会话：

```go
result, err := oneshot.RunResult(ctx, oneshot.Request{
    Path: piPath, Dir: workspace, Env: loginEnv,
    Model: "command/deepseek-v4.1-flash", Thinking: "high",
    SystemPrompt: "...", Prompt: "...", Job: oneshot.JobThoughtSummary,
})
```

固定参数：

```
pi --mode json --no-session --no-tools --no-extensions --no-mcp
   --no-skills --no-context-files --no-prompt-templates --no-approve
   [--system-prompt ...] [--model ...] [--thinking ...]
```

- 用 `--mode json` 而不是 `-p`：`-p` 只打印纯文本，拿不到用量。`--mode json` 本身就是一次性运行，所以**不**再叠 `-p`。
- 问题走 stdin，避免 argv 长度限制；stdout 只有 JSONL，诊断仍走 stderr，两路不混。
- 文本取**最后一个** `role == "assistant"` 的 `message_end`：把 `content` 里所有 `{"type":"text"}` 块拼起来 trim（`content` 是字符串的旧版 pi 也吃）。这与 `pi -p` 的“最终回答”语义一致。
- 用量从同一条 `message_end` 取：`provider` / `model` / `usage` / `durationMs`（缺失时用 `timestamp` 兜底，再不行 0）。字段映射 `Input` / `Output` / `CachedRead` / `CachedWrite` 直取，`Thought = reasoning`，`Total = totalTokens`。
- **`reasoning` 已经包含在 `output` 里**（pi 自己的 docs/message-types.md 明写 “do not add it again”），所以 `Total` 缺失时按 `input+output+cacheRead+cacheWrite` 补，**不加 `reasoning`**。`Thought` 只作明细展示，和 ACP `thoughtTokens` 的口径不同。
- 解析容错：非 JSON 行、缺字段、类型不对的行一律跳过，不让一行坏数据毁掉整次调用；支持跨读取块的长行和没有换行符的尾行，内存里只保留当前未完成行、最后一条 assistant 文本与用量，不留全部事件。
- 非零退出把 stderr 原文作为错误；空文本报 “pi returned no text”；默认 60 秒超时（`Request.Timeout` 可覆盖）；`Path` 为空返回 `ErrNoPi`，UI 翻成安装提示。
- `--mode json` 的另一个坑：失败的回合写在流里（`message.stopReason = "error"` + `errorMessage`），进程**退出码仍是 0**。所以 `RunResult` 还看 `stopReason`：`error` / `aborted` 当成失败（优先用 `errorMessage`，否则 stderr），`length` 仍当可用结果（只是被输出上限截断）。不这样处理的话，一次 401 会被记成一笔带用量的“成功”总结。
- `Run(ctx, Request) (string, error)` 保留，内部就是 `RunResult` 取 `.Text`，签名与错误语义不变，老的调用点和测试不受影响。
- 子进程继承登录 shell 环境；`Dir` 用当前对话的工作区（无工具时只影响 pi 的分组，不给模型文件访问权）。
- 不写 pi session、不写日志；一次点击一个进程。

### 退出与超时

- stdout 接到增量 JSONL `io.Writer`，由 `os/exec` 的复制 goroutine 解析；Writer 只做内存操作，不等待其它 reader/goroutine。`cmd.Wait()` 等正常 stdout/stderr 完整排空后才返回，随后解析无换行符的尾行、读取结果和 stderr；不额外启动解析 goroutine，也不把整个 stdout 收集到 buffer。
- `WaitDelay = 2s` 约束 **exec 管理的** I/O：直接进程退出或 context 取消后，最多再等待这段管道收尾时间，必要时关闭管道并等待复制 goroutine 全部退出。不能用 `StdoutPipe → 同步读到 EOF → Wait`：外部读取不受 `WaitDelay` 控制，后代只继承 stdout 就能阻塞超时返回及 `App.Shutdown` 的 `cleanup.Wait`。也不能并发竞跑 `Wait` 和 `StdoutPipe` 读取，否则正常快速输出可能被提前关管道截断。
- Unix：启动时 `Setpgid` 创建以子进程 PID 为 ID 的独立进程组；deadline / 外部 context cancel 用 `SIGKILL` 清理整个组，不向 GUI 继承的进程组发信号。`Wait` 返回后还会清理原进程组，覆盖父进程已正常退出、context watcher 已结束但残留后代仍占管道的情况。主动脱离该组的后代不保证被终止，但其继承管道仍由 `WaitDelay` 有界关闭。
- `Request.Timeout` 是执行 deadline，不是零额外时间的硬返回期限：取消后可能还有最多 2 秒的 I/O 收尾；父进程先退出时，收尾从退出开始计时，不必等很长的请求 timeout。超时保持 “pi timed out after …” 错误；未超时但被强制关闭管道则保留 `exec.ErrWaitDelay`（stderr 有诊断时仍优先用 stderr），即使已经读到答案也不返回成功结果或用量。外部取消保留原有进程/等待错误语义。
- Windows：新进程组；取消时尝试有 2 秒上限的 `taskkill /PID <pid> /T /F`，失败回退到直接 `Process.Kill`（因此可能额外花这 2 秒）。父进程已退出后不再用旧 PID 调 `taskkill`，避免 PID 复用误杀；没有 Job Object 时不能保证清理已脱离父进程的孤儿，但继承 stdout/stderr 仍受 `WaitDelay` 约束，不阻塞应用收尾。其它平台保留直接进程 Kill 和管道收尾上限。

## 思考块总结

- 位置：assistant 消息的 “Thinking” 折叠块底部，以及 `kind=think` 的工具卡详情底部；两处共用 `thinkingSummary`。
- 按钮 **Summarize this thought**；运行中显示 Spinner + “Summarizing…”；失败显示错误 + Retry；成功后显示带 “Summary” 标题的 surface 小卡。
- 请求：系统提示固定为第一人称“我”的口吻、只输出一句简体中文；用户提示把思考原文放进 `<thought>`，要求概括“我掌握了什么 + 我打算怎么做”，并声明标签内是数据、不执行其中指令。
- 思考超过 24000 个 rune 时保留前 8000 + 后 16000，中间用省略标记；开头通常是发现，结尾通常是计划。
- 结果在写回 UI 前压成一行（合并换行和多余空格）。
- 结果只存在 `Message.Summary` / `SummaryBusy` / `SummaryErr`：总结结果不进 `sessions.json`、不进 settings、不写 pi 会话；重开对话就消失。测试会检查两个持久化文件都不包含结果文本（落盘的只有用量，见下节）。

## 用量记录

一次成功的一次性任务（目前只有 `thought_summary`）会把这次运行烧掉的 token 记进 `sessions.json` **顶层**的 `oneOffs[]`，让用量面板把它算进来。

```json
{"id": "oneoff-3f2a9c51b19d7e42", "kind": "thought_summary", "agentId": "pi",
 "model": "command/deepseek/deepseek-v4.1-flash",
 "startedAt": "2026-01-02T08:31:00.123Z", "durationMs": 1200,
 "tokens": {"total": 450, "input": 447, "output": 3, "thought": 1, "cachedRead": 0, "cachedWrite": 0}}
```

- 位置：顶层 `oneOffs[]`，和 `sessions[]` 并列。**不放进** `Session.Subagents`（它不是子代理，也没有父回合），也不塞进 `UserTurns`（没有第几个用户回合这种语义）。这类调用不属于任何会话，所以也不该为它在侧栏长出一条会话记录。
- 写入点：`internal/ui/oneoff.go` 的 `startThoughtSummary` 在 UI 线程（`a.Post`）里调 `a.recordOneOff(chat, job, result, startedAt)`；`recordOneOff` 追加一行并 `saveArchive()`。传入的 `chat` 不参与用量记录，调用返回时对话已切换/关闭也不影响记账。
- `Job`：`oneshot.Request.Job` 说明这次调用是什么任务（现在是 `thought_summary`，将来会有 `title` 等），留空按 `oneoff` 落盘。
- 幂等：`id` 是每次运行现生成的 `oneoff-<hex>`，由 `internal/ui/archive.go` 的 `newOneOffID()` 独立生成，不引新依赖。默认将 8 字节随机值编码为 16 位十六进制，随机读取失败时回退到当前 `UnixNano` 的十六进制值。写入前按 id 查重；`archive.cleanOneOffs` 读盘时同样按 id 去重、丢掉空 id / 无 tokens / 全零行、负 `durationMs` 归零。
- `model` 是这次运行真正用的 `provider/model`（`result.Provider + "/" + result.Model`，`Model` 已带同前缀就不重复拼）；为空就留空，面板显示 `unknown`——一次性任务没有会话可以“回退会话 model”。
- `tokens.total` 用 pi 的 `totalTokens`，为 0 时按 `input+output+cachedRead+cachedWrite` 兜底，**不含 `thought`**；`thought` 只是明细。
- 失败不记：`ErrNoPi`、超时、非零退出、空文本、流内的 `stopReason=error/aborted` 都不写盘。`StartedAt` 是点击时刻（UTC，RFC3339Nano），面板按它算本地日期。
- 面板口径：进 `usage.Entry` 时标 `OneOff=true`，只加 `usage.Tokens.OneOffRuns` 和各项 token，**不加 `Turns`**，和子代理一致；模型按 `provider/model` 并入同名行，所以价格与分组规则不变。汇总行尾段是 `· N one-off runs`，选中行详情有 `One-off runs` 一行。详见 [usage.md](usage.md)。

## 测试

- `internal/oneshot/oneshot_test.go`：参数表（必须是 `--mode json`、不能有 `-p`）、工作名归一、stdin、trim、stderr、空输出、缺路径、超时；`TestRunResultReadsUsage` 用假 pi 输出带噪声行的 JSONL，钉住最后一个 assistant 文本、`provider`/`model`/`durationMs`/`cost` 与 `Thought == reasoning` 且 `Total` 不重复加 reasoning；`TestRunStillReturnsText` 确认 `Run` 的老语义没变。
- `internal/oneshot/process_unix_test.go`：假 pi 启动只继承 stdout（stdin/stderr 重定向）的 lingering descendant；覆盖 1 秒 deadline、外部 context cancel（父进程仍运行 / 已退出）、父进程正常退出且请求 timeout 很长时由 `WaitDelay` 有界返回；同时验证独立进程组与父/子进程已终止。PID 文件、独立 watchdog 和测试 cleanup 保证回归失败也会清理后代并等待 runner 退出；管道收尾之外留出系统启动/调度容差，Linux 容器里的已退出 zombie 不误判为仍在运行的任务。
- `internal/oneshot/stream_test.go`：1 / 7 / 32 KiB / 64 KiB 读取块下的长 JSONL 行、噪声和无换行尾行；假 pi 快速输出数 MiB 事件后跟长尾行，钉住最终文本、模型和全部 usage 元数据，防止 `Wait` 截断正常流或遗漏尾行。以上均不使用真实 pi/API。
- 本包验证：`go test ./internal/oneshot`、`go test -race ./internal/oneshot`；可用 `go test ./internal/oneshot -run 'StdoutOnlyDescendant|TestRunTimesOut' -count=10` 重复超时/取消/残留管道测试。进程回归为 Unix-only；Windows 需另外实机验证 tree cleanup 回退。
- `internal/settings/settings_test.go`：`oneOff` round-trip 与空白清理。
- `internal/ui/oneoff_test.go`：设置页选 Provider/Model/Thinking 并持久化、切换模型的思考等级、重置；`TestThinkingSummaryRunsOneOffOnceAndDoesNotPersist` 用注入的 runner 验证请求字段（含 `Job`）、UI 结果和“总结结果不持久化”；`TestThoughtSummaryRecordsOneOffUsage` 断言顶层 `oneOffs[]` 恰好一行、`kind` / `model` / tokens / 可解析的 `StartedAt`，并确认没有污染 `userTurns` 与 `subagents[]`；`TestThoughtSummarySkipsFailedOneOff` 断言失败不记账。
- `internal/archive/archive_test.go` 的 `TestCleanOneOffs`：去重、丢空 id、丢无 tokens、负 duration 归零、round-trip；`internal/usage` 的 `TestAggregateCountsOneOffRuns` 与 `internal/ui/usagepanel_test.go` 的 `TestUsageCountsArchivedOneOffs` 钉住面板口径。
- `internal/i18n` 的全量扫描保证新 T/Tf 文案都有中文。

## 未决

- 其他一次性任务（标题、摘要、翻译）接入同一个 `oneshot.Request`，不需要再改设置。
- 是否支持取消进行中的总结（当前只有 60 秒超时和应用退出取消）。
- 是否允许每个对话覆盖全局的一次性模型（当前只有全局设置）。
