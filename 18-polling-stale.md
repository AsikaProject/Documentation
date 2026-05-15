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

## Poller 轮询完整流程图

```mermaid
flowchart TD
    subgraph 入口["入口"]
        A1["Start"] --> A2["解析 PollingInterval"]
        A2 --> A3["创建 time.Ticker"]
        A3 --> A4{"收到 tick?"}
        A4 -->|否| A4
        A4 -->|是| A5["pollOnce"]
    end

    subgraph pollOnce["pollOnce"]
        A5 --> B1["遍历 RepoGroups"]
        B1 --> B2["获取 RepoGroupConfig"]
        B2 --> B3["pollRepoGroup"]
        B3 --> B4{"pollRepoGroup 返回?"}
        B4 --> B5["累加 success/failed 计数"]
        B5 --> B6{"还有下一个\nRepoGroup?"}
        B6 -->|是| B1
        B6 -->|否| B7["记录轮询结果"]
        B7 --> A4
    end

    subgraph pollRepoGroup["pollRepoGroup"]
        B3 --> C1["检查 mode"]
        C1 --> C2{"mode 为\nsingle?"}
        C2 -->|是| C3["解析 MirrorPlatform"]
        C3 --> C4["查找对应 client"]
        C4 --> C5["pollPlatform 调用"]
        C2 -->|否| C6["遍历所有平台\nGitHub/GitLab/Gitea"]
        C6 --> C7["对每个有配置的平台"]
        C7 --> C8["pollPlatform 调用"]
    end

    subgraph pollPlatform["pollPlatform"]
        C5 --> D1["ListPRs 获取 PR 列表"]
        C8 --> D1
        D1 --> D2{"获取列表\n成功?"}
        D2 -->|否| D3["记录 error 日志"]
        D2 -->|是| D4["遍历每个 PR"]
        D4 --> D5{"状态为 closed\n且有合并时间?"}
        D5 -->|是| D6["改为 merged 状态"]
        D5 -->|否| D7["保持原状态"]
        D6 --> D8["构建 key\nrepoGroup:platform:prNumber"]
        D7 --> D8
        D8 --> D9["从 bbolt 读取已存记录"]
        D9 --> D10{"记录\n存在?"}
        D10 -->|是| D11["比较 State 变化"]
        D10 -->|否| D12["新建 PR\n设置 CreatedAt"]
        D11 --> D13{"State\n变化?"}
        D13 -->|是| D14["发布对应事件"]
        D13 -->|否| D15["不发布事件"]
        D14 --> D16["保留本地字段\nIsApproved/SpamFlag"]
        D12 --> D17["发布 EventPROpened"]
        D16 --> D18["序列化 PR 为 JSON"]
        D17 --> D18
        D18 --> D19["写入 bbolt"]
        D19 --> D20{"全部 PR\n处理完?"}
        D20 -->|否| D4
        D20 -->|是| D21["返回计数"]
    end
```

## 状态变更检测详细流程图

```mermaid
flowchart TD
    subgraph 获取新状态["从平台获取新状态"]
        A1["ListPRs 返回 PR 列表"] --> A2["对每个 PR"]
        A2 --> A3["提取 key\nrepoGroup:platform:prNumber"]
        A3 --> A4["db.Get 查询 bbolt"]
    end

    subgraph 读取已存储["读取已存储状态"]
        A4 --> B1{"data 为\n空?"}
        B1 -->|是| B2["全新 PR"]
        B1 -->|否| B3["json.Unmarshal 反序列化"]
        B3 --> B4{"反序列化\n成功?"}
        B4 -->|否| B5["视为新 PR\n保留原始数据"]
    end

    subgraph 状态比较["状态比较"]
        B2 --> C1["设置 CreatedAt\n为当前时间"]
        C1 --> C2["设置 UpdatedAt\n为当前时间"]
        C2 --> C3["发布 EventPROpened"]

        B5 --> C4{"新旧状态\n相同?"}
        C4 -->|是| C5["无状态变化\n保留本地字段"]
        C4 -->|否| C6{"新状态\n是什么?"}
    end

    subgraph 事件发布["事件发布"]
        C6 -->|open| D1["EventPROpened"]
        C6 -->|closed| D2["EventPRClosed"]
        C6 -->|merged| D3["EventPRMerged"]
        D1 --> D4["发布到 Event Bus"]
        D2 --> D4
        D3 --> D4
    end

    subgraph 本地保留["本地字段保留"]
        C5 --> E1["保留 IsApproved"]
        E1 --> E2["保留 SpamFlag"]
        E2 --> E3["保留 CreatedAt"]
        D4 --> E1
    end

    subgraph 持久化["持久化"]
        E3 --> F1["JSON 序列化"]
        C3 --> F1
        F1 --> F2["db.PutPRWithIndex"]
        F2 --> F3["bbolt 存储完成"]
    end
```

## 强制轮询降级触发机制

```mermaid
flowchart TD
    subgraph 正常模式["正常 Webhook 模式"]
        A1["应用启动"] --> A2["配置为 webhook 模式"]
        A2 --> A3["正常接收 webhook 事件"]
        A3 --> A4["Webhook 健康检查"]
        A4 --> A5{"健康检查\n通过?"}
        A5 -->|是| A6["重置失败计数"]
        A6 --> A3
    end

    subgraph 失败处理["健康检查失败"]
        A5 -->|否| B1["递增失败计数"]
        B1 --> B2{"失败次数\n达到阈值?"}
        B2 -->|否| A3
        B2 -->|是| B3["触发降级机制"]
    end

    subgraph 降级流程["降级流程"]
        B3 --> C1["遍历所有 RepoGroups"]
        C1 --> C2["调用 SetForcePoll\n开启强制轮询"]
        C2 --> C3["启动 StartForced 循环"]
        C3 --> C4["创建独立 Ticker"]
    end

    subgraph 强制轮询["强制轮询"]
        C4 --> D1["收到 tick"]
        D1 --> D2["pollForced"]
        D2 --> D3["加读锁\nforcePollMu.RLock"]
        D3 --> D4["遍历 forcePoll map"]
        D4 --> D5{"该 group\n被标记?"}
        D5 -->|是| D6["查找 RepoGroupConfig"]
        D6 --> D7["pollRepoGroup"]
        D7 --> D8["记录 forced poll 日志"]
        D5 -->|否| D9["跳过该 group"]
        D8 --> D10["解锁\nforcePollMu.RUnlock"]
        D9 --> D10
        D10 --> D1
    end

    subgraph 恢复["恢复"]
        C4 --> E1{"收到 webhook\n健康恢复?"}
        E1 -->|是| E2["遍历所有 groups"]
        E2 --> E3["SetForcePoll\n设为 false"]
        E3 --> E4["停止强制轮询 Ticker"]
        E4 --> A3
    end
```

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

## 强制轮询设计说明

### 触发条件

强制轮询旨在解决 webhook 不可靠的问题。当 webhook 健康检查持续失败达到配置的阈值时:

1. 系统自动将失败 repo group 的 `forcePoll` 设为 true
2. 启动独立的 `StartForced` goroutine
3. 强制轮询只针对 `forcePoll` 为 true 的 group
4. 一旦 webhook 恢复，自动关闭强制轮询

### 与正常轮询的差异

| 特性 | 正常轮询 | 强制轮询 |
|------|----------|----------|
| 覆盖范围 | 所有 repo groups | 仅 `forcePoll=true` 的 groups |
| 使用场景 | 主同步机制或定时备份 | Webhook 降级替代 |
| 生命周期 | 持续运行直到 Stop | 按需启停 |
| 并发安全 | 无锁 | 使用 `sync.RWMutex` 保护 `forcePoll` map |
| 日志级别 | Info | Info（标记 forced） |

### 锁设计

强制轮询使用 `sync.RWMutex` 来保护 `forcePoll` map:

```go
type Poller struct {
    forcePoll   map[string]bool
    forcePollMu sync.RWMutex
}
```

- `SetForcePoll` 使用写锁，确保配置变更时不会有并发读写冲突
- `IsForcePoll` 使用读锁，允许并发检查不阻塞
- `pollForced` 使用读锁，多个 goroutine 可以同时读取 `forcePoll` map

### 降级恢复

当 webhook 健康检查重新通过时:

1. 健康检查协程检测到恢复
2. 遍历所有曾经设置过 forcePoll 的 group
3. 逐一调用 `SetForcePoll(group, false)`
4. 强制轮询的 Ticker 收到 stop 信号后退出

## Poller 配置参考

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `events.mode` | string | `"polling"` | 事件模式: polling / webhook |
| `events.polling_interval` | string | `"30s"` | 轮询间隔时间 |
| `events.health_check_interval` | string | `"5m"` | Webhook 健康检查间隔 |
| `events.health_check_threshold` | string | `"3"` | 连续失败次数触发降级 |

### 配置项效果说明

**events.mode**:
- `polling`: 仅使用轮询，不启动 webhook 服务器。适合内部网络或无法接收 webhook 的场景
- `webhook`: 优先使用 webhook，但保留轮询作为降级方案。建议在生产环境中使用

**events.polling_interval**:
控制轮询频率。较短的间隔（如 10s）提供更实时的状态同步，但会增加平台 API 调用次数和带宽消耗。较长的间隔（如 5m）降低资源消耗但状态更新有延迟。

**events.health_check_interval**:
Webhook 健康检查的频率。每次检查尝试请求一个 webhook 端点或验证最近是否收到过 webhook 事件。

**events.health_check_threshold**:
连续健康检查失败次数超过此值才触发降级。设置较小的值（如 2）可以更快切换到轮询，但可能对瞬时网络抖动过于敏感。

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
| `check_interval` | string | `"1h"` | How often to check for stale PRs |

### stale 各配置项效果说明

**enabled**:
启用/禁用整个 stale 管理系统。当禁用时，`CheckAllGroups()` 在入口处直接返回，不执行任何操作。

**days_until_stale**:
定义 PR 在无活动多少天后被标记为 stale。这是第一阶段触发的条件。建议值: 21-30 天。如果项目 PR 审查周期较短，可以设置为 14 天。

**days_until_close**:
定义 PR 在被标记为 stale 后多少天仍未活动则自动关闭。设置为 0 表示永不自动关闭（仅标记，不关闭）。非零值时，总不活动天数 = `days_until_stale` + `days_until_close`。

**stale_label**:
用于标记 stale PR 的标签名。如果平台标签列表中不存在此标签，系统会自动创建（使用颜色 `cccccc`，描述 "Marked as inactive by Asika"）。

**exempt_labels**:
拥有这些标签的 PR 永远不会被 stale 流程处理。常见豁免标签: "security"、"blocked"、"do-not-merge"、"wip" 等。这是防止关键 PR 被自动关闭的重要安全机制。

**skip_draft_prs**:
当为 true 时，草稿状态的 PR ("IsDraft = true") 完全跳过 stale 检测。这很有用，因为草稿 PR 通常长时间保持开放但不意味着被遗弃。

**remove_on_activity**:
当为 true 时，如果 PR 在标记为 stale 后产生了新的活动（评论、推送等），系统会自动移除 stale 标签，让 PR 回到活跃状态。

**notify_on_stale**:
当为 true 时，每次标记 PR 为 stale 都会通过配置的通知渠道发送告警。防止团队错过 PR 即将被关闭的通知。

**comment_on_stale / comment_on_close**:
支持 Go `text/template` 模板语法的评论模板，提供高度自定义的通知内容。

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

## Stale 标记/关闭流程完整状态图

```mermaid
stateDiagram-v2
    state "PR 初始状态" as INIT
    state "活跃" as ACTIVE
    state "检查中" as CHECKING
    state "跳过" as SKIP
    state "标记 Stale" as MARKING
    state "已标记 Stale" as STALE
    state "准备关闭" as CLOSING
    state "已关闭" as CLOSED

    INIT --> ACTIVE: PR 创建或更新
    ACTIVE --> CHECKING: CheckRepoGroup 触发

    state CHECKING {
        state 检查条件 {
            C1: 判断是否跳过
        }
        C1 --> C1a{"是 Draft 且\nSkipDraftPRs?"}
        C1a -->|是| C2["跳过"]
        C1a -->|否| C3{"有豁免\n标签?"}
        C3 -->|是| C2
        C3 -->|否| C4["计算不活动天数"]
        C4 --> C5{"天数达到\nStale 阈值?"}
        C5 -->|否| C6["不处理"]
    end

    CHECKING --> SKIP: 条件满足
    CHECKING --> ACTIVE: 不处理
    CHECKING --> MARKING: 需要标记 stale

    state MARKING {
        M1["ensureLabelExists"] --> M2["AddLabel: stale"]
        M2 --> M3["renderComment"]
        M3 --> M4["CommentPR"]
        M4 --> M5{"NotifyOnStale?"}
        M5 -->|是| M6["sendNotification"]
        M5 -->|否| M7["Publish EventPRLabeled"]
        M6 --> M7
    end

    MARKING --> STALE

    STALE --> CHECKING_AGAIN: 下一次检查
    state CHECKING_AGAIN {
        N1["重新计算天数"] --> N2{"天数超过\nStale+Close?"}
        N2 -->|否| N3["保持 stale"]
        N2 -->|是| N4{"DaysUntilClose\n大于 0?"}
        N4 -->|否| N3
    end

    CHECKING_AGAIN --> STALE: 保持
    CHECKING_AGAIN --> CLOSING: 超时关闭

    state CLOSING {
        O1["ClosePR"]
        O1 --> O2[CommentPR: close 模板]
        O2 --> O3[Notify]
        O3 --> O4[Publish EventPRClosed]
        O4 --> [*]
    }

    CLOSING --> CLOSED

    STALE --> ACTIVE: HandleActivity 检测到新活动
    SKIP --> ACTIVE: PR 更新后下次检查重新评估
    CLOSED --> [*]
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

### processPR 逻辑流程图

```mermaid
flowchart TD
    A[List open PRs from platform API] --> B[For each PR]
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

## text/template 模板渲染流程图

```mermaid
flowchart TD
    subgraph 输入准备["输入准备"]
        A1["读取 CommentOnStale\n或 CommentOnClose 配置"] --> A2{"模板\n为空?"}
        A2 -->|是| A3["使用默认模板"]
        A2 -->|否| A4["使用自定义模板"]
    end

    subgraph 数据准备["数据准备"]
        A3 --> B1["计算 daysInactive"]
        A4 --> B1
        B1 --> B2["计算 closeIn"]
        B2 --> B3{"exemptLabels\n非空?"}
        B3 -->|是| B4["取第一个豁免标签"]
        B3 -->|否| B5["exemptLabel 置空"]
        B4 --> B6["构建 commentData\n{Days, CloseIn, ExemptLabel}"]
        B5 --> B6
    end

    subgraph 模板解析["模板解析"]
        B6 --> C1["template.New 创建"]
        C1 --> C2[".Parse 解析模板"]
        C2 --> C3{"解析\n成功?"}
        C3 -->|否| C4["返回错误"]
        C3 -->|是| C5["模板 AST 构建完成"]
    end

    subgraph 模板执行["模板执行"]
        C5 --> D1["创建 bytes.Buffer"]
        D1 --> D2[".Execute 执行渲染"]
        D2 --> D3{"执行\n成功?"}
        D3 -->|否| D4["返回错误"]
        D3 -->|是| D5["buf.String()\n获取渲染结果"]
    end

    subgraph 输出["输出"]
        C4 --> E1["回退到原始模板字符串"]
        D4 --> E1
        D5 --> E2["返回渲染后的评论"]
        E1 --> E3["评论含原始模板\n非渲染数据"]
        E2 --> E4["评论含动态数据"]

        E3 --> F["client.CommentPR"]
        E4 --> F
    end
```

### template 模板使用说明

模板渲染使用 Go 标准库 `text/template`，支持以下特性:

| 模板特性 | 说明 | 示例 |
|----------|------|------|
| 字段引用 | 访问 `commentData` 的字段 | `{{.Days}}`, `{{.CloseIn}}` |
| 条件判断 | if/else 逻辑 | `{{if .ExemptLabel}}豁免标签: {{.ExemptLabel}}{{end}}` |
| 管道函数 | 值处理 | `{{.Days | printf "%d"}}` |
| 注释 | 模板注释 | `{{/* 这是注释 */}}` |

**自定义模板示例**:

```
This PR has been marked as **stale** after {{.Days}} days of inactivity.
{{if ne .CloseIn "never"}}It will be automatically closed in {{.CloseIn}} if no further activity.{{end}}
{{if .ExemptLabel}}Exempt label: {{.ExemptLabel}}. Contact the PR author for more info.{{end}}
```

此模板将生成:
- "This PR has been marked as **stale** after 25 days of inactivity."
- "It will be automatically closed in 4 days if no further activity."
- (如果 closeIn = "never" 则不显示关闭提醒)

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

## HandleActivity 移除陈旧标签时序图

```mermaid
sequenceDiagram
    participant EB as Event Bus
    participant H as HandleActivity
    participant M as Manager
    participant CFG as Config
    participant API as Platform API
    participant LOG as Logger

    Note over EB,LOG: 事件驱动: 当 PR 有评论、推送等新活动时触发

    EB->>H: 收到 PR 活动事件 (pr, repoGroup)
    H->>CFG: 读取 StaleConfig
    CFG-->>H: cfg

    H->>H: cfg.Enabled == true?
    alt 未启用
        H->>LOG: 直接返回，不处理
        Note over H: 无需执行任何操作
    end

    H->>H: cfg.RemoveOnActivity == true?
    alt 未启用
        H->>LOG: 不删除标签，静默返回
        Note over H: 即使 PR 有 stale 标签也不移除
    end

    H->>H: hasLabel(pr.Labels, cfg.StaleLabel)?
    alt PR 没有 stale 标签
        H->>LOG: PR 未被标记为 stale，无需操作
        Note over H: 无状态变更
    end

    Note over H: PR 有 stale 标签，需要移除

    H->>M: 遍历 config.GetRepoGroups()
    loop 查找匹配的 RepoGroup
        M->>M: g.Name == repoGroup?
    end

    alt 未找到匹配的 group
        H->>LOG: 记录警告: repo group 未找到
    end

    Note over M: 找到匹配的 group

    M->>M: removeStaleLabel(pr, &group, labelBase)

    M->>M: platforms.GroupPlatforms(group)
    M->>M: 遍历每个平台
    loop 每个平台
        M->>M: 查找平台 client
        alt client 不存在
            M->>LOG: 跳过该平台
        end
        M->>CFG: GetOwnerRepoFromGroup
        CFG-->>M: owner, repo
        alt owner 或 repo 为空
            M->>LOG: 跳过该平台
        end
        M->>API: RemoveLabel(ctx, owner, repo, prNumber, label)
        API-->>M: success / error
        alt 移除失败
            M->>LOG: Warn: 移除标签失败
        end
        M->>LOG: Info: 标签已移除
    end

    Note over H,LOG: PR 返回活跃状态，stale 周期重置
```

### HandleActivity 的触发时机

`HandleActivity` 通常在以下场景被调用:

| 触发场景 | 事件源 | 说明 |
|----------|--------|------|
| PR 评论 | Webhook 或轮询检测 | 有新的评论或 review |
| PR 推送 | Webhook 或轮询检测 | 有新的 commit 推送 |
| PR 标签变更 | Webhook 或轮询检测 | 标签被手动修改 |
| PR reopened | Webhook 或轮询检测 | PR 被重新打开 |
| PR 状态变更 | Poller 检测 | Poller 发现 PR 状态变化 |

`HandleActivity` 只关心 PR 是否拥有 stale 标签。如果标签存在且 `RemoveOnActivity` 启用，则移除标签让 PR 回到活跃状态。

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

## 更多边缘情况

### Poller 边缘情况

| 场景 | 行为 | 说明 |
|------|------|------|
| 平台 API 返回错误 | `pollPlatform` 返回 failed=1 | 本次轮询跳过该平台 |
| ListPRs 返回空列表 | `toWrite` 为空，跳过写入 | 没有新 PR 需要同步 |
| PR 状态为 "closed" + MergedAt 非零 | 自动转为 "merged" | 保证事件一致性 |
| 新 PR 的 CreatedAt 为零值 | 使用 time.Now() | 保证数据库有时间戳 |
| PR 有 ID 重复 | UUID 生成后检查 | 防止主键冲突 |
| 强制轮询时 group 不存在于配置 | 记录 Warn 日志 | 配置同步延迟 |
| 强制轮询 map 为空 | 空循环直接返回 | 无资源浪费 |
| forcePoll 在迭代中变更 | 使用 RWMutex 保护 | 防止 data race |

### Stale 边缘情况

| 场景 | 行为 | 说明 |
|------|------|------|
| PR 的 UpdatedAt 为零值 | `inactivityDays` 返回 0 | 不会误触发 |
| PR 同时拥有 Exempt 和 Stale 标签 | 优先检查 Exempt，跳过 | 豁免标签优先 |
| 自定义 StaleLabel 不合法 | 仍会被创建 | 可能包含特殊字符 |
| ensureLabelExists 失败 | 记录警告，继续尝试加标签 | 标签可能已存在 |
| renderComment 失败 | 使用原始模板字符串 | 评论仍会被发布 |
| DaysUntilClose > 0 但 DaysUntilStale = 0 | 立即标记并可能立即关闭 | 极端配置需谨慎 |
| NotifyOnStale = true 但通知渠道为空 | 不发送通知 | 不会阻塞流程 |
| HandleActivity 找不到匹配的 group | 跳过，记录 Warn | 配置可能不完整 |

## 与 Poller 的交互

Stale Manager 和 Poller 之间有以下协作关系:

### 状态同步链条

```mermaid
flowchart LR
    A[Platform API] -->|ListPRs| B[Poller]
    B -->|存储 PR 记录| C[bbolt DB]
    B -->|发布事件| D[Event Bus]
    D -->|触发 HandleActivity| E[Stale Manager]
    C -->|读取 PR 列表| E
    E -->|AddLabel/ClosePR| A
```

1. Poller 从 Platform API 获取最新 PR 状态并存入 bbolt
2. Poller 发布状态变更事件到 Event Bus
3. Stale Manager 通过 bbolt 读取 PR 信息（或通过 Event Bus 获取实时通知）
4. Stale Manager 根据配置对平台执行 AddLabel、ClosePR 等操作

### 数据流向

- **Poller → bbolt**: 写入所有 PR 的最新状态
- **Poller → Event Bus**: 只有状态变化时才发布事件
- **Stale Manager → Platform API**: 执行 mutate 操作（加标签、关闭 PR）
- **Stale Manager → Event Bus**: 发布 StaleLabeled、PRClosed 事件
- **Event Bus → HandleActivity**: 收到 PR 活动事件后触发标签移除

### 重复操作防护

由于 Poller 和 Stale Manager 都读取平台 API:

- Poller 不会重复发布相同状态的事件（只读取，不写入标签或关闭 PR）
- Stale Manager 通过检查 `hasStaleLabel` 和 `inactivityDays` 来避免重复标记或关闭
- `HandleActivity` 通过检查标签是否存在来避免重复移除

## 代码逐行解析

### pollOnce() 逐行分析

```go
func (p *Poller) pollOnce() {
    var success, failed int
    // 遍历所有配置的 RepoGroup
    // 每个 group 独立轮询，独立计数
    for _, repoGroup := range p.cfg.RepoGroups {
        s, f := p.pollRepoGroup(repoGroup)
        success += s
        failed += f
    }
    // 只要有 PR 被处理（成功+失败 > 0），就记录日志
    // 如果所有 group 都没有 PR，不会记录日志（安静模式）
    if total := success + failed; total > 0 {
        slog.Info("PR fetch complete", "total", total, "success", success, "failed", failed)
    }
}
```

### pollRepoGroup() 逐行分析

```go
func (p *Poller) pollRepoGroup(rg models.RepoGroupConfig) (success, failed int) {
    mode := rg.Mode
    if mode == "" {
        mode = "multi"  // 默认模式: 多平台
    }

    // 单平台模式: 只轮询 MirrorPlatform
    if mode == "single" && rg.MirrorPlatform != "" {
        plat := rg.MirrorPlatform
        var repo string
        switch plat {
        case "github":
            repo = rg.GitHub
        case "gitlab":
            repo = rg.GitLab
        case "gitea":
            repo = rg.Gitea
        }
        if repo == "" {
            return  // 仓库名为空，跳过
        }
        client, ok := p.clients[platforms.PlatformType(plat)]
        if !ok {
            return  // 客户端未注册，跳过
        }
        s, f := p.pollPlatform(client, rg.Name, plat, repo)
        return s, f
    }

    // 多平台模式: 轮询所有已配置的平台
    platforms := []struct {
        ptype platforms.PlatformType
        repo  string
    }{
        {platforms.PlatformGitHub, rg.GitHub},
        {platforms.PlatformGitLab, rg.GitLab},
        {platforms.PlatformGitea, rg.Gitea},
    }
    for _, pinfo := range platforms {
        if pinfo.repo == "" {
            continue  // 该平台未配置仓库，跳过
        }
        client, ok := p.clients[pinfo.ptype]
        if !ok {
            continue  // 客户端未注册，跳过
        }
        s, f := p.pollPlatform(client, rg.Name, string(pinfo.ptype), pinfo.repo)
        success += s
        failed += f
    }
    return
}
```

### inactivityDays() 逐行分析

```go
func inactivityDays(lastActive time.Time) int {
    // 零值检查: 如果 PR 从未被更新过，返回 0
    // 防止新创建的 PR 被立即标记为 stale
    if lastActive.IsZero() {
        return 0
    }
    // 计算从 lastActive 到现在的经过时间
    dur := time.Since(lastActive)
    // math.Floor: 向下取整到整天
    // 例如: 25 小时 = 1 天，而不是 2 天
    // 这保证了 PR 在达到阈值之前不会被过早标记
    return int(math.Floor(dur.Hours() / 24))
}
```

### ensureLabelExists() 逐行分析

```go
func ensureLabelExists(ctx context.Context, client platforms.PlatformClient, owner, repo, labelName string) error {
    // 调用 CreateLabel API 创建标签
    // 如果标签已存在，某些平台会返回错误（如 GitHub）
    // 创建失败最可能的原因就是标签已存在，这是正常情况
    err := client.CreateLabel(ctx, owner, repo, labelName, "cccccc", "Marked as inactive by Asika")
    if err != nil {
        // 标签已存在不是错误，记录日志但不中断流程
        // 真正的错误（如权限不足）也会被记录
        return err
    }
    return nil
}
```

## 测试策略

### Stale Manager 测试

Stale 管理系统的测试覆盖多种场景:

| 测试函数 | 测试内容 | 关键验证点 |
|----------|----------|------------|
| 标记 stale | `markStale` 完整流程 | 标签添加、评论、通知、事件 |
| 自动关闭 | `autoClose` 完整流程 | 关闭 PR、评论、通知、事件 |
| 草稿跳过 | `SkipDraftPRs` 行为 | 草稿 PR 被跳过 |
| 豁免标签 | `ExemptLabels` 行为 | 豁免 PR 被跳过 |
| 不活动天数计算 | `inactivityDays` 边界 | 零值、小数天、整数天 |
| 标签检查 | `hasLabel` 功能 | 精确匹配 |
| HandleActivity | 标签移除 | 活动后标签被移除 |
| Dry Run | 无副作用检查 | 模拟但不操作 |
| 通知发送 | `sendNotification` | 所有通知渠道 |

### Poller 测试

Poller 的测试侧重于状态变更检测和数据一致性:

| 测试函数 | 测试内容 | 关键验证点 |
|----------|----------|------------|
| 新 PR 检测 | 首次看到的 PR | 发布 EventPROpened、设置 CreatedAt |
| 状态变更 | 从 open 到 closed | 发布 EventPRClosed |
| 状态不变 | 相同状态 | 不发布事件 |
| 合并检测 | closed + MergedAt | 状态转为 merged |
| 本地字段保留 | IsApproved、SpamFlag | 平台数据不覆盖本地标记 |
| 强制轮询 | forcePoll 启停 | SetForcePoll、IsForcePoll 正确性 |
| 并发安全 | 读写锁 | data race 检查 |
| 空数据 | 空列表、nil 指针 | 不崩溃 |

## 配置示例与场景分析

### 场景 1: 宽松的 Stale 策略

```toml
[stale]
enabled = true
check_interval = "24h"
days_until_stale = 60
days_until_close = 30
stale_label = "inactive"
exempt_labels = ["security", "enhancement"]
skip_draft_prs = true
remove_on_activity = true
notify_on_stale = true
```

适用: PR 审查周期较长的开源项目。60 天无活动才标记，再多 30 天关闭。

### 场景 2: 严格的 Stale 策略

```toml
[stale]
enabled = true
check_interval = "1h"
days_until_stale = 7
days_until_close = 3
stale_label = "stale"
exempt_labels = ["do-not-merge", "blocked"]
skip_draft_prs = false
remove_on_activity = true
notify_on_stale = true
```

适用: 需要快速清理旧 PR 的高活跃项目。7 天无活动标记，3 天后关闭。

### 场景 3: 仅标记不关闭

```toml
[stale]
enabled = true
check_interval = "6h"
days_until_stale = 14
days_until_close = 0
stale_label = "stale"
exempt_labels = []
skip_draft_prs = true
remove_on_activity = true
notify_on_stale = false
```

适用: 管理员希望手动审核后再关闭 PR。只标记不自动关闭（days_until_close = 0）。

## 运维指南

### 监控建议

| 指标 | 说明 | 告警阈值 |
|------|------|----------|
| 每次轮询的 PR 数量 | pollOnce 处理的 PR 总数 | > 1000 时关注性能 |
| 状态变更事件数 | 每次轮询发布的事件数 | 持续大量变更可能表示异常 |
| 强制轮询活跃状态 | forcePoll 是否启用 | 应标记为降级运行 |
| Stale 标记率 | 每次检查标记的 PR 比例 | 过高可能表示审查瓶颈 |
| 自动关闭率 | 每次检查关闭的 PR 比例 | 过高可能表示社区问题 |
| HandleActivity 触发 | 标签移除的次数 | 过低可能表示 remove_on_activity 无效 |

### 常见问题排查

**问题: PR 状态不同步**
- 检查 Poller 是否正在运行（日志中搜索 "PR fetch complete"）
- 检查 `polling_interval` 配置
- 检查网络连接和平台 API token

**问题: Stale 标签未添加**
- 检查 `stale.enabled` 和 `days_until_stale` 配置
- 检查该 PR 是否有豁免标签或者是否为草稿
- 检查平台 API token 是否有 label 权限
- 查看日志中 `ensureLabelExists` 的错误

**问题: 自动关闭未触发**
- 确认 `days_until_close > 0`
- 确认 `remove_on_activity` 没有过早重置计数器
- 检查日志中 `autoClose` 是否被调用

### 日志字段解析

```
INFO PR fetch complete total=25 success=25 failed=0
```
说明: 本次轮询获取了 25 个 PR，全部成功，未有失败。

```
INFO stale: marking PR pr=42 title="Fix bug" days=25
```
说明: PR #42 因为 25 天无活动被标记为 stale。

```
INFO stale: closing PR pr=42 title="Fix bug" days=35
```
说明: PR #42 在标记为 stale 后继续无活动 10 天（总 35 天），已被自动关闭。