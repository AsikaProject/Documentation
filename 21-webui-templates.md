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
flowchart TD
    subgraph "编译时 (Compile Time)"
        SRC["daemon/templates/*.html"] -->|"//go:embed *.html"| EMBD["embed.FS (只读文件系统)"]
        SRC2["daemon/templates/embed.go"] -->|Go compiler 处理指令| EMBD
        EMBD --> BINARY["asikad 二进制文件"]
    end

    subgraph "运行时 (Runtime)"
        BINARY --> LOAD[template.ParseFS]
        LOAD --> GIN_ENGINE[Gin HTMLTemplate]
        GIN_ENGINE --> ROUTE[HTTP Router]
        ROUTE --> |"c.HTML(200, \"page.html\", data)"| RENDER[模板渲染]
        RENDER --> RESP[HTTP Response]
    end

    style EMBD fill:#569,color:#fff
    style BINARY fill:#696,color:#fff
```

Benefits of this approach:
- **Single binary deployment**: No external template files to manage
- **Versioned templates**: Templates are tied to the binary version
- **No runtime file I/O**: Faster rendering, no disk dependencies

## Template Inventory

There are 20 files (19 templates + 1 test) in the `daemon/templates/` directory:

| # | File | Purpose | Auth Required | Route |
|---|------|---------|---------------|-------|
| 1 | `index.html` | Landing page / homepage | No | `/` |
| 2 | `login.html` | Login form | No | `/login` |
| 3 | `dashboard.html` | Main dashboard after login | Yes | `/dashboard` |
| 4 | `pr_list.html` | List of pull requests | Yes | `/prs` |
| 5 | `pr_detail.html` | Single PR detail view | Yes | `/prs/:group/:number` |
| 6 | `queue.html` | Merge queue status | Yes | `/queue` |
| 7 | `config.html` | Configuration viewer | Yes | `/config` |
| 8 | `settings.html` | User settings | Yes | `/settings` |
| 9 | `users.html` | User management | Admin | `/users` |
| 10 | `reports.html` | Scheduled reports view | Yes | `/reports` |
| 11 | `notifications.html` | Notification log | Yes | `/notifications` |
| 12 | `audit.html` | Audit log | Admin | `/audit` |
| 13 | `team.html` | Team & contributor stats | Yes | `/team` |
| 14 | `spaces.html` | Repository group overview | Yes | `/spaces` |
| 15 | `usage.html` | CPU & memory usage | Yes | `/usage` |
| 16 | `apikeys.html` | API key management | Yes | `/apikeys` |
| 17 | `wizard.html` | Initial setup wizard | No | `/wizard` |
| 18 | `layout.html` | Base layout template | N/A | N/A (base template) |
| 19 | `embed_test.go` | Embed verification test | N/A | N/A |
| 20 | `embed.go` | Embed directive | N/A | N/A |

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
- `embed.go` — Go source file containing the `//go:embed` directive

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

### Template Inheritance Chain

```mermaid
flowchart TD
    LAYOUT[layout.html<br/>基础布局] -->|extends| DASH[dashboard.html]
    LAYOUT -->|extends| PRL[pr_list.html]
    LAYOUT -->|extends| PRD[pr_detail.html]
    LAYOUT -->|extends| QUEUE[queue.html]
    LAYOUT -->|extends| CONFIG[config.html]
    LAYOUT -->|extends| SETT[settings.html]
    LAYOUT -->|extends| USERS[users.html]
    LAYOUT -->|extends| REP[reports.html]
    LAYOUT -->|extends| NOTIF[notifications.html]
    LAYOUT -->|extends| AUDIT[audit.html]
    LAYOUT -->|extends| TEAM[team.html]
    LAYOUT -->|extends| SPACES[spaces.html]
    LAYOUT -->|extends| USAGE[usage.html]
    LAYOUT -->|extends| APIKY[apikeys.html]

    INDEX[index.html] -.->|standalone| BROWSER[Browser]
    LOGIN[login.html] -.->|standalone| BROWSER
    WIZARD[wizard.html] -.->|standalone| BROWSER
```

`layout.html` 是所有认证页面共享的父模板。它定义了导航栏、页脚、CSS 和 JavaScript 的公共引用。index.html、login.html 和 wizard.html 是独立页面，不继承 layout.html，因为它们不需要导航和认证上下文。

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

## 每个模板页面的详细描述

### index.html — 首页（10+ 行）

首页是未认证用户的默认着陆页。它通常是静态页面，展示 Asika 的基本信息、项目状态或引导用户登录。该页面通过 `GET /` 路由访问，不继承 `layout.html`，是完全独立的页面。它通常包含简洁的项目介绍、登录按钮和指向 wizard 的链接。由于未嵌入 layout，页面结构简单轻量，渲染速度最快。

### login.html — 登录页（10+ 行）

登录页面是用户身份认证的入口。它包含用户名和密码输入框，支持表单提交进行登录验证。页面通过 `POST /login` 提交表单，后端验证通过后设置 JWT cookie 并重定向到 dashboard。登录失败时显示 i18n 本地化的错误消息 `login.failed`。该页面也支持通过 i18n 的 `T()` 函数显示本地化的登录标题 `login.title`、提交按钮文本 `login.submit` 等。成功登录后通过 `login.success` 显示提示并跳转。

### wizard.html — 初始化向导（10+ 行）

初始化向导页面是新安装 Asika 后的首屏设置工具。当系统检测到没有配置文件或配置为空时，会自动引导用户到 wizard 页面。向导分步骤引导用户完成：设置管理员账户、配置数据库连接、添加平台 Token（GitHub/GitLab 等）、配置通知渠道。每个步骤通过 JavaScript 控制页面切换，最终提交完整的初始配置。该页面不继承 layout.html，同样是完全独立的页面。

### dashboard.html — 仪表板（10+ 行）

仪表板是用户登录后的默认页面，也是最重要的可视化页面。它通过 `GET /dashboard` 路由访问，继承 `layout.html`。仪表板展示 DORA 四项指标（部署频率、前置时间、变更失败率、MTTR）的图表和概览数据。页面通过 API 调用 `GET /api/v1/stats?period=30` 获取数据，并以卡片形式展示关键数字。它还包含"近期活动"时间线、PR 总数概览（按状态分组显示 Open/Merged/Closed 数量）、以及按仓库组和按平台的分布数据。页面顶部有导航栏，左侧有侧边栏菜单。

### pr_list.html — PR 列表页（10+ 行）

PR 列表页是查看所有 Pull Request 的核心页面。它通过 `GET /prs` 路由访问，支持按仓库组（repo group）和状态（open/merged/closed/spam）筛选。页面以表格形式列出 PR，每行包含状态图标、编号、标题、作者、平台、标签和更新时间。标题超过 35 字符时截断显示。页面支持分页，每页显示 10 条记录。顶部有筛选器和搜索框，方便用户快速定位特定的 PR。该页面继承了 layout.html 的标准导航布局。

### pr_detail.html — PR 详情页（10+ 行）

PR 详情页是查看单条 Pull Request 完整信息的页面。它通过 `GET /prs/:group/:number` 路由访问（例如 `/prs/main/42`）。页面展示 PR 标题、作者、状态、创建时间、平台、仓库组、标签等元数据。如果 PR 有 Description（Body），显示其前 5 行加省略号。如果 PR 有 Merge Commit SHA，显示简短的前 8 位哈希。事件时间线列出所有操作记录（批准、关闭、重新打开等）。根据 PR 状态（open/closed/spam/merged）显示不同的操作按钮（Approve、Close、Reopen、Revert 等）。页面继承了 layout.html。

### queue.html — 队列页（10+ 行）

队列页显示合并队列（Merge Queue）的当前状态。它通过 `GET /queue` 路由访问。页面列出待合并的 PR 项，每条显示 PR ID、状态（pending/merging/done/failed）和入队时间。不同状态使用不同的 Emoji 图标（⏳等待中、🔄合并中、✅已完成、❌失败）。页面支持按仓库组筛选。顶部有"重新检查"按钮触发 `queueMgr.CheckQueue()`。管理员可以执行清空队列和移除特定项的操作。

### config.html — 配置页（10+ 行）

配置页以只读方式展示 Asika 的当前运行时配置。它通过 `GET /config` 路由访问。页面展示服务器监听地址、运行模式、CPU 线程限制、数据库路径、事件模式、Spam 检测开关、通知渠道数量、标签规则数量和仓库组列表。配置信息从 `config.Current()` 全局单例读取，敏感信息（如 Token）会自动脱敏。该页面是运维人员快速了解系统当前状态的重要工具。

### settings.html — 设置页（10+ 行）

设置页允许用户管理个人偏好和通知设置。它通过 `GET /settings` 路由访问。用户可以配置通知偏好（哪些事件需要通知、通知频率等）、界面语言偏好（影响 i18n 的语言选择）、以及个人资料信息。设置通过表单提交到 `POST /api/v1/settings` 保存。

### users.html — 用户管理页（10+ 行）

用户管理页是管理员专用的用户 CRUD 页面。它通过 `GET /users` 路由访问，仅 admin 角色可访问。页面列出所有注册用户，显示用户名、角色（admin/operator/viewer）以及允许的仓库组列表。管理员可以通过表单添加新用户（指定用户名、密码、角色和可选的仓库组限制）或删除现有用户。操作通过内部 HTTP API（`POST/DELETE /api/v1/users`）执行。

### reports.html — 报表页（10+ 行）

报表页显示历史定时报表的生成记录。它通过 `GET /reports` 路由访问。页面列出已生成的报表，包含生成时间、报表类型、覆盖的仓库组等信息。用户可以查看历史报表内容或下载报表。该页面依赖于 `daemon/reports` 包的计划任务功能。

### notifications.html — 通知页（10+ 行）

通知页显示系统通知的最近活动记录。它通过 `GET /notifications` 路由访问。页面按时间倒序列出通知，每条通知包含标题、内容摘要、发送时间和状态。通知内容包括 PR 操作通知（审批、合并、关闭、垃圾标记等）、系统警告和错误消息。该页面帮助用户追踪 Asika 机器人的活动历史。

### audit.html — 审计日志页（10+ 行）

审计日志页提供系统操作的完整审计追踪。它通过 `GET /audit` 路由访问，仅 admin 角色可访问。页面列出所有通过 `db.AppendAuditLog()` 记录的操作，包括操作级别（info/warn/error）、操作描述、操作时间、操作者（actor）和详细上下文（JSON 格式）。审计日志对安全审计和故障排查至关重要。

### team.html — 团队页（10+ 行）

团队页面展示贡献者排名和团队级指标。它通过 `GET /team` 路由访问。页面列出所有活跃贡献者及其 PR 统计数据，包括提交的 PR 数量、合并率、平均响应时间等。团队页面帮助管理者了解团队的开发效率和贡献分布。

### spaces.html — 仓库空间页（10+ 行）

仓库空间页展示所有已配置的仓库组（Repo Groups）概览。它通过 `GET /spaces` 路由访问。每个仓库组条目显示其名称、运行模式、关联的平台（GitHub/GitLab/Gitea/Bitbucket/Gerrit）以及仓库的 owner/repo 映射。用户可以在此页面快速了解所有受管理的仓库的配置。

### usage.html — 资源占用页（10+ 行）

资源占用页展示 Asika daemon 的实时系统资源使用情况。它通过 `GET /usage` 路由访问。页面通过 API `GET /api/v1/usage` 获取数据，展示 CPU 使用率、核心数、Goroutine 数量、PID、以及内存分配详情（Alloc、Total、Sys、GOMEMLIMIT）。超过 1024MB 的内存值会自动转换为 GB 显示。该页面对于系统运维和性能监控非常重要。

### apikeys.html — API 密钥页（10+ 行）

API 密钥页允许用户管理 API Key。它通过 `GET /apikeys` 路由访问。页面列出所有已创建的 API Key，显示名称、角色和 ID。用户可以通过表单创建新的 API Key（指定名称和角色），创建后密钥会一次性显示。用户也可以撤销（删除）不再需要的 API Key。该页面通过 API `GET/POST/DELETE /api/v1/apikeys` 与后端交互。

## 路由与模板映射

```mermaid
flowchart LR
    subgraph "HTTP Routes"
        R1["GET /"]
        R2["GET /login"]
        R3["GET /wizard"]
        R4["GET /dashboard"]
        R5["GET /prs"]
        R6["GET /prs/:group/:num"]
        R7["GET /queue"]
        R8["GET /config"]
        R9["GET /settings"]
        R10["GET /users"]
        R11["GET /reports"]
        R12["GET /notifications"]
        R13["GET /audit"]
        R14["GET /team"]
        R15["GET /spaces"]
        R16["GET /usage"]
        R17["GET /apikeys"]
    end

    subgraph "Templates"
        T1["index.html"]
        T2["login.html"]
        T3["wizard.html"]
        T4["dashboard.html"]
        T5["pr_list.html"]
        T6["pr_detail.html"]
        T7["queue.html"]
        T8["config.html"]
        T9["settings.html"]
        T10["users.html"]
        T11["reports.html"]
        T12["notifications.html"]
        T13["audit.html"]
        T14["team.html"]
        T15["spaces.html"]
        T16["usage.html"]
        T17["apikeys.html"]
    end

    R1 --> T1
    R2 --> T2
    R3 --> T3
    R4 --> T4
    R5 --> T5
    R6 --> T6
    R7 --> T7
    R8 --> T8
    R9 --> T9
    R10 --> T10
    R11 --> T11
    R12 --> T12
    R13 --> T13
    R14 --> T14
    R15 --> T15
    R16 --> T16
    R17 --> T17
```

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

### T() 翻译函数完整流程

```mermaid
flowchart TD
    TEMPLATE["{{t \"key\" arg1 arg2}}"] --> T_FUNC["i18n.T(key, args...)"]
    T_FUNC --> LOCK_READ["mu.RLock()"]
    LOCK_READ --> GET_LOCALE["locale = current"]
    GET_LOCALE --> LOOKUP_CURRENT["messages[locale][key]"]
    LOOKUP_CURRENT --> FOUND_CURRENT{找到?}
    FOUND_CURRENT -->|"Yes"| FMT["fmt.Sprintf(msg, args...)"]
    FMT --> RETURN["返回翻译字符串"]
    FOUND_CURRENT -->|"No"| CHECK_EN{locale == "en"?}
    CHECK_EN -->|"Yes"| FALLBACK_RAW["返回原始 key"]
    CHECK_EN -->|"No"| LOOKUP_EN["messages['en'][key]"]
    LOOKUP_EN --> FOUND_EN{"en 找到?"}
    FOUND_EN -->|"Yes"| FMT
    FOUND_EN -->|"No"| FALLBACK_RAW
    RETURN --> UNLOCK["mu.RUnlock()"]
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

### 语言检测优先级

```mermaid
flowchart TD
    REQ[HTTP Request] --> CHECK_COOKIE{Cookie 中有 lang 设置?}
    CHECK_COOKIE -->|Yes| USE_COOKIE["使用 Cookie 指定的语言"]
    CHECK_COOKIE -->|No| CHECK_HEADER{"Accept-Language 头存在?"}
    CHECK_HEADER -->|Yes| PARSE_HEADER[解析 Accept-Language]
    PARSE_HEADER --> CHECK_ZH{包含 "zh"?}
    CHECK_ZH -->|Yes| SET_ZH["SetLocale('zh')"]
    CHECK_ZH -->|No| CHECK_EN{包含 "en"?}
    CHECK_EN -->|Yes| SET_EN["SetLocale('en')"]
    CHECK_EN -->|No| SET_DEFAULT["SetLocale('en') 默认值"]
    CHECK_HEADER -->|No| SET_DEFAULT

    USE_COOKIE --> RENDER[渲染模板]
    SET_ZH --> RENDER
    SET_EN --> RENDER
    SET_DEFAULT --> RENDER
```

实际上目前代码库中语言检测仅从 `Accept-Language` header 解析，尚未实现 Cookie 覆盖机制。上述流程图描述了建议的完整优先级链路（Cookie > Accept-Language > Default）。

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

## 翻译 key 分类（基于 en.json 前 30 行分析）

当前英文翻译文件中的 key 按功能模块分类：

| 模块 | 前缀 | 示例 key |
|------|------|---------|
| 导航 | `nav.*` | `nav.dashboard`, `nav.prs`, `nav.queue` |
| 登录 | `login.*` | `login.title`, `login.username`, `login.password` |
| 仪表板 | `dashboard.*` | `dashboard.title`, `dashboard.dora`, `dashboard.overview` |

中文翻译文件（zh.json）的 key 结构与英文完全对应，但在 UI 文本上有本地化适配（如 `login.failed: "用户名或密码错误"` vs `"Invalid username or password"`）。

## PWA 支持架构

Asika 的 Web UI 可能还包含渐进式 Web 应用（PWA）支持，通过 `manifest.json` 和 `sw.js`（Service Worker）实现离线访问和安装到桌面功能。PWA 支持使得 Asika 的 Web UI 可以像原生应用一样在移动设备和桌面设备上运行。

```mermaid
flowchart TD
    subgraph "PWA 基础设施"
        MANIFEST[manifest.json<br/>应用名称/图标/主题色]
        SW[sw.js<br/>Service Worker]
        CACHE[缓存策略]
    end

    subgraph "安装流程"
        BROWSER[浏览器访问] --> DETECT{检测 manifest.json?}
        DETECT -->|Yes| SHOW_PROMPT[显示安装提示]
        SHOW_PROMPT --> INSTALL[安装到桌面]
        INSTALL --> LAUNCH[独立窗口启动]
    end

    subgraph "离线功能"
        SW -->|install event| PRECACHE[预缓存核心资源]
        SW -->|fetch event| STRATEGY{缓存策略}
        STRATEGY -->|"Network First"| NETWORK[网络优先]
        STRATEGY -->|"Cache Fallback"| CACHE_FB[离线时使用缓存]
        NETWORK --> ONLINE[在线内容]
        CACHE_FB --> OFFLINE[离线内容]
    end

    PRECACHE --> READY[Service Worker 就绪]
    SUBGRAPH_PWA[PWA 支持增强用户体验] --> MANIFEST
    SUBGRAPH_PWA --> SW
```

PWA 支持的关键文件可能位于 `/manifest.json` 路由和 `/sw.js` 路由上。manifest.json 定义应用的名称、图标、起始 URL 和主题色等元数据。Service Worker（sw.js）负责拦截网络请求，实现离线缓存策略。在 Asika 的场景中，核心的 HTML、CSS 和 JavaScript 资源可以通过 Service Worker 预缓存，使得用户在网络不稳定时仍能查看仪表板和 PR 列表。

### PWA 安装到桌面的用户操作流程

如果用户使用 Chrome 或 Edge 等支持 PWA 的浏览器访问 Asika Web UI：
1. 浏览器检测到页面引用了 `manifest.json`
2. 地址栏出现"安装"图标
3. 用户点击安装，浏览器提示应用名称和图标
4. 确认后，应用图标出现在桌面/开始菜单
5. 启动应用时，它以独立窗口（无浏览器工具栏）运行，看起来像原生应用

## 模板数据传递流程

```mermaid
sequenceDiagram
    participant BROWSER as Browser
    participant GIN as Gin Router
    participant MW as Middleware
    participant HANDLER as Page Handler
    participant API as Internal API
    participant I18N as i18n Package
    participant TPL as Template Engine

    BROWSER->>GIN: GET /dashboard
    GIN->>MW: Auth Middleware
    MW->>MW: 验证 JWT Cookie
    MW->>MW: LocaleMiddleware: 解析 Accept-Language
    MW->>I18N: SetLocale("zh")
    MW-->>GIN: 通过
    GIN->>HANDLER: dashboardHandler
    HANDLER->>API: GET /api/v1/stats?period=30
    API-->>HANDLER: Stats Data
    HANDLER->>HANDLER: 组合模板数据
    HANDLER->>TPL: c.HTML(200, "dashboard.html", gin.H{
    Note over HANDLER,TPL: "Title": i18n.T("dashboard.title"),<br/>"Stats": statsData,<br/>"User": currentUser,<br/>"T": i18n.T
    TPL->>TPL: 解析 layout.html + dashboard.html
    TPL->>TPL: 执行 {{t "dashboard.title"}}
    TPL->>I18N: i18n.T("dashboard.title")
    I18N-->>TPL: "仪表板"
    TPL-->>BROWSER: 渲染后的 HTML
```

此序列图显示了从浏览器请求到最终 HTML 响应的完整链路。中间件依次执行：Auth（JWT 验证）、Locale（语言设置），然后页面处理器从内部 API 获取数据、组合模板上下文、调用 `c.HTML` 渲染。模板中的 `{{t "key"}}` 调用会被 i18n.T() 函数解析。

## Gin 模板引擎集成

Gin 框架使用 `SetHTMLTemplate()` 方法注册模板引擎。Asika 的集成方式如下：

```go
tmpl := template.Must(template.New("").ParseFS(templates.FS, "*.html"))
router.SetHTMLTemplate(tmpl)
```

`template.ParseFS` 从 `embed.FS` 中解析所有匹配 `*.html` 的文件。由于 `embed.go` 是在 `daemon/templates/` 包中的，所有的 HTML 文件都被嵌入到这个包的 `FS` 变量中。Gin 的 HTML 渲染器使用 Go 标准库的 `html/template` 包，它提供了自动的 HTML 转义以防止 XSS 攻击。

### 自定义模板函数

Gin 的模板引擎支持注册自定义函数。在 Asika 中，`i18n.T()` 函数被注册为模板函数 `t`，使得模板中可以直接调用 `{{t "key"}}`：

```go
funcMap := template.FuncMap{
    "t": i18n.T,
}
tmpl := template.New("").Funcs(funcMap).ParseFS(templates.FS, "*.html")
```

每个模板页面都可以这样使用：

```html
<h1>{{t "dashboard.title"}}</h1>
<p>{{t "pr_count" .PRCount}}</p>
```

这种模式使得模板不需要显式传递翻译映射，`i18n.T()` 作为全局函数直接可用。

## 模板与 i18n key 使用映射

| 模板文件 | 可能使用的 i18n key 前缀 |
|---------|------------------------|
| dashboard.html | `dashboard.*` |
| pr_list.html | `pr_list.*`, `nav.*` |
| pr_detail.html | `pr_detail.*`, `nav.*` |
| queue.html | `queue.*`, `nav.*` |
| login.html | `login.*` |
| index.html | `index.*` |
| settings.html | `settings.*`, `nav.*` |
| users.html | `users.*`, `nav.*` |
| apikeys.html | `apikeys.*`, `nav.*` |
| audit.html | `audit.*`, `nav.*` |
| layout.html | `nav.*`（导航菜单项均有对应 key） |

## 模板嵌入测试

`daemon/templates/embed_test.go` 使用 `fstest.TestFS` 验证嵌入文件系统是否正确：

```go
func TestEmbed(t *testing.T) {
    if err := fstest.TestFS(FS, "index.html", "dashboard.html"); err != nil {
        t.Fatal(err)
    }
}
```

这个测试确保 Go 编译器正确地将所有 HTML 文件嵌入到二进制文件中。如果文件缺失或嵌入失败，测试会在构建阶段就失败，而不是在运行时。

## PWA Manifest 和 Service Worker 架构

Asika 的 PWA 支持是增强用户体验的重要特性。通过 PWA，用户可以将 Asika 作为一个"安装的应用"使用。

### manifest.json

PWA manifest 是一个 JSON 文件，提供应用元数据：

```json
{
    "name": "Asika",
    "short_name": "Asika",
    "start_url": "/dashboard",
    "display": "standalone",
    "background_color": "#ffffff",
    "theme_color": "#1976d2",
    "icons": [
        {
            "src": "/static/icon-192.png",
            "sizes": "192x192",
            "type": "image/png"
        },
        {
            "src": "/static/icon-512.png",
            "sizes": "512x512",
            "type": "image/png"
        }
    ]
}
```

关键字段说明：
- `display: "standalone"`：应用以独立窗口运行，无浏览器地址栏
- `start_url: "/dashboard"`：启动时默认显示仪表板
- `theme_color`：浏览器主题色（状态栏颜色等）
- `icons`：桌面图标，需提供至少 192x192 和 512x512 尺寸

### Service Worker (sw.js)

Service Worker 是一个 JavaScript 文件，运行在浏览器后台线程中，可以拦截网络请求、管理缓存、发送推送通知。

```mermaid
flowchart TD
    SW_LIFECYCLE[Service Worker 生命周期]
    SW_LIFECYCLE --> INSTALL_EVENT[install 事件]
    INSTALL_EVENT --> PRECACHE_CORE[预缓存核心资源<br/>index.html, dashboard.html,<br/>CSS, JS 等]
    PRECACHE_CORE --> ACTIVATE_EVENT[activate 事件]
    ACTIVATE_EVENT --> CLEANUP[清理旧缓存]
    CLEANUP --> FETCH_EVENT[fetch 事件<br/>(每次网络请求触发)]
    FETCH_EVENT --> STRATEGY_CHECK{请求匹配缓存?}
    STRATEGY_CHECK -->|Yes| CACHE_HIT[返回缓存]
    STRATEGY_CHECK -->|No| NETWORK_FETCH[从网络获取]
    NETWORK_FETCH --> CACHE_UPDATE[更新缓存]
    CACHE_UPDATE --> RETURN_DATA[返回数据]
```

PWA 支持对于 Asika 的 Web UI 意味着：
- 用户可以将 Asika 添加到手机主屏幕，像原生应用一样使用
- 在网络不稳定时，核心页面可以离线访问
- 减少重复的网络请求，提高加载速度
- 增加用户粘性和使用频率

## 安全方面

模板系统内置了多层安全防护：

1. **HTML 转义**：Go 的 `html/template` 包自动将所有输出的动态内容进行 HTML 转义，防止 XSS 攻击
2. **CSRF 保护**：POST 表单包含 CSRF token，在渲染模板时注入
3. **认证中间件**：除 `index.html`、`login.html`、`wizard.html` 外的所有页面都需要有效的 JWT 会话 cookie
4. **RBAC 授权**：`users.html` 和 `audit.html` 仅 admin 角色可访问

## 模板性能优化

模板系统的性能优化措施包括：

- **编译时嵌入**：所有模板在编译时嵌入，运行时无需磁盘 I/O
- **单次解析**：模板在启动时一次性解析，后续渲染直接使用已编译的模板缓存
- **精简模板**：模板文件仅包含必要的 HTML 结构，JavaScript 和 CSS 可能通过 CDN 或静资源提供
- **嵌入测试**：`embed_test.go` 在测试阶段验证模板完整性，确保生产环境不会出现模板缺失问题

## Template + i18n Integration

Templates call `i18n.T()` directly within HTML:

```html
<h1>{{ .T "dashboard_title" }}</h1>
<p>{{ .T "pr_count" .PRCount }}</p>
```

The data passed to templates includes a reference to the `T()` function, either directly or via a helper struct. This keeps templates clean and locale-aware without template-side logic.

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

## Go 1.25 对模板的支持

Asika 最低要求 Go 1.25.0，这保证了它对 `//go:embed`（Go 1.16+）、`html/template` 改进和标准库更新的完整支持。Go 1.25 的模板引擎支持所有 Go 标准库的模板功能，包括：

- `{{template "name"}}` — 模板嵌套
- `{{block "name" pipeline}}` — 模板块定义
- `{{define "name"}}` — 模板定义
- `{{if}}/{{else}}/{{end}}` — 条件渲染
- `{{range}}/{{end}}` — 循环渲染
- `{{with}}/{{end}}` — 作用域限定
- `{{.|printf "%s"}}` — 管道函数调用
- `{{ FuncName arg1 arg2 }}` — 自定义函数调用

## 静态资源交付架构

除了嵌入的 HTML 模板外，Asika 的 Web UI 还需要 CSS、JavaScript、图标等静态资源。这些资源可能通过以下方式交付：

```mermaid
flowchart LR
    subgraph "静态资源来源"
        EMBED_CSS["//go:embed static/*.css"]
        EMBED_JS["//go:embed static/*.js"]
        EXTERNAL_CDN["外部 CDN<br/>(如 Bootstrap, Chart.js)"]
        PWA_ASSETS["PWA 资源<br/>manifest.json, sw.js, icons"]
    end

    EMBED_CSS --> HTTP_SRV[Git HTTP Server]
    EMBED_JS --> HTTP_SRV
    EXTERNAL_CDN -->|在模板中引用| BROWSER
    PWA_ASSETS --> HTTP_SRV
    HTTP_SRV -->|GET /static/...| GIN_STATIC[Gin Static 路由]
    GIN_STATIC --> BROWSER

    BROWSER --> RENDER_PAGE[渲染完整页面]
```

图标字体（如 Font Awesome 或 Material Icons）可能从 CDN 加载，而核心 CSS 和主要 JavaScript 通过嵌入的静态资源提供服务。模板文件通过 `<link>` 和 `<script>` 标签引用这些资源。

## embed.go 详解

作为模板系统的核心文件，`daemon/templates/embed.go` 是整个 Web UI 的编译时入口：

```go
package templates

import "embed"

//go:embed *.html
var FS embed.FS
```

这段代码的作用是：
1. `import "embed"` — 导入 Go 1.16 新增的 embed 标准库包
2. `//go:embed *.html` — 编译器指令，告诉 Go 编译器将当前包目录下所有匹配 `*.html` 的文件包含进来
3. `var FS embed.FS` — 声明一个 `embed.FS` 类型的包级变量，Go 编译器将嵌入的文件系统赋值给 FS

`embed.FS` 实现了 `io/fs` 包中的 `fs.FS` 接口，因此它可以与标准库中所有接受 `fs.FS` 的函数一起使用，例如 `template.ParseFS()`、`fstest.TestFS()` 等。

```mermaid
flowchart TD
    COMPILE[go build 编译] --> READ_DIR[编译器读取 daemon/templates/ 目录]
    READ_DIR --> GLOB_FILES[匹配 *.html 模式]
    GLOB_FILES --> FILE_LIST["列出匹配文件:<br/>index.html<br/>dashboard.html<br/>login.html<br/>... 共 18 个 HTML 文件"]
    FILE_LIST --> GEN_CODE[编译器生成嵌入代码]
    GEN_CODE --> EMBED_VAR["var FS embed.FS 被初始化为<br/>包含所有文件的只读文件系统"]
    EMBED_VAR --> BINARY[最终二进制包含所有 HTML]
    BINARY --> CACHE[运行时内存中的文件系统]

    subgraph "替代方案比较"
        DISK_IO[传统: 文件在磁盘上<br/>运行时读取] -.-> NON_EMBED
        EMBED_BIN[使用 embed:<br/>文件在二进制中<br/>无需分发额外文件] --> BINARY
    end
```

与传统方案相比，使用 `//go:embed` 的主要优势包括：
- **零依赖部署**：无需在服务器上存在任何 HTML 文件
- **版本一致性**：模板与对应版本的二进制绑定，不会出现版本不匹配
- **安全增强**：攻击者无法修改嵌入的模板文件
- **更快的启动时间**：无需在启动时从磁盘读取模板文件

## embed_test.go 的测试策略

`embed_test.go` 使用 Go 标准库的 `fstest.TestFS` 验证嵌入文件系统：

```go
func TestEmbed(t *testing.T) {
    if err := fstest.TestFS(FS, "index.html", "dashboard.html"); err != nil {
        t.Fatal(err)
    }
}
```

`fstest.TestFS` 执行以下验证：
1. FS 文件系统不能包含任何以 `.` 开头的文件（隐藏文件）
2. 所有指定的文件必须存在于 FS 中
3. LS 目录列表功能必须正常工作
4. 文件读取功能必须正常工作
5. 文件系统实现必须符合 `fs.FS` 接口规范

这确保了所有模板文件在编译时被正确嵌入，并且在运行时可以通过 `template.ParseFS` 正常读取。

## 完整的模板渲染链路

```mermaid
sequenceDiagram
    participant DEV as 开发者
    participant GO as Go 编译器
    participant BIN as asikad 二进制
    participant GIN as Gin 路由器
    participant TPL as 模板引擎
    participant BR as 浏览器

    DEV->>DEV: 编辑 daemon/templates/dashboard.html
    DEV->>GO: go build
    GO->>GO: 执行 //go:embed，将 dashboard.html 嵌入 FS 变量
    GO->>BIN: 生成包含所有模板的二进制
    BIN->>BIN: 启动时调用 template.ParseFS(templates.FS, "*.html")
    BIN->>GIN: router.SetHTMLTemplate(tmpl)
    BR->>GIN: GET /dashboard
    GIN->>TPL: 执行 layout.html + dashboard.html
    TPL->>TPL: 渲染 {{t "dashboard.title"}} → "仪表板"
    TPL->>TPL: 注入统计数据、用户信息等
    TPL-->>BR: 返回完整 HTML 页面
```

## 前端国际化实现细节

前端模板中的 `{{t "key"}}` 实际上是 Go 模板的自定义函数。通过 `template.FuncMap` 注册：

```go
funcMap := template.FuncMap{
    "t": i18n.T,
}
```

这意味着每个 `{{t "key" arg1 arg2}}` 调用实际上等价于 Go 代码中的 `i18n.T("key", arg1, arg2)`。翻译函数在服务端执行，返回的已经是翻译后的文本，因此浏览器接收到的是最终的用户语言文本。

这种服务端渲染的 i18n 方案相比客户端 JavaScript 翻译有以下优势：

1. **SEO 友好**：搜索引擎抓取时直接获取到翻译后的内容
2. **无闪烁**：页面加载时立即显示正确语言，不需要等待 JS 执行
3. **性能更好**：翻译查找是内存中的 map 查找，几乎零延迟
4. **统一性**：Web UI 和机器人通知共享同一套 i18n 系统

## CSS 框架和 UI 组件

Asika 的 Web UI 可能使用了 CSS 框架（如 Bootstrap、Tailwind 或自定义样式）来实现美观的界面。模板中的 `layout.html` 负责加载所有公共 CSS 和 JavaScript 资源：

```html
<!DOCTYPE html>
<html lang="{{.Lang}}">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>{{t "app.title"}} - {{template "title" .}}</title>
    <link rel="stylesheet" href="/static/css/main.css">
    <link rel="manifest" href="/manifest.json">
    <!-- 其他 CSS 和 JS 引用 -->
</head>
<body>
    <nav class="navbar">
        <!-- 导航栏内容 -->
    </nav>
    <main class="container">
        {{template "content" .}}
    </main>
    <script src="/static/js/main.js"></script>
</body>
</html>
```

`layout.html` 定义了一个名为 `"content"` 的模板块，子页面通过 `{{define "content"}}...{{end}}` 来填充具体内容。

## 页面模板完整列表及详细功能描述

### index.html — 首页详细描述

首页是用户访问 Web UI 时首先看到的页面。它展示了 Asika 项目的名称和简短介绍。如果用户未登录，页面会显示"登录"按钮引导用户到 login.html。如果已登录，可能直接跳转到 dashboard。首页简洁明了，主要作为着陆页使用，不包含复杂的交互功能。它不继承 layout.html，以保持独立性。首页的国际化标题使用 `{{t "index.welcome"}}` 等 key。

### login.html — 登录页详细描述

登录页面包含一个表单，用户输入用户名和密码后提交。表单提交到 `POST /login`，后端验证凭据后设置 HTTP-only 的 JWT cookie。登录失败时显示本地化的错误信息"用户名或密码错误"。登录成功后通过 JavaScript 或 HTTP 重定向跳转到 dashboard。登录页面还包含一个隐藏的 CSRF token，防止跨站请求伪造攻击。登录成功后设置的 cookie 包含 JWT 令牌，所有后续的 API 请求都通过该 cookie 进行认证。

### wizard.html — 初始化向导详细描述

wizard 页面是首次使用时的设置向导。它通过分步表单引导用户完成初始配置。典型步骤包括：

1. **创建管理员账户**：设置用户名、密码和角色
2. **配置数据库**：选择 bbolt（默认）或 MongoDB，输入连接参数
3. **添加平台 Token**：添加 GitHub/GitLab/Gitea/Bitbucket 的 API Token
4. **添加仓库组**：定义 repo group 名称和关联的平台
5. **配置通知**：设置 SMTP 邮件或聊天机器人通知（可选）
6. **完成**：保存配置并启动核心服务

每个步骤都验证输入的有效性，确保配置的完整性。

### dashboard.html — 仪表板详细描述

仪表板是 Asika Web UI 的核心页面，展示系统的整体状态。页面主要分为以下几个区域：

1. **DORA 指标区**：以卡片形式展示四项 DORA 指标（部署频率、前置时间、变更失败率、MTTR），每项指标都有数值和等级评估（Elite/High/Medium/Low）
2. **PR 概览区**：展示 PR 总数以及 Open/Merged/Closed/Spam 四个状态的分布情况
3. **近期活动区**：按时间倒序列出最近的操作事件（PR 审批、合并、关闭等）
4. **分组统计区**：按 Repo Group 和 Platform 展示 PR 分布
5. **队列概览**：显示合并队列中的等待数量

### pr_list.html — PR 列表页详细描述

PR 列表页提供对所有 PR 的浏览和筛选功能。页面包含：

1. **筛选器栏**：按仓库组下拉选择、按状态多选筛选、按作者搜索
2. **分页列表**：每页 10 条记录，显示状态图标、编号、标题（截断至 35 字符）、作者、平台标签
3. **排序功能**：支持按编号、更新时间、创建时间排序
4. **批量操作**（可选）：选择多个 PR 执行批量操作

列表数据从 bbolt 数据库的 `BucketPRs` 中通过 `db.ForEach` 遍历读取，特定仓库组的 PR 通过 `pr.RepoGroup` 匹配筛选。

### pr_detail.html — PR 详情页详细描述

PR 详情页展示单条 PR 的完整信息和操作。页面布局：

1. **基本信息区**：PR 编号、标题、作者、创建时间、平台、仓库组
2. **状态标签区**：显示当前状态和标签列表
3. **描述区**：PR 的 Body 内容（前 5 行，过长截断）
4. **合并信息**：如果已合并，显示 Merge Commit SHA（前 8 位）
5. **事件时间线**：按时间顺序列出所有操作事件
6. **操作区域**：根据状态显示不同的操作按钮

### queue.html — 队列页详细描述

队列页面展示合并队列的完整状态。包含：

1. **队列列表**：按入队时间排序的待合并 PR 列表
2. **状态指示**：每个队列项显示状态 Emoji 和文字（pending/merging/done/failed）
3. **仓库组筛选**：通过下拉框选择特定仓库组
4. **管理按钮**：重新检查队列、清空队列、移除特定项

队列数据从 `BucketQueueItems` 中读取，`repoGroup+"#"` 前缀用于按组筛选。

### config.html — 配置页详细描述

配置页允许用户查看系统当前运行配置。展示内容：

1. **服务器配置**：监听地址、运行模式（release/debug/test）
2. **性能配置**：最小/最大 CPU 线程数
3. **数据库配置**：数据库路径
4. **事件配置**：事件模式
5. **Spam 配置**：启用状态
6. **通知渠道**：数量统计
7. **标签规则**：数量统计
8. **仓库组**：列表展示每个组的名称和模式

### settings.html — 设置页详细描述

设置页允许用户管理个人偏好：

1. **个人信息**：用户名、角色（只读显示）
2. **语言偏好**：选择界面语言（影响 i18n 语言）
3. **通知偏好**：选择接收哪些类型的通知
4. **密码修改**：修改登录密码

### users.html — 用户管理页详细描述

用户管理页是管理员专用的 CRUD 页面：

1. **用户列表**：显示所有注册用户及其角色
2. **添加用户**：表单输入用户名、密码、角色（admin/operator/viewer）和可选的仓库组限制
3. **删除用户**：通过确认弹窗删除用户
4. **角色可视化**：不同角色使用不同颜色标识

### apikeys.html — API 密钥页详细描述

API 密钥管理页面：

1. **密钥列表**：显示所有 API Key 的名称、角色和 ID 前缀
2. **创建密钥**：输入名称和角色后创建，新密钥一次性显示
3. **撤销密钥**：删除不再使用的密钥
4. **安全提示**：提醒用户密钥只在创建时显示一次

### audit.html — 审计日志页详细描述

审计日志页面提供系统操作的完整追踪记录：

1. **时间线视图**：按时间倒序列出所有操作
2. **级别过滤器**：按 info/warn/error 筛选
3. **操作者筛选**：按执行操作的系统或用户筛选
4. **详情展开**：每条日志可展开查看完整的上下文 JSON

### reports.html — 报表页详细描述

报表页面显示定时生成的报告：

1. **报告列表**：显示已生成的报告摘要
2. **时间范围**：每个报告覆盖的时间段
3. **查看/下载**：查看报告详情或下载报告文件

### notifications.html — 通知页详细描述

通知页面展示系统通知历史：

1. **通知列表**：按时间倒序排列的通知条目
2. **通知类型**：PR 操作通知、系统警告、错误通知
3. **标记已读**：标记通知为已读状态（如果支持）

### team.html — 团队页详细描述

团队页面展示贡献者数据：

1. **贡献者排名**：活跃贡献者的排行榜
2. **统计数据**：每个人的 PR 数量、合并率等
3. **团队概览**：团队的总体开发效率指标

### spaces.html — 仓库空间页详细描述

仓库空间页面提供仓库组的总览：

1. **组列表**：所有已配置的仓库组
2. **平台信息**：每个仓库组关联的平台和仓库
3. **状态概览**：每个仓库组的 PR 统计信息

### usage.html — 资源占用页详细描述

系统资源监控页面：

1. **CPU 信息**：使用率百分比、核心数
2. **Goroutine 数量**：当前的 goroutine 总数
3. **内存详情**：Alloc（已分配）、Total（总分配）、Sys（系统占用）、GOMEMLIMIT（软限制）
4. **PID**：进程号
5. **实时刷新**：页面定期自动刷新以展示最新数据

## 国际化 key 使用情况总结

根据英文翻译文件的 227 个 key 和中文翻译文件的 232 个 key，各页面模块使用的 key 数量大致如下：

| 模块 | Key 数量（估算） | 示例 |
|------|-----------------|------|
| 导航栏 | ~10 | `nav.dashboard`, `nav.prs`, `nav.queue` |
| 登录页 | ~5 | `login.title`, `login.username`, `login.password` |
| 仪表板 | ~12 | `dashboard.title`, `dashboard.dora`, `dashboard.overview` |
| PR 列表 | ~8 | `pr_list.*` |
| PR 详情 | ~10 | `pr_detail.*` |
| 队列页 | ~6 | `queue.*` |
| 用户管理 | ~8 | `users.*` |
| 设置页 | ~6 | `settings.*` |
| API Key 页 | ~6 | `apikeys.*` |
| 配置页 | ~4 | `config.*` |
| 使用率页 | ~4 | `usage.*` |
| 审计页 | ~4 | `audit.*` |
| 通知页 | ~4 | `notifications.*` |
| 通用/其他 | ~140 | 各种错误消息、提示信息、日期格式等 |

## 模板页面响应式布局

所有继承 `layout.html` 的认证页面都采用响应式设计，适配桌面和移动端设备。导航栏在桌面端显示为水平顶部导航，在移动端（宽度 < 768px）变为汉堡菜单。侧边栏在桌面端固定显示（约 240px 宽度），在移动端通过抽屉式菜单展示。数据表格和卡片在移动端自动调整为单列布局，确保在手机屏幕上也有良好的可读性。

```mermaid
flowchart TD
    subgraph "桌面布局 (≥1024px)"
        DESKTOP[浏览器窗口] --> NAV_H[水平导航栏 top:0]
        DESKTOP --> SIDEBAR_L[固定左侧边栏 width:240px]
        DESKTOP --> MAIN_R[主内容区]
        NAV_H --> BRAND[Logo + 项目名称]
        NAV_H --> USER_MENU[用户信息 + 退出]
        SIDEBAR_L --> NAV_ITEMS[导航菜单项]
        MAIN_R --> CONTENT[页面内容]
    end

    subgraph "平板布局 (768-1023px)"
        TABLET --> NAV_C[紧凑导航栏]
        TABLET --> SIDEBAR_T[可折叠侧边栏]
        TABLET --> MAIN_T[主内容区]
    end

    subgraph "手机布局 (<768px)"
        MOBILE --> NAV_M[移动导航栏<br/>含汉堡菜单]
        NAV_M --> DRAWER[抽屉式侧边栏<br/>从左侧滑出]
        MOBILE --> MAIN_M[单列内容]
    end
```

## 模板加载的完整 Go 代码流程

```mermaid
flowchart TD
    MAIN["cmd/asikad/main.go"] --> BOOT["daemon/bootstrap"]
    BOOT --> SETUP_ROUTES["server.SetupRoutes(router)"]
    SETUP_ROUTES --> PARSE_FS["template.ParseFS(templates.FS, \"*.html\")"]
    PARSE_FS --> FUNC_MAP["template.FuncMap{\"t\": i18n.T}"]
    FUNC_MAP --> MUST["template.Must(...)"]
    MUST --> SET_HTML["router.SetHTMLTemplate(tmpl)"]
    SET_HTML --> REGISTER["注册路由 Handlers"]
    REGISTER --> HANDLE_REQ["c.HTML(200, \"dashboard.html\", data)"]
    HANDLE_REQ --> RENDER[Gin 引擎渲染模板]
    RENDER --> RESPONSE[HTTP 200 Response]
```

## Go 1.25 对模板的支持

Asika 最低要求 Go 1.25.0，这保证了它对 `//go:embed`（Go 1.16+）、`html/template` 改进和标准库更新的完整支持。Go 1.25 的模板引擎支持所有 Go 标准库的模板功能，包括：

- `{{template "name"}}` — 模板嵌套
- `{{block "name" pipeline}}` — 模板块定义
- `{{define "name"}}` — 模板定义
- `{{if}}/{{else}}/{{end}}` — 条件渲染
- `{{range}}/{{end}}` — 循环渲染
- `{{with}}/{{end}}` — 作用域限定
- `{{.|printf "%s"}}` — 管道函数调用
- `{{ FuncName arg1 arg2 }}` — 自定义函数调用

## 安全方面

模板系统内置了多层安全防护：

1. **HTML 转义**：Go 的 `html/template` 包自动将所有输出的动态内容进行 HTML 转义，防止 XSS 攻击
2. **CSRF 保护**：POST 表单包含 CSRF token，在渲染模板时注入
3. **认证中间件**：除 `index.html`、`login.html`、`wizard.html` 外的所有页面都需要有效的 JWT 会话 cookie
4. **RBAC 授权**：`users.html` 和 `audit.html` 仅 admin 角色可访问

模板系统也从设计上避免了常见的安全漏洞：

- 所有用户输入在显示前都经过 HTML 转义，防止 XSS
- 表单提交都包含 CSRF token，防止跨站请求伪造
- 会话 cookie 设置为 HTTP-only，防止 JavaScript 读取
- 敏感操作（如删除用户、撤销 API Key）需要确认
- 审计日志记录所有关键操作，支持事后追踪

## 模板性能优化

模板系统的性能优化措施包括：

- **编译时嵌入**：所有模板在编译时嵌入，运行时无需磁盘 I/O
- **单次解析**：模板在启动时一次性解析，后续渲染直接使用已编译的模板缓存
- **精简模板**：模板文件仅包含必要的 HTML 结构，JavaScript 和 CSS 可能通过 CDN 或静态资源提供
- **嵌入测试**：`embed_test.go` 在测试阶段验证模板完整性，确保生产环境不会出现模板缺失问题

## 未来扩展方向

Web UI 模板系统的潜在扩展方向包括：

1. **更多语言支持**：添加日语、法语、德语等更多语言的翻译文件
2. **暗色模式**：通过 CSS 变量实现主题切换，添加 `data-theme` 属性支持
3. **多语言日期格式**：根据不同 locale 显示本地化的日期格式
4. **更丰富的 PWA 功能**：添加离线数据同步、后台同步、推送通知等
5. **模板缓存优化**：为高频访问页面（dashboard、pr_list）添加服务端缓存
6. **静态资源版本化**：使用内容哈希命名的 CSS/JS 文件，支持长期缓存
