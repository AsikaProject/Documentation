# 数据模型与配置结构

本文档描述 Asika 系统中所有核心数据模型、配置结构及其关系。模型定义在 `common/models/` 包下，配置映射位于 `common/models/config.go`。

---

## 1. Config 配置模型

顶层 `Config` 结构体是完整 TOML 配置文件的 Go 映射，定义在 `common/models/models.go:244`。它聚合了 20+ 个配置子结构，覆盖服务器、数据库、认证、通知、平台令牌等全部维度。

```go
type Config struct {
    Server         ServerConfig       `toml:"server"`
    Database       DatabaseConfig     `toml:"database"`
    Auth           AuthConfig         `toml:"auth"`
    Notify         []NotifyConfig     `toml:"notify"`         // 数组式通知器定义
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

```mermaid
graph TD
    Config --> ServerConfig
    Config --> DatabaseConfig
    Config --> AuthConfig
    Config --> EventsConfig
    Config --> GitConfig
    Config --> TokensConfig
    Config --> SpamConfig
    Config --> MergeQueueConfig
    Config --> RepoGroupConfig
    Config --> SingleRepoConfig
    Config --> TelegramConfig
    Config --> FeishuConfig
    Config --> DiscordConfig
    Config --> SlackConfig
    Config --> UpdatesConfig
    Config --> StaleConfig
    Config --> ScheduleConfig
    Config --> WorkerPoolConfig
    Config --> CloseReasonsConfig
    Config --> QuietHoursConfig
    Config --> FeedConfig
    Config --> NotifyConfig
    Config --> LabelRule
    Config --> ReviewRule

    TokensConfig --> GerritAuth
    RepoGroupConfig --> MergeQueueConfig
    RepoGroupConfig --> LabelRule
    RepoGroupConfig --> ReviewRule
```

### 1.1 ServerConfig — 服务器配置

定义在 `common/models/config.go:4`。控制 HTTP 服务器行为、CORS、限流、超时和性能调优。

```go
type ServerConfig struct {
    Listen                 string   `toml:"listen"`               // 监听地址，默认 ":8080"
    Mode                   string   `toml:"mode"`                 // "release" | "debug" | "test"
    MinProcs               int      `toml:"min_procs"`            // 最小 Go 运行时 P 数
    MaxProcs               int      `toml:"max_procs"`            // 最大 Go 运行时 P 数
    EnableWebUpdate        bool     `toml:"enable_web_update"`    // 允许通过 WebUI 更新配置
    EnablePprof            bool     `toml:"enable_pprof"`         // 暴露 pprof 调试端点
    CORSOrigins            []string `toml:"cors_origins"`         // 允许的 CORS 源
    RateLimitEnabled       bool     `toml:"rate_limit_enabled"`   // 启用请求限流
    RateLimitRPS           int      `toml:"rate_limit_rps"`       // 每秒允许的请求数
    RateLimitBurst         int      `toml:"rate_limit_burst"`     // 突发请求容量
    ReadTimeoutSeconds     int      `toml:"read_timeout_seconds"` // 读超时，默认 30
    WriteTimeoutSeconds    int      `toml:"write_timeout_seconds"`// 写超时，默认 60
    ShutdownTimeoutSeconds int      `toml:"shutdown_timeout_seconds"` // 优雅关闭等待秒数
    MetricsLogInterval     string   `toml:"metrics_log_interval"` // 指标日志输出间隔，如 "5m"
}
```

核心说明：
- **Listen**: HTTP 服务监听地址。使用 `:8080` 时监听所有接口。支持 Unix Socket（如 `/tmp/asika.sock`）。
- **RateLimit**: 基于令牌桶算法。`RateLimitRPS` 控制稳定速率，`RateLimitBurst` 控制短时突发上限。
- **MetricsLogInterval**: 周期性输出 Go 运行时指标（goroutine 数、GC 统计、内存用量）到日志。

### 1.2 DatabaseConfig — 数据库配置

```go
type DatabaseConfig struct {
    Type string `toml:"type"` // "bbolt"（默认）| "mongo"
    Path string `toml:"path"` // bbolt: .db 文件路径；mongo: 连接字符串
    Name string `toml:"name"` // mongo: 数据库名
}
```

两种存储引擎：
- **bbolt**: 嵌入式 KV 存储，无需外部依赖，适合单机部署。`Path` 为 `.db` 文件的绝对路径。
- **mongo**: 远程 MongoDB。`Path` 是完整连接字符串（如 `mongodb://user:pass@localhost:27017`），`Name` 是数据库名。

### 1.3 AuthConfig — 认证配置

```go
type AuthConfig struct {
    JWTSecret          string `toml:"jwt_secret"`           // JWT 签名密钥
    TokenExpiry        string `toml:"token_expiry"`         // Token 有效期，默认 "24h"
    FingerprintSecret  string `toml:"fingerprint_secret"`   // 设备指纹签名密钥
    FingerprintEnabled bool   `toml:"fingerprint_enabled"`  // 启用设备指纹
    FingerprintExpiry  string `toml:"fingerprint_expiry"`   // 指纹有效期，默认 "720h"
}
```

`JWTSecret` 是系统必填项。`FingerprintSecret` 用于绑定用户登录的设备指纹——当用户从新设备登录时需要额外验证，这是防御会话劫持的重要机制。

### 1.4 TokensConfig — 平台令牌配置

```go
type TokensConfig struct {
    GitHub    string     `toml:"github"`     // GitHub Personal Access Token
    GitLab    string     `toml:"gitlab"`     // GitLab Personal Access Token
    Gitea     string     `toml:"gitea"`      // Gitea 访问令牌
    Forgejo   string     `toml:"forgejo"`    // Forgejo 访问令牌
    Codeberg  string     `toml:"codeberg"`   // Codeberg 访问令牌
    Bitbucket string     `toml:"bitbucket"`  // Bitbucket App Password
    Gerrit    GerritAuth `toml:"gerrit"`     // Gerrit HTTP Basic Auth
}

type GerritAuth struct {
    URL      string `toml:"url"`      // Gerrit 实例 URL
    Username string `toml:"username"` // HTTP Basic Auth 用户名
    Password string `toml:"password"` // HTTP Basic Auth 密码
}
```

令牌在内存中会通过 `crypto.DecryptTokensInConfig(cfg)` 解密。存储在数据库时为加密状态。令牌是整个系统的运营基础——每个平台客户端都需要对应的令牌进行 API 调用。

### 1.5 EventsConfig — 事件配置

```go
type EventsConfig struct {
    Mode                 string `toml:"mode"`                   // "webhook" | "polling" | "both"
    WebhookSecret        string `toml:"webhook_secret"`         // Webhook 签名密钥
    PollingInterval      string `toml:"polling_interval"`       // 轮询间隔，默认 "30s"
    HealthCheckInterval  string `toml:"health_check_interval"`  // 健康检查间隔，默认 "5m"
    HealthCheckThreshold string `toml:"health_check_threshold"` // 健康检查失败阈值，默认 "15m"
}
```

事件系统是 PR 状态变更的主要入口：
- **webhook 模式**: 平台推送事件到 `/api/v1/webhooks` 端点，系统实时响应。
- **polling 模式**: 系统定时轮询平台 API，对比 PR 状态变化。
- **both 模式**: 两者同时工作，webhook 处理实时事件，polling 兜底补漏。

### 1.6 GitConfig — Git 操作配置

```go
type GitConfig struct {
    WorkDir       string `toml:"workdir"`         // Git 操作工作目录
    RepoClonePath string `toml:"repo_clone_path"` // 持久化克隆路径(可选)
}
```

`WorkDir` 是 git clone/branch/fetch 等操作的临时目录。`RepoClonePath` 如果配置为非空字符串，系统会复用该目录进行增量 fetch（而非每次 clone 新仓库），这对跨平台同步场景尤其重要，避免每次同步时全量克隆。

### 1.7 RepoGroupConfig — 仓库组配置

```go
type RepoGroupConfig struct {
    Name           string           `toml:"name"`            // 仓库组名称，唯一标识
    Mode           string           `toml:"mode"`            // "mirror" | "single"
    MirrorPlatform string           `toml:"mirror_platform"` // 镜像模式下的源平台
    GitHub         string           `toml:"github"`          // GitHub 仓库路径 "owner/repo"
    GitLab         string           `toml:"gitlab"`          // GitLab 项目路径
    Gitea          string           `toml:"gitea"`           // Gitea 仓库路径
    Forgejo        string           `toml:"forgejo"`         // Forgejo 仓库路径
    Codeberg       string           `toml:"codeberg"`        // Codeberg 仓库路径
    Bitbucket      string           `toml:"bitbucket"`       // Bitbucket 仓库路径
    Gerrit         string           `toml:"gerrit"`          // Gerrit 项目名
    DefaultBranch  string           `toml:"default_branch"`  // 默认分支名
    BranchSync     string           `toml:"branch_sync"`     // 分支同步策略
    SyncTags       bool             `toml:"sync_tags"`       // 是否同步标签
    SyncPRState    bool             `toml:"sync_pr_state"`   // 是否同步 PR 状态
    HookPath       string           `toml:"hookpath"`        // Webhook 端点路径
    CIProvider     string           `toml:"ci_provider"`     // CI 提供商标识
    MergeQueue     MergeQueueConfig `toml:"merge_queue"`     // 合并队列配置
    LabelRules     []LabelRule      `toml:"label_rules"`     // 专属标签规则
    ReviewRules    []ReviewRule     `toml:"review_rules"`    // 专属审查规则
}
```

`RepoGroupConfig` 是系统最核心的配置结构，它将分布在多个平台的同一仓库关联起来。例如一个仓库组名为 "asika"，可以同时在 `GitHub`、`GitLab`、`Gitea` 三个平台有对应的仓库。`Mode` 为 `"mirror"` 时系统会自动在平台间同步 PR，`"single"` 时只管理单一平台。

### 1.8 SingleRepoConfig — 单仓库配置

```go
type SingleRepoConfig struct {
    Platform      string `toml:"platform"`       // "github" | "gitlab" | "gitea" | "forgejo" | "codeberg"
    Repo          string `toml:"repo"`           // 仓库路径
    DefaultBranch string `toml:"default_branch"` // 默认分支
    HookPath      string `toml:"hookpath"`       // Webhook 路径
    CIProvider    string `toml:"ci_provider"`    // CI 提供商
}
```

`SingleRepoConfig` 是非镜像模式的简化配置。当只管理单个平台的一个仓库时，不需要 `RepoGroupConfig` 的多平台映射复杂性。系统通过 `config.GetRepoGroups(cfg)` 统一返回 `[]models.RepoGroup`，将单仓库也包装为 RepoGroup 进行处理。

### 1.9 NotifyConfig — 通知器配置

```go
type NotifyConfig struct {
    Type   string                 `toml:"type"`   // "telegram" | "feishu" | "discord" | "slack" | "webhook"
    Config map[string]interface{} `toml:"config"` // 通知器专属配置
}
```

`NotifyConfig` 是一个数组式配置（`[[notify]]`），每个元素定义一个通知器实例。`Config` 是泛型 map，不同通知器类型有不同的配置字段。这种设计使系统可以同时运行多种类型的通知器，也支持同一类型多实例（如两个 Telegram 机器人分别通知不同频道）。

### 1.10 SpamConfig — 垃圾检测配置

```go
type SpamConfig struct {
    Enabled           bool     `json:"enabled" toml:"enabled"`
    TimeWindow        string   `json:"time_window" toml:"time_window"`                 // 时间窗口，默认 "5m"
    Threshold         int      `json:"threshold" toml:"threshold"`                     // 时间窗内触发阈值
    TriggerOnAuthor   bool     `json:"trigger_on_author" toml:"trigger_on_author"`     // 按作者 IP/ID 触发
    TriggerOnTitleKw  []string `json:"trigger_on_title_kw" toml:"trigger_on_title_kw"` // 按标题关键词触发
    AutoCleanEnabled  bool     `json:"auto_clean_enabled" toml:"auto_clean_enabled"`   // 自动清理垃圾 PR
    AutoCleanInterval string   `json:"auto_clean_interval" toml:"auto_clean_interval"` // 自动清理间隔
}
```

垃圾检测使用滑动窗口算法：统计 `TimeWindow` 内每个 `SpamAuthor` 的触发次数，超过 `Threshold` 则标记为垃圾 PR。

### 1.11 MergeQueueConfig — 合并队列配置

```go
type MergeQueueConfig struct {
    RequiredApprovals int      `json:"required_approvals" toml:"required_approvals"` // 所需审批数，默认 1
    CICheckRequired   bool     `json:"ci_check_required" toml:"ci_check_required"`   // 是否需要 CI 通过
    CoreContributors  []string `json:"core_contributors" toml:"core_contributors"`   // 核心贡献者（免队列直接合并）
    CIProvider        string   `json:"ci_provider" toml:"ci_provider"`               // CI 提供商标识
    FastForwardOnly   bool     `json:"fast_forward_only" toml:"fast_forward_only"`   // 仅允许 fast-forward 合并
    Expression        string   `json:"expression" toml:"expression"`                 // 自定义合并条件表达式
}
```

每个 `RepoGroupConfig` 中都可以嵌套一个 `MergeQueueConfig`。`Expression` 支持自定义条件语法，如 `"approvals >= 2 AND ci == success AND not draft"`。

### 1.12 WorkerPoolConfig — 工作池配置

```go
type WorkerPoolConfig struct {
    MinWorkers    int    `toml:"min_workers" json:"min_workers"`       // 最小 Worker 数，默认 2
    MaxWorkers    int    `toml:"max_workers" json:"max_workers"`       // 最大 Worker 数，默认 10
    ScaleUpPct    int    `toml:"scale_up_pct" json:"scale_up_pct"`     // 扩容阈值(队列深度百分比)，默认 70
    ScaleDownPct  int    `toml:"scale_down_pct" json:"scale_down_pct"` // 缩容阈值，默认 30
    CooldownSecs  int    `toml:"cooldown_secs" json:"cooldown_secs"`   // 扩缩容冷却时间(秒)，默认 30
    StatsInterval string `toml:"stats_interval" json:"stats_interval"` // 统计输出间隔，默认 "30s"
}
```

Worker 池是合并队列的并发执行引擎。`ScaleUpPct` 含义：当队列中的待办项占最大容量的百分比超过此值时，系统会启动更多 Worker。`CooldownSecs` 防止 Worker 数量在短时间内剧烈抖动。

### 1.13 StaleConfig — 陈旧 PR 管理

```go
type StaleConfig struct {
    Enabled          bool     `toml:"enabled" json:"enabled"`
    CheckInterval    string   `toml:"check_interval" json:"check_interval"`     // 检查间隔，默认 "1h"
    DaysUntilStale   int      `toml:"days_until_stale" json:"days_until_stale"` // 多少天后标记为 stale
    DaysUntilClose   int      `toml:"days_until_close" json:"days_until_close"` // stale 后再过多少天关闭
    StaleLabel       string   `toml:"stale_label" json:"stale_label"`           // stale 标签名，默认 "stale"
    ExemptLabels     []string `toml:"exempt_labels" json:"exempt_labels"`       // 豁免标签列表
    NotifyOnStale    bool     `toml:"notify_on_stale" json:"notify_on_stale"`   // stale 时发送通知
    CommentOnStale   string   `toml:"comment_on_stale" json:"comment_on_stale"` // stale 评论内容
    CommentOnClose   string   `toml:"comment_on_close" json:"comment_on_close"` // 关闭评论内容
    RemoveOnActivity bool     `toml:"remove_stale_on_activity" json:"remove_stale_on_activity"` // 有活动时自动移除 stale
    SkipDraftPRs     bool     `toml:"skip_draft_prs" json:"skip_draft_prs"`     // 跳过草稿 PR
}
```

Stale PR 管理流程：
1. 定时器（`CheckInterval`）触发扫描
2. 检测 `UpdatedAt` 超过 `DaysUntilStale` 天的 open PR
3. 添加 `StaleLabel` 标签，可选发送通知
4. 再经过 `DaysUntilClose` 天后仍未活动则自动关闭
5. 如果 PR 有 `ExemptLabels` 中的任一标签则跳过

### 1.14 UpdatesConfig — 自我更新配置

```go
type UpdatesConfig struct {
    Check       bool   `toml:"check" json:"check"`
    Interval    string `toml:"interval" json:"interval"`         // 检查间隔，默认 "24h"
    NotifyOnNew bool   `toml:"notify_on_new" json:"notify_on_new"` // 有新版本时通知管理员
}
```

系统定期检查 GitHub Release 页面是否有新版本。

### 1.15 ScheduleConfig — 报告调度配置

```go
type ScheduleConfig struct {
    Enabled    bool   `toml:"enabled" json:"enabled"`
    Cron       string `toml:"cron" json:"cron"`               // Cron 表达式，如 "0 9 * * 1"
    PeriodDays int    `toml:"period_days" json:"period_days"` // 统计周期(天)
}
```

用于自动生成和发送团队报告。`Cron` 使用标准 5 字段 Cron 表达式。`PeriodDays` 决定统计的时间窗口。

### 1.16 FeedConfig — RSS Feed 配置

```go
type FeedConfig struct {
    Enabled    bool   `json:"enabled" toml:"enabled"`
    Title      string `json:"title" toml:"title"`           // Feed 标题
    MaxItems   int    `json:"max_items" toml:"max_items"`   // 最大条目数
    PublicFeed bool   `json:"public_feed" toml:"public_feed"` // 是否公开
}
```

RSS Feed 对外暴露 PR 的公开状态变更，通过 `GET /api/v1/feed` 端点访问。

### 1.17 CloseReasonsConfig — 关闭原因配置

```go
type CloseReasonsConfig struct {
    Reasons []string `json:"reasons" toml:"reasons"`
}
```

每个关闭原因自动映射为同名标签。例如配置 `["duplicate", "wontfix", "works-as-intended"]`，关闭 PR 时这些原因会作为标签附加。

### 1.18 QuietHoursConfig — 静默时段配置

```go
type QuietHoursConfig struct {
    Enabled         bool     `toml:"enabled" json:"enabled"`
    StartTime       string   `toml:"start_time" json:"start_time"`               // 开始时间 "22:00"
    EndTime         string   `toml:"end_time" json:"end_time"`                   // 结束时间 "08:00"
    Timezone        string   `toml:"timezone" json:"timezone"`                   // 时区 "Asia/Shanghai"
    EscalationRole  string   `toml:"escalation_role" json:"escalation_role"`     // 升级通知角色
    BypassForUrgent []string `toml:"bypass_for_urgent" json:"bypass_for_urgent"` // 紧急事件类型白名单
}
```

静默时段内系统不会发送通知，但 `EscalationRole` 指定的角色不受限。`BypassForUrgent` 列表中的事件类型始终推送。

### 1.19 TelegramConfig — Telegram 机器人配置

```go
type TelegramConfig struct {
    Enabled     bool     `toml:"enabled" json:"enabled"`
    Token       string   `toml:"token" json:"token"`               // Bot Token
    AdminIDs    []int64  `toml:"admin_ids" json:"admin_ids"`       // 管理员 Telegram ID
    OperatorIDs []int64  `toml:"operator_ids" json:"operator_ids"` // 操作员 Telegram ID
    ViewerIDs   []int64  `toml:"viewer_ids" json:"viewer_ids"`     // 观察者 Telegram ID
    ChatIDs     []string `toml:"chat_ids" json:"chat_ids"`         // 通知目标群组/频道 ID
}
```

### 1.20 FeishuConfig — 飞书/Feishu 机器人配置

```go
type FeishuConfig struct {
    Enabled           bool     `toml:"enabled" json:"enabled"`
    AppID             string   `toml:"app_id" json:"app_id"`
    AppSecret         string   `toml:"app_secret" json:"app_secret"`
    WebhookURL        string   `toml:"webhook_url" json:"webhook_url"`
    VerificationToken string   `toml:"verification_token" json:"verification_token"`
    EncryptKey        string   `toml:"encrypt_key" json:"encrypt_key"`
    AdminIDs          []string `toml:"admin_ids" json:"admin_ids"`
    OperatorIDs       []string `toml:"operator_ids" json:"operator_ids"`
    ViewerIDs         []string `toml:"viewer_ids" json:"viewer_ids"`
}
```

飞书支持两种接入模式：Webhook URL（简单推送）和 Bot API（完整交互）。`VerificationToken` 和 `EncryptKey` 用于验证飞书事件推送的合法性。

### 1.21 DiscordConfig — Discord 机器人配置

```go
type DiscordConfig struct {
    Enabled     bool     `toml:"enabled" json:"enabled"`
    Token       string   `toml:"token" json:"token"`
    AdminIDs    []string `toml:"admin_ids" json:"admin_ids"`
    OperatorIDs []string `toml:"operator_ids" json:"operator_ids"`
    ViewerIDs   []string `toml:"viewer_ids" json:"viewer_ids"`
    ChannelID   string   `toml:"channel_id" json:"channel_id"`
}
```

### 1.22 SlackConfig — Slack 机器人配置

```go
type SlackConfig struct {
    Enabled     bool     `toml:"enabled" json:"enabled"`
    Token       string   `toml:"token" json:"token"`         // Bot User OAuth Token (xoxb-...)
    AppToken    string   `toml:"app_token" json:"app_token"` // App-Level Token (xapp-...) 用于 Socket Mode
    AdminIDs    []string `toml:"admin_ids" json:"admin_ids"`
    OperatorIDs []string `toml:"operator_ids" json:"operator_ids"`
    ViewerIDs   []string `toml:"viewer_ids" json:"viewer_ids"`
}
```

Slack Socket Mode 需要使用 `AppToken`（前缀 `xapp-`）建立 WebSocket 连接，`Token`（前缀 `xoxb-`）用于 API 调用。

### 配置加载流程

```mermaid
sequenceDiagram
    participant F as TOML 文件
    participant L as config.Load()
    participant D as 默认值
    participant E as 环境变量
    participant V as validate()
    participant C as crypto.Decrypt
    participant S as Store(global)

    L->>D: 设置默认值
    L->>F: 读取 TOML
    F-->>L: 反序列化到 Config
    L->>E: 环境变量覆盖
    E-->>L: ASIKA_* 前缀变量
    L->>V: 调用 validate()
    V-->>L: 通过/失败
    L->>C: 解密 Tokens
    C-->>L: 解密后令牌
    L->>S: 存入 atomic.Value
```

---

## 2. 核心领域模型

核心领域模型是贯穿整个系统的数据骨架，定义了 PR、用户、API 密钥、队列项等核心实体的数据结构。

### 2.1 PRRecord — Pull Request 记录

定义在 `common/models/models.go:76`。是系统中最重要的实体，代表一条 PR/MR/Change 记录的完整快照。

```go
type PRRecord struct {
    ID             string        `json:"id"`              // 平台唯一 ID（字符串化）
    RepoGroup      string        `json:"repo_group"`      // 所属仓库组名
    Platform       string        `json:"platform"`        // 来源平台: github/gitlab/gitea/forgejo/codeberg/bitbucket/gerrit
    PRNumber       int           `json:"pr_number"`       // PR 编号（在平台仓库内唯一）
    Title          string        `json:"title"`           // PR 标题
    Author         string        `json:"author"`          // 创建者用户名
    State          string        `json:"state"`           // open/closed/merged
    Labels         []string      `json:"labels"`          // 标签列表
    MergeCommitSHA string        `json:"merge_commit_sha"`// 合并后的 commit SHA
    SpamFlag       bool          `json:"spam_flag"`       // 是否被标记为垃圾
    CreatedAt      time.Time     `json:"created_at"`      // 创建时间
    UpdatedAt      time.Time     `json:"updated_at"`      // 最后更新时间
    DiffFiles      []string      `json:"diff_files"`      // 变更文件列表
    Events         []PREvent     `json:"events"`          // 事件日志
    IsDraft        bool          `json:"is_draft"`        // 是否草稿
    HasConflict    bool          `json:"has_conflict"`    // 是否存在合并冲突
    IsApproved     bool          `json:"is_approved"`     // 是否已批准
    HTMLURL        string        `json:"html_url"`        // PR 页面 URL
    MergedAt       time.Time     `json:"merged_at"`       // 合并时间
    BranchInfo     *PRBranchInfo `json:"branch_info,omitempty"` // 分支信息
    CloseReason    string        `json:"close_reason,omitempty"` // 关闭原因
    Body           string        `json:"body,omitempty"`   // PR 描述正文
}
```

```mermaid
erDiagram
    PRRecord {
        string ID PK
        string RepoGroup FK
        string Platform
        int PRNumber
        string Title
        string Author
        string State "open|closed|merged"
        string[] Labels
        string MergeCommitSHA
        bool SpamFlag
        datetime CreatedAt
        datetime UpdatedAt
        string[] DiffFiles
        bool IsDraft
        bool HasConflict
        bool IsApproved
        string HTMLURL
        string Body
    }

    PRRecord ||--o{ PREvent : contains
    PRRecord ||--o{ QueueItem : maps_to
    PRRecord ||--o{ AuditLog : audited_by
    PRRecord ||--o{ SyncRecord : synced_via
    PRRecord ||--o{ PRDependency : depends_on
    PRRecord ||--o{ IssuePRLink : linked_to
    PRRecord ||--o{ StackMember : member_of
    PRRecord ||--|| PRBranchInfo : has
```

#### PRBranchInfo

```go
type PRBranchInfo struct {
    BaseBranch          string `json:"base_branch"`           // 目标分支
    HeadBranch          string `json:"head_branch"`           // 源分支
    HeadSHA             string `json:"head_sha"`              // 源分支最新 commit SHA
    MaintainerCanModify bool   `json:"maintainer_can_modify"`// 维护者能否修改
}
```

`MaintainerCanModify` 在跨平台同步和 rebase 操作中使用。GitHub 通过 `pr.MaintainerCanModify` 直接获取，GitLab 通过 `mr.AllowMaintainerToPush`，Gitea 默认设为 `true`。

#### PREvent

事件日志结构体。每个 PREvent 记录 PR 生命周期中的一个里程碑事件，存储在 `PRRecord.Events` 数组中。

```go
type PREvent struct {
    Timestamp time.Time `json:"timestamp"` // 事件发生时间
    Action    string    `json:"action"`    // approved/merged/reopened/closed/labeled/unlabeled/etc
    Actor     string    `json:"actor"`     // 操作者用户名
    Detail    string    `json:"detail"`    // 额外详情（如变更前后的标签列表）
}
```

### 2.2 User — 用户模型

定义在 `common/models/models.go:37`。

```go
type User struct {
    Username          string          `json:"username"`            // 登录名
    PasswordHash      string          `json:"password_hash"`       // bcrypt 哈希
    Role              string          `json:"role"`                // admin/operator/viewer
    CreatedAt         time.Time       `json:"created_at"`          // 创建时间
    AllowedRepoGroups []string        `json:"allowed_repo_groups"` // 可访问的仓库组
    AllowedRepos      []string        `json:"allowed_repos"`       // 可访问的单个仓库
    Permissions       UserPermissions `json:"permissions"`         // 细粒度权限
}
```

#### UserPermissions

```go
type UserPermissions struct {
    CanApprove     bool `json:"can_approve"`      // 能否审批
    CanMerge       bool `json:"can_merge"`        // 能否合并
    CanClose       bool `json:"can_close"`        // 能否关闭
    CanReopen      bool `json:"can_reopen"`        // 能否重新打开
    CanSpam        bool `json:"can_spam"`          // 能否标记垃圾
    CanManageQueue bool `json:"can_manage_queue"`  // 能否管理合并队列
    CanRevert      bool `json:"can_revert"`        // 能否回滚
}
```

### 2.3 APIKey — API 密钥模型

定义在 `common/models/models.go:23`。

```go
type APIKey struct {
    ID                string          `json:"id"`                  // 唯一 ID（UUID）
    Name              string          `json:"name"`                // 密钥名称（便于识别）
    KeyHash           string          `json:"key_hash"`            // bcrypt 哈希
    KeyHMAC           string          `json:"key_hmac"`            // HMAC 验证值
    Role              string          `json:"role"`                // admin/operator/viewer
    CreatedAt         time.Time       `json:"created_at"`
    CreatedBy         string          `json:"created_by"`          // 创建者用户名
    LastUsedAt        time.Time       `json:"last_used_at"`        // 最后使用时间
    AllowedRepoGroups []string        `json:"allowed_repo_groups"`
    AllowedRepos      []string        `json:"allowed_repos"`
    Permissions       UserPermissions `json:"permissions"`
}
```

API 密钥有两个哈希字段：
- **KeyHash**: bcrypt 哈希，用于存储时验证（不可逆，即使数据库泄露也无法还原原始密钥）
- **KeyHMAC**: HMAC 值，用于请求签名验证（支持快速比较）

### 2.4 QueueItem — 合并队列项

定义在 `common/models/models.go:113`。

```go
type QueueItem struct {
    PRID              string        `json:"pr_id"`                        // 关联 PRRecord 的 ID
    RepoGroup         string        `json:"repo_group"`                   // 所属仓库组
    Status            string        `json:"status"`                       // waiting/checking/merging/done/failed
    AddedAt           time.Time     `json:"added_at"`                     // 入队时间
    LastChecked       time.Time     `json:"last_checked"`                 // 最后检查时间
    FailureReason     string        `json:"failure_reason,omitempty"`     // 失败原因
    Criteria          MergeCriteria `json:"criteria"`                     // 合并条件
    ScheduleAt        time.Time     `json:"schedule_at,omitempty"`        // 定时合并时间
    ValidationStatus  string        `json:"validation_status,omitempty"`  // pending/passing/failing
    ValidationStarted time.Time     `json:"validation_started,omitempty"` // 验证开始时间
    ValidationDetail  string        `json:"validation_detail,omitempty"`  // 验证详情
    Space             string        `json:"space,omitempty"`              // 所属空间
    Priority          int           `json:"priority,omitempty"`           // 优先级（越高越前）
    NotifyOnComplete  bool          `json:"notify_on_complete,omitempty"` // 完成时通知
}
```

队列状态机：

```mermaid
stateDiagram-v2
    [*] --> waiting: 入队
    waiting --> checking: 开始验证
    checking --> merging: 条件满足
    checking --> waiting: 条件不满足(重试)
    checking --> failed: 超过重试次数
    merging --> done: 合并成功
    merging --> failed: 合并失败
    done --> [*]
    failed --> waiting: 手动重试
```

### 2.5 MergeCriteria — 合并条件

定义在 `common/models/models.go:130`。

```go
type MergeCriteria struct {
    RequiredApprovals int      `json:"required_approvals"` // 所需审批数量
    ApprovedBy        []string `json:"approved_by"`         // 已审批的用户列表
    CIStatus          string   `json:"ci_status"`           // pending/success/failure/unknown
}
```

`MergeCriteria` 是 `QueueItem` 的核心条件判断部分。Worker 在处理队列时会轮询检查：审批是否达到要求、CI 是否通过。此外队列还会检查更复杂的条件（冲突检测、Fast-Forward 限制等）。

---

## 3. 审计与同步模型

### 3.1 AuditLog — 审计日志

定义在 `common/models/models.go:136`。

```go
type AuditLog struct {
    Timestamp time.Time              `json:"timestamp"`               // 审计时间
    Level     string                 `json:"level"`                   // info/warn/error
    Message   string                 `json:"message"`                 // 日志消息
    Context   map[string]interface{} `json:"context,omitempty"`       // 上下文（任意键值）
    Category  string                 `json:"category,omitempty"`      // 分类: config/auth/pr/system
    Actor     string                 `json:"actor,omitempty"`         // 操作者
    RepoGroup string                 `json:"repo_group,omitempty"`    // 关联仓库组
    PRNumber  int                    `json:"pr_number,omitempty"`     // 关联 PR 编号
    Platform  string                 `json:"platform,omitempty"`      // 关联平台
    Action    string                 `json:"action,omitempty"`        // 操作类型
    Before    map[string]interface{} `json:"before,omitempty"`        // 操作前状态（diff 对比用）
    After     map[string]interface{} `json:"after,omitempty"`         // 操作后状态
}
```

审计日志是整个系统的操作记录手册——每一次审批、关闭、重新打开、标记垃圾、配置变更都会被记录。`Before` 和 `After` 两个 map 字段特别重要，它们记录操作前后的状态变化，例如 `ApprovePR` 操作会记录 `Before: {is_approved: false}`, `After: {is_approved: true}`。

审计日志的多维索引机制：

```mermaid
graph LR
    AuditLog --> actor_idx[actor 索引]
    AuditLog --> repo_idx[repo_group 索引]
    AuditLog --> action_idx[action 索引]
    AuditLog --> category_idx[category 索引]
    AuditLog --> pr_idx[pr 索引]
```

`AppendAuditLogEx` 写入日志时同时向 5 个索引 bucket 写入条目，使管理界面的审计查询可以在毫秒级完成过滤。

### 3.2 SyncRecord — 同步记录

定义在 `common/models/models.go:151`。

```go
type SyncRecord struct {
    ID             string    `json:"id"`                          // 同步记录 ID
    PRID           string    `json:"pr_id"`                       // 源平台 PR ID
    RepoGroup      string    `json:"repo_group"`                  // 仓库组
    SourcePlatform string    `json:"source_platform"`             // 源平台
    TargetPlatform string    `json:"target_platform"`             // 目标平台
    Branch         string    `json:"branch"`                      // 同步的分支名
    CommitSHA      string    `json:"commit_sha"`                  // 同步的 commit SHA
    Status         string    `json:"status"`                      // pending/syncing/synced/failed
    ErrorMessage   string    `json:"error_message,omitempty"`     // 失败时的错误信息
    Timestamp      time.Time `json:"timestamp"`                   // 同步时间
}
```

跨平台同步流程示例：

```mermaid
sequenceDiagram
    participant S as Source (GitHub)
    participant C as 同步器
    participant T as Target (GitLab)

    Note over C: 创建 SyncRecord (status=pending)
    C->>S: 获取 PR 数据
    S-->>C: PRRecord
    C->>S: Clone/Branch
    C->>T: Push Branch
    C->>T: Create Merge Request
    T-->>C: MR Created
    Note over C: 更新 SyncRecord (status=synced)
    Note over C: 创建 AuditLog 条目
```

---

## 4. Webhook 与 Spam 模型

### 4.1 WebhookRetry — Webhook 重试

定义在 `common/models/models.go:173`。

```go
type WebhookRetry struct {
    ID         string    `json:"id"`          // 记录 ID
    DeliveryID string    `json:"delivery_id"` // 平台 webhook delivery ID
    RepoGroup  string    `json:"repo_group"`  // 仓库组
    Platform   string    `json:"platform"`    // 平台
    Body       []byte    `json:"body"`        // Webhook 请求体（原始字节）
    FailCount  int       `json:"fail_count"`  // 已失败次数
    LastError  string    `json:"last_error"`  // 最后错误信息
    LastFailed time.Time `json:"last_failed"` // 最后失败时间
    NextRetry  time.Time `json:"next_retry"`  // 下一次重试时间
}
```

指数退避策略：`GetDueWebhookRetries(now)` 查询所有 `next_retry <= now` 的记录。每次重试失败后，`NextRetry` 按 `2^FailCount` 指数增长。例如：第 1 次重试在 30 秒后，第 2 次在 60 秒后，第 3 次在 120 秒后，最多重试 5 次。超过 5 次后标记为永久失败并通知管理员。

```mermaid
graph LR
    A[Webhook 到达] --> B{处理成功?}
    B -->|是| C[完成]
    B -->|否| D[创建 WebhookRetry]
    D --> E[NextRetry = now + 2^FailCount * 30s]
    E --> F{重试成功?}
    F -->|是| C
    F -->|否| G{FailCount < 5?}
    G -->|是| H[FailCount++
    NextRetry 翻倍]
    H --> F
    G -->|否| I[标记为永久失败]
    I --> J[通知管理员]
```

### 4.2 SpamAuthor — 垃圾作者

定义在 `common/models/models.go:185`。

```go
type SpamAuthor struct {
    Author    string    `json:"author"`    // 作者标识（用户名或 IP）
    Platform  string    `json:"platform"`  // 来源平台
    FirstSeen time.Time `json:"first_seen"`// 首次触发时间
    LastSeen  time.Time `json:"last_seen"` // 最近触发时间
    Count     int       `json:"count"`     // 触发次数
}
```

SpamAuthor 的滑动窗口检测算法：

1. 当 PR 被手动标记为垃圾时，新增或更新 SpamAuthor 记录
2. 如果 `TriggerOnTitleKw` 配置了关键词，标题匹配关键词时自动触发
3. 如果 `TriggerOnAuthor` 为 `true`，系统按作者/平台聚合计数
4. 在 `TimeWindow` 内 `Count > Threshold` 的作者，其 PR 自动标记为垃圾
5. 定期由 `AutoCleanEnabled` 配置的定时器清理超过保留期的 SpamAuthor 记录

---

## 5. 通知与空间模型

### 5.1 NotificationPreferences — 通知偏好

定义在 `common/models/notification.go:4`。

```go
type NotificationPreferences struct {
    Username           string            `json:"username"`                        // 关联用户名
    Enabled            bool              `json:"enabled"`                         // 总开关
    EnabledNotifiers   []string          `json:"enabled_notifiers"`               // 启用的通知器类型列表
    EventPrefs         map[string]bool   `json:"event_prefs"`                     // 事件类型 → 启用/禁用映射
    DigestMode         string            `json:"digest_mode"`                     // "realtime" | "hourly" | "daily"
    QuietHoursOverride *QuietHoursConfig `json:"quiet_hours_override,omitempty"`  // 用户级静默时段(覆盖全局)
}
```

通知决策流程：

```mermaid
flowchart TD
    A[事件触发] --> B{用户 Enabled?}
    B -->|否| C[丢弃]
    B -->|是| D{EventPrefs 允许?}
    D -->|否| C
    D -->|是| E{DigestMode?}
    E -->|realtime| F[立即推送]
    E -->|hourly| G[加入小时摘要]
    E -->|daily| H[加入日报摘要]
    F --> I{QuietHours 生效?}
    I -->|是| J{BypassForUrgent?}
    J -->|是| K[推送]
    J -->|否| L{有 EscalationRole?}
    L -->|是| M[推送给升级角色]
    L -->|否| N[延迟到静默结束]
    I -->|否| K
```

### 5.2 QuietHoursConfig — 静默时段

定义在 `common/models/notification.go:14`。

```go
type QuietHoursConfig struct {
    Enabled         bool     `toml:"enabled" json:"enabled"`
    StartTime       string   `toml:"start_time" json:"start_time"`               // 开始时间 "22:00"
    EndTime         string   `toml:"end_time" json:"end_time"`                   // 结束时间 "08:00"
    Timezone        string   `toml:"timezone" json:"timezone"`                   // 时区 "Asia/Shanghai"
    EscalationRole  string   `toml:"escalation_role" json:"escalation_role"`     // 升级通知角色: admin|operator
    BypassForUrgent []string `toml:"bypass_for_urgent" json:"bypass_for_urgent"` // 绕过静默的事件类型
}
```

### 5.3 CloseReasonsConfig — 关闭原因

定义在 `common/models/notification.go:23`。

```go
type CloseReasonsConfig struct {
    Reasons []string `json:"reasons" toml:"reasons"`
}
```

每个原因自动映射为同名标签。当通过 API 关闭 PR 并指定原因时，系统自动给 PR 打上对应标签。

### 5.4 TeamSpace — 团队空间

定义在 `common/models/space.go:6`。

```go
type TeamSpace struct {
    Name        string        `json:"name"`         // 空间名称（唯一）
    Description string        `json:"description"`  // 空间描述
    CreatedAt   time.Time     `json:"created_at"`   // 创建时间
    CreatedBy   string        `json:"created_by"`   // 创建者
    Members     []SpaceMember `json:"members,omitempty"` // 空间成员列表
    RepoGroups  []string      `json:"repo_groups"`  // 关联的仓库组名列表
}
```

团队空间是 Asika 的多租户隔离机制。每个空间包含一组仓库组和一组成员。空间内的 PR、队列、Webhook 相互隔离。

### 5.5 SpaceMember — 空间成员

定义在 `common/models/space.go:16`。

```go
type SpaceMember struct {
    Username string    `json:"username"` // 用户名
    Role     string    `json:"role"`     // "space_admin" | "space_operator" | "space_viewer"
    JoinedAt time.Time `json:"joined_at"`// 加入时间
}
```

空间角色权限：
- **space_admin**: 管理空间配置、成员、仓库组
- **space_operator**: 操作空间内的 PR（审批/合并/关闭）
- **space_viewer**: 只读访问空间数据

```mermaid
erDiagram
    TeamSpace ||--o{ SpaceMember : contains
    TeamSpace ||--o{ RepoGroupConfig : scopes
    TeamSpace ||--o{ PRRecord : scopes
    TeamSpace ||--o{ QueueItem : scopes

    TeamSpace {
        string Name PK
        string Description
        string CreatedBy
    }

    SpaceMember {
        string Username PK
        string Role "space_admin|space_operator|space_viewer"
        datetime JoinedAt
    }
```

---

## 6. 规则模型

### 6.1 LabelRule — 标签规则

定义在 `common/models/rules.go:11`。

```go
type LabelRule struct {
    Pattern     string           `json:"pattern,omitempty"`      // 简单规则: 路径/标题/作者匹配模式
    Label       string           `json:"label"`                  // 要应用的标签名
    Color       string           `json:"color,omitempty"`        // 标签颜色（十六进制，不含 #）
    Description string           `json:"description,omitempty"`  // 规则描述
    Conditions  []LabelCondition `json:"conditions,omitempty"`   // 复合规则条件列表
    Logic       string           `json:"logic,omitempty"`        // "and" | "or"，默认 "and"
    Priority    int              `json:"priority,omitempty"`     // 优先级（越高越先评估）
    Exclusive   bool             `json:"exclusive,omitempty"`    // 匹配后是否停止后续规则
}

type LabelCondition struct {
    Pattern string `json:"pattern"`
}
```

标签规则有两种形式：
- **简单规则**: 只设置 `Pattern` 和 `Label`，系统按模式匹配后直接打标
- **复合规则**: 设置 `Conditions` 列表和 `Logic`，所有条件按 `and/or` 逻辑组合判断

模式前缀说明：`Pattern` 支持三种前缀
- 无前缀：匹配文件路径（如 `*.go` 匹配所有 Go 文件）
- `title:`：匹配 PR 标题（如 `title:[WIP]` 匹配草稿标题）
- `author:`：匹配作者（如 `author:dependabot` 匹配机器人 PR）

### 6.2 ReviewRule — 审查规则

定义在 `common/models/rules.go:24`。

```go
type ReviewRule struct {
    Pattern   string   `json:"pattern"`             // 匹配模式（同 LabelRule 的 Pattern+前缀语法）
    Reviewers []string `json:"reviewers"`            // 自动分配的审查者列表
    Priority  int      `json:"priority,omitempty"`   // 优先级
}
```

ReviewRule 用于自动审查者分配。当新建或更新 PR 时，系统遍历匹配的 ReviewRule，将匹配到的 PR 自动分配给对应的 Reviewers。

```mermaid
flowchart LR
    A[PR 创建/更新] --> B[获取 DiffFiles]
    B --> C[遍历 ReviewRules]
    C --> D{Pattern 匹配?}
    D -->|是| E[添加审查者]
    E --> F[调用 RequestReview]
    F --> G[下一个规则]
    D -->|否| G
    G --> C
    C --> H[完成]
```

---

## 7. PR 链与依赖

PR 链和依赖系统是高级编排功能，支持多 PR 之间的依赖关系和顺序合并。

### 7.1 PRStack + StackMember — PR 栈

定义在 `common/models/models.go:193`。

```go
type PRStack struct {
    ID          string        `json:"id"`          // 栈 ID
    Name        string        `json:"name"`        // 栈名称
    Description string        `json:"description"` // 描述
    Author      string        `json:"author"`      // 创建者
    State       string        `json:"state"`       // active/merged/abandoned
    Members     []StackMember `json:"members"`     // 栈成员列表
    CreatedAt   time.Time     `json:"created_at"`
    UpdatedAt   time.Time     `json:"updated_at"`
}

type StackMember struct {
    PRID      string `json:"pr_id"`      // 关联 PRRecord ID
    Platform  string `json:"platform"`   // 平台
    PRNumber  int    `json:"pr_number"`  // PR 编号
    RepoGroup string `json:"repo_group"` // 仓库组
    Stage     int    `json:"stage"`      // 在栈中的阶段顺序
    State     string `json:"state"`      // PR 当前状态
    HTMLURL   string `json:"html_url"`   // PR 页面 URL
}
```

PR Stack 解决的是"一个功能拆分为多个 PR 依次合并"的场景。例如一个大型重构可能需要：PR#1（基础设施）→ PR#2（核心逻辑）→ PR#3（测试和文档）。Stack 通过 `Stage` 字段定义顺序，只有前一个 Stage 的所有 PR 合并后，后一个 Stage 才能开始合并。

```mermaid
graph LR
    subgraph PRStack["PR Stack: 重构架构"]
        S1[Stage 1: 基础设施] --> S2[Stage 2: 核心逻辑]
        S2 --> S3[Stage 3: 测试与文档]
    end

    S1 --> PR1[PR #101: 添加工具库]
    S1 --> PR2[PR #102: 配置模块]
    S2 --> PR3[PR #201: 核心接口]
    S3 --> PR4[PR #301: 集成测试]
    S3 --> PR5[PR #302: 文档更新]
```

### 7.2 IssuePRLink — Issue-PR 双向链接

定义在 `common/models/models.go:214`。

```go
type IssuePRLink struct {
    IssueID   string `json:"issue_id"`    // Issue ID
    PRID      string `json:"pr_id"`       // PR ID
    RepoGroup string `json:"repo_group"`  // 仓库组
    Platform  string `json:"platform"`    // 平台
    LinkType  string `json:"link_type"`   // closes/relates/blocked-by
}
```

### 7.3 PRDependency — PR 跨仓库依赖

定义在 `common/models/models.go:222`。

```go
type PRDependency struct {
    PRID          string `json:"pr_id"`           // 当前 PR
    DependsOnPRID string `json:"depends_on_pr_id"`// 依赖的 PR
    DependsOnURL  string `json:"depends_on_url"`  // 依赖 PR 的 URL
    RepoGroup     string `json:"repo_group"`      // 仓库组
    Platform      string `json:"platform"`        // 平台
}
```

PRDependency 支持跨仓库、跨平台的依赖。例如 GitHub 上 frontend 仓库的某个 PR 依赖 GitLab 上 backend 仓库的 PR，系统会跟踪双方的合并状态。

### 7.4 PRTemplate — PR 模板

定义在 `common/models/models.go:230`。

```go
type PRTemplate struct {
    RepoGroup    string `json:"repo_group"`    // 仓库组
    Platform     string `json:"platform"`      // 平台
    Content      string `json:"content"`       // 模板内容
    HasChecklist bool   `json:"has_checklist"` // 是否包含 checklist
}
```

系统可以检测 PR 内容是否匹配模板，并自动检查 checklist 中的项目是否全部完成。仅有 `HasChecklist` 为 `true` 且 checklist 全部勾选的 PR 才能进入队列。

---

## 8. 统计模型

### 8.1 AuthorStats — 作者统计

定义在 `common/models/stats.go:4`。

```go
type AuthorStats struct {
    Author           string  `json:"author"`
    PRsOpened        int     `json:"prs_opened"`         // 打开的 PR 数
    PRsMerged        int     `json:"prs_merged"`         // 合并的 PR 数
    PRsReviewed      int     `json:"prs_reviewed"`       // 审查的 PR 数
    AvgLeadTimeHrs   float64 `json:"avg_lead_time_hours"`   // 平均前置时间（小时）
    AvgReviewTimeHrs float64 `json:"avg_review_time_hours"` // 平均审查时间（小时）
}
```

### 8.2 TeamStats — 团队统计

定义在 `common/models/stats.go:14`。

```go
type TeamStats struct {
    PeriodDays      int           `json:"period_days"`       // 统计周期(天)
    TotalAuthors    int           `json:"total_authors"`     // 活跃作者总数
    Authors         []AuthorStats `json:"authors"`           // 所有作者统计
    TopContributors []AuthorStats `json:"top_contributors"`  // 头部贡献者
}
```

### 8.3 BottleneckStats — 瓶颈分析

定义在 `common/models/stats.go:22`。

```go
type BottleneckStats struct {
    PeriodDays        int            `json:"period_days"`          // 统计周期
    ReopenedPRs       []BottleneckPR `json:"reopened_prs"`        // 被重新打开的 PR
    LongReviewPRs     []BottleneckPR `json:"long_review_prs"`     // 审查时间过长的 PR
    StalePRs          []BottleneckPR `json:"stale_prs"`           // 停滞的 PR
    FrequentRejectPRs []BottleneckPR `json:"frequent_reject_prs"` // 频繁被拒的 PR
    AvgLeadTimeHrs    float64        `json:"avg_lead_time_hours"` // 平均前置时间
    P90LeadTimeHrs    float64        `json:"p90_lead_time_hours"` // P90 前置时间
    P95LeadTimeHrs    float64        `json:"p95_lead_time_hours"` // P95 前置时间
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

瓶颈分析帮助管理者发现流程中的阻塞点：

```mermaid
graph TD
    subgraph Bottleneck 分析
        A[收集 PR 数据] --> B[计算每个 PR 的 LeadTime]
        A --> C[统计 Reopen 次数]
        A --> D[统计 Reject 次数]
        A --> E[计算 PR 年龄]

        B --> F[识别 LongReviewPRs]
        C --> G[识别 ReopenedPRs]
        D --> H[识别 FrequentRejectPRs]
        E --> I[识别 StalePRs]
    end

    subgraph 输出
        F --> J[BottleneckStats]
        G --> J
        H --> J
        I --> J
    end
```

---

## 9. 完整数据关系 ER 图

```mermaid
erDiagram
    Config ||--o{ RepoGroupConfig : configures
    Config ||--o{ LabelRule : defines_global
    Config ||--o{ ReviewRule : defines_global

    RepoGroupConfig ||--o{ PRRecord : contains
    RepoGroupConfig ||--o{ MergeQueueConfig : has

    PRRecord ||--o{ PREvent : records_events
    PRRecord ||--o{ QueueItem : queued_as
    PRRecord ||--o{ AuditLog : generates_audits
    PRRecord ||--o{ SyncRecord : syncs_to_other
    PRRecord ||--o{ IssuePRLink : links_to_issue
    PRRecord ||--o{ PRDependency : depends_on
    PRRecord ||--o{ StackMember : stacked_in
    PRRecord ||--o{ SpamAuthor : flagged_if_spam
    PRRecord ||--|| PRBranchInfo : has_branch

    QueueItem ||--|| MergeCriteria : requires
    QueueItem }o--|| TeamSpace : belongs_to

    TeamSpace ||--o{ SpaceMember : has_members
    TeamSpace ||--o{ RepoGroupConfig : scopes

    PRStack ||--o{ StackMember : contains
    User ||--o{ NotificationPreferences : configures
    User ||--o{ SpaceMember : member_of

    LabelRule ||--o{ LabelCondition : has_conditions
```

### 数据关系说明

| 关系 | 描述 | 级联策略 |
|------|------|----------|
| Config → RepoGroupConfig | 一份配置可定义多个仓库组 | — |
| RepoGroupConfig → PRRecord | 仓库组包含其所有平台的 PR | — |
| PRRecord → QueueItem | 一个 PR 最多有一条队列记录 | 随 PR 删除 |
| PRRecord → AuditLog | PR 操作产生多条审计日志 | 保留审计记录 |
| PRRecord → SyncRecord | 跨平台同步产生多条同步记录 | 保留历史 |
| PRRecord → PRDependency | 可依赖多个其他 PR | API 单独清理 |
| PRRecord → StackMember | 可属于一个 PR Stack | Stack 保留成员引用 |
| PRStack → StackMember | 一个 Stack 包含多个成员 | 级联删除 |
| TeamSpace → SpaceMember | 一个空间包含多个成员 | 级联删除 |
| TeamSpace → QueueItem | 空间限定队列作用域 | — |
| LabelRule → LabelCondition | 复合规则的多个条件 | 嵌入存储 |
