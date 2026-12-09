# pi 简单对话（不走 ACP）

目标：向 pi 提一个问题，拿到最终文本，当普通聊天用。不要求流式，不调用工具，不经过 pi-acp。
状态：pi 非 ACP 入口的调研结论，不是当前一次性任务的实现。设置里的 One-off tasks / 思考块总结已改为直接请求 OpenAI / Anthropic / Gemini API，不再启动 pi，见 [one-off.md](one-off.md)。本文的实测环境为 pi 1.7.0 / macOS，默认模型 `command/deepseek-v4.1-flash`。

## 结论：三种非 ACP 入口

| 方式 | 进程模型 | 多轮 | 取结果 | 适用 |
| --- | --- | --- | --- | --- |
| `-p` print | 一次一进程 | 靠 `--session-id` | stdout 纯文本 | 一次性问答、标题/摘要 |
| `--mode json` | 一次一进程 | 靠 `--session-id` | `message_end` 事件 | 一次性但要结构化/要用量 |
| `--mode rpc` | 长驻 | 天然 | `agent_settled` + `get_last_assistant_text` | 长驻聊天窗口 |

只执行一次就用 print：stdout 拿文本、退出码判失败，不用解析协议。RPC 只在需要多轮记忆、长驻进程、`abort`/`set_model` 时才划算（启动实测 0.13 s，每轮只有模型延迟）。json 介于两者之间：一次性但想要结构化字段时用。

**通过 pi CLI 调用且需要用量时用 `--mode json`**：`-p` 的 stdout 只有纯文本，读不到 `usage` / `provider` / `model` / `durationMs`；可以从最后一条 assistant `message_end` 同时取文本和用量。`--mode json` 本身就是一次性运行，不要再叠 `-p`。当前 `internal/oneshot` 已改为原生 HTTP API，不解析 pi JSONL。

## 先关掉工具和上下文

`--no-tools` 时系统提示的 tools 段就是 `(none)`，模型看不到任何工具；再关掉资源发现，才不会把 AGENTS.md、docs、扩展提示注入进去：

```sh
pi -p --no-session \
  --no-tools --no-extensions --no-mcp \
  --no-skills --no-context-files --no-prompt-templates \
  --system-prompt "You are a helpful assistant." \
  --model provider/id --thinking high
```

- 复用用户自己的 `~/.pi/agent`：模型、供应商、凭据都沿用，不需要应用代登录。
- 启动路径用现有的 `agent.Environment.PiPath`（绝对路径）。它可能是 npm shim，也可能是 `~/.pi/agent/bin/pi` 这个 managed launcher；后者会自己找到安装目录和自带的 Node，所以不要再拼 `node bundle.mjs`。
- 不加 `--no-session` 则落盘到 pi 的 session 目录；加 `--session-id <id>` 可指定会话（实测两轮记住同一个数字）。

## 指定模型

三种模式共用同一组参数（实测 1.7.0）：

- `--model provider/id`：精确选择；也接受模糊匹配和 `:thinking` 后缀（`--model deepseek/deepseek-v4.1-flash:high` 实测 `thinkingLevel=high`）。
- `--provider <name>`：只能和 `--model` 一起用，用于消歧。
- `--thinking off|minimal|low|medium|high|xhigh|max`：按模型能力钳制；本例模型不支持 off/minimal，传 `off` 实际跑成 `low`。
- `--api-key <key>`：临时 key，必须配 `--model`，否则直接报错退出 1；不给就用 `~/.pi/agent/auth.json` 或 provider 环境变量。
- 不给 `--model` 就用 pi 的默认模型（`~/.pi/agent/settings.json` 的 `defaultModel` / 当前选择）。

模糊匹配可能命中别的供应商：实测 `--model gpt-5` 命中了已配置的 OpenAI 账号并返回 404。GUI 选模型请传 `provider/id` 精确值。模型是否真的生效可以看 `--mode json` 里 assistant `message_end` 的 `model` / `provider` / `thinkingLevel`。

模型列表用 `pi --list-models`：纯文本表格（provider / model / context / max-out / thinking / images），实测 0.17 s，没有 JSON 输出，GUI 下拉需解析表格，或直接复用现有 ACP 模型列表。

## 方案 A：print（一次性）

一次性调用的推荐写法：stdin 传问题、`--model` 固定模型，stdout 就是答案（实测含启动约 2.8 s；进程启动约 0.1–0.3 s，其余是模型时间）。

```sh
printf '%s' "$question" | pi -p --no-session \
  --no-tools --no-extensions --no-mcp \
  --no-skills --no-context-files --no-prompt-templates \
  --system-prompt "You are a helpful assistant." \
  --model provider/id --thinking high
```

- stdout = 最终 assistant 文本 + 一个 `\n`；诊断和错误走 stderr。
- `stopReason` 为 `error`/`aborted` 时退出码 1，错误原文在 stderr（实测 401：stdout 为空）。文档另注明 `length`（被输出上限截断）仍会打印部分文本，但退出码非 0。
- 问题可以放 argv，也可以用 stdin；两者同时给时只按 argv 处理（实测 stdout 只有 argv 的答案）。长文本建议 stdin，避免 argv 上限。
- 多轮：第一轮 `--session-id chat-abc`（不存在就创建，stderr 会有一条 Warning），后续 `--session chat-abc`；配合 `--session-dir` 可指定目录。实测第二轮能正确答出第一轮记住的数字，每轮 2.1–3.1 s（含进程启动与读历史）。

Go 侧一次调用的最小形态：

```go
cmd := exec.CommandContext(ctx, env.PiPath,
  "-p", "--no-session", "--no-tools", "--no-extensions", "--no-mcp",
  "--no-skills", "--no-context-files", "--no-prompt-templates",
  "--system-prompt", "You are a helpful assistant.",
  "--model", modelID, "--thinking", thinking)
cmd.Stdin = strings.NewReader(question)
var stdout, stderr bytes.Buffer
cmd.Stdout, cmd.Stderr = &stdout, &stderr
if err := cmd.Run(); err != nil { /* 非 0：stderr 是错误原文 */ }
```

## 方案 B：json（一次性 + 结构化）

`--mode json` 逐行输出事件，首行是 `session` 头，之后是 `message_start/update/end`、`turn_end`、`agent_end`、`agent_settled`。

- 非流式只需要 `message_end`（`role: "assistant"` 的权威内容）或 `agent_end.messages` 的最后一条 assistant。取多条时用**最后一条**：它才是“最终回答”，与 `-p` 的输出一致。
- 同一条 `message_end` 带 `provider` / `model` / `usage` / `durationMs`：`usage.reasoning` **已经包含在 `output` 里**（pi 文档明写不要重复加），所以总量用 `totalTokens`，缺失时按 `input+output+cacheRead+cacheWrite` 补，不要再加 `reasoning`。
- 解析要容错：非 JSON 行（噪声）、截断行、字段类型不对的行直接跳过，别让一行坏数据让整次调用失败。
- 失败轮次：`message_end.message.stopReason = "error"`，并带 `errorMessage`；此时进程**退出码仍是 0**，必须自己检查 `stopReason`，不能只看退出码。
- `agent_end` 之后还可能有自动重试/排队工作，`agent_settled` 才是本轮结束。

## 方案 C：RPC（长驻才需要）

一次问答不必用 RPC：它多出 JSONL 解析、`id` 关联和进程保活，换来的能力（多轮、`abort`、运行时换模型）一次性场景用不到。需要时再把同一套启动参数换成 `--mode rpc`。

```sh
pi --mode rpc --no-session --no-tools --no-extensions --no-mcp \
  --no-skills --no-context-files --no-prompt-templates
```

stdin 写命令、stdout 读 JSONL、stderr 只放日志；每条记录一行，按 `id` 关联 response（启动时没有任何 header，第一条就是 response）。一次问答的完整交互：

```json
{"id":"1","type":"prompt","message":"记住数字 42，只回复 ok"}
{"id":"1","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}
... 事件流：message_update / message_end / turn_end / agent_end ...
{"type":"agent_settled","aborted":false}
{"id":"2","type":"get_last_assistant_text"}
{"id":"2","type":"response","command":"get_last_assistant_text","success":true,"data":{"text":"ok"}}
```

- 不流式就忽略 `message_update`，只等 `agent_settled`；文本可直接取最后一条 assistant `message_end`，或再发 `get_last_assistant_text`（会跳过失败/仅工具调用的消息）。
- `prompt` 的 `success` 只表示“已受理”；`disposition` 为 `started` / `queued` / `handled`。运行中再发 `prompt` 会报错，除非带 `streamingBehavior: "steer" | "followUp"`——聊天 UI 串行化发送即可。
- 失败：`message_end.stopReason = "error"` + `errorMessage`；`get_last_assistant_text` 返回空对象（`text` 缺失或为 null）。
- 其他可用命令：`abort`（会等空闲后返回）、`get_state`（模型/思考强度/消息数）、`set_model`、`set_thinking_level`、`images` 字段（base64 + mimeType）、`new_session`。
- 落盘：去掉 `--no-session` 并加 `--session-id <id>` 即可持久化（实测生成 `<dir>/<timestamp>_<id>.jsonl`）。

## Go 接入要点

- 复用 `internal/agent.Environment.PiPath` 与登录 shell 环境（`dirsOf(PiPath, NodePath)` 已在 `ensurePath` 里）。
- print 模式直接 `bytes.Buffer` 收 stdout 即可；只有 json / RPC 需要按行读：`bufio.Reader.ReadBytes('\n')`（或扩容的 `bufio.Scanner`），不要按 Unicode 行分隔符切。stderr 始终单独收集，别混进协议流。
- 退出：关闭 stdin → 等进程自己退 → 超时再杀进程组；直接复用 `internal/session` 的 `configureProcess` / `signalGroup`（Setpgid + `kill(-pid)`）。
- 没有工具就没有权限请求，天然满足 `fs:false` / `terminal:false`；仍然不代登录、不捆绑 Node。

## 与 ACP 的关系

这条路径完全绕过 ACP，`docs/design/acp-conformance.md` 的能力协商规则不适用；它也不产生 tool call、plan、权限弹窗等 ACP 事件。一次性调用（标题/摘要/单问单答）用 print；通过 pi CLI 需要用量或结构化字段时用 `--mode json`；需要多轮记忆的极简对话再用 RPC。

## 未决

- 是否在 GUI 增加独立“简单对话”入口，还是只用于内部一次性调用（标题、摘要）。
- 会话是否落盘、落在哪，是否与 ACP 会话共用历史和 UI 状态。
- 模型列表来源：解析 `pi --list-models` 表格，还是复用现有 ACP 的模型列表；选中后统一传 `--model` / `--thinking`。
