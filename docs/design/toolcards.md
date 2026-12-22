# 对话流工具卡片

本文记录对话流里一次工具调用（ACP `tool_call` / `tool_call_update`）的展示：解析管道、按 `kind`
分派的卡片形态、折叠与展开约定、截断与安全、i18n 与测试。实现见 `internal/ui/toolview.go`（解析）、
`internal/ui/toolimages.go`（图片解析、异步解码与缩略图）、`internal/ui/toolcards.go`（渲染）、
`internal/ui/session.go`（建立工具消息）、`internal/ui/components.go`（`codeBlock` / `codeLines`）和
`internal/ui/text.go`（ANSI 与控制字符）。

## 目标

- 折叠态一行说清「做了什么、对谁做的、结果怎样」；展开态给出该工具最有用的内容，不再把 payload
  拍平成字符串。
- 按 ACP `kind`（`read` / `edit` / `delete` / `move` / `search` / `execute` / `think` / `fetch` /
  `switch_mode` / `other`）分派渲染；未知 kind 安全兜底，不丢内容。
- 只消费 agent 已经发出的字段：`kind`、`title`、`status`、`locations`、`content`（含 `diff` 块）、
  `rawInput`、`rawOutput`。
- 非目标：不代执行工具、不内嵌终端、不读工作区文件补 diff（客户端能力保持 `fs: false`、`terminal: false`）。

## 背景：diff 曾经整体丢失

改版前 `Message` 只有 `Title` / `Status` / `Detail`，`toolDetail` 把内容拍平成
`rawText(content)` → `rawText(rawOutput)` → `compactJSON(rawInput)`，并静默截断到 2000 / 240 字符。
pi-acp 与 codex-acp 对 edit/write 发的是标准 ACP `diff` content 块，`rawText` 只认 `text` / `content`，
于是 diff 返回空，卡片展开后显示按键名排序、`\n` 被转义的 `rawInput` JSON，240 字符即断。
`session.ToolCall.Kind` 与 `Locations` 虽然解析了，UI 也没用。

现在 diff 由 `toolview.go` 解析成结构化 `ToolDiff`，卡片内联 `editor.DiffView`；文本兜底仍保留。

## 数据与解析

`Message` 增加结构化工具视图，`Detail` 保留为纯文本兜底：

```go
type Message struct {
	// ... 既有字段
	ToolKind    string     // ACP kind；空表示老 agent
	ToolPaths   []string   // locations 里的路径
	ToolDiffs   []ToolDiff // edit/write/delete/move
	ToolImages  []ToolImage // 工具返回或查看的图片
	ToolExit    *int       // execute 的退出码
	ToolCwd     string     // execute 的 cwd（展开态底部）
	ToolOffset  int        // read 的起始行
	ToolLimit   int        // read 的行数
	ToolPattern string     // search 的高亮子串
	ToolURL     string     // fetch 的链接
	ToolQuestions      []ToolQuestion      // ask_question 的题目（rawInput.questions）
	ToolQuestionAnswer *ToolQuestionAnswer // 用户回复：选项标签/Other 或跳过；由本地 archive 恢复
	ToolStart   time.Time  // 首个 update
	ToolEnd     time.Time  // 终态 update
}

type ToolQuestion struct {
	Question string
	Options  []string // agent 给出的选项标签
	Multiple bool     // is_multi_select
}

type ToolQuestionReply struct {
	Selected []string // 选中的选项标签
	Other    string   // 自由输入
}

type ToolQuestionAnswer struct {
	Replies []ToolQuestionReply // 与题目顺序对齐
	Skipped bool
}

type ToolDiff struct {
	Path, OldPath string // OldPath 仅 move
	Old, New      string // 允许空侧
	Operation     string // add / update / delete / move
	Partial       bool   // 只覆盖文件的一段，行号不可信
}

type ToolImage struct {
	Path, Name    string // 图片文件；Data 为空时从这里读
	MimeType      string
	Data          string // ACP image block 的 base64
}
```

- `parseToolCall(call)` 是纯函数：解析成功返回 `toolCallView`，失败保留 `Detail`，绝不丢内容。
- diff 解析顺序：`content[]` 里 `type == "diff"` 的块 → `rawInput.oldText/newText`（pi 流式阶段、
  旧载荷）→ `rawInput.edits`（数组或 JSON 字符串，pi 的 `edits[]`、也认 `old_string/new_string`）→
  write 的 `rawInput.content` 合成全新增 → 都没有时退回文本。
- `oldText` 允许为 `null`（codex 新增文件），按空侧处理；操作从 `_meta.kind` 或空侧推断。
- **一个调用可以带多个 diff 块**：pi 一次一个整文件块；codex 的 `apply_patch` 每个文件一块，同一文件
  按 hunk 分多块（`_meta.kind = add|update|delete`，`oldText` 是该 hunk 的旧文本）。按 `path` 分组：
  单块按整文件渲染并显示行号；同一文件多块、或 `_meta.kind = update` 的块按 hunk 处理
  （`Partial`、隐藏行号、`ContextLines: -1`），不伪造跨块行号。
- `_meta.kind` 是 codex 私有字段，只用于增强，缺失按 `update` 处理。
- 图片解析顺序：`content[]` 的 `image`（含 `content` 包一层，codex 的 image generation）→
  `resource_link` 的 `uri`（codex `view_image`）→ `locations` / `rawInput.path` 里扩展名是图片的路径
  （pi 的图片 read）→ `rawOutput` 里的 `image` / `resource_link`。最多 4 张，单张解码上限 15 MB。
- 同一张图被多个字段重复报告时只画一次：按 base64（`Data`）或路径去重，保留第一次出现的那条。
  pi 的 read 结果会把图片同时放进 `rawOutput.content` 和 `rawOutput.structuredContent`，而收尾的
  `tool_call_update` 不带 `locations` / `rawInput`，只靠 `rawOutput` 取图，去重前同一张图会画两遍。
- pi-acp 在结果没有文本时会把整个 result 序列化成文本块；若这段 JSON 的 `content` 是 image 数组，
  就从中取图并丢掉这段 JSON，卡片只显示图片，不显示 base64。
- 文档文本统一 `stripANSI` + 控制字符清理（保留 `\n` / `\t`），文本上限 256 KiB（截断并加省略号）；
  diff 两侧不截断，交给渲染层控制高度。
- 退出码：优先 `rawOutput.exit_code` / `exitCode`（codex），其次正文尾部的 `exit code: N`（pi-acp
  在非 terminal 客户端上拼接），解析后从正文剥离。
- `rawInput` JSON 只在它是工具可读内容时兜底（`other` 等）；`execute` / `read` / `search` / `fetch` /
  `think` 的参数已由标题和 header 表达，不再显示 JSON。
- `ask_question`（agy）：工具名或标题为 `ask_question` 且 `rawInput.questions` 能解析成
  `ToolQuestion[]` 时，卡片改画问题与回复，不再显示 rawInput JSON；其他工具碰巧带
  `questions` 字段不受影响。
- 回复（`ToolQuestionAnswer`）在用户点 `Send answer` / `Skip` 时写入消息并按 `toolCallId` 存进
  `sessions.json` 的 `Session.AskQuestions`；`session/load` 只重放 `tool_call` 的
  `rawInput.questions`，不重放答案，所以回放时由 archive 按 `toolCallId` 恢复（详见 [agy.md](agy.md#ask_question-与提问表单elicitationcreate)）。
- 老 agent：`Kind == ""` 时按标题动词与 `rawInput` 保守推断，推断不了归 `other`。
- `applyToolPresentation` 只在新更新确实带了数据时覆盖字段：状态-only 的后续更新（codex 完成时只发
  `status`）不会清掉 diff；diff 到达时清掉先前展示的 rawInput JSON。

## 卡片骨架

所有 kind 共用一行 header，折叠时只有这一行：

`[箭头] [图标/verb] [目标] [统计] … [耗时] [exit/状态]`

- 箭头是 `widgets.go` 的 `expandArrow`：两条圆头线段画在固定方块里，收起朝右、展开朝下，
  不用 `▸` / `▾` 字形（字形宽度和行高随字体变，换向会挤动后面的 header）。

- 图标沿用 `icons.go` 现有集合：`terminalIcon`（execute）、`codeIcon`（edit）、`filePlusIcon`（新增）、
  `folderTreeIcon`（search）、`sparklesIcon`（think）、`gitCompareIcon`（move），read 用
  `fileIconFor(basename)` 的类型图标。不新增 SVG。
- 目标：路径（basename 加粗、目录 muted）、`$ 命令`（等宽）、search 标题、fetch 主机名。
- 统计：edit 的 `+N`（Success）与 `−M`（Danger），search 的 `N matches in M files`（单数单独处理）。
- 耗时：`ToolStart` 到 `ToolEnd`，≥100ms 才显示；到终态后停止计时。
- 状态：保留 `toolStatusLabel` 文案（测试与无障碍依赖）。`failed` 用 `t.Danger`，`in_progress` 用
  `Warning`；`execute` 有 exit code 时用 `exit N` 徽章代替状态词，非 0 一律 Danger。
- 卡片不提供 Copy / `Open file` 这类的操作按钮，只负责展示；要看文件内容用右侧 Files 面板。
  展开面板里只有 `Show …` 行预算按钮；header 整行是折叠开关，不放嵌套可点击元素。
- 不用 tooltip：header 一行已说清目标，被截断的命令/路径用展开态看全文。
- 展开态正文统一套 `toolCardScroll`（`mui.Scroll().MaxHeight(toolCardMaxHeight)`，320 DIP）：输出、
  文件文本、reasoning 都可能是无界长度，超出一张卡片的高度就在卡片内滚动，header 与 `Show …`
  按钮留在滚动区外。“`Show N earlier lines`” 是行预算，最大高度是像素预算，
  两者独立：先截行，再按高度滚动。
- 可展开判定是「有 diff 或文本」：两者都没有时画一行紧凑事件（编排调用 `wait_agent` 等），
  exit code 仍显示在这一行的状态位。
- 子代理工具用同一渲染器。`Subagent · <name>` 标记只画在没有卡片的孤儿 child 行上（`ScrollHorizontal` + `MaxWidth`，超长时横向滚动）：行在子代理卡片窗口里时卡片 header 已经点名，逐行重复会挤掉工具标题；assistant 正文不显示标记行。
- OpenCode 的子代理不走子代理卡片：父代理原生 `subagent` 工具调用即使带 `kind:"think"`，在 `styleOpenCodeSubagentToolCall` 里改按普通工具卡渲染；子代理自身只出现在 Agents 托盘，其 child transcript 行留在带 `SubagentID` 的隐藏消息里供详情弹窗取结果，不进主对话流。
- 子代理卡片（`RoleSubagent`，非 OpenCode child）展开后，child transcript 不插入主列表，而是按原顺序画在卡片内：
  header、状态和 `RESULT` 摘要留在窗口外，下面是 metadata 与 `TRANSCRIPT` 窗口；窗口是
  `mui.List`（位置和跟随状态存在 `Subagent.Transcript`，`MaxHeight(340)`，即
  `subagentTranscriptMaxHeight`），带背景、边框、独立滚动条和行虚拟化，长 transcript 不会每帧
  全部重建。列表 `FollowEnd`：新行到达时停在末尾，用户往上滚后不再拉回，滚回末尾又恢复跟随；
  滚轮沿 MyGo 的命中链先滚窗口、再滚外层对话。没有 transcript 时不画空窗口；没有卡片的孤儿
  child 行仍按平铺行兜底。

## 按 kind 的形态

| kind | 折叠态 | 展开态 |
|---|---|---|
| `edit` / `delete` / `move` | 图标 + verb + 路径 + `+N −M` | `editor.DiffView` + `FitContent`：unified、`DiffInlineWordAlt`、只读、按路径上语言 |
| write（新增） | `filePlusIcon` + 路径 + `+N` | old 空侧的全绿 diff（识别靠 `oldText: null` / `_meta.kind: add`） |
| `execute` | `$ 命令`（等宽）+ exit 徽章 | 等宽输出块（尾部 200 行），底部 cwd 一行 |
| `read` | 类型图标 + `Read` + 路径 + 行范围 | 图片：缩略图（点击看大图）；文本：`codeLines` 高亮 + 行号（从 offset 起），尾部 300 行 |
| `search` | `Search` + 标题 + 命中统计 | 等宽结果，pattern 高亮，尾部 200 行 |
| `think` | `sparklesIcon` + 标题（muted，无卡片表面） | 完整文本 |
| `fetch` | `Fetch` + 主机名 | 完整 URL（`mui.Link`）+ 摘要文本 |
| `switch_mode` | 一行事件 | 无 |
| `other`（含 MCP） | 标题 | 图片（若有，点击看大图）；JSON 高亮（`codeLines`）或 muted 文本 |
| `ask_question`（`other` + questions） | `Question` + 首题 + `N questions`（多题）+ `Answer: …`（回复/已跳过） | 逐题列出问题、多选提示与 `Answer` 行；等待中显示 `Waiting for your answer…`，无记录显示 `No answer recorded.` |

### edit / write / delete / move

- diff 内联在卡片里，不跳查看器，也没有打开文件的按钮；要看当前文件内容走右侧 Files 面板。
- diff 下方的平铺文本只在 `failed` / `cancelled` 时显示（`toolDetailUnderDiff`）：command-code 的完成文案是
  `Edited <path>` 加一段新内容片段，与已渲染的 diff 重复，完成态不再打印。
- `editor.DiffState` 缓存为 `Message` 的非导出字段（diffs 或字体变化时重建），构造与 `viewerDiff`
  （viewer.go:293）一致：`Wrap: true`、`LineHeight: 1.4`、`Font: {Size: chatFont(11)}`、
  `editor.LanguageFor(path)`。
- 整文件块：`ContextLines: 3`、显示行号；hunk 块：`ContextLines: -1`、`NoLineNumbers: true`。
- 高度：总行数 ≤ 400 时 `FitContent`；更大的 diff 固定 280 DIP 高、在卡片内滚动；多文件叠加时再受
  展开态 320 DIP 的正文上限约束。
- 多文件 patch 每个文件先画一行文件头（图标 + 路径），再画自己的 diff。
- 移动按 `Operation = move` 归类（`OldPath` 只用于推断操作），卡片头仍只显示新路径，两侧语言按新路径；删除的 new 为空。

### execute

- 命令来自 `title`（pi-acp 直接发命令，codex 发 `stripShellPrefix(command)`），等宽、单行省略；
  `rawInput.cwd` 存在时在展开态底部一行 muted 显示（原先放在 tooltip 里，已去掉）。
- 输出先剥 ANSI 与控制字符；等宽、换行、可选中，画在窗口背景的圆角块里。
- 长输出默认显示尾部 200 行（终端最有用的一段），上方 `Show N earlier lines` 展开全文、
  `Show less` 收起；展开后保留全文（≤256 KiB）。
- 不合并连续 bash 调用：命令与输出一一对应更重要。

### read

- 路径取 `locations[0].path`，缺失时从标题取；行范围来自 `rawInput.offset/limit`，无参数时不显示。
- 展开用 `codeLinesFrom`（components.go）：行号从 offset 起，语法高亮、换行；默认只渲染尾部 300 行，
  用同一组展开/收起按钮。
- 图片文件（PNG/JPEG/GIF/WebP/BMP/SVG）即使没有正文也可以展开：展开后显示缩略图，点击用已有的
  图片预览弹窗查看大图并下载。缩略图保持原始宽高比，缩到 260×200 内：元素就是图片本身，
  不套固定方框、不补空白边，不放大到模糊；两向都极小的图放大到 48 点，仍可点击。
- 图片读取异步进行：展开时先显示 `Loading image…`，完成后替换为图片；失败时显示原因（过大、符号
  链接、无法解码等），不影响卡片其他内容。
- codex 的 read 只有标题没有正文，且路径不是图片时：卡片退化成一行紧凑事件，不产生空折叠面板。

### search

- 标题原样显示（pi 的 `grep "x" in path`、`find "glob" in path`、`ls path`；codex 的 `searchTitle`）。
- 统计按 `path:line:` 行分组计数；二进制或非标准输出解析不了就不显示统计，不猜。
- 展开：等宽结果，命中行里 pattern 的每处出现都用 `Warning` 淡底高亮（纯子串，不执行正则）。
- `ls` / `find` 结果暂时仍按等宽文本显示（文件行图标未接）。

### think

- codex 把 reasoning item 发成 `kind: "think"` 的工具调用（含 `Guardian Review`）。它是思考，不是动作。
- 不画卡片表面：一行 `sparklesIcon` + muted 文本，有正文时可展开，与 assistant 的 `Thinking`
  collapsible 视觉一致；仍保持独立消息，顺序由 ACP 事件决定。

### fetch

- 主机名来自 `rawInput.url` 或标题里的第一个 URL；header 只显示主机。
- 展开给完整 URL（`mui.Link`，由 MyGo 校验并打开浏览器）与返回文本。

### ask_question（Antigravity）

- `ToolQuestion` 解析 `rawInput.questions` 的 `question` / `options` / `is_multi_select`；
  `ParseToolCall` 清空原本的 rawInput JSON 兜底，`toolHasBody` 把有题目的卡片视为可展开。
- 折叠 header：`Question` + 第一道题（展开前单行）+ 多题时 `N questions` 徽标 + 回复摘要
  （`Answer: <选项标签/Other 以 ", " 连接，多题以 " · " 连接>`，跳过显示 `Answer: Skipped`）
  + 耗时 + 状态。展开正文按题号列出问题，多选加 `Select all that apply.`，下面一行
  `Answer` + 回复；`Other` 文本与选中标签都保留，与 agy 的 `A1: Auth, Cache, Extra` 一致。
- 尚未回答且状态非终态显示 `Waiting for your answer…`；已终态但 archive 没有记录（例如旧版本
  保存的会话）显示 `No answer recorded.`，不伪造答案。
- 回复来源：elicitation 面板提交/跳过时 `elicitationReplies` 把选项 `const` 换回用户看到的
  `title` 标签并保留 `Other`，由 `recordAskQuestionAnswer` 挂到对应 `ToolCallID` 的消息并写入
  archive。`session/load` 回放时 `applyUpdate` 按 `toolCallId` 从 archive 取回回复；agy 自己虽
  把回答存进其内部会话 DB，但 ACP `session/load` 只重放 `rawInput.questions`，不重放答案。

### other / MCP

- MCP 标题形如 `MCP <tool> on <server>`，暂时原样显示，未拆 chip。
- 没有工具输出时保留 `rawInput` 的紧凑 JSON（`compactJSON` 超过 240 字符截断）；显示正文若仍是合法 JSON 就用 `codeLines` 高亮，否则 muted 文本；平铺正文超过 2000 rune 先截断，可用 `Show all` 展开全文。
- codex 的 image generation 是 `kind: "other"`：展开后先画返回的图片（ACP image block 的 base64），
  再显示 `Revised prompt` 等文本；没有图片时保持原样。

## 截断与安全

- 文本在解析时一次截到 256 KiB；显示层再按工具收口：命令/搜索尾部 200 行、read 尾部 300 行、
  diff 400 行、平铺文本 2000 rune。截断都可展开（`Show N earlier lines` / `Show all` / `Show less`），
  展开后是全文。
- 所有进入 UI 的文本先剥 ANSI 与控制字符；工具输出按字面显示，不做 Markdown 解释。
- diff 只来自 ACP `content` / `rawInput`，**不读工作区文件**：`fs: false` 不因渲染改变。
- 图片只来自 ACP `content` / `rawOutput` 的 image 与 resource_link，或这次调用自己报告过的图片路径；
  不做目录扫描。路径读取沿用 `files.ReadImage` / `files.ReadImageFile`：拒绝符号链接、上限 15 MB，
  工作区外只读 agent 明确报告的那一个绝对路径，不扩大成任意浏览。
- 卡片不读工作区文件、也不打开文件：删除 `toolCardActions` / `toolOpenFileButton` /
  `toolWorkspaceEntry` / `toolDiffText`，路径只为 header 展示而解析。

## i18n

- 新增动词与文案：`Edited` / `Created` / `Deleted` / `Moved` / `Read` / `Search` / `Fetch` /
  `exit %d` / `Show %d earlier lines` / `Show all` / `Show less` /
  `1 match in 1 file` / `1 match in %d files` / `%d matches in 1 file` / `%d matches in %d files`。
- 图片相关：`Loading image…` / `View image in tool call` / `Cannot show this image: %s` /
  `The image data is not valid base64.` / `The image is empty.` / `The image is too large to show.` 等，
  全部走 `T` / `Tf` 并进入 `zh-Hans.json`。
- 回合折叠：`1 thought` / `%d thoughts` / `1 tool call` / `%d tool calls` / `1 status notice` /
  `%d status notices` / `Toggle turn details: %s`。
- ask_question 卡片：`Question` / `Answer` / `Answer: %s` / `Skipped` / `No answer recorded.`；
  多题复用 `%d questions`，多选复用 `Select all that apply.`，等待复用 `Waiting for your answer…`。
- 走 `T` / `Tf`，`go test ./internal/i18n` 校验字面量与动词顺序。
- 状态文案（`Pending` / `In progress` / `Completed` / `Failed` / `Cancelled`）不变，测试与无障碍名稳定。

## 片段折叠

工具卡片本身默认折叠成一行 header，但一回合几十个调用仍会把正文和最终总结冲散。`foldTurnDetails`
（`app.go`）在 `conversationRows` 末尾把**连续的**思考、工具和状态通知收进一行 `RoleDetails` 计数条：

- 分段：遇到 assistant 的可见正文（`strings.TrimSpace(Text) != ""` 或有图片附件）、非通知的系统行（如 `RoleError`）、
  回合结尾行或新 prompt 就断开，下一段重新计数。同一回合可以有多段，如
  `2 thoughts · 1 tool call` → 正文 → `1 tool call`，计数条贴着它隐藏的那段工作。
- 空白：只含空格、换行、制表符或 Unicode 空白的正文不切段；已完成且正文、思考、附件都不可见的
  助手行不进入显示列表，不留下空白列表项。有思考但只有空白正文时仍参与同一段折叠。判定不改写
  `Text` / `Thought`，不丢弃流式空白 delta；未完成的空正文占位继续显示等待提示。图片附件（含等待
  异步解码的附件）不当作空行，assistant 图片使用与用户图片相同的缩略图/预览。
- 计数：`agent_thought_chunk` 累积的非空白 `Thought` 和 codex `kind: "think"` 的工具各算 1 段思考，其他
  `RoleTool` 算 1 个工具调用，可折叠的状态通知算 1 条状态通知；单数走 `1 thought` / `1 tool call` /
  `1 status notice`。
- 状态通知（`statusNotice()`）：所有 `RoleSystem` notice 都跟随回合折叠，包括 `queue` / `auto_retry` /
  `auto_compaction` / `unsupported` 进度、`turn_error`（含 error 级 `Turn failed` 与 `Turn aborted`）、
  `force_stop`（`Stopped by user.`）、扩展 `notify` 和 fork 提示；展开后按到达顺序显示原文及原 level
  颜色（error 红 / warning 黄 / info 灰）。同类通知各自保留独立行，不再原地覆盖上一行。`RoleError`
  本地/ACP 错误仍不折叠。
- 位置：计数条插在该段第一条被折叠行的位置（不是回合开头），点开后按原顺序插回，正文行不移动；展开
  后思考块和工具卡片退回各自的折叠状态（`Thinking` 默认收起、工具卡默认只露 header）。
- 状态：`Chat.DetailsOpen` 以段首隐藏行 id 为 key 存 `*bool`（MyGo disclosure 直接写指针），相邻段
  独立、默认收起、只在内存；`sessions.json` 与消息结构不变。
- 不折叠：第一个 prompt 之前的行（启动提示、重放碎片）。child transcript 根本不进
  `conversationRows`，由子代理卡片在自己的窗口里按顺序画；没有卡片的孤儿 child 行仍平铺兜底。
- 折叠时只留 `Thought` 的助手行整行不画；同时有正文的行保留正文、隐藏 `Thinking` 块（`hideThought`
  是每帧重建的绘制状态），并且它就是该段的边界。
- 测试：`TestTurnDetailsFoldsThinkingAndTools` / `TestTurnDetailsSplitsAtReplyText` /
  `TestTurnDetailsFoldPerTurn` / `TestTurnDetailsKeepFlatWithoutPrompt` /
  `TestTurnDetailsCountsThinkAsThought` / `TestDetailsLabel`；`details_whitespace_test.go` 另覆盖空白矩阵、
  实时/重放 13 段思考 + 46 次调用及同 ID 结果不重复计数、原始空白拼接、真实失败边界、图片保留/渲染、
  中英文计数条和等待提示。完整原始历史若含失败尝试的部分思考也会计入，不能为凑正常响应的计数而隐藏
  它或跨越错误行（pi 的上下文与 transcript 区别见 [pi-fork.md](pi-fork.md)）。

## 兼容与回放

- `session/load` 重放走同一 ACP 事件，diff 与 kind 会重新解析；`sessions.json` 不涉及工具消息结构。
- 老 agent（无 `kind`、无 `diff`）全部走兜底，不出现空卡片；只有 `rawInput` 的 edit 也能重建 diff。
- 协议面不变：客户端能力、请求/响应形状、权限流程都不动。

## 测试

```bash
go test ./internal/ui -run 'TestParseToolCall|TestApplyToolPresentation|TestToolCard|TestEditToolCard|TestExecuteToolCard|TestReadAndSearch|TestThinkFetch|TestAskQuestion' -v
go test ./internal/ui -run 'TestParseToolCallReadsImages|TestParseToolCallDropsImageResultJSON|TestToolCardShowsViewedImage|TestToolCardShowsEmbeddedImage' -v
go test ./internal/files
go test ./internal/i18n
```

- 解析：ACP diff 块（整文件、新增/删除、多 hunk、多文件）、`rawInput` 与 `edits` 兜底、退出码两种来源、
  ANSI/控制字符、read 范围、search 统计、fetch URL、未知 kind、`Detail` 兜底。
- UI（`mui.Tester`）：edit 折叠不出现 diff 正文与 JSON、展开后可展开；execute 显示命令、exit 徽章与输出；
  read 显示 `Read`/路径/行范围；search 显示命中统计；think 只有一行；fetch 显示主机与链接；结构化 JSON
  展开后可读；超长平铺文本可 `Show all`；展开态正文超出
  320 DIP 时只在卡片内滚动（`TestToolCardBodyStopsAtMaxHeight`）；稀疏/异常载荷不 panic。
  回归覆盖折叠开关、`chatMaxWidth`、编排调用不暴露传输 JSON。

## 已知取舍与后续

- 卡片不放 Copy / `Open file` 动作按钮（需要看文件时从右侧 Files 面板打开）。
- MCP 标题未拆 `server · tool` chip；多文件 patch 的 hunk 数量未标注。
- `ls` / `find` 结果未用文件图标；`think` 与 assistant 的 Thinking 仍是两套 collapsible。
- search 统计每帧重算，输出很大时可加缓存。
