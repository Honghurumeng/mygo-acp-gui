# Protolab 面板

## 目标

把 Protolab（原型设计工具：项目管理、页面卡片、fabric.js 画布编辑器、范围导出 JSON）作为 ACP GUI 的全宽可切换面板使用。保留 Web UI，但**不起 HTTP 服务、不监听端口、不保留 REST 路由**：页面作为应用 frontend 由内嵌文件提供，数据操作全部走 `mygo.Bind` 绑定方法。

## 包与文件

```
internal/protolab/
  model.go 模型     // ecosystem: store.go 里的 Component / Page / Project
  store.go          // Store：sync.RWMutex + 原子落盘（沿用原实现）
  service.go        // Service：原 REST handler 改写的绑定方法 + Load / SeedIfEmpty
  web.go            // go:embed web，Files() 返回 fs.FS
  web/              // index.html / project.html / editor.html / static（含本地 fabric.js）
  service_test.go
internal/ui/protolab.go        // WebView 生命周期、全宽面板、主题同步
internal/ui/protolab_test.go   // 面板切换测试
```

## 数据

- 文件：`<PathUserData>/protolab.json`，与 `settings.json` / `sessions.json` 等放在一起。
- 沿用 Protolab 的 JSON 结构（`projects` / `pages` / `components`），不做旧工具 `data/store.json` 的兼容迁移。
- 首次启动且为空时写入一条示例项目（`SeedIfEmpty`）。

## 绑定服务（无 REST）

启动时在 `App.Run` 前：

```go
mygo.SetFrontend(protolab.Files())                  // 静态页作为 app frontend（mygo:// 或 http://mygo.localhost）
mygo.BindAs("Protolab", protolabService)            // 页面通过 window.mygo.call 调用
```

`Service` 暴露的方法（页面侧统一用 `call('方法名', ...)`，内部即 `mygo.call('Protolab.'+name, ...)`）：

- `ListProjects()` / `CreateProject(name, width, height)` / `ImportProject(payload)`
- `GetProject(id)` / `UpdateProject(id, name, width, height)` / `DeleteProject(id)`
- `CreatePage(projectID, copyFromPageID, name, width, height)` / `GetPage(id)` / `UpdatePage(id, page)` / `DeletePage(id)`
- `Export(projectID, { pages: [{ pageId, componentIds }] }) → { filename, content }`

约束：

- 错误以 Go `error` 返回，页面 Promise reject，消息沿用原中文并由 web 端 i18n 翻译。
- `mygo.BindAs` 反射校验类型，新增导出方法必须可 JSON 编码；不要给 `Service` 增加不需要暴露的导出方法。
- 导出不再走 `Content-Disposition`，返回 JSON 文本由前端 `downloadBlob` 保存。
- 前端 2 个文件承担调用：`common.js` 的 `call()`；`project.js` 的导出直接 `call('Export', ...)`。原 `api()` 与 `fetch` 已移除。

## UI 集成

- 最右缘图标栏（`internal/ui/rightpanel.go`）新增 Protolab 图标（`icons/protolab.svg`，Lucide shapes）。
- 状态：`App.ProtolabOpen`；WebView 指针 `App.protolabView`，在 `Attach(win)` 时由 `win.NewWebView(mygo.WebViewOptions{URL: "/?hostTheme=..."})` 创建一次，随窗口销毁，`Detach` 清空。
- 打开时渲染 `protolabPanel`：顶部 60 DIP 原生标题栏（返回对话按钮 + “Protolab”）+ `ui.WebView(c, view).Grow(1)`，绝对定位覆盖整个内容区（到右侧图标栏为止）。对话列表保持挂载在其下，返回时不会重建消息列表或重播 follow 动画（否则返回会卡顿）。
- 再次点击 Protolab 图标或“返回对话”关闭；点击 Git/Files 图标会离开 Protolab 并打开对应右栏。
- 面板宽度：全宽，不做 300 DIP 右栏。
- 打开 Protolab 前会关闭 Git/Files 的浮动卡片，避免覆盖 WebView。

## 主题、语言

- 主题：WebView 初次加载带 `?hostTheme=system|light|dark`；打开时 `syncProtolabTheme` 用 `Page().Eval("window.__protolabHost({theme:'dark'|'light'})")` 同步当前解析后的明暗；`common.js` 写入 `localStorage`，`app.css` 提供 `html[data-theme="dark"]` 深色变量与页面内联样式的深色覆盖。
- 语言：页面读取 `window.mygo.locale`（并监听 `mygo:locale`）；`static/i18n.js` 在英文环境把 Protolab 界面文案（DOM 文本、placeholder/title、`confirm`、`toast`）翻译为英文，中文环境保持原文。原生标题栏文案走 `internal/i18n`（`Back to chat`、`Protolab is unavailable in this window.`）。

## 构建与平台

- `mygo.json` 的 `linux.webview` 改为 `true`：Linux 打包需要 WebKitGTK（新增 WebView 依赖）。
- 静态资源（约 440K，含 fabric.js）随 Go 二进制嵌入，不需要额外资源目录。
- 版本号同步提升到 `0.9.0`。

## 测试

- `go test ./internal/protolab`：绑定反射校验、项目/页面生命周期、导入规范化、范围导出与悬空 `parentId` 清理、内嵌文件存在。
- `go test ./internal/ui -run TestProtolab`：右栏入口、全宽面板打开/返回、切换到 Files 时离开 Protolab；无窗口时显示占位文案。
