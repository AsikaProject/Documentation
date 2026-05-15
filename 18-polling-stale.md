# 轮询与陈旧 PR 管理

## Poller — 轮询器

### 1. 架构

```go
type Poller struct {
    cfg         *models.Config
    clients     map[platforms.PlatformType]platforms.PlatformClient
    stop        chan struct{}
    forcePoll   map[string]bool
    forcePollMu sync.RWMutex
}
```

| 字段 | 说明 |
|------|------|
| `cfg` | 全局配置，含轮询间隔 |
| `clients` | 各平台客户端 (GitHub/GitLab/Gitea) |
| `forcePoll` | 强制轮询标记表，按 repo group 索引 |
| `stop` | 停止信号通道 |

**轮询间隔**: 从 `cfg.Events.PollingInterval` 读取，默认 30 秒。

### 2. 状态对比与事件发布

```mermaid
flowchart TD
    A[pollOnce/pollForced] --> B[遍历 RepoGroups]
    B --> C[根据模式选择平台]
    C --> D[ListPRs 拉取最新 PR]
    D --> E[遍历每个 PR]
    E --> F[构建 key = repoGroup#platform#prNumber]
    F --> G[db.Get 查询本地状态]
    G --> H{本地存在?}
    H -- 否 --> I[新 PR → 发布 EventPROpened]
    H -- 是 --> J[对比 State 变化]
    J --> K{状态变更?}
    K -- open --> L[发布 EventPROpened]
    K -- closed --> M[发布 EventPRClosed]
    K -- merged --> N[发布 EventPRMerged]
    I --> O[保存到 bbolt]
    L --> O
    M --> O
    N --> O
    O --> P[批量写入完成]
```

**状态变更检测**:
- 新 PR（本地不存在）：直接发布 `EventPROpened`
- 已存在 PR：对比 `existing.State != pr.State`
  - `open` → `open`/`closed`/`merged`
  - merged 判定：`pr.State == "closed" && !pr.MergedAt.IsZero()` → 重写为 `"merged"`
- 本地字段保留：`IsApproved`、`SpamFlag`、`CreatedAt`

**模式支持**:

| 模式 | 行为 |
|------|------|
| `single` | 仅轮询 `MirrorPlatform` 指定的单一平台 |
| `multi`（默认） | 依次轮询所有已配置的平台 (GitHub/GitLab/Gitea) |

### 3. 强制轮询

```go
func (p *Poller) SetForcePoll(repoGroup string, enabled bool)
func (p *Poller) IsForcePoll(repoGroup string) bool
```

**用途**: 当 webhook 健康检查失败时，系统降级为强制轮询模式：

```mermaid
flowchart LR
    A[Webhook 健康检查] --> B{检查通过?}
    B -- 是 --> C[Start 正常轮询]
    B -- 否 --> D[StartForced 仅轮询 forcePoll 组]
    D --> E[遍历 forcePoll 中 enabled 的组]
    E --> F[每个组 pollRepoGroup]
```

- `Start()`: 轮询所有仓库组
- `StartForced()`: 仅轮询 `forcePoll` 标记为 `true` 的组（webhook 降级回退）

## Stale — 陈旧 PR 管理

### 1. 配置

```go
type StaleConfig struct {
    Enabled         bool     // 开关
    DaysUntilStale  int      // 无活动多少天后标记陈旧（默认 21）
    DaysUntilClose  int      // 标记后再过多少天自动关闭
    StaleLabel      string   // 陈旧标签名（默认 "stale"）
    ExemptLabels    []string // 豁免标签列表
    SkipDraftPRs    bool     // 跳过草稿 PR
    RemoveOnActivity bool    // 有新活动时移除陈旧标签
    NotifyOnStale   bool     // 标记时发送通知
    CommentOnStale  string   // 陈旧注释模板
    CommentOnClose  string   // 关闭注释（默认 "Automatically closed due to inactivity."）
}
```

| 字段 | 默认值 | 说明 |
|------|--------|------|
| `DaysUntilStale` | 21 | 无活动天数阈值 |
| `DaysUntilClose` | - | stale 后再经此天数关闭（0 表示从不自动关闭） |
| `StaleLabel` | `"stale"` | 标签名 |
| `ExemptLabels` | `[]` | 有此标签的 PR 跳过陈旧处理 |
| `SkipDraftPRs` | `false` | 跳过 Draft/WIP PR |

### 2. 处理流程

```mermaid
flowchart TD
    A[CheckAllGroups] --> B{Stale.Enabled?}
    B -- 否 --> Z[跳过]
    B -- 是 --> C[遍历仓库组]
    C --> D[遍历平台的 open PR]
    D --> E[processPR]
    E --> F{SkipDraftPRs && IsDraft?}
    F -- 是 --> G[跳过]
    F -- 否 --> H{存在 ExemptLabels?}
    H -- 是 --> G
    H -- 否 --> I[计算 inactivityDays]
    I --> J[计算 hasStaleLabel]
    J --> K{!hasStaleLabel && days >= DaysUntilStale?}
    K -- 是 --> L[markStale]
    K -- 否 --> M{hasStaleLabel && DaysUntilClose > 0?}
    M -- 是 --> N{days >= DaysUntilStale + DaysUntilClose?}
    N -- 是 --> O[autoClose]
    N -- 否 --> G
    M -- 否 --> G

    subgraph markStale
        L --> L1[ensureLabelExists]
        L1 --> L2[AddLabel(stale)]
        L2 --> L3[renderComment 模板渲染]
        L3 --> L4[CommentPR]
        L4 --> L5[NotifyOnStale? → 通知]
        L5 --> L6[发布 EventPRLabeled]
    end

    subgraph autoClose
        O --> O1[ClosePR]
        O1 --> O2[CommentPR 关闭注释]
        O2 --> O3[发送通知]
        O3 --> O4[发布 EventPRClosed]
    end
```

**跳过条件判断顺序**:
1. `SkipDraftPRs && pr.IsDraft` → 跳过
2. 任意 `ExemptLabels` 存在 → 跳过
3. `hasStaleLabel && days >= DaysUntilStale + DaysUntilClose` → 自动关闭
4. `!hasStaleLabel && days >= DaysUntilStale` → 标记陈旧

**`analyzePR` 返回的 StaleAction 类型**:

| Type | 条件 | 说明 |
|------|------|------|
| `skip` | Draft 或 Exempt | 跳过处理 |
| `mark` | 无 stale 标签且超过 DaysUntilStale | 需要标记陈旧 |
| `close` | 有 stale 标签且超过 DaysUntilStale+DaysUntilClose | 需要关闭 |
| `""` | 其他 | 无需操作 |

### 3. 活动处理

```go
func (m *Manager) HandleActivity(pr *models.PRRecord, repoGroup string)
```

当 PR 有新活动（如新评论、新提交）时调用：

```mermaid
flowchart TD
    A[HandleActivity] --> B{Enabled && RemoveOnActivity?}
    B -- 否 --> Z[跳过]
    B -- 是 --> C{PR 有 stale 标签?}
    C -- 否 --> Z
    C -- 是 --> D[查找仓库组]
    D --> E[遍历平台]
    E --> F[RemoveLabel 移除 stale 标签]
    F --> G[日志记录]
```

### 4. 模板引擎

使用 Go 标准库 `text/template`：

```go
type commentData struct {
    Days        int    // 无活动天数
    CloseIn     string // 距离自动关闭剩余天数 ("N days" / "never")
    ExemptLabel string // 第一个豁免标签名
}
```

**模板数据填充**：

| 变量 | 来源 | 示例 |
|------|------|------|
| `{{.Days}}` | `inactivityDays(pr.UpdatedAt)` | 21 |
| `{{.CloseIn}}` | `DaysUntilClose - (days - DaysUntilStale)` | "5 days" / "never" |
| `{{.ExemptLabel}}` | `cfg.ExemptLabels[0]` | "keep" |

**默认模板**:

| 场景 | 默认内容 |
|------|----------|
| 标记陈旧 | `"This PR has been marked as stale due to {{.Days}} days of inactivity."` |
| 关闭 | `"Automatically closed due to inactivity."` |

通过 `CommentOnStale` 和 `CommentOnClose` 配置可覆盖默认模板。
