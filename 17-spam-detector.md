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

## Configuration Reference

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | bool | `false` | Enable spam detection |
| `threshold` | int | `3` | Max PRs per author in time window |
| `time_window` | string | `"10m"` | Look-back window for PR counting |
| `trigger_on_author` | bool | `false` | Enable author frequency detection |
| `trigger_on_title_kw` | []string | `[]` | Keywords that trigger spam flag |
| `auto_clean_interval` | string | `"30m"` | Interval for resetting state |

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
