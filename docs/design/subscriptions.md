# 订阅用量

## 目标与入口

在侧栏左下角 `Settings`、`Usage` 下方新增第三个图标按钮 `Subscriptions`（Lucide `credit-card`，
`internal/ui/icons/credit-card.svg`）。点击打开独立 `mui.Modal`，展示每个已保存 key 的订阅用量、
限额和到期/重置时间。与用量面板一样，key 的输入放在独立的 `Subscription settings` 模态面板中
（主面板右上角 `Settings` 进入，`Back to subscriptions`/Escape 返回），主面板只展示用量。

这不是本地 token 账本（见 [usage.md](usage.md)）：数字来自两个服务自己的接口，只在内存中保存
最近一次结果；`settings.json` 只保存 key。请求异步执行，失败只显示在对应卡片里，不阻塞启动、聊天或
用量面板。

## Key 与持久化

- `settings.json` 新增可选对象 `subscriptions`，每个服务保存 key 列表：

  ```json
  {
    "subscriptions": {
      "openCodeGoKeys": ["sk-...", "sk-..."],
      "commandCodeKeys": ["user_...", "user_..."]
    }
  }
  ```

  所有 key 都只存于应用自己的 `settings.json`（原子写、权限 0600，与 `oneOff.apiKey` 同级）。
  同一服务可配置多个 key（例如多个 GOAT 套餐账户），每个 key 独立查询、独立显示卡片；不同 key
  即使套餐相同也不会合并。`internal/settings.Subscriptions.Normalize` trim 首尾空白、丢弃空项并去重，
  保留顺序；空列表表示未配置。旧版单 key 字段 `openCodeGoKey`/`commandCodeKey` 在加载时迁移进列表。
- 设置面板列出每个已保存 key 的序号与遮蔽后缀（`••••` + 末 4 位，短 key 只显示 `••••`），提供
  `Remove` 删除；输入框（`Password()`）只作为新增草稿，不自动保存，`Add key`（或回车）时校验并
  写入，随后立即查询该 key。重复添加同一 key、非法 key 或保存失败都只在设置面板提示且不落盘。
- 主面板 `Refresh`（无障碍标签 `Refresh subscriptions`）只用已保存 key 重新查询所有 key，忽略草稿；
  保存/删除失败都会恢复旧列表并提示错误。删除 key 会取消其进行中的请求并丢弃旧结果。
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
- `windowLimits.limited` 只表示该套餐启用了滚动窗口限额，不是“当前已限流”；不要用它给主进度条
  上红色。颜色按剩余额度判断：剩余 ≤10% 为红色，剩余 ≤25% 为黄色，其余为绿色；`exceeded` 或
  OpenCode Go 的 `rate-limited` 状态才直接判为限流红色。
- 方案名与每月额度沿用 CLI 的映射：`individual-go`/`individual-go-v1` → Go 10，`individual-goat` →
  GOAT 70，`individual-pro` → Pro 30，`individual-pro-v1` → Pro 80，`individual-provider` →
  Provider 15，`individual-max` → Max 150，`individual-ultra` → Ultra 300，`teams-pro` →
  Teams Pro 40；按最长前缀匹配，未知方案显示原始 id。
- 用量池与百分比：`active`/`trialing`/`past_due` 且方案已知时，池为
  `max(月额度, monthlyCredits) + purchasedCredits + freeCredits`；否则池为
  `totalCost + 剩余额度`。`used = 池 - 剩余`，百分比夹到 0–100。界面与 OpenCode Go 的紧凑
  卡片保持一致：顶部显示方案（如 `GOAT`）、用户名、状态（Active/Trialing/Past due/Canceled/
  Incomplete/Unpaid）及自动续订/到期后取消；下面三行使用同一形态（左侧名称、彩色已用百分比、
  金额明细、右侧重置时间、6 DIP 进度条）：
  - `5-hour window` 与 `Weekly window`：百分比、`used / cap` 金额、`exceeded` 时标红、重置时间；
  - `Monthly`（在 5 小时与每周窗口下方）：百分比、`used / pool` 金额（悬停 tooltip 保留已用/每月
    剩余/购买剩余/赠送剩余），右侧为 `currentPeriodEnd` 本地时间 + 剩余天数（过期显示 `(expired)`）；
  - 无订阅时显示 `No active subscription found for this key.`，仍展示额度窗口。
- 额外一行显示 `totalCount` 请求次数和 `totalTokensIn/Out`（输入/输出 token）；OpenCode Go 的
  `/zen/go/v1/usage` 只有滚动/每周/每月百分比和重置时间，没有请求次数或输入/输出 token 字段，
  因此 OpenCode Go 卡片不显示这一行，也不伪造数据。

## Go 接入、异步与安全

- `internal/subscriptions`：纯客户端包。`Fetch(ctx, provider, key)` 使用 `netproxy.Transport()`、
  禁用重定向、响应体上限 1 MiB、无 deadline 时默认 20 秒超时；`ValidateKey` 拒绝空值与空白/控制字符；
  `Snapshot` 区分 `OpenCodeGo`/`CommandCode`，`CommandCodeUsage` 含方案、周期、额度和窗口数据；
  `flexTime` 兼容字符串、秒、毫秒时间戳。网络/HTTP/JSON 错误返回脱敏后的诊断，不包含 key。
- `internal/ui/subscriptions.go`：`openSubscriptions` 清理已删除 key 的旧状态并为每个已保存 key
  发起后台刷新；`openSubscriptionSettings`/`subscriptionSettingsDialog` 是独立 key 设置面板；
  `refreshSubscription(provider, key)` 用 `context.WithTimeout(a.lifeCtx, subscriptions.DefaultTimeout)`、
  递增该 key 状态版本号并在 `a.Post` 中丢弃过期响应（删除 key 后旧结果不会回写）；
  `App.fetchSubscription` 可注入测试实现，`Options.FetchSubscription` 设置默认值。
- `App.Subscriptions` 来自 `settings.json`；`SubscriptionStates` 按 `provider + key` 保存每个 key 的
  忙碌状态、最近 `Snapshot`、提示、版本与取消函数，仅在 UI 线程读写；`SubscriptionKeyDrafts` 与
  `SubscriptionNotice` 仅服务 key 设置面板。`Shutdown` 的 `lifeCancel` 取消在途请求并等待 `cleanup`。
  重新打开主面板时保留已有结果并立即后台刷新。
- `internal/ui/app.go` 在 `View` 中调用 `subscriptionsDialog`；侧栏 `sidebarStatus` 的页脚按钮列保持
  `Settings` 在上、`Usage` 居中、`Subscriptions` 在下的顺序，三者共用 `sidebarFooterButton` 的
  26 × 26 正方形外观与无障碍标签。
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
- UI 测试用注入的 `FetchSubscription` 覆盖：侧栏按钮打开、主面板与 key 设置面板分离、草稿与
  新增分离、多个 key（含同一 Command Code 套餐）分别查询与显示、列表落盘 0600、旧单 key 迁移、
  删除只移除对应 key/状态、重新打开自动刷新、Refresh 刷新全部已保存 key、重复/非法 key 拒绝、
  超时与 HTTP 错误展示、按剩余额度着色的阈值、中英文文案和按钮无障碍标签。
