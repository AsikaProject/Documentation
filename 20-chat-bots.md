# Chat Bots

Each bot lives in `daemon/platform/<name>/`. Shared helpers in `common/platformutil/`.

## Telegram (`daemon/platform/telegram/bot.go`)

- **Library**: `gopkg.in/telebot.v3`
- **Prefix**: `/` (e.g. `/prs`, `/approve`, `/help`)
- **Transport**: Long polling (`bot.Start()`)
- **RBAC**: `adminIDs`/`operatorIDs`/`viewerIDs` as `map[int64]bool`
- **Inline UI**: `telebot.OnCallback` for inline buttons
- **API keys**: `/apikey` command for DM-based key management
- **Internal token**: `auth.GenerateInternalToken()` for API access

## Feishu (`daemon/platform/feishu/feishu.go`)

- **Library**: `github.com/larksuite/oapi-sdk-go/v3`
- **Prefix**: None (no command prefix)
- **Transport**: HTTP callback via Gin (`POST /api/v1/feishu/event`)
- **Handler**: `FeishuBotHandler` interface, registered via `InitFeishuBot()`
- **No RBAC**: Relies on Feishu event callback signature verification

## Discord (`daemon/platform/discord/bot.go`)

- **Library**: `github.com/bwmarrin/discordgo`
- **Prefix**: `!` (e.g. `!prs`, `!approve`, `!help`)
- **Transport**: WebSocket Gateway (`session.Open()`)
- **RBAC**: `adminIDs`/`operatorIDs`/`viewerIDs` as `map[string]bool`
- **Handler**: `handleMessageCreate` → message content parsing
- **Unknown commands**: responds with usage hint

## Slack (`daemon/platform/slack/bot.go`)

- **Library**: `github.com/slack-go/slack` + `slack/socketmode`
- **Prefix**: None (bare words: `prs`, `approve`, `help`)
- **Transport**: Socket Mode (`socketClient.Run()`)
- **RBAC**: `adminIDs`/`operatorIDs`/`viewerIDs` as `map[string]bool`
- **Handler**: `handleEvent` → `handleMessage` (skips bot messages, empty text)
- **Set methods**: `SetSocketClient`, `SetClients`, `SetQueueManager`, `SetSyncer`, `SetSpamDetector`

## Comparison

| Feature          | Telegram                     | Feishu                    | Discord                       | Slack                           |
|------------------|------------------------------|---------------------------|-------------------------------|---------------------------------|
| Library          | `telebot.v3`                 | `larksuite SDK v3`        | `discordgo`                   | `slack-go` + `socketmode`      |
| Command prefix   | `/`                          | none                      | `!`                           | none                            |
| Transport        | Long polling                 | HTTP callback (Gin)       | WebSocket Gateway             | Socket Mode                     |
| User ID type     | `int64`                      | —                         | `string`                      | `string`                        |
| RBAC roles       | admin/operator/viewer        | —                         | admin/operator/viewer         | admin/operator/viewer           |
| Inline UI        | Callback buttons             | —                         | —                             | —                               |
| API key mgmt     | `/apikey` DM                 | —                         | `!apikey`                     | `apikey`                        |
