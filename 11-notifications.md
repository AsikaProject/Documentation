# 通知系统

## Notifier 接口

定义于 `common/notifier/interface.go:6-9`:

```go
type Notifier interface {
    Type() string
    Send(ctx context.Context, title, body string) error
}
```

仅两个方法: `Type()` 返回通知器类型标识, `Send()` 发送通知。

---

## 所有通知器

| 类型 | 文件 | 实现方式 | 构造参数键 | SDK |
|------|------|---------|-----------|-----|
| `smtp` | `smtp.go` | SMTP 邮件 | `host`, `port`, `username`, `password`, `to` | `github.com/wneessen/go-mail` |
| `wecom` | `wecom.go` | 企业微信机器人/应用 | `webhook_urls`, `corp_id`, `agent_id`, `secret` | 直接 HTTP |
| `telegram` | `telegram.go` | Telegram Bot | `token`, `chat_ids` | `gopkg.in/telebot.v3` |
| `feishu` | `feishu.go` | 飞书/Lark 机器人 | `webhook_url`, `app_id`, `app_secret`, `chat_ids` | `github.com/larksuite/oapi-sdk-go/v3` |
| `discord` | `discord.go` | Discord Bot | `token`, `channel_ids` | `github.com/bwmarrin/discordgo` |
| `dingtalk` | `dingtalk.go` | 钉钉机器人 | 同配置模式 | 直接 HTTP |
| `slack` | `slack.go` | Slack Webhook | `webhook_url` | 直接 HTTP |
| `slack_bot` | `slack_bot.go` | Slack Bot | `token`, `channel_ids` | 直接 HTTP |
| `msteams` | `msteams.go` | Microsoft Teams | `webhook_url` | 直接 HTTP |
| `webhook` | `webhook.go` | 通用 Webhook | `url`, `method`, `headers` | 直接 HTTP |
| `github_at` | `platform.go` | GitHub @评论 | `to`, `owner`, `repo` | 复用 `platforms.PlatformClient` |
| `gitlab_at` | `platform.go` | GitLab @评论 | `to`, `owner`, `repo` | 复用 `platforms.PlatformClient` |
| `gitea_at` | `platform.go` | Gitea @评论 | `to`, `owner`, `repo` | 复用 `platforms.PlatformClient` |

### SMTP 通知器 (`smtp.go:13-19`)
- 支持 `to` 为字符串数组, 可有多位收件人
- 使用 `go-mail` 库发送, 支持认证

### 企业微信 (`wecom.go:28-30`)
- 两种模式: **Webhook 模式**(配置一个或多个 `webhook_urls`)和**应用模式**(配置 `corp_id`, `agent_id`, `secret`)
- Webhook 模式支持可选签名 (`signature_key`)
- 应用模式使用 `GetToken` 获取 access token, 支持 Markdown 消息
- 请求体限制 1MB, 超时 10s, 最多重试 3 次

### Telegram (`telegram.go:16-21`)
- 使用 `telebot` 库, 支持多 `chat_ids`
- 构造函数中 token 为空则返回 `nil`

### 飞书 (`feishu.go:18-25`)
- **Webhook 模式**: 仅需 `webhook_url`, 无 SDK 依赖, 直接 POST JSON
- **App 模式**: 需 `app_id` + `app_secret`, 使用 `larksuite/oapi-sdk-go` 通过 `im/v1` API 发送消息
- 支持多 `chat_ids`

### Discord (`discord.go:13-16`)
- 自动补全 `Bot ` 前缀
- 支持多 `channel_ids`

### Platform @通知器 (`platform.go:13-19`)
- 不是独立通知渠道, 而是通过平台自身的 PR 评论功能 @提及用户
- `Send()` 流程: `ListPRs("open")` → 找到第一个 open PR → `CommentPR()` 发送 @提及
- 通过 `WirePlatformNotifiers()` 注入对应的 `PlatformClient` 实例 (`platform.go:93-112`)

---

## 用户通知偏好

存储于 DB bucket `notification_prefs`。模型定义在 `common/models/notification.go:3-11`:

```go
type NotificationPreferences struct {
    Username           string                 // 用户名
    Enabled            bool                   // 总开关
    EnabledNotifiers   []string               // 启用的通知器类型列表
    EventPrefs         map[string]bool        // 事件级别开关: event_type -> enabled
    DigestMode         string                 // "realtime" | "hourly" | "daily"
    QuietHoursOverride *QuietHoursConfig      // 用户级静默时段覆盖
}
```

### 偏好缓存
`daemon/server/core/notifier.go:96-101`: 30 秒 TTL 缓存, `resetNotifierPrefsCache()` 在偏好更新时清除。

---

## 静默时段 (`common/notifier/quiet_hours.go`)

### QuietHoursConfig 模型 (`common/models/notification.go:14-21`)

```go
type QuietHoursConfig struct {
    Enabled         bool       // 是否启用
    StartTime       string     // 开始时间 "22:00"
    EndTime         string     // 结束时间 "08:00"
    Timezone        string     // 时区, 空=本地时间
    EscalationRole  string     // 升级角色: "admin"|"operator"
    BypassForUrgent []string   // 可绕过静默时段的事件类型列表
}
```

### 时间判断
- `IsQuietHours(cfg)`: 解析 `StartTime`/`EndTime` 为分钟数, 支持跨天 (22:00 - 08:00) (`quiet_hours.go:11-36`)
- 解析格式: `15:04` 或 `15:04:05`

### 紧急绕过
- `IsBypassEvent(cfg, eventType)`: 检查事件类型是否在 `BypassForUrgent` 列表中 (`quiet_hours.go:39-46`)
- 默认绕过类型: `"spam_detected"`, `"sync_failed"` (`quiet_hours.go:89-90`)

### 角色允许列表
`ShouldNotifyDuringQuietHours(cfg, notifierType, isUrgent)`: (`quiet_hours.go:50-69`)

| 角色 | 允许的通知器 |
|------|------------|
| `admin` | smtp, telegram, discord |
| `operator` | smtp, telegram, discord, slack, feishu |

静默时段禁用时, 所有通知通过。紧急事件全部通过。

---

## 失败追踪器 (`common/notifier/failure_tracker.go`)

```go
type FailureTracker struct {
    states    map[string]*notifierFailureState  // notifierType -> 状态
    threshold int                                // 默认 3
    alertFn   func(notifierType string, failures int, lastErr string)
}
```

每个通知器维护连续失败计数 (`consecutiveFailures`):
- `RecordSuccess()`: 清除失败状态, 打印恢复日志
- `RecordFailure()`: 递增计数, 达到 `threshold` (默认 3) 时调用 `alertFn` 发送故障告警
- `alertFn` 在 `InitNotifiers` 中注册, 通过除故障通知器外的所有可用渠道发送 Alert (`daemon/server/core/notifier.go:40-43`)
- `AlertMessage()` 生成标题: `[Fault Alert] Notifier {type} failed {N} consecutive times`

---

## 去重 (`daemon/server/core/notifier.go`)

存储于 DB bucket `notification_dedup`, 5 分钟 TTL (`daemon/server/core/notifier.go:21`):

### 通知去重
`sendNotificationInternal` 中, 当 `eventType != ""` 且 `prID != ""` 时:
1. 调用 `appendToDedupBuffer()` 检查是否已有同一 PR 的待处理通知
2. 5 分钟内: 追加事件到缓冲区, 等待 digest 触发
3. 超时后: `scheduleDigestDispatch()` 触发 `sendDigest()`
4. 单事件直接发送, 多事件合并为摘要格式
5. 发送后 `recordBatchDedup()` 记录去重标记

### Digest 摘要格式
多事件合并时: (`notifier.go:268-279`)

```
📋 PR {prID}: {N} events
  • pr_opened
  • pr_comment ×3
  • pr_merged
```

### 用户偏好过滤
`isNotifierEnabledForAnyUser(notifierType, eventType)`: (`notifier.go:139-171`)
1. 读取所有 `NotificationPreferences`
2. 跳过 `Enabled == false` 的用户
3. 如果 `EnabledNotifiers` 非空, 检查通知器类型是否在列表中
4. 如果 `EventPrefs` 包含该事件且值为 `false`, 跳过
5. 至少有一个用户通过过滤才发送

---

## 通知路由

### 完整调用链

```mermaid
flowchart TD
    A[事件触发] --> B{sendNotificationInternal}
    B --> C[静默时段检测]
    C -->|是静默时段| D{ShouldNotifyDuringQuietHours}
    D -->|不应发送| E[跳过]
    D -->|应发送| F[用户偏好过滤]
    C -->|非静默时段| F
    F -->|无用户启用| G[跳过]
    F -->|有用户启用| H{有 eventType + prID?}
    H -->|是| I[去重缓冲区]
    I -->|5分钟内已有| J[追加到 digest]
    I -->|新事件| K[设置 timer 5min]
    K --> L[超时后 sendDigest]
    L --> M[实际发送]
    H -->|否| M
    M --> N{FailureTracker}
    N -->|成功| O[RecordSuccess]
    N -->|失败| P[RecordFailure]
    P -->|连续>=3次| Q[alertFn 故障告警]
```

### 静默时段 + 失败追踪流程图

```mermaid
flowchart LR
    subgraph 静默时段判断
        A[IsQuietHours] -->|是| B[IsBypassEvent]
        B -->|紧急事件| C[通过]
        B -->|非紧急| D[EscalationRole检查]
        D -->|admin/operator| E[按角色白名单过滤]
        D -->|无角色| F[拦截]
        A -->|否| G[全部通过]
    end

    subgraph 失败追踪
        H[连续失败] --> I{>=3次?}
        I -->|是| J[调用 alertFn]
        I -->|否| K[仅记录 warning]
        J --> L[发送 Fault Alert]
    end
```
