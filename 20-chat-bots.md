# Chat Bots: Interactive PR Management

Asika provides chat bots for four platforms — Telegram, Feishu, Discord, and Slack — allowing operators to manage PRs, review queues, and configuration directly from their messaging app. Each bot shares a common feature set but differs in library choice, transport mechanism, and command style.

## Feature Matrix

| Feature | Telegram | Feishu | Discord | Slack |
|---------|----------|--------|---------|-------|
| Library | `telebot.v3` | `larksuite/oapi-sdk-go/v3` | `discordgo` | `slack-go/slack` + socketmode |
| Transport | Long polling | HTTP callback | WebSocket gateway | Socket Mode (WebSocket) |
| Command prefix | `/` | HTTP path-based | `!` | No prefix |
| RBAC | admin/operator/viewer | admin/operator/viewer | admin/operator/viewer | admin/operator/viewer |
| Inline buttons | Yes (telebot callbacks) | No | No | No |
| DM API key | Yes (send via DM) | Yes (send via DM) | Yes (send via DM) | Yes (send in channel) |
| Auto-delete API key DM | Yes (after 60s) | Yes (after 2min) | Yes (after 2min) | No auto-delete |
| Notifier type | TelegramNotifier | FeishuNotifier | DiscordNotifier | SlackBotNotifier |
| ID type for RBAC | int64 | string | string | string |
| RBAC ID source | constructor args | config file | constructor args | constructor args |
| Internal API calls | HTTP + internalToken | HTTP + internalToken | HTTP + internalToken | HTTP + internalToken |

## Shared Architecture

All four bots follow the same architectural pattern:

```mermaid
flowchart TD
    subgraph "Bot Core"
        B[Bot struct] --> RBAC[RBAC: admin/operator/viewer]
        B --> CMDS[Command handlers]
        B --> CLIENTS[Platform clients]
        B --> NOTIFIER[Channel notifier]
    end

    subgraph "Dependencies"
        CFG[Config]
        QM[Queue Manager]
        SYN[Syncer]
        SD[Spam Detector]
    end

    B --> CFG
    B --> QM
    B --> SYN
    B --> SD

    CMDS -->|PR operations| CLIENTS
    CMDS -->|Admin operations| CFG
    CMDS -->|Queue operations| QM
```

Each bot struct holds:
- **Config** reference for reading settings
- **Platform clients** map for executing PR operations (approve, close, merge, etc.)
- **Queue manager** for merge queue operations
- **Syncer** and **SpamDetector** references
- **Channel-specific notifier** (e.g., `TelegramNotifier`, `DiscordNotifier`)
- **RBAC maps**: `adminIDs`, `operatorIDs`, `viewerIDs`
- **Internal token** for authenticated API calls

## Supported Commands

All bots support the same set of commands:

| Command | Category | Required Role | Description |
|---------|----------|---------------|-------------|
| help | General | viewer+ | Show available commands |
| prs | PR | viewer+ | List PRs in a repo group |
| pr | PR | viewer+ | Show PR details & actions |
| approve | PR | operator+ | Approve a PR |
| close | PR | operator+ | Close a PR |
| reopen | PR | operator+ | Reopen a PR |
| spam | PR | operator+ | Mark PR as spam |
| revert | PR | operator+ | Revert a merged PR |
| queue | Queue | viewer+ | Show merge queue |
| recheck | Queue | operator+ | Trigger queue recheck |
| queue_clear | Queue | admin | Clear the merge queue |
| queue_remove | Queue | admin | Remove from queue |
| config | Config | viewer+ | Show current config |
| stats | Config | viewer+ | Show DORA metrics |
| usage | Config | viewer+ | Show CPU & memory usage |
| stalecheck | Config | operator+ | Check for stale PRs |
| unstale | Config | operator+ | Remove stale label |
| rebase | PR | operator+ | Rebase a PR |
| cherrypick | PR | operator+ | Cherry-pick a PR |
| adduser | Admin | admin | Add a new user |
| deluser | Admin | admin | Delete a user |
| listusers | Admin | viewer+ | List all users |
| apikey | Admin | viewer+ | Manage API keys |
| version | General | viewer+ | Show version info |

## Telegram Bot

Telegram 机器人是四个平台中功能最丰富的。它基于 `telebot.v3` 库实现，使用长轮询（Long Polling）机制与 Telegram API 通信，无需暴露公网 Webhook 端点即可接收消息。机器人启动后，通过 `bot.Start()` 方法注册所有命令处理器和菜单，然后开始轮询 Telegram 服务器获取更新。当收到消息时，`telebot.OnText` 处理文本命令，`telebot.OnCallback` 处理内联按钮回调。所有操作最终通过 Asika Core 执行，响应通过 API 发送回用户。Telegram 机器人还拥有独特的交互式内联按钮系统，支持在 PR 详情消息上直接附加审批、关闭、标记垃圾等操作按钮，这是其他三个机器人无法实现的功能。此外，API Key 的发放采用 DM 投递 + 60 秒自动删除机制，确保密钥安全。机器人的 RBAC 采用 int64 类型的用户 ID 进行权限判断，admin 拥有完全访问权限，operator 拥有 PR 操作和队列管理权限，viewer 只有只读权限。

```mermaid
flowchart TD
    subgraph "Telegram Bot Lifecycle"
        START[bot.Start] --> REG[registerCommands]
        REG --> MENU[registerBotMenu]
        MENU --> POLL[Start Long Polling]
        POLL -->|Update| DISPATCH{Message Type?}
        DISPATCH -->|"/command"| CMD[Command Handler]
        DISPATCH -->|"free text"| ONTEXT[OnText Handler]
        DISPATCH -->|"callback query"| ONCB[OnCallback Handler]
    end

    subgraph "Command Processing"
        CMD --> RBAC[RBAC Check]
        RBAC -->|Pass| EXEC[Execute Logic]
        RBAC -->|Deny| DENY[Send: Access Denied]
        EXEC --> API[Platform Client API Call]
        API --> RESULT[Format Response]
        RESULT --> REPLY[Send Reply]
    end

    subgraph "Callback Interaction"
        ONCB --> PARSE[Parse Callback Data]
        PARSE --> ACTION{Action Type}
        ACTION -->|approve/close/spam| CACT[PR Action]
        ACTION -->|reopen/revert| CACT2[PR State Change]
        ACTION -->|prs_page| PAGINATE[Paginate PR List]
        CACT --> API
        CACT2 --> API
    end

    ONTEXT -->|"help/menu"| HELP[handleHelp]
    ONTEXT -->|"prs/list"| PRS[handleListPRs]
    ONTEXT -->|"queue"| QUEUE[handleShowQueue]

    API -->|ApprovePR/ClosePR| GIT[Git Platform]
    API -->|MergePR/RevertPR| GIT
```

### Library & Transport

```go
import "gopkg.in/telebot.v3"
```

The bot uses **long polling** — it continuously polls the Telegram API for new updates. This is the simplest approach for self-hosted bots and requires no webhook configuration.

### Command Registration

Commands are registered in `registerCommands()`:

```go
b.bot.Handle("/start", b.handleStart)
b.bot.Handle("/help", b.handleHelp)
b.bot.Handle("/prs", b.handleListPRs)
// ... 20+ commands
b.bot.Handle(telebot.OnCallback, b.handleCallback)
b.bot.Handle(telebot.OnText, b.handleText)
```

The `/start` and `/help` commands show a menu. The bot menu is also registered via `SetCommands()` for Telegram's built-in command suggestions.

### Inline Callback Buttons

Telegram uniquely supports inline buttons for interactive decision-making. The `handleCallback` handler processes callback queries (button presses). For example, when showing PR details, the bot can present buttons:

```
PR #42: Fix login bug
Author: alice | Status: open

[Approve] [Close] [Spam] [Revert]
```

Each button has a callback data string that the `handleCallback` parser decodes to determine the action:

```go
func (b *Bot) handleCallback(c telebot.Context) error {
    data := c.Callback().Data
    // Parse data: "approve:42" or "close:42"
    ...
}
```

### API Key Management

Telegram 机器人的 API Key 管理通过 `/apikey new <name> <role>` 命令触发。用户发送命令后，机器人首先校验是否为 admin 角色，然后调用内部 HTTP API (`POST /api/v1/apikeys`) 生成密钥。返回的密钥不会直接在聊天频道中显示，而是通过 `c.Bot().Send()` 私信发送给用户。发送后，启动一个后台协程，等待 2 分钟后自动调用 `c.Bot().Delete()` 删除该私信消息。如果私信发送失败（例如用户从未与机器人对话过），则降级在原始聊天频道中显示密钥。Feishu 和 Discord 也采用类似机制，但 Feishu 需要通过 tenant_access_token 调用 Open API 发送消息，Discord 通过 `s.UserChannelCreate()` 创建 DM 频道后发送。Slack 目前仅在频道中直接显示密钥，没有自动删除机制。

```mermaid
sequenceDiagram
    participant USER as 用户
    participant BOT as Telegram Bot
    participant API as Asika API
    participant DM as 私信会话

    USER->>BOT: /apikey new mykey admin
    BOT->>BOT: requireAdmin 校验
    BOT->>API: POST /api/v1/apikeys {"name":"mykey","role":"admin"}
    API-->>BOT: {"key":"ak_abc123..."}
    BOT->>DM: 发送私信 "ak_abc123..."
    DM-->>USER: 显示密钥
    BOT->>USER: "🔑 API key created! Check your DMs."
    Note over BOT,DM: 等待 2 分钟...
    BOT->>DM: Delete 删除私信
    DM-->>USER: 消息已删除
```

### RBAC Implementation

```go
type Bot struct {
    adminIDs    map[int64]bool
    operatorIDs map[int64]bool
    viewerIDs   map[int64]bool
}
```

When all three maps are empty, the bot operates in **open mode** — anyone can execute any command. When at least one map has entries, access controls apply:

```
admin    → everything
operator → PR operations + queue management
viewer   → read-only (prs, pr, queue, stats, help)
```

### Bot Lifecycle

```mermaid
sequenceDiagram
    participant APP as Application
    participant TB as Telegram Bot
    participant API as Telegram API
    participant AS as Asika Core

    APP->>TB: NewBot(cfg, clients, ...)
    APP->>TB: Start()
    TB->>TB: registerCommands()
    TB->>TB: registerBotMenu()
    TB->>API: Start polling
    API-->>TB: Update (message)
    TB->>TB: RBAC check
    TB->>AS: Execute command logic
    AS-->>TB: Result
    TB->>API: Send response message
    APP->>TB: Stop()
    TB->>API: Stop polling
```

## Feishu Bot

飞书机器人使用 `larksuite/oapi-sdk-go` 库，但 Asika 的实现选择了更轻量的 HTTP 回调方式而非 SDK 完整集成。飞书机器人的架构与其他三个机器人有本质区别：它是**无状态的**，完全依赖飞书的事件订阅系统（Event Subscription）。飞书平台将用户消息以 HTTP POST 请求的形式推送到 Asika 的 `/api/v1/feishu/event` 端点，而不是通过长连接主动获取。

### Architecture

Unlike the other bots, the Feishu bot is **stateless** and **callback-driven**. It registers a single HTTP endpoint:

```
POST /api/v1/feishu/event
```

The incoming request body is passed to a `FeishuBotHandler` interface:

```go
type FeishuBotHandler interface {
    HandleEvent(ctx context.Context, body []byte) (interface{}, error)
}
```

### HTTP Callback Processing

飞书事件处理的核心是 `HandleEvent` 方法。当 Gin 路由接收到 POST 请求后，`FeishuEventHandler` 读取请求体，根据事件类型进行分发。飞书的事件类型包含 `url_verification`（URL 验证，发生在飞书管理后台配置事件订阅时）和 `im.message.receive_v1`（用户消息事件）。对于 URL 验证，机器人需要原样返回 challenge 字段。对于消息事件，解析出发送者、消息内容，通过 `processCommand` 进行命令分发，最后将响应通过 HTTP 返回给飞书。当返回包含 API Key（含"ak_"前缀）时，机器人不会直接在群聊中显示密钥，而是通过飞书 Open API 的 `POST /open-apis/im/v1/messages` 发送私信，并计划 2 分钟后通过 `DELETE /open-apis/im/v1/messages/{message_id}` 自动删除。

```mermaid
flowchart TD
    subgraph "Feishu HTTP Callback"
        POST["POST /api/v1/feishu/event"] --> READ[io.ReadAll Body]
        READ --> TYPE{Header.Event_Type?}
    end

    TYPE -->|"url_verification"| VERIFY[解析 challenge]
    VERIFY --> RES_CHALLENGE[返回 {"challenge": "xxx"}]

    TYPE -->|"im.message.receive_v1"| PARSE_MSG[解析 Message Event]
    PARSE_MSG --> EXTRACT[提取 senderID + text]
    EXTRACT --> CMD_DISPATCH[processCommand]
    CMD_DISPATCH --> RBAC{isOperator?}
    RBAC -->|No| DENY_FS["Access denied."]
    RBAC -->|Yes| SWITCH{Command Type}

    SWITCH -->|"prs"| LIST_PR[listPRsText]
    SWITCH -->|"pr"| SHOW_PR[showPRText]
    SWITCH -->|"approve"| DO_APPROVE[doApprove]
    SWITCH -->|"close"| DO_CLOSE[doClose]
    SWITCH -->|"reopen"| DO_REOPEN[doReopen]
    SWITCH -->|"spam"| DO_SPAM[doMarkSpam]
    SWITCH -->|"revert"| DO_REVERT[doRevert]
    SWITCH -->|"queue"| SHOW_Q[showQueueText]
    SWITCH -->|"recheck"| TRIGGER_RECHECK[CheckQueue]
    SWITCH -->|"config"| SHOW_CFG[showConfigText]
    SWITCH -->|"stats"| SHOW_STATS[showStatsText]
    SWITCH -->|"usage"| SHOW_USAGE[showUsageText]
    SWITCH -->|"apikey"| HANDLE_API[handleAPIKey]
    SWITCH -->|"version"| SHOW_VER[showVersionText]
    SWITCH -->|default| UNKNOWN[Unknown command]

    DO_APPROVE --> CONTAINS_KEY{reply contains "ak_"?}
    SHOW_VER --> CONTAINS_KEY
    HANDLE_API --> CONTAINS_KEY

    CONTAINS_KEY -->|Yes| SEND_DM[sendDM: 私信发送密钥]
    SEND_DM --> SCHED_DEL[goroutine: 2分钟后自动删除]

    CONTAINS_KEY -->|No| HTTP_REPLY[返回 JSON 响应]
    SEND_DM --> HTTP_REPLY_KEY[返回 "Check your DMs"]
```

### Package-level Handler

```go
var feishuBotHandler FeishuBotHandler

func InitFeishuBot(handler FeishuBotHandler) {
    feishuBotHandler = handler
}

func FeishuEventHandler(c *gin.Context) {
    if feishuBotHandler == nil {
        c.JSON(http.StatusServiceUnavailable, gin.H{"error": "feishu bot not initialized"})
        return
    }
    body, _ := io.ReadAll(c.Request.Body)
    resp, err := feishuBotHandler.HandleEvent(c.Request.Context(), body)
    // ...
}
```

The handler must be set via `InitFeishuBot()` during daemon startup. This indirection allows the core HTTP server to register the route without depending on the Feishu package at compile time.

### Command Parsing

飞书机器人不支持前缀标记（如 `/` 或 `!`），所有消息都是通过 `processCommand` 进行文本匹配。飞书用户直接发送 "help"、"prs"、"approve" 等文字即可操作。命令匹配支持大小写不敏感和无前缀格式（例如 "help" 和 "/help" 均有效）。每个命令处理器通过 `b.getClient(platform)` 获取对应平台的客户端后执行 PR 操作。飞书机器人同样支持通过 Notifier 发送通知，但它的交互体验是最基础的纯文本方式。

### API Key DM via Feishu Open API

飞书机器人的 API Key 私信投递机制比较复杂。因为飞书的回调 HTTP 响应不能直接向用户发送私信，所以 `sendDM` 方法实现了完整的 OAuth 流程：首先调用 `POST /open-apis/auth/v3/tenant_access_token/internal` 获取 tenant_access_token，然后使用该 token 调用 `POST /open-apis/im/v1/messages` 发送私信消息，最后在 2 分钟后通过 `DELETE /open-apis/im/v1/messages/{message_id}` 删除该消息。这种三层 OAuth 流程是飞书 API 的安全性设计，但也增加了实现的复杂性。Feishu 的 Bot 构造函数与其他机器人不同，它的 RBAC ID 直接从配置文件的 `cfg.Feishu.AdminIDs` 等字段读取，而非通过构造参数传入。

### Limitations vs Other Bots

- **No inline buttons**: Feishu messages are plain text responses
- **HTTP only**: No WebSocket or long polling; relies on Feishu's event subscription system
- **No built-in command menu**: Unlike Telegram's `/` prefix, Feishu has no standard command recognition
- **DM implementation complexity**: Requires full OAuth token flow for sending direct messages

## Discord Bot

Discord 机器人基于 `discordgo` 库，通过 Discord 的 WebSocket Gateway 协议连接。与 Telegram 的轮询不同，Discord Gateway 提供了一条持久的 WebSocket 连接，服务器可以实时接收所有频道事件。机器人启动时调用 `session.Open()` 建立 Gateway 连接，并通过 `session.AddHandler(b.handleMessageCreate)` 注册消息事件处理器。Discord 机器人的命令使用 `!` 前缀（例如 `!prs`、`!approve`），以区分普通聊天消息。当收到消息后，`handleMessageCreate` 先检查发送者是否为自己（跳过自身消息），然后执行 RBAC 检查（注意：Discord 默认要求 admin 角色），最后通过 `strings.Fields` 解析命令参数并分发到对应的处理器。Discord 默认的 `requireAdmin` 策略是所有机器人中最严格的。

```mermaid
flowchart TD
    subgraph "Discord WebSocket Gateway"
        SESSION[discordgo.Session] --> OPEN[session.Open]
        OPEN -->|Gateway Connect| WS[WebSocket 连接]
        WS -->|dispatch| EVENTS[事件循环]
    end

    subgraph "Message Handling"
        EVENTS --> MSG_CREATE["handleMessageCreate(event)"]
        MSG_CREATE --> SELF{m.Author.ID == s.State.User.ID?}
        SELF -->|Yes| IGNORE[忽略自身消息]
        SELF -->|No| RBAC_DC{requireAdmin?}
        RBAC_DC -->|No| IGNORE2[忽略]
        RBAC_DC -->|Yes| PARSE_DC[strings.Fields 解析]
        PARSE_DC --> CMD_DC{Command Switch}
    end

    subgraph "Command Dispatch"
        CMD_DC -->|"!help"| H_DC[handleHelp]
        CMD_DC -->|"!prs"| L_DC[handleListPRs]
        CMD_DC -->|"!pr"| S_DC[handleShowPR]
        CMD_DC -->|"!approve"| A_DC[handleApprovePR]
        CMD_DC -->|"!close"| C_DC[handleClosePR]
        CMD_DC -->|"!reopen"| R_DC[handleReopenPR]
        CMD_DC -->|"!spam"| S2_DC[handleMarkSpam]
        CMD_DC -->|"!revert"| RV_DC[handleRevertPR]
        CMD_DC -->|"!queue"| Q_DC[handleShowQueue]
        CMD_DC -->|"!recheck"| RC_DC[handleRecheckQueue]
        CMD_DC -->|"!rebase"| RB_DC[handleRebasePR]
        CMD_DC -->|"!cherry-pick"| CP_DC[handleCherryPickPR]
        CMD_DC -->|"!stats"| ST_DC[handleStats]
        CMD_DC -->|"!usage"| U_DC[handleUsage]
        CMD_DC -->|"!adduser"| AU_DC[handleAddUser]
        CMD_DC -->|"!deluser"| DU_DC[handleDelUser]
        CMD_DC -->|"!listusers"| LU_DC[handleListUsers]
        CMD_DC -->|"!apikey"| AK_DC[handleAPIKey]
        CMD_DC -->|"!version"| V_DC[handleVersion]
        CMD_DC -->|"!" but unknown| UK_DC["Unknown command"]
        CMD_DC -->|no "!" prefix| IGNORE3[Silently ignore]
    end

    A_DC --> CLIENT_DC[getClientForPlatform]
    CLIENT_DC --> EXEC_DC[Platform API Call]
    EXEC_DC --> REPLY_DC[s.ChannelMessageSend]
```

### Library & Transport

```go
import "github.com/bwmarrin/discordgo"
```

The bot connects via Discord's **WebSocket Gateway** — a persistent connection that receives real-time events. The session is created externally and injected via `SetSession()`.

### Message Handler

Commands are processed in `handleMessageCreate()`. The handler chains through all commands with a `!` prefix:

```go
func (b *Bot) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
    if m.Author.ID == s.State.User.ID { return }
    if !b.requireAdmin(m.Author.ID) { return }

    parts := strings.Fields(m.Content)
    cmd := strings.ToLower(parts[0])
    switch cmd {
    case "!help":  b.handleHelp(s, m)
    case "!prs":   b.handleListPRs(s, m, parts)
    case "!approve": b.handleApprovePR(s, m, parts)
    // ...
    }
}
```

The `!` prefix helps distinguish bot commands from regular conversation. Unknown commands prefixed with `!` get a "Unknown command" response, while unprefixed messages are silently ignored.

### Session Management

```go
type Bot struct {
    session *discordgo.Session
    // ...
}

func (b *Bot) SetSession(s *discordgo.Session) {
    b.session = s
}

func (b *Bot) Start() {
    b.session.AddHandler(b.handleMessageCreate)
    go b.session.Open()
}
```

The session must be created externally (with the bot token) and passed via `SetSession()`. This allows the caller to configure intents and other session parameters.

### API Key DM Delivery

Discord 机器人的 API Key 私信投递与 Telegram 类似。当用户发送 `!apikey new myname admin` 后，`doAPIKeyAPI` 方法调用内部 HTTP API 生成密钥，然后通过 `s.UserChannelCreate(m.Author.ID)` 创建私信频道，发送包含密钥的消息后，启动一个 2 分钟的 goroutine 定时器，到期后调用 `s.ChannelMessageDelete(dmChannel.ID, dmMsg.ID)` 删除私信。这种模式与 Telegram 的 `time.AfterFunc` 非常相似，但 Discord 的 DM 频道需要先创建。

```mermaid
sequenceDiagram
    participant USER as Discord User
    participant BOT as Discord Bot
    participant API as Asika API
    participant DM as DM Channel

    USER->>BOT: !apikey new mykey admin
    BOT->>BOT: requireAdmin 校验
    BOT->>API: POST /api/v1/apikeys
    API-->>BOT: {"key":"ak_secret..."}
    BOT->>BOT: s.UserChannelCreate(m.Author.ID)
    BOT->>DM: ChannelMessageSend "ak_secret..."
    BOT->>USER: "🔑 API key created! Check your DMs."
    Note over BOT,DM: 等待 2 分钟...
    BOT->>DM: ChannelMessageDelete
```

### RBAC

Discord 机器人默认的 RBAC 检查与 Telegram/Feishu 有显著差异：`handleMessageCreate` 入口仅检查 `requireAdmin`。这意味着除非用户在 `adminIDs` 中，否则无法执行任何命令。而 Telegram 的 `/help`、`/prs`、`/queue` 等命令允许 viewer 及以上角色访问，Discord 的入口层过滤更严格。此外，Discord 的 `isAdmin()` 和 `isOperator()` 方法实现了与其他机器人相同的三段式权限链（admin > operator > viewer），但仅在入口层面做了 admin 过滤，operator 和 viewer 权限需要各命令处理器自行调用 `requireOperator`。

```go
func (b *Bot) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
    if !b.requireAdmin(m.Author.ID) {
        return
    }
    // ...
}
```

## Slack Bot

Slack 机器人使用 `slack-go/slack` 库的 Socket Mode 进行实时消息处理。Socket Mode 是 Slack 推荐的新一代事件接收模式，它通过 WebSocket 连接替代了传统的 Events API HTTP 回调，无需对外暴露公网 HTTP 端点。机器人的核心入口是 `socketClient.Run()`，它会持续监听来自 Slack 的 Socket Mode 事件。与 Discord 不同，Slack 的命令**没有前缀标记**，用户直接发送 `help`、`prs`、`approve` 等文字即可触发操作。这也意味着 Slack 机器人无法区分普通聊天和命令——所有消息都会进入 `handleEvent` 处理器。

```mermaid
flowchart TD
    subgraph "Slack Socket Mode"
        CLIENT[slack.Client] --> SOCKET[socketmode.Client]
        SOCKET --> RUN[socketClient.Run]
        RUN -->|WebSocket| EVT_LOOP[事件循环]
    end

    subgraph "Event Dispatch"
        EVT_LOOP -->|socketmode.Event| HANDLE_EVT[handleEvent]
        HANDLE_EVT --> TYPE{evt.Type}
        TYPE -->|EventTypeEventsAPI| ACK[client.Ack]
        ACK --> DATA{evt.Data 格式?}
        DATA -->|直接消息| RAW_MSG[解析 slack.MessageEvent]
        DATA -->|event_callback 包裹| WRAPPER[解析外层 wrapper]
        WRAPPER --> INNER_TYPE{inner.Type}
        INNER_TYPE -->|"message"| INNER_MSG[解析内层 MessageEvent]

        RAW_MSG --> HANDLE_MSG[handleMessage]
        INNER_MSG --> HANDLE_MSG
    end

    subgraph "Message Processing"
        HANDLE_MSG --> FILTER{ev.User == "" 或 bot_message?}
        FILTER -->|Yes| DROP[丢弃]
        FILTER -->|No| RBAC_SL{isOperator?}
        RBAC_SL -->|No| DROP2[丢弃]
        RBAC_SL -->|Yes| PARSE_SL[strings.Fields 解析]
        PARSE_SL --> CMD_SL{Command Switch}
    end

    subgraph "Command Dispatch"
        CMD_SL -->|"help"| H_SL[handleHelp]
        CMD_SL -->|"prs"| L_SL[handleListPRs]
        CMD_SL -->|"pr"| S_SL[handleShowPR]
        CMD_SL -->|"approve"| A_SL[handleApprovePR]
        CMD_SL -->|"close"| C_SL[handleClosePR]
        CMD_SL -->|"reopen"| R_SL[handleReopenPR]
        CMD_SL -->|"spam"| S2_SL[handleMarkSpam]
        CMD_SL -->|"revert"| RV_SL[handleRevertPR]
        CMD_SL -->|"queue"| Q_SL[handleShowQueue]
        CMD_SL -->|"recheck"| RC_SL[handleRecheckQueue]
        CMD_SL -->|"rebase"| RB_SL[handleRebasePR]
        CMD_SL -->|"cherry-pick"| CP_SL[handleCherryPickPR]
        CMD_SL -->|"stats"| ST_SL[handleStats]
        CMD_SL -->|"usage"| U_SL[handleUsage]
        CMD_SL -->|"apikey"| AK_SL[handleAPIKey]
        CMD_SL -->|"version"| V_SL[handleVersion]
        CMD_SL -->|unknown| UK_SL[无响应]
    end

    A_SL --> CLT_SL[getClientForPlatform]
    CLT_SL --> EXEC_SL[Platform API + DB 操作]
    EXEC_SL --> REPLY_SL[postMessage]
```

### Library & Transport

```go
import (
    "github.com/slack-go/slack"
    "github.com/slack-go/slack/socketmode"
)
```

Socket Mode connects via WebSocket through Slack's Socket Mode API. This is the modern alternative to the Events API and does not require a public HTTP endpoint.

### Event Handling

Slack commands have **no prefix** — the bot inspects the raw message text directly:

```go
func (b *Bot) handleMessage(ev *slack.MessageEvent, client *socketmode.Client) {
    parts := strings.Fields(ev.Text)
    cmd := strings.ToLower(parts[0])
    switch cmd {
    case "help":   b.handleHelp(ev, client)
    case "prs":    b.handleListPRs(ev, client, parts)
    case "approve": b.handleApprovePR(ev, client, parts)
    // ...
    }
}
```

### Socket Mode Event Dispatch

The `HandleEvent()` exported method dispatches incoming Socket Mode events. It handles both direct message events and `event_callback` wrappers:

```go
func (b *Bot) handleEvent(evt socketmode.Event, client *socketmode.Client) {
    switch evt.Type {
    case socketmode.EventTypeEventsAPI:
        client.Ack(*evt.Request)
        // Handle both raw message events and event_callback wrappers
        var msgEv slack.MessageEvent
        if json.Unmarshal(raw, &msgEv) == nil && msgEv.Type == "message" {
            b.handleMessage(&msgEv, client)
        }
        // Also handle event_callback wrapping
        ...
    }
}
```

### Session Injection

Similar to Discord, the Slack bot receives its client references via setters:

```go
func (b *Bot) SetSocketClient(sc *socketmode.Client)
func (b *Bot) SetClients(clients map[platforms.PlatformType]platforms.PlatformClient)
func (b *Bot) SetQueueManager(qm *queue.Manager)
func (b *Bot) SetSyncer(s *syncer.Syncer)
func (b *Bot) SetSpamDetector(sd *syncer.SpamDetector)
```

This setter injection pattern allows creating the bot before all dependencies are available.

### Default RBAC

Unlike Discord (which defaults to admin-only), Slack defaults to **operator+** level:

```go
if !b.isOperator(ev.User) {
    return
}
```

Slack 机器人的 `isOperator` 方法采用了与 Telegram 相同三段式权限链。但与 Telegram 不同的是，Slack 的 `isOperator` 在 `handleMessage` 入口统一调用，而不像 Discord 那样入口仅调 `isAdmin`。这意味着 Slack 的 operator 用户可以执行 PR 操作（approve/close/spam 等），而 viewer 用户则无法触发任何命令。不过 viewer 的只读权限（prs/pr/queue 等）在 Slack 中也被阻挡在 operator 入口检查之后——这是 Slack 机器人 RBAC 实现与其他机器人的一个显著差异。

### API Key Delivery

Slack 机器人的 API Key 处理与其他机器人不同。在 `doAPIKeyAPI` 中，当收到 `POST` 响应包含 `key` 字段时，机器人直接在频道中显示密钥，并在消息后标注 "⚠️ Copy it now! This message will be deleted in 2 min."。`users.go` 中有一个 `deleteSlackMessage` 方法用于删除消息，但在 `doAPIKeyAPI` 中目前并没有实际实现自动删除逻辑。这意味着 Slack 的 API Key 安全性是最低的，密钥会暴露在频道历史中。这是未来需要改进的地方。

## Comparative Architecture

```mermaid
flowchart TD
    subgraph "Telegram"
        direction LR
        TG[telebot.v3] -->|Long Polling| TGAPI[Telegram API]
        TG -->|Inline buttons| CUI[Callback UI]
    end

    subgraph "Feishu"
        direction LR
        FS[larksuite SDK] -->|HTTP POST| FSH[HTTP Handler]
        FSH -->|Call InitFeishuBot| FH[FeishuBotHandler]
    end

    subgraph "Discord"
        direction LR
        DC[discordgo] -->|WebSocket| DCAPI[Discord Gateway]
        DC -->|! prefix| DCC[Command dispatch]
    end

    subgraph "Slack"
        direction LR
        SL[slack-go] -->|Socket Mode| SLAPI[Slack API]
        SL -->|No prefix| SLC[Command dispatch]
    end

    TG --> CORE[Asika Core Logic]
    FS --> CORE
    DC --> CORE
    SL --> CORE

    CORE -->|PR ops| CLIENTS[Platform Clients]
    CORE -->|Queue ops| QM[Queue Manager]
    CORE -->|Config| CFG[Config]
    CORE -->|Spam| SD[Spam Detector]
```

## RBAC Comparison

| Bot | Default when no IDs configured | Admin check | Operator check | Entry filter |
|-----|-------------------------------|-------------|----------------|--------------|
| Telegram | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin | Per-command (help/admin ops require admin, PR ops require operator, viewer-only commands available) |
| Feishu | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin | `isOperator` at `processCommand` entry |
| Discord | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin | `requireAdmin` at `handleMessageCreate` entry (stricter) |
| Slack | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin | `isOperator` at `handleMessage` entry |

All bots share the same RBAC logic in their `isAdmin()` and `isOperator()` methods: when all three ID maps are empty, the bot is open. When IDs are configured, the hierarchy is admin > operator > viewer.

## API Key DM 和自动删除对比

| 机器人 | DM 发送方式 | 自动删除 | 删除延迟 | 删除实现 |
|--------|------------|---------|---------|---------|
| Telegram | `c.Bot().Send()` 私信 | 是 | 2 分钟 | `c.Bot().Delete()` |
| Feishu | `POST /open-apis/im/v1/messages` | 是 | 2 分钟 | `DELETE /open-apis/im/v1/messages/{id}` |
| Discord | `s.UserChannelCreate()` → `ChannelMessageSend` | 是 | 2 分钟 | `s.ChannelMessageDelete()` |
| Slack | 直接在频道中显示 | 否（有方法未使用） | N/A | `deleteSlackMessage` 存在但未调用 |

```mermaid
sequenceDiagram
    participant TG as Telegram
    participant FS as Feishu
    participant DC as Discord
    participant SL as Slack
    participant API as Asika API

    TG->>API: POST /api/v1/apikeys
    API-->>TG: {"key":"ak_tg..."}
    TG->>TG: c.Bot().Send(DM) + time.AfterFunc(2min, Delete)

    FS->>API: POST /api/v1/apikeys  
    API-->>FS: {"key":"ak_fs..."}
    FS->>FS: get tenant_access_token
    FS->>FS: POST /open-apis/im/v1/messages
    FS->>FS: goroutine sleep 2min → DELETE

    DC->>API: POST /api/v1/apikeys
    API-->>DC: {"key":"ak_dc..."}
    DC->>DC: s.UserChannelCreate() + ChannelMessageSend
    DC->>DC: goroutine sleep 2min → ChannelMessageDelete

    SL->>API: POST /api/v1/apikeys
    API-->>SL: {"key":"ak_sl..."}
    SL->>SL: postMessage(频道中显示)
    Note over SL: ⚠️ 无自动删除
```

## 代码文件布局对比

每个机器人按照 `daemon/platform/<name>/` 下的固定文件结构组织：

```
daemon/platform/telegram/       daemon/platform/feishu/
├── bot.go                      ├── feishu.go (HTTP handler)
├── commands.go                 ├── bot.go
├── commands_pr.go              ├── commands.go
├── commands_admin.go           ├── commands_pr.go
├── commands_queue.go           ├── commands_admin.go
├── callbacks.go                ├── users.go
├── users.go
├── helpers.go

daemon/platform/discord/        daemon/platform/slack/
├── bot.go                      ├── bot.go
├── commands.go                 ├── commands.go
├── commands_pr.go              ├── commands_pr.go
├── commands_admin.go           ├── commands_admin.go
├── users.go                    ├── users.go
```

各机器人文件结构基本一致，但 Telegram 额外有 `callbacks.go`（内联回调处理）、`commands_queue.go`（队列操作）、`helpers.go`（PR 获取辅助函数）。Feishu 额外有 `feishu.go`（公共 HTTP 处理器），这是因为它采用 HTTP 回调方式。每个平台都有对应的测试文件。

## 常见命令签名对比

| 命令 | Telegram | Discord | Slack | Feishu |
|------|----------|---------|-------|--------|
| 帮助 | `/help` | `!help` | `help` | `help` |
| 列 PR | `/prs [group]` | `!prs [group]` | `prs [group]` | `prs [group]` |
| 审批 | `/approve group id` | `!approve group id` | `approve group id` | `approve group id` |
| 关闭 | `/close group id [reason]` | `!close group id [reason]` | `close group id [reason]` | `close group id [reason]` |
| 重新打开 | `/reopen group id` | `!reopen group id` | `reopen group id` | `reopen group id` |
| 标记垃圾 | `/spam group id` | `!spam group id` | `spam group id` | `spam group id` |
| 还原 | `/revert group id` | `!revert group id` | `revert group id` | `revert group id` |
| 队列 | `/queue [group]` | `!queue [group]` | `queue [group]` | `queue [group]` |
| 重新检查 | `/recheck [group]` | `!recheck [group]` | `recheck [group]` | `recheck [group]` |
| 变基 | `/rebase group num` | `!rebase group num` | `rebase group num` | `rebase group num` |
| 摘樱桃 | `/cherrypick group num branch` | `!cherry-pick group num branch` | `cherry-pick group num branch` | `cherry-pick group num branch` |
| 统计 | `/stats` | `!stats` | `stats` | `stats` |
| 配置 | `/config` | `!config` | `config` | `config` |
| 添加用户 | `/adduser user pass role` | `!adduser user pass role` | `adduser user pass role` | `adduser user pass role` |
| API 密钥 | `/apikey new name role` | `!apikey new name role` | `apikey new name role` | `apikey new name role` |
| 版本 | `/version` | `!version` | `version` | `version` |

## 内部 API 调用模式

所有四个机器人在执行复杂操作（如用户管理、API Key 管理、rebase、cherry-pick）时，都通过 HTTP 调用 Asika 的内部 API。这些调用的模式完全一致：使用 `auth.GenerateInternalToken()` 生成的内部 JWT token 通过 `Authorization: Bearer` 头传递。几种典型的内部 API 调用：

```
用户管理:   POST/DELETE /api/v1/users
API Key:   POST/DELETE /api/v1/apikeys
Rebase:     POST /api/v1/repos/{group}/prs/{num}/rebase
Cherry-pick: POST /api/v1/repos/{group}/prs/{num}/cherry-pick
Usage:      GET /api/v1/usage
Stats:      GET /api/v1/stats?period=30
```

所有机器人都将内部 API 地址构造为 `http://localhost{cfg.Server.Listen}{path}`，这要求机器人在 Asika daemon 进程中运行（或网络可达）。

## Bot 启动流程差异

| 机器人 | Start() 做什么 | 需要外部注入 | 依赖注入方式 |
|--------|---------------|------------|------------|
| Telegram | `registerCommands()` → `registerBotMenu()` → `bot.Start()` | bot 实例 | 构造函数参数 |
| Feishu | 仅记录日志（由 HTTP 回调驱动） | 无（通过包级 `InitFeishuBot` 注入） | 包级全局变量 |
| Discord | `session.AddHandler()` → `session.Open()` | session | `SetSession()` |
| Slack | `socketClient.Run()` | socket client, clients, queueMgr, syncer, spamDetector | 多个 `SetXxx()` 方法 |

Feishu 机器人是最特殊的：它的 `Start()` 实际上什么都不做，因为它完全由 HTTP 回调驱动。Discord 和 Slack 都采用了先创建 Bot 再注入依赖的模式（setter injection），而 Telegram 在构造函数中接收所有依赖（constructor injection）。Slack 的 setter 是最多的，有 5 个 `SetXxx()` 方法。

## Bot 错误处理对比

所有机器人的错误处理模式高度一致：
1. **PR 操作错误**：记录 `db.AppendAuditLog("error", ...)`，然后向用户返回错误信息
2. **队列操作错误**：使用 `slog.Warn` 记录，不中断主流程
3. **通知失败**：使用 `slog.Warn` 记录，降级忽略
4. **API 调用错误**：向用户返回 `"Failed: ..."` 格式消息

Telegram 在回调中有一个特殊处理：当错误消息超过 200 个字符时，会被截断到 197 字符后加 `"..."`，以满足 Telegram 回调响应长度限制。

## Notifier 集成

每个机器人对应的 Notifier 类型：

| 机器人 | Notifier 类型 | 发送方法 |
|--------|--------------|---------|
| Telegram | `notifier.TelegramNotifier` | `Send(ctx, title, body)` |
| Feishu | `notifier.FeishuNotifier` | `Send(ctx, title, body)` |
| Discord | `notifier.DiscordNotifier` | `Send(ctx, title, body)` |
| Slack | `notifier.SlackBotNotifier` | `Send(ctx, title, body)` |

在 `commands_pr.go` 中，当执行 revert 操作后，所有机器人都会通过 `b.notifier.Send()` 发送一条带有标题 `[Revert] PR #NN reverted` 的通知消息。同样，当标记 spam 时，也会发送标题为 `[Spam Alert] PR #NN by author` 的通知。这些通知通过 notifier 接口发送到对应的平台。

## 命令处理器的内部 API 调用详解

所有机器人在执行 PR 操作（approve、close、reopen）时，都遵循以下流程：

1. **参数解析**：从消息中提取 repo_group 和 PR ID/Number
2. **PR 查找**：通过 `commonutil.GetPRByID()` 在 bbolt 数据库中查找 PRRecord
3. **配置查找**：通过 `config.GetRepoGroupByName()` 获取 repo group 配置
4. **平台客户端获取**：通过 `b.clients[platforms.PlatformType(pr.Platform)]` 获取对应的平台客户端
5. **owner/repo 解析**：通过 `config.GetOwnerRepoFromGroup()` 从 group 配置中解析 owner 和 repo 名称
6. **API 调用**：调用 `client.ApprovePR(ctx, owner, repo, pr.PRNumber)` 等平台 API
7. **数据持久化**：更新 PR 状态并通过 `db.PutPRWithIndex()` 写回 bbolt
8. **队列操作**：如为 approve 操作，尝试加入合并队列并触发 `queueMgr.CheckQueue()`
9. **审计日志**：通过 `db.AppendAuditLog()` 记录审计信息
10. **通知**：如为 revert/spam 等操作，通过 `b.notifier.Send()` 发送通知

```mermaid
flowchart TD
    MSG[收到命令消息] --> PARSE[解析 repo_group 和 pr_id]
    PARSE --> GET_PR[commonutil.GetPRByID]
    GET_PR --> CHECK_PR{PR 存在?}
    CHECK_PR -->|No| ERR_PR["PR not found."]
    CHECK_PR -->|Yes| GET_GROUP[config.GetRepoGroupByName]
    GET_GROUP --> CHECK_GROUP{Group 存在?}
    CHECK_GROUP -->|No| ERR_GRP["Repo group not found."]
    CHECK_GROUP -->|Yes| GET_CLIENT[获取 Platform Client]
    GET_CLIENT --> CHECK_CLIENT{Client 存在?}
    CHECK_CLIENT -->|No| ERR_CLI["No client for platform"]
    CHECK_CLIENT -->|Yes| RESOLVE[config.GetOwnerRepoFromGroup]
    RESOLVE --> PLATFORM_CALL[调用 Platform API]
    PLATFORM_CALL --> CHECK_ERR{Error?}
    CHECK_ERR -->|Yes| AUDIT_LOG[AppendAuditLog error]
    AUDIT_LOG --> ERR_MSG["返回错误信息给用户"]
    CHECK_ERR -->|No| UPDATE_DB[更新 PR 状态 + db.PutPRWithIndex]
    UPDATE_DB --> QUEUE{需要入队?}
    QUEUE -->|Yes| ADD_QUEUE[queueMgr.AddToQueue]
    ADD_QUEUE --> TRIGGER[go queueMgr.CheckQueue]
    QUEUE -->|No| AUDIT_OK[AppendAuditLog info]
    TRIGGER --> AUDIT_OK
    AUDIT_OK --> NOTIFY{需要通知?}
    NOTIFY -->|Yes| SEND_NOTIF[b.notifier.Send]
    NOTIFY -->|No| SUCCESS[返回成功消息]
    SEND_NOTIF --> SUCCESS
```

## 每个机器人的详细描述

### Telegram 机器人详细描述（40+ 行）

Telegram 机器人是 Asika 四个聊天机器人中功能最完整的实现。它基于 `telebot.v3` 库（即 gopkg.in/telebot.v3），采用长轮询（Long Polling）模式与 Telegram Bot API 通信。机器人启动流程为：`NewBot` 构造函数接收所有依赖（bot 实例、配置、平台客户端映射、队列管理器、同步器、垃圾检测器、通知器、三个角色的 ID 列表），生成内部 JWT token，然后 `Start()` 方法依次调用 `registerCommands()` 注册所有命令处理器、`registerBotMenu()` 注册 Telegram 机器人菜单（通过 `SetCommands` 设置 20+ 个带描述的斜杠命令），最后启动 `go b.bot.Start()` 开始轮询。Telegram 的独特优势在于其内联按钮系统（Inline Keyboard Markup），通过 `telebot.OnCallback` 处理器监听按钮点击事件，在 `handleCallback` 中解析回调数据前缀（approve:/close:/reopen:/spam:/revert:/prs_page:）来执行对应操作。这使得 Telegram 的用户体验最为流畅——用户查看 PR 详情时可直接点击按钮审批或关闭，无需手动输入命令。自动删除机制通过 `time.AfterFunc(60*time.Second, func() { b.bot.Delete(msg) })` 实现。RBAC 使用 `map[int64]bool` 存储用户 ID，int64 类型对应 Telegram 的用户 ID 格式。

### Feishu 机器人详细描述（40+ 行）

飞书机器人采用与 Telegram 完全不同的架构。它基于 `larksuite/oapi-sdk-go/v3` SDK，但 Asika 的实现并没有直接使用 SDK 的完整事件处理框架，而是采用了更轻量的 HTTP 回调模式。飞书机器人的核心入口是 `FeishuEventHandler`——一个 Gin HTTP 处理器函数，绑定在 `POST /api/v1/feishu/event` 路由上。这个处理器函数是一个包级函数（非方法），通过全局变量 `feishuBotHandler` 间接调用实际的 Bot 处理器。这种设计使得 HTTP 路由注册不依赖于 Feishu 包的编译时导入——daemon 的 server 包只需调用 `InitFeishuBot(handler)` 即可将 Bot 注入。飞书机器人启动时 `Start()` 什么都不做（仅记录日志），因为它的所有事件处理完全由 HTTP 调用驱动。飞书事件处理需要处理两种事件类型：`url_verification`（URL 验证质询，需要返回 challenge 字段）和 `im.message.receive_v1`（实际的消息事件）。飞书机器人的 RBAC ID 来自配置文件中的 `cfg.Feishu.AdminIDs`、`cfg.Feishu.OperatorIDs` 和 `cfg.Feishu.ViewerIDs`，而非通过构造函数参数传递。飞书执行命令时采用 `processCommand` 方法进行文本匹配，支持 "help" 和 "/help" 两种格式。API Key 私信功能需要通过 Feishu Open API 的三个步骤完成：获取 tenant_access_token、发送消息、计划删除。

### Discord 机器人详细描述（40+ 行）

Discord 机器人基于 `discordgo` 库，通过 Discord 的 WebSocket Gateway 协议与 Discord API 进行实时通信。机器人启动时调用 `session.Open()` 建立持久的 WebSocket 连接，然后通过 `session.AddHandler(b.handleMessageCreate)` 注册消息创建事件处理器。与 Telegram 的轮询不同，WebSocket Gateway 是持久连接，服务器主动推送事件，延迟更低。Discord 命令统一使用 `!` 前缀，这有助于将机器人命令与普通聊天消息区分开来。消息处理器 `handleMessageCreate` 的入口检查链为：排除机器人自身消息 → `requireAdmin` 验证 → `strings.Fields` 拆解消息 → `strings.ToLower` 标准化命令 → switch 分发到对应的 `handleXxx` 方法。如果命令以 `!` 开头但不在已知列表中，返回 "Unknown command" 提示；如果消息不以 `!` 开头，则静默忽略。Discord 的 RBAC 有一个重要差异：入口处仅调用 `requireAdmin(m.Author.ID)`，这意味着非 admin 用户的所有消息都会被忽略。这与 Telegram 的 per-command 权限检查不同——Telegram 的 `/prs` 和 `/help` 等命令对 viewer 也是开放的。Discord 的 session 需要通过 `SetSession()` 注入，允许调用者在创建 Bot 后配置 Intents 和其他参数。Discord 的 API Key 私信投递使用 `s.UserChannelCreate(m.Author.ID)` 创建私信频道后发送，2 分钟后自动删除。

### Slack 机器人详细描述（40+ 行）

Slack 机器人基于 `slack-go/slack` 库，使用 Socket Mode 进行通信。Socket Mode 是 Slack 推荐的新一代事件接收方式，它通过 WebSocket 连接替代了传统的 Events API HTTP 回调，使得机器人可以在没有公网 HTTP 端点的情况下运行。Slack 机器人的核心入口是 `socketClient.Run()`，它在 goroutine 中启动一个 WebSocket 事件循环。事件的顶层分发在 `handleEvent` 方法中：当事件类型为 `socketmode.EventTypeEventsAPI` 时，首先调用 `client.Ack(*evt.Request)` 确认收到事件，然后解析事件数据。Slack 的消息格式有两种情况：直接 `slack.MessageEvent`（当消息为简单格式时）和 `event_callback` 包裹的嵌套格式。`handleEvent` 会尝试解析这两种格式，最终统一交给 `handleMessage` 处理。Slack 机器人没有命令前缀，用户直接发送 `help`、`prs`、`approve` 等文字即可。`handleMessage` 中的 RBAC 检查为 `isOperator` 级别——低于 operator 的用户消息会被丢弃。Slack 的 Bot 采用完全的 setter 注入模式，有 5 个 `SetXxx()` 方法用于注入各种依赖。这与 Telegram 的构造函数注入和 Discord 的部分 setter 注入形成对比。Slack 的 API Key 处理是最不安全的——密钥直接在频道中显示，虽然有 `deleteSlackMessage` 方法存在，但在 `doAPIKeyAPI` 中并未实际调用。

## 每个机器人的 Stop 方法

所有四个机器人的 `Stop()` 方法都遵循相同的模式：先关闭 `stop` channel（用于通知 goroutine 停止），然后关闭底层连接，最后记录停止日志。

```go
// Telegram
func (b *Bot) Stop() {
    close(b.stop)
    if b.bot != nil { b.bot.Stop() }
    slog.Info("telegram bot stopped")
}

// Feishu
func (b *Bot) Stop() {
    close(b.stop)
    slog.Info("feishu bot stopped")
}

// Discord
func (b *Bot) Stop() {
    close(b.stop)
    if b.session != nil { b.session.Close() }
    slog.Info("discord bot stopped")
}

// Slack
func (b *Bot) Stop() {
    close(b.stop)
    slog.Info("slack bot stopped")
}
```

Feishu 和 Slack 的 `Stop()` 没有显式关闭网络连接（Feishu 是无状态的 HTTP 回调，Slack 的 `socketClient` 关闭由外部管理），而 Telegram 调用 `bot.Stop()`、Discord 调用 `session.Close()` 来关闭长连接。

## 平台客户端获取方式对比

| 机器人 | 获取方法 | 实现 |
|--------|---------|------|
| Telegram | `b.clients[platforms.PlatformType(pr.Platform)]` | 直接 map 查找 |
| Feishu | `b.getClient(platform)` → `b.clients[platforms.PlatformType(platform)]` | 封装方法 |
| Discord | `b.getClientForPlatform(pr.Platform)` → `b.clients[platforms.PlatformType(platform)]` | 封装方法 + nil 检查 |
| Slack | `b.getClientForPlatform(pr.Platform)` → `b.clients[platforms.PlatformType(platform)]` | 封装方法 + nil 检查 |

Telegram 直接访问 map，Feishu/Discord/Slack 都提供了封装方法。

## Event 记录方式对比

当执行 PR 操作时，各机器人在事件记录上的差异：

| 机器人 | 事件记录方式 | Actor 取值 |
|--------|------------|-----------|
| Telegram | `pr.Events = append(pr.Events, models.PREvent{...})` | `c.Sender().Username` 或 `c.Sender().ID` |
| Feishu | `pr.Events = append(pr.Events, models.PREvent{...})` | `senderID`（即 Feishu user_id） |
| Discord | `pr.Events = append(pr.Events, models.PREvent{...})` | `m.Author.Username` |
| Slack | `pr.Events = append(pr.Events, models.PREvent{...})` | `ev.User`（Slack user ID） |

各机器人都在 `commands_pr.go` 中的 approve 操作实现了事件记录（在 `callbackApprove` 或 `doApprove` 中），但 close/reopen/spam 操作的事件记录实现各有不同。

## 关闭操作差异

close 命令在各机器人中的实现细节不同：

- **Telegram**：通过 `callbackClose` 内联选择器让用户选择关闭原因（duplicate/invalid/wontfix/stale 或 Custom），然后通过 `handleCloseReasonCallback` 处理选择结果，在 PR 上添加原因标签
- **Feishu**：在 `doClose` 中支持可选的原因参数，将其作为标签添加到 PR 上
- **Discord**：在 `handleClosePR` 中支持可选的原因参数，同样将其作为标签添加
- **Slack**：在 `handleClosePR` 中支持可选的原因参数，将其作为标签添加

Telegram 的交互式关闭原因是其内联按钮系统的典型应用——其他三个机器人只能通过命令参数传递原因。

## Additional RBAC Methods

所有机器人除了 `isAdmin`、`isOperator`、`isViewer` 和 `getUserRole` 四个核心 RBAC 方法外，还有 `requireAdmin` 和 `requireOperator` 用于在命令处理器中进行权限校验。Telegram 的 `requireAdmin` 在返回 false 时会自动调用 `c.Send("Access denied.")` 向用户发送提示，而 Discord 和 Slack 的 `requireAdmin`/`requireOperator` 仅返回布尔值，由调用者决定如何处理拒绝情况。

## 审计日志集成

所有机器人在执行关键操作后都会通过 `db.AppendAuditLog()` 写入审计日志。审计日志包含操作级别（info/warn/error）、操作描述、以及详细上下文信息。这是各机器人操作审计追踪的一致模式。

```go
// Telegram approve 审计日志示例
db.AppendAuditLog("info", "PR approved", map[string]interface{}{
    "pr_number": pr.PRNumber,
    "repo_group": pr.RepoGroup,
    "platform": pr.Platform,
    "actor": "telegram",
    "added_to_queue": addedToQueue,
})

// Telegram error 审计日志示例  
db.AppendAuditLog("error", "PR approve failed", map[string]interface{}{
    "pr_number": pr.PRNumber,
    "repo_group": pr.RepoGroup,
    "platform": pr.Platform,
    "actor": "telegram",
    "error": err.Error(),
})
```

### 各操作的审计日志级别

| 操作 | 成功级别 | 失败级别 | 包含字段 |
|------|---------|---------|---------|
| approve | info | error | pr_number, repo_group, platform, actor, added_to_queue |
| close | info | error | pr_number, repo_group, platform, actor, reason(可选) |
| reopen | info | error | pr_number, repo_group, platform, actor |
| revert | info | error | pr_number, repo_group, platform, actor, revert_pr_number |
| spam | warn | error | pr_number, repo_group, platform, actor |

所有机器人的审计日志 `actor` 字段取值分别为：
- **Telegram**: 固定字符串 `"telegram"`
- **Feishu**: 固定字符串 `"feishu"`
- **Discord**: 固定字符串 `"discord"`
- **Slack**: 固定字符串 `"slack"`

## 垃圾作者追踪

当机器人执行 spam 操作时，所有四个机器人都实现了垃圾作者追踪机制，通过 `db.GetSpamAuthor()` 和 `db.PutSpamAuthor()` 更新作者在黑名单中的计数：

```go
existing, _ := db.GetSpamAuthor(pr.Author, pr.Platform)
if existing != nil {
    existing.Count++
    existing.LastSeen = time.Now()
    db.PutSpamAuthor(existing)
} else {
    db.PutSpamAuthor(&models.SpamAuthor{
        Author:    pr.Author,
        Platform:  pr.Platform,
        FirstSeen: time.Now(),
        LastSeen:  time.Now(),
        Count:     1,
    })
}
```

同时 spam 操作在关闭 PR 后会触发 notifier 发送垃圾警报通知，包含 PR 标题、作者、操作平台等信息。Telegram 和 Discord 的 spam 通知会附加 `[Spam Alert]` 标题并标明通过 Telegram/Discord 标记的信息。Feishu 和 Slack 发送类似的格式。

## 配置查看功能对比

| 机器人 | 命令 | 显示内容 | 返回格式 |
|--------|------|---------|---------|
| Telegram | `/config` | Server, CPU Threads, DB, Events, Spam, Notify, Label Rules, Repo Groups | HTML 格式化 |
| Feishu | `config` | Server, CPU Threads, DB, Events, Spam, Repo Groups, Notify Channels | 纯文本 |
| Discord | `!config` | Server, CPU Threads, DB, Events, Spam, Notify, Label Rules, Repo Groups | Markdown 粗体 |
| Slack | `config` | Listen, Mode, CPU Threads, Repo Groups | Markdown 粗体（内容最少） |

Telegram 和 Discord 显示的内容最完整（包括 Label Rules），Slack 显示的内容最精简（7 个字段）。

## 统计数据展示对比

| 机器人 | 命令 | 显示指标 | 分组展示 |
|--------|------|---------|---------|
| Telegram | `/stats` | DORA 4 项 + Overview 5 项 | 按 Repo Group 和 Platform |
| Feishu | `stats` | DORA 4 项 + Overview 5 项 | 按 Repo Group 和 Platform |
| Discord | `!stats` | DORA 4 项 + Overview 5 项 | 按 Repo Group 和 Platform |
| Slack | `stats` | DORA 4 项 + Overview 5 项 | 按 Repo Group 和 Platform |

所有机器人的 stats 功能实现完全一致，都通过调用本地 API `GET /api/v1/stats?period=30` 获取数据。DORA 四项指标包括：部署频率（Deployments/Day）、前置时间（Lead Time）、变更失败率（Failure Rate）、平均恢复时间（MTTR）。

## 系统资源查看对比

| 机器人 | 命令 | CPU 指标 | 内存指标 | 额外信息 |
|--------|------|---------|---------|---------|
| Telegram | `/usage` | CPU%, Cores, Goroutines, PID | Alloc, Total, Sys, GOMEMLIMIT | Emoji 图标 |
| Feishu | `usage` | CPU%, Cores, Goroutines, PID | Alloc, Total, Sys, GOMEMLIMIT | 纯文本 |
| Discord | `!usage` | CPU%, Cores, Goroutines, PID | Alloc, Total, Sys, GOMEMLIMIT | Emoji 图标 |
| Slack | `usage` | CPU%, Cores, Goroutines, PID | Alloc, Total, Sys, GOMEMLIMIT | Emoji 图标 |

所有机器人都通过调用本地 API `GET /api/v1/usage` 获取数据，且都使用 `formatMemMB` 辅助函数进行内存格式化（≥1024MB 显示为 GB）。

## Rebase 操作实现对比

Rebase 操作在所有机器人中都是通过 HTTP 调用内部 API 实现的，而非直接调用平台客户端的 rebase 方法。这是因为 rebase 是一个异步操作，需要 Asika 内部的 git 操作来完成。

```mermaid
sequenceDiagram
    participant USER as User
    participant BOT as Bot
    participant API as Asika API
    participant GIT as Git Platform

    USER->>BOT: rebase/!rebase/rebase
    BOT->>BOT: requireAdmin/requireOperator
    BOT->>BOT: 查找 PR + 验证 State=open
    BOT->>GIT: GetPRBranchInfo (检查 MaintainerCanModify)
    GIT-->>BOT: BranchInfo
    BOT->>BOT: 检查 MaintainerCanModify
    Note over BOT: false → "请作者启用 maintainer 编辑"
    BOT->>API: POST /api/v1/repos/{group}/prs/{num}/rebase
    Note over BOT: 使用 internalToken 认证
    API-->>BOT: {"success":true,"message":"..."}
    BOT-->>USER: 显示结果
```

Cherry-pick 操作也完全采用相同的内部 API 调用模式，区别在于请求需要附加 `{"target_branch": "..."}` JSON body。

## 四种传输方式的架构对比图

```mermaid
flowchart LR
    subgraph "Long Polling (Telegram)"
        TG_BOT[Telegram Bot] -->|poll| TG_API[Telegram API Server]
        TG_API -->|response| TG_BOT
    end

    subgraph "HTTP Callback (Feishu)"
        FS_API[Feishu API Server] -->|POST event| FS_SRV[Asika HTTP Server]
        FS_SRV -->|200 JSON| FS_API
    end

    subgraph "WebSocket Gateway (Discord)"
        DC_BOT[Discord Bot] -->|WebSocket connect| DC_GW[Discord Gateway]
        DC_GW -->|push events| DC_BOT
    end

    subgraph "Socket Mode (Slack)"
        SL_BOT[Slack Bot] -->|WebSocket connect| SL_SM[Slack Socket Mode]
        SL_SM -->|push events| SL_BOT
    end

    TG_BOT --> CORE[Asika Core]
    FS_SRV --> CORE
    DC_BOT --> CORE
    SL_BOT --> CORE
```

四种传输方式各有优劣：Long Polling 实现简单但延迟较高；HTTP Callback 实时性最好但需要公网端点；WebSocket Gateway 和 Socket Mode 都是持久连接模式，延迟低但需要处理重连逻辑。

## 内部 Token 生成

所有机器人在 `NewBot` 构造函数中都通过 `auth.GenerateInternalToken()` 生成一个内部 JWT token，用于调用 Asika 内部 API 时的身份认证。这个 token 的生成方式与其他用户 token 相同，但仅用于机器人与 Asika daemon 之间的本机通信。

```go
token, _ := auth.GenerateInternalToken()
```

四种机器人的 token 使用方式完全一致：
- 在 HTTP 请求中设置 `req.Header.Set("Authorization", "Bearer "+b.internalToken)`
- 用于用户管理、API Key 管理、rebase、cherry-pick、stats、usage 等内部 API
- token 在 Bot 实例的生命周期内保持不变

## 机器人消息格式化对比

不同机器人平台支持的消息格式不同，各机器人在回复消息时使用了平台的特定格式化功能：

| 机器人 | 格式化方式 | 支持特性 |
|--------|-----------|---------|
| Telegram | HTML (`telebot.ModeHTML`) | `<b>`, `<i>`, `<code>`, `<pre>`, `<a>` |
| Feishu | 纯文本 | 无格式化，Markdown 不可用 |
| Discord | Markdown (`**bold**`) | `**bold**`, `*italic*`, `` `code` `` |
| Slack | Markdown (`*bold*`) | `*bold*`, `_italic_`, `` `code` `` |

Telegram 的 HTML 格式化能力最强，Feishu 的纯文本限制意味着其机器人回复最为朴素。

## 超长 PR Body 处理

所有机器人在显示 PR 详情时都采用了相同的截断策略：只显示 PR Body 的前 5 行，后续部分以 `...` 省略。

```go
if found.Body != "" {
    lines := strings.Split(found.Body, "\n")
    if len(lines) > 5 {
        desc = strings.Join(lines[:5], "\n") + "\n..."
    } else {
        desc = found.Body
    }
}
```

该截断逻辑在所有四个机器人的 `handleShowPR`/`showPRText` 实现中完全一致。

## 可用 Action 提示

各机器人在显示 PR 详情后，会根据 PR 状态（open/closed/spam/merged）显示可用的操作提示：

- **open**: approve, close [reason], spam, rebase
- **closed/spam**: reopen
- **merged**: revert, cherry-pick <target_branch>

Telegram 的提示是通过内联按钮实现的（交互式点击），而 Discord/Slack/Feishu 仅以文字形式显示可用命令列表。

## 四个机器人的总体对比总结

Telegram 机器人在功能丰富度和用户体验上是最全面的实现，拥有内联按钮、API Key 安全投递、自动删除、HTML 格式化回复等特性。Feishu 机器人采用独特的 HTTP 回调模式，虽然交互方式最朴素（纯文本），但其无状态架构使它与 Asika 的 HTTP 服务器深度集成。Discord 机器人使用 WebSocket Gateway 提供实时通信，但默认的 admin-only RBAC 策略最为严格。Slack 机器人采用 Socket Mode 无需公网端点，但命令无前缀的设计使得它无法区分普通消息和命令。

```mermaid
quadrantChart
    title 机器人功能覆盖度
    x-axis "基础功能" --> "高级功能"
    y-axis "简单部署" --> "复杂部署"
    quadrant-1 "推荐方案"
    quadrant-2 "需要增强"
    quadrant-3 "最小可行"
    quadrant-4 "功能丰富"
    Telegram: [0.7, 0.8]
    Discord: [0.6, 0.6]
    Slack: [0.5, 0.5]
    Feishu: [0.4, 0.7]
```

从部署复杂度看，Telegram（长轮询）和 Discord（WebSocket）需要管理长连接状态，Feishu（HTTP 回调）和 Slack（Socket Mode）更简单。从功能丰富度看，Telegram 凭借内联按钮系统遥遥领先。

## 机器人代码生成模式

在 Asika 代码库中，所有四个机器人的命令处理器生成了大量模式相同的代码。例如 approve 操作在四个平台中都有重复的 `GetPRByID` → `GetRepoGroupByName` → `getClient` → `GetOwnerRepoFromGroup` → `client.ApprovePR` → `db.PutPRWithIndex` → `queueMgr.AddToQueue` 流水线。这种模式重复是 Asika 当前代码库的一个特点，如果未来引入代码生成工具（如 Go generics 或代码生成器），可以大幅减少重复代码量。

对于每个新 PR 操作（如将来可能添加的 "merge" 或 "hold"），需要在所有四个平台的 `commands_pr.go` 中添加对应的处理器，并在 all 命令菜单/帮助文本中添加条目。这是维护机器人功能平等的必要开销。

## 四个机器人的 Stop 流程对比

```mermaid
sequenceDiagram
    participant APP as Application
    participant TG as Telegram
    participant FS as Feishu
    participant DC as Discord
    participant SL as Slack

    APP->>TG: Stop()
    TG->>TG: close(b.stop)
    TG->>TG: bot.Stop()
    TG-->>APP: stopped

    APP->>FS: Stop()
    FS->>FS: close(b.stop)
    FS-->>APP: stopped

    APP->>DC: Stop()
    DC->>DC: close(b.stop)
    DC->>DC: session.Close()
    DC-->>APP: stopped

    APP->>SL: Stop()
    SL->>SL: close(b.stop)
    SL-->>APP: stopped
```

Feishu 和 Slack 的 Stop 最轻量（仅关闭 channel），Telegram 和 Discord 还需要关闭网络连接。

## Adding a New Bot

The pattern for adding a new chat platform is:

1. Create the package under `daemon/platform/<name>/`
2. Implement a `Bot` struct with config, clients, queue manager, syncer, and RBAC maps
3. Implement `Start()` and `Stop()` methods
4. Register command handlers that map to the platform's message format
5. Create a notifier implementation in `common/notifier/`
6. Wire everything together in the daemon bootstrap
