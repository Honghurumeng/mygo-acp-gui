# AGENTS.md

## 目标
用 Go + MyGo 做原生 ACP GUI：检测内置的 pi / command-code / codex / opencode / agy 是否可用，选择 agent 和工作区后聊天。

## 文档规则
- 本文件最多 60 行，只放目标、铁律和文档索引。
- 其余设计必须写进 `docs/design/` 下的单独文档；只要会超过 60 行，绝对改用单独文档记录。
- 新增或修改设计后，同步更新下面的索引和对应文档。

## 设计文档
- `docs/design/architecture.md`：整体架构、Go 包划分、ACP 客户端、MyGo UI、数据与安全。
- `docs/design/acp-conformance.md`：ACP v1 稳定/草稿边界、私有扩展、能力协商缺口与合规待办。
- `docs/design/discovery.md`：内置 agent 表（pi、command-code、codex、opencode、agy）、launch spec、交互式登录 shell 优先的路径解析、initialize 探测、状态机、npm/manifest 新版本提示、手动测试。
- `docs/design/pi.md`：pi-acp vendor、SDK/zod 依赖、Node/pi 版本、PATH、认证、更新。
- `docs/design/pi-fork.md`：fork pi-acp 的最小改动、原始分支回放与模型上下文区别、失败部分输出、每轮 user entry id、vendor 接入与验证。
- `docs/design/pi-chat.md`：不用 ACP 的简单对话（print / json / rpc），参数、取结果、退出与 Go 接入。
- `docs/design/pi-subagent.md`：内置 pi 子代理扩展（写入扩展目录、PI_ACP 门禁、composer 子代理模型/推理强度选择器与状态文件、Agents 面板 custom entry、子进程约束）。
- `docs/design/pi-tps.md`：内置 pi token 速度扩展（acp-gui-tps.ts、PI_ACP 门禁、按每条 assistant message 的生成窗口与 `usage.output` 加权、setStatus → `_meta.piAcp.status`、GUI pill/Took 行显示与 `userTurns[].tps` 持久化）。
- `docs/design/one-off.md`：一次性任务的 URL / Key / 模型设置、模型列表获取/下拉与手填、简短问答测试、OpenAI / Anthropic / Gemini 原生 API 直连（无协议转换）、超时与安全、思考块总结、用量记账。
- `docs/design/command-code.md`：Command Code 启动、已验证 ACP 流程、权限/取消、测试。
- `docs/design/codex.md`：codex-acp 本地源码构建的 bundle、系统 Codex CLI/`CODEX_PATH`、认证、更新与测试。
- `docs/design/opencode.md`：OpenCode 的 ACP 支持、`opencode acp` 启动、模型 configOptions、私有 child_update 子代理列表（无对话流子代理卡片、普通 tool card、行字段、历史 hydrate 与 `session export` 子代理用量）、进程清理与更新策略。
- `docs/design/agy.md`：Antigravity CLI（`agy acp`）的 ACP 实测、登录、供应商（Gemini / OpenAI / Anthropic 本地桥、`.env`）设置、JSON/SSE 流式兼容、静默失败、手动推理档位、模型/模式、每会话进程、路径与更新策略。
- `docs/design/features.md`：多会话、会话 ID 复制、发现探测、配置/模式、原始历史与空白非边界的片段折叠、图片（附件 / 工具卡片 / 正文 Markdown 内联路径）、空回复告警、用户消息复制、快捷消息（助理模式/空行分隔/内置标记/只读/保留自定义恢复）、MCP、命令面板、消息跳转、计划/用量、回合分叉（仅 pi）。
- `docs/design/webhook.md`：飞书 Webhook 通知（自定义机器人地址、事件选择、发送/失败处理、持久化与安全）。
- `docs/design/terminal-resume.md`：标题栏标题后的终端按钮：内置 agent 的原生 CLI resume 命令、系统终端启动与临时脚本、agy 供应商环境、限制与测试。
- `docs/design/toolcards.md`：对话流工具卡片：`parseToolCall` 解析管道、按 ACP kind 的形态（edit 内联 diff、execute 输出/exit、read/search 代码块、think/fetch/MCP）、截断与 i18n。
- `docs/design/viewer.md`：Git / Files 共用的浮动查看卡片：Diff/View/Edit、Markdown、保存、可调宽度。
- `docs/design/mermaid.md`：Markdown 里的 Mermaid 图表：streameraid / go-mermaid SVG、主题调色板、尺寸、缓存、回退。
- `docs/design/multi-session.md`：pi / Command Code / OpenCode 单进程多会话能力调查与结论。
- `docs/design/group-chat.md`：Grok Bot 群聊调研、共享事件日志 + 每 Bot 独立 runtime 的推断，以及本应用群聊 MVP（路由、handoff、权限、成本）。
- `docs/design/protolab.md`：全宽 Protolab 面板（内嵌 Web UI 作为 app frontend、`mygo.BindAs` 绑定服务替代 REST、无端口、数据 `<PathUserData>/protolab.json`、主题/语言同步）。
- `docs/design/git.md`、`docs/design/files.md`：右侧 Git 面板（状态/图表、加高的分支切换入口、当前分支提交总数、提交、fetch/pull/push）与 Files 面板（居中图标工具栏、懒加载文件树、Git 状态、右键、拖动移动）。
- `docs/design/usage.md`：Settings 下方的本月/本年日历双柱堆叠图（左 Token / 右花费、独立刻度与货币切换）、hover 日/月前 10 行明细与同范围 Agent 汇总、独立用量设置（模型分组含价格/模型分配两页）、模型冒号标签解析、usage.json v2 设置与只读 archive 账本、缓存失效。
- `docs/design/subscriptions.md`：OpenCode Go / Command Code（GOAT 等）订阅 key、实时用量与到期/重置时间、侧栏订阅按钮与面板。
- `docs/design/components.md`：本地 UI 组件层（widgets.go 样式、buttoncolors.go 派生色、components.go 有状态组件、图标子集）、对话顶部方形侧栏按钮、交互约定。
- `docs/design/button-contrast.md`：按钮辨识度审计、任务拆解、宿主感知三态与轮廓、线性 sRGB 对比度、i18n/交互回归与复核边界。
- `docs/design/layout.md`：窗口三栏宽度、左右分栏拖动热区、边界收口、双击重置与持久化。
- `docs/design/themes.md`：外观（system/light/dark）、主题目录（default/nord/solarized/catppuccin/claude/green/green-soft/vscode/everforest/one-dark/tokyo-night）、按钮派生色、持久化、原生外观同步。
- `docs/design/fonts.md`：分区字体大小（workspace 列表、对话流含子代理任务/结果详情、输入框、Git 面板）、标题层级、百分比缩放、持久化。
- `docs/design/i18n.md`：中英双语（系统/en/zh-Hans）、`T`/`Tf`/`TS`、词典与 MyGo 自带文案、设置面板切换、翻译校验与按钮布局回归。
- `docs/design/plan.md`：测试、MVP 范围、后续、非目标、待定问题、参考链接。

## 铁律
- 客户端能力保持 `fs: false`、`terminal: false`；只做展示和权限审批。`subagents` 属于 ACP v1 draft，文档不得写成稳定标准（见 `docs/design/acp-conformance.md`）。
- 不代登录、不内嵌终端、不捆绑 Node；Node 与模型凭据由用户自备，登录只展示 agent 的 `authMethods`/命令。
- 退出清理 agent 进程组；initialize 探测 5 秒超时，配置探测异步执行，失败不阻塞启动。
- 不做 registry 全量发现/在线目录/自动安装；只支持内置表，新 agent 走代码 + 发版。
- pi / codex 不走 npx；直接用 `resources/agents/{pi-acp,codex-acp}/*.bundle.mjs`，不在启动时打包；pi 重打走 `scripts/vendor-pi-acp-local.sh` 或 `scripts/vendor-pi-acp.sh`，codex 重打走 `scripts/vendor-codex-acp-local.sh`（本地源码，`CODEX_PATH` 指向系统 codex）。
- opencode / agy 直接用用户安装的 `opencode acp` / `agy acp`（不捆绑、不需要 Node）；OpenCode 的会话共享一个 agent 进程（`session.Shared`，按 sessionId 路由与 detach），agy 每会话独立进程；更新检查 OpenCode 按已安装 major 查 npm（失败静默）、agy 读官方纯文本 manifest（失败在侧栏提示）；OpenCode 自己的 `opencode serve --service` 后台守护进程不由本应用启动或清理。
- 每次打包发版前先升级 `mygo.json` 的 `version`（semver，当前从 0.4.0 起），并同步 `docs/design/architecture.md` 的版本号，再执行 `go tool mygo build`。
- 对页面UI进行修改时，需要同步修改i18n。
