# Polling & Stale PR Management

The polling and stale management systems work together to keep the local PR state synchronized with remote platforms and to automatically manage PRs that have gone inactive.

## Poller: Periodic State Synchronization

The poller (`daemon/polling/poller.go`) periodically fetches the latest PR state from all configured platforms and publishes events for any state changes. It uses a configurable polling interval (default: 30 seconds).

### Poller Structure

```go
type Poller struct {
    cfg         *models.Config
    clients     map[platforms.PlatformType]platforms.PlatformClient
    stop        chan struct{}
    forcePoll   map[string]bool
    forcePollMu sync.RWMutex
}
```

The `forcePoll` map enables selective polling for specific repo groups, even when the system is running in webhook mode. This is useful as a fallback when webhook health checks fail.

### Multi-Platform vs Single-Platform Mode

The poller supports two modes, determined by the `repo_groups[].mode` field:

| Mode | Description |
|------|-------------|
| `"multi"` (default) | Polls all configured platforms for that repo group (GitHub, GitLab, Gitea) |
| `"single"` | Polls only the `MirrorPlatform`, using it as the single source of truth |

```go
func (p *Poller) pollRepoGroup(rg models.RepoGroupConfig) (success, failed int) {
    mode := rg.Mode
    if mode == "" {
        mode = "multi"
    }
    if mode == "single" && rg.MirrorPlatform != "" {
        // Poll only the mirror platform
        ...
        return
    }
    // Multi mode: poll all configured platforms
    for _, pinfo := range []struct{...} {
        {PlatformGitHub, rg.GitHub},
        {PlatformGitLab, rg.GitLab},
        {PlatformGitea, rg.Gitea},
    } {
        ...
    }
}
```

### State Change Detection

For each PR fetched from the platform API, the poller compares it against the stored record in bbolt. When a state change is detected, an event is published to the event bus:

| Previous State | New State | Event Published |
|---------------|-----------|-----------------|
| any → `"open"` | PR opened | `EventPROpened` |
| any → `"closed"` | PR closed | `EventPRClosed` |
| any → `"merged"` | PR merged | `EventPRMerged` |
| (new PR) | First seen | `EventPROpened` |

```go
if data != nil {
    var existing models.PRRecord
    if err := json.Unmarshal(data, &existing); err == nil {
        if existing.State != pr.State {
            switch pr.State {
            case "open":
                events.PublishPR(events.EventPROpened, ...)
            case "closed":
                events.PublishPR(events.EventPRClosed, ...)
            case "merged":
                events.PublishPR(events.EventPRMerged, ...)
            }
        }
        // Preserve local-only fields
        pr.IsApproved = existing.IsApproved
        pr.SpamFlag = existing.SpamFlag
    }
} else {
    // New PR — first time seen
    events.PublishPR(events.EventPROpened, ...)
}
```

Local-only fields (`IsApproved`, `SpamFlag`, `CreatedAt`) are preserved from the stored record to prevent the poller from overwriting them with platform data.

### Normal vs Forced Polling

The poller can run in two modes:

```mermaid
flowchart LR
    subgraph "Normal polling"
        A[Poll ticker] --> B[Iterate all repo groups]
        B --> C[Check mode]
        C -->|multi| D[Poll GitHub]
        C -->|multi| E[Poll GitLab]
        C -->|multi| F[Poll Gitea]
        C -->|single| G[Poll mirror platform only]
        D --> H[Compare state vs bbolt]
        E --> H
        F --> H
        G --> H
        H -->|State changed| I[Publish event]
        H -->|Same state| J[Skip]
    end

    subgraph "Forced polling"
        K[Force poll ticker] --> L[Iterate forcePoll map]
        L --> M[Poll only force-enabled groups]
        M --> N[Same state comparison]
        N --> O[Publish events if changed]
    end
```

**Normal polling** (`Start()`): Polls all repo groups continuously. Used when webhooks are not configured or as the primary synchronization mechanism.

**Forced polling** (`StartForced()`): Only polls repo groups that have `forcePoll` enabled. Used as a fallback when the webhook health check detects that webhooks are not arriving. The `SetForcePoll()` method enables/disables this per group:

```go
func (p *Poller) SetForcePoll(repoGroup string, enabled bool) {
    p.forcePollMu.Lock()
    defer p.forcePollMu.Unlock()
    p.forcePoll[repoGroup] = enabled
}
```

### Merged PR Detection

A PR with state `"closed"` and a non-zero `MergedAt` timestamp is normalized to state `"merged"`:

```go
if pr.State == "closed" && !pr.MergedAt.IsZero() {
    pr.State = "merged"
}
```

This ensures the event bus consumers see a consistent `"merged"` state regardless of how the platform API represents merged PRs.

---

## Stale PR Manager

The stale manager (`daemon/stale/stale.go`) automatically marks and closes PRs that have been inactive for too long. It follows a two-phase process: mark as stale, then close if still inactive.

### Configuration Parameters

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enabled` | bool | `false` | Enable stale management |
| `days_until_stale` | int | `21` | Days of inactivity before marking stale |
| `days_until_close` | int | `0` | Days after stale marking before closing (0 = never) |
| `stale_label` | string | `"stale"` | Label name for stale PRs |
| `exempt_labels` | []string | `[]` | PRs with these labels are never marked stale |
| `skip_draft_prs` | bool | `false` | Skip draft PRs |
| `remove_on_activity` | bool | `true` | Remove stale label when activity occurs |
| `notify_on_stale` | bool | `false` | Send notification when PR is marked stale |
| `comment_on_stale` | string | `"This PR has been marked as stale due to {{.Days}} days of inactivity."` | Template for stale comment |
| `comment_on_close` | string | `"Automatically closed due to inactivity."` | Comment when closing stale PR |

### Two-Phase Stale Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Active: PR opened/updated
    Active --> Stale: days_until_stale exceeded
    Stale --> Active: New activity (remove_on_activity)
    Stale --> Closing: days_until_close exceeded
    Closing --> Closed: Auto-close
    Closed --> [*]

    note right of Active
        PR has recent activity,
        no stale label
    end note

    note right of Stale
        PR has stale label,
        comment posted
    end note

    note right of Closing
        Inactive for
        days_until_stale + days_until_close
    end note
```

### CheckAllGroups and CheckRepoGroup

The entry point is `CheckAllGroups()`, which iterates all configured repo groups and calls `CheckRepoGroup()` for each:

```go
func (m *Manager) CheckAllGroups() {
    if !m.cfg.Stale.Enabled {
        return
    }
    groups := config.GetRepoGroups(m.cfg)
    for _, group := range groups {
        m.CheckRepoGroup(&group)
    }
}
```

For each repo group, the manager:
1. Gets the platform clients for that group
2. Lists all open PRs via `client.ListPRs(ctx, owner, repo, "open")`
3. Processes each PR through `processPR()` or `analyzePR()` (dry run)

### The ProcessPR Pipeline

`processPR()` implements the core stale logic:

```go
func (m *Manager) processPR(client, group, owner, repo string, pr *models.PRRecord, cfg *models.StaleConfig) {
    // Skip draft PRs if configured
    if cfg.SkipDraftPRs && pr.IsDraft { return }

    // Skip PRs with exempt labels
    for _, exempt := range cfg.ExemptLabels {
        if hasLabel(pr.Labels, exempt) { return }
    }

    daysInactive := inactivityDays(pr.UpdatedAt)
    hasStaleLabel := hasLabel(pr.Labels, cfg.StaleLabel)

    if !hasStaleLabel && daysInactive >= cfg.DaysUntilStale {
        // Phase 1: Mark as stale
        m.markStale(...)
    } else if hasStaleLabel && cfg.DaysUntilClose > 0 {
        if daysInactive >= cfg.DaysUntilStale + cfg.DaysUntilClose {
            // Phase 2: Close
            m.autoClose(...)
        }
    }
}
```

```mermaid
flowchart TD
    A[List open PRs] --> B[For each PR]
    B --> C{SkipDraftPRs?}
    C -->|Yes, is draft| D[Skip]
    C -->|No| E{Has exempt label?}
    E -->|Yes| D
    E -->|No| F[Compute inactivity days]
    F --> G{Has stale label?}
    G -->|No| H{Days ≥ DaysUntilStale?}
    H -->|Yes| I[markStale: add label + comment]
    H -->|No| D
    G -->|Yes| J{DaysUntilClose > 0?}
    J -->|No| D
    J -->|Yes| K{Days ≥ Stale + Close?}
    K -->|Yes| L[autoClose: close PR + comment]
    K -->|No| D
```

### Marking a PR as Stale (Phase 1)

`markStale()` performs several actions:

1. **Ensure the label exists** on the platform (create if needed)
2. **Add the stale label** to the PR
3. **Render and post a comment** using the configured template
4. **Send a notification** if `NotifyOnStale` is enabled
5. **Publish `EventPRLabeled`** on the event bus

```go
func (m *Manager) markStale(client, group, owner, repo string, pr *models.PRRecord) {
    // 1. Ensure label exists
    ensureLabelExists(ctx, client, owner, repo, labelBase)

    // 2. Add label
    client.AddLabel(ctx, owner, repo, pr.PRNumber, labelBase, "cccccc")

    // 3. Render and post comment
    commentBody := cfg.CommentOnStale
    data := commentData{Days: daysInactive, CloseIn: closeIn, ExemptLabel: exemptLabel}
    rendered, _ := renderComment(commentBody, data)
    client.CommentPR(ctx, owner, repo, pr.PRNumber, rendered)

    // 4. Send notification
    if cfg.NotifyOnStale {
        m.sendNotification(...)
    }

    // 5. Publish event
    events.PublishPR(events.EventPRLabeled, group.Name, "", pr, "stale")
}
```

### Closing a Stale PR (Phase 2)

`autoClose()` handles the final phase:

```go
func (m *Manager) autoClose(client, group, owner, repo string, pr *models.PRRecord) {
    client.ClosePR(ctx, owner, repo, pr.PRNumber)
    client.CommentPR(ctx, owner, repo, pr.PRNumber, commentBody)
    m.sendNotification(...)
    events.PublishPR(events.EventPRClosed, ...)
}
```

### Template Engine

The stale comment uses Go's `text/template` with a `commentData` struct:

```go
type commentData struct {
    Days        int
    CloseIn     string    // "5 days" or "never"
    ExemptLabel string    // First exempt label for reference
}
```

The default template is:
```
This PR has been marked as stale due to {{.Days}} days of inactivity.
```

Custom templates can reference all three fields and use standard Go template syntax. The `renderComment()` function in `template.go` parses and executes the template:

```go
func renderComment(tmpl string, data commentData) (string, error) {
    t, err := template.New("comment").Parse(tmpl)
    if err != nil { return "", fmt.Errorf("failed to parse template: %w", err) }
    var buf bytes.Buffer
    if err := t.Execute(&buf, data); err != nil {
        return "", fmt.Errorf("failed to render template: %w", err)
    }
    return buf.String(), nil
}
```

### HandleActivity: Removing Stale Label on New Activity

When a new event arrives for a PR (e.g., a comment or new commit), `HandleActivity()` checks if the PR has the stale label. If `RemoveOnActivity` is enabled and the label is present, it removes the label, effectively resetting the stale lifecycle:

```go
func (m *Manager) HandleActivity(pr *models.PRRecord, repoGroup string) {
    if !cfg.Enabled || !cfg.RemoveOnActivity { return }
    if !hasLabel(pr.Labels, labelBase) { return }
    // Find the repo group and remove the label
    m.removeStaleLabel(pr, &group, labelBase)
}
```

This is critical for the two-phase model: a PR that gets new activity after being marked stale returns to the active state, preventing premature closing of legitimate PRs that simply received attention late.

### Dry Run Mode

`CheckRepoGroupDryRun()` provides a no-action inspect mode. It analyzes PRs and returns `StaleAction` structs describing what would happen, without actually modifying anything:

```go
type StaleAction struct {
    Type     string // "mark" | "close" | "skip"
    Platform string
    Repo     string
    PRNumber int
    PRTitle  string
    Reason   string
}
```

### Notification Channels

The stale manager supports multiple notification backends for stale events:

| Channel | Notifier Type |
|---------|---------------|
| SMTP Email | `smtp` |
| WeCom | `wecom` |
| GitHub @mention | `github_at` |
| GitLab @mention | `gitlab_at` |
| Gitea @mention | `gitea_at` |
| Telegram | `telegram` |
| Feishu | `feishu` |
| DingTalk | `dingtalk` |

Each notification carries a title prefixed with the repo group name (e.g., `[myorg] PR Marked Stale`).

## Complete Polling + Stale Flow

```mermaid
sequenceDiagram
    participant T as Ticker
    participant P as Poller
    participant DB as bbolt
    participant EB as Event Bus
    participant C as Consumer
    participant S as Stale Manager
    participant API as Platform API

    loop Every polling interval
        T->>P: pollOnce()
        P->>API: ListPRs(owner, repo, "all")
        API-->>P: []PRRecord
        P->>DB: Compare with stored state
        alt State changed
            P->>EB: Publish state change event
            EB->>C: Deliver event
            C->>C: Handle event (label, review, etc.)
        end
        P->>DB: Store/update PR records
    end

    loop Every stale check interval
        T->>S: CheckAllGroups()
        S->>API: ListPRs(owner, repo, "open")
        API-->>S: []PRRecord
        S->>S: processPR for each
        alt Stale detected
            S->>API: AddLabel(stale)
            S->>API: CommentPR(template)
            S->>EB: Publish EventPRLabeled
        end
        alt Close ready
            S->>API: ClosePR()
            S->>API: CommentPR()
            S->>EB: Publish EventPRClosed
        end
    end

    Note over P,DB: Forced polling fallback available<br/>when webhook health check fails
```

## Edge Cases

- **Draft PRs**: When `SkipDraftPRs` is true, draft PRs are completely ignored by the stale manager. This is useful for work-in-progress PRs that may legitimately remain open for extended periods.
- **Zero DaysUntilClose**: Setting `DaysUntilClose = 0` means PRs will be marked stale but never automatically closed. This gives a gentle nudge without the risk of automated closure.
- **Exempt labels**: PRs with certain labels (e.g., "security", "blocked", "do-not-merge") can be excluded from stale processing entirely.
- **Rapid state changes**: The poller preserves local-only fields when updating from platform data, preventing overwrites of `SpamFlag` or `IsApproved`.
