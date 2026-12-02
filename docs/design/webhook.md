# 飞书 Webhook 通知

设置面板 → `Notifications` 分类里的 `Feishu webhook`：把同一条通知事件再发一份到飞书（Lark）群，手机也能收到。桌面通知只在用户看不到窗口时才发；Webhook 是另一个通道，窗口在前台时也会发。

## 设置

- `Post to Feishu` 开关 + `Webhook address`：在飞书群里添加自定义机器人，复制它给出的 Webhook 地址（`https://open.feishu.cn/open-apis/bot/v2/hook/<token>`，国际版是 `open.larksuite.com`）。用户自行填写，应用不内置任何地址。
- `Signature secret`：机器人安全设置里开启 `签名校验` 后复制它给出的密钥。留空则不带签名（未开启签名校验的机器人接受），填写后每次发送都带 `timestamp` + `sign`。
- `Events`：`Permission requests` / `Finished turns` 两个复选框，默认都选；取消一个就只发另一个。
- `Send test message`：立即发一条测试消息，成功或失败原因显示在按钮下方；Webhook 关闭时按钮禁用。
- 地址非空但不合法时，输入框下方显示警告。保存时只 trim 首尾空白，不改写其他内容；地址和密钥都存 0600 的 `settings.json`。

## 事件

复用桌面通知的同一份 `desktopNotification`（`internal/ui/notify.go`），所以两个通道永远描述同一件事：

- 权限：标题 `Permission needed`、副标题会话名、正文是工具描述（`rawInput.description`，退回 `title`）。
- 回合完成：标题 `Task complete` / `Task failed`、副标题会话名、正文是**这一轮的用户消息**（压成一行、截断 240 字符；纯图片的消息显示 `N images`）。这一点和桌面通知不同：桌面通知的正文仍是最后一条 assistant 回答，飞书卡片发的是提问，因为手机上看的是「刚才让它做了什么」，而不是被截断的回答。失败时正文仍是错误原因。
- 任务：整个任务结束（pass / failure）时发一次，副标题是任务标题；executor 的中间回合不发。
- 用户自己 Stop 的 `cancelled` 回合、`acp.ErrClosed` 不发。

区别在门槛和正文：桌面通知受 `canNotify` 限制（窗口聚焦且正在看这个会话时不发），Webhook 只受自己的开关和事件选择限制；卡片正文优先用 `desktopNotification.Prompt`（本轮用户消息），没有时退回 `Body`（权限的工具描述、任务总结、错误原因、测试文案）。`NotificationsEnabled`（系统通知开关）和 `DockBadge` 都不影响 Webhook。

## 发送

- 消息是**飞书卡片**（`msg_type: "interactive"`），用 1.0 的卡片 JSON 结构：1.0 所有客户端都能渲染，2.0 需要飞书 7.20+，低版本只显示标题。
- 卡片结构：彩色标题（事件）+ 副标题（会话名）+ 正文（本轮提问/工具描述，`plain_text`）+ 灰色 note（`agent · workspace · HH:MM`）。颜色按事件：完成 `green`、失败 `red`、权限 `orange`、测试 `blue`。正文用 `plain_text` 而不是 `lark_md`：正文是压成一行的提问或工具描述，按 Markdown 渲染可能把截断的标记显示成乱码。
- `internal/feishu.Send(ctx, client, address, secret, Message{Card: &card})`；`NoticeCard(...)` 负责拼卡片。Feishu 的响应 envelope 里 `code` / `StatusCode` 必须都是 0，否则把 `msg` 和 code 变成 error。5 秒超时，响应最多读 8 KiB。
- 签名（`签名校验`）：`sign = base64(HMAC-SHA256(key = timestamp + "\n" + secret, message = ""))`，`timestamp` 是秒级、一小时内有效，作为字符串和 `sign` 一起放进请求体。没有密钥时不带这两个字段。
- 限制：请求体 ≤ 20 KB（超出在本地就报错，不等飞书 9499）；单机器人 100 次/分钟、5 次/秒，超了飞书返回 11232。我们的通知是每回合最多一条，暂不做本地限流/重试。
- 地址校验 `ValidateWebhook`：绝对 https URL，路径以 `/open-apis/bot/v2/hook/` 开头且带 token。`Send` 只要求绝对 http(s)（测试服务器用），https + 路径规则由设置侧把关。
- 发送在后台 goroutine（`App.deliverWebhook`），不阻塞回合，`lifeCtx` 取消时随应用退出。失败只写设置面板的 notice（`Feishu webhook failed: …`），不往对话里插错误行。
- 一次事件一次 POST：不重试、不排队、不合并。

## webhook 的边界

自定义机器人是**单向推送**，响应里的 `data` 永远是空对象（`{"code":0,"msg":"success","data":{}}`，`StatusCode`/`StatusMessage` 是飞书保留的兼容字段），因为它不返回任何东西：

- 没有 `message_id`，所以不能更新或撤回消息（撤回只能由群主/管理员在客户端操作，或用应用身份调 `im/v1/messages` 删除）。
- 不能接收回调：卡片按钮只能跳 URL，不能把点击回传给服务端；机器人也不能响应用户 @ 它的消息。
- 一个自定义机器人只属于一个群，不能跨群推送，也没有读消息/成员/群信息的权限。
- 需要消息 ID、卡片更新、线程回复、@ 指定人（要 open_id）这些能力时，得换成「应用机器人 + tenant_access_token」，这超出本应用「不代登录」的边界，暂不做。

## 持久化

`settings.json` 的 `webhook`：

```json
{"webhook":{"enabled":true,"feishuURL":"https://open.feishu.cn/open-apis/bot/v2/hook/…","secret":"签名校验的密钥（可选）","skipPermission":false,"skipFinished":false}}
```

- 缺省整个对象为关（`enabled` false），旧文件不受影响。
- `skipPermission` / `skipFinished` 故意用“跳过”命名：缺省 false 就是两个事件都发，旧文件不会因为少字段而漏发。
- 加载时若 `enabled` 为 true 而地址不合法，只产生警告并保留原值（面板里能改）；发送前会再校验，非法地址不会发出请求。

## 安全

- 只把用户填写的地址当作目标，不内置任何 webhook、不做发现。地址里带 token、`签名校验` 的密钥也是凭据：都存在 0600 的 `settings.json`，不写日志。
- 消息内容 = 事件 + 会话名 + 已截断的正文 + `agent · workspace 末级目录 · 时间`，不发送完整 transcript、绝对路径或模型凭据。
- 出站请求只到该地址，不跟随重定向（3xx 直接当失败），没有遥测。

## 测试

- `internal/feishu/feishu_test.go`：`httptest` 校验文本/卡片 payload、签名（用官方 Python 示例的值做基准）、`code`/`StatusCode` 非零、HTTP 非 2xx、20 KB 上限、非法输入。
- `internal/ui/webhook_test.go`：注入 `App.webhookSend` 记录发送（测试里同步执行），覆盖回合完成（绿色卡片 + 正文 + 页脚）、权限事件（橙色）、失败（红色）、事件跳过、签名密钥、非法地址、测试按钮和持久化。
- `internal/settings/settings_test.go`：`webhook` 缺省、round trip、非法地址警告、关闭时不校验。
