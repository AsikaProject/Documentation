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
| DM API key | Yes (send via DM) | No | No | No |
| Auto-delete API key DM | Yes (after 60s) | N/A | N/A | N/A |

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

The Telegram bot is the most feature-rich of the four, leveraging `telebot.v3`'s callback query system for interactive buttons.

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

The Telegram bot supports API key via `/apikey new` command. The generated key is sent directly to the user in a private message, and the message is **automatically deleted after 60 seconds** for security:

```go
// Send API key via DM
msg, _ := b.bot.Send(c.Sender(), "Your API key: "+key)
// Auto-delete after 60 seconds
time.AfterFunc(60*time.Second, func() {
    b.bot.Delete(msg)
})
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

The Feishu bot uses [larksuite oapi-sdk-go](https://github.com/larksuite/oapi-sdk-go) and communicates via HTTP callbacks rather than long-lived connections.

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

Commands arrive as Feishu message events. The handler parses the message text and dispatches based on content. Unlike Telegram/Discord/Slack, there is no fixed command prefix — the parsing happens inside the `HandleEvent` implementation.

### Limitations vs Other Bots

- **No inline buttons**: Feishu messages are plain text responses
- **No DM cleanup**: API keys are sent without auto-deletion
- **HTTP only**: No WebSocket or long polling; relies on Feishu's event subscription system

## Discord Bot

The Discord bot uses [discordgo](https://github.com/bwmarrin/discordgo) and the `!` command prefix.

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

### RBAC

The Discord bot has a notable difference: by default, it requires **admin** role for commands, not just operator:

```go
func (b *Bot) handleMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
    if !b.requireAdmin(m.Author.ID) {
        return
    }
    // ...
}
```

## Slack Bot

The Slack bot uses [slack-go/slack](https://github.com/slack-go/slack) with **Socket Mode** for real-time event handling.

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

| Bot | Default when no IDs configured | Admin check | Operator check |
|-----|-------------------------------|-------------|----------------|
| Telegram | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin |
| Feishu | Varies by implementation | Same pattern | Same pattern |
| Discord | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin |
| Slack | Open (anyone) | `adminIDs[userID]` | `operatorIDs[userID]` or admin |

All bots share the same RBAC logic in their `isAdmin()` and `isOperator()` methods: when all three ID maps are empty, the bot is open. When IDs are configured, the hierarchy is admin > operator > viewer.

## Adding a New Bot

The pattern for adding a new chat platform is:

1. Create the package under `daemon/platform/<name>/`
2. Implement a `Bot` struct with config, clients, queue manager, syncer, and RBAC maps
3. Implement `Start()` and `Stop()` methods
4. Register command handlers that map to the platform's message format
5. Create a notifier implementation in `common/notifier/`
6. Wire everything together in the daemon bootstrap
