# Codex 集成

## 结论：本地源码构建的 codex-acp bundle + 系统 Codex CLI

Codex 使用 [agentclientprotocol/codex-acp](https://github.com/agentclientprotocol/codex-acp)（npm：`@agentclientprotocol/codex-acp`，Apache-2.0）。`codex-acp-main` 保存官方 2.6.0 源码，用 `scripts/vendor-codex-acp-local.sh` 构建并 vendor 单文件 bundle，方便后续修改；启动时直接用绝对路径的 Node 执行。

```
resources/agents/codex-acp/
  codex-acp.bundle.mjs   本地源码构建的 dist/index.js（~2.1 MiB）
  VERSION                2.6.0（上游版本）
  LICENSE                codex-acp 的 Apache-2.0
  licenses/              bundle 内 JS 依赖的 LICENSE
  THIRD_PARTY_NOTICES.md
  SHA256SUMS
```

固定版本与校验和：

| 包 | 版本 | 协议 |
| --- | --- | --- |
| `@agentclientprotocol/codex-acp` | `2.6.0` | Apache-2.0 |
| `@agentclientprotocol/sdk` | `2.6.0` | Apache-2.0 |
| `zod` | `4.6.7` | MIT |
| `diff` | `9.0.0` | BSD-3-Clause |
| Codex CLI（外部，不打包） | `0.174.0` 已验证 initialize 与真实对话 | Apache-2.0 |

`codex-acp.bundle.mjs` 的 sha256：
`04cc641a737588e424c118e7d2f946f1d8b9684bbe0f7393302fed14308e8ded`

`codex-acp-main` 是本地工作区源码，由 `.gitignore` 排除；仓库提交构建出的 bundle、许可证和元数据。本地构建使用源码的 `package-lock.json`，产物不要求与 npm 发布 bundle 逐字节相同。

## 运行时要求

- **Node.js 22+**：启动前校验 `node --version`。
- **Codex CLI 已安装并在 PATH 上**：应用用登录 shell 解析绝对路径，然后把 `CODEX_PATH` 传给 bundle。适配器内部执行 `codex app-server`。
- Codex CLI 需要支持 `app-server`；本仓库用 `codex-cli 0.174.0` 验证 initialize 通过。官方 2.6.0 的 npm 依赖声明是 `@openai/codex ^0.166.0`。
- 用户自己的 Codex 登录/配置（默认 `~/.codex/`）：由 Codex CLI 自己加载；GUI 不读取、不复制凭据、不代登录，也不修改 `~/.codex/config.toml`。
- 启动发现后只查询 npm 包 `@openai/codex` 的 `latest`，与本机 `codex --version` 比较；有新版本时在侧栏提示，不下载、不安装、不更新 bundle（见 [discovery.md](discovery.md#更新检测只提示)）。

供应商、额外模型、模型元数据、上下文/压缩限制和标题生成策略由 Codex CLI 与官方适配器管理。GUI 只展示 agent 返回的模型、Thinking 和模式选项。旧版 `settings.json` 中的 `codexProvider` 会被忽略，并在下次保存时移除；旧的 `codex-models.json` 不再被引用。

### 为什么不 vendor `@openai/codex`

官方 npm 包默认依赖 `@openai/codex`，它会按平台安装一个几百 MiB 的原生二进制。把整棵依赖树塞进 `.app` 会显著增大安装包，而且每个平台都要单独重新 vendor。适配器支持官方 `CODEX_PATH`：

```bash
CODEX_PATH=/absolute/path/to/codex node resources/agents/codex-acp/codex-acp.bundle.mjs
```

因此本应用只 vendor 适配器，Codex CLI 和 pi 一样由用户自备。没有 `CODEX_PATH` 时 bundle 会尝试 `require("@openai/codex/bin/codex.js")` 并失败；`CodexLaunchSpec` 在启动前就拒绝缺失的 Codex，不会走到这一步。

## 路径解析

与 pi / command-code 共用 `internal/agent.ResolveEnvironment`：

1. 优先在交互式登录 shell（`-ilc`）里 `command -v node`、`command -v codex`，与终端里的 nvm / PATH 选择一致；失败或缺失时再用非交互登录 shell（`-lc`）补齐。不会因 `-lc` 已找到 Homebrew 旧版而跳过交互环境中的新版。
2. 找不到时查 `PATH`、npm 全局 bin、`~/.codex/bin`、`~/.local/bin`、Homebrew 等常见目录。
3. 环境变量覆盖：`ACP_GUI_NODE`、`ACP_GUI_CODEX`（必须绝对路径）；`ACP_GUI_SHELL` 可换登录 shell。
4. `settings.json` 的 `paths.node` / `paths.codex` 是第二优先级；无效覆盖保留 shell 结果并警告。

启动时把 node 和 codex 所在目录补进子进程 `PATH`，并写入 `CODEX_PATH=<绝对路径>`。状态栏显示 `codex <CLI 版本>`；不显示 bundle 的 `VERSION`，因为 `initialize.agentInfo.version` 是适配器版本。

## ACP 行为

本地源码 bundle 的 ACP 接入沿用通用客户端：

- `initialize`：`agentInfo.name = "@agentclientprotocol/codex-acp"`、`title = "Codex"`、`version = 适配器版本`；`authMethods` 包含 `api-key` / `chat-gpt`；`agentCapabilities.promptCapabilities` 支持 `image`、`embeddedContext`，`loadSession=true`。
- `session/new` 返回 `sessionId`、`configOptions`（`mode`、`collaboration_mode`、`model`、`reasoning_effort`、`fast-mode`）、真实 `modes` 和旧式 `models`。
- `reasoning_effort` 以 `category: thought_level` 暴露，GUI 的 Thinking 列直接使用；model、mode 等选项全部以 agent 返回为准，不硬编码。
- session mode 使用 `session/set_mode`（`read-only` / `workspace-write` / `agent` / `agent-full-access`）；`mode` config option 与服务端 `modes` 是同一语义，GUI 的 mode chip 走 `modes`。
- `session/prompt` 流式返回 text/thought/tool call；`session/cancel`、权限请求走现有 ACP 客户端。
- 适配器会推送 `_auth/status_update` 扩展通知；GUI 对未知通知安静忽略，不当作协议错误。
- `session/list` / `session/load` / `session/close` 可用；历史重放按通用 ACP 路径处理。
- `initialize.clientCapabilities.subagents = {}` 启用 ACP v1 draft（unstable）子会话，不是稳定 v1。`subagent_update` 的 envelope 是父会话、payload `sessionId` 是子会话；后续子会话消息、思考和工具调用使用子 `sessionId`，GUI 都归到父 `Chat`，并用独立的流式与工具状态防止子代理关闭主代理正在输出的文本行。
- 子代理状态卡显示名称、描述、workspace 和 running/idle/completed/cancelled/failed；`session_message` 的 recipient envelope 渲染子任务/回传消息，子代理工具卡的 header 用 `Subagent · <name>` 标识（超长时横向滚动），assistant 正文不再单独加标记行。兼容 `subagent_spawned` / `subagent_state_update` 旧事件。
- 子会话的 `session/request_permission` 仍进入父 Chat 的权限队列，弹窗额外显示 `Subagent: <name>`。Stop 仍向父 `session/cancel`，由 codex-acp 中断其正在运行的子代理；`session/load` 中的子会话公告和历史块走同一映射。
- 适配器是长驻进程，会再 spawn 一个 `codex app-server` 子进程；`internal/session` 用进程组退出清理，一起杀掉。

bundle 的 AIR 私有扩展、steering、goal 等能力没有在 GUI 里实现；subagent 已通过 ACP v1 draft 的 child-session 能力接通，不依赖 `_meta.jetbrains.air`。当前客户端对 draft 的支持不完整（`session_message_chunk`、upsert、`null` 清除、idle 语义），见 [acp-conformance.md](acp-conformance.md)。

## 认证

应用不处理登录：

- `initialize` 返回 `authMethods`：API Key、ChatGPT。连接要求认证时只展示名称、描述和可复制命令。
- 登录提示固定为 `codex login`，由用户在外部终端执行；应用不代跑、不轮询、不打开终端。
- 也可由用户在外部设置 `CODEX_API_KEY` / `OPENAI_API_KEY`；GUI 不保存 Codex API key。
- `codex-acp` 会打开浏览器完成 ChatGPT 登录，但那需要客户端主动调用 `authenticate`；本应用不调用，保持“只展示”。

## 日志

Codex CLI / 适配器的 stderr 由会话收集，写入 `<data>/logs/codex.log`（1 MiB 滚动）。连接时的命令行（node + bundle 路径）也记录在日志里；`CODEX_PATH` 通过环境变量传入，不写入日志（当前没有查看面板）。

## 构建 / 升级

```bash
scripts/vendor-codex-acp-local.sh          # 从 codex-acp-main 安装依赖、构建并 vendor
CODEX_ACP_SKIP_INSTALL=1 scripts/vendor-codex-acp-local.sh  # 复用 node_modules
scripts/vendor-codex-acp.sh                # 可选：直接 vendor 官方 2.6.0 bundle
scripts/vendor-codex-acp.sh 2.6.1          # 指定官方版本
CODEX_ACP_SOURCE=/path/to/pkg.tgz scripts/vendor-codex-acp.sh
node scripts/codex-acp-smoke.mjs           # initialize（需要 codex，不调用模型）
```

本地脚本执行 `npm ci` → `npm run build` → `npm pack`，再把本地 tarball 交给 `scripts/vendor-codex-acp.sh`。后者在临时目录安装该包（`--omit=optional` 不下载 Codex 原生二进制），校验包名/版本、执行 `node --check` 和 bundle `--version`、验证 `CODEX_PATH` 支持，再更新 bundle、许可证、`THIRD_PARTY_NOTICES.md` 和 `SHA256SUMS`。源码路径可用 `CODEX_ACP_SRC` 或脚本首个参数覆盖。

升级步骤：

1. 将 `codex-acp-main` 同步到目标上游源码，执行 `npm ci`、`npm run typecheck`、`npm test`。
2. `scripts/vendor-codex-acp-local.sh`（已安装依赖时可用 `CODEX_ACP_SKIP_INSTALL=1`）。
3. `node scripts/codex-acp-smoke.mjs`（只做 initialize，不调用模型）。
4. `go test ./internal/agent ./internal/session`。如需真实模型冒烟：`ACP_REAL_CODEX=1 go test ./internal/session -run TestRealCodex -v -count=1`（会消耗额度）。本地源码自己的真实事件测试见 `.agents/skills/run-codex/SKILL.md`。
5. 更新本文的版本表、sha256 和 [discovery.md](discovery.md)，提交 bundle 和元数据。

不要在启动时 `npm install` / `npx` / 重新 bundle。

## 本地源码验证（2026-12-07）

Node `24.16.0`，本地 codex-acp `2.6.0`、SDK `2.6.0`。类型检查、本地构建、bundle 与 `dist/index.js` 的逐字节校验、`SHA256SUMS`、Go `internal/agent` / `internal/session` 回归全部通过。系统 Codex CLI `0.174.0` 的 initialize 和 `TestRealCodex` 通过：收到 `ok`，stop reason 为 `end_turn`。源码的 `run-codex` 脚本也正常完成并收到消息、token 用量与回合结束事件；该脚本使用锁文件安装的 Codex CLI `0.166.0`。

源码测试未全部通过：

| 检查 | 结果 | 失败位置与实际差异 |
| --- | --- | --- |
| `npm test` | 2510 通过、2 失败、39 跳过 | `standard-subagent-live.test.ts`：恢复子代理时，`capabilities`、`cwd`、`state` 更新顺序与快照不同；重新附加父会话后，终端输出 delta 与完成状态合并在一个更新中，快照预期两条更新。两项均可单独复现。 |
| `npm run test:integration` | 18 通过、1 失败 | `shell-approval.test.ts` 的允许执行用例要求完成事件包含 `shell-ok`；实际输出已由独立的 output delta 发送，完成事件只带状态和退出码。Codex 日志显示命令正常输出 `shell-ok` 并以退出码 0 完成。 |

文件监听测试在沙箱内超时，在沙箱外通过；上表是沙箱外的完整测试结果。保留源码及快照作为基线，未为消除这些失败修改源码或更新快照。

## 常见错误

- `codex: the Codex CLI was not found...`：`codex` 不在登录 shell PATH；安装 Codex CLI 或设置 `ACP_GUI_CODEX` / `paths.codex`。
- `Cannot find module '@openai/codex/bin/codex.js'`：不是通过 `CodexLaunchSpec` 启动，子进程缺少 `CODEX_PATH`；重跑正式启动路径，不要直接裸跑 bundle。
- `Node.js 22+ required`：升级 Node，或设置 `ACP_GUI_NODE`。
- `authMethods` / `-32000`：Codex 未登录或模型不可用；在外部执行 `codex login` 后重连。
- 启动后立即退出：看 `logs/codex.log`，常见原因是 Codex CLI 版本过旧或 `codex app-server` 不可用。

## 来源

- 官方适配器：https://github.com/agentclientprotocol/codex-acp
- npm：`@agentclientprotocol/codex-acp@2.6.0`（Apache-2.0）
- Codex CLI：https://github.com/openai/codex（Apache-2.0）
- 本仓库 bundle 由 `scripts/vendor-codex-acp-local.sh` 从本地 `codex-acp-main` 构建，运行时不安装依赖或重新构建。
