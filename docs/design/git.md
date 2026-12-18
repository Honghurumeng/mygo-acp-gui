# 右侧 Git 面板

本文记录右侧 Git 面板的布局、探测、操作和边界。实现见 `internal/git` 与 `internal/ui/gitpanel.go`。

## 布局

- 窗口右侧可折叠面板，宽度可拖动（左缘热区，默认 300 DIP、双击恢复，见 [layout.md](layout.md)），窗口最右缘还有一条 38 DIP 的窄图标栏（`rightRailWidth`），跟随当前会话的 workspace；没有会话时跟随草稿 workspace。
- 图标栏常驻，背景由 `sunkenSurface` 从主题 Surface 派生（比面板深一阶，见 [themes.md](themes.md)），竖排 Git / Files 两个无文字的图标按钮（`git-branch`、`folder-tree`），是右侧列的开关：点未显示的 tab 打开/切换，点当前 tab 关闭。当前 tab 的按钮为 Accent 底 + Accent 图标，另一个为次要色；按钮 label / tooltip 为 `Show Git panel` / `Hide Git panel`（Files 同名规则）。面板内只显示当前面板名称。
- 初始打开。面板不被持久化，重启后恢复默认打开。
- 有仓库时从上到下：带边框的 commit message 输入框、Commit 按钮、错误/成功提示、暂存/更改列表、Git 图表和功能按钮；输入框和按钮之间不再放常驻状态条。
  commit message 输入框的正文与 Staged/Changes 行同为 10 DIP 基准，只受 Git 面板字号设置缩放。
  输入框随内容长到最多 4 行，提示行在出错或有 Notice 时出现；两者都在分割线的上半区之内，见下条。
- 标题行右侧显示未提交统计：`N files` 加绿色 `+新增`、红色 `−删除`，零变化不显示（刷新期间保留上一次结果，切到非仓库或不可用时清空）。
  数字由 `git diff --numstat -z HEAD` 得到（首个提交前用空树 hash），未跟踪文件按整文件新增行数计入；
  二进制或超过 512 KB 的未跟踪文件只计文件数。统计是装饰性的，失败只清空数字，不阻塞面板。
- 标题行在 `behind > 0` 时显示 warning 色的 `↓N` 芯片，提示还有已 fetch 未 pull 的提交
  （tooltip 为 `N commits fetched; pull to merge`）；pull 或快进后 behind 归零，芯片消失。
  分支行只再追加 `↑N`（尚未推送的提交数）；这一行同时是分支选择器的入口，用紧凑常驻细轮廓和三态填充
  与普通说明文字区分，不新增按钮行；按钮上下各留 3 DIP 内边距（比原来总高增加 6 DIP），宽度和字号不变。
  标题区最小高度为 54 DIP，大字号下随内容增高，避免挤压按钮；派生色规则见 [button-contrast.md](button-contrast.md)。
- 变更行可点：点文件名在 Git 面板左侧弹出 diff 卡片（见下节），右侧 `＋`/`－` 仍只做暂存/取消暂存。
- 变更区域和图表区域用 `ui.SplitVertical` 分隔，可拖动调整高度，二者总高度不变。上半区（`TopHeight`，默认 334 DIP）
  包含 commit 输入框、提示行和暂存/更改列表，而不只是列表：输入框长高、提交后出现 Notice、刷新后 Notice 消失时，
  只让列表让位，分割线和图表都不动（否则提交/刷新会把分割线推上推下）。列表用 `Grow(1)` 吃上半区剩下的高度，
  拖动到最小的 10 DIP 时输入框会被裁掉，把分割线拖回来即可恢复。
- 图表工具栏左侧为 Fetch / Pull / Push / Refresh / Undo，右上角以灰色文字显示当前分支的提交总数：
  英文 `N commits`（单数 `1 commit`），中文 `N 个提交`，字号跟随 Git 面板设置。
  默认单行；窄面板或大字号下只让左侧按钮折行，总数固定在第一行右侧，不挤出面板。
- 状态区在 workspace 切换时立即清空并异步重读，避免显示上一个仓库的内容。

## 探测与提示

- 用 `exec.LookPath("git")` 判断 git 是否可用；不绑定、不安装 Git。
- `git` 不存在：显示 “Git is not installed.”、PATH 提示和 Refresh，不显示仓库操作。
- git 存在但 workspace 不在仓库中：用 `git rev-parse --show-toplevel` 判断；显示 “Not a Git repository” 和 “Initialize Git repository”（`git init`）。
- 从子目录打开时使用仓库根目录执行状态、提交和图表命令，但面板仍属于当前 workspace。
- 其他错误（目录不可读、超时、`git status` 失败）显示错误和 Refresh，不伪造空仓库。

## 状态

- `git status --porcelain=v1 -z --branch --untracked-files=all` 一次读出分支、ahead/behind、暂存、未暂存、未跟踪和重命名/复制信息。
- `LoadStatus`（供 Files 面板）另带 `ls-files -z --others --ignored --exclude-standard --directory` 的忽略路径，
  repo 根相对、目录不带末尾 `/`；`Load`（Git 面板）不读忽略列表，因为面板不展示被忽略文件。
- 解析按 NUL 分隔，文件名不经过 shell；重命名记录保留 `OrigPath` 用于提示。
- 同一文件可以同时出现在 Staged 和 Changes（例如 `RM`）。冲突显示为 `!`，归入 Changes。
- “Staged” 和 “Changes” 都显示状态字母、文件名和目录；目录在文件名同一行后面（灰色小字），
  不再另起一行。整行按实际宽度截断：文件名先占够，目录跟在后面由布局在行尾裁掉并加省略号，
  不用固定字符数（固定字符数会在还有空位的行里提前出现省略号）。
  `＋` 暂存、`－` 取消暂存，标题旁提供 Discard unstaged / Unstage all / Stage all；
  Discard unstaged 用危险色放在 Stage all 左侧，只在有未暂存改动时出现，点击先弹确认框。
- 点文件名打开 diff 卡片后，对应文件行保持主题 `Selection` 选中底色（同路径的 staged / unstaged
  两侧分别判断），指针移开也不消失；关闭卡片、打开另一个文件或切换 workspace 时清除。
  hover 不会覆盖选中底色，pressed 仍保留按下反馈。
- 列表内容右侧留 12 DIP 内边距：滚动条是覆盖在内容上的 overlay，不占布局宽度，留白保证 `＋`/`－`
  和 Stage all / Unstage all 不被滚动条盖住。
- 图表用 `git log --topo-order --all -n <limit+1> --pretty=format:%H%x1f%P%x1f%an%x1f%s%x1f%D%x1f%cI` 读一页（`internal/git.CommitPageSize` = 80；`limit` 是当前要读的条数，多读 1 条用于判断还有没有更旧的提交），解析成 `internal/git.LogCommit`（hash、parents、author、subject、refs、committer time），由 `internal/git` 计算 lane，界面由 `internal/ui/gitgraph.go` 自绘泳道、分支/标签芯片和提交行。
  不用通用提交图组件：它的行高固定、行不可点，没法缩间距或插入文件列表。
- 当前分支提交总数单独用 `git rev-list --count HEAD` 读取，包含 HEAD 可追溯的全部父链和已合并历史，
  每个提交只计一次；不是 `--all` 的所有分支总和，也不是图表已加载的行数。detached HEAD 同样按当前 HEAD 统计，
  unborn 分支显示 0。结果为 `State.BranchCommitCount`，完整刷新、切换分支、提交/撤销及其他操作后一起重读；
  续读图表页不改变总数。读取中隐藏旧值，计数命令失败时用 -1 表示不可用并隐藏数字，不阻塞图表；
  `LoadStatus` 不执行计数，保持 Files 面板的轻量读取。
- 历史分页：首次只读一页，滚到列表底部（距底 2 行以内）自动异步续读下一页，列表在当前位置追加；滚不动时用列表末尾的 `Load more` 按钮，读取中显示 spinner 和 `Loading more commits…`，失败在页脚显示 git 错误和 `Retry`。
  续读只替换 `Commits`/`CommitsMore`，不动状态、暂存列表、分割线和滚动位置；`CommitsGen` 守卫旧页，全量刷新（Refresh、焦点、提交、动作完成）会让在途的页结果失效。
  Refresh / 焦点 / 提交后的完整读取按“已加载条数”取历史（至少一页），不会把已滚到 300 条的图缩回 80 条；切换 workspace 才回到一页。
  读到不足一页时 `State.HistoryMore` 为 false，页脚不再出现；一次完整读取用 `-n limit+1` 判断是否还有更旧的提交。
- 行高 22 DIP，整行可点（含左侧 lane 区域）；hover/展开时背景覆盖整行，lane 线用 `DrawOver` 画在行上层，不会遮住文字。
- 提交行不再显示 7 位 hash，只保留 ref 芯片和 subject；完整 hash 放在 hover 详情卡里。
- 指针在提交行停留 350 ms 后弹出详情卡（`ui.PopoverBase`）：显示完整 subject、Author、Date（本地时间）、全部 refs、
  修改文件数与代码增删行数（同一行显示），以及完整 hash 和 `Copy` 按钮；点 `Copy` 把完整 hash 写入剪贴板并弹 toast。
  标签列按当前 Git 字号量出最宽标签（`Changes`）再加 4 DIP，标签单行不换行，字号上调不会把 `Changes` 拆成两行。
  卡片放在行的左侧（`AnchorStart`/`AnchorEnd`，离面板 8 DIP），不遮住 Git 图表，放不下时按 `AttachTo` 规则移位；
  离开行和卡片 160 ms 后关闭，便于指针移入卡片。点行本身、按 Esc 或点卡片外会立即关闭，
  并在指针离开该行前不再弹出；不再悬停的提交会随刷新自动清理。
- 修改统计用 `git show --no-color --numstat -z --format= --find-renames --first-parent <hash>` 读取，与展开文件列表一样
  只比较第一父提交；二进制文件计文件数但不计行数。读取在 goroutine 中异步进行，带 generation + workspace + hash 守卫；
  卡片打开时显示 `Reading…`，失败显示 git 错误，不阻塞图表。
- 点击提交行展开该提交相对第一父提交的文件列表，再点收起；同屏只展开一个。文件行显示状态字母 + 文件名 + 目录（同一行），
  截断规则与 Staged/Changes 行相同：共用 `gitPathLabel` 把文件名和灰色目录画成一个 `RichText`，
  文件名先占够、目录在行尾按实际宽度裁，不会在还有空位时提前出现省略号；
  `A` 绿、`D` 红、`M`/`T` 黄、`R`/`C` 用强调色。展开高度计入 lane 的 y 坐标，泳道在文件列表左侧继续。
- 文件行可点，打开与 Staged/Changes 相同的 diff 卡片并保持该行的 `Selection` 选中底色，标题为
  `Commit <7 位 hash> · <path>`；侧文本用
  `git show <hash>^:<oldPath>` 与 `git show <hash>:<path>` 读取（新增 old 为空、删除 new 为空，重命名用 `OrigPath`
  作旧侧），二进制/超大文件与普通预览一样报错。读取沿用 `PreviewGen` + workspace + hash + path 守卫。
- 展开数据用 `git show --no-color --name-status -z --format= --find-renames --first-parent <hash>`：NUL 分隔，
  重命名/复制记录依次是状态、旧路径、新路径，merge 只取第一父提交的差异。读取在 goroutine 中进行，
  generation + workspace + hash 三重守卫防止旧结果落到新行；刷新后发现该提交已不在已加载的历史里时自动收起。
- 必须用 `--topo-order`：绘图要求父提交排在所有子提交之后，普通逆时间顺序不保证这一点。
- lane 最多 8 条（`GraphLanes`）。算法维护“仍等待的父提交”列表：子树在父子的 lane 上继续，合并的第二个及以后的父提交占用空闲 lane；超过 8 条并发时共用最后一条，不报错、不 panic。
- 区分“fetch 了但没 pull”和“已经 pull”：除 `git log` 外再执行一次
  `git rev-list --max-count=<已加载条数> HEAD..@{upstream}`（无 upstream、detached HEAD 或执行失败时静默跳过），
  命中的提交记 `LogCommit.Incoming`。`Incoming` 提交的泳道线画成虚线（`Path.Dash(0, 3, 3)`）并降低透明度，
  圆点画成空心环；其余提交保持实线和实心圆点。`HEAD` 所在提交由 `%D` 里的 `HEAD` / `HEAD ->` 标记得到，
  只有它的 ref 芯片使用泳道色 16% 透明底的强调芯片；远端跟踪分支、其他本地分支和 tag 都用灰色文字的描边芯片。
  因此 fetch 后顶部是描边的 `origin/main`、当前分支芯片在下面的提交上；pull 后 HEAD 移到顶部，
  芯片变成泳道色，线条和圆点恢复实线。
- 区分“已 push”和“未 push”：再执行一次 `git rev-list --max-count=<已加载条数> @{upstream}..HEAD`，命中的提交记
  `LogCommit.Unpushed`，圆点改用紫色（`gitgraph.go` 的 `gitUnpushedInk`：Oklch hue 300，浅色深一些、
  深色亮一些），从该提交到父提交的线也用同一紫色（沿用线本身的 0.7 透明度），所以连续未推送的一段
  整体呈紫色，在蓝色 lane 上一眼可见。已 push 提交的线和圆点仍用 lane 自己的颜色。没有 upstream 时
  回退到 `git rev-list HEAD --not --remotes`，新建但未 push 的分支也会标记；仓库没有任何 remote-tracking ref 时
  不标记，避免纯本地仓库整列变紫。读取失败静默跳过，不影响历史。
- refs 来自 `%D`：去掉 `HEAD ->` / `origin/HEAD ->` 的目标前缀和 `tag:` 前缀，去重。面板默认 300 DIP，提交行只保留第一个 ref（HEAD 提交即当前分支）并截到 12 个字符；作者不在行内显示，把宽度留给 subject，详情卡里列出全部 refs。
- 提交 subject 为空时显示 `(no subject)`（提交行必须有文字）；无法识别的日志行（例如混入的 warning）直接跳过。
- merge 提交只按第一父提交展开和预览，不展示相对每个父的 combined diff；也不画 rebase/merge/revert 进行中的状态。
- 没有提交时显示 “No commits yet.”；`Undo` 对首个提交也有效（`update-ref -d HEAD`），其余提交用 `reset --soft HEAD~1`。
  撤销成功后把被撤销提交的完整信息（`git log -1 --format=%B`，多行保留）写回 commit message 输入框，
  方便直接改一改再提交；读取信息失败只少了回填，不影响撤销本身。

## 分支

- 标题第二行的 `repo · ⑂ 分支` 本身是分支选择器：点击后在行下弹出本地分支列表，
  当前分支排第一并带勾，其余按名字排序，行内显示已配置的 upstream。列表打开时重新读取
  `git for-each-ref --sort=refname` 的 `refs/heads`，异步读取并带 generation + workspace 校验；
  读取失败显示 git 错误和 Retry，超过 240 DIP 的列表内部滚动。只列本地分支：切换远端跟踪分支
  要创建本地分支，留给后续版本。
- 点非当前分支执行 `git switch <name>`。切换前用 `git check-ref-format --branch` 校验名字，
  并拒绝以 `-` 开头的名字。切换失败（脏工作区冲突、分支不存在、仓库被删除）时 popover 保持
  打开：先用 danger 色写出 `Could not switch to <name>.`，下面用等宽字体完整列出 git 的输出
  （保留换行，tab 换成两个空格缩进，不截断、不加省略号），分支列表仍然可见，当前分支不变。
  成功后关闭列表，刷新 Git 面板、Files 面板和同一 workspace 所有草稿的分支芯片。Git 面板自身
  加载或操作进行中时列表仍可打开，但分支行不可点。popover 宽度固定，过长的行由文字自身换行，
  busy 状态（`Switching to <name>…`）同样换行显示。
- 如果失败原因是本地修改会被覆盖，popover 在错误下写出
  `Local changes or untracked files would be overwritten, so nothing was switched.`，并直接列出
  `Stash & switch` 的完整逻辑（不依赖只有 hover 才出现的 tooltip）：
  1. `git stash push --include-untracked -m "acp-gui: switch to <name>"`：暂存区、未暂存和未跟踪
     文件进入 stash，stash 消息记录目标分支；被忽略的文件不进入。
  2. `git switch <name>`。
  3. `git stash pop --index`：改动连同暂存区一起回到新分支，干净恢复后 stash 条目被 pop 掉。
  恢复冲突时切换仍然完成：冲突标记留在工作区，`stash@{0}` 保留，popover 以 warning 完整显示
  处置方式（解决冲突后用 `git stash drop stash@{0}` 删除），不截断、不自动丢弃。如果第 2 步
  失败，stash 会在旧分支上 pop 回去，错误原文显示在 popover；carry 本身失败后不再出现
  `Stash & switch`，避免在同一错误上循环。工作区干净时跳过 stash，直接切换。这是显式按钮，
  普通切换绝不自动 stash 或丢弃改动。
- 在提交行右键 → `Create branch here…`：对话框显示目标提交的短 hash 和 subject，输入名字后执行
  `git branch <name> <hash>`。只创建分支，不切换、不动工作区；因此可以和进行中的会话并存。
  成功后面板提示 `Branch <name> created.` 并重读图表，新 ref 出现在该提交行；失败时对话框保持打开，
  在输入框下显示 git 错误，可改名重试。分支名同样走 `check-ref-format`。
- composer 的分支芯片在草稿（`session/new` 之前）可点，打开的也是同一选择器，用来在会话开始前
  选定分支；已有 session 时芯片只显示当前分支并提示新开聊天再切换，不再响应点击。切换成功后
  保留该 chat 的缓存，只把新分支名写回（避免清空后选择器重置、丢掉暂存提示），并让同一 workspace 的其他草稿和 Git / Files 面板按各自 generation 刷新。
- 新建分支不自动设置 upstream；第一次 Push 会设置（见下节），之后 Pull 才可用。

## 操作

- Commit：`git commit -m <message>`，只提交已暂存内容；message 为空或没有暂存文件时禁用。
- Fetch：`git fetch --prune`。
- Pull：有 upstream 时 `git pull --no-edit`，并设置 `GIT_MERGE_AUTOEDIT=no` 防止等待编辑器；本地分支
  没有 upstream 时，若远端存在同名跟踪分支（优先 `origin/<branch>`，否则唯一匹配），先用
  `git branch --set-upstream-to=<remote>/<branch> <branch>` 补上再 pull；没有同名远端分支时显示 git/明确错误。
- Push：有 upstream 时执行 `git push`；新分支没有 upstream 时自动选 `origin`（没有 origin 时选唯一
  remote），执行 `git push --set-upstream <remote> <branch>`，因此从提交右键新建的分支第一次也能推送，
  之后 Pull 也有 upstream 可用。多个 remote 且没有 origin 时不猜，显示需要显式 upstream 的错误；
  仍不使用 force push。
- Refresh：重新执行状态和图表读取。
- 一轮对话结束时（`session/prompt` 返回或报错）自动重读一次，agent 刚写入的文件立即出现在列表里。
  Files 面板也遵循同一时机；Git 和 Files 各自维护 generation，互不阻塞（见 [files.md](files.md)）。
  只刷新当前会话所在的 workspace；面板隐藏时只把状态标记为待刷新（下次打开再读），正在读取或操作进行中时跳过，
  与窗口获得焦点时的规则一致。
- 窗口获得焦点时自动重读状态和图表；面板关闭、正在读取或操作进行中时跳过，避免打断进行中的 Git 命令。
- Undo：`reset --soft`，提交内容保留在暂存区，不丢文件改动。
- Discard unstaged：`git checkout-index -a -f` 用 index 覆盖工作区 → `git clean -fd` 删除未跟踪文件和目录。
  只丢未暂存的改动：index 和已暂存的内容原样保留（首提交前也能用），丢掉已暂存的内容需要先 Unstage all；
  忽略文件保留（不用 `clean -x`）。不用 `checkout -- .`：index 为空时它会因 pathspec 不匹配而报错。
  必须先在确认框里点 `Discard`，
  Cancel、Esc 或点遮罩外都不执行；确认框显示 staged/unstaged 数量，面板关闭或切换 workspace 时自动关闭。
  确认按钮只在真正的 git 操作（`Git.Busy`）进行中禁用；后台状态刷新（窗口获得焦点、一轮对话结束）
  不会吞掉确认点击：确认时让进行中的读取作废，直接开始 discard，避免“要点两次确认”。
- 所有命令通过 `exec.Command` 直接传参数，不经过 shell；不使用 force push、reset --hard。

## 异步与安全

- 所有 git 命令在 goroutine 中执行，结果通过 `App.Post` 回到 UI 线程。
- 每次读取/操作带 generation 和 workspace 校验；切换会话或再次刷新后，过期结果直接丢弃。
- 状态、图表、diff 等读取命令带 `GIT_OPTIONAL_LOCKS=0`，不拿 index 锁；因此这类读取在飞时不阻塞写操作：
  操作自增 generation 让读取结果作废（并清掉 `Loading`），完成后重新读取。确认框按钮同理，不因读取而禁用。
- 反过来，切 tab 回来、窗口获得焦点、一轮对话结束等刷新都跳过正在进行的操作；操作完成自己重读，
  避免新 generation 丢掉操作的完成回调、让 `Busy` 永久卡住。
- 状态/图表/分支读取超时 10 秒，写操作（分支创建/切换等）15 秒，Commit 与 Discard unstaged 30 秒，Fetch/Pull/Push 60 秒；应用退出时由 `lifeCtx` 取消。
- 环境固定 `GIT_TERMINAL_PROMPT=0`、`GIT_PAGER=cat`、`LC_ALL=C`；不弹出隐藏的凭据输入，不内嵌终端。
- 不改写用户仓库之外的内容；面板只操作当前 workspace 所在仓库。

## Diff / 文件卡片

- 点“Staged”/“Changes”里的文件名，或展开提交后的文件行，在 Git 面板左侧打开共享浮动卡片
  （`internal/ui/viewer.go`，详见 [viewer.md](viewer.md)）。显著位置、锚点、圆角、阴影和关闭方式与
  Files 文件查看一致；对话布局不变，面板不被遮挡。
- 标题按来源和模式变化：`Diff · <path>`、`Staged diff · <path>`、`Commit <7 位 hash> · <path>`，
  View/Edit 时为 `File · <path>` / `Edit · <path>`。
- 模式：Staged 与提交历史只有 Diff / View，不能改写 index 或历史；未暂存、未删除、非冲突的工作区文件
  额外有 Edit，保存后写回工作区。
- 宽度默认 `clamp((windowW - rightPaneWidth) * 0.62, 480, 900)`，`rightPaneWidth` 是右侧列当前宽度
  （默认 300 DIP，可拖动，见 [layout.md](layout.md)）；左缘拖动范围 420 DIP 到窗口可用宽度，
  拖动结果保存在 settings 的 `viewerWidth`；跨 Git / Files 共用。
- 布局响应式：卡片宽 `≥ 700` DIP 时用 Split 左右对比，否则用 Unified 上下对比；切换布局保留同一个
  `editor.DiffState`（滚动位置和状态不丢），两栏都开启 `Wrap`，横向不滚动。
- 点卡片外、按 Esc 或 `✕` 关闭（前两者是 `PopoverBase` 的 `Dismissed`）；隐藏 Git 面板、切换 tab
  或切换 workspace 时也会关闭。
- Diff 内容直接用 MyGo `editor.DiffView`（`editor.DiffState`）：带行号、行内高亮和 +/− 统计。
  字号 11 DIP（比编辑器默认 13 小）、行高 1.4，并开启 `Wrap`。View/Edit 用 `editor.View`，按文件名
  选语法高亮；Markdown 文件的 View 用 `markdown.View` 渲染。
- 两侧文本的来源（`internal/git.Diff`）：
  - 已暂存：old = `git show HEAD:<path>`，new = `git show :<path>`；新增（`A`）的 old 为空，删除（`D`）的 new 为空。
  - 未暂存：old = `git show :<path>`，new = 工作区文件；未跟踪（`??`）的 old 为空，工作区已删除（`D`）的 new 为空。
  - 重命名用 `OrigPath` 作 old；冲突（`UU` 等）不猜内容，提示先解决冲突。
  - 提交（`internal/git.CommitDiff`）：old = `git show <hash>^:<oldPath>`，new = `git show <hash>:<path>`；新增的 old 为空，删除的 new 为空。
- 限制：单侧上限 512 KiB；含 NUL 字节按二进制处理。两种情况都显示错误而不是乱码，不截断展示。
- 预览状态在 `gitPanelState`（`Preview*`），带 generation + workspace + path（提交预览再加 hash）校验；
  切换 workspace 时丢弃，后台读完成也不会覆盖更新的一次。`PreviewCanEdit` 只对工作区一侧为 true。
- 编辑保存走 `internal/files.SaveText`（保留权限、原子替换、拒绝越界/符号链接/二进制/超大文件），
  goroutine 完成后更新 `PreviewNew`，并按可见 tab 异步刷新 Git / Files；Staged 与提交历史始终只读。
- Stage/unstage/commit 仍走原来的按钮；卡片本身只负责查看与工作区文件编辑。

## 测试

```bash
go test ./internal/git -v
go test ./internal/ui -run 'TestGitPanel' -v -count=1
```

提交总数测试覆盖首提交前的 0、完整历史与分页无关、只计当前分支而非全部 refs、合并历史去重、detached HEAD、
其他 refs 存在时的 unborn 分支、计数失败仍保留图表、切换分支/提交/撤销后更新、workspace 切换后清空，
以及中英文、220/300 DIP 面板与 100%/150% 字号下右上角对齐且不与按钮重叠。

`internal/git` 测试覆盖状态/重命名解析、分支头解析、init、stage/unstage（含 `UnstageAll` 和首提交前）、commit、首提交撤销、discard unstaged（已暂存保留、未暂存回到 index、未跟踪删除、首提交前、空 index、忽略文件保留）、嵌套工作区，以及 diff 两侧（未暂存/已暂存/未跟踪/新增/删除/重命名、二进制与超大文件、越界路径）、提交日志解析（含 committer time、HEAD 标记）、refs 解析、fetch 未 pull 的 `Incoming` 标记与 pull 后清除、未 push 的 `Unpushed` 标记与 push 后清除（含无 upstream 回退与无 remote 不标记）、commit 文件列表与提交 diff 两侧（首提交/单文件/重命名/删除）、提交文件数与增删行数统计、merge 的 lane 分配与 8 lane 上限、父提交必须在子提交之后、本地分支读取/新建/切换（含 unborn 分支与非法名字）、`SwitchBranchCarryingChanges` 的干净/冲突恢复、新分支首次 `PushBranch` 自动设置 upstream、无 upstream 时 `PullBranch` 匹配同名远端分支；`TestFetchPullPushAndUnstageAll` 用临时 bare remote 跑通 Fetch/Pull/Push/UnstageAll；UI 测试覆盖无仓库提示与 init、无 git 提示、窗口获得焦点后刷新、一轮对话结束后刷新、Stage all + Commit 全链路、Fetch/Pull/Push/Undo/Unstage all 按钮与 notice、Discard unstaged 确认/取消、位置与“已暂存内容保留”（含确认时后台刷新进行中也不吞点击）、切 tab 不打断进行中的操作、分割线不随更长的 commit 输入框和出现/消失的提示行上下移动（列表让位）、共享卡片打开（位于 Git 面板左侧、面板仍可见、点外部关闭）、响应式布局（窄卡片
Unified/宽卡片 Split、点阈值宽度）、未暂存文件编辑保存、暂存与历史只读、fetch 后 `↓N` 芯片与描边远端芯片、pull 后芯片和徽标消失、未推送提交的紫色圆点与 push 后恢复 lane 色，以及二进制报错、提交图渲染与窄面板裁剪、点击提交展开/收起文件列表、从展开列表打开提交 diff、hover 详情卡（位于图表左侧、无短 hash/父提交、含文件与行数统计）与复制 hash、提交右键创建分支（不切换、非法名留在对话框）、Git 标题行和 composer 草稿的分支选择器、切换失败时完整显示错误（含 `Aborting`）与 `Stash & switch` 三步说明、切换失败后列表仍可见、`Stash & switch` 携带本地修改切换（含冲突留 stash 的完整警告与 `git stash drop` 提示）、切换后面板/芯片刷新、新分支首次 Push 设置 upstream。
