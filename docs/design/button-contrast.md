# 按钮辨识度与主题对比度

## 问题与范围

独立动作必须在鼠标尚未移到按钮上时就能被识别，不能仅靠悬停反馈把它与普通文字区分开。
本次覆盖十一个主题家族的浅色和深色版本，不更改整体面板配色、业务动作或用户设置格式。

只读审计发现的共同根因：

| 原实现 | 问题 | 处理层 |
|---|---|---|
| quiet / chip 普通态为 Background、无边框 | 放在 Background 上为 1:1；与 Surface 也只有约 1.02–1.30:1 | 通用按钮派生色 |
| menuTrigger 固定行背景 | 没有 hover / pressed 视觉分支，行尾省略号像文本 | 宿主感知装饰器 |
| copyButton 固定 Surface 和 Border | 原轮廓与标题栏的 SurfaceHover 太接近，状态无反馈 | 统一三态复制按钮 |
| primary 非激活时退成裸 Surface | 非激活不等于禁用，主动作不应消失在面板里 | 有轮廓的中性退色 |
| 原始 AccentText / Danger 直接用作小字号文字 | 部分主题的普通、悬停或按下态不足 4.5:1 | 最小文字色修正 |
| 页面后写 Background / Border / TextColor | 绕过通用按钮的修复，或子文字不继承 ink | 页面逐处迁移 |
| Files 图标额外 Alpha(0.5) | MyGo 又自动 dim 一次，禁用图标约为 0.25 opacity | 去掉重复淡化 |

原始 palette 的三态审计中，22 套基础配色有 11 套主按钮、19 套危险按钮在至少一个状态的文字
对比低于 4.5:1。此处是派生前的名义颜色审计，不是所有实际屏幕像素或禁用控件的统计。

## 任务拆解

1. **基础层探索**：查证 MyGo 的 ButtonBase、Theme、Color、focus、disabled、inactive 和 Tester 实现，
   区分真正的低对比问题与列表行的有意轻量设计。
2. **统一样式实施**：修复 quiet / primary / danger / choice / chip / menu / sign / copy，
   为所有主题添加独立对比度算法验证和实际绘制像素检查。
3. **侧栏与输入区迁移**：清理菜单危险动作、footer 图标入口、开关芯片、快捷消息和提问答案的样式覆盖。
4. **设置与右侧面板迁移**：统一选择胶囊、用量分页和查看模式，处理 Files 图标、Git 分支入口、回到底部等特殊动作。
5. **独立复核与集成**：由新上下文子代理查证疑点并修复，最后做全量编译、静态检查、UI 回归及中英标签校验。

代理按文件范围分工，避免并行修改同一文件。派发遇到服务端 429 并发限制时改为分批重试；失败派发没有修改文件。

## 独立复核发现与修复

实施批次通过后，独立子代理检查了完整页面的实际外侧背景，而不只在模拟宿主上验证颜色函数：

- **侧栏菜单的 tint / 宿主错配**：菜单与会话行按钮是兄弟元素，周围仍是侧栏 Surface。
  把选中/完成行 tint 同时当成外侧背景时，Nord 深色的 selected / finished 行约为 1.73–1.79:1，
  Catppuccin 深色 finished 约为 1.42:1，Everforest 深色 selected / finished 约为 1.70–1.83:1。
  `quietButtonColorsOn` / `tintedMenuTrigger` 分开填充基色和真实外侧宿主，保留行 tint，轮廓和焦点对 Surface 计算。
- **设置的 14 DIP `?` 帮助按钮**：旧边框常态约 1.25–1.62:1；迁移统一三态和 ink，保留 14 × 14、radius 7。
  小圆形边缘没有完全覆盖的像素，局部轮廓目标增加 0.3 余量，使实际抗锯齿边界仍达到普通 / 高对比目标。
- **验证方法**：完整 sidebar / settings × 22 palette × 普通/高对比 × 三态，以实际外侧像素为宿主建立回归；
  另外检查键盘焦点、非激活几何、中文长答案及 80% / 100% / 150% 字号。

这两项有修复前失败、修复后通过的回归证据。列表、rail、状态图和徽章未因此统一加框。

## 外观策略

- 保留 8 DIP 紧凑胶囊；普通按钮为低饱和轻填充 + 固定 1 DIP 细轮廓，而不是大面积强调色。
- 普通、悬停、按下分别向可读文字方向混入宿主色的 4%、9%、15%，不用可能与宿主相同的 Surface 状态色。
- 独立动作的文字名义对比至少 4.5:1；边界、图标和键盘焦点至少 3:1。
  **不要求轻量填充本身达到 3:1**，按钮身份由常驻轮廓保障。
- 普通 / 危险按钮轮廓对实际宿主和自身填充都验证；强调色按钮由轮廓对相邻宿主保证边界。
- 高对比偏好把轮廓最低目标提高到 3.5:1，并保留 MyGo 的高对比文字、焦点等偏好。
- 主按钮保留 Accent / AccentHover / AccentPressed，分别修正 ink；非激活退色仍有中性轮廓。
- 分段选中态属于持久语义，非激活窗口也保留强调色，不能使用主按钮的 inactive 退色规则。
- 危险按钮保持中性填充和红色语义，修正危险文字与轮廓；不把每个 Delete 都变成实心红块。
- ButtonBase 本身不加轮廓。会话、主题目录、模型、文件、提交等整行列表保留轻量背景和选中/悬停反馈；
  独立动作与问答答案才使用按钮装饰。右侧窄图标 rail 保留自己的凹槽和图标激活样式。

## API 与颜色计算

实现位于 `internal/ui/buttoncolors.go`、`widgets.go`，复制的跨帧反馈仍在 `components.go`：

| API | 约定 |
|---|---|
| `styleQuietButton(c, b, host)` | 只修饰现有元素，不创建元素或 children；不改变 Label、Local、显式尺寸或点击业务 |
| `choiceButton(c, label, selected)` | 完整文字选择按钮；调用方提供翻译后的 label、Role、AccessSelected |
| `tintedMenuTrigger(c, label, tint, host, size)` | 行 tint 是填充基色，host 是真正接触轮廓/焦点的外侧背景，两者分开计算 |
| `controlTextColor(preferred, fill)` | 对实际不透明填充修正 ink 到 4.5:1，已合格的 preferred 原样返回 |

- 色彩对比使用 WCAG 线性 sRGB 相对亮度，不把 0–255 编码亮度差当作对比度。
- 先在编码 sRGB 空间合成直 alpha，再线性化；连续值和 8-bit 舍入值都校验，避免刚好擦阈值。
- 优先提高原色 alpha，再选择向黑或白的最小混色，尽量保留危险色、强调色的色相。
- 宿主必须为实际不透明颜色。Selection / Success 等半透明行色先与真正的 Surface 或 Background 合成。
  不知道宿主时的 Surface 合成只是确定性兜底，不代表装饰器能自动读出父容器。
- 默认按钮的轮廓和焦点同时对 Background / Surface / SurfaceHover 保证区分度；特殊 tint 的填充基色与实际
  外侧宿主分开计算，不能把兄弟元素的选中色当成所在面板背景。任意高跨度、多背景组合不保证都有同时合格的颜色。
- 新边框会参与 MyGo 布局：通用按钮从 padding 中扣除 1 DIP，保持原 footprint；有旧边框或显式 Size 的
  控件保留原布局。边框宽度在各状态不变，避免悬停或失去焦点时跳动。
- MyGo 已绘自动键盘焦点环、禁用时整体 dim 一次，不额外叠加。非激活窗口不等于 disabled。
- 图标用 SVG `currentColor` 继承安全 ink；显式子 `TextColor` 和 Draw 闭包里的颜色会绕过父色，需要单独修正。
- 不再后写弱 `Border`、裸 `Danger` / `AccentText` 或固定背景；特殊控件改用装饰器或状态颜色。

## i18n 与行为边界

本次不新增文案或翻译 key，继续使用既有 `T` / `Tf`、Label、Tooltip 与业务标识。
按钮外观迁移同时覆盖英文和简体中文的可见文字、无障碍名、Copy/Cancel 动作和选择状态，
不因使用新 helper 把翻译后的名字替换成内部英文。MyGo 的 `AccessSelected` 内部委托给 `Checked`：
radio 的测试应检查 `Checked`，tab 才检查 `Selected`。新测试最初混用了两者，子代理查证依赖源码后
修正并补强选中/未选中、点击切换及非激活验证，生产 radio 语义无需改动。详见 [i18n.md](i18n.md)。

保留权限返回、危险动作确认、disabled、剪贴板、两秒 check 反馈、composer 高度、长答案换行、
浮动查看卡片模式和 Git/Files 业务；不新增登录、终端、agent 能力或依赖。

## 验证

自动验证分两层：

- `buttoncolors_test.go`：独立 WCAG oracle，覆盖 22 palette × 普通/高对比 × 三态、多种真实/半透明宿主、
  系统 Accent、普通/危险/强调色、非激活中性和 selected 使用的颜色。
- `buttonstyle_test.go`、`chatbuttons_test.go`、`panels_buttonstyle_test.go`、`buttoni18n_test.go`：
  headless Tester/Image 检查实际填充和轮廓、交互状态、键盘/禁用/尺寸、复制反馈、页面特殊控件与中英标签。
  像素采样避开圆角和文字抗锯齿边缘；小字号字形不一定有满覆盖像素，名义 ink 与部分覆盖色不能混为一谈。
  sidebar / settings 的实际宿主回归不依赖 production colors 自证，专门防止模拟宿主掩盖真实页面问题。
- 独立复核的 helper benchmark 为约 8–24 µs/op、0 allocs/op，未发现明显性能异常。

### 本次执行结果

| 工作项 | 结果 |
|---|---|
| 主题和 MyGo 机制探索 | 完成；确认缺少常态边界、状态覆盖和宿主错配根因 |
| 统一按钮样式 | 完成；22 套配色三态、对比度、高对比/焦点/非激活/禁用回归通过 |
| 侧栏和输入区迁移 | 完成；菜单、footer、开关、快捷消息、答案卡片及长文本回归通过 |
| 设置和右侧面板迁移 | 完成；选择胶囊、viewer、用量、Files、Git、Jump 和帮助按钮回归通过 |
| 独立复核和疑点修复 | 完成；修复真实宿主与小号帮助按钮遗漏，radio 测试误判已查证修正 |
| 最终集成与 i18n | `go test ./... -count=1`、build、vet、MyGo vet、格式和 whitespace 校验全部通过 |

最终全量 UI 测试耗时约 92.6 秒；按钮专项回归另以 `-count=3` 通过。
当前效果联系图已生成并用 `read` 复核：`/tmp/acp-button-contrast-review/light.png`、`dark.png`，
以及每个家族、中文 80% / 150% 字号和设置高对比的预览。它们是临时 headless 图片，不是仓库资源或发版资产。

```sh
go test ./internal/i18n -count=1
go test ./internal/ui -run 'ButtonColors|ButtonStyle|ControlTextColor|ChatButtons|PanelsButtonStyle' -count=3
go build ./... && go vet ./... && go tool mygo vet .
go test ./... -count=1
```

自动颜色矩阵覆盖全部家族不等于人工遍历真实 GUI。发布前仍应在实际桌面检查 System / Light / Dark、
十一个主题、非激活窗口、高对比偏好、中文长标签与 80% / 150% 字号；重点看设置、composer、权限、
Git/Files 工具栏和查看卡片。该任务不执行打包、版本升级或真实 agent 调用。
