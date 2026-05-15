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

## RSS Feed 环形缓冲区完整流程图

```mermaid
flowchart TD
    subgraph "事件输入"
        E1[PR 事件到达 AddEvent] --> E2{pr == nil?}
        E2 -->|是| E3[直接返回]
        E2 -->|否| E4[构建 FeedItem]
    end

    subgraph "FeedItem 构建"
        E4 --> F1[设置 Title: [事件类型] 标题 - PR #N]
        F1 --> F2[设置 Link: pr.HTMLURL]
        F2 --> F3[设置 Author: pr.Author]
        F3 --> F4[设置 PubDate: time.Now]
        F4 --> F5[生成 GUID: repoGroup/platform/prNumber/eventType]
        F5 --> F6{事件类型?}
    end

    subgraph "事件类型处理"
        F6 -->|EventPROpened| G1[Description: PR opened by author]
        F6 -->|EventPRMerged| G2[Description: PR merged]
        F6 -->|EventPRClosed| G3[Description: PR closed]
        F6 -->|EventPRApproved| G4[Description: PR approved]
        F6 -->|EventPRReopened| G5[Description: PR reopened]
        F6 -->|default| G6[直接返回, 不支持的事件类型]
    end

    subgraph "缓冲区写入"
        G1 --> H1[加写锁 f.mu.Lock]
        G2 --> H1
        G3 --> H1
        G4 --> H1
        G5 --> H1
        H1 --> H2[append 到 items 切片]
        H2 --> H3{len(items) > maxItems?}
        H3 -->|否| H4[保持当前内容]
        H3 -->|是| H5[裁剪: items[len(items)-maxItems:]]
        H4 --> H6[释放写锁 defer mu.Unlock]
        H5 --> H6
    end

    subgraph "读取与排序"
        H6 --> R1[GetItems / GetItemsForRepoGroup]
        R1 --> R2[加读锁 f.mu.RLock]
        R2 --> R3[复制 items 切片]
        R3 --> R4[itemsSorted: 按 PubDate 降序排序]
        R4 --> R5[返回排序后的副本]
    end

    subgraph "输出"
        R5 --> O1[GenerateRSS]
        O1 --> O2[生成 RSS 2.0 XML]
        O2 --> O3[返回 HTTP 响应]
    end

    style E1 fill:#e3f2fd
    style O3 fill:#e3f2fd
```

## 环形缓冲区的数据流

```mermaid
flowchart LR
    subgraph "事件流"
        direction LR
        EV1[事件 1] --> EV2[事件 2]
        EV2 --> EV3[...]
        EV3 --> EVN[事件 N]
    end

    subgraph "环形缓冲区 (maxItems=5)"
        direction LR
        SLOT1[["Item 1\n(最旧)"]] --> SLOT2[["Item 2"]]
        SLOT2 --> SLOT3[["Item 3"]]
        SLOT3 --> SLOT4[["Item 4"]]
        SLOT4 --> SLOT5[["Item 5\n(最新)"]]
    end

    EVN --> SLOT5

    subgraph "新事件到达时"
        direction TB
        NEW[新事件到达] --> CHECK{buffer 已满?}
        CHECK -->|否| APPEND[追加到末尾]
        CHECK -->|是| TRIM[移除最旧项 + 追加新项]
    end

    subgraph "按 PubDate 降序排序"
        direction TB
        SORT1[复制切片] --> SORT2[sort.Slice]
        SORT2 --> SORT3[PubDate.After 比较]
        SORT3 --> SORTED[最新的排在前面]
    end
```

### 事件 Subscriber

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

## StartFeedSubscriber 订阅事件总线时序图

```mermaid
sequenceDiagram
    participant MAIN as Main / Init
    participant FS as Feed Subscriber
    participant EB as Event Bus
    participant GF as GlobalFeed()
    participant F as Feed Instance

    Note over MAIN: 应用启动阶段

    MAIN->>GF: InitGlobalFeed(cfg)
    GF->>F: NewFeed(cfg)
    F-->>GF: Feed 实例
    GF-->>MAIN: 全局 feed 初始化完成

    MAIN->>FS: StartFeedSubscriber()
    FS->>FS: go func() 启动后台 goroutine
    FS->>EB: events.Subscribe()

    Note over FS: 后台 goroutine 持续运行

    loop 事件循环 (阻塞等待)
        EB-->>FS: 收到事件 event
        FS->>FS: switch event.Type

        alt EventPROpened
            FS->>GF: GlobalFeed()
            GF-->>FS: 全局 Feed 实例
            FS->>FS: AddEvent(EventPROpened, pr)
        else EventPRMerged
            FS->>GF: GlobalFeed()
            GF-->>FS: Feed 实例
            FS->>FS: AddEvent(EventPRMerged, pr)
        else EventPRClosed
            FS->>GF: GlobalFeed()
            GF-->>FS: Feed 实例
            FS->>FS: AddEvent(EventPRClosed, pr)
        else EventPRApproved
            FS->>GF: GlobalFeed()
            GF-->>FS: Feed 实例
            FS->>FS: AddEvent(EventPRApproved, pr)
        else EventPRReopened
            FS->>GF: GlobalFeed()
            GF-->>FS: Feed 实例
            FS->>FS: AddEvent(EventPRReopened, pr)
        else 其他事件类型
            Note over FS: 忽略, 不加入 RSS
        end

        Note over F: 自动裁剪到 maxItems
    end

    Note over FS: 持续运行直到事件总线关闭
```

### Subscriber 的并发设计

`StartFeedSubscriber` 的后台 goroutine 设计要点:

1. **事件循环**: `for event := range ch` 是一个阻塞循环。当事件总线上没有事件时，goroutine 休眠，不消耗 CPU
2. **过滤机制**: switch 语句只处理 5 种 PR 事件，其他事件（如 `EventSpamDetected`、`EventSyncCompleted`）被忽略
3. **全局单例**: 通过 `GlobalFeed()` 访问全局 feed 实例，内部使用 `sync.Mutex` 确保线程安全
4. **后台运行**: goroutine 的生命周期与事件总线绑定，事件总线关闭后 goroutine 自然退出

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

## GenerateRSS XML 生成流程图

```mermaid
flowchart TD
    subgraph "输入"
        A1[Feed.GenerateRSS(items, baseURL)] --> A2[读锁 f.mu.RLock]
        A2 --> A3[读取 f.title 和 f.maxItems]
        A3 --> A4[释放读锁 f.mu.RUnlock]
    end

    subgraph "RSS Channel 构建"
        A4 --> B1[创建 RSSChannel]
        B1 --> B2[设置 Title: f.title]
        B2 --> B3[设置 Link: baseURL]
        B3 --> B4[设置 Description: Asika PR Activity Feed]
        B4 --> B5[预分配 Items 切片]
    end

    subgraph "FeedItem → RSSItem 转换"
        B5 --> C1[遍历 items]
        C1 --> C2[读取 FeedItem]
        C2 --> C3[构建 RSSItem]
        C3 --> C4[Title: item.Title]
        C4 --> C5[Link: item.Link]
        C5 --> C6[Description: item.Description]
        C6 --> C7[Author: item.Author]
        C7 --> C8[PubDate: item.PubDate.Format(time.RFC1123Z)]
        C8 --> C9[GUID: item.GUID]
        C9 --> C10[追加到 channel.Items]
        C10 --> C11{还有下一个 item?}
        C11 -->|是| C1
        C11 -->|否| C12[所有 item 转换完成]
    end

    subgraph "RSS 结构组装"
        C12 --> D1[创建 RSS 根元素]
        D1 --> D2[XMLName: rss]
        D2 --> D3[Version: 2.0]
        D3 --> D4[Channel: 刚才构建的 RSSChannel]
    end

    subgraph "XML 序列化"
        D4 --> E1[xml.MarshalIndent(rss, \"\", \"  \")]
        E1 --> E2{序列化成功?}
        E2 -->|否| E3[返回 error]
        E2 -->|是| E4[在 XML 头部添加 xml.Header]
        E4 --> E5[返回 []byte]
    end

    subgraph "最终输出"
        E5 --> F1[HTTP handler 接收 XML bytes]
        F1 --> F2[设置 Content-Type: application/rss+xml]
        F2 --> F3[向客户端写入 XML 响应]
    end

    style A1 fill:#e8f5e9
    style F3 fill:#e8f5e9
```

### RSS XML 结构详解

生成的 RSS 2.0 XML 结构如下:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Asika PR Feed</title>
    <link>https://asika.example.com</link>
    <description>Asika PR Activity Feed</description>
    <item>
      <title>[MERGED] Fix login bug - PR #42</title>
      <link>https://github.com/owner/repo/pull/42</link>
      <description>PR #42 merged in mygroup/github</description>
      <author>alice</author>
      <pubDate>Mon, 15 May 2026 14:30:00 +0000</pubDate>
      <guid>mygroup/github/42/merged</guid>
    </item>
    <item>
      <title>[OPENED] Add new feature - PR #41</title>
      <link>https://github.com/owner/repo/pull/41</link>
      <description>PR #41 opened by bob in mygroup/github</description>
      <author>bob</author>
      <pubDate>Mon, 15 May 2026 12:00:00 +0000</pubDate>
      <guid>mygroup/github/41/opened</guid>
    </item>
  </channel>
</rss>
```

| XML 元素 | 对应字段 | 说明 |
|----------|----------|------|
| `<rss version="2.0">` | RSS 根元素 | 命名空间声明 |
| `<channel>` | RSSChannel 结构体 | 包含频道元数据 |
| `<title>` | Feed.title 配置 | 可配置的频道标题 |
| `<link>` | generateRSS 的 baseURL 参数 | 回源链接 |
| `<description>` | 硬编码 | "Asika PR Activity Feed" |
| `<item>` | RSSItem 结构体 | 每个 PR 事件对应一个 item |
| `<item>/<title>` | FeedItem.Title | `[事件类型] PR标题 - PR #编号` |
| `<item>/<link>` | FeedItem.Link | PR 的 HTML URL |
| `<item>/<description>` | FeedItem.Description | 事件描述 |
| `<item>/<author>` | FeedItem.Author | PR 创建者 |
| `<item>/<pubDate>` | FeedItem.PubDate | RFC1123Z 格式时间 |
| `<item>/<guid>` | FeedItem.GUID | 全局唯一标识符 |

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

### Feed 配置项效果说明

**enabled**:
控制 RSS feed 的启用状态。当禁用时，`AddEvent` 仍会被调用但事件不会被添加到缓冲区（通过 `UpdateConfig` 设置）。`GET /api/v1/feed.xml` 端点返回 404 或空 feed。

**title**:
RSS XML 中 `<channel><title>` 元素的内容。RSS 阅读器将此显示为 feed 的名称。默认为 "Asika PR Feed"。

**max_items**:
环形缓冲区的最大容量。缓冲区达到此上限后，新事件会替换最旧的事件。影响:
- 较小的值（如 20）节省内存但历史事件很快丢失
- 较大的值（如 200）保留更长的历史但增加内存占用和 RSS 响应体大小
- RSS 阅读器通常只显示最近 10-20 条，所以默认 50 是合理的折中

**public_feed**:
控制 RSS 端点的认证要求。当为 true 时，任何客户端都可以读取 RSS feed（无需 API token）。当为 false 时，需要有效的认证信息。这个配置在需要将 RSS feed 集成到公共 RSS 阅读器时非常有用。

### UpdateConfig 运行时更新

Feed 的配置可以在运行时通过 `PUT /api/v1/feed/config` API 更新:

```go
func (f *Feed) UpdateConfig(cfg models.FeedConfig) {
    f.mu.Lock()
    defer f.mu.Unlock()
    f.enabled = cfg.Enabled
    f.title = cfg.Title
    if cfg.MaxItems > 0 {
        f.maxItems = cfg.MaxItems
    }
}
```

更新是热重载的，不需要重启服务。当 `maxItems` 变小后，下一次 `AddEvent` 调用会自动裁剪多余项。

### 代码逐行解析: AddEvent

```go
func (f *Feed) AddEvent(eventType events.EventType, pr *models.PRRecord) {
    // nil 安全检查: 防止事件总线推送空 PR
    if pr == nil {
        return
    }

    // 第 1 步: 构建 FeedItem
    // Title 格式: [事件类型] PR标题 - PR #编号
    // 例如: [MERGED] Fix login bug - PR #42
    item := FeedItem{
        Title:     fmt.Sprintf("[%s] %s - PR #%d", actionLabel(eventType), pr.Title, pr.PRNumber),
        Link:      pr.HTMLURL,
        Author:    pr.Author,
        PubDate:   time.Now(),
        // GUID 唯一性: 同一个 PR 的不同事件有不同 GUID
        // 例如: mygroup/github/42/opened vs mygroup/github/42/merged
        GUID:      fmt.Sprintf("%s/%s/%d/%s", pr.RepoGroup, pr.Platform, pr.PRNumber, eventType),
        RepoGroup: pr.RepoGroup,
        Platform:  pr.Platform,
        PRNumber:  pr.PRNumber,
    }

    // 第 2 步: 根据事件类型设置描述
    switch eventType {
    case events.EventPROpened:
        item.Description = fmt.Sprintf("PR #%d opened by %s in %s/%s", pr.PRNumber, pr.Author, pr.RepoGroup, pr.Platform)
    case events.EventPRMerged:
        item.Description = fmt.Sprintf("PR #%d merged in %s/%s", pr.PRNumber, pr.RepoGroup, pr.Platform)
    case events.EventPRClosed:
        item.Description = fmt.Sprintf("PR #%d closed in %s/%s", pr.PRNumber, pr.RepoGroup, pr.Platform)
    case events.EventPRApproved:
        item.Description = fmt.Sprintf("PR #%d approved in %s/%s", pr.PRNumber, pr.RepoGroup, pr.Platform)
    case events.EventPRReopened:
        item.Description = fmt.Sprintf("PR #%d reopened in %s/%s", pr.PRNumber, pr.RepoGroup, pr.Platform)
    default:
        return  // 不支持的事件类型，不加入 RSS
    }

    // 第 3 步: 线程安全地追加到缓冲区
    f.mu.Lock()
    defer f.mu.Unlock()

    f.items = append(f.items, item)
    // 第 4 步: 裁剪到 maxItems
    // 移除最旧的 (切片前部的) 条目
    if len(f.items) > f.maxItems {
        f.items = f.items[len(f.items)-f.maxItems:]
    }
}
```

### 代码逐行解析: itemsSorted

```go
func itemsSorted(items []FeedItem) []FeedItem {
    // 复制原始切片，避免修改缓冲区内容
    // 这是线程安全的重要保障: 读操作不写回原始数据
    sorted := make([]FeedItem, len(items))
    copy(sorted, items)

    // 按 PubDate 降序排序 (最新的在前)
    // RSS 标准建议 item 按时间倒序排列
    sort.Slice(sorted, func(i, j int) bool {
        return sorted[i].PubDate.After(sorted[j].PubDate)
    })
    return sorted
}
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

### Report Scheduler 完整 cron 调度图

```mermaid
flowchart TD
    subgraph "调度器启动"
        A1[NewScheduler(cfg)] --> A2[验证配置: cfg.Cron 为空?]
        A2 -->|是| A3[设为默认 weekly]
        A2 -->|否| A4[使用配置值]
        A3 --> A5[Scheduler 创建完成]
        A4 --> A5
    end

    subgraph "Start 启动"
        A5 --> B1[Start 被调用]
        B1 --> B2{cfg.Enabled?}
        B2 -->|否| B3[记录: 定时报告已禁用]
        B2 -->|是| B4[获取 cron 表达式]
    end

    subgraph "Cron 表达式处理"
        B4 --> C1{表达式为空?}
        C1 -->|是| C2[设为 weekly]
        C1 -->|否| C3[isValidCron 验证]
        C3 --> C4{有效表达式?}
        C4 -->|否| C5[记录警告: 无效 cron]
        C5 --> C6[回退到 weekly]
        C4 -->|是| C7[cronSchedule 转换]
        C6 --> C7
        C2 --> C7
    end

    subgraph "Cron 调度器注册"
        C7 --> D1[创建 cron.Cron 实例]
        D1 --> D2[配置 cron.WithLogger(slogCronLogger)]
        D2 --> D3[cron.AddFunc(schedule, runReport)]
        D3 --> D4{注册成功?}
        D4 -->|否| D5[记录错误并返回]
        D4 -->|是| D6[cron.Start 启动定时器]
    end

    subgraph "定时触发"
        D6 --> E1[等待 cron 触发]
        E1 --> E2[收到触发信号]
        E2 --> E3[执行 runReport]
    end

    subgraph "runReport"
        E3 --> F1[generateReport]
        F1 --> F2{生成成功?}
        F2 -->|否| F3[记录 error 日志]
        F2 -->|是| F4[sendReport 通知投递]
        F4 --> F5[创建 ReportHistoryEntry]
        F5 --> F6[JSON 序列化]
        F6 --> F7[db.PutReportHistory 持久化]
        F7 --> E1
        F3 --> E1
    end

    subgraph "停止"
        S1[Stop 被调用] --> S2[cron.Stop]
        S2 --> S3[close(s.stop)]
        S3 --> S4[调度器停止]
    end
```

### Cron 表达式验证详细流程

```mermaid
flowchart TD
    A[isValidCron 入口] --> B[检查是否匹配命名计划]
    B --> C{expr == hourly/daily/weekly/monthly?}
    C -->|是| D[返回 true]
    C -->|否| E[尝试 cron.ParseStandard]
    E --> F{解析成功?}
    F -->|是| G[返回 true]
    F -->|否| H[返回 false]

    style D fill:#c8e6c9
    style G fill:#c8e6c9
    style H fill:#ffcdd2
```

### cronSchedule 映射表

```go
func cronSchedule(expr string) string {
    switch expr {
    case "hourly":
        return "@hourly"   // 每小时: 0 * * * *
    case "daily":
        return "@daily"    // 每天午夜: 0 0 * * *
    case "weekly":
        return "@weekly"   // 每周日午夜: 0 0 * * 0
    case "monthly":
        return "@monthly"  // 每月 1 日午夜: 0 0 1 * *
    default:
        return expr        // 自定义表达式原样传递
    }
}
```

| 自定义表达式 | 含义 | 示例用途 |
|-------------|------|----------|
| `0 9 * * 1` | 每周一早上 9 点 | 周报告 |
| `0 0 1 * *` | 每月 1 日午夜 | 月报告 |
| `0 */6 * * *` | 每 6 小时 | 高频报告 |
| `30 8 * * 1-5` | 工作日 8:30 | 每日晨会报告 |

### RunReport 生成管道

`runReport()` 方法协调报告生成:

```mermaid
flowchart TD
    A[runReport] --> B[generateReport]
    B --> C[解析 config.Server.Listen]
    C --> D[确定端口: 默认 :8080]
    D --> E[确定 period: 默认 7 天]
    E --> F[fetchStats: 内部 HTTP GET /api/v1/stats]
    F --> G{fetch 成功?}
    G -->|否| H[返回错误]
    G -->|是| I[fetchTeamStats: 内部 HTTP GET /api/v1/stats/team]
    I --> J[formatReportHTML(stats, teamStats, period)]
    J --> K[返回 report, period, nil]
    H --> L[记录 error, 直接返回]

    K --> M[分离路径]
    M --> N[sendReport]
    M --> O[存储历史]
    N --> N1[获取所有 Notify 配置]
    N1 --> N2[创建 Notifier 实例]
    N2 --> N3[发送到所有渠道]
    O --> O1[创建 ReportHistoryEntry]
    O1 --> O2[JSON 编码]
    O2 --> O3[PutReportHistory]
```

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

### Internal HTTP Stats Fetching 流程图

```mermaid
flowchart TD
    subgraph "generateReport"
        A[generateReport] --> B[解析监听地址]
        B --> C{addr 以 : 开头?}
        C -->|是| D[拼接为 localhost:port]
        C -->|否| E[直接使用地址]
        D --> F[构造 stats URL]
        E --> F
    end

    subgraph "fetchStats"
        F --> G[fetchStats(addr, period)]
        G --> H[URL: http://localhost{addr}/api/v1/stats?period={n}]
        H --> I[创建 HTTP GET 请求]
        I --> J[设置 Header: X-Internal-Report=true]
        J --> K[发送请求]
        K --> L{HTTP 状态码 == 200?}
        L -->|否| M[返回 error]
        L -->|是| N[JSON 解码 response body]
        N --> O[返回 stats map]
    end

    subgraph "fetchTeamStats"
        F --> P[fetchTeamStats(addr, period)]
        P --> Q[URL: http://localhost{addr}/api/v1/stats/team?period={n}]
        Q --> R[创建 HTTP GET 请求]
        R --> S[设置 Header: X-Internal-Report=true]
        S --> T[发送请求]
        T --> U{HTTP 状态码 == 200?}
        U -->|否| V[返回 nil, 不报错]
        U -->|是| W[JSON 解码 TeamStats]
        W --> X[返回 TeamStats 指针]
    end

    subgraph "报告格式化"
        O --> Y[formatReportHTML(stats, teamStats, period)]
        V --> Y
        X --> Y
        Y --> Z[返回格式化后的报告字符串]
    end

    style M fill:#ffcdd2
    style V fill:#fff9c4
```

### FetchStats 内部HTTP调用的设计原理

`fetchStats` 和 `fetchTeamStats` 通过内部 HTTP 调用自身 API 获取数据，这种设计有以下考量:

| 设计决策 | 理由 |
|----------|------|
| 内部 HTTP | 复用已有的 stats API，避免重复实现统计逻辑 |
| localhost 环回 | 不经过外部网络，低延迟，高安全 |
| X-Internal-Report 头 | 防止外部请求伪装为内部报表请求 |
| 30 秒超时 | 防止 stats API 响应慢导致 report 生成阻塞 |
| fetchTeamStats 容错 | 即使获取失败也不影响主报告生成 |

### DORA Metrics

The report includes four key DORA (DevOps Research and Assessment) metrics:

| Metric | Field | Description |
|--------|-------|-------------|
| Deployment Frequency | `deployment_frequency` | Average deployments per day |
| Lead Time | `lead_time_hours` | Average time from commit to deployment (hours) |
| Change Failure Rate | `change_failure_rate` | Percentage of changes causing failures |
| MTTR | `mttr_hours` | Mean time to recovery (hours) |

These are sourced from the stats API endpoint `GET /api/v1/stats`.

## DORA 指标计算公式和说明

### 部署频率 (Deployment Frequency)

```
部署频率 = 统计周期内部署次数 / 统计周期天数
```

部署频率衡量团队交付软件的频率。频率越高，说明团队的持续交付能力越强。DORA 将部署频率分为四个等级:

| 等级 | 频率 | 对应绩效 |
|------|------|----------|
| Elite | 按需部署 (每天多次) | 最高绩效 |
| High | 每周 1 次到每月 1 次 | 高绩效 |
| Medium | 每月 1 次到每 6 月 1 次 | 中等绩效 |
| Low | 少于每 6 月 1 次 | 低绩效 |

系统中该指标通过 `stats["deployment_frequency"]` 获取，格式为 `float64`，表示平均每天部署次数。

### 变更前置时间 (Lead Time)

```
变更前置时间 (小时) = 从代码提交到在生产环境部署的平均时间
```

前置时间衡量从代码提交到部署上线的总耗时。时间越短，团队响应业务需求的速度越快。DORA 等级划分:

| 等级 | 前置时间 | 对应绩效 |
|------|----------|----------|
| Elite | 少于 1 小时 | 最高绩效 |
| High | 1 天到 1 周 | 高绩效 |
| Medium | 1 周到 1 月 | 中等绩效 |
| Low | 1 月到 6 月 | 低绩效 |

系统中该指标通过 `stats["lead_time_hours"]` 获取，表示平均小时数。

### 变更失败率 (Change Failure Rate)

```
变更失败率 = 导致生产环境故障的变更次数 / 总变更次数 × 100%
```

变更失败率衡量部署的可靠性。失败率越低，说明代码质量和测试覆盖越好。DORA 等级划分:

| 等级 | 失败率 | 对应绩效 |
|------|--------|----------|
| Elite | 0% - 15% | 最高绩效 |
| High | 16% - 30% | 高绩效 |
| Medium | 31% - 45% | 中等绩效 |
| Low | > 45% | 低绩效 |

系统中该指标通过 `stats["change_failure_rate"]` 获取，为 0-1 之间的小数（报告中乘以 100 显示为百分比）。

### 故障恢复时间 (MTTR - Mean Time to Recovery)

```
MTTR (小时) = 生产环境故障的总恢复时间 / 故障次数
```

MTTR 衡量团队从故障中恢复的速度。时间越短，团队的运维能力和系统弹性越好。DORA 等级划分:

| 等级 | MTTR | 对应绩效 |
|------|------|----------|
| Elite | 少于 1 小时 | 最高绩效 |
| High | 少于 1 天 | 高绩效 |
| Medium | 少于 1 周 | 中等绩效 |
| Low | 超过 1 周 | 低绩效 |

系统中该指标通过 `stats["mttr_hours"]` 获取，表示平均小时数。

### DORA 度量在代码中的计算

```go
// 从 stats API 获取原始数据
stats = {
    "deployment_frequency": 3.2,    // 每天 3.2 次部署
    "lead_time_hours": 4.5,         // 平均 4.5 小时
    "change_failure_rate": 0.05,    // 5% 的变更导致故障
    "mttr_hours": 1.2,              // 平均 1.2 小时恢复
}

// 在 formatReport 和 formatReportHTML 中转换为可读格式
report := fmt.Sprintf("Deployments/Day: %.1f\n", deployments)    // "Deployments/Day: 3.2"
report += fmt.Sprintf("Lead Time: %.1f hours\n", leadTime)      // "Lead Time: 4.5 hours"
report += fmt.Sprintf("Failure Rate: %.1f%%\n", failureRate*100) // "Failure Rate: 5.0%"
report += fmt.Sprintf("MTTR: %.1f hours\n", mttr)               // "MTTR: 1.2 hours"
```

### DORA 指标在报告中的呈现

```
📊 Asika DORA Report (last 7 days)

Deployments/Day: 3.2       ← 对应 Elite 等级
Lead Time: 4.5 hours       ← 对应 High 等级 (少于 1 天)
Failure Rate: 5.0%         ← 对应 Elite 等级 (0-15%)
MTTR: 1.2 hours            ← 对应 High 等级 (少于 1 天)
```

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

### formatReport 格式解析

```mermaid
flowchart TD
    subgraph "formatReport (纯文本)"
        A1[输入 stats map] --> A2[提取 period_days]
        A2 --> A3[类型断言: interface → float64]
        A3 --> A4{断言成功?}
        A4 -->|否| A5[period = 0]
        A4 -->|是| A6[int(v)]
        A5 --> B1[提取 DORA 指标]
        A6 --> B1
        B1 --> B2[deployment_frequency]
        B2 --> B3[lead_time_hours]
        B3 --> B4[change_failure_rate]
        B4 --> B5[mttr_hours]
        B5 --> C1[提取 PR 概览]
        C1 --> C2[total_prs, merged_prs, open_prs]
        C2 --> C3[queue_items, failed_queue]
        C3 --> D1[提取分组统计]
        D1 --> D2{prs_by_repo_group 存在?}
        D2 -->|是| D3[按组遍历并格式化]
        D2 -->|否| D4[跳过]
        D3 --> E1[拼接报告字符串]
        D4 --> E1
        E1 --> F1[返回纯文本字符串]
    end

    subgraph "formatReportHTML (增强文本)"
        A1 --> A2
        A2 --> A3
        A3 --> B1
        B1 --> B2
        B2 --> B3
        B3 --> B4
        B4 --> B5
        B5 --> C1
        C1 --> C2
        C2 --> C3
        C3 --> D1
        D1 --> H1[提取平台统计]
        H1 --> H2{prs_by_platform 存在?}
        H2 -->|是| H3[按平台遍历并格式化]
        H2 -->|否| H4[跳过]
        H3 --> I1[提取 Top Contributors]
        H4 --> I1
        I1 --> I2{teamStats != nil?}
        I2 -->|是| I3[遍历 TopContributors]
        I3 --> I4[格式化: 排名 - 作者 — 统计]
        I2 -->|否| I5[跳过]
        I4 --> J1[拼接报告字符串]
        I5 --> J1
        J1 --> J2[返回增强文本字符串]
    end
```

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

### sendReport 通知投递时序图

```mermaid
sequenceDiagram
    participant S as Scheduler
    participant CFG as Config
    participant NF as Notifier Factory
    participant N as Notifier (各渠道)
    participant DB as bbolt
    participant LOG as Logger

    Note over S: sendReport(reportBody)

    S->>CFG: config.Current()
    CFG-->>S: cfg

    S->>S: cfg.Notify 为空?
    alt 无通知渠道
        S->>LOG: Warn: 无通知渠道
        Note over S: 报告不会投递但会存储
    end

    S->>NF: 遍历 cfg.Notify
    loop 每个通知渠道
        NF->>NF: createNotifier(nc)
        alt smtp
            NF->>NF: NewSMTPNotifier
        else telegram
            NF->>NF: NewTelegramNotifier
        else discord
            NF->>NF: NewDiscordNotifier
        else slack
            NF->>NF: NewSlackNotifier
        else slack_bot
            NF->>NF: NewSlackBotNotifier
        else feishu
            NF->>NF: NewFeishuNotifier
        else webhook
            NF->>NF: NewWebhookNotifier
        else msteams
            NF->>NF: NewMSTeamsNotifier
        else dingtalk
            NF->>NF: NewDingTalkNotifier
        else wecom
            NF->>NF: NewWeComNotifier
        else 未知类型
            NF->>NF: return nil
        end
        NF-->>N: Notifier 实例 (或 nil)

        alt notifier == nil
            S->>LOG: Warn: 创建通知器失败
        end

        Note over S: WirePlatformNotifiers
        S->>S: 创建 30s 超时 context
        S->>N: Send(ctx, "Asika Scheduled Report", reportBody)
        alt 发送成功
            N-->>S: nil
            S->>LOG: Info: 报表已发送
        else 发送失败
            N-->>S: error
            S->>LOG: Warn: 通知失败
        end
    end

    Note over S: 所有渠道发送完成

    S->>DB: 存储 ReportHistoryEntry
    DB-->>S: 存储结果
    S->>LOG: Info: 报表已生成并存储
```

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

## 报表配置项目效果说明

**enabled**:
启用或禁用定时报表生成。禁用后，Scheduler.Start() 立即返回，不创建任何 cron 任务。即使手动调用 runReport 也不会被执行（因为 Start 根本不会注册定时任务）。

**cron**:
控制报表的生成频率。支持:
- 命名计划: hourly, daily, weekly, monthly
- 标准 cron 表达式: 0 9 * * 1 (每周一 9 点), 0 0 1 * * (每月 1 日)

cron 表达式的验证通过 `isValidCron` 函数执行，无效表达式会回退到 weekly 并记录警告。

**period_days**:
控制报表统计的时间范围。例如:
- period_days = 7: 统计过去 7 天的数据（周报）
- period_days = 30: 统计过去 30 天的数据（月报）
- period_days = 1: 统计过去 24 小时的数据（日报）

period_days 通过 HTTP 查询参数 `?period=N` 传递给 stats API。

### 完整系统架构图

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

## 代码逐行解析

### NewScheduler 和 Start

```go
func NewScheduler(cfg ScheduleConfig) *Scheduler {
    // 配置兜底: 如果 cron 表达式为空，设为默认值 "weekly"
    if cfg.Cron == "" {
        cfg.Cron = defaultSchedule.Cron  // "weekly"
    }
    return &Scheduler{
        cfg:  cfg,
        stop: make(chan struct{}),
    }
}

func (s *Scheduler) Start() {
    // 启用检查: 禁用时不执行任何操作
    if !s.cfg.Enabled {
        slog.Info("scheduled reports disabled")
        return
    }

    cronExpr := s.cfg.Cron
    if cronExpr == "" {
        cronExpr = "weekly"  // 双重兜底
    }

    // 表达式验证: 无效则回退到 weekly
    if !isValidCron(cronExpr) {
        slog.Warn("invalid cron expression, falling back to weekly", "cron", cronExpr)
        cronExpr = "weekly"
    }

    // 创建 cron 实例: 使用自定义 logger
    s.cron = cron.New(cron.WithLogger(slogCronLogger{}))
    // 注册任务: 每次 cron 触发时执行 runReport
    _, err := s.cron.AddFunc(cronSchedule(cronExpr), func() {
        s.runReport()
    })
    if err != nil {
        slog.Error("failed to schedule report", "error", err)
        return
    }
    s.cron.Start()
    slog.Info("scheduled reports started", "cron", cronExpr)
}
```

### runReport 逐行分析

```go
func (s *Scheduler) runReport() {
    slog.Info("generating scheduled report")

    // 生成报告: 包括获取 stats、格式化
    report, period, err := s.generateReport()
    if err != nil {
        slog.Error("failed to generate report", "error", err)
        return  // 报告生成失败，不发送也不存储
    }

    // 发送通知: 发送到所有配置的通知渠道
    s.sendReport(report)

    // 存储历史: 用于审计和回溯
    entry := db.ReportHistoryEntry{
        ID:        fmt.Sprintf("%d", time.Now().UnixNano()),  // 基于时间的唯一 ID
        Timestamp: time.Now(),
        Period:    period,
        Content:   report,
    }
    data, _ := json.Marshal(entry)
    if err := db.PutReportHistory(entry.ID, data); err != nil {
        slog.Warn("failed to store report history", "error", err)
    }
}
```

### generateReport 逐行分析

```go
func (s *Scheduler) generateReport() (string, int, error) {
    cfg := config.Current()
    if cfg == nil {
        return "", 0, fmt.Errorf("config not loaded")
    }

    addr := cfg.Server.Listen
    if addr == "" {
        addr = ":8080"  // 默认监听地址
    }
    if addr[0] == ':' {
        addr = "localhost" + addr  // 补全 host
    }

    period := 7  // 默认 7 天
    if s.cfg.PeriodDays > 0 {
        period = s.cfg.PeriodDays  // 使用配置值
    }

    // 获取统计数据
    stats, err := fetchStats(addr, period)
    if err != nil {
        return "", period, err
    }

    // 获取团队统计 (可选, 失败不阻塞)
    teamStats, _ := fetchTeamStats(addr, period)

    // 格式化为可读报告
    report := formatReportHTML(stats, teamStats, period)
    return report, period, nil
}
```

### createNotifier 逐行分析

```go
func createNotifier(nc models.NotifyConfig) notifier.Notifier {
    // 工厂方法: 根据配置类型创建对应的 Notifier
    switch nc.Type {
    case "smtp":
        return notifier.NewSMTPNotifier(nc.Config)
    case "telegram":
        return notifier.NewTelegramNotifier(nc.Config)
    case "discord":
        return notifier.NewDiscordNotifier(nc.Config)
    case "slack":
        return notifier.NewSlackNotifier(nc.Config)
    case "slack_bot":
        return notifier.NewSlackBotNotifier(nc.Config)
    case "feishu":
        return notifier.NewFeishuNotifier(nc.Config)
    case "webhook":
        return notifier.NewWebhookNotifier(nc.Config)
    case "msteams":
        return notifier.NewMSTeamsNotifier(nc.Config)
    case "dingtalk":
        return notifier.NewDingTalkNotifier(nc.Config)
    case "wecom":
        return notifier.NewWeComNotifier(nc.Config)
    }
    return nil  // 未知类型: 返回 nil 而不是 panic
}
```

### isValidCron 逐行分析

```go
func isValidCron(expr string) bool {
    // 检查是否为命名计划
    for _, v := range []string{"hourly", "daily", "weekly", "monthly"} {
        if expr == v {
            return true
        }
    }
    // 尝试解析为标准 cron 表达式
    // cron.ParseStandard 支持: "0 * * * *" 等标准格式
    _, err := cron.ParseStandard(expr)
    return err == nil
}
```

## 使用场景分析

### 场景 1: 周报告 (默认)

```toml
[report]
enabled = true
cron = "weekly"
period_days = 7
```

每周日午夜自动生成过去 7 天的统计报告。适合大多数团队的周报需求。

### 场景 2: 日报

```toml
[report]
enabled = true
cron = "0 9 * * 1-5"
period_days = 1
```

工作日上午 9 点生成昨天的报告。适合需要每日追踪进度的团队。

### 场景 3: 月报告

```toml
[report]
enabled = true
cron = "0 0 1 * *"
period_days = 30
```

每月 1 日凌晨生成过去 30 天的报告。适合管理层月度回顾。

## Comparison

| Feature | RSS Feed | Reports |
|---------|----------|---------|
| Delivery | Pull (HTTP) | Push (notifications) |
| Trigger | Event-driven | Time-scheduled |
| Data | Real-time per-event | Aggregated period summary |
| Retention | Ring buffer, max 50 items | Persistent (report_history) |
| Format | RSS 2.0 XML | Plain text / Markdown |
| Consumer | RSS readers, browsers | Email, chat bots |
| Configuration | `[feed]` section | `[report]` section |

## 边缘情况

**RSS Feed 边缘情况**:

| 场景 | 行为 | 说明 |
|------|------|------|
| AddEvent 收到 nil PR | 直接返回 | 防止 panic |
| maxItems = 0 | 使用默认值 50 | 配置容错 |
| 事件类型不匹配 | 返回，不加入缓冲区 | 只处理 5 种 PR 事件 |
| 大量事件同时到达 | 逐条加锁处理 | 写锁保证数据一致性 |
| GenerateRSS 时缓冲区为空 | 返回空的 RSS XML | 标准 RSS 仍然有效 |
| 并发读写 | RWMutex 保护 | 读不阻塞读，写阻塞所有操作 |
| GUID 重复 (理论上) | 相同 PR/事件类型 | 但 RSS 阅读器通常不强制唯一性 |

**Scheduled Reports 边缘情况**:

| 场景 | 行为 | 说明 |
|------|------|------|
| cron 表达式无效 | 回退到 weekly | 配置容错 |
| 内部 HTTP 请求失败 | 记录错误，报告不生成 | 下次触发重试 |
| teamStats API 返回 404 | 忽略，报告不含团队统计 | 向后兼容 |
| 所有通知渠道都失败 | 报告仍存入历史 | 可在 Web UI 中查看 |
| period_days = 0 或负数 | 使用默认值 7 | 配置容错 |
| 多个 cron 任务触发重叠 | cron/v3 确保不会并发执行 | 内置互斥 |
| 停止后立即 Start | 旧 cron 已 Stop，新 cron 重建 | 安全重启 |

## 测试策略

### Feed 测试

| 测试函数 | 测试内容 |
|----------|----------|
| NewFeed 创建 | 默认配置正确性 |
| AddEvent 追加 | 缓冲区内元素正确追加 |
| AddEvent 裁剪 | 超过 maxItems 后正确裁剪 |
| UpdateConfig 运行时更新 | 配置热更新生效 |
| GetItems 排序 | 按 PubDate 降序 |
| GetItemsForRepoGroup 过滤 | 按 repo group 筛选 |
| GenerateRSS XML 生成 | XML 结构完整，符合 RSS 2.0 标准 |
| GlobalFeed 单例 | 全局实例正确初始化 |
| StartFeedSubscriber 事件消费 | 正确处理 5 种事件类型 |

### Reports 测试

| 测试函数 | 测试内容 |
|----------|----------|
| NewScheduler 创建 | 默认配置正确性 |
| Start 启用/禁用 | enabled 控制 |
| Start 无效 cron | 回退到 weekly |
| generateReport HTTP 调用 | 内部 API 调用正确 |
| formatReport 纯文本 | 文本格式正确 |
| formatReportHTML 增强文本 | 包含额外字段 |
| sendReport 通知发送 | 通知渠道遍历 |
| cronSchedule 映射 | 命名计划 ↔ cron 表达式映射正确 |
| isValidCron 验证 | 有效/无效表达式的判断 |
| ReportHistory 存储 | 持久化正确性 |
| slogCronLogger | cron/v3 日志桥接 |