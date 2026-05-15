# 数据模型与配置结构

## Config 主结构

位置: `common/models/config.go` + `common/models/models.go:244`

```go
type Config struct {
    Server         ServerConfig       `toml:"server"`
    Database       DatabaseConfig     `toml:"database"`
    Auth           AuthConfig         `toml:"auth"`
    Notify         []NotifyConfig     `toml:"notify"`
    Events         EventsConfig       `toml:"events"`
    Git            GitConfig          `toml:"git"`
    Tokens         TokensConfig       `toml:"tokens"`
    LabelRules     []LabelRule        `toml:"label_rules"`
    ReviewRules    []ReviewRule       `toml:"review_rules"`
    Spam           SpamConfig         `toml:"spam"`
    MergeQueue     MergeQueueConfig   `toml:"merge_queue"`
    HookPath       string             `toml:"hookpath"`
    RepoGroups     []RepoGroupConfig  `toml:"repo_groups"`
    SingleRepo     SingleRepoConfig   `toml:"single_repo"`
    GitLabBaseURL  string             `toml:"gitlab_base_url"`
    GiteaBaseURL   string             `toml:"gitea_base_url"`
    ForgejoBaseURL string             `toml:"forgejo_base_url"`
    GitHubBaseURL  string             `toml:"github_base_url"`
    Telegram       TelegramConfig     `toml:"telegram"`
    Feishu         FeishuConfig       `toml:"feishu"`
    Discord        DiscordConfig      `toml:"discord"`
    Slack          SlackConfig        `toml:"slack"`
    Updates        UpdatesConfig      `toml:"updates"`
    Stale          StaleConfig        `toml:"stale"`
    Reports        ScheduleConfig     `toml:"reports"`
    WorkerPool     WorkerPoolConfig   `toml:"worker_pool"`
    CloseReasons   CloseReasonsConfig `toml:"close_reasons"`
    QuietHours     QuietHoursConfig   `toml:"quiet_hours"`
    Feed           FeedConfig         `toml:"feed"`
}
```

### TOML 章节 → Go 结构体对应

| TOML 章节 | Go 结构体 | 关键字段 |
|-----------|----------|----------|
| `[server]` | `ServerConfig` | `Listen`, `Mode`, `CORSOrigins`, `RateLimitRPS`, `RateLimitBurst`, `ReadTimeoutSeconds`, `WriteTimeoutSeconds` |
| `[database]` | `DatabaseConfig` | `Type` ("bbolt"\|"mongo"), `Path`, `Name` |
| `[auth]` | `AuthConfig` | `JWTSecret`, `TokenExpiry`, `FingerprintSecret`, `FingerprintEnabled`, `FingerprintExpiry` |
| `[[notify]]` | `NotifyConfig` | `Type`, `Config` (map) |
| `[events]` | `EventsConfig` | `Mode`, `WebhookSecret`, `PollingInterval`, `HealthCheckInterval`, `HealthCheckThreshold` |
| `[git]` | `GitConfig` | `WorkDir`, `RepoClonePath` |
| `[tokens]` | `TokensConfig` | `GitHub`, `GitLab`, `Gitea`, `Forgejo`, `Codeberg`, `Bitbucket`, `Gerrit` |
| `[tokens.gerrit]` | `GerritAuth` | `URL`, `Username`, `Password` |
| `[[label_rules]]` | `LabelRule` | 见下文 |
| `[[review_rules]]` | `ReviewRule` | 见下文 |
| `[spam]` | `SpamConfig` | `Enabled`, `Threshold`, `TimeWindow`, `TriggerOnAuthor`, `TriggerOnTitleKw`, `AutoCleanEnabled` |
| `[merge_queue]` | `MergeQueueConfig` | `RequiredApprovals`, `CICheckRequired`, `CoreContributors`, `FastForwardOnly`, `Expression` |
| `[[repo_groups]]` | `RepoGroupConfig` | `Name`, `Mode`, `MirrorPlatform`, 各平台 repo, `DefaultBranch`, `CIProvider`, `MergeQueue`, `LabelRules`, `ReviewRules` |
| `[single_repo]` | `SingleRepoConfig` | `Platform`, `Repo`, `DefaultBranch`, `HookPath`, `CIProvider` |
| `[telegram]` | `TelegramConfig` | `Enabled`, `Token`, `AdminIDs`, `OperatorIDs`, `ViewerIDs`, `ChatIDs` |
| `[feishu]` | `FeishuConfig` | `Enabled`, `AppID`, `AppSecret`, `WebhookURL`, `VerificationToken`, `EncryptKey` |
| `[discord]` | `DiscordConfig` | `Enabled`, `Token`, `AdminIDs`, `OperatorIDs`, `ViewerIDs`, `ChannelID` |
| `[slack]` | `SlackConfig` | `Enabled`, `Token` (xoxb-), `AppToken` (xapp-), `AdminIDs`, `OperatorIDs`, `ViewerIDs` |
| `[updates]` | `UpdatesConfig` | `Check`, `Interval`, `NotifyOnNew` |
| `[stale]` | `StaleConfig` | `Enabled`, `DaysUntilStale`, `DaysUntilClose`, `StaleLabel`, `ExemptLabels`, `CommentOnStale`, `CommentOnClose` |
| `[reports]` | `ScheduleConfig` | `Enabled`, `Cron`, `PeriodDays` |
| `[worker_pool]` | `WorkerPoolConfig` | `MinWorkers`, `MaxWorkers`, `ScaleUpPct`, `ScaleDownPct`, `CooldownSecs`, `StatsInterval` |
| `[close_reasons]` | `CloseReasonsConfig` | `Reasons` ([]string) |
| `[quiet_hours]` | `QuietHoursConfig` | `Enabled`, `StartTime`, `EndTime`, `Timezone`, `EscalationRole`, `BypassForUrgent` |
| `[feed]` | `FeedConfig` | `Enabled`, `Title`, `MaxItems`, `PublicFeed` |

### 配置加载流程

`config.Load(path)`:
1. 设置各章节默认值（server.Mode="release", merge_queue.RequiredApprovals=1 等）
2. TOML 反序列化覆盖
3. 环境变量覆盖（`ASIKA_GITHUB_TOKEN` 等）
4. 调用 `validate()`: 检查 repo_groups 非空、database.type/path 合法、JWTSecret 非空、spam 配置完整性等
5. `crypto.DecryptTokensInConfig(cfg)` 解密令牌
6. `Store(cfg)` 存入全局 atomic.Value

---

## PRRecord

位置: `common/models/models.go:76`

```go
type PRRecord struct {
    ID             string        `json:"id"`
    RepoGroup      string        `json:"repo_group"`
    Platform       string        `json:"platform"`       // github/gitlab/gitea/forgejo/codeberg
    PRNumber       int           `json:"pr_number"`
    Title          string        `json:"title"`
    Author         string        `json:"author"`
    State          string        `json:"state"`           // open/closed/merged/spam
    Labels         []string      `json:"labels"`
    MergeCommitSHA string        `json:"merge_commit_sha"`
    SpamFlag       bool          `json:"spam_flag"`
    CreatedAt      time.Time     `json:"created_at"`
    UpdatedAt      time.Time     `json:"updated_at"`
    DiffFiles      []string      `json:"diff_files"`
    Events         []PREvent     `json:"events"`
    IsDraft        bool          `json:"is_draft"`
    HasConflict    bool          `json:"has_conflict"`
    IsApproved     bool          `json:"is_approved"`
    HTMLURL        string        `json:"html_url"`
    MergedAt       time.Time     `json:"merged_at"`
    BranchInfo     *PRBranchInfo `json:"branch_info,omitempty"`
    CloseReason    string        `json:"close_reason,omitempty"`
    Body           string        `json:"body,omitempty"`
}
```

### PRBranchInfo

```go
type PRBranchInfo struct {
    BaseBranch          string `json:"base_branch"`
    HeadBranch          string `json:"head_branch"`
    HeadSHA             string `json:"head_sha"`
    MaintainerCanModify bool   `json:"maintainer_can_modify"`
}
```

### PREvent

```go
type PREvent struct {
    Timestamp time.Time `json:"timestamp"`
    Action    string    `json:"action"`    // approved/merged/reopened/closed/etc
    Actor     string    `json:"actor"`
    Detail    string    `json:"detail"`
}
```

---

## User

位置: `common/models/models.go:37`

```go
type User struct {
    Username          string          `json:"username"`
    PasswordHash      string          `json:"password_hash"`
    Role              string          `json:"role"`               // admin/operator/viewer
    CreatedAt         time.Time       `json:"created_at"`
    AllowedRepoGroups []string        `json:"allowed_repo_groups"`
    AllowedRepos      []string        `json:"allowed_repos"`
    Permissions       UserPermissions `json:"permissions"`
}
```

### UserPermissions

```go
type UserPermissions struct {
    CanApprove     bool `json:"can_approve"`
    CanMerge       bool `json:"can_merge"`
    CanClose       bool `json:"can_close"`
    CanReopen      bool `json:"can_reopen"`
    CanSpam        bool `json:"can_spam"`
    CanManageQueue bool `json:"can_manage_queue"`
    CanRevert      bool `json:"can_revert"`
}
```

---

## APIKey

位置: `common/models/models.go:23`

```go
type APIKey struct {
    ID                string          `json:"id"`
    Name              string          `json:"name"`
    KeyHash           string          `json:"key_hash"`    // bcrypt hash of the actual key
    KeyHMAC           string          `json:"key_hmac"`    // HMAC for key verification
    Role              string          `json:"role"`
    CreatedAt         time.Time       `json:"created_at"`
    CreatedBy         string          `json:"created_by"`
    LastUsedAt        time.Time       `json:"last_used_at"`
    AllowedRepoGroups []string        `json:"allowed_repo_groups"`
    AllowedRepos      []string        `json:"allowed_repos"`
    Permissions       UserPermissions `json:"permissions"`
}
```

---

## QueueItem

位置: `common/models/models.go:113`

```go
type QueueItem struct {
    PRID              string        `json:"pr_id"`
    RepoGroup         string        `json:"repo_group"`
    Status            string        `json:"status"`             // queued/validating/approved/merged/failed
    AddedAt           time.Time     `json:"added_at"`
    LastChecked       time.Time     `json:"last_checked"`
    FailureReason     string        `json:"failure_reason,omitempty"`
    Criteria          MergeCriteria `json:"criteria"`
    ScheduleAt        time.Time     `json:"schedule_at,omitempty"`
    ValidationStatus  string        `json:"validation_status,omitempty"`  // pending/passing/failing
    ValidationStarted time.Time     `json:"validation_started,omitempty"`
    ValidationDetail  string        `json:"validation_detail,omitempty"`
    Space             string        `json:"space,omitempty"`
    Priority          int           `json:"priority,omitempty"`
    NotifyOnComplete  bool          `json:"notify_on_complete,omitempty"`
}
```

---

## MergeCriteria

位置: `common/models/models.go:130`

```go
type MergeCriteria struct {
    RequiredApprovals int      `json:"required_approvals"`
    ApprovedBy        []string `json:"approved_by"`
    CIStatus          string   `json:"ci_status"`  // pending/success/failure/unknown
}
```

---

## AuditLog

位置: `common/models/models.go:136`

```go
type AuditLog struct {
    Timestamp time.Time              `json:"timestamp"`
    Level     string                 `json:"level"`
    Message   string                 `json:"message"`
    Context   map[string]interface{} `json:"context,omitempty"`
    Category  string                 `json:"category,omitempty"`
    Actor     string                 `json:"actor,omitempty"`
    RepoGroup string                 `json:"repo_group,omitempty"`
    PRNumber  int                    `json:"pr_number,omitempty"`
    Platform  string                 `json:"platform,omitempty"`
    Action    string                 `json:"action,omitempty"`
    Before    map[string]interface{} `json:"before,omitempty"`
    After     map[string]interface{} `json:"after,omitempty"`
}
```

`Before` 和 `After` 用于记录状态变更操作的 diff（approve, close, reopen, mark_spam 等）。

### 多维索引

审计日志通过 `AppendAuditLogEx` 写入时同时向 `audit_log_index` bucket 写入最多 5 个索引条目，支持按 `actor`、`repo_group`、`action`、`category`、`pr` 五种维度过滤。

---

## SyncRecord

位置: `common/models/models.go:151`

```go
type SyncRecord struct {
    ID             string    `json:"id"`
    PRID           string    `json:"pr_id"`
    RepoGroup      string    `json:"repo_group"`
    SourcePlatform string    `json:"source_platform"`
    TargetPlatform string    `json:"target_platform"`
    Branch         string    `json:"branch"`
    CommitSHA      string    `json:"commit_sha"`
    Status         string    `json:"status"`        // pending/syncing/synced/failed
    ErrorMessage   string    `json:"error_message,omitempty"`
    Timestamp      time.Time `json:"timestamp"`
}
```

---

## WebhookRetry

位置: `common/models/models.go:173`

```go
type WebhookRetry struct {
    ID         string    `json:"id"`
    DeliveryID string    `json:"delivery_id"`
    RepoGroup  string    `json:"repo_group"`
    Platform   string    `json:"platform"`
    Body       []byte    `json:"body"`
    FailCount  int       `json:"fail_count"`
    LastError  string    `json:"last_error"`
    LastFailed time.Time `json:"last_failed"`
    NextRetry  time.Time `json:"next_retry"`
}
```

退避策略: `GetDueWebhookRetries(now)` 查询 `next_retry <= now` 的记录，通过 `FailCount` 指数退避。

---

## SpamAuthor

位置: `common/models/models.go:185`

```go
type SpamAuthor struct {
    Author    string    `json:"author"`
    Platform  string    `json:"platform"`
    FirstSeen time.Time `json:"first_seen"`
    LastSeen  time.Time `json:"last_seen"`
    Count     int       `json:"count"`     // 触发次数
}
```

### SpamConfig

```go
type SpamConfig struct {
    Enabled           bool     `json:"enabled"`
    TimeWindow        string   `json:"time_window"`
    Threshold         int      `json:"threshold"`          // 时间窗内触发次数阈值
    TriggerOnAuthor   bool     `json:"trigger_on_author"`  // 按作者触发
    TriggerOnTitleKw  []string `json:"trigger_on_title_kw"` // 按标题关键词触发
    AutoCleanEnabled  bool     `json:"auto_clean_enabled"`
    AutoCleanInterval string   `json:"auto_clean_interval"`
}
```

---

## NotificationPreferences

位置: `common/models/notification.go:4`

```go
type NotificationPreferences struct {
    Username           string            `json:"username"`
    Enabled            bool              `json:"enabled"`                         // 主开关
    EnabledNotifiers   []string          `json:"enabled_notifiers"`               // 启用的通知器类型
    EventPrefs         map[string]bool   `json:"event_prefs"`                     // event_type → 启用/禁用
    DigestMode         string            `json:"digest_mode"`                     // "realtime" | "hourly" | "daily"
    QuietHoursOverride *QuietHoursConfig `json:"quiet_hours_override,omitempty"`  // 用户级静默时段
}
```

### QuietHoursConfig

```go
type QuietHoursConfig struct {
    Enabled         bool     `json:"enabled"`
    StartTime       string   `json:"start_time"`        // e.g. "22:00"
    EndTime         string   `json:"end_time"`          // e.g. "08:00"
    Timezone        string   `json:"timezone"`          // e.g. "Asia/Shanghai"
    EscalationRole  string   `json:"escalation_role"`   // quiet hours 期间通知的角色: admin/operator
    BypassForUrgent []string `json:"bypass_for_urgent"` // 绕过 quiet hours 的事件类型
}
```

---

## TeamSpace + SpaceMember

位置: `common/models/space.go`

```go
type TeamSpace struct {
    Name        string        `json:"name"`
    Description string        `json:"description"`
    CreatedAt   time.Time     `json:"created_at"`
    CreatedBy   string        `json:"created_by"`
    Members     []SpaceMember `json:"members,omitempty"`
    RepoGroups  []string      `json:"repo_groups"`      // 属于该空间的仓库组名列表
}

type SpaceMember struct {
    Username string    `json:"username"`
    Role     string    `json:"role"`      // "space_admin" | "space_operator" | "space_viewer"
    JoinedAt time.Time `json:"joined_at"`
}
```

### CrossSpaceDep

位置: `daemon/handlers/cross_space.go:18`

```go
type CrossSpaceDep struct {
    SourcePRID      string `json:"source_pr_id"`
    SourceSpace     string `json:"source_space"`
    TargetPRID      string `json:"target_pr_id"`
    TargetSpace     string `json:"target_space"`
    SourceRepoGroup string `json:"source_repo_group"`
    TargetRepoGroup string `json:"target_repo_group"`
    Status          string `json:"status"`
}
```

---

## LabelRule + ReviewRule

位置: `common/models/rules.go`

### LabelRule

```go
type LabelRule struct {
    Pattern     string           `json:"pattern,omitempty"`     // 简单规则: 路径/标题/作者模式
    Label       string           `json:"label"`                 // 要应用的 label
    Color       string           `json:"color,omitempty"`       // label 颜色
    Description string           `json:"description,omitempty"`
    Conditions  []LabelCondition `json:"conditions,omitempty"`  // 复合规则条件
    Logic       string           `json:"logic,omitempty"`       // "and" | "or", 默认 "and"
    Priority    int              `json:"priority,omitempty"`    // 优先级，越高越先评估
    Exclusive   bool             `json:"exclusive,omitempty"`   // 匹配后停止后续规则
}

type LabelCondition struct {
    Pattern string `json:"pattern"`
}
```

### ReviewRule

```go
type ReviewRule struct {
    Pattern   string   `json:"pattern"`             // 文件路径(默认)/title:/author: 前缀
    Reviewers []string `json:"reviewers"`            // 自动分配的审查者列表
    Priority  int      `json:"priority,omitempty"`
}
```

---

## PRStack + IssuePRLink + PRDependency

位置: `common/models/models.go:193-235`

```mermaid
erDiagram
    PRStack ||--o{ StackMember : contains
    PRRecord ||--o{ StackMember : referenced_by
    IssuePRLink ||--|| Issue : links
    IssuePRLink ||--|| PRRecord : links
    PRDependency ||--|| PRRecord : depends_on
    PRDependency ||--|| PRRecord : blocked_by

    PRStack {
        string ID
        string Name
        string State
    }

    StackMember {
        string PRID
        string Platform
        int PRNumber
        string RepoGroup
        int Stage
        string State
    }

    IssuePRLink {
        string IssueID
        string PRID
        string RepoGroup
        string Platform
        string LinkType
    }

    PRDependency {
        string PRID
        string DependsOnPRID
        string DependsOnURL
        string RepoGroup
        string Platform
    }
```

### PRStack

```go
type PRStack struct {
    ID          string        `json:"id"`
    Name        string        `json:"name"`
    Description string        `json:"description"`
    Author      string        `json:"author"`
    State       string        `json:"state"`     // active/merged/abandoned
    Members     []StackMember `json:"members"`
    CreatedAt   time.Time     `json:"created_at"`
    UpdatedAt   time.Time     `json:"updated_at"`
}

type StackMember struct {
    PRID      string `json:"pr_id"`
    Platform  string `json:"platform"`
    PRNumber  int    `json:"pr_number"`
    RepoGroup string `json:"repo_group"`
    Stage     int    `json:"stage"`     // 在栈中的阶段顺序
    State     string `json:"state"`
    HTMLURL   string `json:"html_url"`
}
```

### IssuePRLink

```go
type IssuePRLink struct {
    IssueID   string `json:"issue_id"`
    PRID      string `json:"pr_id"`
    RepoGroup string `json:"repo_group"`
    Platform  string `json:"platform"`
    LinkType  string `json:"link_type"`  // closes/relates/blocked-by
}
```

### PRDependency

```go
type PRDependency struct {
    PRID          string `json:"pr_id"`
    DependsOnPRID string `json:"depends_on_pr_id"`
    DependsOnURL  string `json:"depends_on_url"`
    RepoGroup     string `json:"repo_group"`
    Platform      string `json:"platform"`
}
```

---

## 统计模型

位置: `common/models/stats.go`

```go
type AuthorStats struct {
    Author           string  `json:"author"`
    PRsOpened        int     `json:"prs_opened"`
    PRsMerged        int     `json:"prs_merged"`
    PRsReviewed      int     `json:"prs_reviewed"`
    AvgLeadTimeHrs   float64 `json:"avg_lead_time_hours"`
    AvgReviewTimeHrs float64 `json:"avg_review_time_hours"`
}

type TeamStats struct {
    PeriodDays      int           `json:"period_days"`
    TotalAuthors    int           `json:"total_authors"`
    Authors         []AuthorStats `json:"authors"`
    TopContributors []AuthorStats `json:"top_contributors"`
}

type BottleneckStats struct {
    PeriodDays        int            `json:"period_days"`
    ReopenedPRs       []BottleneckPR `json:"reopened_prs"`
    LongReviewPRs     []BottleneckPR `json:"long_review_prs"`
    StalePRs          []BottleneckPR `json:"stale_prs"`
    FrequentRejectPRs []BottleneckPR `json:"frequent_reject_prs"`
    AvgLeadTimeHrs    float64        `json:"avg_lead_time_hours"`
    P90LeadTimeHrs    float64        `json:"p90_lead_time_hours"`
    P95LeadTimeHrs    float64        `json:"p95_lead_time_hours"`
}

type BottleneckPR struct {
    PRID        string  `json:"pr_id"`
    Title       string  `json:"title"`
    Author      string  `json:"author"`
    RepoGroup   string  `json:"repo_group"`
    LeadTimeHrs float64 `json:"lead_time_hours"`
    ReopenCount int     `json:"reopen_count,omitempty"`
    RejectCount int     `json:"reject_count,omitempty"`
    AgeDays     float64 `json:"age_days,omitempty"`
}
```

---

## 数据关系总览

```mermaid
erDiagram
    Config ||--o{ RepoGroupConfig : contains
    RepoGroupConfig ||--o{ PRRecord : has
    PRRecord ||--o{ PREvent : records
    PRRecord ||--o{ QueueItem : queued_as
    QueueItem ||--|| MergeCriteria : has

    User ||--o{ NotificationPreferences : configures
    TeamSpace ||--o{ SpaceMember : has
    TeamSpace ||--o{ RepoGroupConfig : scopes

    PRRecord ||--o{ AuditLog : audited
    PRRecord ||--o{ SyncRecord : synced
    PRRecord ||--o{ IssuePRLink : linked_to_issue
    PRRecord ||--o{ PRDependency : depends_on
    PRRecord ||--o{ PRStack : stacked_in
    PRRecord ||--o{ SpamAuthor : flagged_as

    LabelRule ||--|| RepoGroupConfig : configured_in
    ReviewRule ||--|| RepoGroupConfig : configured_in
```

### PRRecord 的删除性级联

| 关联数据 | 删除策略 |
|----------|----------|
| `PREvent` (PR 事件) | 随 PRRecord 嵌入存储，一起删除 |
| `QueueItem` | 随 PRRecord 同时删除 |
| `AuditLog` | 保留审计记录，不级联删除 |
| `SyncRecord` | 保留历史记录 |
| `IssuePRLink` | 通过 API 单独清理 |
| `PRDependency` | 通过 API 单独清理 |
| `PRStack.Members` | 成员引用，Stack 本身保留 |
