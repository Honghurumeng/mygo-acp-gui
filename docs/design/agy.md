# Antigravity（agy）集成

## 结论

Google Antigravity CLI（`agy`）支持 ACP。`agy acp` 是一个 ACP v1 server
（`protocolVersion: 1`），本机 2026-12-04 用 `agy 1.5.22` 跑通：`initialize` →
`session/new` → `session/set_config_option` → `session/set_mode` → `session/list` →
`session/load`。`session/prompt` 的协议流程也通；不配供应商时本机账号返回
“You do not have a valid license of this product” 的普通 assistant 文本（见“已知限制”），
配置网关供应商后不再经过 license 检查。

| 项 | 值 |
| --- | --- |
| agent id | `agy` |
| 显示名 | Antigravity |
| 启动 | `<agy> acp`；供应商开启时用 gateway 模式（`AGY_ACP_ENABLE_GATEWAY_AUTH` + `AGY_LLM_GATEWAY_*`，可选 `--env-file`）；供应商开启时（含纯 Gemini）`AGY_LLM_GATEWAY_URL` 指向本地回环桥 |
| 登录 | `agy acp --login`（只展示，不代登录）；供应商开启时改用 ACP `authenticate("gateway")` |
| Node | 不需要（自带安装器发布的独立二进制） |
| 更新检测 | 读官方 auto-updater 的纯文本 manifest（非 npm；失败在侧栏提示，见“版本与更新”） |
| 进程模型 | 每个会话一个 `agy acp` 进程（不共享） |

## initialize 实测

请求与本应用 `DefaultClientCapabilities` 一致（`fs` / `terminal` 关闭；另有 ACP v1 draft 的
`subagents` 和 OpenCode 私有 `_meta`，Antigravity 忽略未知字段）：

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}
```

响应（2026-12-04，`agy 1.5.22`；省略 `authMethods` 里的 description 以外的 `_meta`）：

```json
{"jsonrpc":"2.0","id":1,"result":{
  "protocolVersion":1,
  "agentCapabilities":{
    "loadSession":true,
    "load_session":true,
    "promptCapabilities":{"image":true,"audio":false,"embeddedContext":true},
    "sessionCapabilities":{"resume":{},"close":{},"load":{},"list":{},"additionalDirectories":{}},
    "session_capabilities":{"resume":{},"close":{},"load":{},"list":{},"additionalDirectories":{}},
    "auth":{"logout":{}},
    "_meta":{"antigravity":{"tier":true,"systemPrompt":{"append":true}}}},
  "agentInfo":{"name":"Antigravity ACP Server","version":"1.5.22"},
  "authMethods":[
    {"id":"oauth-personal","name":"Log in with Google","description":"Log in with your Google account"},
    {"id":"oauth-business","name":"Log in with Gemini Enterprise","description":"Log in with your Gemini Enterprise account"},
    {"id":"gemini-api-key","name":"Gemini API key","description":"Use an API key with Gemini Developer API"},
    {"id":"agent-platform","name":"Gemini Enterprise Agent Platform","description":"Use Gemini Enterprise Agent Platform (formerly Vertex AI) with Application Default Credentials"}]}}
```

要点：

- `agentCapabilities` 没有 `fs` / `terminal`，与本应用 `fs: false`、`terminal: false` 的铁律兼容。
- 本应用在 `initialize` 额外声明 `clientCapabilities.elicitation = {"form":{}}`（ACP v1 稳定的
  form elicitation 能力）。agy 只有看到它才会把 `ask_question` 走 `elicitation/create`；
  不声明时 agy 会退回一条纯文本 `agent_message_chunk`（编号选项列表）并结束回合。
- `loadSession: true` + `sessionCapabilities.load`：休眠/唤醒和存档会话走通用 `session/load`
  路径；实测在新进程里 `session/load` 会先重放 `user_message_chunk` / `agent_message_chunk`
  再返回，和 pi / OpenCode 一样由 `resetConversation` + `replaying` 处理。
- `session_capabilities`（snake_case）是旧字段别名，客户端只读 camelCase，忽略重复项。
- `promptCapabilities.image` / `embeddedContext`：支持图片和嵌入上下文，走通用 composer。
- `_meta.antigravity` 是 Antigravity 私有扩展（`tier`、可追加 system prompt 的提示），
  本应用不解析，也不发送对应能力。
- `auth` 只有 `logout`；未开启供应商时本应用不调用 `authenticate`，登录由用户在自己的终端完成（开启供应商时按上文调用 `authenticate("gateway")`）。

## 登录与认证

`agy` 的凭据由其自己管理（系统 keyring；也可用 `GEMINI_API_KEY` 或 ADC，见
<https://antigravity.google/docs/install>）。设置面板里的供应商（见下节）是唯一的例外：
它只把用户显式填写的变量交给本应用启动的 agy 子进程。除此之外，本应用只做两件事：

- 需要登录时展示 `authMethods` 的名称/描述；
- 提供可复制的登录命令 `agy acp --login`（CLI 为 ACP 终端认证提供的入口：交互登录后退出）。

不代登录、不内嵌终端、不读取或写入 Antigravity 的凭据文件。开启供应商时改用网关认证，
不经过 OAuth/企业 license（见上节）。

## 供应商设置（自定义网关）

设置面板的 **Antigravity provider** 让 `agy` 通过自定义网关运行，而不是使用
Antigravity 自己的登录。默认（Protocol = Gemini）是 Gemini 兼容网关；OpenAI / Anthropic
协议时由本应用的本地桥翻译（见下文“协议与本地桥”）。
**只设 `GEMINI_API_KEY` / `GOOGLE_GEMINI_BASE_URL` 不够**：本机
`agy 1.5.24` 仍会按 OAuth/企业 license 解析，`session/prompt` 返回
`You do not have a valid license of this product ... (#3501)`。另外两条已知路线也不行：

- `settings.json` 的 `modelProvider: "gemini"` 能让命令行用 API key，但 `--settings` 只影响
  认证，不影响 ACP 的模型目录；写进 agy 自己的 settings.json 才有完整目录，会修改用户配置。
- `customModelsConfig` / 自定义模型只对 CLI 的 `/model`、`--model` 生效；`agy acp` 的
  `session/set_config_option` 会以 `Unknown model ID` 拒绝，无法选择自定义模型。

因此本应用使用 agy 内置的 **gateway 模式**（1.5.24 的隐藏能力，来自二进制字符串与实测）：

| 字段 | 环境变量 | 说明 |
| --- | --- | --- |
| Base URL（必填） | `AGY_LLM_GATEWAY_URL` | Gemini 兼容 API 根地址，http(s)；CLI 会在末尾没有 `/v1beta` 时自动补上 |
| API key（可空） | `AGY_LLM_GATEWAY_API_KEY` | 以 `Authorization: Bearer` 发送；由请求头认证的网关可留空 |
| Extra headers | `AGY_LLM_GATEWAY_HEADERS` | 每行 `Name: Value`，应用生成 JSON 对象后传入 |
| Extra variables | 任意 `KEY=VALUE` | 额外环境变量；重复网关变量时以网关字段为准 |
| （固定） | `AGY_ACP_ENABLE_GATEWAY_AUTH=1` | 开启 ACP gateway 认证 |

开启供应商后：

- 启动 `agy acp` 时注入上述变量，并在 initialize 之后调用 ACP
  `authenticate {methodId: "gateway"}`（`session.Start` 的 `LaunchSpec.AuthMethod`）。
  未认证时 `session/new` 会返回 `Authentication required`。
- `session/new` 的模型列表来自网关：
  `GET <base>/v1beta/models?pageSize=1000`（`Authorization: Bearer`）；对话请求发到
  `POST <base>/v1beta/models/<model>:streamGenerateContent?alt=sse`。因此模型面板显示的是
  端点实际提供的模型（`displayName` 作为名字），不是 Antigravity 固定目录。
- 请求由 agy 自己的 Go HTTP 客户端发出，应用不代理、也不改写它的请求头：实测
  `User-Agent: antigravity/cli/1.5.24 (aidev_client; os_type=…; arch=…; cl=…;
  auth_method=gateway; host_path=…)`，另带 `X-Goog-Ext-525006001-Bin`
  （protobuf/base64 的 `antigravity.cli_gateway.env_prod.tier_paid` 标记）。
  `Authorization: Bearer` 来自 API key，Extra headers 里同名头会覆盖它；`User-Agent`
  是保留头，写在 Extra headers 里不生效。
- 网关没有实现 ListModels、返回空或请求失败时，agy 回退到 3 个内置 gateway 模型
  （`gemini-3.1-pro-preview`、`gemini-3-flash-preview`、`gemini-3.1-flash-lite-preview`）。
  `AGY_LLM_GATEWAY_MODELS` / `AGY_LLM_GATEWAY_EXTRA_MODELS` 在 1.5.24 的 ACP 模型列表里
  实测不生效，不能用来补模型。
- gateway 模式的 `configOptions` 实测只有 `model` 和 `mode`，没有 `thought_level`：
  Thinking 面板会隐藏，直到上游网关/版本开始报告思考档位。
- 值写入 `settings.json` 的 `agyProvider`（0600，不进日志、不进命令行），并在启动和保存时
  原子生成 `<data>/agy-provider.env`（0600）；关闭供应商时删除。变量始终注入子进程环境；
  安装的 agy 帮助里列出 `--env-file` 时再按位置附加
  `agy --env-file <path> acp` 或 `agy acp --env-file <path>`（帮助探测按路径+版本缓存、
  2 秒超时，超时按不支持处理）。本机 1.5.24 没有该标志，靠环境变量注入。
- 生效范围：只影响之后启动的 agy 进程（新建会话、休眠唤醒、重连都会用更新后的 spec）；
  正在运行的会话保持启动时的环境。发现阶段的配置探测也走同一份配置与认证。
- 应用不读取、不写入 `agy` 自己的登录凭据或 settings.json；关闭供应商后新会话使用自己的
  登录，已连接的网关会话继续使用最后一次配置。网关的 API key 只出现在 0600 的 settings.json、
  生成的 env 文件和子进程环境里。
- 这是隐藏能力：`initialize` 的 `authMethods` 不列出 `gateway`，帮助也不显示
  `AGY_ACP_ENABLE_GATEWAY_AUTH`。升级 agy 后若 gateway 认证失效，侧栏的探测会报告
  `authenticate gateway: Unsupported auth method`，需要重新验证本机版本。

## 协议与本地桥（OpenAI / Anthropic 供应商）

agy 的 gateway 只认 Gemini 一种线格式：`GET <root>/v1beta/models` 与
`POST <root>/v1beta/models/<model>:streamGenerateContent`。设置面板的 **Protocol** 因此有三项：

| 协议 | 仓库 | 行为 |
| --- | --- | --- |
| Gemini（默认） | `POST <base>/models/<model>:<action>` | 同样使用本地桥：原生字段透传、模型列表/推理覆盖与流式兼容；`Streaming` 生效，`Tools` 不生效 |
| OpenAI | `POST <base>/chat/completions`、`GET <base>/models` | 应用起本地回环桥，`AGY_LLM_GATEWAY_URL` 指向桥 |
| Anthropic | `POST <base>/messages` | 同上；Anthropic 无模型目录接口，agy 保留内置 3 个 gateway 模型 |

桥在 `internal/agybridge`，用 `github.com/Token-360/llm-protocol-translator`（Apache-2.0，
运行期只用标准库；agy 侧支持入站的 `GenerateContent`，另一条 `llmkit` 只做 outbound，故未选）。

- 监听 `127.0.0.1:0`（临时端口），`Server.URL` 形如 `http://127.0.0.1:53421/v1beta`，只服务
  本机。首次启动后地址保持到应用退出（`App.closeAgyBridge`）；`bridgeKey` 包含模型列表和
  推理值，变化时通过 `Server.Update` 原子替换请求配置，不换端口、不关闭旧连接。每个 HTTP
  请求持有独立的配置快照，正在执行的请求继续完成，后续请求使用新配置。关闭供应商只改变
  新进程的启动参数，保留这一个监听供已有进程使用；切换协议或清空模型列表仍使用同一个桥，退出时统一关闭。
  agy 进程的 env 变量与 `agy-provider.env` 都写桥地址，两条路径一致。
- **系统代理**：桥和 **Fetch models** 的默认 HTTP 客户端使用 MyGo 的
  `netproxy.Transport()`：设置了 `HTTP_PROXY` / `HTTPS_PROXY` / `ALL_PROXY` /
  `NO_PROXY`（大小写均可）时按环境变量，否则按系统代理设置（macOS 通过 CFNetwork
  读取手动 HTTP/HTTPS/SOCKS 代理、PAC 和绕过列表），回环地址直连，系统代理答案缓存
  5 秒。这样 Clash 等只配置了系统代理/PAC 的环境下，获取模型列表和桥的上游请求
  不会再绕过代理直连（例如可避免 DNS 返回失效 IP 时的 `remote error: tls:
  handshake failure`）。应用自己的其余出站请求（一次性任务、更新检查、飞书 Webhook）
  也使用同一 transport。
- **请求侧清洗**：agy 每次都发 `labels`（`client`、`goog-originating-*`）和
  `generationConfig.thinkingConfig`，翻译库 strict 模式会直接报
  `unsupported field ...`；桥只保留 `contents` / `systemInstruction` / `generationConfig` /
  `tools` / `toolConfig` 及其白名单字段（实测 1.5.24）。`thinkingConfig` 另有两处处理：
  `thinkingBudget: 0` + 不 `includeThoughts` 是 gateway 模式常发的“不思考”，翻译库会翻成
  `reasoning_effort: "none"`，而端点只认 `off|low|medium|high|xhigh|max`（commandcode 实测
  400），因此桥删掉整个 `thinkingConfig` 交给端点默认值；其余情况下 `includeThoughts` 只在
  **Chat Completions** 目标上删除（该协议无法表达），**Messages** 目标保留（能表达
  `thinking.display`，思考块本身也原样透传）。如果模型配置了固定推理值，先删除 agy 的整块
  `thinkingConfig`，转换后再按目标协议写入用户值；agy 的未知档位也不会阻止转换。
- **响应侧 `reasoning_content`**：DeepSeek 系的 OpenAI 兼容端点把思考文本放在
  `choices[].message.reasoning_content` / `delta.reasoning_content`，翻译库把它当不支持的扩展
  直接拒掉（非流式 `response: unsupported Chat response extension`，流式
  `stream frame: unsupported Chat stream delta`；早期实现还会静默跳过这类帧，最后只报
  `translation stream is closed`）。桥在翻译前摘掉该字段，把文本按 Gemini thought part
  （`{"text": …, "thought": true}`）插到回答前面，实测 agy 会把它转成 ACP
  `agent_thought_chunk`（思考区）并正常出 `agent_message_chunk`。
- **思考文本不进上下文**：实测 agy 回灌历史时只用 `agent_message_chunk` 的正文字（第二轮请求里
  assistant 只有答案，没有思考部分），所以注入 thought 不改变后续轮次的 prompt，也不影响
  端点缓存命中（缓存按 token 前缀局部匹配，且思考文本只在 configOptions 报告 `thought_level`
  时进入请求）。
- **模型 ID 里的斜杠**：agy 把模型面板里选中的 id **原样**拼进路径，含斜杠的 id 会变成
  `/v1beta/models/<vendor>/<model>:streamGenerateContent`。桥按“`/v1beta/models/` 之后、
  最后一个 `:` 之前”整体取模型名，所以 `deepseek/deepseek-v4.1-flash` 这类 OpenAI 目录写法
  能直接用；只拒绝空段、`.` / `..` 段和反斜杠（那几段会改写上游 URL）。早期版本把任何
  含 `/` 的 id 判为 404，表现是每条消息都回 “⚠ unknown gateway route”。
- **工具调用 ID**：agy 不给 `functionCall` / `functionResponse` 写 `id`，靠名字+位置配对；
  OpenAI/Anthropic 靠 id。桥在翻译前写出内容派生的稳定 id（`agycall_<sha256 前 12 字节>`），
  同一调用跨轮次保持同一 id。
- **非流式 → 流式**：agy 主对话只发 `:streamGenerateContent`（从不调 `:countTokens`），但内置
  `search_web` 等工具会发非流式 `:generateContent`。OpenAI / Anthropic 的 `Streaming=always`
  用 `stream:false` 调端点，完整响应翻译后按 rune 切块回放成 Gemini SSE（默认每帧 48 rune，
  最后一帧带 `finishReason` + `usageMetadata`）；`auto` 读取端点流，端点明确不支持 stream 时
  自动重试非流式（`isStreamRefusal`）。
- **Gemini 流式兼容**（`passthrough.go` / `native_gemini.go`）：所有自定义 Gemini 供应商都走桥，
  不再因 Models 为空而绕过处理。`always` 改调 `:generateContent`，只移除 query 的 `alt=sse`，
  其余 query / 请求头 / 请求体保留；完整原生 JSON 每个对象回放成一个 SSE event。`auto` 对真实
  `text/event-stream` 逐次写入并 Flush，保留原始字节与到达时序；HTTP 200 返回 JSON 对象或对象
  数组时自动转 SSE。只有 HTTP 400/404/405/501 且明确表示 stream 不支持时，最多重试一次
  `:generateContent`，401/429/503 等不重试。原生回放不用 `streamFrames`，因此候选索引、结束原因、
  `thoughtSignature`、function call、usage、安全/拦截信息和未知字段均保留。完整 JSON 限制 32 MiB，
  无效/截断/超限 JSON 在提交 HTTP 200 前报错；HTTP 200 的 `error` 对象也按失败处理。
  入站本来就是 `:generateContent` 时保持原始 JSON 字节，不做 SSE 转换。
- **慢请求保活**（`keepalive.go`）：`agy` 的 HTTP 客户端对 `:streamGenerateContent` 与
  `:generateContent` 均有 60 秒的 `ResponseHeaderTimeout`（流式超时会自动按指数退避重试最多
  8 次，非流式工具如 `search_web` 直接超时失败）。本地桥等待上游超过 15 秒
  （`KeepAliveInterval` 默认值）时即提交 `HTTP 200` 并每 15 秒刷新保活字节，15 秒内结束的
  快速响应或错误仍保留原始 HTTP 状态码、头与完整正文；客户端断开时立即取消上游请求并回收响应体：
  - **入站 `:streamGenerateContent`**（含 Gemini `always` 非流式、`auto` 慢首包、以及
    OpenAI / Anthropic 整包翻译路径）：提交 `HTTP 200 text/event-stream` 并刷新 SSE 注释心跳
    （`: keep-alive\r\n\r\n`），上游完成后在同一流上继续写出真实帧；提交 200 后上游才失败时，
    写出单行 JSON 字符串 `data: "<安全错误信息>"\r\n\r\n`（实测 `agy` 会忽略 `data: {"error":...}`
    对象并做 5 次空输出重试，而 JSON 字符串令牌会让 `agy` 立刻以可见错误中止且不重试）。
  - **入站 `:generateContent`**（如 `search_web`；Gemini 透传与 OpenAI / Anthropic 翻译均支持）：
    提交 `HTTP 200 application/json` 并刷新合法的 JSON 前导空白空格（`" "`），上游完成后紧接写出
    JSON 正文（实测 `agy` 的 `protojson` 解析器正常接受前导空白）；提交 200 后上游才失败时，
    写出单行 JSON 字符串 `"<安全错误信息>"` 让解码器立即以可见错误中止，避免把 `{"error":...}`
    静默当成空成功对象。
- **工具策略**：OpenAI / Anthropic 的 `passthrough`（默认）转发 agy 的工具声明并回传 function call，
  由 agy 在自己进程里执行；`drop` 删除 `tools` / `tool_choice`，模型只能聊天。Gemini 不应用该策略，
  保持原生工具声明与调用不变；设置面板明确区分 Streaming 对所有协议生效、Tools 仅对翻译协议生效。
- **死循环防护**：实测当端点忽略 tool result 并反复要求同一工具时，agy 不报错而是不断重发，
  一轮内 `contents` 从 2 条涨到 620 条（300+ 次上游请求）。桥在把完整响应回放成流之前检查
  重复 `functionCall`（`name`+`args` 相同、同一响应内出现 > 1 次，且总调用数 > 3），命中就把
  parts 换成一段说明文本并以 `STOP` 结束该轮（`breakToolLoop`）。因此在需要真实工具循环时
  应优先用 `drop` 或直接选 Gemini 协议。
- API key 以 `Authorization: Bearer` 发给端点（桥自己的上游请求），Extra headers 追加，
  `Content-Type` / `Content-Length` / `Transfer-Encoding` 被忽略（由请求体决定）。

## 模型列表（本地编辑）

设置面板的 **Models** 是 agy 模型面板的唯一来源，优先级如下：

| `agyProvider.models` | agy 看到的列表 | 端点是否被查询 |
| --- | --- | --- |
| 非空 | 就是这份列表（`NormalizeModels` 去空白/去重、保留用户顺序） | 否 |
| 为空或缺失 | 由桥读取端点自己的目录（Gemini / OpenAI） | 是；Anthropic 无目录接口，使用内置 fallback |

- **所有启用的供应商**都启动本地桥（`needsAgyBridge`），包括没有本地列表/推理覆盖的 Gemini。
  桥返回本地列表或读取端点目录，按模型覆盖推理参数，再把 `POST <base>/models/<m>:<action>`
  转发到端点并做流式兼容（见 `agybridge.forwardGemini`）。没有推理值时不改写 Gemini 请求体。
- **Fetch models**（`App.fetchAgyModels`）在 UI 线程外调用 `agybridge.ListModels`：OpenAI 读
  `<base>/models`（支持 `data`/`models`、`has_more` + `last_id` 分页、最多 20 页），Anthropic
  没有目录接口因此直接报空。结果填进编辑器并提示，仍需点 **Save provider** 才生效。
- 保存时 `saveAgyProvider` 把编辑器条目交给 `agyprovider.NormalizeModelEntries`，因此空行、重复项与
  首尾空白不会进入 settings.json；改列表会更新同一监听的配置，已有会话的 URL 继续可用。
- **Clear list** 把编辑器清空后保存省略模型字段，即回到「由端点决定」。

## 模型上下文与最大输出（每个模型）

`agy 1.6.1` 实测会读取 `GET /v1beta/models` 里每个模型的
`inputTokenLimit` / `outputTokenLimit`：前者成为 ACP `usage_update.size`
（上下文环和 agy 自己的上下文窗口判断），后者成为 agy 后续请求里的
`generationConfig.maxOutputTokens`。网关不返回这两个字段时，1.6.1 对未知模型使用
`size: 200000` 和 `maxOutputTokens: 65535`；返回 `128000` / `4096` 时这两个值分别
变成 `128000` / `4096`。

- Settings 模型行里的 **Context window** / **Max output** 分别保存为
  `modelEntries[].contextWindow` / `modelEntries[].maxOutputTokens`；留空表示沿用
  agy 的默认值。只接受正整数（单位 token），非数字或负数在保存时报错，不会静默写成 0。
- 本地模型列表非空时，桥把每个条目的值写进 `/v1beta/models` 响应的
  `inputTokenLimit` / `outputTokenLimit`，未填写的字段省略；不查询端点目录。
- 本地模型列表为空时，桥读取端点目录并保留其中的 `inputTokenLimit` /
  `outputTokenLimit`（Gemini），以及 OpenAI 兼容目录常见的 `context_length` /
  `context_window` / `max_output_tokens` / `top_provider.max_completion_tokens`。
  **Fetch models** 也会把这些值填进编辑器。Anthropic 没有目录接口，只能在编辑器里手填。
- **Max output** 除目录字段外，桥在所有协议的每个请求（Gemini 透传、OpenAI/Anthropic
  翻译、工具循环、`:generateContent`）上把 `generationConfig.maxOutputTokens` 覆盖为
  该模型的值；保存后已连接的网关会话下一轮即生效。
- **Context window** 依赖 agy 在 `session/new` 读取模型目录，保存后需要新建会话（或重连）
  才生效；新会话的 `usage_update.size` 随之变化。两者都只改本应用的模型目录/桥，
  不读写 agy 自己的 `settings.json`。

## 手动推理档位（每个模型）

`agyProvider.modelEntries` 是模型列表的权威形式：一条 entry 是 `id`、可选的单个
`reasoning` 字符串、可选的 `contextWindow` 与 `maxOutputTokens`；`models` 只是给只认 id
列表的工具看的派生字段。

```json
{"modelEntries":[{"id":"deepseek-chat","reasoning":"high","contextWindow":128000,"maxOutputTokens":8192}],
 "models":["deepseek-chat"]}
```

- **输入方式**：模型列表上方按当前协议显示一段说明：Gemini 接受数字预算（`0` 关闭、`-1`
  交给模型）或档位名，OpenAI 原样发送 `reasoning_effort`，Anthropic 发送
  `output_config.effort` 且 `off` 关闭思考。每个模型一行 `Reasoning effort` 输入框，由用户
  手动填写端点支持的值；没有档位勾选框或快捷选项。`Use for every model` 复制当前输入到所有
  模型，`Use agy's setting` 清空该行、回到 agy 自己的设置。空白字符仅在落盘值中修剪，输入过程
  保留原文。
- **用户值优先**：非空 `reasoning` 按模型 id 写入桥的 `Config.Reasoning`。无论 agy 发送了什么
  档位、预算、关闭思考设置，桥都在每次 HTTP 请求中覆盖为用户值；包括自动工具循环和非流式
  重试。保存后已有桥地址继续可用，后续请求立即使用新值。升级前直连 Gemini 端点的进程保留
  启动时的 URL，首次添加推理覆盖后需重新连接或新建会话才能改走本地桥。
- **协议落地**：OpenAI 写 `reasoning_effort`；Anthropic 写 `output_config.effort` 并启用
  `thinking.type=adaptive`，`off` 则关闭思考。Gemini 的名字转成大写 `thinkingLevel`，整数写
  `thinkingBudget`（最小 -1），`off` 写预算 0；同时删除 agy 原来的档位/预算，避免控制冲突。
  输入值不受固定枚举限制，接受字母、数字、下划线和连字符，具体名字是否支持由端点决定。
- **留空时**：不注入用户覆盖。Gemini 原样转发 agy 的思考设置；OpenAI/Anthropic 沿用既有转换
  行为，只清理 agy 的默认 `thinkingBudget: 0`，其余原生设置仍交给转换器处理。
- **会话与 composer**：所有 agy 进程共享一个桥；不补本地 Thinking 列、不保留本地会话档位或
  会话独立桥，只显示 agent 真正报告的配置。档位由供应商设置决定，按模型应用。
- **旧配置迁移**：`reasoning` 非空时优先采用它；否则读取旧 `reasoningMapping` 的第一个值
  （按 `low/medium/high/xhigh` 顺序），再兼容最早的 `levels` 列表。规范化后清除两个旧字段，
  保存时只写 `reasoning`。

## 会话、模型与模式

`session/new` 返回 `sessionId`、`models`、`modes` 和 `configOptions`（2026-12-04 实测）：

```json
{"sessionId":"a94e40f0-…","models":{
   "availableModels":[{"modelId":"gemini-4-hydrogen-high","name":"Gemini 4 Hydrogen (High)"}, …],
   "currentModelId":"gemini-4-hydrogen-high"},
 "modes":{"currentModeId":"default","availableModes":[
   {"id":"default","name":"Default"},
   {"id":"accept-edits","name":"Accept edits"},
   {"id":"plan","name":"Plan"}]},
 "configOptions":[
   {"id":"model","category":"model","type":"select","currentValue":"gemini-4-hydrogen","options":[…]},
   {"id":"thought_level","category":"thought_level","type":"select","currentValue":"high",
    "options":["low","medium","high","xhigh"]},
   {"id":"mode","category":"mode","type":"select","currentValue":"default","options":[…]}]}
```

- `models` 是 ACP 的模型声明（draft）：`availableModels` 把 effort 拼进 `modelId`
  （`gemini-4-hydrogen-high` 等），`currentModelId` 也带后缀。本应用以 `configOptions`
  为界面来源，忽略 `models`（和 `session.go` 里“没有 model option 才合成”的兜底一致），
  因此模型和 thinking 是两个独立选择，不会出现四份重复模型。
- 供应商开启时 `models` / `configOptions.model` 来自网关 `/v1beta/models`，`modelId` 就是
  端点的模型名；此时通常没有 `thought_level`，模型面板只显示 Model 和 mode。
- `model` 的 value 是不带 effort 的 id；`thought_level` 是 `low/medium/high/xhigh`，
  `acp.ThinkingOption` 已按 id 命中。
- **模式重复**：Antigravity 同时返回 `modes` 和 `configOptions` 里的 `mode`。本应用用
  `modes` 画 composer 的 mode chip；模型面板的额外 select 会通过
  `withoutModeOptions` 去掉重复的 `mode`（有 `modes` 时才去重，OpenCode 这类只发
  `configOptions.mode` 的 agent 不受影响）。
- `session/set_config_option`（`thought_level`）和 `session/set_mode` 均实测成功，并分别
  回 `config_option_update` / `current_mode_update`；`set_mode` 同时更新
  `configOptions.mode.currentValue`。
- `session/new` 之后还会发 `available_commands_update`（`/goal`、`/compact`、`/plan` 等）、
  `usage_update`（本机 `used: 0, size: 1048576`）。两者走通用路径：命令进 `/` 面板，
  usage 进上下文环。
- `session/list` 可用，返回 `sessionId` / `cwd` / `title` / `updatedAt`（RFC3339）。
  实测未发过 prompt 的会话不会立刻出现在列表里；跑过一轮后即可列出，并按现有
  `syncSavedSessionsOnce` 合并进侧栏存档（只保留已添加的 workspace）。

## ask_question 与提问表单（elicitation/create）

agy 的内置 `ask_question` 工具让模型一次询问 1–N 道选择题（`questions[]` 的
`question` / `options[]` / 可选的 `is_multi_select`）。在 ACP 上它由两部分组成：

1. `session/update`：先发 `tool_call`（`name: "ask_question"`、`kind: "other"`、
   `title: "Run ask_question"`、`status: "in_progress"`），随后 `tool_call_update`
   变为 `pending`；`rawInput.questions` 是原始问题数组。
2. agent → client 请求 `elicitation/create`：

```json
{"sessionId":"…","toolCallId":"…","mode":"form","message":"The agent has a question.",
 "requestedSchema":{"type":"object","properties":{
   "q1":{"type":"string","title":"Which database should we use?","oneOf":[
      {"const":"1","title":"(Recommended) PostgreSQL"},
      {"const":"2","title":"SQLite"},
      {"const":"3","title":"MySQL"}]},
   "q1_other":{"type":"string","title":"Other",
      "description":"Optional free-form answer to: Which database should we use?"}}}}
```

- 单选题为 `type: "string"` + `oneOf`；多选题为 `type: "array"` +
  `items.anyOf`（选项的 `const` 是编号字符串，`title` 是展示文案）。
- 每道题附带 `qN_other`（`type: "string"`）作为自由输入的 “Other”，即使不选任何预置
  选项也可以只填它。
- 客户端 `accept` 时回 `{"action":"accept","content":{...}}`：单选 `q1` 回 `const`
  （如 `"2"`），多选 `q2` 回 `const` 数组（如 `["1","3"]`），自由输入回
  `q1_other` / `q2_other`。agy 会把它们拼成工具结果（`A1: SQLite`、
  `A2: Auth, Cache`），同时把 `tool_call_update` 推到 `completed` 并继续同一回合。
- 返回 `{"action":"cancel"}` 或 `{"action":"decline"}`（以及空的 `content`）都等价于
  用户跳过，agy 把结果记为 `User Skipped` 并让模型继续处理，不会卡住回合。
- 该请求与 `session/request_permission` 共用 `session.handleRequest`，由
  `session.Config.OnElicitation` 回调阻塞等待 `acp.ElicitationResult`；共享进程按
  `sessionId` 路由到所属视图。`internal/acp/elicitation.go` 定义能力、参数与结果。

UI 在 composer 上方显示与输入框同宽的提问面板（`internal/ui/elicitquestion.go`）：

- 同时展示本次请求的所有题目：单选行是 radio，多选行是 checkbox；每题都有
  `Other` 自由输入框（`mui.TextInput`，Enter 可在答完所有题时提交）。
- 单选点击会切换并清空该题的 Other 文本；在单选的 Other 输入文字会取消已选选项；
  多选可同时保留选中的选项与 Other 文本（agy 会把两者拼在一起）。
- 页脚提示 + `Skip`（回 `cancel`）+ `Send answer`（所有题都至少有一个选项或非空
  Other 时才可用）。点击选项不会像 Command Code 那样立即发送，而是等统一提交。
- 面板值保存在 `permissionPrompt` 内（仅 UI 线程），切换会话/再次显示时保留草稿；
  文本输入框聚焦时 composer 不再把焦点抢回输入框（`App.questionInputFocused`）。
- 队列、后台会话闪烁、Dock 角标与取消逻辑沿用权限请求的共享队列；自动确认开关
  **永不**自动回答 elicitation / `ask_question`。提问通知标题为 `Agent question`
  （中文「Agent 提问」），正文第一道题，Webhook 仍按权限请求事件发送。
- 无法识别的 form schema（非上述选择题形状或 `mode != "form"`）显示兜底面板，仅展示
  `message` 和 `Skip`，不会把传输 JSON 当表单作答。

`scripts/fake-agent.mjs` 的 `/agy-question`（单题）和 `/agy-question-multi`（单选 + 多选）
复刻该 shape；`internal/ui/elicitquestion_test.go` 覆盖解析、选项/多选/多题、Other
自由输入与焦点、`Skip`、自动确认不跳过、通知标题、换行布局，`internal/session`
的 `TestFakeAgentElicitation` 验证回调收到请求并返回答案。

### 工具卡片与 agy 的会话记录

- **工具卡片**：`ask_question` 的 ACP `tool_call` 仍是 `kind: "other"`、标题
  `Run ask_question`、`rawInput.questions`，但对话流里的工具卡片改为专用
  `ask_question` 形态（`internal/ui/toolcards.go`）：折叠 header 显示 `Question`、首题、
  多题数量与 `Answer: …` 回复摘要，展开后逐题显示问题、`Answer` 行（选中标签 + 自由输入的
  `Other`；跳过显示 `Skipped`；未回答显示 `Waiting for your answer…` 或
  `No answer recorded.`），不再显示 rawInput JSON。回复在 `Send answer` / `Skip` 时按
  `toolCallId` 写入 `sessions.json` 的 `Session.AskQuestions`（`archive.AskQuestion` /
  `QuestionAnswer`），供 `session/load` 回放时恢复。
- **agy 自己会保存吗**：会。2026-12-22 用本机 `agy 1.6.1` + 本地 Gemini mock（不访问 Google、
  不花额度）实测：用户回答后 agy 把 `A1: SQLite, Custom DB` 作为 `ask_question` 工具的
  `functionResponse.response.output` 回给模型（下一轮请求可见），并写进自己的
  `~/.gemini/antigravity-cli/conversations/<id>.db`（`steps` 里保留 `AskQuestion` 的
  questions 与 `A1: …` 结果）；所以 agy 的会话记录与模型上下文都包含问题和回复。
- **但 ACP `session/load` 不会重放回复**：同一次实测中，重新 `session/load` 只收到
  `tool_call`（`rawInput.questions`、`status: "completed"`），`rawOutput` / `content` 为空，
  没有 `tool_call_update` 带答案。因此本应用把回复额外存进本地 `sessions.json` 的
  `askQuestions`（`toolCallId` + 每题 `selected` 标签 / `other` 文本 / `skipped`）；回放
  `tool_call` 时按 `toolCallId` 恢复卡片作答。删除/迁移数据目录后，旧会话卡片只能显示问题
  和 `No answer recorded.`，不会伪造回复。

## 进程与清理

- 本应用给每个会话启动独立的 `agy acp`（`SharedProcess` 未设置），并沿用
  `internal/session.Start` 的进程组清理。选择独立进程是为了崩溃隔离：Antigravity 的
  ACP server 连接着自己的 agent 运行时，一个进程挂掉不应影响其它会话。
- `agy acp` 提供 `--process-per-session`（每个会话放到独立 worker 进程）开关，说明它有
  多会话形态；本应用没有验证同进程并发，也没有用共享进程，因此没有把 Antigravity 加入
  `docs/design/multi-session.md` 的已验证并发列表。
- 空闲 15 分钟的会话照常休眠（关闭进程），下一次发送用 `session/load` 唤醒并重放历史。
- 不向 `agy` 传 `--dangerously-skip-permissions`、`--sandbox`、`--mode` 等会话级参数：
  模式走 ACP `set_mode`，权限走 ACP `session/request_permission`，保持和用户 CLI 设置一致。
  权限弹窗与通知优先使用 `toolCall.rawInput.toolSummary` 作为主标题，工具 `title` 降为次行，完整入参仍在 JSON 块中。
  选中 Antigravity 时，输入框操作行在模式 chip 旁显示「自动确认 / Auto-approve」开关（选择记入 `lastSelections.agy.autoApprove`；OpenCode 与 Command Code 也提供同一开关，见 [opencode.md](opencode.md#权限与自动确认)、[command-code.md](command-code.md#权限与自动确认)）；开启后由客户端自动选择 `allow_once`（缺省时退回其它 `allow` 选项）应答权限请求，不弹窗、不发通知，但永不自动跳过 `ask_user_question`、Antigravity `ask_question`（`elicitation/create`）或无允许选项的请求；关闭后立即恢复手动确认。
  `--env-file` 是唯一可能附加的参数，且只在供应商开启、env 文件存在、构建支持时才用。

## 版本与更新

- 侧栏版本来自 `agy --version`（裸 semver，如 `1.5.22`），不显示 adapter 的
  `agentInfo.version`。
- `agy` 不在 npm 上发布（npm 上的 `antigravity` / `antigravity-cli` 是无关的占位包）。
  版本来源是它自己的 auto-updater：本机二进制里带有
  `https://antigravity-cli-auto-updater-974169037036.us-central1.run.app`，直接 GET 返回：

  ```text
  Antigravity CLI auto updater is running! Stable Version: 1.5.24. Rolled out to 100%
  ```

  `internal/agent.BuiltinAgent.LatestVersionURL` 记录这个地址，
  `internal/updatecheck` 用 `version: x.y.z` 的正则解析纯文本，再和本地版本做 semver 比较。
- **这不是官方 API**：地址来自二进制字符串，格式没有契约。因此和 npm 检查不同，
  `agy` 的 manifest 请求失败（离线、超时、HTTP 错误）或解析不出完整版本时，侧栏会在
  agent 行下显示 `Update check failed`，tooltip 带原因；成功且没有新版本时该行消失。
  它不改变 `AgentStatus.Status`，也不会隐藏 agent。
- 发现新版本时仍只显示 `Update available: vX`；`internal/updatecheck` 只 GET，
  不下载、不安装、不执行 `agy update`。
- 升级方式由用户执行 `agy update`（或重跑官方安装器）；本应用不捆绑、不自动安装。

## 路径解析

- 优先登录 shell 的 `command -v agy`，其次兜底 `~/.local/bin`（官方安装脚本的位置）、
  Homebrew 和其它通用 bin 目录；Windows 用 `PATH` + `.exe`/`.cmd`。
- 覆盖优先级：`ACP_GUI_AGY` 环境变量 > `settings.json` 的 `paths.agy` > 登录 shell。
  两条覆盖都必须是绝对路径，无效值保留 shell 结果并写 warning。
- 不经过 npm 全局 bin 查询（`agy` 不是 npm CLI）；不需要 Node。

## 图标

`internal/ui/icons/agy.svg` 取自 <https://antigravity.google/favicon.svg> 的主 glyph，
去掉背景圆和渐变填充，改成 `currentColor` 以跟随主题；署名记录在
`internal/ui/icons/LICENSE`。

## 用量（实测）

`agy 1.5.24` 会在 `session/prompt` 的返回里带 `usage`，来自上游响应的 `usageMetadata`：

- `totalTokens = totalTokenCount`；
- `inputTokens = promptTokenCount - cachedContentTokenCount`（缓存命中不重复算输入）；
- `outputTokens = candidatesTokenCount`，`thoughtTokens = thoughtsTokenCount`，
  `cachedReadTokens = cachedContentTokenCount`。

所以 agy 的回合会像 pi 一样落进 `sessions.json` 的 `userTurns[].tokens` 并进入用量面板（汇总、价格、
时间范围、模型合并全部生效），不会出现「聊了但面板没数字」。这条映射由 agy 自身完成，**不依赖本地桥**：
Gemini 直连、gateway、OpenAI/Anthropic 协议都走同一条 ACP 返回路径。

实测方式：gateway 模式 + 本地 Gemini 兼容 mock（不访问 Google、不花额度），会话结束时断言 mock 的
`usageMetadata` 变成了 ACP prompt usage（`TestRealAgyGateway`）；native 模式未实测（需要有效 license），
但那条路径同样只经过 agy 自己的 usageMetadata → ACP 映射。

## 已知限制

- **静默失败**：agy 1.5.24 会把空输出和部分上游失败只写进自己的日志/会话数据库，ACP 不发错误
  chunk，最后仍返回 `{"stopReason":"end_turn"}`。2026-12-07 的 Carbon 请求返回 503（模型无可用渠道）；
  Neon 请求记录多次 `model output must contain either output text or tool calls`，59 秒后空结束。
  真实 agy + 本地空 SSE mock 已复现。GUI 现在对整轮没有正文/思考/图片/工具/子代理活动的成功结果
  显示中英文空回复错误，提示重试或检查模型/供应商，并发送系统/Webhook 失败通知；不会猜测上游原因。
  用户取消、已有错误、仅工具/思考/图片输出、后台子代理仍在运行的回合不误报（见 [features.md](features.md#空回复告警)）。
- 不配供应商且账号无有效 license 时，`agy` 不返回 ACP 错误，而是在 `session/prompt` 里
  回一条 assistant 文本（“You do not have a valid license …”）。本应用会把它当普通回复
  显示，不会进入 `needs-auth`；这是 agent 的选择，客户端无法区分。设置网关供应商后
  改走 gateway 认证，可绕开这条 license 检查。
- gateway 模式是 1.5.24 的隐藏能力：`authMethods` 不列 `gateway`，帮助里也没有
  `--env-file` / `AGY_ACP_ENABLE_GATEWAY_AUTH`。升级后若认证方式被移除，探测会报
  `authenticate gateway: Unsupported auth method`。
- gateway 模式下 ACP 只报告 `model` 和 `mode`，没有 `thought_level`，Thinking 面板隐藏。
- 网关必须实现 Gemini `generateContent`；没有 `GET /v1beta/models` 时模型列表回退到 3 个
  内置模型，`AGY_LLM_GATEWAY_MODELS`/`EXTRA_MODELS` 无法扩充 ACP 列表（1.5.24）。
- OpenAI / Anthropic 协议由本地桥翻译，能力受翻译库与端点本身限制：图片/内联数据、宿主工具、
  Responses 状态续传可能报兼容性错误；`ResponseJSON` 需要完整的终止帧，端点缺少 `finishReason`
  时该轮会以错误结束。桥不代执行工具，也不维护跨请求会话状态。
- `session/list` 的记录在首轮对话后才落盘，第一次列出可能看不到刚建的会话。
- 侧栏版本来自 `agy --version`；升级由用户执行 `agy update`，本应用只提示、不安装。
  gateway 模式在 `1.5.24` 上验证；升级后需要重新验证隐藏的 gateway 认证与模型列表。

## 测试

自动化（默认跳过，需要本机安装并登录 `agy`；不发 prompt、不花模型额度）：

```bash
ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyProtocol -v -count=1
```

覆盖 `initialize`、`session/new`、`model` / `thought_level` 读取、
`session/set_config_option`、`session/set_mode`、`session/list`、`session/load`。

供应商设置由 `internal/agyprovider`（协议/流式/工具枚举、校验、变量与 env 文件、手动档位与
旧配置迁移）和 `internal/agent`（`--env-file` 位置探测、子进程环境、`AuthMethod`）单测覆盖，
不需要真实 `agy`；`internal/ui` 另测 spec/env 文件、输入框真实键盘输入/复制/清空/保存往返、
保存后原 URL 继续可用、关闭供应商保留旧连接及退出时清理。`internal/agybridge` 对三个协议
验证用户值覆盖 agy 的空值、档位、预算与未知档位，另测 `Server.Update` 不打断在途请求、
无效更新不替换旧配置；目录字段 `inputTokenLimit` / `outputTokenLimit` 与
`generationConfig.maxOutputTokens` 覆盖（Gemini / OpenAI / Anthropic）也有单测。
`internal/session` 用假 agent 验证认证调用与失败上报。

真实 `agy` + 本地 Gemini 兼容 mock（不访问 Google、不花额度）：

```bash
ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyGateway -v -count=1
```

覆盖网关启动变量、`authenticate("gateway")`、端点 `/v1beta/models` 的模型列表和一次流式
prompt。该用例还给 mock 的 SSE 加上 `cachedContentTokenCount` / `thoughtsTokenCount`，断言
`PromptResponse.usage` 确实被填上（total/input/cachedRead/thought 都 > 0）——否则用量面板会漏记
每个 agy 回合（见上文「用量」）。`TestRealAgyGatewayModelLimits` 验证模型目录里的
`inputTokenLimit` / `outputTokenLimit` 变成 ACP `usage_update.size` 和上游请求的
`generationConfig.maxOutputTokens`。另用真实 agy + 本地桥验证 Gemini Always、Auto JSON 与 Auto 不支持流式回退（不访问外网、不花额度）：

```bash
ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyGeminiJSONBridge -v -count=1
```

桥单测覆盖原生 SSE 提前 Flush、JSON 对象/数组回放、字段与数字精度保留、query/header/body、
错误/无效/截断/超限响应、有限回退与请求取消；UI 单测覆盖空回复英文/中文实际渲染、失败通知和日志，
以及无 Models 的 Gemini 也使用同一桥。

真实 `agy` + 本地桥 + 只实现非流式接口的 OpenAI mock（不访问外网、不花额度）：

```bash
ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyOpenAIBridge -v -count=1
```

覆盖 OpenAI 协议下的桥启动、模型列表、`Streaming=always` 的完整响应回放成 SSE、
`Tools=drop` 不把工具发给端点、`labels` 被清洗、`reasoning_content` 回传为 Gemini thought
（流式与非流式）、`thinkingBudget: 0` 不产生 `reasoning_effort` 而真实 thinking level 仍然透传、
`includeThoughts` 在 Messages 目标上保留；
本地模型列表优先于端点目录、显式空列表、Gemini 透传与 `ListModels`；端到端
（`internal/ui/agybridge_test.go`）覆盖保存后 spec/env 文件指向桥、Gemini + 本地列表时桥
返回编辑好的列表、Fetch 填充编辑器，以及退出后桥停止。

用量落盘与面板那一侧的回归不依赖真实 agy，随时可跑：

```bash
go test ./internal/usage -run 'TestAggregate|TestPrices' -count=1
go test ./internal/ui -run 'TestUsage|TestFinishedTurnIsRecorded|TestAuthoritative' -count=1
```

它们验证「带 `usage` 的回合写成 `sessions.json` 的 `userTurns[]`、再被用量面板汇总」这条链路，
agy 和 pi 共用；`TestRealAgyGateway` 负责盯住 agy 本身真的会填 `usage`。

手动 ACP 探测：

```bash
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | timeout 5 agy acp
```

手动检查表：

1. 启动应用，侧栏出现 `Antigravity <版本> ready`；去掉 `agy` 或 `PATH` 后显示
   `not-installed` 和安装提示。
2. 选工作区发一条消息：`session/new` 建会话，回复流式进入对话流；`/` 出现
   `/goal`、`/compact`、`/plan` 等命令。
3. 模型面板：Model 与 Thinking 两列可切换；mode chip 只有一份（Default / Accept edits / Plan）。
4. Stop 发 `session/cancel`；下一轮继续同一会话。
5. 空闲休眠后发送：新进程用 `session/load` 重放历史，再继续对话。
6. 侧栏历史：跑过一轮的 Antigravity 会话出现在已添加的 workspace 下。
7. 退出应用后 `pgrep -fl 'agy acp'` 无残留。
8. 供应商 Protocol 选 OpenAI（`Streaming=always`，端点只实现非流式）：发一条消息仍逐帧
   进入对话流，`agy-provider.env` 里的 `AGY_LLM_GATEWAY_URL` 是 `http://127.0.0.1:<port>/v1beta`；
   关掉供应商后新会话改用自己的登录，旧会话仍可发送；退出应用后该端口不再监听。
9. 供应商 `Tools=passthrough` 且端点模拟「反复要求同一工具」：一轮内不会无限重发，
   而是收到桥的说明文本并结束该轮。
10. 供应商 Models 里加两个模型 → 保存 → 模型面板只出现这两个；点 **Fetch models** 能拉到端点
    的列表并填进编辑器；**Clear list** 保存后回到端点决定的列表。
11. 行内 **Reasoning effort** 手动输入 `high`；不出现档位复选框或快捷选项。**Use for every
    model** 复制到所有行；**Use agy's setting** 清空该行。保存后 settings.json 的
    `modelEntries` 只有 `reasoning`，没有 `reasoningMapping` / `levels`。
12. OpenAI 模型配置 `high` 后发消息：无论 agy 请求 LOW、预算 0 或未给思考参数，端点都收到
    `reasoning_effort: "high"`。修改为另一个值并保存后，用原会话继续发送，端点收到新值。
    正在流式回复时保存配置不能打断当前回复。
13. 只给模型 A 配档位、模型 B 留空：A 使用手动值，B 沿用既有转换行为。聊天中不补本地
    Thinking 选项，多会话不增加独立桥监听。
14. Protocol 保持 Gemini 但填了 Models：`AGY_LLM_GATEWAY_URL` 指向 `127.0.0.1`，模型面板是
    编辑好的列表，对话仍使用原生 Gemini 字段；清空列表后仍经过同一个桥做流式兼容。
15. Models 里填一个带斜杠的 id（如 `deepseek/deepseek-v4.1-flash`）→ 在模型面板选中它 →
    发一条消息：必须正常回复，不能出现 `⚠ unknown gateway route`。
16. 端点回答带 `reasoning_content`（DeepSeek 系）→ 发一条消息必须正常回复，思考文本出现在
    agy 的思考区（`agent_thought_chunk`），不能出现 `translation stream is closed` /
    `unsupported Chat response extension`。
17. 端点严格校验 `reasoning_effort`（commandcode：只接受 `off|low|medium|high|xhigh|max`）→
    未选思考档位时 agy 仍发 `thinkingBudget: 0`，必须不产生 `reasoning_effort`；选了档位
    （如 `thinkingLevel: HIGH`）时仍要透传为 `reasoning_effort: high`。
18. Gemini 协议 + 给模型配 High → 发一条消息，端点收到的请求里 `thinkingConfig` 应为
    `{"thinkingLevel":"HIGH"}`，不能残留 `thinkingBudget`；切回 **Use agy's setting** 后请求应
    与 agy 原文一致（可带 `thinkingBudget: 0`）。
19. 连发两轮：第二轮请求的 `messages` 里 assistant 只有答案正文，思考文本不重复进入上下文。
20. 让 agy 调用 `ask_question`（例如问「Which database should we use?」）：composer 上方出现
    选项和 Other 输入；选选项或输入自由答案后 agent 收到回答并继续；`Skip` 让 agent 看到
    `User Skipped`；多选/多题可一次性提交；开启「自动确认」时仍需手动回答。回答后对话流里的
    `ask_question` 工具卡片显示题目与所选/输入的回复（跳过显示 `Skipped`），不再显示 rawInput
    JSON；切换到其它会话再切回、或重启应用后打开该历史会话，卡片仍显示题目和回复（来自
    `sessions.json` 的 `askQuestions`）。
21. 模型行填 **Context window** `128000`、**Max output** `4096` → 保存 → 新建会话：
    新会话的 `usage_update.size` 为 `128000`，发消息时上游请求的
    `generationConfig.maxOutputTokens` 为 `4096`（OpenAI/Anthropic 翻译后分别是
    `max_completion_tokens` / `max_tokens`）。修改 **Max output** 保存后，已连接会话下一轮
    即收到新值；只改 **Context window** 需要新建会话或重连。
