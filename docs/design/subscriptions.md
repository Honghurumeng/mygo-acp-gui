# 订阅用量

## 目标与入口

在侧栏左下角 `Settings`、`Usage` 下方新增第三个图标按钮 `Subscriptions`（Lucide `credit-card`，
`internal/ui/icons/credit-card.svg`）。点击打开独立 `mui.Modal`，分别填写 OpenCode Go 与
Command Code 的 API key，保存后实时查询并展示该 key 对应订阅的用量、限额和到期/重置时间。

这不是本地 token 账本（见 [usage.md](usage.md)）：数字来自两个服务自己的接口，只在内存中保存
最近一次结果；`settings.json` 只保存 key。请求异步执行，失败只显示在对应卡片里，不阻塞启动、聊天或
用量面板。

## Key 与持久化

- `settings.json` 新增可选对象 `subscriptions`：

  ```json
  {"subscriptions": {"openCodeGoKey": "sk-...", "commandCodeKey": "user_..."}}
  ```

  两个 key 都只存于应用自己的 `settings.json`（原子写、权限 0600，与 `oneOff.apiKey` 同级）。
  `internal/settings.Subscriptions.Normalize` 只 trim 首尾空白；空值表示未配置。读取旧文件时缺省为空。
- 面板打开时把已保存 key 复制到草稿输入框（`Password()` 遮蔽）；输入不自动保存。`Save key`
  才写入并查询，`Refresh` 只用已保存 key 重新查询（忽略未保存的草稿），`Clear key` 删除 key、
  清空草稿与结果。保存失败恢复旧 key 并提示错误。
- key 禁止包含空白/控制字符；不以任何形式出现在 URL、query、日志或错误文本里（网络错误和上游
  错误都会脱敏）。请求只发往对应服务，不读取也不修改 OpenCode / Command Code CLI 的认证文件。
- 不自动探测本机 CLI 凭据；用户需要自行从 OpenCode Console 或 Command Code 获取 key 填入。

## OpenCode Go

- 来源：本机 `opencode` v2.6.7 内置的 `@opencode/UsageLimits` 逻辑（非公开稳定 API）。
- 请求：`GET https://opencode.ai/zen/go/v1/usage`，头 `Authorization: Bearer <key>`、
  `Accept: application/json`。实测不要求 `x-opencode-org-id`；过期 key 返回 401 和
  `api_key_expired` 消息，解析后直接展示其错误文本。
- 响应：

  ```json
  {"usage": {
    "rolling": {"status": "ok", "percent": 1, "resetsAt": "2026-12-23T06:11:14.000Z"},
    "weekly":  {"status": "ok", "percent": 8, "resetsAt": "2026-12-28T00:00:00.000Z"},
    "monthly": {"status": "ok", "percent": 63, "resetsAt": "2027-01-11T05:06:36.000Z"}
  }}
  ```

- `status` 为 `ok` 或 `rate-limited`；`percent` 夹到 0–100。`resetsAt` 兼容 RFC3339 字符串与
  Unix 秒/毫秒数字。界面显示 `Rolling` / `Weekly` / `Monthly` 三条进度、百分比或 `Rate limited`
  以及 `Resets <本地时间>`。
- 该接口没有订阅到期字段：界面以每月窗口的 `resetsAt` 作为下一次额度重置/续期时间，不伪造
  “到期日”。

## Command Code（GOAT 等方案）

- 来源：本机 `command-code` CLI（`/alpha/...`，同样是非公开稳定 API）。基址
  `https://api.commandcode.ai`，所有请求带 `Authorization: Bearer <key>`、`Accept: application/json`。
- 查询顺序：
  1. `GET /alpha/whoami?limits=1`：取 `user.name`/`userName` 和可选 `org.id`；有组织时后续请求带
     `?orgId=<id>`，个人账户省略。
  2. `GET /alpha/billing/credits`：`credits.monthlyCredits` / `purchasedCredits` / `freeCredits`，
     `windowLimits.limited`、`fiveHour`、`weekly`（`used`/`cap`/`exceeded`/`resetAt` 毫秒时间戳）。
  3. `GET /alpha/billing/subscriptions`：`data.planId`、`status`、`currentPeriodStart`、
     `currentPeriodEnd`、`cancelAtPeriodEnd`；`data` 可为 null（无订阅）。
  4. `GET /alpha/usage/summary?since=<currentPeriodStart>`：`totalCount`、`totalCost`、
     `totalTokensIn/Out`、`periodBasis`。
- 方案名与每月额度沿用 CLI 的映射：`individual-go`/`individual-go-v1` → Go 10，`individual-goat` →
  GOAT 70，`individual-pro` → Pro 30，`individual-pro-v1` → Pro 80，`individual-provider` →
  Provider 15，`individual-max` → Max 150，`individual-ultra` → Ultra 300，`teams-pro` →
  Teams Pro 40；按最长前缀匹配，未知方案显示原始 id。
- 用量池与百分比：`active`/`trialing`/`past_due` 且方案已知时，池为
  `max(月额度, monthlyCredits) + purchasedCredits + freeCredits`；否则池为
  `totalCost + 剩余额度`。`used = 池 - 剩余`，百分比夹到 0–100。界面显示方案（如 `GOAT`）、
  状态（Active/Trialing/Past due/Canceled/Incomplete/Unpaid）、进度条、剩余/总额度、
  已用/每月剩余/购买剩余/赠送剩余、5 小时与每周限额、汇总请求数/token，以及：
  - `Expires`：`currentPeriodEnd` 本地时间 + 剩余天数（过期显示 `(expired)`）；
  - 当前周期起止；`cancelAtPeriodEnd` 时显示到期后不续订，否则显示自动续订；
  - 无订阅时显示 `No active subscription found for this key.`，仍展示额度窗口。

## Go 接入、异步与安全

- `internal/subscriptions`：纯客户端包。`Fetch(ctx, provider, key)` 使用 `netproxy.Transport()`、
  禁用重定向、响应体上限 1 MiB、无 deadline 时默认 20 秒超时；`ValidateKey` 拒绝空值与空白/控制字符；
  `Snapshot` 区分 `OpenCodeGo`/`CommandCode`，`CommandCodeUsage` 含方案、周期、额度和窗口数据；
  `flexTime` 兼容字符串、秒、毫秒时间戳。网络/HTTP/JSON 错误返回脱敏后的诊断，不包含 key。
- `internal/ui/subscriptions.go`：`openSubscriptions` 重置草稿并为已保存 key 发起后台刷新；
  `refreshSubscription` 用 `context.WithTimeout(a.lifeCtx, subscriptions.DefaultTimeout)`、
  递增版本号并在 `a.Post` 中丢弃过期响应（切换 key 或清除后旧结果不会回写）；
  `App.fetchSubscription` 可注入测试实现，`Options.FetchSubscription` 设置默认值。
- `App.Subscriptions`/`SubscriptionDrafts` 来自 `settings.json`；`OpenCodeGoSub`/`CommandCodeSub`
  保存忙碌状态、最近 `Snapshot`、提示与取消函数，仅在 UI 线程读写。`Shutdown` 的 `lifeCancel`
  取消在途请求并等待 `cleanup`。清空 key 会丢弃旧结果；重新打开已保存 key 时保留上次结果并立即后台刷新。
- `internal/ui/app.go` 在 `View` 中调用 `subscriptionsDialog`；侧栏 `sidebarStatus` 的页脚按钮列保持
  `Settings` 在上、`Usage` 居中、`Subscriptions` 在下的顺序，三者共用 `sidebarFooterButton` 的
  28 × 24 外观与无障碍标签。
- 所有新增界面文案均通过 `T`/`Tf` 并提供 `zh-Hans.json` 翻译（见 [i18n.md](i18n.md)）。

## 测试

```bash
go test ./internal/subscriptions -v   # 两服务的真实响应形状、鉴权头、orgId/since、时间兼容、错误脱敏
go test ./internal/settings -run TestSubscriptions -v
go test ./internal/ui -run 'TestSubscriptions' -v
go test ./internal/i18n               # 新增文案的翻译与格式动词
```

- 服务端测试用 `httptest` 校验 OpenCode Go 的 Bearer 头与窗口解析、401 过期消息且不泄漏 key；
  Command Code 的 whoami→credits→subscriptions→summary 顺序、组织 query、`since` 参数、GOAT 额度与
  窗口限额、未知方案与 null 订阅回退。
- UI 测试用注入的 `FetchSubscription` 覆盖：侧栏按钮打开、草稿与保存分离、保存落盘 0600、
  两个卡片展示用量/重置/到期、重新打开自动刷新、Refresh 忽略未保存草稿、Clear 清草稿与结果、
  非法 key 拒绝、超时与 HTTP 错误展示、中英文文案和按钮无障碍标签。
