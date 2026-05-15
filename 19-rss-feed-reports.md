# RSS Feed & Scheduled Reports

The RSS feed and reports systems provide two complementary information delivery mechanisms: a real-time, pull-based event stream (RSS) and a scheduled, push-based analytical summary (reports).

## RSS Feed

The RSS feed (`daemon/feed/feed.go`) provides a pull-based stream of PR activity in standard RSS 2.0 XML format. It consumes events from the in-process event bus and maintains an in-memory ring buffer of recent activity.

### Ring Buffer Architecture

The `Feed` struct uses a simple ring buffer implemented as a slice with a maximum capacity:

```go
type Feed struct {
    mu       sync.RWMutex
    items    []FeedItem
    maxItems int
    enabled  bool
    title    string
}
```

`FeedItem` contains all the data needed for RSS rendering:

```go
type FeedItem struct {
    Title       string
    Link        string
    Description string
    Author      string
    PubDate     time.Time
    GUID        string
    RepoGroup   string
    Platform    string
    PRNumber    int
}
```

When a new event arrives via `AddEvent()`, it is appended to the slice. If the slice exceeds `maxItems` (default: 50, configurable via `[feed] max_items`), the oldest items are trimmed:

```go
func (f *Feed) AddEvent(eventType events.EventType, pr *models.PRRecord) {
    // Build item...
    f.mu.Lock()
    defer f.mu.Unlock()
    f.items = append(f.items, item)
    if len(f.items) > f.maxItems {
        f.items = f.items[len(f.items)-f.maxItems:]
    }
}
```

The trim operation removes items from the front of the slice, keeping the most recent `maxItems` entries. This is an O(1) operation in Go since it just reslices the underlying array.

```mermaid
flowchart LR
    subgraph "Ring Buffer"
        I1[Item 1] --> I2[Item 2]
        I2 --> I3[...]
        I3 --> I4[Item N]
    end

    E[New event arrives] --> PUSH{Push to buffer}
    PUSH -->|Buffer < maxItems| APPEND[Append to end]
    PUSH -->|Buffer >= maxItems| SHIFT[Remove oldest + append]
    APPEND --> DONE
    SHIFT --> DONE

    subgraph "maxItems = 50"
        direction LR
        B1[Oldest] --> B2[...] --> B3[Newest 50 items]
    end
```

### Event Subscriber

`StartFeedSubscriber()` subscribes to the global event bus and feeds events into the global feed instance. It runs in a background goroutine:

```go
func StartFeedSubscriber() {
    go func() {
        ch := events.Subscribe()
        for event := range ch {
            switch event.Type {
            case events.EventPROpened, events.EventPRMerged,
                 events.EventPRClosed, events.EventPRApproved,
                 events.EventPRReopened:
                GlobalFeed().AddEvent(event.Type, event.PR)
            }
        }
    }()
}
```

The subscriber consumes five event types:

| Event Type | RSS Item Title Prefix | Description Pattern |
|------------|----------------------|-------------------|
| `EventPROpened` | `[OPENED]` | "PR #N opened by author in group/platform" |
| `EventPRMerged` | `[MERGED]` | "PR #N merged in group/platform" |
| `EventPRClosed` | `[CLOSED]` | "PR #N closed in group/platform" |
| `EventPRApproved` | `[APPROVED]` | "PR #N approved in group/platform" |
| `EventPRReopened` | `[REOPENED]` | "PR #N reopened in group/platform" |

Each event is also given a unique `GUID` constructed from `repoGroup/platform/prNumber/eventType`, ensuring that RSS readers can distinguish between different events for the same PR (e.g., opened vs. merged).

### RSS XML Generation

`GenerateRSS()` produces RSS 2.0 XML from a given list of items:

```go
func (f *Feed) GenerateRSS(items []FeedItem, baseURL string) ([]byte, error) {
    channel := RSSChannel{
        Title:       title,
        Link:        baseURL,
        Description: "Asika PR Activity Feed",
        Items:       make([]RSSItem, 0, len(items)),
    }
    for _, item := range items {
        channel.Items = append(channel.Items, RSSItem{
            Title:       item.Title,
            Link:        item.Link,
            Description: item.Description,
            Author:      item.Author,
            PubDate:     item.PubDate.Format(time.RFC1123Z),
            GUID:        item.GUID,
        })
    }
    rss := RSS{Version: "2.0", Channel: channel}
    output, _ := xml.MarshalIndent(rss, "", "  ")
    return append([]byte(xml.Header), output...), nil
}
```

Items are sorted by `PubDate` descending (most recent first) via `itemsSorted()`:

```go
func itemsSorted(items []FeedItem) []FeedItem {
    sorted := make([]FeedItem, len(items))
    copy(sorted, items)
    sort.Slice(sorted, func(i, j int) bool {
        return sorted[i].PubDate.After(sorted[j].PubDate)
    })
    return sorted
}
```

### API Endpoints

| Endpoint | Description | Auth |
|----------|-------------|------|
| `GET /api/v1/feed.xml` | Global RSS feed | Optional; `?repo_group=name` filters by group |
| `GET /api/v1/feed/config` | View feed configuration | Admin only |
| `PUT /api/v1/feed/config` | Update feed configuration | Admin only |

The `feed.xml` endpoint optionally supports filtering: `GET /api/v1/feed.xml?repo_group=myproject` returns only items from that repo group via `GetItemsForRepoGroup()`.

### Feed Configuration

```toml
[feed]
enabled     = true
title       = "Asika PR Feed"
max_items   = 50
public_feed = false
```

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | bool | `true` | Enable the RSS feed |
| `title` | string | `"Asika PR Feed"` | Feed title in RSS XML |
| `max_items` | int | `50` | Maximum items in ring buffer |
| `public_feed` | bool | `false` | Allow unauthenticated feed access |

The `PublicFeed` flag controls whether the RSS endpoint requires authentication. When `false`, only authenticated users (with at least viewer role) can access the feed.

### Global Feed Singleton

The feed follows a singleton pattern for global access:

```go
var globalFeed *Feed
var globalFeedMu sync.Mutex

func InitGlobalFeed(cfg models.FeedConfig) { ... }
func GlobalFeed() *Feed { ... }
```

`InitGlobalFeed()` is called during daemon startup. `GlobalFeed()` is used by the HTTP handler and the subscriber goroutine. If accessed before initialization, it creates a default-configured feed.

```mermaid
sequenceDiagram
    participant P as Platform
    participant EB as Event Bus
    participant FS as Feed Subscriber
    participant F as Feed (ring buffer)
    participant H as HTTP Handler
    participant U as User

    P->>EB: PR opened event
    EB->>FS: Deliver event
    FS->>F: AddEvent(EventPROpened, pr)
    F->>F: Append item, trim if > maxItems

    P->>EB: PR merged event
    EB->>FS: Deliver
    FS->>F: AddEvent(EventPRMerged, pr)

    U->>H: GET /api/v1/feed.xml
    H->>F: GetItems() or GetItemsForRepoGroup()
    F-->>H: []FeedItem (sorted desc)
    H->>H: GenerateRSS(items, baseURL)
    H-->>U: RSS 2.0 XML
```

---

## Scheduled Reports

The reports system (`daemon/reports/reports.go`) generates periodic summaries of repository activity, including DORA metrics, PR overviews, and contributor statistics. It uses `robfig/cron/v3` for scheduling.

### Scheduler Structure

```go
type Scheduler struct {
    cfg  ScheduleConfig
    cron *cron.Cron
    stop chan struct{}
}
```

### Cron Scheduling

The scheduler supports both named shortcuts and custom cron expressions:

| Named Schedule | Cron Equivalent |
|---------------|-----------------|
| `hourly` | `@hourly` |
| `daily` | `@daily` |
| `weekly` (default) | `@weekly` |
| `monthly` | `@monthly` |

Custom expressions like `0 9 * * 1` (every Monday at 9 AM) are also supported. The `isValidCron()` function validates the expression:

```go
func cronSchedule(expr string) string {
    switch expr {
    case "hourly":  return "@hourly"
    case "daily":   return "@daily"
    case "weekly":  return "@weekly"
    case "monthly": return "@monthly"
    default:        return expr
    }
}
```

Invalid expressions fall back to weekly with a warning.

```mermaid
flowchart TD
    A[Start scheduler] --> B{Enabled?}
    B -->|No| C[Skip]
    B -->|Yes| D{Valid cron expression?}
    D -->|Invalid| E[Warn + fallback to weekly]
    D -->|Valid| F[Schedule with cron/v3]
    E --> F
    F --> G[Run periodically]
    G --> H[generateReport]
    H --> I[Fetch stats via internal HTTP]
    I --> J[Format report]
    J --> K[Send to all notifiers]
    K --> L[Store in report_history]
    L --> G
```

### Report Generation Pipeline

The `runReport()` method orchestrates report generation:

```go
func (s *Scheduler) runReport() {
    report, period, err := s.generateReport()
    if err != nil { return }

    s.sendReport(report)

    // Store in history
    entry := db.ReportHistoryEntry{
        ID:        fmt.Sprintf("%d", time.Now().UnixNano()),
        Timestamp: time.Now(),
        Period:    period,
        Content:   report,
    }
    data, _ := json.Marshal(entry)
    db.PutReportHistory(entry.ID, data)
}
```

### Stats Fetching via Internal HTTP

`generateReport()` fetches statistics by making internal HTTP requests to the daemon's own API:

```go
func (s *Scheduler) generateReport() (string, int, error) {
    period := 7  // default: 7 days
    if s.cfg.PeriodDays > 0 {
        period = s.cfg.PeriodDays
    }

    stats, err := fetchStats(addr, period)
    teamStats, _ := fetchTeamStats(addr, period)

    report := formatReportHTML(stats, teamStats, period)
    return report, period, nil
}
```

The internal requests use a special `X-Internal-Report` header for authentication, avoiding the need for API tokens in the loopback connection.

### DORA Metrics

The report includes four key DORA (DevOps Research and Assessment) metrics:

| Metric | Field | Description |
|--------|-------|-------------|
| Deployment Frequency | `deployment_frequency` | Average deployments per day |
| Lead Time | `lead_time_hours` | Average time from commit to deployment (hours) |
| Change Failure Rate | `change_failure_rate` | Percentage of changes causing failures |
| MTTR | `mttr_hours` | Mean time to recovery (hours) |

These are sourced from the stats API endpoint `GET /api/v1/stats`.

### Report Formats

The system supports two output formats:

**formatReport()** — Plain text (for email clients, console):
```
📊 Asika DORA Report (last 7 days)

Deployments/Day: 3.2
Lead Time: 4.5 hours
Failure Rate: 5.0%
MTTR: 1.2 hours

Overview:
  Total PRs: 45
  Open: 12
  Merged: 30
  Queue Items: 3
  Failed Queue: 0

By Repo Group:
  frontend: 20
  backend: 25
```

**formatReportHTML()** — Enriched text with additional breakdowns:

```
📊 Asika Weekly Report (last 7 days)

DORA Metrics:
  Deployments/Day: 3.2
  Lead Time: 4.5 hours
  Failure Rate: 5.0%
  MTTR: 1.2 hours

PR Overview:
  Total PRs: 45 | Open: 12 | Merged: 30
  Queue Items: 3 | Failed Queue: 0

By Repo Group:
  frontend: 20
  backend: 25

By Platform:
  github: 30
  gitlab: 15

Top Contributors:
  1. alice — opened: 15, merged: 12, reviewed: 8
  2. bob — opened: 10, merged: 9, reviewed: 5
```

The HTML format (despite its name, it's still Markdown text) includes additional sections for platform breakdowns and top contributors from `TeamStats`.

### Report History

Generated reports are stored in the `report_history` bucket of the bbolt database. Each entry contains:

```go
type ReportHistoryEntry struct {
    ID        string    `json:"id"`
    Timestamp time.Time `json:"timestamp"`
    Period    int       `json:"period"`    // days
    Content   string    `json:"content"`   // formatted report text
}
```

### Notification Delivery

Reports are delivered through the same notification system used by other daemon services. The `sendReport()` function iterates all configured `Notify` channels and sends the report body as a message:

| Notifier Type | Handler |
|---------------|---------|
| `smtp` | `SMTPNotifier` |
| `telegram` | `TelegramNotifier` |
| `discord` | `DiscordNotifier` |
| `slack` | `SlackNotifier` |
| `slack_bot` | `SlackBotNotifier` |
| `feishu` | `FeishuNotifier` |
| `webhook` | `WebhookNotifier` |
| `msteams` | `MSTeamsNotifier` |
| `dingtalk` | `DingTalkNotifier` |
| `wecom` | `WeComNotifier` |

Each delivery has a 30-second timeout and failure is logged but does not prevent delivery to other channels.

### Report Configuration

```toml
[report]
enabled    = true
cron       = "weekly"
period_days = 7
```

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | bool | `false` | Enable scheduled reports |
| `cron` | string | `"weekly"` | Cron expression or named schedule |
| `period_days` | int | `7` | Number of days to include in report |

```mermaid
flowchart LR
    subgraph "Feed System"
        direction LR
        EB[Event Bus] --> FS[Feed Subscriber]
        FS --> RB[(Ring Buffer)]
        RB --> RSS[RSS 2.0 XML]
        RSS -->|GET /feed.xml| USER[End User]
    end

    subgraph "Report System"
        direction LR
        CRON[cron/v3] --> SCHED[Scheduler]
        SCHED -->|Internal HTTP| API[Stats API]
        API --> FORMAT[Format Report]
        FORMAT --> NOTIFY[Notification Sender]
        NOTIFY -->|Email| EMAIL[SMTP]
        NOTIFY -->|Chat| CHAT[Telegram/Discord/Feishu]
        FORMAT --> STORE[report_history bucket]
    end
```

## Comparison

| Feature | RSS Feed | Reports |
|---------|----------|---------|
| Delivery | Pull (HTTP) | Push (notifications) |
| Trigger | Event-driven | Time-scheduled |
| Data | Real-time per-event | Aggregated period summary |
| Retention | Ring buffer, max 50 items | Persistent (report_history) |
| Format | RSS 2.0 XML | Plain text / Markdown |
| Consumer | RSS readers, browsers | Email, chat bots |
