# Web UI Templates & Internationalization

The Asika daemon includes a built-in web user interface for browser-based PR management. The UI is served directly from the asikad binary — all HTML templates are embedded at compile time using Go's `//go:embed` directive.

## Embedding Strategy

Templates are embedded using Go 1.16+ `embed.FS`:

```go
package templates

import "embed"

//go:embed *.html
var FS embed.FS
```

The `//go:embed *.html` directive embeds all files matching the glob pattern `*.html` in the `daemon/templates/` directory into the `FS` variable at compile time. This creates a read-only filesystem that the HTTP server accesses via `templates.FS`.

```mermaid
flowchart LR
    subgraph "Compile Time"
        HTML1[index.html] -->|//go:embed| FS
        HTML2[dashboard.html] -->|//go:embed| FS
        HTML3[*.html] -->|//go:embed| FS
    end

    subgraph "Runtime"
        FS --> HT[HTTP Handler]
        HT -->|templates.FS| GIN[Gin router]
        GIN -->|Render| BROWSER[Browser]
    end
```

Benefits of this approach:
- **Single binary deployment**: No external template files to manage
- **Versioned templates**: Templates are tied to the binary version
- **No runtime file I/O**: Faster rendering, no disk dependencies

## Template Inventory

There are 19 HTML templates in the `daemon/templates/` directory:

| # | File | Purpose | Auth Required |
|---|------|---------|---------------|
| 1 | `index.html` | Landing page / homepage | No |
| 2 | `login.html` | Login form | No |
| 3 | `dashboard.html` | Main dashboard after login | Yes |
| 4 | `pr_list.html` | List of pull requests | Yes |
| 5 | `pr_detail.html` | Single PR detail view | Yes |
| 6 | `queue.html` | Merge queue status | Yes |
| 7 | `config.html` | Configuration viewer | Yes |
| 8 | `settings.html` | User settings | Yes |
| 9 | `users.html` | User management | Admin |
| 10 | `reports.html` | Scheduled reports view | Yes |
| 11 | `notifications.html` | Notification log | Yes |
| 12 | `audit.html` | Audit log | Admin |
| 13 | `team.html` | Team & contributor stats | Yes |
| 14 | `spaces.html` | Repository group overview | Yes |
| 15 | `usage.html` | CPU & memory usage | Yes |
| 16 | `apikeys.html` | API key management | Yes |
| 17 | `wizard.html` | Initial setup wizard | No |
| 18 | `layout.html` | Base layout template | N/A |
| 19 | `embed_test.go` | Embed verification test | N/A |

### Template Roles

**Unauthenticated pages** (no login required):
- `index.html` — Public landing, basic status
- `login.html` — Login form with username/password or SSO
- `wizard.html` — First-run setup wizard for initial configuration

**General authenticated pages** (viewer+):
- `dashboard.html` — Aggregated PR stats, DORA metrics, recent activity
- `pr_list.html` — Filterable, paginated PR listing by repo group and state
- `pr_detail.html` — Single PR view with approval status, labels, merge button
- `queue.html` — Merge queue: items waiting, CI results, reorder controls
- `config.html` — Read-only view of active configuration (TOML)
- `settings.html` — User preferences and notification settings
- `reports.html` — Historical scheduled reports
- `notifications.html` — Recent notification activity
- `team.html` — Contributor rankings and team-level metrics
- `spaces.html` — Overview of configured repo groups and platforms
- `usage.html` — System resource monitoring (CPU, memory, uptime)
- `apikeys.html` — Generate, list, and revoke API keys

**Admin-only pages**:
- `users.html` — User CRUD: add, delete, list, role assignment
- `audit.html` — Audit trail of all system actions

**Infrastructure**:
- `layout.html` — Base template with nav, footer, and common styles
- `embed_test.go` — Test verifying embedded files are accessible

```mermaid
flowchart TD
    subgraph "Public"
        INDEX[index.html]
        LOGIN[login.html]
        WIZARD[wizard.html]
    end

    subgraph "Authenticated"
        DASH[dashboard.html]
        PRL[pr_list.html]
        PRD[pr_detail.html]
        QUEUE[queue.html]
        CONFIG[config.html]
        SETT[settings.html]
        REP[reports.html]
        NOTIF[notifications.html]
        TEAM[team.html]
        SPACES[spaces.html]
        USAGE[usage.html]
        APIKY[apikeys.html]
    end

    subgraph "Admin"
        USERS[users.html]
        AUDIT[audit.html]
    end

    subgraph "Infra"
        LAYOUT[layout.html]
        TEST[embed_test.go]
    end

    LOGIN -->|Authenticate| DASH
    INDEX --> LOGIN
    DASH --> PRL
    DASH --> QUEUE
    DASH --> REP
```

### Template Rendering

Templates are rendered via Gin's HTML template engine. The `FS` embed.FS is loaded into the Gin router:

```go
func SetupRoutes(router *gin.Engine) {
    tmpl := template.Must(template.New("").ParseFS(templates.FS, "*.html"))
    router.SetHTMLTemplate(tmpl)
    // Route handlers use c.HTML(http.StatusOK, "dashboard.html", data)
}
```

Each template receives a data struct containing:
- Current user info (name, role)
- Localized strings (via `i18n.T()`)
- Page-specific data (PRs, stats, settings, etc.)
- CSRF token (for POST forms)

## Internationalization (i18n)

The i18n system in `common/i18n/i18n.go` provides translation support for the web UI and notification messages.

### Architecture

Locale files are embedded using `//go:embed`:

```go
//go:embed locales/*
var localeFS embed.FS
```

The `locales/` directory contains JSON translation files:

```
common/i18n/locales/
├── en.json    # English (227 keys)
└── zh.json    # Chinese (232 keys)
```

### Translation Loading

During `init()`, the system reads all files from the embedded `locales/` directory and loads them into memory:

```go
func init() {
    entries, _ := localeFS.ReadDir("locales")
    for _, entry := range entries {
        data, _ := localeFS.ReadFile("locales/" + entry.Name())
        var msgs map[string]string
        json.Unmarshal(data, &msgs)
        locale := strings.TrimSuffix(entry.Name(), ".json")
        messages[locale] = msgs
    }
}
```

The message map is structured as `map[locale]map[key]translation`:

```
messages["en"]["welcome"] = "Welcome"
messages["zh"]["welcome"] = "欢迎"
```

### Runtime Translation: `T()`

The `T()` function is the core translation API:

```go
func T(key string, args ...interface{}) string {
    locale := current
    msg, ok := messages[locale][key]
    if !ok {
        // Fallback to en
        if locale != "en" {
            if msg, ok = messages["en"][key]; ok {
                return fmt.Sprintf(msg, args...)
            }
        }
        return key
    }
    return fmt.Sprintf(msg, args...)
}
```

**Translation resolution order**:
1. Current locale's message map
2. Fallback to English (`en`) map
3. Return the raw key as last resort

The `args...` parameter enables `fmt.Sprintf`-style formatting:

```json
{
    "pr_closed": "PR #%d has been closed",
    "days_ago": "%d days ago"
}
```

```go
i18n.T("pr_closed", 42)   // → "PR #42 has been closed"
i18n.T("days_ago", 5)     // → "5 days ago"
```

### Locale Selection

**Programmatic**: `i18n.SetLocale("zh")` switches the locale at runtime.

**Automatic via HTTP**: `ParseAcceptLanguage()` parses the `Accept-Language` HTTP header:

```go
func ParseAcceptLanguage(header string) string {
    parts := strings.Split(header, ",")
    for _, part := range parts {
        lang := strings.ToLower(strings.Split(part, ";")[0])
        if strings.HasPrefix(lang, "zh") { return "zh" }
        if strings.HasPrefix(lang, "en") { return "en" }
    }
    return "en"
}
```

The current locale is set at the start of each HTTP request by middleware:

```go
func LocaleMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        locale := i18n.ParseAcceptLanguage(c.GetHeader("Accept-Language"))
        i18n.SetLocale(locale)
        c.Next()
    }
}
```

### Dynamic Translation Loading

Beyond embedded files, translations can be loaded dynamically:

```go
i18n.LoadLocale("ja", "/path/to/ja.json")
```

The JSON file format:
```json
{
    "welcome": "ようこそ",
    "pr_list": "PR一覧"
}
```

And programmatically:

```go
i18n.Register("fr", map[string]string{
    "welcome": "Bienvenue",
})
```

### Fallback Behavior

```mermaid
flowchart TD
    A[T('key')] --> B{Current locale has 'key'?}
    B -->|Yes| C[Return translation with formatting]
    B -->|No| D{Current locale is English?}
    D -->|Yes| E[Return raw 'key']
    D -->|No| F{English has 'key'?}
    F -->|Yes| C
    F -->|No| E
```

This ensures:
- If a translation exists in the current locale, it's used
- If not, English is tried as fallback
- If neither has the key, the raw key string is displayed (degrading gracefully)

### Translation Key Coverage

| Locale | Key Count | File |
|--------|-----------|------|
| English | 227 | `en.json` |
| Chinese | 232 | `zh.json` |

Chinese has slightly more keys (232 vs 227), indicating some locale-specific keys exist (e.g., for Chinese-specific UI patterns or date formats).

```mermaid
flowchart LR
    subgraph "i18n System"
        direction LR
        EF[en.json] -->|Load| MM[Message Map]
        ZF[zh.json] -->|Load| MM
        MM --> T[T() function]
        AL[Accept-Language header] -->|Parse| SET[SetLocale]
        SET --> MM
        T -->|Template| WEB[Web UI]
        T -->|Format| NOT[Notifications]
    end
```

## Template + i18n Integration

Templates call `i18n.T()` directly within HTML:

```html
<h1>{{ .T "dashboard_title" }}</h1>
<p>{{ .T "pr_count" .PRCount }}</p>
```

The data passed to templates includes a reference to the `T()` function, either directly or via a helper struct. This keeps templates clean and locale-aware without template-side logic.
