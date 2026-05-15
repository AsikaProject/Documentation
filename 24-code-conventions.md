# Code Conventions

## Error Handling

| Path            | Rule                                           |
|-----------------|------------------------------------------------|
| **Critical**    | PR writes, sync records, index creation → propagate errors up the call chain with `fmt.Errorf("context: %w", err)` |
| **Non-critical**| Dedup, audit indexes, sync history → log with `slog.Error` and degrade gracefully. Never silently swallow. |
| **Cache reads** | Fail-open — return default/empty on error, never block callers. |

## Logging

- Use `log/slog` for structured logging.
- No `fmt.Println` in server code.

## i18n

- User-facing strings use `{{t "key"}}` in HTML templates.
- Translation files: `common/i18n/locales/en.json`, `common/i18n/locales/zh.json`.
- Default locale: English.

## Database

- Use `PutPRWithIndex` when storing PRs (maintains indices automatically).
- Use `BucketForEachPrefix` for group-scoped queries.
- Storage backend: `go.etcd.io/bbolt`.

## Permissions

- HTTP handlers check `RequirePermission`.
- Bot handlers check permissions at the command level per role (admin/operator/viewer).
- Bot RBAC: `adminIDs`, `operatorIDs`, `viewerIDs` per bot.

## Platform Bots

- Each bot lives in `daemon/platform/<name>/`.
- Shared helper functions in `common/platformutil/`: `GetPRByID`, `Truncate`, `InactivityDays`, `HasLabelStr`, `ParseInt`.
- Notifier types in `common/notifier/`: smtp, telegram, discord, slack, slack_bot, feishu, webhook, msteams, dingtalk, wecom.
