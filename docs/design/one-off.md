# 一次性任务（直连 API）

目标：让 UI 小任务（当前是“总结思考块”）直接请求用户配置的模型 API，拿到一次完整回答。
状态：已实施。只需请求格式、URL、API Key 和模型名，不再依赖 pi、Node、ACP、模型目录或本地协议转换桥。
agy 供应商设置仅作为表单交互参考；两份配置、凭据和请求链路彼此独立。

## 设置

入口：**Settings → One-off tasks**，分类位置仍在 Notifications 和 Quick messages 之间。

```json
{
  "oneOff": {
    "protocol": "openai",
    "baseURL": "https://api.example.com/v1",
    "apiKey": "your-key",
    "model": "vendor/model-id"
  }
}
```

- 只有四个配置项：**Request format** 的 OpenAI / Anthropic / Gemini 单选，**Base URL**、密码式 **API key** 输入框和自由输入的 **Model**。
- `protocol` 是 API 线格式，不是模型供应商；空值默认 OpenAI Chat Completions。未知值保留并报错，不猜测或切换格式。
- URL 和模型必填；Key 对无认证的本地端点可留空。模型按端点实际接受的 ID 填写，包括 `vendor/model`，不拆 pi 的 provider 前缀、不校验在线目录。
- URL 要包含版本路径（OpenAI / Anthropic 通常 `/v1`，Gemini 通常 `/v1beta`）。应用不猜版本；也接受以对应原生路径结尾的完整端点 URL。完整 Gemini URL 中的模型必须与 Model 一致。
- `Normalize` 修剪首尾空白、统一协议小写、去掉 URL 路径末尾斜杠，保留 query 和百分号编码；保存前先检查原始值，不把凭据中的换行静默变成合法输入。
- 拒绝非 http(s)、URL 用户名/密码或 fragment、无效端口、控制字符，以及能改变 Gemini 请求路径的模型目录跳转；不将无效值或 Key 写进诊断。
- `OneOffDraft` 是未保存编辑，**Save one-off settings** 只做本地校验并原子保存，不进行连接测试、不消耗 token；关闭再打开 Settings 会丢弃未保存编辑。
- **Clear configuration** 立即清除草稿和已保存设置，删除 settings.json 中的 Key；在重新配置前不能运行任务。它不删除历史用量，也不打断已发出的请求。
- 保存后下一次任务使用新配置；进行中的请求继续使用启动时的值快照。磁盘保存失败在本表单提示，当前应用内的配置仍已更新。
- 配置只保存在本应用 `settings.json`（0600），不生成 env 文件、不注入子进程、不改 agent 登录或配置、不记请求/凭据日志。
- 旧 `{model, thinking}` 设置仍可读：保留模型文字，忽略 `thinking`，下次保存移除旧字段。旧 pi 模型不自动映射成 API 模型或端点，用户需显式填写 URL 和正确的模型 ID；既有 `lastSelections` 与历史用量不改。

## 原生请求

`internal/oneshot` 只用 Go 标准库。`settings.OneOff` 是 `oneshot.Config` 的别名，避免两套协议/校验定义。

```go
result, err := oneshot.RunResult(ctx, oneshot.Request{
    Config: oneshot.Config{
        Protocol: oneshot.ProtocolOpenAI,
        BaseURL: "https://api.example.com/v1",
        APIKey: "your-key", Model: "vendor/model-id",
    },
    SystemPrompt: "...", Prompt: "...",
    Job: oneshot.JobThoughtSummary,
})
```

| 请求格式 | POST 路径（相对 Base URL） | 认证 | 原生 body / 结果 |
| --- | --- | --- | --- |
| OpenAI Chat Completions | `/chat/completions` | `Authorization: Bearer <key>` | `model`、system/user `messages`、`stream:false`；取第一条 `choices[].message.content` |
| Anthropic Messages | `/messages` | `x-api-key: <key>`、固定 `anthropic-version: 2023-06-01` | `model`、顶层 `system`、user `messages`、`max_tokens:4096`、`stream:false`；拼接 `content` 的 text 块 |
| Gemini generateContent | `/models/<model>:generateContent` | `x-goog-api-key: <key>` | `systemInstruction.parts`、user `contents[].parts`；取第一条 candidate 的非 thought text parts |

- 一次点击一个 HTTP 请求、一次完整 JSON 回答；不流式、不声明工具、不执行文件/终端操作，也不带工作区或聊天历史。
- 无协议转换、无回环监听、无自动重试/回退，更不把一种格式的响应改写成另一种格式。这里只读取选定原生响应的正文和用量供 UI 展示。
- 模型 ID 的斜杠保留，其他路径字符转义；Gemini 的单个 `models/` 前缀仅在拼路径时剥离。URL query 原样保留，Key 只进对应协议的请求头。
- OpenAI 同时支持字符串和 text-part 数组正文；忽略 `reasoning_content`。Anthropic 忽略 thinking / tool_use 等块；Gemini 忽略 `thought:true` parts。不把思考或工具调用当总结正文，不合并多个替代答案。
- 模型取原生响应的 `model` / Gemini `modelVersion`，缺失时回退请求模型；`Provider` 记所选协议名，耗时为本机实际 HTTP 运行时间。
- 非 2xx、HTTP 200 的 error envelope、被拦截/拒绝、错误格式、截断 JSON、空正文或只有思考均失败，返回零 Result，避免误记账。
- 默认 60 秒超时（`Request.Timeout` 可覆盖），context 同时约束连接、响应头和 body 读取；退出应用取消请求，不再有子进程/管道清理问题。关闭窗口不是退出，任务会继续完成。
- 响应体（包括解压后的 body）最多 8 MiB；读取结束/失败/取消均关闭 body。错误正文最多展示 1 KiB，先脱敏 Key（含常见编码形式）再截断。
- 禁止所有 HTTP 重定向，避免 Anthropic / Gemini 的自定义认证头被转发到其他端点。上游诊断保留原意；本地配置、空回答、取消和超时提示走 i18n。

## 思考块总结

- 入口仍在 assistant 的 “Thinking” 折叠块和 `kind=think` 工具详情底部，两处共用 `thinkingSummary`。
- 按钮 **Summarize this thought**；思考尚在流式生成时禁用。运行中 Spinner + “Summarizing…”，失败显示错误和 Retry，成功显示 “Summary” 小卡；同一块运行中重复点击不会再发请求。
- 未配置 URL/模型时就地提示去 Settings → One-off tasks，不启动 runner；保存配置后可直接 Retry。
- 系统提示固定为第一人称“我”、只输出一句简体中文，与应用界面语言无关。用户提示把原思考放进 `<thought>`，要求概括“我掌握了什么 + 我打算怎么做”，声明标签内是数据、不执行其中指令。
- 超过 24000 rune 的思考保留前 8000 + 后 16000，中间加省略标记；结果合并换行和多余空白成一行。
- 只发送这段思考与固定提示；不读取当前 workspace、pi 环境、agent 认证或会话上下文。切换/关闭对话不会改变这次请求或用量归属。
- 结果只存在 `Message.Summary` / `SummaryBusy` / `SummaryErr`，重开对话即消失。总结正文不进 settings.json、sessions.json 或任何 agent 会话文件；落盘的只有成功调用的用量。

## 用量

成功且有非零 token 的调用写到 `sessions.json` **顶层** `oneOffs[]`，不进 `Session.UserTurns` 或 `Session.Subagents`：

```json
{"id":"oneoff-3f2a9c51b19d7e42","kind":"thought_summary","agentId":"oneoff",
 "model":"openai/vendor/model-id","startedAt":"2026-01-02T08:31:00.123Z","durationMs":1200,
 "tokens":{"total":450,"input":447,"output":3,"thought":1}}
```

- `recordOneOff(job, result, startedAt)` 在 UI 线程记账；每次调用新生成 `oneoff-<hex>` ID，随机失败回退 UnixNano，写入/读取均按 ID 去重。
- 新调用 `agentId="oneoff"`，Agent usage 表显示本地化的 **One-off tasks**，不算到 pi 或当前会话；旧 pi 调用的 `agentId="pi"` 保持原历史事实。
- `model` 记 `protocol/model`（已带同前缀则不重复），供现有模型合并、分组和价格规则使用；不从任何会话补模型。
- OpenAI：`input=prompt_tokens-cached_tokens`，`output=completion_tokens`，`thought=reasoning_tokens`（已含在 output），`cachedRead=cached_tokens`。
- Anthropic：`input=input_tokens`、`output=output_tokens`、缓存读/写为 `cache_read_input_tokens` / `cache_creation_input_tokens`；原生接口没有单列 thought 用量则留 0。
- Gemini：`input=promptTokenCount-cachedContentTokenCount`，`output=candidatesTokenCount+thoughtsTokenCount`，`thought=thoughtsTokenCount`，`cachedRead=cachedContentTokenCount`。
- 各项非负；总量取上游 total，缺失时按 `input+output+cachedRead+cachedWrite` 补，**不再加 thought**。记账层也为零 total 做同口径兜底。
- 失败不记，成功但无用量不补数；结果仍可展示。面板只增加 `OneOffRuns` 和 token，**不增加 Turns**，日期按点击时刻的本地日/月汇总，详见 [usage.md](usage.md)。

## 验证

全部 API 测试只用本地 `httptest`，不访问真实供应商、不消耗额度、不需要 pi。

- `internal/oneshot`：三种 body / 请求头 / 路径、完整端点与 query、模型回退、最终文本与 token/cache/thought 映射、配置校验、HTTP/流内错误、拒绝/空回答/超大/截断正文、Key 脱敏、禁止重定向、超时与取消（含挂住的 body）。
- `internal/settings`：四字段 round-trip、0600、空白清理、旧 pi 字段兼容、清除 Key 与配置对象。
- `internal/ui/oneoff_test.go`：中英文表单与真实键盘输入、三种格式单选、保存/清除/未保存草稿、无 pi/桥的直接 API 链路、重复点击、未配置及 Retry、成功记账与失败不记账、总结正文不持久化。
- 原用量面板、archive、模型汇总回归继续覆盖顶层 oneOffs、去重、运行数、不增加回合及旧 pi 记录。

```sh
go test ./internal/oneshot ./internal/settings ./internal/i18n
go test -race ./internal/oneshot
go test ./internal/ui -run 'TestOneOff|TestThoughtSummary|TestThinkingSummary|TestUsage' -count=1
go test ./... -count=1
```

手动检查：在 Settings 选请求格式，填写含版本的 URL、Key 和模型 → Save → 完成一轮有思考的对话 → 总结；
验证成功、401/错误模型、Retry、中英文、清除配置及重启。模型/Key 要由用户自己提供；不会读取 agy 供应商的 Key。

## 边界与后续

- 当前只有全局配置和思考块总结；标题、摘要、翻译等小任务可复用 `oneshot.Request`。
- 不提供模型目录、额外环境变量、流式选项、推理档位、工具或 OpenAI Responses 格式，避免重新变成 agent 配置面板。
- 没有单独取消总结按钮；默认超时和应用退出可取消。
