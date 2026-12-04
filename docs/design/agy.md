# Antigravity（agy）集成

## 结论

Google Antigravity CLI（`agy`）支持 ACP。`agy acp` 是一个 ACP v1 server
（`protocolVersion: 1`），本机 2026-12-04 用 `agy 1.5.22` 跑通：`initialize` →
`session/new` → `session/set_config_option` → `session/set_mode` → `session/list` →
`session/load`。`session/prompt` 的协议流程也通，但本机账号当前返回
“You do not have a valid license of this product” 的普通 assistant 文本（见“已知限制”）。

| 项 | 值 |
| --- | --- |
| agent id | `agy` |
| 显示名 | Antigravity |
| 启动 | `<agy> acp` |
| 登录 | `agy acp --login`（只展示，不代登录） |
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
- `loadSession: true` + `sessionCapabilities.load`：休眠/唤醒和存档会话走通用 `session/load`
  路径；实测在新进程里 `session/load` 会先重放 `user_message_chunk` / `agent_message_chunk`
  再返回，和 pi / OpenCode 一样由 `resetConversation` + `replaying` 处理。
- `session_capabilities`（snake_case）是旧字段别名，客户端只读 camelCase，忽略重复项。
- `promptCapabilities.image` / `embeddedContext`：支持图片和嵌入上下文，走通用 composer。
- `_meta.antigravity` 是 Antigravity 私有扩展（`tier`、可追加 system prompt 的提示），
  本应用不解析，也不发送对应能力。
- `auth` 只有 `logout`；本应用不调用 `authenticate`，登录由用户在自己的终端完成。

## 登录与认证

`agy` 的凭据由其自己管理（系统 keyring；也可用 `GEMINI_API_KEY` 或 ADC，见
<https://antigravity.google/docs/install>）。本应用只做两件事：

- 需要登录时展示 `authMethods` 的名称/描述；
- 提供可复制的登录命令 `agy acp --login`（CLI 为 ACP 终端认证提供的入口：交互登录后退出）。

不代登录、不内嵌终端、不读取或写入 Antigravity 的凭据文件。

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

## 已知限制

- 账号无有效 license 时，`agy` 不返回 ACP 错误，而是在 `session/prompt` 里回一条
  assistant 文本（“You do not have a valid license …”）。本应用会把它当普通回复显示，
  不会进入 `needs-auth`；这是 agent 的选择，客户端无法区分。
- `session/list` 的记录在首轮对话后才落盘，第一次列出可能看不到刚建的会话。
- 本机 `agy 1.5.22` 落后于 auto-updater 的 stable `1.5.24`；侧栏会显示
  `Update available: v1.5.24`，升级仍需用户自己执行 `agy update`。

## 测试

自动化（默认跳过，需要本机安装并登录 `agy`；不发 prompt、不花模型额度）：

```bash
ACP_REAL_AGY=1 go test ./internal/session -run TestRealAgyProtocol -v -count=1
```

覆盖 `initialize`、`session/new`、`model` / `thought_level` 读取、
`session/set_config_option`、`session/set_mode`、`session/list`、`session/load`。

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
