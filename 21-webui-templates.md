# WebUI Templates & i18n

## Template Embedding

`daemon/templates/embed.go`:
```go
//go:embed *.html
var FS embed.FS
```

## Template List (19 files)

| File                  | Purpose                                     |
|-----------------------|---------------------------------------------|
| `index.html`          | Landing/home page                           |
| `dashboard.html`      | Main dashboard with PR stats                |
| `pr_list.html`        | PR listing with filters                     |
| `pr_detail.html`      | Single PR detail view                       |
| `layout.html`         | Base layout shell                           |
| `login.html`          | Authentication/login page                   |
| `config.html`         | System configuration editor                 |
| `settings.html`       | User settings panel                         |
| `users.html`          | User management page                        |
| `queue.html`          | Merge queue view                            |
| `reports.html`        | Report history and generation               |
| `notifications.html`  | Notification settings                       |
| `spaces.html`         | Repo group / space management               |
| `team.html`           | Team stats and contributors                 |
| `audit.html`          | Audit log viewer                            |
| `apikeys.html`        | API key management                          |
| `wizard.html`         | Setup wizard (first-run)                    |
| `usage.html`          | System resource usage (CPU/memory)          |
| `embed.go` / `embed_test.go` | Embedding logic and tests          |

## i18n (`common/i18n/i18n.go`)

- **Embedded**: `//go:embed locales/*` loads `en.json` and `zh.json` at init
- **Key count**: `en.json` = 227 keys, `zh.json` = 232 keys
- **API**: `T(key, args...)` — translates with `fmt.Sprintf`-style args
- **Fallback**: If key not found in current locale, falls back to `"en"`. If still missing, returns the raw key.
- **Locale selection**: `SetLocale(locale)`, `ParseAcceptLanguage(header)` for HTTP content negotiation
- **Default**: English (`"en"`)
- **Template usage**: `{{t "key"}}`
