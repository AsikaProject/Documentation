# 通知系统

## 概述

通知系统是 Asika 的核心子系统之一，负责将 PR 事件（打开、合并、评论、审批等）通过多种渠道送达给用户。系统架构采用**通知器抽象接口 + 多实现 + 路由引擎**的模式，支持静默时段、失败追踪、去重合并、用户偏好过滤等高级特性。

### 体系架构图

```mermaid
graph TB
    subgraph 事件源
        A[Webhook 处理器] --> B[事件总线 EventBus]
        C[轮询器 Poller] --> B
    end

    subgraph 通知路由引擎
        B --> D[SendNotificationWithContext]
        D --> E{静默时段检测}
        E -->|是| F{ShouldNotifyDuringQuietHours}
        F -->|跳过| G[忽略该通知器]
        F -->|放行| H[用户偏好过滤]
        E -->|否| H
        H -->|无用户启用| I[跳过]
        H -->|有用户启用| J[去重缓冲区]
        J --> K[发送循环]
    end

    subgraph 通知器
        K --> L1[SMTP]
        K --> L2[WeCom]
        K --> L3[DingTalk]
        K --> L4[Telegram]
        K --> L5[Feishu]
        K --> L6[Discord]
        K --> L7[Slack/SlackBot]
        K --> L8[MS Teams]
        K --> L9[Webhook]
        K --> L10[Platform At]
    end

    subgraph 支撑设施
        K --> M[FailureTracker]
        M -->|连续失败≥3次| N[故障告警]
        O[通知偏好缓存<br/>30s TTL] --> H
        P[notification_dedup<br/>5min TTL] --> J
    end
```

---

## Notifier 接口

定义于 `common/notifier/interface.go:6-9`，是整个通知系统最核心的抽象：

```go
type Notifier interface {
    Type() string
    Send(ctx context.Context, title, body string) error
}
```

接口仅有 2 个方法：

| 方法 | 返回 | 说明 |
|------|------|------|
| `Type()` | `string` | 返回通知器类型标识，如 `"smtp"`, `"wecom"`, `"telegram"` 等。用于路由、偏好匹配、静默时段角色检查时的类型识别 |
| `Send(ctx, title, body)` | `error` | 同步发送通知。`title` 为标题，`body` 为正文。每次调用附加 10 秒超时上下文（`daemon/server/core/notifier.go:85`） |

所有 13 种通知器均实现此接口。构造时通过 `NewXxxNotifier(config map[string]interface{})` 工厂函数创建，返回具体类型指针（同时也实现了 `Notifier` 接口）。

---

## 13 种通知器详解

### SMTP 通知器 — `common/notifier/smtp.go`

**文件**: `smtp.go:13-85`（73 行）

**依赖库**: `github.com/wneessen/go-mail`（第 9 行）

SMTP 通知器通过邮件服务器发送通知，是最传统也最通用的通知渠道。

#### 结构体定义 (`smtp.go:13-19`)

```go
type SMTPNotifier struct {
    host     string
    port     int
    username string
    password string
    to       []string  // 多收件人
}
```

#### 构造过程 (`smtp.go:22-45`)

`NewSMTPNotifier` 从 `config` map 中提取以下键：

| 配置键 | 类型 | 必填 | 说明 |
|--------|------|------|------|
| `host` | `string` | 是 | SMTP 服务器地址 |
| `port` | `float64` | 是 | 端口号（来自 JSON 解析自动转为 float64） |
| `username` | `string` | 是 | 认证用户名 |
| `password` | `string` | 是 | 认证密码 |
| `to` | `[]interface{}` | 是 | 收件人地址数组 |

`to` 字段的处理值得注意：从 JSON 解析后得到 `[]interface{}`，需要逐个断言为 `string`。如果列表中混有非字符串类型，则会被静默跳过。这意味着配置中的收件人列表需要全部为有效邮箱字符串。

#### 发送流程 (`smtp.go:53-85`)

```mermaid
sequenceDiagram
    participant C as sendNotificationInternal
    participant S as SMTPNotifier.Send()
    participant M as go-mail Client
    participant T as SMTP Server

    C->>S: Send(ctx, title, body)
    S->>S: 检查 to 是否为空
    alt 无收件人
        S-->>C: error: no recipients configured
    end
    S->>M: mail.NewClient(host, port, SMTPAuthPlain, username, password)
    M-->>S: client
    S->>M: msg.From(username)
    S->>M: msg.To(addresses...)
    S->>M: msg.Subject(title)
    S->>M: msg.SetBodyString("text/plain", body)
    S->>M: client.DialAndSend(msg)
    alt 发送成功
        M-->>S: nil
        S->>S: slog.Info "email sent"
        S-->>C: nil
    else 发送失败
        M-->>S: error
        S->>S: slog.Error "failed to send email"
        S-->>C: error
    end
```

关键细节：

- **认证方式**: 固定使用 `mail.SMTPAuthPlain`（PLAIN 认证），通过 `mail.WithSMTPAuth(mail.SMTPAuthPlain)` 设置（第 58 行）
- **发件人**: 发件人地址固定为 `username`（第 65 行）
- **内容类型**: 固定 `"text/plain"`，不支持 HTML 邮件（第 76 行）
- **地址复制**: 收件人列表通过 `copy` 复制，避免外部修改影响（第 70 行）
- **仅同步发送**: 没有重试机制，一次 `DialAndSend` 失败即返回错误

---

### 企业微信 (WeCom) — `common/notifier/wecom.go`

**文件**: `wecom.go:1-567`（567 行，最复杂的通知器）

**依赖**: 无 SDK，直接 HTTP

#### 双模式架构

WeCom 通知器是代码量最大（567 行）、功能最丰富的通知器，支持**两种完全不同的发送模式**：

```mermaid
graph TB
    subgraph WeCom 通知器
        direction TB
        A[WeComNotifier] --> B{配置检测}
        B -->|有 webhook_urls| C[Webhook 模式]
        B -->|有 corp_id + corp_secret| D[App 模式]
    end

    subgraph Webhook 模式
        C --> C1[POST 到机器人 Webhook URL]
        C1 --> C2[支持多个 URL]
        C1 --> C3[可选 webhook_secret 签名]
        C1 --> C4[支持 @提及用户/手机号]
    end

    subgraph App 模式
        D --> D1[getAccessToken 获取令牌]
        D1 --> D2[令牌缓存 + 过期刷新]
        D2 --> D3[POST 到 cgi-bin/message/send]
        D3 --> D4[支持 to_user/to_party/to_tag 目标]
    end

    subgraph 共同特性
        C4 --> E[3 种消息类型]
        D4 --> E
        E --> E1[markdown - 默认]
        E --> E2[textcard - 卡片]
        E --> E3[text - 纯文本]
    end

    subgraph 容错
        F[重试机制 3 次] --> G[指数退避]
        G --> H[令牌过期自动刷新]
    end
```

#### 结构体定义 (`wecom.go:32-54`)

```go
type WeComNotifier struct {
    // Webhook 模式
    webhookURLs      []string   // 支持多个 webhook URL
    webhookSecret    string     // 可选签名密钥
    mentionedList    []string   // @用户列表
    mentionedMobiles []string   // @手机号列表

    // App 模式
    corpID      string
    corpSecret  string
    agentID     int64
    toUsers     []string   // 目标用户
    toParties   []string   // 目标部门
    toTags      []string   // 目标标签
    tokenMu     sync.Mutex  // 令牌锁
    accessToken string      // 缓存令牌
    tokenExpiry time.Time   // 令牌过期时间

    // 消息格式
    msgType string  // "markdown"(默认) | "textcard" | "text"

    httpClient *http.Client
}
```

#### 构造过程 (`wecom.go:57-145`)

配置键对照表：

| 配置键 | 类型 | 模式 | 说明 |
|--------|------|------|------|
| `webhook_url` | `string` | Webhook | 单个 Webhook URL（向后兼容） |
| `webhook_urls` | `[]interface{}` | Webhook | 多个 Webhook URL |
| `webhook_secret` | `string` | Webhook | 可选的签名密钥 |
| `mentioned_list` | `[]interface{}` | Webhook | @的用户列表 |
| `mentioned_mobile_list` | `[]interface{}` | Webhook | @的手机号列表 |
| `corp_id` | `string` | App | 企业 ID |
| `corp_secret` | `string` | App | 应用 Secret |
| `agent_id` | `float64` | App | 应用 Agent ID |
| `to_user` | `[]interface{}` | App | 目标用户 |
| `to_party` | `[]interface{}` | App | 目标部门 |
| `to_tag` | `[]interface{}` | App | 目标标签 |
| `msg_type` | `string` | 共用 | 消息类型，默认 `"markdown"` |

注意：如果配置了 `corp_id` 但没有 `corp_secret` 或 `agent_id`，会降级为仅 Webhook 模式并打印警告（第 139-142 行）。

#### Send 方法分发逻辑 (`wecom.go:153-187`)

```mermaid
flowchart TD
    A[Send 入口] --> B{有 webhook URLs?}
    B -->|有| C[遍历所有 URL]
    C --> D[sendViaWebhook]
    D --> E{成功?}
    E -->|是| F[sent = true]
    E -->|否| G[记录错误, 继续]
    G --> C

    B -->|无| H{有 corp_id?}
    F --> H
    H -->|有| I[sendViaApp]
    H -->|无| J[错误: 无目标]

    I --> K{成功?}
    K -->|是| L[sent = true]
    K -->|否| M[记录错误]

    F --> N{sent || lastErr?}
    L --> N
    N -->|sent = true| O[return nil]
    N -->|全部失败| P[return lastErr]
```

#### 消息类型构建 (`wecom.go:268-307`)

三种消息类型通过 `buildPayload` 方法构建：

**markdown（默认）**:
```json
{
    "msgtype": "markdown",
    "markdown": {
        "content": "## 标题\n\n正文",
        "mentioned_list": ["user1"],
        "mentioned_mobile_list": ["138xxxx"]
    }
}
```

**textcard**:
```json
{
    "msgtype": "textcard",
    "textcard": {
        "title": "标题",
        "description": "正文",
        "url": "",
        "btntxt": "View Details"
    }
}
```

**text**:
```json
{
    "msgtype": "text",
    "text": {
        "content": "标题\n\n正文",
        "mentioned_list": ["user1"]
    }
}
```

#### Webhook 发送重试 (`wecom.go:197-230`)

Webhook 模式使用**最多 3 次重试 + 指数退避**：

```go
for attempt := 0; attempt <= wecomMaxRetries; attempt++ {
    if attempt > 0 {
        backoff := time.Duration(math.Pow(2, float64(attempt-1))) * time.Second
        // 退避时间: 第1次重试=1s, 第2次=2s, 第3次=4s
    }
    err := n.doRequest(ctx, url, data)
    if err == nil { return nil }
    lastErr = err
}
```

`doRequest` 方法（第 233-265 行）会解析 WeCom 的 JSON 响应，检查 `errcode` 字段。即使 HTTP 状态码是 200，如果 `errcode != 0` 也会视为错误（第 260 行）。

#### App 模式令牌管理 (`wecom.go:444-485`)

```mermaid
sequenceDiagram
    participant N as WeComNotifier
    participant W as 企业微信 API

    N->>N: getAccessToken()
    N->>N: 加锁 tokenMu
    N->>N: 检查 accessToken 是否为空且未过期
    alt 缓存有效
        N-->>N: 返回缓存令牌
    else 缓存无效
        N->>W: GET /gettoken?corpid=xxx&corpsecret=yyy
        W-->>N: {access_token, expires_in}
        N->>N: 设置 tokenExpiry = now + expires_in - 60s
        N->>N: 缓存令牌
    end
    N->>N: 解锁
```

关键设计：过期时间提前 60 秒刷新（第 482 行 `time.Duration(result.ExpiresIn-60) * time.Second`），避免边缘情况下的令牌失效。

App 模式还有**令牌过期自动恢复**机制（第 396-403 行）：当 API 返回 `40014`（token 无效）、`42001`（token 过期）或 `40001`（签名错误）时，自动清除缓存并重新获取令牌后重试。

#### SendPR 方法 (`wecom.go:190-194`)

专门为 PR 通知优化的方法，调用 `formatPRBody`（第 535-559 行）生成带 emoji 状态的格式化工单信息，支持 `open`（🟢）、`closed`（🔴）、`merged`（🟣）、`spam`（⚠️）四种状态。

---

### 钉钉 (DingTalk) — `common/notifier/dingtalk.go`

**文件**: `dingtalk.go:1-219`

**依赖**: 无 SDK，直接 HTTP

钉钉通知器通过**自定义机器人 Webhook** 发送通知，支持可选的 HMAC-SHA256 签名。

#### 结构体定义 (`dingtalk.go:28-36`)

```go
type DingTalkNotifier struct {
    webhookURL string
    secret     string       // 可选，用于签名
    atMobiles  []string     // @的手机号
    atAll      bool         // 是否@所有人
    msgType    string       // "text"(默认) | "markdown" | "link" | "actionCard"
    httpClient *http.Client
}
```

#### 签名机制 (`dingtalk.go:206-219`)

钉钉的签名是 5 种通知器中最复杂的 URL 签名方案之一：

```go
func (n *DingTalkNotifier) signURL(baseURL string) string {
    timestamp := fmt.Sprintf("%d", time.Now().UnixMilli())
    stringToSign := timestamp + "\n" + n.secret  // 注意是 \n 不是 & 或其他
    mac := hmac.New(sha256.New, []byte(n.secret))
    mac.Write([]byte(stringToSign))
    sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
    return fmt.Sprintf("%s&timestamp=%s&sign=%s", baseURL, timestamp, url.QueryEscape(sign))
}
```

签名流程：
1. 获取当前毫秒级时间戳
2. 拼接 `timestamp + "\n" + secret`
3. HMAC-SHA256 计算
4. Base64 编码
5. 追加到 Webhook URL 的 query 参数

注意：钉钉对签名中的 `sign` 参数需要 URL 编码（`url.QueryEscape`），否则特殊字符可能导致签名验证失败。

#### 消息类型 (`dingtalk.go:150-203`)

| 消息类型 | 结构 | 用途 |
|---------|------|------|
| `text`（默认） | `{"text":{"content":"..."}, "at":{"atMobiles":[], "isAtAll":false}}` | 纯文本通知 |
| `markdown` | `{"markdown":{"title":"...", "text":"## 标题\n\n正文"}}` | 富文本通知 |
| `link` | `{"link":{"title":"...", "text":"...", "picURL":"", "messageURL":""}}` | 带链接的消息 |
| `actionCard` | `{"actionCard":{"title":"...", "text":"...", "btnOrientation":"0", "singleTitle":"View Details"}}` | 可点击跳转的卡片 |
| `feedCard` | `{"feedCard":{"links":[{"title":"...", "messageURL":"", "picURL":""}]}}` | 多图文消息 |

其中 `actionCard` 的 `btnOrientation` 固定为 `"0"`（竖向排列），`singleTitle` 固定为 `"View Details"`。

所有消息类型都自动附加 `at` 字段（第 155-159 行），除非 `atMobiles` 和 `atAll` 均为空。

#### 发送流程

钉钉使用与 WeCom 类似的重试模式——最多 3 次尝试，2 的幂次退避（第 93-113 行）。和 WeCom 一样，也会解析 JSON 响应中的 `errcode` 字段（第 135-144 行），判断业务层面的成功与否。

---

### Telegram — `common/notifier/telegram.go`

**文件**: `telegram.go:1-210`

**依赖库**: `gopkg.in/telebot.v3`

#### 双模式架构

```mermaid
flowchart LR
    A[TelegramNotifier] --> B{httpToken 是否为空?}
    B -->|为空| C[SDK 模式]
    B -->|非空| D[HTTP 模式]

    subgraph SDK 模式
        C --> C1[telebot.NewBot]
        C1 --> C2[bot.Send 方法]
        C2 --> C3[支持 ParseMode]
    end

    subgraph HTTP 模式
        D --> D1[POST 到 api.telegram.org]
        D1 --> D2[原生 HTTP 客户端]
        D2 --> D3[JSON 序列化]
    end

    subgraph 共同
        C3 --> E[Markdown 转义]
        D3 --> E
        E --> F[19 个转义字符]
        F --> G[多 chatID 遍历]
    end
```

#### 结构体定义 (`telegram.go:16-21`)

```go
type TelegramNotifier struct {
    bot        *telebot.Bot   // SDK 模式下的 bot 实例
    chatIDs    []string       // 目标聊天/频道 ID 列表
    httpToken  string         // HTTP 模式的 token
    httpAPIURL string          // API 基础 URL，固定 https://api.telegram.org
}
```

#### 构造模式选择 (`telegram.go:24-72`)

初始化逻辑判断使用哪种模式：

1. 首先检查 `webhook_url` 配置中是否有有效的 URL——有则启用 HTTP 模式
2. 其次检查 `http_token` 是否非空——有则启用 HTTP 模式
3. 如果两者均无，使用 telebot SDK 模式
4. SDK 模式使用 `LongPoller{Timeout: 10}`（第 50 行），超时 10 秒的长轮询

#### Markdown 转义 (`telegram.go:204-210`)

Telegram 的 Markdown 解析器对特殊字符敏感，需要转义。`mdEscape` 函数处理**19 个特殊字符**：

```go
escapeChars := []string{"_", "*", "[", "]", "(", ")", "~", "`", ">", "#", "+", "-", "=", "|", "{", "}", ".", "!"}
```

每个字符前加反斜杠转义。注意：这是**覆盖所有 19 个字符**，而不是选择性转义。这在包含代码片段或 URL 的通知正文中可能导致多余转义，但保证了不会因未转义字符导致发送失败。

#### HTTP 模式发送 (`telegram.go:133-180`)

HTTP 模式直接调用 Telegram Bot API 的 `sendMessage` 端点：

```http
POST /bot{token}/sendMessage
Content-Type: application/json

{
    "chat_id": "@channel_or_numeric_id",
    "text": "*转义后的标题*\n\n转义后的正文",
    "parse_mode": "Markdown"
}
```

#### Recipient 解析 (`telegram.go:183-201`)

`resolveRecipient` 支持两种格式的聊天 ID：

- **频道/群组用户名**: 以 `@` 开头，如 `@my_channel` → `telebot.Chat{Username: "my_channel"}`
- **数字 ID**: 纯数字字符串 → `telebot.Chat{ID: int64}`

其他格式（空字符串、非法格式）返回 `nil`，发送时跳过该 ID。

---

### 飞书 (Feishu/Lark) — `common/notifier/feishu.go`

**文件**: `feishu.go:1-214`

**依赖库**: `github.com/larksuite/oapi-sdk-go/v3`

#### 双模式架构

```mermaid
flowchart LR
    A[FeishuNotifier] --> B{有 app_id + app_secret?}
    B -->|是| C[App 模式]
    B -->|否| D[Webhook 模式]

    subgraph Webhook 模式
        D --> D1[POST 交互式卡片 JSON]
        D1 --> D2[msg_type=interactive]
    end

    subgraph App 模式
        C --> C1[创建 lark.Client]
        C1 --> C2[larkim.Message.Create]
        C2 --> C3[支持多种 receive_id_type]
        C3 --> C4[chat_id / open_id / user_id / email]
    end
```

#### 结构体定义 (`feishu.go:18-25`)

```go
type FeishuNotifier struct {
    webhookURL    string
    appID         string
    appSecret     string
    chatIDs       []string
    client        *lark.Client
    receiveIDType string  // 默认 "chat_id"
}
```

#### Webhook 模式 (`feishu.go:89-122`)

Webhook 模式使用**交互式卡片（interactive card）**格式：

```json
{
    "msg_type": "interactive",
    "card": {
        "header": {
            "title": {"tag": "plain_text", "content": "通知标题"},
            "template": "blue"
        },
        "elements": [
            {
                "tag": "div",
                "text": {"tag": "lark_md", "content": "通知正文"}
            }
        ]
    }
}
```

卡片带有蓝色主题色（`"template": "blue"`，第 189 行），正文支持 Lark Markdown 格式。

#### App 模式 (`feishu.go:125-179`)

App 模式使用 larksuite SDK 的 `Im.Message.Create` API：

```go
n.client.Im.Message.Create(ctx, larkim.NewCreateMessageReqBuilder().
    ReceiveIdType(receiveIDType).
    Body(larkim.NewCreateMessageReqBodyBuilder().
        MsgType(larkim.MsgTypeText).
        ReceiveId(receiveID).
        Content(content).
        Build()).
    Build())
```

支持四种接收者 ID 类型（第 134-144 行）：

| 配置值 | SDK 常量 | 说明 |
|--------|---------|------|
| `"chat_id"`（默认） | `larkim.ReceiveIdTypeChatId` | 群聊 ID |
| `"open_id"` | `larkim.ReceiveIdTypeOpenId` | 用户 Open ID |
| `"user_id"` | `larkim.ReceiveIdTypeUserId` | 用户 User ID |
| `"email"` | `larkim.ReceiveIdTypeEmail` | 用户邮箱 |

正文内容中转义了 `\`、`"` 和 `\n` 三种字符（`feishu.go:209-214`），确保 JSON 格式的正确性。

---

### Discord — `common/notifier/discord.go`

**文件**: `discord.go:1-101`

**依赖库**: `github.com/bwmarrin/discordgo`

#### 结构体定义 (`discord.go:13-16`)

```go
type DiscordNotifier struct {
    session    *discordgo.Session
    channelIDs []string
}
```

#### 连接管理

Discord 是少数需要**持久 WebSocket 连接**的通知器。初始化时（`discord.go:30-55`）：

1. 从配置中读取 `token`
2. 自动补全 `"Bot "` 前缀（第 26-28 行）——如果用户写的 token 没有 Bot 前缀，代码自动添加
3. 创建 `discordgo.New(token)` 会话
4. 调用 `session.Open()` 打开 WebSocket 连接（第 50 行）

注意：`Open()` 是同步调用，会阻塞直到连接建立完成。如果连接失败（如网络问题或 token 无效），构造函数返回 `nil`。

#### 发送流程 (`discord.go:69-94`)

```go
message := fmt.Sprintf("**%s**\n\n%s", title, body)
```

Discord 支持 Markdown 语法，所以使用 `**标题**` 加粗标题。发送时遍历所有 `channelIDs`，逐个调用 `session.ChannelMessageSend`：

```go
for _, channelID := range n.channelIDs {
    _, err := n.session.ChannelMessageSend(channelID, message)
}
```

部分失败不会中断整体流程，但会记录最后一个错误，如果所有渠道都失败则返回该错误。

#### 清理 (`discord.go:97-101`)

```go
func (n *DiscordNotifier) Close() {
    if n.session != nil {
        n.session.Close()
    }
}
```

提供 `Close()` 方法用于关闭 WebSocket 连接。注意：其他通知器大多不需要清理，Discord 的持久连接使其成为少数需要显式关闭的例外。

---

### Slack — `common/notifier/slack.go`

**文件**: `slack.go:1-100`

**依赖**: 无 SDK，纯 HTTP

Slack 通知器使用**Incoming Webhook** 格式，是最简单的通知器之一。

#### 结构体定义 (`slack.go:14-20`)

```go
type SlackNotifier struct {
    webhookURL string
    channel    string    // 可选，覆盖默认频道
    username   string    // 可选，默认 "Asika"
    iconEmoji  string    // 可选，默认 ":robot_face:"
    client     *http.Client
}
```

#### 默认值 (`slack.go:37-43`)

| 配置键 | 默认值 | 说明 |
|--------|--------|------|
| `username` | `"Asika"` | Bot 显示名称 |
| `icon_emoji` | `:robot_face:` | Bot 头像 emoji |
| `channel` | 空（使用 Webhook 默认频道） | 可覆盖，如 `"#deployments"` |

#### 发送格式 (`slack.go:68-75`)

```json
{
    "text": "*Title*\n\nBody",
    "username": "Asika",
    "icon_emoji": ":robot_face:",
    "channel": "#deployments"
}
```

Slack Webhook 的 `text` 字段支持简单的 Markdown 样式（`*bold*`、`_italic_` 等），HTTP 超时固定 10 秒。

---

### Slack Bot — `common/notifier/slack_bot.go`

**文件**: `slack_bot.go:1-59`

**依赖库**: `github.com/slack-go/slack`

与 Slack Webhook 不同，Slack Bot 使用 **Bot API**（`chat.postMessage`），使用 Bot User OAuth Token（`xoxb-*`）。

#### 结构体定义 (`slack_bot.go:12-15`)

```go
type SlackBotNotifier struct {
    client    *slack.Client
    channelID string
}
```

#### 发送 (`slack_bot.go:42-59`)

```go
n.client.PostMessageContext(ctx, n.channelID,
    slack.MsgOptionText("*Title*\n\nBody", false))
```

`MsgOptionText` 的第二个参数 `false` 表示不自动转义 Markdown，允许标题使用 `**bold**` 格式。

---

### MS Teams — `common/notifier/msteams.go`

**文件**: `msteams.go:1-84`

**依赖**: 无 SDK，纯 HTTP

#### 结构体定义 (`msteams.go:19-22`)

```go
type MSTeamsNotifier struct {
    webhookURL string
    client     *http.Client
}
```

#### 消息格式 (`msteams.go:53-59`)

Microsoft Teams 使用**MessageCard** 格式（微软的 Connector Card 标准）：

```json
{
    "@type": "MessageCard",
    "@context": "http://schema.org/extensions",
    "title": "通知标题",
    "text": "通知正文",
    "themeColor": "0076D7"
}
```

- `themeColor` 固定为蓝色 `0076D7`（默认主题色）
- 简单的 title + text 布局
- 不支持 Markdown（Teams 的 Connector Card 仅支持基本 HTML 子集）

---

### Webhook (出站) — `common/notifier/webhook.go`

**文件**: `webhook.go:1-85`

**依赖**: 无 SDK，纯 HTTP

此 Webhook 是**出站通知器**，向外部系统发送 HTTP POST 请求。不要与入站 Webhook 处理管道混淆。

#### 结构体定义 (`webhook.go:22-26`)

```go
type WebhookNotifier struct {
    url    string
    secret string    // 可选，HMAC-SHA256 签名密钥
    client *http.Client
}
```

#### 签名机制 (`webhook.go:67-71`)

```go
if n.secret != "" {
    sign := hmac.New(sha256.New, []byte(n.secret))
    sign.Write(data)
    req.Header.Set("X-Asika-Signature", "sha256="+hex.EncodeToString(sign.Sum(nil)))
}
```

当配置了 `secret` 时，发送的每个请求都携带 `X-Asika-Signature` 头。签名方式：
1. 对完整的 JSON 请求体进行 HMAC-SHA256 计算
2. 结果用 `"sha256="` 前缀 + hex 编码
3. 设置在 HTTP Header 中

接收方可以用同样的密钥验证签名的完整性。

#### 载荷格式 (`webhook.go:51-55`)

```json
{
    "title": "通知标题",
    "body": "通知正文",
    "timestamp": "2025-01-01T12:00:00Z"
}
```

包含 `timestamp` 字段，使用 UTC RFC3339 格式。

---

### Platform @通知器 — `common/notifier/platform.go`

**文件**: `platform.go:1-160`

**依赖**: 复用 `platforms.PlatformClient`

Platform @通知器不通过外部平台发送消息，而是在**平台自身的 PR 评论区发布 @提及**。

#### 结构体定义 (`platform.go:13-19`)

```go
type PlatformNotifier struct {
    platform string                   // "github" | "gitlab" | "gitea"
    to       []string                 // 要 @ 的用户列表
    client   platforms.PlatformClient  // 由 WirePlatformNotifiers 注入
    owner    string
    repo     string
}
```

#### 三种平台的 @通知器

| 通知器类型 | 工厂函数 | 配置前缀 |
|-----------|---------|---------|
| `github_at` | `NewGitHubAtNotifier` | `github_at` |
| `gitlab_at` | `NewGitLabAtNotifier` | `gitlab_at` |
| `gitea_at` | `NewGiteaAtNotifier` | `gitea_at` |

#### WirePlatformNotifiers (`platform.go:93-112`)

```mermaid
sequenceDiagram
    participant I as InitNotifiers
    participant W as WirePlatformNotifiers
    participant P as PlatformNotifier
    participant C as PlatformClient map

    I->>W: 传入所有通知器列表 + 平台客户端 map
    loop 遍历每个通知器
        W->>W: 类型断言为 *PlatformNotifier
        alt 不是 PlatformNotifier
            W->>W: 跳过
        else 是 PlatformNotifier
            W->>W: 根据 pn.platform 确定平台类型
            W->>C: 从 map 查找对应客户端
            alt 找到客户端
                C-->>W: client
                W->>P: pn.SetClient(client)
            end
        end
    end
```

#### 发送流程 (`platform.go:120-160`)

```mermaid
flowchart TD
    A[Send] --> B{client 已设置?}
    B -->|否| C[error: no client]
    B -->|是| D{to 列表非空?}
    D -->|否| E[error: no users]
    D -->|是| F[构建 @提及正文]
    F --> G[client.ListPRs(open)]
    G -->|失败| H[slog.Warn + 仅日志]
    G -->|成功| I{有 open PR?}
    I -->|有| J[client.CommentPR]
    J -->|成功| K[slog.Info]
    J -->|失败| L[return error]
    I -->|无| M[仅日志]
```

提及格式：`@user1 @user2 ...`，附加在通知正文末尾（第 135 行）。

---

## 用户通知偏好

### 存储模型 (`common/models/notification.go:4-11`)

通知偏好存储于 DB bucket `notification_prefs`，键为 `{username}`：

```go
type NotificationPreferences struct {
    Username           string            `json:"username"`
    Enabled            bool              `json:"enabled"`
    EnabledNotifiers   []string          `json:"enabled_notifiers"`
    EventPrefs         map[string]bool   `json:"event_prefs"`
    DigestMode         string            `json:"digest_mode"`
    QuietHoursOverride *QuietHoursConfig `json:"quiet_hours_override,omitempty"`
}
```

### 字段详解

| 字段 | 类型 | 说明 |
|------|------|------|
| `Enabled` | `bool` | 总开关。`false` 时跳过该用户的所有通知 |
| `EnabledNotifiers` | `[]string` | 通知器白名单。如 `["smtp", "telegram"]`。为空时允许所有通知器 |
| `EventPrefs` | `map[string]bool` | 事件级别开关。如 `{"pr_opened": true, "pr_closed": false}`。未列出的事件默认允许 |
| `DigestMode` | `string` | `"realtime"` / `"hourly"` / `"daily"`。控制通知汇总时机 |
| `QuietHoursOverride` | `*QuietHoursConfig` | 用户级静默时段，覆盖全局配置 |

### 偏好缓存 (`daemon/server/core/notifier.go:96-101`)

```go
var (
    notifierPrefsCache     []models.NotificationPreferences
    notifierPrefsCacheTime time.Time
    notifierPrefsCacheMu   sync.RWMutex
    notifierPrefsCacheTTL  = 30 * time.Second
)
```

- 缓存 TTL 30 秒
- `cachedNotificationPrefs()` 每次读取时检查缓存是否有效
- `resetNotifierPrefsCache()` 在用户更新偏好时由 API 处理器调用（通过 `SetResetPrefsCacheFunc`）
- 使用 `RWMutex` 支持并发读

### 管理 API

```mermaid
flowchart LR
    A[GET /api/v1/users/:username/notifications] --> B[读取 notification_prefs bucket]
    C[PUT /api/v1/users/:username/notifications] --> D[更新并写回 bucket]
    D --> E[resetNotifierPrefsCache]
    F[GET /notifications] --> G[WebUI 偏好设置页面]
```

---

## 静默时段

### 全局配置 (`common/models/notification.go:14-21`)

```go
type QuietHoursConfig struct {
    Enabled         bool     // 是否启用
    StartTime       string   // 例如 "22:00"
    EndTime         string   // 例如 "08:00"
    Timezone        string   // 例如 "Asia/Shanghai"，空=本地时区
    EscalationRole  string   // "admin" | "operator"
    BypassForUrgent []string // 可绕过的事件类型列表
}
```

默认配置 (`quiet_hours.go:82-91`)：

| 字段 | 默认值 |
|------|--------|
| `Enabled` | `false`（默认关闭） |
| `StartTime` | `"22:00"` |
| `EndTime` | `"08:00"` |
| `Timezone` | `""`（本地时区） |
| `EscalationRole` | `"admin"` |
| `BypassForUrgent` | `["spam_detected", "sync_failed"]` |

### 时间判断算法 (`quiet_hours.go:11-36`)

```mermaid
flowchart TD
    A[IsQuietHours] --> B{Enabled?}
    B -->|否| C[return false]
    B -->|是| D{StartTime 和 EndTime 非空?}
    D -->|否| E[return false]
    D -->|是| F[解析时区]
    F --> G[获取当前时间的分钟数]
    G --> H[startMinutes < endMinutes?]
    H -->|是 - 同天范围| I[currentMin >= startMin && currentMin < endMin]
    H -->|否 - 跨夜范围| J[currentMin >= startMin \|\| currentMin < endMin]
    I --> K[return 结果]
    J --> K
```

**跨夜支持**：当 `startMinutes > endMinutes`（如 22:00→08:00）时，使用 `currentMinutes >= startMinutes OR currentMinutes < endMinutes` 逻辑，即当前时间在 22:00~23:59 或 00:00~08:00 范围内。

### 紧急绕过 (`quiet_hours.go:39-46`)

```go
func IsBypassEvent(cfg *models.Config, eventType string) bool {
    for _, b := range cfg.QuietHours.BypassForUrgent {
        if b == eventType {
            return true
        }
    }
    return false
}
```

默认的绕过事件类型：`"spam_detected"` 和 `"sync_failed"`。这些事件即使在静默时段也会发送通知。

### 角色允许列表 (`quiet_hours.go:50-69`)

```go
func ShouldNotifyDuringQuietHours(cfg *models.Config, notifierType string, isUrgent bool) bool {
    if !IsQuietHours(cfg) { return true }  // 非静默时段全放行
    if isUrgent || IsBypassEvent(cfg, "") { return true }  // 紧急事件全放行
    role := cfg.QuietHours.EscalationRole
    // 按角色过滤通知器类型
}
```

| 角色 | 允许的通知器类型 |
|------|----------------|
| `admin` | `smtp`, `telegram`, `discord` |
| `operator` | `smtp`, `telegram`, `discord`, `slack`, `feishu` |

### 静默时段完整判断流程

```mermaid
flowchart TD
    A[sendNotificationInternal] --> B{IsQuietHours}
    B -->|否| C[所有通知器正常发送]
    B -->|是| D[遍历每个通知器]
    D --> E{ShouldNotifyDuringQuietHours}
    E --> F[检查 isUrgent]
    F -->|紧急| G[放行]
    F -->|非紧急| H[检查 EscalationRole]
    H -->|无角色| I[拦截]
    H -->|admin| J{notifierType in<br/>smtp/telegram/discord?}
    J -->|是| G
    J -->|否| I
    H -->|operator| K{notifierType in<br/>smtp/telegram/discord/<br/>slack/feishu?}
    K -->|是| G
    K -->|否| I
```

---

## 失败追踪器

### 结构 (`common/notifier/failure_tracker.go:11-24`)

```go
type notifierFailureState struct {
    consecutiveFailures int
    lastError           string
    alerted             bool
}

type FailureTracker struct {
    mu        sync.Mutex
    states    map[string]*notifierFailureState
    threshold int                                         // 默认 3
    alertFn   func(notifierType string, failures int, lastErr string)
}
```

### 核心方法

#### RecordSuccess (`failure_tracker.go:37-47`)

```go
func (ft *FailureTracker) RecordSuccess(notifierType string) {
    ft.mu.Lock()
    defer ft.mu.Unlock()
    if state, exists := ft.states[notifierType]; exists {
        if state.consecutiveFailures > 0 || state.alerted {
            slog.Info("notifier recovered", "type", notifierType,
                "previous_failures", state.consecutiveFailures)
        }
        delete(ft.states, notifierType)  // 完全清除状态
    }
}
```

成功时彻底清除该通知器的失败状态，打印恢复日志。

#### RecordFailure (`failure_tracker.go:51-75`)

```go
func (ft *FailureTracker) RecordFailure(notifierType string, err error) bool {
    state.consecutiveFailures++
    state.lastError = err.Error()
    if state.consecutiveFailures >= ft.threshold && !state.alerted {
        state.alerted = true
        slog.Error("notifier failure threshold reached", ...)
        ft.alertFn(notifierType, state.consecutiveFailures, state.lastError)
        return true  // 返回 true 表示触发了告警
    }
    slog.Warn("notifier send failed", ...)
    return false
}
```

### 告警注册 (`daemon/server/core/notifier.go:40-43`)

```go
failureTracker = notifier.NewFailureTracker(func(notifierType string, failures int, lastErr string) {
    title, body := notifier.AlertMessage(notifierType, failures, lastErr)
    sendAlert(title, body, notifierType)
})
```

`sendAlert`（第 349-360 行）**排除故障通知器自身**，通过其他所有可用渠道发送告警。例如 SMTP 通知器连续失败 3 次后，会通过 Telegram、Discord 等其他通知器发出故障告警。

### AlertMessage (`failure_tracker.go:108-112`)

生成故障告警的标题和正文：

| 字段 | 内容 |
|------|------|
| 标题 | `[Fault Alert] Notifier {type} failed {N} consecutive times` |
| 正文 | 包含通知器类型、连续失败次数、最后一次错误信息 |

### Status (`failure_tracker.go:85-98`)

```go
func (ft *FailureTracker) Status() map[string]FailureStatus {
    // 返回所有通知器的当前状态
}
```

### 失败追踪流程

```mermaid
flowchart TD
    A[通知发送完成] --> B{error == nil?}
    B -->|成功| C[RecordSuccess]
    C --> D[清除失败状态]
    B -->|失败| E[RecordFailure]
    E --> F[consecutiveFailures++]
    F --> G{>= threshold(3)?}
    G -->|否| H[仅打印 Warning]
    G -->|是| I{alerted 标记?}
    I -->|已告警| H
    I -->|未告警| J[设置 alerted=true]
    J --> K[调用 alertFn]
    K --> L[sendAlert(排除故障通知器)]
    L --> M[通过其他通知器发送<br/>Fault Alert 告警]
```

---

## 去重机制

### 通知去重 (`daemon/server/core/notifier.go`)

通知去重使用 DB bucket `notification_dedup`（`common/db/buckets.go:21`），5 分钟 TTL。

#### 去重键格式

```go
func dedupBufferKey(prID, notifierType string) string {
    return fmt.Sprintf("%s:%s", prID, notifierType)
}
```

格式：`{prID}:{notifierType}`。例如 `"pr_123:telegram"`。

#### appendToDedupBuffer (`notifier.go:192-227`)

```mermaid
flowchart TD
    A[appendToDedupBuffer<br/>eventType, prID, notifierType] --> B[key = prID:notifierType]
    B --> C[从 DB 读取现有 dedup entry]
    C --> D{存在且未发送?}
    D -->|是| E{entry.FirstSeen 在 dedupWindow 内?}
    E -->|是| F[追加 eventType/title]
    F --> G[更新 LastSeen]
    G --> H{len(events)==1?}
    H -->|是| I[scheduleDigestDispatch<br/>设置 5min timer]
    I --> J[return buffered=true]
    H -->|否| J
    E -->|超时| K[创建新 entry]
    D -->|否| K
    K --> L[写入 DB]
    L --> M[scheduleDigestDispatch]
    M --> N[return entry, false]
```

#### scheduleDigestDispatch (`notifier.go:229-253`)

```go
func scheduleDigestDispatch(key string, entry dedupEntry) {
    if t, exists := dedupTimers[key]; exists {
        t.Stop()  // 重置定时器
    }
    dedupTimers[key] = time.AfterFunc(dedupWindow, func() {
        // 5 分钟后触发
        data, _ := db.GetNotificationDedup(key)
        if !e.Dispatched {
            e.Dispatched = true
            db.PutNotificationDedup(key, mustMarshal(e))
            n := findNotifier(e.Notifier)
            sendDigest(context.Background(), e.Notifier, n, &e)
        }
    })
}
```

#### sendDigest (`notifier.go:255-290`)

```go
func sendDigest(ctx context.Context, notifierType string, n notifier.Notifier, entry *dedupEntry) {
    if len(entry.Events) <= 1 {
        // 单事件：直接发送
        n.Send(sendCtx, entry.Titles[0], "")
        return
    }
    // 多事件：合并为摘要
    summary := fmt.Sprintf("📋 PR %s: %d events\n", entry.PRID, len(entry.Events))
    for ev, count := range eventCount {
        summary += fmt.Sprintf("  • %s ×%d\n", ev, count)
    }
    n.Send(sendCtx, summary, "")
    recordBatchDedup(entry.PRID, notifierType, entry.Events)
}
```

摘要格式示例：

```
📋 PR pr_123: 3 events
  • pr_comment ×2
  • pr_approved
```

#### recordBatchDedup (`notifier.go:301-308`)

```go
func recordBatchDedup(prID, notifierType string, events []string) {
    for _, ev := range events {
        key := fmt.Sprintf("%s:%s:%s", ev, prID, notifierType)
        db.PutNotificationDedup(key, data)  // key = event:prID:notifierType
    }
}
```

批量去重键格式为 `{eventType}:{prID}:{notifierType}`，用于防止同一事件+PR+通知器的组合被重复发送。

### 通知去重流程图

```mermaid
sequenceDiagram
    participant S as sendNotificationInternal
    participant D as appendToDedupBuffer
    participant DB as notification_dedup bucket
    participant T as Digest Timer
    participant N as Notifier.Send

    S->>D: eventType, prID, notifierType
    D->>DB: 读取现有 entry
    alt 有新 entry → 新事件
        D->>DB: 写入新 entry
        D->>T: 设置 5分钟 timer
        D-->>S: return entry, false
        S->>N: 等待 timer...
        T->>T: 5分钟已到
        T-->>N: 触发 sendDigest
        N->>N: 发送通知
        N->>DB: recordBatchDedup
    else 有 existing entry → 追加
        D->>DB: 追加更新
        D-->>S: return nil, true (buffered)
    end
```

---

## 通知路由

### sendNotificationInternal (`daemon/server/core/notifier.go:60-94`)

这是通知系统的核心路由函数，串联所有关键逻辑。

```go
func sendNotificationInternal(ctx context.Context, title, body, eventType, prID, notifierType string) {
    cfg := config.Current()
    quiet := cfg != nil && notifier.IsQuietHours(cfg)

    for _, n := range globalNotifiers {
        // 1. 静默时段过滤
        if quiet && !notifier.ShouldNotifyDuringQuietHours(cfg, n.Type(), false) {
            slog.Info("notification suppressed by quiet hours")
            continue
        }

        nt := n.Type()

        // 2. 用户偏好过滤
        if !isNotifierEnabledForAnyUser(nt, eventType) {
            slog.Info("notification disabled by all users")
            continue
        }

        // 3. 去重缓冲区
        if eventType != "" && prID != "" {
            entry, buffered := appendToDedupBuffer(eventType, prID, nt, title, body)
            if buffered {
                continue  // 已进入 digest 缓冲区
            }
            if entry != nil {
                sendDigest(ctx, nt, n, entry)
                continue
            }
        }

        // 4. 实际发送 + 失败追踪
        sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
        err := n.Send(sendCtx, title, body)
        cancel()
        if err != nil {
            failureTracker.RecordFailure(nt, err)
        } else {
            failureTracker.RecordSuccess(nt)
        }
    }
}
```

### isNotifierEnabledForAnyUser (`notifier.go:139-171`)

```mermaid
flowchart TD
    A[isNotifierEnabledForAnyUser<br/>notifierType, eventType] --> B[cachedNotificationPrefs]
    B --> C{读取失败?}
    C -->|是| D[return true 放行]
    C -->|成功| E{prefs 为空?}
    E -->|是| F[return true 放行]
    E -->|否| G[遍历每个用户]
    G --> H{user.Enabled?}
    H -->|否| I[跳到下一个用户]
    H -->|是| J{EnabledNotifiers 非空?}
    J -->|是| K{notifierType 在列表中?}
    K -->|不在| I
    K -->|在或列表空| L{eventType != ""?}
    L -->|是| M{EventPrefs[eventType] == false?}
    M -->|是| I
    M -->|否或不存在| N[return true]
    L -->|否| N
    G -->|遍历完无人匹配| O[return false]
```

### 完整通知路由图

```mermaid
flowchart TD
    A[事件到达] --> B{有 eventType + prID?}
    B -->|否| C[直接发送]
    B -->|是| D[sendNotificationInternal]

    D --> E[遍历 globalNotifiers]

    subgraph 每个通知器的处理管道
        F[取下一个通知器 n] --> G{静默时段?}
        G -->|是| H{ShouldNotifyDuringQuietHours}
        H -->|否| I[跳过该通知器]
        H -->|是| J{isNotifierEnabledForAnyUser}
        G -->|否| J
        J -->|无用户启用| K[跳过]
        J -->|有用户启用| L{eventType + prID 非空?}
        L -->|否| M[直接发送]
        L -->|是| N[appendToDedupBuffer]
        N --> O{重复事件?}
        O -->|是, 5分钟内| P[追加到缓冲区<br/>等待 Timer]
        O -->|新事件| Q[设置 5min Timer]
        Q --> R[Timer 触发<br/>sendDigest]
        R --> M

        M --> S[FailureTracker<br/>记录结果]
        S --> T{还有更多通知器?}
        T -->|是| F
        T -->|否| U[完成]
    end

    I --> T
    K --> T
    P --> T
```

### 两种发送入口

| 函数 | 用途 | 调用方 |
|------|------|--------|
| `SendNotification(ctx, title, body)` | 简单的全局通知，无事件上下文 | 故障告警、系统通知 |
| `SendNotificationWithContext(ctx, title, body, eventType, prID, notifierType)` | 带事件上下文的通知，支持去重和偏好 | Webhook 处理器、轮询器 |

### 紧急发送

```go
func SendNotificationUrgent(ctx context.Context, title, body string) {
    for _, n := range globalNotifiers {
        // 跳过静默时段检查、偏好检查和去重
        sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
        err := n.Send(sendCtx, title, body)
        // 仍然记录失败
    }
}
```

`SendNotificationUrgent`（第 321-332 行）绕过静默时段和所有偏好检查，适用于需要强制送达的告警通知。

---

## 通知器初始化

### createNotifierFromConfig (`daemon/server/core/notifier.go:370-418`)

配置文件中配置通知器的方式：

```toml
[[notify]]
type = "smtp"
[notify.config]
host = "smtp.example.com"
port = 587
username = "user@example.com"
password = "secret"
to = ["admin@example.com"]
```

`createNotifierFromConfig` 支持 11 种通知器类型：

| 配置类型 | 工厂函数 | 配置键示例 |
|---------|---------|-----------|
| `"smtp"` | `NewSMTPNotifier` | `host`, `port`, `username`, `password`, `to` |
| `"wecom"` | `NewWeComNotifier` | `webhook_urls`, `corp_id`, `corp_secret`, `agent_id` |
| `"telegram"` | `NewTelegramNotifier` | `token`, `to`, `webhook_url`, `http_token` |
| `"feishu"` | `NewFeishuNotifier` | `webhook_url`, `app_id`, `app_secret`, `to` |
| `"discord"` | `NewDiscordNotifier` | `token`, `channel_ids` |
| `"dingtalk"` | `NewDingTalkNotifier` | `webhook_url`, `secret`, `at_mobiles`, `at_all` |
| `"slack"` | `NewSlackNotifier` | `webhook_url`, `channel`, `username`, `icon_emoji` |
| `"webhook"` | `NewWebhookNotifier` | `url`, `secret` |
| `"github_at"` | `NewGitHubAtNotifier` | `to`, `owner`, `repo` |
| `"gitlab_at"` | `NewGitLabAtNotifier` | `to`, `owner`, `repo` |
| `"gitea_at"` | `NewGiteaAtNotifier` | `to`, `owner`, `repo` |

### InitNotifiers (`notifier.go:29-48`)

```mermaid
sequenceDiagram
    participant B as Bootstrap
    participant I as InitNotifiers
    participant C as createNotifierFromConfig
    participant W as WirePlatformNotifiers
    participant F as FailureTracker

    B->>I: InitNotifiers(cfg, clients)
    loop 遍历 cfg.Notify
        I->>C: 创建通知器
        C-->>I: Notifier 或 nil
    end
    I->>W: 注入平台客户端
    W-->>I: 完成注入
    I->>F: NewFailureTracker(alertFn)
    I->>F: 注册 fault alert 逻辑
    I->>B: slog.Info 初始化完成
```
