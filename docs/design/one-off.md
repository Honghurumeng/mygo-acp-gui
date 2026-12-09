# 一次性任务（直连 API）

目标：让 UI 小任务（当前是“总结思考块”）直接请求用户配置的模型 API，拿到一次完整回答。
状态：已实施。只需请求格式、URL、API Key 和模型名，不再依赖 pi、Node、ACP 或本地协议转换桥。
可手动获取上游模型列表并下拉选择，也可始终手填模型名；设置中提供真实的简短问答测试。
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

- 仍只保存四个配置项：**Request format** 的 OpenAI / Anthropic / Gemini 单选，**Base URL**、密码式 **API key** 和 **Model**。模型区域同时提供 **Fetch models**、**Fetched models** 下拉框和始终可编辑的模型名输入框；下方有 **Test API**。
- `protocol` 是 API 线格式，不是模型供应商；空值默认 OpenAI Chat Completions。未知值保留并报错，不猜测或切换格式。
- 保存、问答测试和实际任务要求 URL 和模型；获取列表只要求 URL，不要求已填模型。Key 对无认证的本地端点可留空。模型按端点实际接受的 ID 填写，包括 `vendor/model`，不拆 pi 的 provider 前缀，也不要求出现在获取的列表中。
- URL 要包含版本路径（OpenAI / Anthropic 通常 `/v1`，Gemini 通常 `/v1beta`）。应用不猜版本；也接受以对应原生路径结尾的完整端点 URL。完整 Gemini URL 中的模型必须与 Model 一致。
- `Normalize` 修剪首尾空白、统一协议小写、去掉 URL 路径末尾斜杠，保留 query 和百分号编码；保存前先检查原始值，不把凭据中的换行静默变成合法输入。
- 拒绝非 http(s)、URL 用户名/密码或 fragment、无效端口、控制字符，以及能改变 Gemini 请求路径的模型目录跳转；不将无效值或 Key 写进诊断。
- `OneOffDraft` 是未保存编辑，**Save one-off settings** 只做本地校验并原子保存，不进行连接测试、不消耗 token；关闭再打开 Settings 会丢弃未保存编辑。
- **Clear configuration** 立即清除草稿和已保存设置，删除 settings.json 中的 Key，同时清除列表、测试状态并取消设置面板中的请求；在重新配置前不能运行任务。它不删除历史用量，也不打断已发出的思考块总结。
- 保存后下一次任务使用新配置；进行中的请求继续使用启动时的值快照。磁盘保存失败在本表单提示，当前应用内的配置仍已更新。
- 配置只保存在本应用 `settings.json`（0600），不生成 env 文件、不注入子进程、不改 agent 登录或配置、不记请求/凭据日志。
- 旧 `{model, thinking}` 设置仍可读：保留模型文字，忽略 `thinking`，下次保存移除旧字段。旧 pi 模型不自动映射成 API 模型或端点，用户需显式填写 URL 和正确的模型 ID；既有 `lastSelections` 与历史用量不改。

## 模型列表与问答测试

### 获取与选择模型

- **Fetch models** 显式使用当前未保存草稿，直接 GET 所选格式的原生 `<base>/models`，不读取 agent 或 agy 的目录、凭据，也不后台自动获取。
- OpenAI 读 `data[].id`，认证为 `Authorization: Bearer`；Anthropic 读 `data[].id`，发送 `x-api-key` 和 `anthropic-version: 2023-06-01`；Gemini 读 `models[].name`，发送 `x-goog-api-key`。Gemini 去掉单个 `models/` 前缀，能力字段非空时只保留支持 `generateContent` 的模型；兼容未提供能力字段的上游。
- Anthropic 根据 `has_more` / `last_id` 以 `after_id` 翻页；Gemini 根据 `nextPageToken` 以 `pageToken` 翻页。只替换本机生成的分页参数，保留其余原始 query；不跟随上游任意 next URL，不猜测其他格式或版本。
- 获取时接受 API root，也能从完整的 `/chat/completions`、`/messages`、Gemini `/models/<id>:generateContent` 地址推导同级目录路径；已以 `/models` 结尾时直接 GET。生成动作仍使用原有生成路径，日常配置推荐填写含版本的 API root。
- 模型 ID 修剪、过滤空值/控制字符/不安全路径、去重并排序。成功后显示在下拉框中，**不自动选择或覆盖原模型**；点选或键盘选择只更新同一份 `OneOffDraft.Model`，还需显式 Save 才能用于之后的任务。
- 下拉框为空时禁用，模型输入框始终可用。404、无目录、空列表或失败均就地提示手填；不阻止使用、测试或保存手填 ID。同一端点刷新失败保留之前成功的列表和当前模型。
- 异步执行，运行时 Spinner + “Fetching models…” 并禁用重复获取。默认总超时 20 秒，最多 32 页、10000 条原始条目、累计 8 MiB 正文；循环/无效分页、超限或任何一页失败都不返回部分列表。共用生成请求的认证、取消、错误脱敏、禁止重定向与 body 关闭逻辑。

### 测试 API

- **Test API** 直接使用当前未保存的 URL、Key、请求格式和模型，经同一个 `oneshot.RunResult` 发一次真实生成请求；不自动保存配置，也不先获取模型目录。
- 问题随 UI 语言：英文 “What is 2 + 3? Answer in one short sentence.”，中文「2 加 3 等于多少？请用一句简短的话回答。」；不是只发 `hello`，不携带系统工具、聊天历史或工作区。
- 页面明确提示测试可能消耗 token，显示实际测试问题。运行时 Spinner + “Testing API…”、禁用重复测试；有效非空回答显示成功与耗时（毫秒）、可选择复制的 **Test response** 卡片。测试检查原生响应有效且有正文，不对算术答案做额外打分。
- 失败显示本地化提示与脱敏的上游错误，可再次点击测试；失败和空回答不记账。测试回复仅内存保留，展示最多 2000 rune，不写 settings 或会话历史；成功且有用量按 `kind=api_test` 记入顶层一次性任务账本。
- 列表、测试和保存各有独立状态。修改 URL / Key / 格式取消两个面板请求并清掉目录和测试；仅改模型保留目录，但取消并清掉旧模型的测试。重新打开 Settings 或 Clear 同样取消面板请求、丢弃临时结果；这些操作不取消已发出的思考块总结。
- 请求捕获草稿快照，UI 用 generation 和配置比较忽略晚到结果，旧回复不能覆盖新编辑。已成功完成、但因随后编辑不再展示的测试仍按实际运行模型记用量；退出应用取消全部请求。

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

- 每次生成动作一个 POST、一次完整 JSON 回答；不流式、不声明工具、不执行文件/终端操作，也不带工作区或聊天历史。模型列表的 GET 分页独立于生成。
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

思考块总结和设置面板问答测试，成功且有非零 token 的调用均写到 `sessions.json` **顶层** `oneOffs[]`，不进 `Session.UserTurns` 或 `Session.Subagents`；模型列表 GET 不消耗生成 token、不记账：

```json
{"id":"oneoff-3f2a9c51b19d7e42","kind":"thought_summary","agentId":"oneoff",
 "model":"openai/vendor/model-id","startedAt":"2026-01-02T08:31:00.123Z","durationMs":1200,
 "tokens":{"total":450,"input":447,"output":3,"thought":1}}
```

- `recordOneOff(job, result, startedAt)` 在 UI 线程记账；`kind` 为 `thought_summary` 或 `api_test`。每次调用新生成 `oneoff-<hex>` ID，随机失败回退 UnixNano，写入/读取均按 ID 去重。
- 新调用 `agentId="oneoff"`，Agent usage 表显示本地化的 **One-off tasks**，不算到 pi 或当前会话；旧 pi 调用的 `agentId="pi"` 保持原历史事实。
- `model` 记 `protocol/model`（已带同前缀则不重复），供现有模型合并、分组和价格规则使用；不从任何会话补模型。
- OpenAI：`input=prompt_tokens-cached_tokens`，`output=completion_tokens`，`thought=reasoning_tokens`（已含在 output），`cachedRead=cached_tokens`。
- Anthropic：`input=input_tokens`、`output=output_tokens`、缓存读/写为 `cache_read_input_tokens` / `cache_creation_input_tokens`；原生接口没有单列 thought 用量则留 0。
- Gemini：`input=promptTokenCount-cachedContentTokenCount`，`output=candidatesTokenCount+thoughtsTokenCount`，`thought=thoughtsTokenCount`，`cachedRead=cachedContentTokenCount`。
- 各项非负；总量取上游 total，缺失时按 `input+output+cachedRead+cachedWrite` 补，**不再加 thought**。记账层也为零 total 做同口径兜底。
- 失败不记，成功但无用量不补数；结果仍可展示。面板只增加 `OneOffRuns` 和 token，**不增加 Turns**，日期按点击时刻的本地日/月汇总，详见 [usage.md](usage.md)。

## 验证

全部 API 测试只用本地 `httptest`，不访问真实供应商、不消耗额度、不需要 pi。

- `internal/oneshot`：三种 body / 请求头 / 路径、完整端点与 query、模型回退、最终文本与 token/cache/thought 映射、配置校验、HTTP/流内错误、拒绝/空回答/超大/截断正文、Key 脱敏、禁止重定向、超时与取消（含挂住的 body）。`models_test.go` 另测三种原生目录、无需模型的校验、完整路径/编码/query、去重/过滤、Anthropic/Gemini 分页、无接口/空目录/畸形格式、失败无部分列表、分页与响应上限、脱敏/重定向/取消。
- `internal/settings`：四字段 round-trip、0600、空白清理、旧 pi 字段兼容、清除 Key 与配置对象。
- `internal/ui/oneoff_test.go`：中英文表单与真实键盘输入、三种格式单选、保存/清除/未保存草稿、无 pi/桥的直接 API 链路、重复点击、未配置及 Retry、成功记账与失败不记账、总结正文不持久化。
- `internal/ui/oneoffchecks_test.go`：真实 Settings 滚动面板中三协议 × 中英文的获取 → 下拉选择 → 简短问答测试 → 保存；无目录/空目录的手填回退、下拉键盘与无障碍、未保存配置快照、重复检查、编辑/重开/清除后的取消与旧结果隔离、成功测试用量/失败不记、临时列表与回复不持久化、退出取消两个原生 HTTP 请求。
- 原用量面板、archive、模型汇总回归继续覆盖顶层 oneOffs、去重、运行数、不增加回合及旧 pi 记录。

```sh
go test ./internal/oneshot ./internal/settings ./internal/i18n
go test -race ./internal/oneshot
go test ./internal/ui -run 'TestOneOff|TestThoughtSummary|TestThinkingSummary|TestUsage' -count=1
go test ./... -count=1
```

手动检查：在 Settings 选请求格式，填写含版本的 URL 和 Key → Fetch models → 下拉选模型 → Test API，确认简短问题和实际回复 → Save → 完成一轮有思考的对话 → 总结；
再验证无目录接口时手填模型也能测试/保存、401/错误模型、Retry、中英文、检查期间修改配置/重开面板、清除配置及重启。模型/Key 要由用户自己提供；不会读取 agy 供应商的 Key。

## 边界与后续

- 当前只有全局配置、可选上游模型列表、设置问答测试和思考块总结；标题、摘要、翻译等小任务可复用 `oneshot.Request`。
- 不提供在线模型目录、自动模型探测、额外环境变量、流式选项、推理档位、工具或 OpenAI Responses 格式，避免重新变成 agent 配置面板。
- 没有单独取消总结按钮；默认超时和应用退出可取消。
