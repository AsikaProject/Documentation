# Spam Detector

The spam detector automatically identifies and handles spam pull requests across all configured platforms. It scans PRs periodically, applies detection rules, and takes action — closing the PR, leaving a comment, and broadcasting notifications — all within a single scan cycle.

## SpamDetector Structure

The `SpamDetector` struct lives in `daemon/syncer/spam.go`. It holds references to the configuration, platform clients, and a stop channel:

```go
type SpamDetector struct {
    cfg     *models.Config
    clients map[platforms.PlatformType]platforms.PlatformClient
    stop    chan struct{}
}
```

The detector is created via `NewSpamDetector(cfg)` with clients set later through `SetClients()`, or via `NewSpamDetectorWithClients(cfg, clients)` when clients are available at construction time.

### Lifecycle Management

The `SpamDetector` has a simple lifecycle controlled by the `stop` channel:

1. **Creation**: `NewSpamDetector()` or `NewSpamDetectorWithClients()` allocates the struct with an open stop channel
2. **Running**: The `Scan()` method is called periodically by an external timer — the detector itself does not own a goroutine
3. **Stopping**: `Stop()` closes the stop channel, signaling to any external select loop that the detector should cease
4. **Cleanup**: The stop channel is set to nil to prevent double-close panics

```go
func (d *SpamDetector) Stop() {
    if d.stop != nil {
        close(d.stop)
        d.stop = nil
    }
}
```

The `StopChan()` method exposes the channel for external select loops:

```go
func (d *SpamDetector) StopChan() <-chan struct{} {
    return d.stop
}
```

This pattern allows the syncer (which owns the spam detector) to coordinate shutdown across multiple components cleanly.

```mermaid
classDiagram
    class SpamDetector {
        -cfg *models.Config
        -clients map[PlatformType]PlatformClient
        -stop chan struct{}
        +Scan()
        +detectSpam(prs) []*PRRecord
        +HandleSpamWithContext(ctx, pr, repoGroup)
        +Stop()
    }
    class Config {
        +Spam.Enabled bool
        +Spam.Threshold int
        +Spam.TimeWindow string
        +Spam.TriggerOnAuthor bool
        +Spam.TriggerOnTitleKw []string
        +Spam.AutoCleanInterval string
    }
    SpamDetector --> Config : reads
    SpamDetector --> PlatformClient : uses
```

## Detection Logic

Detection operates on PRs created within a configurable `TimeWindow` (default: 10 minutes). Two independent detection mechanisms can be enabled:

### Author Frequency Detection

When `TriggerOnAuthor` is enabled, the detector counts PRs per author within the time window. If an author exceeds the configured `Threshold`, **all** of their PRs in that window are flagged as spam:

```go
if d.cfg.Spam.TriggerOnAuthor {
    authorCount := make(map[string][]*models.PRRecord)
    for _, pr := range prs {
        authorCount[pr.Author] = append(authorCount[pr.Author], pr)
    }
    for _, prList := range authorCount {
        if len(prList) >= d.cfg.Spam.Threshold {
            for _, pr := range prList {
                spamMap[pr.ID] = pr
            }
        }
    }
}
```

This catches bots or users that open many PRs in rapid succession. A typical threshold might be 3-5 PRs within 10 minutes.

### Title Keyword Detection

When `TriggerOnTitleKw` contains keywords, each PR's title is checked (case-insensitive) for any of the configured keywords. A match flags the PR as spam:

```go
for _, pr := range prs {
    for _, keyword := range d.cfg.Spam.TriggerOnTitleKw {
        if strings.Contains(strings.ToLower(pr.Title), strings.ToLower(keyword)) {
            spamMap[pr.ID] = pr
            break
        }
    }
}
```

Common spam keywords might include "free", "click here", "urgent", "crypto", or domain names associated with spam campaigns.

### Independence of Rules

The two detection mechanisms are fully independent — either one can trigger a spam flag on its own. A PR can be flagged for author frequency, title keywords, or both. The `spamMap` accumulates flagged PRs from both passes, deduplicating by PR ID.

```mermaid
flowchart TD
    A[Scan starts] --> B[Compute cutoff: now - TimeWindow]
    B --> C[Query bbolt for PRs after cutoff]
    C --> D[Filter out already-flagged PRs]
    D --> E{TriggerOnAuthor?}
    E -->|Yes| F[Count PRs per author]
    F --> G[Flag authors >= Threshold]
    E -->|No| H{TriggerOnTitleKw?}
    G --> H
    H -->|Yes| I[Check each PR title for keywords]
    I --> J[Merge into spam map]
    H -->|No| J
    J --> K{Spam found?}
    K -->|Yes| L[Handle each spam PR]
    K -->|No| M[Done]
```

## 完整检测逻辑流程图

```mermaid
flowchart TD
    subgraph "前置过滤"
        A1[Scan() 被定时器触发] --> A2{Spam.Enabled?}
        A2 -->|否| A3[直接返回]
        A2 -->|是| A4[解析 TimeWindow 配置]
        A4 --> A5[计算截止时间: now - window]
        A5 --> A6[遍历 bbolt BucketPRs]
        A6 --> A7{CreatedAt > cutoff?}
        A7 -->|否| A8[跳过该 PR]
        A7 -->|是| A9{SpamFlag == true?}
        A9 -->|是| A8
        A9 -->|否| A10[加入候选列表]
        A8 --> A11[继续遍历下一个]
        A11 --> A6
        A10 --> A12[候选列表构建完成]
    end

    subgraph "双重检测"
        A12 --> B1{TriggerOnAuthor?}
        B1 -->|是| B2[按 Author 分组]
        B2 --> B3[统计每组 PR 数量]
        B3 --> B4{Count >= Threshold?}
        B4 -->|是| B5[将该作者所有 PR 标记入 spamMap]
        B4 -->|否| B6[跳过该组]
        B5 --> B7{TriggerOnTitleKw?}
        B6 --> B7
        B1 -->|否| B7
        B7 -->|是| B8[遍历每个候选 PR]
        B8 --> B9[遍历每个关键词]
        B9 --> B10[strings.Contains 大小写不敏感匹配]
        B10 -->|匹配| B11[标记入 spamMap, break]
        B10 -->|不匹配| B12[继续下一个关键词]
        B12 --> B9
        B11 --> B13[下一个 PR]
        B8 --> B14{所有 PR 处理完毕?}
        B14 -->|否| B8
        B14 -->|是| B15[spamMap 去重合并]
        B7 -->|否| B15
    end

    subgraph "后续处理"
        B15 --> C1{spamMap 为空?}
        C1 -->|是| C2[记录日志: 未发现 spam]
        C1 -->|否| C3[遍历 spamMap]
        C3 --> C4[创建 30s 超时 context]
        C4 --> C5[HandleSpamWithContext]
        C5 --> C6[Publish EventSpamDetected]
        C6 --> C7[取消 context]
        C7 --> C8[记录 warn 日志: 检测结果]
        C2 --> C9[本次扫描结束]
        C8 --> C9
    end
```

## 作者频率检测流程图

```mermaid
flowchart TD
    subgraph "输入: 候选 PR 列表"
        A[[]*PRRecord 候选列表] --> B[初始化 authorCount map]
    end

    subgraph "分组统计"
        B --> C[遍历每个候选 PR]
        C --> D[以 pr.Author 为 key]
        D --> E[将 PR 追加到对应的切片]
        E --> F{还有下一个 PR?}
        F -->|是| C
        F -->|否| G[authorCount 构建完成]
    end

    subgraph "阈值比较"
        G --> H[遍历 authorCount]
        H --> I[读取 author -> []*PRRecord]
        I --> J{len(prList) >= Threshold?}
        J -->|否| K[该作者正常, 跳过]
        J -->|是| L[遍历该作者所有 PR]
        L --> M[pr.ID -> spamMap 标记]
        M --> N{还有下一个 PR?}
        N -->|是| L
        N -->|否| O{还有下一个作者?}
        K --> O
        O -->|是| H
    end

    subgraph "输出"
        O -->|否| P[spamMap 包含所有作者超限 PR]
        P --> Q[返回 spamMap 给调用方]
    end

    style A fill:#e1f5fe
    style P fill:#e1f5fe
    style Q fill:#e1f5fe
```

设计原理说明：作者频率检测的核心假设是——在短时间内提交大量 PR 的行为与正常开发者的工作模式不符。正常开发者通常同时只处理少数几个特性分支，而 spam 机器人会批量创建 PR。分组统计 + 阈值比较的策略能有效区分两者。阈值设置需要根据团队实际 PR 流量调整：小型团队建议 3-5，大型公共仓库建议 5-10。

## 标题关键词检测流程图

```mermaid
flowchart TD
    subgraph "输入"
        A[候选 PR 列表 + TriggerOnTitleKw 关键词列表] --> B[外层循环: 遍历每个 PR]
    end

    subgraph "关键词匹配"
        B --> C[内层循环: 遍历每个关键词]
        C --> D[pr.Title 转小写]
        D --> E[keyword 转小写]
        E --> F[strings.Contains 检查]
        F -->|匹配| G[将 pr.ID 加入 spamMap]
        G --> H[break 跳出内层循环]
        F -->|不匹配| I{还有下一个关键词?}
        I -->|是| C
    end

    subgraph "循环控制"
        H --> J{还有下一个 PR?}
        I -->|否| J
        J -->|是| B
        J -->|否| K[spamMap 构建完成]
    end

    subgraph "输出"
        K --> L[转换 spamMap 为 []*PRRecord]
        L --> M[返回检测结果]
    end

    style A fill:#fff3e0
    style K fill:#fff3e0
    style M fill:#fff3e0
```

设计原理说明：标题关键词检测利用了 spam 内容在标题层面就暴露特征这一规律。真正的 spam 往往在标题中包含诱骗性词汇，而正常 PR 的标题通常是技术性的。使用 `strings.Contains` 而非精确匹配的目的是捕获变体写法（如 "Buy Now!!!" 仍能匹配 "buy now"）。大小写不敏感处理是为了绕过 spam 作者的大小写变换技巧。break 优化确保一旦匹配就停止后续关键词检查，提高扫描效率。

### 检测步骤设计原理

每条检测规则的设计都基于对 spam 行为模式的深入分析:

**作者频率检测的设计原理**:
- 基于行为模式: 正常贡献者在时间窗口内提交的 PR 数量服从自然分布，极端值往往是异常行为
- 全标记策略: 一旦作者超限，该作者在窗口内的所有 PR 都被标记。这防止了 spam 作者同时提交 1 个正常 PR 和 4 个 spam PR 来混淆检测
- 时间窗口滑动: 每次 Scan 重新计算窗口，保证检测始终基于最新数据

**标题关键词检测的设计原理**:
- 基于内容特征: 大多数 spam PR 在标题中就会暴露意图，因为标题是 PR 最引人注目的部分
- 关键词可配置: 不同社区面临的 spam 类型不同，开放配置让运维人员可以灵活应对
- 首个匹配即停止: 通过 break 减少关键词检查次数，当关键词列表较长时提升性能

**两种机制协同**:
- 独立激活: 两种检测可以独立启用/禁用，互不干扰
- 结果合并: 最终判定基于 spamMap 的并集，任何一种检测命中都会触发处理
- 冗余防护: 即使作者频率检测因阈值调整而关闭，关键词检测仍然能捕获基于内容的 spam

## Scan Cycle

The `Scan()` method is called periodically (typically by a ticker goroutine started in the syncer). Each cycle:

1. **Parse TimeWindow**: The duration string from config, falling back to 10 minutes
2. **Compute cutoff**: `time.Now().Add(-window)` — only PRs created after this point are candidates
3. **Query bbolt**: All PR records stored in the bbolt database are iterated via `ForEach(BucketPRs, ...)`. Only PRs with `CreatedAt.After(cutoff)` and `SpamFlag == false` are included
4. **Detect**: Run detection logic on the candidate list
5. **Handle**: For each detected spam PR, call `HandleSpamWithContext()` with a 30-second timeout
6. **Publish event**: Fire `EventSpamDetected` on the event bus

```go
func (d *SpamDetector) Scan() {
    if !d.cfg.Spam.Enabled {
        return
    }
    window := utils.ParseDuration(d.cfg.Spam.TimeWindow, 10*time.Minute)
    cutoff := time.Now().Add(-window)
    prs := d.getPRsAfter(cutoff)
    spamPRs := d.detectSpam(prs)
    for _, pr := range spamPRs {
        ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
        d.HandleSpamWithContext(ctx, pr, pr.RepoGroup)
        cancel()
        events.PublishPR(events.EventSpamDetected, pr.RepoGroup, pr.Platform, pr, nil)
    }
}
```

The `getPRsAfter()` function reads PRs from the bbolt `BucketPRs` bucket. It iterates all stored records and filters by creation time and spam flag:

```mermaid
sequenceDiagram
    participant T as Ticker
    participant S as SpamDetector
    participant DB as bbolt
    participant P as Platform API
    participant N as Notifier
    participant EB as Event Bus

    loop Every scan interval
        T->>S: Scan()
        S->>DB: getPRsAfter(cutoff)
        DB-->>S: []*PRRecord (non-spam, within window)
        S->>S: detectSpam(prs)
        alt Spam detected
            S->>S: HandleSpamWithContext(30s timeout)
            S->>DB: Mark SpamFlag=true, State=spam
            S->>P: ClosePR(owner, repo, prNumber)
            S->>P: CommentPR(spam explanation)
            S->>N: Send spam alert to all channels
            S->>EB: Publish EventSpamDetected
        end
    end
```

## Processing Pipeline

### HandleSpamWithContext

`HandleSpamWithContext()` is the core processing function, with a 30-second context timeout to prevent hanging on unresponsive platforms:

**Step 1 — Mark in database**: The PR's `SpamFlag` is set to `true` and `State` to `"spam"`. The record is serialized and stored back in bbolt with the composite key `repoGroup#platform#prNumber`:

```go
pr.SpamFlag = true
pr.State = "spam"
pr.UpdatedAt = time.Now()
key := fmt.Sprintf("%s#%s#%d", pr.RepoGroup, pr.Platform, pr.PRNumber)
data, _ := json.Marshal(pr)
db.PutPRWithIndex(key, data, pr.ID, pr.RepoGroup, pr.PRNumber)
```

**Step 2 — Close via platform API**: The PR is closed using the platform client's `ClosePR()` method. If the close fails (e.g., network error), the function logs the error but continues — the database marker remains, preventing re-processing.

**Step 3 — Comment on PR**: A standard spam explanation comment is posted:

```go
body := fmt.Sprintf(
    "This PR has been marked as **spam** by Asika. Author: %s. "+
    "If this is a mistake, contact an admin.", pr.Author)
client.CommentPR(ctx, owner, repo, pr.PRNumber, body)
```

**Step 4 — Send notifications**: A new context with a 15-second timeout is derived for notification delivery. The `sendSpamNotificationWithContext()` function iterates all configured `Notify` channels:

| Channel Type | Notifier |
|-------------|----------|
| `smtp` | `SMTPNotifier` |
| `wecom` | `WeComNotifier` |
| `github_at` | `GitHubAtNotifier` |
| `gitlab_at` | `GitLabAtNotifier` |
| `gitea_at` | `GiteaAtNotifier` |
| `dingtalk` | `DingTalkNotifier` |

Each notification includes the PR number, author, title, repo group, and platform — giving operators enough context to act.

### HandleSpamWithContext 处理时序图

```mermaid
sequenceDiagram
    participant SD as SpamDetector
    participant DB as bbolt
    participant Config as Config
    participant API as Platform API
    participant Notifier as Notifier
    participant EB as Event Bus

    Note over SD: HandleSpamWithContext(ctx, pr, repoGroup)

    SD->>SD: pr.SpamFlag = true
    SD->>SD: pr.State = "spam"
    SD->>SD: pr.UpdatedAt = time.Now()
    SD->>SD: 构建 composite key: repoGroup#platform#prNumber
    SD->>DB: json.Marshal(pr)
    SD->>DB: PutPRWithIndex(key, data)
    Note over DB: 持久化存储标记

    SD->>Config: GetRepoGroupByName(repoGroup)
    Config-->>SD: group config
    SD->>Config: GetOwnerRepoFromGroup(group, platform)
    Config-->>SD: owner, repo

    alt clients 不为 nil
        SD->>API: ClosePR(ctx, owner, repo, prNumber)
        API-->>SD: success/error
        Note over API: 关闭 PR 防止进一步交互
        SD->>API: CommentPR(ctx, owner, repo, prNumber, body)
        API-->>SD: success/error
        Note over API: 留下审核解释
    end

    Note over SD: 创建 15s 超时的 notification context
    SD->>Notifier: sendSpamNotificationWithContext(ctx, pr)
    loop 每个配置的通知渠道
        Notifier->>Notifier: 根据 type 创建 Notifier 实例
        Notifier->>Notifier: Send(title, body)
    end
    Notifier-->>SD: 通知发送完成

    SD->>EB: Publish EventSpamDetected
    EB-->>SD: event published

    Note over SD: 流程结束, 日志记录
```

### Complete Flow

```mermaid
flowchart TD
    subgraph "Scan"
        A[Scan triggered] --> B[Parse TimeWindow]
        B --> C[Get PRs after cutoff]
        C --> D[detectSpam]
    end

    subgraph "Detection"
        D --> E{Author freq ≥ Threshold?}
        D --> F{Title matches keyword?}
        E -->|Yes| G[Flag all author's PRs]
        F -->|Yes| H[Flag individual PR]
        G --> I[Merge into spam set]
        H --> I
    end

    subgraph "Handling"
        I --> J[For each spam PR]
        J --> K[Mark SpamFlag=true in DB]
        K --> L[ClosePR via platform API]
        L --> M[CommentPR: spam explanation]
        M --> N[Send notifications to all channels]
        N --> O[Publish EventSpamDetected]
    end

    subgraph "Cleanup"
        P[AutoCleanInterval tick]
        P --> Q[Reset spam counters]
        Q --> R[Ready for next window]
    end
```

## Automatic Cleanup

The spam detector includes an automatic cleanup mechanism governed by `AutoCleanInterval`. This periodically resets internal counters, preventing the spam detection state from accumulating indefinitely.

The interval is configured in the TOML config:

```toml
[spam]
enabled = true
threshold = 3
time_window = "10m"
trigger_on_author = true
trigger_on_title_kw = ["free", "crypto", "click here"]
auto_clean_interval = "30m"
```

When `AutoCleanInterval` elapses, the system resets the PR query window, effectively starting fresh. This prevents edge cases where a legitimate contributor who submitted multiple PRs over a long period might trigger false positives due to stale counts.

### 自动清理定时调度周期图

```mermaid
flowchart TD
    subgraph "调度初始化"
        A1[应用启动] --> A2[加载 SpamConfig]
        A2 --> A3{AutoCleanEnabled?}
        A3 -->|否| A4[不启动自动清理]
        A3 -->|是| A5[解析 AutoCleanInterval]
        A5 --> A6[创建 time.Ticker]
    end

    subgraph "定时触发"
        A6 --> B1[Ticker 等待间隔]
        B1 --> B2{收到 tick?}
        B2 -->|否| B1
        B2 -->|是| B3[触发清理流程]
    end

    subgraph "清理流程"
        B3 --> C1[重置作者计数缓存]
        C1 --> C2[清除关键词匹配缓存]
        C2 --> C3[重置时间窗口基准]
        C3 --> C4[日志记录清理事件]
    end

    subgraph "恢复"
        C4 --> D1[等待下一个 tick]
        D1 --> B1
    end

    subgraph "停止"
        E1[收到 Stop 信号]
        E1 --> E2[关闭 Ticker]
        E2 --> E3[Ticker.Stop 释放资源]
    end

    style A1 fill:#e8f5e9
    style C4 fill:#e8f5e9
    style E3 fill:#ffcdd2
```

## 自动清理的定时调度周期说明

自动清理机制被设计为"软重置"——它不会删除 bbolt 中已标记的 spam 记录（这些记录需要保留用于审计），而是重置检测过程中使用的易失性状态。清理周期图展示了从调度初始化到定时触发的完整生命周期:

| 阶段 | 行为 | 设计意图 |
|------|------|----------|
| 初始化 | 解析 `AutoCleanInterval`，创建 Ticker | 将清理周期与检测逻辑解耦 |
| 触发 | Ticker 到期，执行清理回调 | 避免使用无限增长的内部状态 |
| 清理 | 重置时间窗口，清空统计计数 | 防止老数据污染新窗口的检测结果 |
| 恢复 | 回归等待状态，Ticker 继续倒计时 | 保证周期性清理不间断 |

清理不会覆盖 bbolt 中已持久化的 `SpamFlag` 标记，确保已处理的 spam PR 不会被重复处理。

## Configuration Reference

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | bool | `false` | Enable spam detection |
| `threshold` | int | `3` | Max PRs per author in time window |
| `time_window` | string | `"10m"` | Look-back window for PR counting |
| `trigger_on_author` | bool | `false` | Enable author frequency detection |
| `trigger_on_title_kw` | []string | `[]` | Keywords that trigger spam flag |
| `auto_clean_interval` | string | `"30m"` | Interval for resetting state |
| `auto_clean_enabled` | bool | `false` | Enable automatic cleanup cycle |

### 各配置项效果说明

**enabled**（启用/禁用开关）:
当设置为 `false` 时，`Scan()` 方法在入口处直接返回，不会执行任何数据库查询或检测逻辑。此开关用于在发现误报率过高时快速关闭整个检测系统，而不需要重启进程。

**threshold**（作者频率阈值）:
控制作者检测的灵敏度。值越小越敏感，但误报率越高。建议值: 内部仓库 3-5，公开仓库 5-10。该值需要与 `time_window` 配合使用——较大的时间窗口配合较高的阈值可以捕获慢速 spam。

**time_window**（时间窗口）:
定义系统回顾 PR 的时间范围。只有在这个窗口内创建的 PR 才会参与检测。滑动窗口的设计保证了检测始终基于最近的 PR 活动，避免历史 PR 影响当前判断。

**trigger_on_author** / **trigger_on_title_kw**（检测开关）:
两个检测维度彼此独立。可以同时启用形成双重防护，也可以只启用一种来减少误报。比如只启用关键词检测来捕获明显的内容 spam。

**auto_clean_interval** / **auto_clean_enabled**（自动清理）:
定期重置检测状态，防止长时间运行后内存中的统计信息失去时效性。建议设置为 time_window 的 2-3 倍，避免清理过于频繁导致检测失效。

### Database Interaction Details

The `getPRsAfter()` function performs a full scan of the `BucketPRs` bucket using bbolt's `ForEach`:

```go
func (d *SpamDetector) getPRsAfter(after time.Time) []*models.PRRecord {
    prs := make([]*models.PRRecord, 0)
    db.ForEach(db.BucketPRs, func(key, value []byte) error {
        var pr models.PRRecord
        if err := json.Unmarshal(value, &pr); err != nil {
            return err
        }
        if pr.CreatedAt.After(after) && !pr.SpamFlag {
            prs = append(prs, &pr)
        }
        return nil
    })
    return prs
}
```

Key design decisions:

- **Full scan**: Since bbolt is an embedded key-value store with no query engine, filtering happens in Go code after deserialization. For typical deployments with hundreds or low thousands of PRs, this is fast enough
- **SpamFlag filtering**: Already-flagged PRs are excluded at the query level, not just at detection time. This ensures that once a PR is handled, it will never be re-processed even if the scan interval fires again before cleanup
- **CreatedAt comparison**: The `after` parameter is computed on each scan call, so it always represents a sliding window relative to "now"

### Performance Considerations

| Factor | Impact |
|--------|--------|
| **PR volume** | Full bbolt scan — OK for <10K records, consider indexing or a real DB (MongoDB) beyond that |
| **Window size** | Shorter windows = fewer PRs to test = faster scans. Default 10 minutes is usually fine |
| **Keyword count** | Each keyword is checked via `strings.Contains`. With many keywords (~100+), scan time grows linearly |
| **Timeouts** | 30s per spam PR prevents one stuck platform from blocking the entire scan cycle |

### Error Handling in the Pipeline

| Failure Point | Behavior | Recovery |
|---------------|----------|----------|
| bbolt read error during scan | PRs from that batch skipped, error logged | Next scan cycle retries |
| Platform API close fails | PR remains flagged in DB but open on platform | Admin can close manually |
| Comment post fails | PR is closed but comment not posted | No recovery — consistency is maintained (PR is closed) |
| Notification send fails | Individual channel error logged | Other channels still receive the alert |
| Context timeout (30s) | Partial handling may occur (some steps skipped) | On next scan, `SpamFlag` is already true, so PR is skipped |

The system prioritizes **marking the PR as spam in the database** above all else. Even if platform API calls fail, the database marker prevents the PR from being re-processed on the next scan. This is a "mark first, act later" strategy — the flag is the source of truth.

## Security Considerations

- **False positives**: Author-frequency detection can flag legitimate rapid submissions (e.g., during a workshop or hackathon). Consider setting higher thresholds for such events, or temporarily disabling the detector.
- **Notification flooding**: If a spam wave hits, each PR generates notifications. The 15-second notification timeout prevents cascading delays.
- **Database markers**: Once flagged, a PR will never be re-processed even if the detector restarts, because `SpamFlag` is persisted in bbolt.

## 边缘情况说明

### 已标记 PR 跳过机制

```mermaid
flowchart TD
    A[Scan() 开始] --> B[遍历 bbolt 全部 PR]
    B --> C{pr.SpamFlag == true?}
    C -->|是| D[跳过该 PR]
    C -->|否| E{pr.CreatedAt > cutoff?}
    E -->|是| F[加入候选列表]
    E -->|否| D
    D --> G[继续遍历]
    G --> B
    F --> H[候选列表完成]
    H --> I[开始检测...]
```

设计理由: 双重过滤机制（`SpamFlag` 检查 + 时间窗口检查）确保了已处理的 PR 不会被重复检测。即使系统在短时间内被多次调用 `Scan()`，已标记的 PR 也不会再次进入处理流程。这种防御性编程避免了在极端情况下（如 Ticker 抖动导致 Scan 被快速连续触发）出现重复关闭通知。

### 时间窗口过滤

时间窗口是一个滑动窗口，其效果如下:

| 场景 | 行为 | 说明 |
|------|------|------|
| 正常 | `CreatedAt` 在窗口内 | 加入候选列表 |
| PR 创建时间过久 | `CreatedAt` 在窗口外 | 跳过，不影响检测 |
| 时间窗口为 0 | `window = 0` | 只检测此刻创建的 PR（很少使用） |
| 时间窗口超大 | `window = 24h` | 检测过去 24 小时所有 PR，适合低频检查 |
| 无效时间窗口字符串 | `ParseDuration` 返回默认值 | 默认 10 分钟，防止配置错误导致系统异常 |

### 并发安全

`SpamDetector` 本身不包含可变的共享状态（检测期间创建的 `spamMap` 和 `authorCount` 是局部变量），因此多个 goroutine 同时调用 `Scan()` 是安全的。但是，由于 `HandleSpamWithContext` 会修改 bbolt 中的数据，实际使用中应确保同一时间只有一个 `Scan()` 在运行。

### 空列表和边界条件

| 场景 | 行为 | 测试覆盖 |
|------|------|----------|
| 候选列表为空 | `detectSpam` 返回空切片，Scan 静默完成 | `TestDetectSpamEmptyList` |
| 阈值为 0 | 所有作者的所有 PR 都会被标记（只要 `TriggerOnAuthor` 启用） | 极端用例，需谨慎配置 |
| 关键词列表为空 | `TriggerOnTitleKw` 检测跳过 | `TestDetectSpamAuthorDisabled` |
| 时间窗口内只有一个 PR | 不会触发作者检测（除非阈值为 1） | 正常的低流量场景 |
| PR 标题为空字符串 | `strings.Contains("", keyword)` 永为 false | 安全，不会误报 |
| 平台客户端为 nil | `HandleSpamWithContext` 跳过 API 调用，仅打标记 | `TestHandleSpam_NilClients` |
| RepoGroup 不存在 | `GetRepoGroupByName` 返回 nil，跳过 API 操作 | `TestHandleSpam_GroupNotFound` |
| Spam 检测被禁用 | `Scan()` 在入口处立即返回 | `TestScanDisabled` |

### bbolt 遍历性能边界

当 bbolt 中的 PR 记录超过 10,000 条时，全表遍历可能成为性能瓶颈。优化策略:

1. **缩短时间窗口**: 通过 `time_window` 配置控制每次扫描的数据量
2. **分层存储**: 将已标记的 spam PR 迁移到单独的 bucket，减少主 bucket 大小
3. **使用外部数据库**: 配置 MongoDB 替代 bbolt，利用其查询引擎进行时间范围过滤
4. **预索引**: 在 `CreatedAt` 字段上建立索引（仅限 MongoDB 模式）

### 误报处理

误报是所有自动检测系统的固有问题。本系统的处理策略:

1. **标记优先**: 即使操作失败也保留标记，管理员可以手动恢复
2. **审计日志**: 所有 spam 检测和操作都被记录，便于回溯
3. **降级路径**: 管理员可以通过 API 手动清除 `SpamFlag` 恢复 PR
4. **通知链**: 误报发生时，审核通知会自动触达到所有配置的管理员渠道

### 多平台协调

当同一 RepoGroup 配置了多个平台时，spam 检测在每个平台上独立进行。因为每个平台上的 PR 编号不同，检测结果不会跨平台混淆。这意味着:

- 一个作者在 GitHub 上提交了大量 PR 不会影响他在 GitLab 上的状态
- 每个平台的 `ClosePR` 和 `CommentPR` 调用独立进行
- 通知会汇总所有平台的检测结果，避免管理员收到重复告警

## 测试策略

spam 检测系统的测试覆盖在 `daemon/syncer/spam_detector_test.go` 中，包含以下测试类别:

### 单元测试

| 测试函数 | 测试内容 | 关键验证点 |
|----------|----------|------------|
| `TestDetectSpamByAuthor` | 作者频率检测的准确率 | 正常用户不被标记，超限用户全部标记 |
| `TestDetectSpamByKeyword` | 关键词检测的准确率 | 匹配关键词的 PR 被标记，不匹配的跳过 |
| `TestDetectSpamCombinedRules` | 两种检测规则同时生效 | spam 结果为两者并集 |
| `TestDetectSpamBelowThreshold` | 低于阈值的作者不被标记 | 边界条件精确 |
| `TestDetectSpamEmptyList` | 空 PR 列表不崩溃 | 空切片安全处理 |
| `TestDetectSpamCaseInsensitiveKeyword` | 大小写不敏感匹配 | "BUY NOW" 匹配 "buy now" |
| `TestDetectSpamAuthorDisabled` | 仅启用关键词检测 | 作者检测关闭不影响关键词 |
| `TestHandleSpam` | 完整的处理流程 | SpamFlag, State, DB 持久化 |
| `TestHandleSpam_NilClients` | nil clients 不 panic | 防御性编程验证 |
| `TestHandleSpam_GroupNotFound` | 不存在的 RepoGroup 不 panic | 防御性编程验证 |
| `TestScanWithSpamPRs` | Scan 集成测试 | 从 DB 读取 → 检测 → 标记 → 持久化 |
| `TestGetPRsAfter` | 时间窗口过滤正确性 | 只返回窗口内的非 spam PR |
| `TestGetPRsAfter_ExcludesSpam` | 已标记 PR 排除 | SpamFlag=true 的 PR 不返回 |
| `TestNewSpamDetector` | 构造函数正确性 | 初始状态验证 |
| `TestSetClients` | clients 设置器 | 从 nil 到 map 的转换 |
| `TestStop` / `TestStopChan` | 生命周期管理 | stop channel 正确关闭 |

### 集成测试注意事项

- 测试使用 `testutil.NewTestDB()` 创建临时 bbolt 数据库，测试结束后通过 `db.Close()` 清理
- `MockPlatformClient` 模拟平台 API 调用，不会真正关闭或评论 PR
- 测试配置使用硬编码的 test-group 和 mock clients，不与真实平台交互
- 测试覆盖了正常路径、边界条件、错误路径和极端输入

## 通知系统集成

Spam 检测的通知通过 `sendSpamNotificationWithContext` 实现，与系统的通知框架深度集成：

### 通知创建流程

```mermaid
flowchart TD
    A[触发通知] --> B[遍历 cfg.Notify 列表]
    B --> C[根据 nc.Type 创建 Notifier]
    C --> D{Notifier 类型}
    D -->|smtp| E[SMTPNotifier]
    D -->|wecom| F[WeComNotifier]
    D -->|github_at| G[GitHubAtNotifier]
    D -->|gitlab_at| H[GitLabAtNotifier]
    D -->|gitea_at| I[GiteaAtNotifier]
    D -->|dingtalk| J[DingTalkNotifier]
    D -->|其他| K[continue 跳过]
    E --> L[组装通知内容]
    F --> L
    G --> L
    H --> L
    I --> L
    J --> L
    L --> M[调用 n.Send(ctx, title, body)]
    M --> N{发送成功?}
    N -->|否| O[记录 error 日志]
    N -->|是| P[记录 info 日志]
    O --> Q{还有下一个通知渠道?}
    P --> Q
    Q -->|是| B
    Q -->|否| R[通知流程结束]
```

### 通知内容格式

```
Title:  [Spam Alert] PR #<number> by <author>
Body:   PR #<number> "<title>" by <author> marked as spam.
        Repo: <repoGroup> | Platform: <platform>
```

该格式包含了管理员判断和处理所需的所有关键信息。每条通知独立发送，某个渠道的失败不会影响其他渠道。

## 与 Webhook 的交互

Spam 检测器与 webhook 处理系统协同工作：

- **Webhook 实时性**: 当 webhook 正常工作时，PR 创建事件会被实时处理并存储到 bbolt
- **Spam 检测互补**: 即使 webhook 短暂丢失消息，定时扫描也能捕获漏掉的 PR
- **双重检查**: webhook 处理的事件不会自动标记 spam，spam 检测始终保持独立的定时扫描

这种设计确保了即使 webhook 链路出现问题，spam 防护也不会失效。

## 代码逐行解析

### Scan() 方法逐行分析

```go
func (d *SpamDetector) Scan() {
    // 第 1 行: 入口守卫检查
    // 当 Spam.Enabled = false 时快速返回，避免不必要的数据库查询
    // 这是配置开关的第一道防线
    if !d.cfg.Spam.Enabled {
        return
    }

    // 第 2 行: 解析时间窗口
    // ParseDuration 处理无效字符串时的优雅降级:
    //   - 空字符串 → 默认值 (10m)
    //   - 格式错误 → 默认值 (10m) 
    //   - 有效字符串 → 正确解析
    window := utils.ParseDuration(d.cfg.Spam.TimeWindow, 10*time.Minute)

    // 第 3 行: 计算时间截止点
    // 使用 time.Now() 确保窗口始终是"当前时间往前推"
    // 每次 Scan 调用都是独立的，窗口不跨调用累积
    cutoff := time.Now().Add(-window)

    // 第 4 行: 获取候选 PR 列表
    // getPRsAfter 内部已经过滤了已标记的 PR (SpamFlag == false)
    // 双重保证: 此处不再需要额外过滤
    prs := d.getPRsAfter(cutoff)

    // 第 5 行: 执行检测
    // detectSpam 是纯函数: 输入 []*PRRecord → 输出 []*PRRecord
    // 不修改输入参数，不产生副作用
    spamPRs := d.detectSpam(prs)

    // 第 6-8 行: 处理每个检测到的 spam PR
    // 每个 PR 使用独立的 context (30s 超时)
    // 一个 PR 的处理失败不会影响其他 PR
    for _, pr := range spamPRs {
        ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
        d.HandleSpamWithContext(ctx, pr, pr.RepoGroup)
        cancel()
        // 发布事件到事件总线，供其他消费者处理
        events.PublishPR(events.EventSpamDetected, pr.RepoGroup, pr.Platform, pr, nil)
    }

    // 第 9 行: 结果汇总日志
    // 使用 WARN 级别而非 INFO，确保在默认日志配置下也能被看到
    if len(spamPRs) > 0 {
        slog.Warn("spam scan results", "total_prs", len(prs), "spam_detected", len(spamPRs))
    }
}
```

### detectSpam() 逐行分析

```go
func (d *SpamDetector) detectSpam(prs []*models.PRRecord) []*models.PRRecord {
    // spamMap 使用 map[string]*PRRecord 保证按 PR ID 去重
    // 同一个 PR 可能被两种检测规则同时命中，但只处理一次
    spamMap := make(map[string]*models.PRRecord)

    // === 检测规则 1: 作者频率检测 ===
    // 设计动机: 短时间内大量提交 PR 是自动化 spam 的典型特征
    // 正常开发者不会在 10 分钟内提交 5 个不同的 PR
    if d.cfg.Spam.TriggerOnAuthor {
        // 使用 map 进行分组，key = 作者名
        // 空间复杂度: O(N)，N = 候选 PR 总数
        authorCount := make(map[string][]*models.PRRecord)
        for _, pr := range prs {
            authorCount[pr.Author] = append(authorCount[pr.Author], pr)
        }
        // 阈值比较: 只有当前作者 PR 数量 >= 阈值才标记
        for _, prList := range authorCount {
            if len(prList) >= d.cfg.Spam.Threshold {
                // "连带处罚": 该作者在窗口内的所有 PR 都被标记
                // 防止 spam 作者混入正常 PR 来掩盖行为
                for _, pr := range prList {
                    spamMap[pr.ID] = pr
                }
            }
        }
    }

    // === 检测规则 2: 标题关键词检测 ===
    // 独立于作者检测运行，结果通过 spamMap 合并
    for _, pr := range prs {
        for _, keyword := range d.cfg.Spam.TriggerOnTitleKw {
            // 大小写不敏感的 contains 检查
            // 可捕获: "BUY NOW", "Buy Now", "buy now" 等变体
            if strings.Contains(strings.ToLower(pr.Title), strings.ToLower(keyword)) {
                spamMap[pr.ID] = pr
                // break: 一旦匹配就停止检查更多关键词
                // 性能优化: 避免无谓的额外检查
                break
            }
        }
    }

    // 将 map 转换为 slice 返回
    // 使用 make 预分配容量避免多次扩容
    result := make([]*models.PRRecord, 0, len(spamMap))
    for _, pr := range spamMap {
        result = append(result, pr)
    }
    return result
}
```

### HandleSpamWithContext() 逐行分析

```go
func (d *SpamDetector) HandleSpamWithContext(ctx context.Context, pr *models.PRRecord, repoGroup string) {
    // === 第一步: 数据库标记 (最高优先级) ===
    // 即使后续所有 API 调用都失败，数据库中的标记也能防止重复处理
    pr.SpamFlag = true
    pr.State = "spam"
    pr.UpdatedAt = time.Now()

    // 构建复合主键: repoGroup#platform#prNumber
    // 这种 key 格式可以按 repoGroup 或 platform 前缀扫描
    key := fmt.Sprintf("%s#%s#%d", pr.RepoGroup, pr.Platform, pr.PRNumber)
    data, marshalErr := json.Marshal(pr)
    if marshalErr != nil {
        // 序列化失败是严重错误，记录但不中断流程
        slog.Error("failed to marshal spam PR", "error", marshalErr, "pr_id", pr.ID)
    } else {
        db.PutPRWithIndex(key, data, pr.ID, pr.RepoGroup, pr.PRNumber)
    }

    // === 第二步: 平台 API 操作 ===
    // nil clients 检测: 当 SpamDetector 用于测试或客户端尚未就绪时跳过
    if d.clients != nil {
        client := d.clients[platforms.PlatformType(pr.Platform)]
        if client != nil {
            group := config.GetRepoGroupByName(d.cfg, repoGroup)
            if group != nil {
                owner, repo := config.GetOwnerRepoFromGroup(group, pr.Platform)
                if owner != "" && repo != "" {
                    // 关闭 PR: 即使失败也不回滚数据库标记
                    if err := client.ClosePR(ctx, owner, repo, pr.PRNumber); err != nil {
                        slog.Error("failed to close spam PR", "error", err)
                    } else {
                        slog.Info("spam PR closed", "platform", pr.Platform, "pr_number", pr.PRNumber)
                    }
                    // 评论 PR: 留下审核线索
                    body := fmt.Sprintf("This PR has been marked as **spam** by Asika. Author: %s. If this is a mistake, contact an admin.", pr.Author)
                    if err := client.CommentPR(ctx, owner, repo, pr.PRNumber, body); err != nil {
                        slog.Warn("failed to comment on spam PR", "error", err)
                    }
                }
            }
        }
    }

    // === 第三步: 发送通知 ===
    // 使用独立的超时 context (15s)，与平台 API 的 30s 超时分离
    // 这样平台 API 的延迟不会影响通知发送
    notifCtx, notifCancel := context.WithTimeout(ctx, 15*time.Second)
    defer notifCancel()
    d.sendSpamNotificationWithContext(notifCtx, pr)
    slog.Warn("spam handled", "pr_id", pr.ID, "author", pr.Author)
}
```

### sendSpamNotificationWithContext() 逐行分析

```go
func (d *SpamDetector) sendSpamNotificationWithContext(ctx context.Context, pr *models.PRRecord) {
    // 遍历所有配置的通知渠道
    // 每个渠道独立初始化、独立发送、独立处理错误
    for _, nc := range d.cfg.Notify {
        var n notifier.Notifier
        // 工厂模式: 根据类型创建对应的 Notifier 实例
        switch nc.Type {
        case "smtp":
            n = notifier.NewSMTPNotifier(nc.Config)
        case "wecom":
            n = notifier.NewWeComNotifier(nc.Config)
        case "github_at":
            n = notifier.NewGitHubAtNotifier(nc.Config)
        case "gitlab_at":
            n = notifier.NewGitLabAtNotifier(nc.Config)
        case "gitea_at":
            n = notifier.NewGiteaAtNotifier(nc.Config)
        case "dingtalk":
            n = notifier.NewDingTalkNotifier(nc.Config)
        default:
            // 未知渠道类型: 跳过而非报错
            // 允许向后兼容: 旧配置中的已删除渠道不会阻塞新渠道
            continue
        }
        if n == nil {
            // Notifier 创建失败: 继续下一个
            continue
        }

        // 组装通知内容
        title := fmt.Sprintf("[Spam Alert] PR #%d by %s", pr.PRNumber, pr.Author)
        body := fmt.Sprintf("PR #%d \"%s\" by %s marked as spam.\nRepo: %s | Platform: %s",
            pr.PRNumber, pr.Title, pr.Author, pr.RepoGroup, pr.Platform)

        // 发送通知 (使用传入的 context，已设置为 15s 超时)
        if err := n.Send(ctx, title, body); err != nil {
            slog.Error("notification failed", "type", nc.Type, "error", err)
        }
    }
}
```

## 配置示例与场景分析

### 场景 1: 内部团队仓库（低风险）

```toml
[spam]
enabled = true
threshold = 8
time_window = "30m"
trigger_on_author = true
trigger_on_title_kw = []
auto_clean_enabled = true
auto_clean_interval = "2h"
```

适用场景: 只有受信任的内部团队成员可以提交 PR。阈值较高以避免误报。不启用关键词检测因为不需要。

### 场景 2: 公开社区仓库（高风险）

```toml
[spam]
enabled = true
threshold = 3
time_window = "10m"
trigger_on_author = true
trigger_on_title_kw = ["buy now", "click here", "free", "crypto", "urgent", "win", "prize"]
auto_clean_enabled = true
auto_clean_interval = "30m"
```

适用场景: 任何人都可以 fork 并提交 PR。阈值较低以快速捕获批量 spam。关键词列表覆盖常见的 spam 词汇。

### 场景 3: 仅关键词检测（低频 spam）

```toml
[spam]
enabled = true
threshold = 10
time_window = "5m"
trigger_on_author = false
trigger_on_title_kw = ["crypto", "investment", "click here"]
auto_clean_enabled = true
auto_clean_interval = "1h"
```

适用场景: PR 流量很低，作者频率检测不适用。重点是捕获偶尔出现的明显内容 spam。

### 场景 4: 严格模式（高安全需求）

```toml
[spam]
enabled = true
threshold = 2
time_window = "5m"
trigger_on_author = true
trigger_on_title_kw = ["buy", "free", "click", "crypto", "urgent", "win", "prize", "limited", "act now"]
auto_clean_enabled = true
auto_clean_interval = "15m"
```

适用场景: 高安全需求的关键项目。阈值为 2 表示同一作者在 5 分钟内提交 2 个 PR 就触发标记。此配置可能产生较多误报，适合审核机制完善的项目。

## 性能优化建议

### 大数据量场景下的优化策略

当管理的仓库包含大量 PR 记录时，以下优化策略可以有效提升性能：

1. **分区扫描**: 按 repoGroup 分批次调用 scan，避免单次扫描锁定 bbolt 过久
2. **缓存热点**: 对频繁访问的配置项（如关键词列表）使用原子变量缓存，减少配置读取开销
3. **批量处理**: 使用批量写入 API 合并多个 PR 的数据库更新操作
4. **读写分离**: 对 bbolt 的读操作（getPRsAfter）和写操作（HandleSpamWithContext）分时执行

### 关键词匹配性能

关键词检测使用线性搜索，时间复杂度为 O(N * M)，其中 N = PR 数量，M = 关键词数量。当 M 超过 50 时，建议:

- 使用 Trie 树或 Aho-Corasick 算法替换线性搜索
- 按关键词长度倒序排列，优先匹配更具体的关键词
- 在关键词前添加 `^` 语义（匹配标题开头）来减少误报

### 内存使用评估

| 组件 | 内存开销 | 说明 |
|------|----------|------|
| 候选 PR 列表 | O(N) × PR 大小 | N = 窗口内 PR 数量 |
| authorCount map | O(U) | U = 不重复作者数 |
| spamMap | O(S) | S = 检测到的 spam 数 (通常很小) |
| JSON 序列化缓冲区 | 临时分配 | 每次 HandleSpamWithContext 分配和释放 |

总内存开销与窗口内的 PR 数量线性相关，典型场景下 < 10MB。

## 与现有系统集成

### 与 Event Bus 的集成

`EventSpamDetected` 事件发布后，可以被以下消费者订阅:

- **日志审计**: 记录所有 spam 检测事件以便事后审计
- **统计报表**: 计算 spam 检测率和误报率
- **Webhook 转发**: 将 spam 事件转发到外部监控系统
- **抑制机制**: 短时间内大量 spam 事件触发速率限制，防止通知轰炸

### 与通知系统的集成

Spam 检测复用系统的统一通知框架，支持所有已实现的通知渠道。通知的传播路径:

```mermaid
flowchart LR
    SD[SpamDetector] -->|sendSpamNotificationWithContext| NOTIFY[通知框架]
    NOTIFY --> SMTP[SMTP 邮件]
    NOTIFY --> WECOM[企业微信]
    NOTIFY --> DING[DingTalk]
    NOTIFY --> GH[GitHub @mentions]
    NOTIFY --> GL[GitLab @mentions]
    NOTIFY --> GA[Gitea @mentions]
    SMTP & WECOM & DING & GH & GL & GA --> ADMIN[管理员]
```

### 与 Platform Clients 的集成

Spam 检测依赖于 Platform Client 接口的以下方法:

```go
type PlatformClient interface {
    ClosePR(ctx context.Context, owner, repo string, number int) error
    CommentPR(ctx context.Context, owner, repo string, number int, body string) error
    // ... 其他方法
}
```

所有平台（GitHub、GitLab、Gitea）都必须实现 `ClosePR` 和 `CommentPR`。如果某个平台的实现有特殊限制（如 Gitea 需要额外权限），spam 检测的日志会记录失败原因。

## 测试与质量保证

### 测试金字塔

```mermaid
flowchart TD
    subgraph "E2E Tests"
        T1[集成测试: Scan 完整流程]
    end
    subgraph "Integration Tests"
        T2[HandleSpam: DB + API + 通知]
        T3[Scan: DB 读取 → 检测 → 持久化]
    end
    subgraph "Unit Tests"
        T4[detectSpam 各种规则组合]
        T5[getPRsAfter 时间窗口过滤]
        T6[边界条件: nil, 空, 禁用]
    end
    T4 & T5 & T6 --> T2 & T3
    T2 & T3 --> T1
```

### 测试覆盖的关键路径

| 代码路径 | 测试覆盖 | 重要性 |
|----------|----------|--------|
| Scan → 禁用 → 返回 | `TestScanDisabled` | 高 |
| Scan → 检测 → 处理 → 持久化 | `TestScanWithSpamPRs` | 高 |
| detectSpam → 作者超限 → 标记 | `TestDetectSpamByAuthor` | 高 |
| detectSpam → 关键词匹配 → 标记 | `TestDetectSpamByKeyword` | 高 |
| detectSpam → 两种规则同时命中 | `TestDetectSpamCombinedRules` | 中 |
| detectSpam → 低于阈值 → 不标记 | `TestDetectSpamBelowThreshold` | 高 |
| detectSpam → 空列表 → 空结果 | `TestDetectSpamEmptyList` | 中 |
| detectSpam → 大小写不敏感 | `TestDetectSpamCaseInsensitiveKeyword` | 高 |
| detectSpam → 作者检测禁用 | `TestDetectSpamAuthorDisabled` | 中 |
| HandleSpam → 全部步骤 | `TestHandleSpam` | 高 |
| HandleSpam → nil clients | `TestHandleSpam_NilClients` | 高 |
| HandleSpam → 不存在的 group | `TestHandleSpam_GroupNotFound` | 高 |
| getPRsAfter → 时间过滤 | `TestGetPRsAfter` | 高 |
| getPRsAfter → 排除已标记 | `TestGetPRsAfter_ExcludesSpam` | 高 |

### Mock 平台客户端

测试中使用的 `MockPlatformClient` 提供了以下能力:

```go
// MockPlatformClient 实现了 PlatformClient 接口但不与真实 API 交互
type MockPlatformClient struct {
    // 可以设置预期行为和验证调用参数
}
```

这使得测试可以在不依赖网络和外部服务的情况下验证 SpamDetector 的完整行为。

## 运维指南

### 监控指标

建议监控以下指标来评估 spam 检测系统的健康状况:

| 指标 | 告警阈值 | 说明 |
|------|----------|------|
| 每次 Scan 耗时 | > 5 秒 | 检查 PR 数量或 bbolt 性能 |
| 每次 HandleSpam 耗时 | > 30 秒 | 检查平台 API 响应时间 |
| 通知发送失败率 | > 10% | 检查通知渠道配置 |
| 误报率 | > 5% | 调整阈值或关键词 |
| 漏报率 | > 20% | 增加关键词或降低阈值 |

### 日志解读

```
WARN spam scan results total_prs=120 spam_detected=5
```

解读: 本次扫描检查了 120 个窗口内 PR，其中 5 个被标记为 spam。如果 `spam_detected` 总是为 0，说明检测规则可能过于严格或关键词不匹配。

```
WARN spam handled pr_id=xxx author=spammer123
```

解读: 一个 spam PR 已被完全处理（标记 + 关闭 + 评论 + 通知）。如果大量出现需要检查是否是真正的 spam 还是配置过于敏感。

### 误报处理流程

当合法 PR 被错误标记为 spam 时，管理员应该:

1. 通过平台 API 重新打开被关闭的 PR
2. 清除 bbolt 中的 `SpamFlag` 标记（通过管理 API）
3. 根据误报原因调整配置（降低阈值敏感性或移除误报关键词）
4. 在下一个 Scan 周期验证调整效果
