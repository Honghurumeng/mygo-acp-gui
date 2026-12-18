# 在终端中继续会话（标题栏按钮）

## 目标

对话标题栏的会话标题后面提供一个终端图标按钮：点击后在系统终端应用里启动该会话的 agent 原生 CLI，并用当前 ACP session 的 id resume 会话。它不经过 ACP，也不切换或关闭 GUI 的 ACP 进程；同一会话可能同时在 GUI 和终端打开，由用户决定在哪里继续。

- 按钮位于标题栏标题文本之后（`internal/ui/terminal.go` 的 `resumeInTerminalAction`），使用 `squareIconButton` + `terminalIcon`，图标 13 DIP、按钮 21 × 21 DIP，Label 与 Tooltip 都走 i18n（英文 `Resume in terminal`，中文「在终端中继续」）。
- 只在当前会话的 agent 属于内置表、且已有 session id 时显示；新草稿、无 session id 或未知 agent 不显示。
- session id 取 `Info.SessionID`，加载历史时回退 `pendingSessionID`（与 `Copy ID` 菜单共用 `Chat.resumableSessionID`）。
- 客户端能力仍是 `fs: false`、`terminal: false`；这不是内嵌终端，只是调用系统终端应用打开外部窗口。

## 每个 agent 的 resume 命令

| agent | 命令 | 工作目录 |
| --- | --- | --- |
| pi | `<pi> --session <sessionId>` | `chat.Workspace` |
| Command Code | `<command-code> --resume <sessionId>` | `chat.Workspace` |
| Codex | `<codex> resume <sessionId>` | `chat.Workspace` |
| OpenCode | `<opencode> --session <sessionId>` | `chat.Workspace` |
| Antigravity | `<agy> --conversation <sessionId>` | `chat.Workspace` |

`internal/agent/terminal.go` 的 `TerminalResumeSpec` 负责构建命令：

- CLI 路径优先取 `agent.Environment` 里已解析的绝对路径（pi 用 `PiPath`，codex 用 `CodexPath`，其余用各自路径），回退到 launch spec（pi 的 `PiPath`、codex 的 `CODEX_PATH`、command-code/opencode/agy 的 `Command`）。
- 命令环境只导出 `PATH`：把 Node 与 CLI 所在目录放到登录 PATH 前面，确保 nvm/Node shebang 的 command-code 和 pi 能在不继承应用环境的终端里启动；不导出其他应用环境。
- agy 启用自定义供应商时追加 `agyprovider.Config.Variables()` 的变量（`AGY_ACP_ENABLE_GATEWAY_AUTH`、`AGY_LLM_GATEWAY_URL`/`KEY`/`HEADERS`、额外变量）。`internal/ui/terminal.go` 传入 `App.agyProvider()`，因此 OpenAI/Anthropic 或需要本地网关的协议会指向当前运行的本地桥；关闭应用后终端里该桥地址不可用，这是已知边界。
- 脚本开头 `unset PI_ACP PI_ACP_SUBAGENT_STATE`，避免终端 pi 意外加载 GUI 专用的 subagent/tps 扩展（它们只在 pi-acp 的 `PI_ACP=1` 下生效）。

## 终端启动

`internal/terminal` 写入模式 `0700` 的临时 `.command` 脚本，脚本在 shebang 后立即用 `rm -f "$0"` 自删，再 `cd` 到 workspace、导出环境并 `exec` 命令；参数和环境值按 POSIX shell 单引号转义，包含换行/引号也不会注入。

- macOS：`open -a Terminal <script>`（不通过 AppleScript 控制 Terminal，不触发自动化权限）。
- Linux：优先 `$TERMINAL -e <script>`（已知名字使用对应参数），然后依次尝试 `x-terminal-emulator`、`gnome-terminal`、`konsole`、`kitty`、`alacritty`、`wezterm`、`xterm`；终端进程由系统终端自己托管，应用只异步等待启动。
- 其他平台返回错误；启动失败（或命令构建失败/工作区不存在）以会话错误行显示 `Could not open a terminal: <detail>`。
- 不跟踪、不清理终端进程；退出应用不会关闭已经打开的终端。
- 测试可注入 `Options.OpenTerminal`，默认使用 `terminal.Open`。

## 限制与安全

- 同一会话同时在 GUI 与终端活跃时不做互斥或锁；agent 各自的会话存储决定并发行为，用户应避免两边同时发送导致会话文件互相覆盖。GUI 的历史不会自动追上终端里的新轮次。
- 临时脚本会在启动瞬间包含 agy 的网关密钥（如已配置），权限 0700 且启动后立即删除，不写入日志、命令行参数或 settings.json。
- 终端里的 agent 使用用户自己的登录与配置文件，不代登录。
- Windows 暂不支持打开终端；按钮点击会显示错误行。

## 测试

- `internal/agent/terminal_test.go`：五个内置 agent 的命令/参数/目录/PATH，launch spec 与 `CODEX_PATH` 回退，agy provider 变量，错误输入，支持列表。
- `internal/terminal/terminal_test.go`：请求校验、脚本转义与自删，真实 `/bin/sh` 执行脚本后 env 与 cwd 生效。
- `internal/ui/terminal_test.go`：标题后按钮位置/尺寸、中英文 Label、点击构造的 Codex 请求、草稿/未知 agent 隐藏、`pendingSessionID` 回退、打开失败错误行。
