# Command Code 集成

## 定位与启动

Command Code 是用户自备的 CLI，应用只定位已有安装，不安装、不升级、不代登录。

| 项 | 值 |
| --- | --- |
| 内置 id | `command-code` |
| 启动命令 | `<绝对路径>/command-code acp` |
| 版本探测 | `command-code --version`（3 秒超时；失败只影响版本显示） |
| 更新检测 | 比较本机版本与 npm 包 `command-code` 的 `latest`；只在侧栏提示，不自动更新（见 [discovery.md](discovery.md#更新检测只提示)） |
| 显式覆盖 | `ACP_GUI_COMMAND_CODE=/absolute/path` |
| 运行时 | Node.js 22+（command-code 的 bin 通过 `env node` 启动） |
| 登录提示 | `command-code login`（只在 UI 展示，不代跑） |

路径解析顺序与 pi 共用：交互式登录 shell（`-ilc`，失败或缺失时用 `-lc` 补齐）→ `PATH` → npm 全局 bin / 常见安装目录。启动时把 `command-code` 和 node 所在目录补进子进程 `PATH`，其余环境原样透传。Node 缺失或低于 22 时不把 command-code 列为可启动。

同一台机器有多份 command-code 安装时，会扫描登录 shell `PATH` 中的 `command-code` 与官方包 bin 别名 `commandcode`，并发探测版本并选最高 semver 的候选启动；版本相同保留靠前顺序。显式路径覆盖（`ACP_GUI_COMMAND_CODE` / `settings.json`）优先，仍只使用指定路径。详见 [discovery.md](discovery.md#启动检测)。

`resources/` 不参与 Command Code 启动；它没有 vendored 资源。

## 已验证的 ACP 流程

本机 `command-code 1.88.5`，客户端声明 `fs: false`、`terminal: false`。

### initialize

返回 `protocolVersion: 1`，并带有：

- `agentInfo.name = "Command Code"`、`agentInfo.version = CLI 版本`
- `authMethods = [{ id: "command-code-cli", name: "Command Code CLI login", ... }]`
- `agentCapabilities`: `loadSession`、图片/embedded context、MCP HTTP、`sessionCapabilities` 的 list/close

`initialize` 本身不要求登录。

### session/new

成功时返回 `sessionId`、`modes`、`configOptions`、`models`：

- `modes`: `default`、`auto-accept`、`plan`、`dont-ask`、`bypass`
- 发现阶段的配置探测会缓存这些 `modes`，所以草稿还没发第一条消息时 composer 就显示 mode chip；草稿选择在 Connect 后由 `session/set_mode` 补上。
- `configOptions`: `model`（很多模型）和 `effort`（off/low/high/max）
- `model` 列表由 Command Code 自己决定，包含普通模型和 `opencode-go/*`（byok）等；ACP 没有 provider 可用性字段，也没有标记某个模型需要额外 BYOK key。GUI 只能展示 agent 返回的列表，无法区分 BYOK 或未配置的 provider；这类过滤应在 agent 侧完成。
- 默认工作区是绝对路径；命令写入 stderr，不污染 stdout
- 同一进程可以开多个会话并并发 prompt，但所有活动会话必须共用同一个 cwd（`createCwdLease` 引用计数）；跨 cwd 创建/加载返回 `-32602` `This cmd acp process serves <cwd>; start another for <cwd>`，全部会话关闭后才能换目录。详见 [multi-session.md](multi-session.md)

未登录时返回 JSON-RPC `-32000`（`Not authenticated. Run \`cmd login\` in a terminal first.`），应用进入 `needs-auth`，展示 `authMethods` 和 `command-code login`，不代登录。

### session/prompt 与 session/update

一轮 prompt 中实际观察到的 update：

- `available_commands_update`：很大，可能每轮开始都发；应用解析为输入框的 `/` 命令面板
- `agent_thought_chunk`：思考流
- `agent_message_chunk`：正文流
- `tool_call` / `tool_call_update`：`pending → in_progress → completed/failed`；工具内容在 `content` 数组里
- `usage_update`：上下文 used/size 与费用；`internal/session` 解析为 `UpdateUsage`，UI 显示在所属标签的会话栏
- prompt 结果除 `stopReason` 外还带 `usage` / `_meta`；`usage`（ACP v1 draft 字段，见 [acp-conformance.md](acp-conformance.md)）解析为 `acp.PromptUsage`，再累加进会话的 `acp.SessionUsage`，composer 上下文环显示会话合计、hover panel 列出 `输入 / 缓存读取 / 输出` 明细并写入存档（Command Code 不报告权威 session 总量，因此走累计兜底）；`_meta` 保留不展示

`session/cancel` 是 notification；取消后 prompt 以 `stopReason: "cancelled"` 结束，同一会话可以继续发下一轮。用户拒绝权限时 agent 会发 `tool_call_update` 并把回合正常结束。

### session/request_permission

写文件等修改操作会触发。实测 options：

```json
[
  {"optionId":"allow_once","name":"Allow once","kind":"allow_once"},
  {"optionId":"allow_always","name":"Always allow","kind":"allow_always"},
  {"optionId":"reject_once","name":"Reject","kind":"reject_once"},
  {"optionId":"reject_always","name":"Always reject","kind":"reject_always"}
]
```

应用阻塞等待用户选择，返回 `{"outcome":{"outcome":"selected","optionId":"..."}}`；只有弹窗里的选项或 `Cancel` 会作答，取消回 `{"outcome":{"outcome":"cancelled"}}`。点弹窗外部或按 Esc 不会关闭弹窗，避免误拒绝中断任务；后台会话的请求只排队并在侧栏提示，用户切到该会话时才显示。响应必须带原请求的 `id`，不能发成 notification。

`toolCall.rawInput.description`（如 `shell_command` 的 5–10 词说明）作为弹窗主标题；`title`（`Shell: <command>`）降为次行，完整入参仍在 JSON 块中。

### 权限与自动确认

Command Code 和 Antigravity、OpenCode 共用客户端侧的「自动确认 / Auto-approve」开关：

- 选中 Command Code 时，composer 操作行显示同一紧凑开关；选择记入
  `lastSelections.command-code.autoApprove`，切换会话或重启后保留。
- 开启后，权限请求在进入弹窗队列前自动回 `allow_once`；没有 `allow_once` 时退回
  第一个其它 `allow` 选项。不弹窗、不发权限通知，也不让侧栏该会话行闪烁。
- 没有 allow 选项的请求仍然手动处理；`ask_user_question` 永不自动确认，继续走
  composer 上方的独立问答面板。
- 开启时已经排队的权限请求会立即结算；关闭后下一条请求恢复手动确认。
- 只改变客户端的应答方式，不修改 Command Code 的 mode（如 `auto-accept` / `bypass`）
  或 agent 侧 always-allow 规则，所以关闭开关后不会留下永久放行。

### stderr

Command Code 会向 stderr 写 `[acp] ...` 日志，也会打印它自己看到的请求/响应 JSON。应用单独收集 stderr，不把它当协议输出；只有 stdout 的 NDJSON 是 ACP。stderr 同时写入 `logs/command-code.log`（1 MiB 滚动）。

## 当前应用覆盖

已跑通：发现（initialize 探测）、`initialize`、`session/new`、流式正文/思考/工具、权限审批、`session/cancel`、取消后继续、`session/set_config_option`（model/effort）、`session/set_mode`、`session/list`、`session/load`、`session/close`、图片 prompt、`available_commands_update` 命令面板、plan/title/usage、退出时进程组清理。

仍未实现（全局计划，不是 Command Code 特有）：

- MCP servers 配置 UI（当前没有入口，`session/new` / `session/load` 只发送空 `mcpServers` 数组）

## 测试

自动化真实流程（会调用模型、可能产生费用）：

```bash
ACP_REAL_COMMAND_CODE=1 go test ./internal/session -run '^TestRealCommandCode$' -v -count=1
ACP_REAL_COMMAND_CODE=1 go test ./internal/session -run '^TestRealCommandCodeAuthRequired$' -v -count=1
```

第一条覆盖：发现 → `initialize` → `session/new` → 普通回复 → 写文件权限 → config/mode → 图片 prompt → 取消 → 取消后继续 → list/load/close/new → `Close`。第二条用临时 `HOME` 验证未登录时 `session/new` 的 `-32000`、`authMethods` 和登录提示，不碰真实凭据。默认跳过。

不调用模型的握手冒烟：

```bash
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false}}}' \
  | command-code acp
```

回到内置表与状态模型见 [discovery.md](discovery.md)。
