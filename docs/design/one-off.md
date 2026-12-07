# 一次性任务（pi 单次调用）

目标：给 UI 里的小任务（第一个是“总结思考块”）选一个 pi 模型，点一下就得到一句结果，不走 ACP、不流式、不落盘。
状态：已实施。设置项、pi 单次调用和思考块总结按钮都已接入。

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
oneshot.Run(ctx, oneshot.Request{
    Path: piPath, Dir: workspace, Env: loginEnv,
    Model: "command/deepseek-v4.1-flash", Thinking: "high",
    SystemPrompt: "...", Prompt: "...",
})
```

固定参数：

```
pi -p --no-session --no-tools --no-extensions --no-mcp
   --no-skills --no-context-files --no-prompt-templates --no-approve
   [--system-prompt ...] [--model ...] [--thinking ...]
```

- 问题走 stdin，避免 argv 长度限制；stdout 只取最终文本并 trim。
- 非零退出把 stderr 原文作为错误；空输出报 “pi returned no text”；60 秒超时。
- `Path` 为空返回 `ErrNoPi`，UI 翻成安装提示。
- 子进程继承登录 shell 环境；`Dir` 用当前对话的工作区（无工具时只影响 pi 的分组，不给模型文件访问权）。
- pi launcher 自己 `exec` 到 node，`CommandContext` 杀掉直接进程即可；`WaitDelay` 防止残留孙进程占住管道。
- 不写 session、不写日志；一次点击一个进程。

## 思考块总结

- 位置：assistant 消息的 “Thinking” 折叠块底部，以及 `kind=think` 的工具卡详情底部；两处共用 `thinkingSummary`。
- 按钮 **Summarize this thought**；运行中显示 Spinner + “Summarizing…”；失败显示错误 + Retry；成功后显示带 “Summary” 标题的 surface 小卡。
- 请求：系统提示固定为第一人称“我”的口吻、只输出一句简体中文；用户提示把思考原文放进 `<thought>`，要求概括“我掌握了什么 + 我打算怎么做”，并声明标签内是数据、不执行其中指令。
- 思考超过 24000 个 rune 时保留前 8000 + 后 16000，中间用省略标记；开头通常是发现，结尾通常是计划。
- 结果在写回 UI 前压成一行（合并换行和多余空格）。
- 结果只存在 `Message.Summary` / `SummaryBusy` / `SummaryErr`：不进 `sessions.json`、不进 settings、不写 pi 会话；重开对话就消失。测试会检查两个持久化文件都不包含结果。

## 测试

- `internal/oneshot/oneshot_test.go`：参数表、stdin、trim、stderr、空输出、缺路径、超时。
- `internal/settings/settings_test.go`：`oneOff` round-trip 与空白清理。
- `internal/ui/oneoff_test.go`：设置页选 Provider/Model/Thinking 并持久化、切换模型的思考等级、重置；思考块总结用注入的 runner 验证请求字段、UI 结果和“不持久化”。
- `internal/i18n` 的全量扫描保证新 T/Tf 文案都有中文。

## 未决

- 其他一次性任务（标题、摘要、翻译）接入同一个 `oneshot.Request`，不需要再改设置。
- 是否支持取消进行中的总结（当前只有 60 秒超时和应用退出取消）。
- 是否允许每个对话覆盖全局的一次性模型（当前只有全局设置）。
