# UI 组件层

## 目标

界面全部由 MyGo 自绘，不依赖第三方 UI 库。通用外观分两层放在 `internal/ui`：

- `widgets.go`：无状态样式函数，只抽颜色、尺寸、圆角等重复写法。
- `buttoncolors.go`：按钮的宿主色合成、三态派生色与线性 sRGB 对比度修正；详见 [button-contrast.md](button-contrast.md)。
- `components.go`：带跨帧状态或动画的组件，才用 `mui.Local`、`mui.Key`、`mui.Keyframes`。

`go.mod` 直接依赖 MyGo、streameraid、go-mermaid（纯 Go Mermaid→SVG，见 [mermaid.md](mermaid.md)）和 llm-protocol-translator（agy 桥协议翻译）；图标是 `internal/ui/icons/` 里的 SVG 子集，没有图标库。

## 图标

`internal/ui/icons.go` 用 `//go:embed` + `mui.MustParseSVG` 嵌入，方式与 `agenticons.go` 一致。
只加当前界面用到的图标，避免又长成一个图标库：

| 变量 | 来源 | 用途 |
|---|---|---|
| `messageSquareIcon` | Lucide `message-square` | 空状态：新建/无活动会话 |
| `messagesSquareIcon` | Lucide `messages-square` | 空状态：已连接 |
| `unplugIcon` | Lucide `unplug` | 空状态：没有可用 agent |
| `sparklesIcon` | Lucide `sparkles` | 空状态：开始对话 |
| `gitCompareIcon` | Lucide `git-compare` | Git diff：两边相同 |
| `gitBranchIcon` | Lucide `git-branch` | 右侧图标栏：Git |
| `folderTreeIcon` | Lucide `folder-tree` | 右侧图标栏：Files；空 workspace |
| `folderIcon` / `folderOpenIcon` | Lucide `folder`、`folder-open` | Files：折叠/展开文件夹 |
| `fileIcon` | Lucide `file` | Files：未知类型的文件 |
| `textIcon` | Lucide `text` | Files：文档（md、txt、rst…） |
| `bracesIcon` | Lucide `braces` | Files：JSON 等结构化数据 |
| `imageIcon` | Lucide `image` | Files：图片（png、jpg、svg…） |
| `terminalIcon` | Lucide `terminal` | Files：shell 脚本（sh、bash、ps1…） |
| `filePlusIcon` / `folderPlusIcon` | Lucide `file-plus`、`folder-plus` | Files：New file / New folder |
| `refreshIcon` | Lucide `refresh-cw` | Files：Refresh files |
| `circleXIcon` | Lucide `circle-x` | danger alert |
| `codeIcon` | Lucide `code` | code block 标题栏；Files：代码文件 |
| `copyIcon` / `checkIcon` | Lucide `copy`、`check` | code block 复制/已复制 |
| `settingsIcon` | Lucide `settings` | 侧栏左下角应用设置按钮；用量图的独立设置入口；Files：配置/构建文件 |
| `chartColumnIcon` | Lucide `chart-column` | 侧栏左下角 `Usage` 按钮：用量面板 |
| `chevronLeftIcon` / `menuIcon` | Lucide `chevron-left`、`menu` | 对话流顶部：收起/展开侧栏 |

- SVG 用 `stroke="currentColor"`，由 `mui.Icon(...).TextColor(...)` 跟随主题，深浅色不用分支。
- 新增图标时同时改 `icons/LICENSE`（Lucide ISC；部分图标来自 Feather，MIT）。
- `emptyStateCopy` 直接返回 `*mui.SVG`，不再用字符串图标名，拼错名会编译失败而不是运行时 panic。
- Files 的类型图标由 `internal/ui/fileicons.go` 的 `fileIconFor(name)` 按文件名映射（只看 basename，不读文件、
  不 stat），未知扩展名回退 `fileIcon`；配置/构建文件复用 `settingsIcon`，代码文件复用 `codeIcon`。
- 文件行图标一律用整块字形（`{}`、`<>`、画框），不用「页面轮廓 + 内部小标记」：13 DIP 下页框会挤掉内部标记，
  变成一团灰点。

## widgets.go

界面里反复出现的「小样式」一处定义、处处调用（MyGo 没有样式表，组件就是给元素设好样式的 Go 函数）：

- `mutedText(c, text, size)`：次要文字的基元，颜色取 `c.Theme().TextMuted`；返回元素，调用方继续
  `.Selectable()` / `.Grow()` / `.Tooltip()`。
- `caption(c, text)`：9px 单行次要文字，用于计数、状态、微提示。
- `sectionLabel(c, text)`：9px 加粗组标题；padding、Grow、旁边的数量由调用方叠加。
- `expandArrow(c, open, size)`：展开/折叠标记，在 `size × size` 的方块里用两条圆头线段画 chevron
  （收起朝右、展开朝下），替代 `▸` / `▾` 字形；两条线在尖端张成 110° 钝角，图形只占方块的 90%，
  方块本身保持不动，换向时行高、缩进和后面文字的位置都不变，两段线也比实心三角更贴近正文笔画。
  Workspace 标题、文件树、Git 提交、工具卡片、turn details、subagent 卡片共用。
- `signButton(c, label, plus, size)`：面是画出来的 `+` / `−` 的安静按钮（`quietButtonBase` 去掉文字后
  加 `signGlyph`），用于字号步进、预览缩放、New task、Add workspace、附件和 Stage/Unstage。
  `signGlyph` 与 `expandArrow` 同一套规则：`size × size` 方块、线宽 `max(1.2, size*0.12)`、圆头圆角，
  两条线各占方块 54%；不再混用 `＋` / `+` / `−` 字形。用 `currentColor` SVG 继承按钮修正后的 ink，
  不再在 Draw 闭包里固定捕获 `t.Text`；小于 10 DIP 的图标按尺寸缓存最小线宽，禁用时仅随 MyGo 整体半透明一次。
- `surfaceCard(c, e)`：给任意元素加 8 DIP 圆角与 `t.Surface` 背景；Gap/Padding/方向仍由调用方决定，
  用于工具调用卡片和附件行。
- `sunkenSurface(t)`：比面板 Surface 深一阶的派生色，用于窗口最右缘的图标栏；比例与原因见 [themes.md](themes.md)。
- `buttonBase(c, label)`：共同几何，8 DIP 圆角、`Padding(4, 6)`，只设 label；不全局加背景或边框，
  因为会话、文件等整行列表和右侧 rail 也使用它。
- `styleQuietButton(c, b, host)`：给已有元素装饰三态填充、固定 1 DIP 轮廓、ink 和焦点色，不创建元素或 children；
  `host` 传实际不透明宿主，Selection 等半透明色先与真实底色合成。显式尺寸不变，自适应按钮须预扣边框的 padding。
- `quietButton(c, label)`：普通独立动作的轻填充胶囊，常态就有可辨细轮廓，hover/pressed 从宿主色派生；
  `Cancel`、`Refresh`、菜单/弹窗里的普通动作都用它。`quietButtonBase` 留下面给调用方，图标继承同一 ink。
- `squareIconButton(c, label, glyph)`：面只有一个图标的安静按钮，按「图标 + 四周同一内边距」取正方面积，
  替换掉文字按钮更宽的横向 padding；零 padding、`Shrink(0)`、`Center()`，字号缩放时仍保持方正。
  用户消息复制和回合分叉用它；图标 `Shrink(0)`，需要时 `AccessHidden(true)` 让 label 承担朗读。
- `primaryButton(c, label)`：`Send`、`Save`、`Commit` 的强调色三态填充，分别保障文字对比；
  窗口非激活时按 MyGo 的 inactive accent 判定退回有轮廓的中性按钮，不再变成裸 Surface。
- `choiceButton(c, label, selected)`：分段选择按钮，未选中为 quiet，选中为修正后的强调色三态；
  非激活窗口也保留选中强调色，`Role` / `AccessSelected` 由调用方设置，不与主操作的 inactive 行为混用。
- `dangerButton(c, label)`：中性填充 + 保留色相并修正对比度的 Danger 文字与轮廓，供 `Delete`、`Stop`、拒绝授权使用；
  不要再用 `quietButton(...).TextColor(t.Danger)` 绕过保障。
- `controlTextColor(preferred, fill)`：按真实不透明填充修正小字号文字到至少 4.5:1；已合格的颜色保持不变。
- `chipBase(c)`：composer 的模型/模式/用量/分支胶囊，同一套轮廓和状态，padding 收紧为 `2, 7`（含边框后保留旧尺寸）。
- `App.composerControl(e)`：把按钮/胶囊放进 composer 动作行，高度随 `fonts.composer` 缩放（默认 22 DIP），并去掉控件自身的纵向 padding。
- composer 动作行（`composerActions`）：左侧控件组贴左向右排，右侧控件组贴右向左排；按各控件实测宽度把右侧能放下的尾部控件留在第一行，其余右侧控件在下一行右对齐 `Wrap`。宽度由 `composerTextWidth` 按同一字号/字重测量，`composerLeftWidths` / `composerRightActionItems` 必须与实际构建的控件保持同步。
- `menuTrigger(c, label, background, size)`：行尾「⋯」菜单按钮；label 供无障碍与 `Tester` 使用，
  三态都可辨，dots 继承 ink，size 跟随分区字号。背景与填充基色不同时用 `tintedMenuTrigger(c, label, tint, host, size)`：
  例如侧栏菜单与会话按钮是兄弟，保留选中 tint，但轮廓/焦点按实际外侧 Surface 计算。
- `settingsHeading` 的 14 DIP `?` 帮助按钮同样用三态轮廓；小圆形边缘只有部分覆盖像素，局部增加 0.3 对比目标余量，
  不改变尺寸或 tooltip，不把这个特例扩大到普通按钮。

约定：

- 只抽颜色、尺寸、圆角这类会被复制粘贴的样式，不抽业务状态和布局。函数返回 `mui.Element`，调用方
  继续链式覆盖，后写的生效（等价于外部覆盖 class）。
- 这些样式函数不持有业务状态，不用 `mui.Local`；有跨帧状态的组件放 `components.go`。SVG 解析缓存只保存图形。
- 不要后写 `.Border(1, t.Border)`、原始 `.TextColor(t.Danger/AccentText)` 或固定 `.Background(...)` 覆盖对比度保障；
  特殊宿主用装饰器，显式子文字/Draw 颜色要按实际 fill 修正。焦点环和禁用淡化交给 MyGo，避免重复绘环或二次 dim。
- `caption` 强制 `SingleLine`，可能很长、需要换行的文本用 `mutedText`。
- 可交互组件保留 label，`Tester` 断言（`tt.Click("Allow once")` 一类）不依赖具体样式。
- 项目里不再直接调用 `mui.Button` / `mui.PrimaryButton`；新增按钮一律走上面几个变体，需要更宽的点击区或
  字号时在返回值上叠加 `.Padding` / `.FontSize`。ButtonBase 的列表行（会话、存档、workspace 标题、git 文件行）
  不是按钮外观，保留各自的选中/hover 背景。加号、减号按钮用 `signButton`，不要再写字形 `＋` / `−`。
- 会话用量的明细（输入 / 缓存写入 / 缓存读取 / 输出 / 上下文 / 额度）放在上下文 chip 的 hover panel 里（`usageDetail`），不用 `Tooltip()`：多行数据靠左对齐成一列才好读，单行 tooltip 会在窗口边缘折成一段难认的文字。
- 列表行的 hover 底色要和它所在的容器区分开：容器是 `t.Surface`（例如输入框下方的 Agents 托盘）时用
  `t.SurfaceHover`，用 `t.Surface` 画等于没有 hover。行内已有文字说清楚动作时不再加 `Tooltip()`（悬浮气泡会盖住相邻行），
  但 `Label()` 仍保留给无障碍和 `Tester`。例外是「行里放不下的补充数据」：Agents 行的 token 尾巴就带一个
  输入/缓存读取/输出明细的 tooltip（见 `docs/design/pi-subagent.md`）。
- 只有图标的按钮（右侧 `rightRailButton`）同样从 `buttonBase` 起手，用 `Label()` 保留完整句子（同时作 tooltip），
  例如 `Hide Git panel`；激活态用 `t.Accent.Alpha(0.14)` 底 + Accent 图标，不用文字。
- 对话流顶部的侧栏切换按钮用 `quietButtonBase` 的三态轮廓，固定 26 × 26 DIP、零 padding、`Shrink(0)` 和
  `Center()`；收起时为 `chevron-left`、展开入口为 `menu`，SVG 固定 16 × 16 DIP 并继承按钮 ink。
  不用 `‹` / `≡` 文字字符，避免字宽、基线导致按钮不方正或图形偏心。完整动作名同时作 Label 与 Tooltip，
  英文为 `Hide sidebar` / `Show sidebar`，中文为「收起侧栏」/「展开侧栏」；换图标和 hover/pressed 均不改变几何。
- 标题后的「在终端中继续」按钮用同一 `squareIconButton`（`terminalIcon`，13 DIP glyph、21 × 21 DIP），各自 Label/Tooltip 都走词典；只在有可 resume 的内置 agent 会话时出现，见 [terminal-resume.md](terminal-resume.md)。

## components.go

- `shade(a)`：`mui.RGBA(0, 0, 0, a)`，遮罩和阴影用；不引入动画工具包。
- `arrive(e, from)`：一次 `Keyframes`（200 ms，`EaseOut`）把 `from` 的位移/缩放/透明度收到 0，复刻入场动画。
  只做一次入场，不做退出。
- `centered(c, content)`：`Column.Fill().Center()` 包住内容并 `arrive` 缩放淡入。
- `busyLine(c, text)`：`Spinner` + 12px muted 文本，`RoleStatus` + `Label(text)`；连接、探测、加载统一用它。
- `emptyState(c, icon, title, text)`：居中列 + 圆形 tint 背景 + 图标 + `Bold` 标题 + muted 正文，`MaxWidth`
  取 `t.Space(100)`；整块是一个 `RoleStatus`，`Label(title)`。没有 action 参数，当前也不需要。
- `dangerAlert(c, title, body)`：danger 色 8% 背景 + 1 DIP 30% 边框 + `circle-x` 图标 + 正文按 20% 混入 danger；
  上方滑入。只实现 danger 一种色调。
- `codeBlock(c, lang, code, title)`：权限弹窗的工具入参。
  - 容器：`Column` + `Clip` + `Radius(t.Radius)` + `Surface` 背景 + 1 DIP 边框，`RoleGroup` + `Label(title)`。
  - 标题栏：`code` 图标 + 等宽加粗标题（`Input`）+ `copyButton`；标题文字在 description 之后，测试依赖顺序。
  - 代码体：`editor.LanguageNamed(lang)` 取 tokenizer，`editor.DefaultTheme(c.Theme())` 取颜色，逐行
    `Tokenize` 后转成 `mui.Span` 用 `RichText` 画；等宽 `t.Rem(0.8)`、行高 1.6、带行号、长行 `Wrap`。
  - 复制：按标题栏实际 `SurfaceHover` 宿主使用统一三态轮廓；`c.WriteClipboard(code)`，`mui.Local` 记 2 秒「已复制」，
    期间图标换成 `check`，Label 仍为翻译后的 `Copy`；不播声音。
- `viewerCard`（`viewer.go`）是 Git / Files 共用的浮动查看卡片：统一标题栏、Diff/View/Edit 模式按钮、
  Save/Close、加载/错误/空状态，以及左缘拖动改宽度。内容和保存由调用方提供，卡片只持有编辑 buffer、diff state
  和 Markdown 视图；详见 [viewer.md](viewer.md)。
- 所有组件从 `c.Theme()` 取色，不硬编码颜色，也不判断深浅色。唯一例外是阴影的黑色 alpha；主题目录和外观切换见 [themes.md](themes.md)。

## 用量图与独立设置

用量是领域组件，分别放在 `usagepanel.go` / `usagechart.go` / `usagesettings.go` / `usagerates.go`，
不把账本、分组或价格草稿塞进通用 `components.go`；样式仍复用 `mutedText`、`settingsHeading`、quiet/primary/danger 按钮。
数据来源与 v2 设置见 [usage.md](usage.md)。

- `usageDialog` 每帧只构建一张 `mui.Modal`：设置打开时先画 `usageSettingsDialog` 后 return，否则画图表总览。
  两张使用不同 key（`usage-overview` / `usage-settings`）和 open 指针；设置 Back 只关设置回图，Close 同时关两者，
  Esc 只改变当前设置 modal 的 open 指针、下一帧返回图，不把总览一起关闭。
- 总览最大 880 × 650 DIP，设置最大 880 × 530 DIP，都随窗口收缩。总览只有本月/本年切换、汇总、图、hover 表格和只读行详情；
  Merge 与组价编辑都放在独立设置。period 按钮用 `RoleRadio` / `AccessSelected`，设置仅 groups/assignments 两标签，用 `RoleTab`；独立 Prices 标签已移除。
- 日历图使用 MyGo `ui/chart` 的 Band/Linear 坐标轴、`StackStandard`、`Plot`、`Rect` 和 `Select`，不是第三方图表库。
  本月实际 28/29/30/31 天、本年 12 月；每个日/月左柱 Token、右柱估算花费，左右独立 Linear 刻度。所有模型/组进入统一
  系列顺序及 token / 各货币花费堆叠缓存，不能为下方 top-10 表裁掉图表数据。右柱只显示一个货币，多个货币用 SelectBase
  切换，不换算/混加，也不改变汇总和模型/Agent 表的币种；下拉覆盖图时及关闭后静止的鼠标不触发底层日期选择。
- `usageModelInk` 按系列 key 的 FNV 哈希，从主题 Accent/Success/Warning/Danger 及混色组成的 12 色调色板取色；
  同 key 在排序/月年切换后保持颜色，主题改变时按新主题取色。有限调色板可以复用颜色，系列身份以 key 为准，不承诺颜色唯一。
- 每个日/月双柱都是完整高度的命中区域，空桶也可 hover，但只绘制真实 token/正花费；两纵轴各按峰值取 nice ticks，
  花费保留小数刻度，空/小数据不画假柱。窄窗口可减少日轴文字，不能减少日槽位和命中目标。图/柱列保留 Usage chart、
  Usage day/month 和 token + 各币种花费的无障碍汇总，左右柱各有独立的 token / 当前币种花费 label/value。
- `UsageHover` 初始今天/当前月，保留最后 hover key，方便鼠标移到下方点行；`UsageRow` 只展开当前桶前 10 行之一。
  行用 `ButtonBase.Expanded`，下面列计数和全部原始完整模型值，不使用价格表单；换桶/period 收起旧详情。只有列表截前 10，桶/整期总量不截。
- groups 标签是左侧分组列表 + 分隔线 + 右侧滚动表单；空组可先保存，组名、四费率和货币一起编辑。
  assignments 是可搜索的全历史完整模型列表，不受图表 period/分组过滤；每行用 `mui.SelectBase` 下拉选择组或 Ungrouped，
  显式分配/取消立即保存。Merge 开关只影响未分组模型；旧 Groups.Models 规则保留而不再提供通配文本编辑器。
- `UsageGroupRates` 是唯一费率草稿，`usagerates.go` 提供 `usageRatesForm` 样式和有限非负校验；切换 groups/assignments 保留草稿，打开设置时重载。
  组全零费率表示移除可选价格而保留组；命名空间冲突/校验错误在组表单下方显示。独立价格列表、表单和 `UsagePrice*` 状态已删除，已有模型价格仍保留并参与估算。
- 新标题、提示、空态、表单与无障碍名称都走 `T` / `Tf`；格式动词顺序必须保留，日期格式用双语 `TS`，不把原始模型值翻译成文案。

## 提问面板（ask_user_question / ask_question）

两类提问都用 composer 上方、与输入卡片同宽的独立卡片，不套 `DialogBase`，也不展示传输
JSON：Command Code 的 `ask_user_question`（`question.go`）和 Antigravity 的
`ask_question`（`elicitation/create`，`elicitquestion.go`），由 `questionPanel` 按
`permissionPrompt.Elicitation` 分派；两者共用权限请求的队列、后台会话提醒、Dock 角标和
自动确认排除逻辑。

### Command Code 形状

Command Code 的 `ask_user_question` 没有独立的 ACP 方法，适配器把它桥接成 `session/request_permission`，通用权限弹窗会把传输结构原样展示（`other · pending`、`Input` JSON、长选项挤在按钮行）。`question.go` 为它提供 composer 上方的独立面板。

传输形状（Command Code `requestQuestion`）：

- `toolCall.kind = "other"`，`status = "pending"`；title 有 header 时为 `header: question`，否则就是 question；
- `toolCall.rawInput = {"question": "...", "options": ["label 1", ...]}`，只有标签，不含 description；
- `options[]` 每项为 `{optionId: "option_<i>", name: "label: description"（无 description 时就是 label）, kind: "allow_once"}`；
- 多题时适配器逐题串行发请求；`selected` + `optionId` 映射回第 i 个标签，`cancelled` 映射为工具拒绝回答。

`parseAskQuestion` 只在以下条件全部成立时接管请求，否则退回通用权限弹窗：`kind == "other"`；`rawInput` 能解析出非空 `question` 和非空 `options`；每个 permission option 的 id 都是 `option_<i>` 且 `i < len(options)`。标题的 `header: ` 前缀和选项 `name` 的 `label: description` 后缀会被拆开展示，`rawInput` 里的标签是权威标签。

面板在 `composer()` 内、`planPanel` 之前；问题、选项标签和 description 都用默认换行的 `Text`，选项为纵向全宽 `ButtonBase` 行，页脚是提示 + `Skip`。点击选项走 `finishPermission(..., SelectedPermission(optionID))`，`Skip` 回 `cancelled`，队列与后台会话标记沿用权限请求的现有逻辑。**Command Code 的自定义答案不支持**：ACP 结果只有 `selected(optionId)` / `cancelled`，适配器也只认预置的 `option_<i>`，CLI 的 “Type something” 不经过 ACP；自由输入由下面的 Antigravity elicitation 面板提供。

`scripts/fake-agent.mjs` 的 `/question` 复刻该形状；`internal/ui/question_test.go` 覆盖解析、点击选项、`Skip`、面板位于输入框上方以及长 description 自动换行且不超出 composer 宽度。

### Antigravity `ask_question`（elicitation/create）

Antigravity 通过 ACP 稳定的 `elicitation/create` 发送 `mode: "form"` 的
`requestedSchema`：`q1`/`q2` 等属性是题目（`type: "string"` + `oneOf` 为单选，
`type: "array"` + `items.anyOf` 为多选），`qN_other` 是自由输入字段；客户端回
`accept` + `content`（单选回 `const`，多选回 `const[]`，自由输入回 `qN_other`）或
`cancel`/`decline`（agy 记为 `User Skipped`）。完整协议形状、真实 agy 实测与手动检查见
[agy.md](agy.md#ask_question-与提问表单elicitationcreate)。

`elicitquestion.go` 的解析与交互约定：

- 题目按 `q<n>` 数字顺序排序，组标题缺失时退回描述或字段名；选项标签取 `title`，
  缺失时退回 `const`；同时支持 `enum`。
- 单选行的语义是 `RoleRadio` / `AccessSelected`，多选用 `RoleCheckBox` / `Checked`；
  选中行用强调色按钮，未选中行沿用安静按钮。题目超过一题时加 `1. …` 前缀并显示
  `%d questions` 徽标。
- 每题提供 Other `mui.TextInput`（标签 `Other: <问题>`，占位 `Type your own answer…`），
  上方显示 `Other` 小标签；单选输入非空会清空已选选项，单选点击选项会清空 Other；
  多选两者并存并在提交时由 agy 合并。
- 页脚提示 + `Skip`（`finishElicitation` 回 `CancelledElicitation`）+ `Send answer`
  （所有题都有选择或非空 Other 时才启用；文本输入框按 Enter 也可提交）。
- 无法解析的 form 显示 `message` + `Skip` 的兜底面板，避免请求悬挂；`mode != "form"`
  不会当作选择题。
- 文本输入框聚焦时 `App.questionInputFocused` 阻止 composer 的
  `stack.PressedInside()` 把焦点抢回主输入框；切走会话时草稿保存在 `permissionPrompt`
  上，回来仍可见。
- 通知标题为 `Agent question`（`Agent 提问`），正文第一道题；Webhook 仍按权限事件发送，
  受 `Permission requests` 开关控制。自动确认不处理 elicitation。
- 回答/跳过同时写进对应 `ask_question` 工具消息与 `sessions.json` 的 `askQuestions`；工具卡片
  （`toolcards.go`）显示问题和回复摘要/逐题 `Answer`，`session/load` 回放时按 `toolCallId`
  恢复，详见 [toolcards.md](toolcards.md#ask_questionantigravity) 与 [agy.md](agy.md#ask_question-与提问表单elicitationcreate)。
- `scripts/fake-agent.mjs` 的 `/agy-question`、`/agy-question-multi` 复刻单题与
  单选+多选；`internal/ui/elicitquestion_test.go` 覆盖解析、选项、Other 输入与焦点、
  多题/多选、`Skip`、自动确认、通知与换行布局；`internal/session` 的
  `TestFakeAgentElicitation` 覆盖回调往返。

## 使用位置

- 空状态与连接/探测中：`app.go`，`busyLine` + `emptyState`。
- 共享查看卡片：`gitpanel.go` 的 Git diff / 文件、`filepanel.go` 的文件行，
  加载中 `busyLine`、错误 `dangerAlert`、Diff 两边相同与空 Markdown `emptyState`。
- 权限弹窗：`permission.go`，`codeBlock` + `arrive`/`shade` 的遮罩与面板。
- 提问面板：`question.go`（Command Code）与 `elicitquestion.go`（Antigravity elicitation），composer 上方的全宽卡片；问题与选项都用默认换行的 `Text`，选项为纵向 `ButtonBase` 行或带 Other `TextInput` 的表单，不套 `DialogBase`。
- 用量图/设置：四个 `usage*.go` 领域组件；总览和设置互斥 modal，图用 `ui/chart`，只读行详情与分组（含价格）表单/模型分配列表分离。

## 不替换

- 消息渲染：角色、thinking、tool call、附件、plan/usage 都是 `App.message` 自己的渲染器。
- 侧栏与 composer：多会话、存档、拖拽高度、分支芯片、模型弹层。
- `mui.DialogBase`、`editor.DiffView` / `editor.View` 和 `internal/ui/gitgraph.go` 的自绘提交列表：
  它们已经贴合数据流；查看卡片只把它们组合起来，不另写文本/diff 渲染器。
  Git 历史是自绘列表（行高 22 DIP、整行可点、点击展开文件、lane 用 `DrawOver` 画），不是通用提交图组件：
  后者行高固定、行不可点，没法缩间距或插入文件列表。

## 交互约定

- 查看卡片按模式选择 `editor.DiffView`、`editor.View` 或 `markdown.View`：Diff 收两份完整文本
  （`editor.NewBuffer`），不是 patch；由调用方负责取文本，卡片只画。切换文件时重建 `editor.DiffState`，
  同一份文本不重建。`DiffState` 支持 `Wrap`、`Font`、`LineHeight`；卡片宽时 `DiffSplit`，窄时
  `DiffUnified`，`Wrap` 始终开启；View/Edit 共享同一个 `editor.State`，保留滚动和未保存文字。
- 不做组件音效：`mygo/audio` 只为几处点击声引入并不值得，交互反馈靠 hover/pressed 和图标变化。
- 可交互组件通过 `.Label()` 暴露标签，`tt.Click("Allow once")` 这类按标签点击仍然有效。
- 分栏拖动热区（左栏右缘、右栏左缘）和查看卡片左缘一样是 `RoleNone` 的 `Absolute` Box：6 DIP 宽、
  `CursorResizeEW`、hover 用 `t.Accent.Alpha(0.12)`，不加 label、不进无障碍树（见 [layout.md](layout.md)）。
- 事件返回值与 ACP 语义解耦：先拿到点击/变更，再调用 `finishPermission` 等现有函数。
- 文件面板的行右键用 MyGo `ContextMenu`（原生菜单），不另画 popover；行的 `.Drag(fileDragValue)` 和
  文件夹/文件行/树根的 `ui.Drop` 负责移动，拖动与右键互不触发普通点击。`ContextMenu` 的 item label
  直接作为测试与无障碍名称（`Reveal in folder`、`Rename`、`Delete`）。
- `ui.DialogBase` 在点遮罩或 Esc 时会把 `*open` 置 false 并标记 `Dismissed()`；权限弹窗传入只存在于当前帧的
  `open`，所以这些关闭动作被吞掉。只有 `finishPermission`（选项或 `Cancel`）会结束请求，
  不要复用 `a.PermissionOpen` 指针。
- `showNextPermission` 只取出属于当前会话的请求；其他会话的请求留在 `permissionQueue`，切走时把可见请求放回
  队首并隐藏弹窗，切回时再显示。后台请求不能抢焦点或自动切换会话。
- 组件对必填参数有约定（标题、code 非空；`codeBlock` 的 title 固定传 `Input`）。列表数据要先补齐，不要塞空值。

## 验证

```sh
go test ./internal/i18n             # AST 扫 UI 的 T/Tf 字面量与格式动词，不编译 UI
go build ./... && go vet ./... && go tool mygo vet . && go test ./...
go test ./internal/ui -count=5
```

再跑一次真实界面：空状态四种、权限弹窗（遮罩/Esc 不关闭、`Input` 在 description 之后、复制）、
共享查看卡片的 Diff/View/Edit 与加载、错误、空状态，以及拖动左缘改宽度，每个外观和配色各看一遍
（组件按 `c.Theme()` 取色，主题目录见 [themes.md](themes.md)）。
用量改版另验完整月/年空槽位、超过 10 行不裁图/总量、最后 hover 保留且详情无价格输入、全历史模型搜索/下拉分配、
空组与组费率校验、两标签切换时草稿保留、英文/中文均无独立价格分页，以及设置替换总览、Back/Close/Esc 的关闭边界；i18n AST 通过不代表这些 UI 交互已经通过。
