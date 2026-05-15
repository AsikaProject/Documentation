# 合并队列系统

## 概述

合并队列（Merge Queue）是 Asika 的 PR 自动化合并核心组件。它管理待合并 PR 的有序队列，定时检查每个 PR 的合并就绪状态，在满足条件时自动执行合并操作。队列系统包含管理器（Manager）、检查器（Checker）、表达式引擎、串行验证 Worker 和恢复机制。

---

## 一、Manager + Checker 架构

### 1.1 整体结构

```mermaid
flowchart TD
    subgraph 配置层
        C[Config<br/>RepoGroup.MergeQueue]
    end

    subgraph Manager
        M[Manager]
        QC[Checker<br/>ShouldMerge]
    end

    subgraph 数据层
        DB[bbolt<br/>BucketQueueItems<br/>BucketSerialQueue]
    end

    subgraph 外部依赖
        CL[PlatformClient<br/>GitHub/GitLab/...]
        GU[gitutil<br/>Rebase/Push]
    end

    M -->|AddToQueue| DB
    M -->|CheckQueue 每 30s| DB
    M -->|Recover 启动时| DB
    M -->|merge| CL
    M --> QC
    QC -->|fetchApprovals| CL
    QC -->|checkCI| CL
    QC -->|tryAutoRebase| GU
    QC -->|Eval Expression| EX[Expression Engine]
    C --> M
    C --> QC

    style M fill:#3498db,color:#fff
    style QC fill:#e67e22,color:#fff
    style EX fill:#2ecc71,color:#fff
```

### 1.2 Manager 职责

定义在 `daemon/queue/manager.go`：

```go
type Manager struct {
    cfg     *models.Config
    clients map[platforms.PlatformType]platforms.PlatformClient
    checker *Checker
    stop    chan struct{}
}
```

核心方法：
- `AddToQueue` / `AddToQueueScheduled` — 将 PR 加入队列
- `CheckQueue` — 遍历队列检查每个项
- `merge` — 执行实际合并（含 fast-forward 处理）
- `Recover` — 从崩溃中恢复
- `GetQueueItems` / `RemoveFromQueue` / `ClearQueue` — 管理接口

### 1.3 Checker 职责

定义在 `daemon/queue/checker.go`：

```go
type Checker struct {
    cfg     *models.Config
    clients map[platforms.PlatformType]platforms.PlatformClient
}
```

核心方法：
- `ShouldMerge` — 判断队列项是否可以合并
- `fetchApprovals` — 获取审批列表（含 3 次重试）
- `checkCI` — 检查 CI 状态
- `tryAutoRebase` — 自动变基解决冲突

---

## 二、队列项状态机

### 2.1 状态定义

每个队列项（`models.QueueItem`）具有以下状态：

```go
type QueueItem struct {
    PRID       string
    RepoGroup  string
    Status     string       // waiting | checking | merging | done | failed
    AddedAt    time.Time
    ScheduleAt time.Time
    Criteria   MergeCriteria
    FailureReason string
    ValidationStatus string // validating | rebasing | waiting_ci | ci_running | ready | validation_failed
    ValidationStarted time.Time
    ValidationDetail string
}
```

### 2.2 状态转换图

```mermaid
stateDiagram-v2
    [*] --> waiting: AddToQueue
    waiting --> checking: CheckQueue 遍历
    checking --> merging: ShouldMerge==true
    checking --> waiting: transient error / 条件不满足
    checking --> failed: fatal error
    merging --> done: merge 成功
    merging --> failed: merge 失败
    done --> [*]: 清除队列项
    failed --> waiting: 可重试（下次 CheckQueue）
    failed --> [*]: 手动删除

    note right of waiting
        定时合并：ScheduleAt 未来时间时跳过
    end note

    note right of checking
        调用 ShouldMerge:<br/>1. 查找 PR<br/>2. 冲突处理<br/>3. 审批检查<br/>4. CI 检查<br/>5. 表达式求值<br/>6. 回退逻辑
    end note

    note right of merging
        fast-forward:<br/>先 rebase 再 merge
    end note
```

### 2.3 关键转换规则

| 当前状态 | 事件 | 下一状态 | 条件 |
|---------|------|---------|------|
| — | `AddToQueue` | waiting | PR 未在队列、非 draft、状态为 open |
| waiting | `CheckQueue` | checking | `ScheduleAt` 已到或为 zero |
| checking | `ShouldMerge=true` | merging | 全部检查通过 |
| checking | `ShouldMerge=false` | waiting | 条件不满足，等待下次检查 |
| checking | transient error | waiting | 网络错误等临时故障 |
| checking | fatal error | failed | 配置错误、PR 不存在等 |
| merging | merge 成功 | done | 平台返回成功 |
| merging | merge 失败 | failed | 平台拒绝合并 |
| failed | `CheckQueue` | waiting | 自动重试 |

---

## 三、CheckQueue — 合并检查 6 步骤

`CheckQueue()` 是定时执行的入口，默认间隔 30 秒（由 Queue Checker 后台工作者驱动）。

### 3.1 完整流程

```mermaid
flowchart TD
    A[CheckQueue 触发] --> B[ForEach 遍历 BucketQueueItems]
    B --> C{Status?}
    C -->|done| D[收集删除 key]
    C -->|waiting/checking/failed| E[加入处理列表]
    C -->|merging| F[跳过]
    
    D --> G[删除已完成项]
    E --> H{有 ScheduleAt 且未来?}
    H -->|是| I[跳过]
    H -->|否| J[设置 Status=checking]
    
    J --> K[Step 1: PR 查找]
    K --> L[Step 2: 冲突处理]
    L --> M[Step 3: 审批检查]
    M --> N[Step 4: CI 检查]
    N --> O[Step 5: 表达式求值 OR 回退逻辑]
    
    O --> P{shouldMerge?}
    P -->|否| Q[设置 waiting]
    P -->|是| R[设置 merging]
    R --> S[执行 merge]
    S --> T{成功?}
    T -->|是| U[设置 done, 删除]
    T -->|否| V[设置 failed]
    
    Q --> W[更新 bbolt]
    V --> W
    U --> W
```

### 3.2 Step 1 — PR 查找

```go
func (c *Checker) ShouldMerge(item *models.QueueItem) (bool, error) {
    pr, err := getPRFromDB(item.RepoGroup, item.PRID)
    // ...
}
```

`getPRFromDB()` 使用三层查找策略：

```mermaid
flowchart TD
    A[getPRFromDB] --> B[db.GetPRByIndex<br/>PRIndex bucket]
    B --> C{找到?}
    C -->|是| D[√ 返回 PR]
    C -->|否| E[db.Get 直接 key<br/>repoGroup#prID]
    E --> F{找到?}
    F -->|是| D
    F -->|否| G[db.BucketForEachPrefix<br/>前缀扫描 repoGroup#]
    G --> H{找到?}
    H -->|是| D
    H -->|否| I[× 返回 PR not found]
```

这种策略确保即使在索引丢失或损坏的情况下也能通过回退扫描找到 PR。

### 3.3 Step 2 — 冲突处理

```go
if pr.HasConflict && mq.Expression == "" {
    if c.tryAutoRebase(ctx, pr, group) {
        pr.HasConflict = false   // 冲突已解决
    } else {
        return false, nil        // 跳过，下次再试
    }
}
```

`tryAutoRebase` 完整流程：

```mermaid
flowchart TD
    A[tryAutoRebase] --> B[获取 PlatformClient]
    B --> C[GetOwnerRepoFromGroup]
    C --> D[GetPRBranchInfo]
    D --> E{MaintainerCanModify?}
    E -->|否| F[return false<br/>无操作权限]
    E -->|是| G[构造 cloneURL + token]
    G --> H[gitutil.Rebase<br/>(workdir, cloneURL, token, head, base, clonePath)]
    H --> I{rebase 成功?}
    I -->|是| J[return true<br/>冲突已解决]
    I -->|否| K[return false<br/>冲突无法自动化解决]
```

注意：当配置了自定义合并表达式时，即使 PR 有冲突，也不会自动变基，而是留待表达式判断。

### 3.4 Step 3 — 审批检查

```go
approvals, err := c.fetchApprovals(ctx, pr, group)
```

`fetchApprovals` 通过平台 API 获取 PR 的审批人列表，具备 3 次重试机制：

```go
for attempt := 0; attempt < 3; attempt++ {
    approvals, err = client.GetApprovals(ctx, owner, repo, pr.PRNumber)
    if err == nil { break }
    if !isTransientError(err) { return nil, err }
    // 短暂错误：重试
}
```

同时统计核心贡献者审批数：

```go
coreApproved := 0
for _, cc := range mq.CoreContributors {
    coreSet[cc] = true
}
for _, a := range approvals {
    if coreSet[a] { coreApproved++ }
}
```

`core_approved` 变量可用于合并表达式，例如核心成员必须审核。

### 3.5 Step 4 — CI 检查

```go
ciStatus := "none"
if mq.CICheckRequired && group.CIProvider != "none" && group.CIProvider != "" {
    passed, status, err := c.checkCI(ctx, pr, group)
    // ...
}
```

`checkCI` 的工作流程：

```mermaid
flowchart TD
    A[checkCI] --> B[查找 PlatformClient]
    B --> C[GetOwnerRepoFromGroup]
    C --> D[GetPRCommits 获取最新 commit]
    D --> E{有 commits?}
    E -->|否| F[return true, "none"]
    E -->|是| G[取最后一个 commit SHA]
    G --> H[GetCIStatus<br/>查询该 commit 的 CI 状态]
    H --> I{成功?}
    I -->|是| J[return status=="success", status, nil]
    I -->|否| K[return false, "none", TransientError]
```

### 3.6 Step 5 — 表达式求值

详见第四节《表达式引擎》。

### 3.7 Step 6 — 回退逻辑

当未配置自定义合并表达式时，使用内置回退逻辑：

```go
// 回退逻辑：approvals >= RequiredApprovals && CI == success
if len(approvals) < mq.RequiredApprovals {
    return false, nil   // 审批不足
}
if ciStatus != "none" && ciStatus != "success" {
    return false, nil   // CI 未通过
}
return true, nil        // 全部通过，可以合并
```

如果配置了 `Expression`，则跳过回退逻辑，完全由表达式决定。

---

## 四、表达式引擎

### 4.1 概述

表达式引擎是合并队列的策略引擎，定义在 `daemon/queue/expr.go`。它允许运维人员通过自定义布尔表达式精确控制 PR 的合并条件，无需修改代码。

### 4.2 EvalContext — 可用变量

```go
type EvalContext struct {
    Approvals        int               // 审批人数
    Required         int               // 所需审批数
    CIStatus         string            // CI 状态: success/failure/pending/none
    HasConflict      bool              // 是否有冲突
    IsDraft          bool              // 是否为草稿
    CoreApproved     int               // 核心贡献者审批数
    Author           string            // PR 作者
    CoreContributors map[string]bool   // 核心贡献者集合
    AgeHours         float64           // PR 存活时间（小时）
    Labels           map[string]bool   // PR 标签集合
}
```

### 4.3 递归下降解析器

表达式引擎使用**递归下降解析**，不支持优先级括号（仅支持 AND/OR 短路），但支持括号分组：

```
expr       → term ( "OR" term )*
term       → factor ( "AND" factor )*
factor     → "NOT" factor
           | comparison
           | "(" expr ")"
comparison → variable op value
           | variable          → boolean variable
op         → "==" | "!=" | ">=" | "<=" | ">" | "<" | "IN"
variable   → "approvals" | "required" | "ci" | "conflict" | "draft"
           | "core_approved" | "author" | "age_hours" | "label"
value      → number | string | "true" | "false" | variable
```

解析过程：

```mermaid
flowchart TD
    A[Eval(expr, ctx)] --> B[TrimSpace]
    B --> C{空字符串?}
    C -->|是| D[return true]
    C -->|否| E[evalExpr]

    E --> F{括号包裹?}
    F -->|是 且 平衡| G[递归 evalExpr 去掉括号]
    F -->|否| H{包含 OR?}
    H -->|是| I[分割左右]
    I --> J[evalExpr left]
    J --> K{left=true?}
    K -->|是| L[短路 return true]
    K -->|否| M[evalExpr right]
    
    H -->|否| N{包含 AND?}
    N -->|是| O[分割左右]
    O --> P[evalExpr left]
    P --> Q{left=false?}
    Q -->|是| R[短路 return false]
    Q -->|否| S[evalExpr right]
    
    N -->|否| T{NOT 开头?}
    T -->|是| U[evalExpr inner]
    U --> V[return !result]
    
    T -->|否| W[evalComparison]
    
    W --> X{包含 == != >= <= > <?}
    X -->|是| Y[resolve left + right]
    Y --> Z[compare]
    
    X -->|否| AA{包含 IN?}
    AA -->|是| AB[resolve left + right]
    AB --> AC[checkIn]
    
    AA -->|否| AD[resolve 单个变量作为 boolean]
```

### 4.4 操作符

| 操作符 | 含义 | 适用类型 | 实现 |
|--------|------|---------|------|
| `AND` | 逻辑与 | bool | 短路：左为 false 则返回 false |
| `OR` | 逻辑或 | bool | 短路：左为 true 则返回 true |
| `NOT` | 逻辑非 | bool | 递归取反 |
| `==` | 等于 | 任意 | `fmt.Sprintf` 字符串比较 |
| `!=` | 不等于 | 任意 | `fmt.Sprintf` 字符串比较 |
| `>=` | 大于等于 | 数值 | `toFloat64` 转换后比较 |
| `<=` | 小于等于 | 数值 | `toFloat64` 转换后比较 |
| `>` | 大于 | 数值 | `toFloat64` 转换后比较 |
| `<` | 小于 | 数值 | `toFloat64` 转换后比较 |
| `IN` | 属于集合 | 字符串 | 检查 `map[string]bool` 或 `[]string` |

### 4.5 变量解析

```go
func resolve(name string, ctx EvalContext) interface{} {
    switch strings.ToLower(name) {
    case "approvals":     return ctx.Approvals
    case "required":      return ctx.Required
    case "ci":            return strings.ToLower(ctx.CIStatus)
    case "conflict":      return ctx.HasConflict
    case "draft":         return ctx.IsDraft
    case "core_approved": return ctx.CoreApproved
    case "author":        return ctx.Author
    case "age_hours":     return ctx.AgeHours
    case "label":         return ctx.Labels
    default:              // 字符串字面量 / 数字 / bool
    }
}
```

### 4.6 使用示例

```toml
# 示例 1: 基础 — 至少 2 个审批且 CI 通过
merge_expression = "approvals >= 2 AND ci == \"success\""

# 示例 2: 带冲突检测 — 不能有冲突
merge_expression = "approvals >= 1 AND ci == \"success\" AND NOT conflict"

# 示例 3: 核心贡献者审批优先
merge_expression = "core_approved >= 1 AND ci == \"success\" AND NOT conflict AND NOT draft"

# 示例 4: 作者白名单 — 仅特定作者可以自动合并
merge_expression = "author IN [\"bot\", \"admin\"] AND ci == \"success\""

# 示例 5: PR 寿命令牌 — 超过 24 小时可放宽条件
merge_expression = "(approvals >= 1 AND ci == \"success\") OR (age_hours > 24 AND approvals >= 2)"

# 示例 6: 标签条件 — 特定标签必须存在
merge_expression = "label IN [\"auto-merge\", \"ok-to-merge\"] AND ci == \"success\""

# 示例 7: 完全自定义 — 仅当 5 个核心成员审批 OR (3 个审批 + 24 小时)
merge_expression = "core_approved >= 5 OR (approvals >= 3 AND age_hours > 24)"
```

空表达式视为"无条件通过"：

```go
func Eval(expr string, ctx EvalContext) (bool, error) {
    expr = strings.TrimSpace(expr)
    if expr == "" {
        return true, nil
    }
    return evalExpr(expr, ctx)
}
```

### 4.7 边界情况

| 用例 | 行为 |
|------|------|
| 空表达式 `""` | 返回 `true`（通过） |
| 不合法变量 `"foo == bar"` | `resolve("foo")` 返回原始字符串 `"foo"`，与 `"bar"` 比较 |
| 类型不匹配 `"approvals == success"` | `cmpFloat` 将字符串转为 float64（=0），与 int 比较 |
| `ci` 值为 `"none"` | 视为 CI 未配置，字符串比较 |
| 括号不匹配 | 解析器直接处理，不是特别处理 |

---

## 五、定时合并

### 5.1 机制

队列项支持 `ScheduleAt` 字段，指定最早合并时间：

```go
item := models.QueueItem{
    Status:     "waiting",
    ScheduleAt: scheduleAt,   // time.Time
}
```

在 `CheckQueue` 中：

```go
if !item.ScheduleAt.IsZero() && item.ScheduleAt.After(now) {
    continue  // 跳过，下次再检查
}
```

### 5.2 使用场景

```go
// 立即加入队列（scheduleAt = zero）
m.AddToQueue(pr)

// 定时加入队列（2小时后）
m.AddToQueueScheduled(pr, time.Now().Add(2*time.Hour))

// CRON 场景：通过管理层端点设置
// PUT /api/v1/repos/:group/prs/:id/queue?schedule_at=2026-05-16T15:00:00Z
```

定时合并使运营者可以预先安排 PR 在非高峰时段自动合并，减少对开发者的干扰。

---

## 六、串行验证 Worker

### 6.1 概述

串行验证 Worker（`SerialWorker`）定义在 `daemon/queue/serial_worker.go`，提供比标准 CheckQueue 更严格的合并前验证流程。它在单独的数据桶 `BucketSerialQueue` 中维护状态，每 30 秒轮询一次。

```go
type SerialWorker struct {
    cfg     *models.Config
    clients map[platforms.PlatformType]platforms.PlatformClient
    stop    chan struct{}
}
```

### 6.2 状态机

```mermaid
stateDiagram-v2
    [*] --> validating: Enqueue
    validating --> rebasing: startRebase
    rebasing --> waiting_ci: git rebase + push 成功
    rebasing --> validation_failed: rebase 失败
    waiting_ci --> ci_running: CI 状态为 pending/running
    waiting_ci --> ready: CI 状态为 success
    waiting_ci --> validation_failed: CI 失败
    ci_running --> ready: CI 变成 success
    ci_running --> validation_failed: CI 失败
    ci_running --> validation_failed: 超时 30 分钟
    ready --> [*]: markMergeable（设置 Status=ready）
    validation_failed --> [*]: 终止

    note right of rebasing
        调用 gitutil.RebaseAndPush<br/>head 变基到最新 base<br/>强制推送
    end note

    note right of waiting_ci
        等待 CI 从 pending→success/failure<br/>最多等待 10 分钟超时
    end note

    note right of ci_running
        持续轮询 CI 状态<br/>最多等待 30 分钟超时
    end note
```

### 6.3 各阶段行为

#### validating → rebasing

```go
func (w *SerialWorker) startRebase(item *models.QueueItem, key string) {
    // 1. 查找 PR
    // 2. 获取仓库组配置
    // 3. 获取分支信息（head + base）
    // 4. 检查 MaintainerCanModify
    // 5. gitutil.RebaseAndPush(clonePath, cloneURL, token, head, base)
    // 6. 成功 → 设置 Status=waiting_ci
    // 7. 失败 → 设置 Status=validation_failed
}
```

注意：这里使用 `RebaseAndPush`（变基 + 推送）而非 `sync_ops.go` 中的 `Rebase`（仅变基不推送）。串行验证需要将变基结果推回源平台，以便触发 CI 重新运行。

#### waiting_ci → ci_running / ready

```go
func (w *SerialWorker) waitForCI(item *models.QueueItem, key string) {
    ciStatus, err := w.getCIStatus(pr)
    switch {
    case ciStatus == "pending" || ciStatus == "running":
        item.ValidationStatus = "ci_running"    // 进入轮询阶段
    case ciStatus == "success":
        item.ValidationStatus = "ready"          // CI 通过
    case ciStatus == "failure" || ciStatus == "error":
        w.fail(item, key, "CI failed")
    }
}
```

#### ci_running → ready / failed

```go
func (w *SerialWorker) pollCIStatus(item *models.QueueItem, key string) {
    ciStatus, err := w.getCIStatus(pr)
    switch {
    case ciStatus == "success":
        item.ValidationStatus = "ready"
    case ciStatus == "failure" || ciStatus == "error":
        w.fail(item, key, "CI failed")
    default:
        if time.Since(item.ValidationStarted) > 30*time.Minute {
            w.fail(item, key, "CI timed out after 30 minutes")
        }
    }
}
```

#### ready → 完成

```go
func (w *SerialWorker) markMergeable(item *models.QueueItem, key string) {
    item.Status = "ready"
    item.ValidationDetail = "serial validation complete, ready for merge"
}
```

### 6.4 与 CheckQueue 的关系

```mermaid
flowchart LR
    subgraph 标准路径
        CQ[CheckQueue<br/>每 30s] --> SM[ShouldMerge]
        SM -->|true| MG[Merge]
    end

    subgraph 串行验证路径
        ENQ[Enqueue 到 SerialQueue]
        ENQ --> SW[SerialWorker 每 30s]
        SW --> RB[Rebase + Push 到源]
        RB --> CI[等待 CI 重新运行]
        CI -->|success| RDY[标记 ready]
        RDY -->|主队列检查| CQ
    end

    subgraph 触发条件
        AP[approvals >= required<br/>AND CI == success]
        AP -->|可配置| ENQ
        AP -->|无串行验证| CQ
    end

    style CQ fill:#3498db,color:#fff
    style SW fill:#e74c3c,color:#fff
```

串行验证适用于**严格线性历史**要求的仓库：先变基到最新 base → 推送触发 CI → CI 通过后才标记合并就绪 → 最后由 CheckQueue 执行合并。这防止了 main 分支在 PR 等待期间被其他合并推进后，PR 的 CI 状态与实际代码不匹配的问题。

---

## 七、恢复机制

### 7.1 启动恢复

在 daemon 启动时，Manager 的 `Recover()` 方法扫描所有队列项：

```go
func (m *Manager) Recover() {
    err := db.ForEach(db.BucketQueueItems, func(key, value []byte) error {
        var item models.QueueItem
        json.Unmarshal(value, &item)
        if item.Status == "merging" || item.Status == "checking" {
            toReset = append(toReset, entry)
        }
        return nil
    })
    // ...
}
```

### 7.2 恢复逻辑

```mermaid
flowchart TD
    A[Recover] --> B[ForEach BucketQueueItems]
    B --> C{Status == merging OR checking?}
    C -->|否| D[跳过]
    C -->|是| E[FindPRByID]
    E --> F{PR 已 merged?}
    F -->|是| G[删除队列项<br/>避免重复合并]
    F -->|否| H[重置 Status=waiting<br/>清空 FailureReason]
    H --> I[更新 bbolt]
    G --> J[db.Delete]
```

恢复场景：当 daemon 崩溃时，可能有一些 PR 正处于 "merging"（正在合并）或 "checking"（正在检查）状态。重启后：
1. 如果 PR 已经被成功合并（状态为 merged），则删除队列项防止重复合并
2. 如果 PR 尚未合并，重置为 waiting，让下次 CheckQueue 重新处理

### 7.3 清理完成项

`CheckQueue()` 也会在每次遍历时收集状态为 "done" 的项并删除：

```go
if item.Status == "done" {
    doneKeys = append(doneKeys, string(key))
    continue
}
// ... 遍历结束后 ...
for _, dk := range doneKeys {
    db.Delete(db.BucketQueueItems, dk)
}
```

---

## 八、合并执行

### 8.1 merge() 完整流程

```mermaid
flowchart TD
    A[merge] --> B[FindPRByID]
    B --> C[获取 PlatformClient]
    C --> D[GetOwnerRepoFromGroup]
    D --> E[获取默认合并方法<br/>merge/squash/rebase]
    E --> F{FastForwardOnly?}
    F -->|是| G[tryRebaseBeforeMerge]
    G --> H{成功?}
    H -->|否| I[返回错误<br/>merge 失败]
    H -->|是| J[...]
    F -->|否| J
    J --> K[client.MergePR]
    K --> L{成功?}
    L -->|否| M[记录错误]
    M --> N[返回 error]
    L -->|是| O[GetPR 更新 merge_commit_sha]
    O --> P[更新 PR 状态为 merged]
    P --> Q[db.PutPRWithIndex]
    Q --> R[返回 nil]
```

### 8.2 Fast-Forward Only 模式

当 `group.MergeQueue.FastForwardOnly = true` 时，合并前自动变基：

```go
if group.MergeQueue.FastForwardOnly {
    rebaseErr := m.tryRebaseBeforeMerge(ctx, pr, group)
    if rebaseErr != nil {
        return fmt.Errorf("fast-forward rebase failed: %w", rebaseErr)
    }
}
```

`tryRebaseBeforeMerge` 的过程：
1. 通过平台 API 获取分支信息（head + base）
2. 检查 `MaintainerCanModify` — PR 作者需勾选"允许维护者修改"
3. 构造 clone URL 和 token
4. 调用 `gitutil.Rebase()` 在本地变基
5. 变基推送到源平台（更新 PR 分支）

变基成功后，`MergePR` 将以 fast-forward 方式合入，保持 git 历史线性。

---

## 九、API 管理端点

队列系统提供 REST API 供管理操作：

| 端点 | 方法 | 功能 |
|------|------|------|
| `GET /api/v1/repos/:group/queue` | GET | 查看队列项列表 |
| `DELETE /api/v1/repos/:group/queue` | DELETE | 清空队列 |
| `DELETE /api/v1/repos/:group/queue/:prID` | DELETE | 移除特定 PR |
| `POST /api/v1/repos/:group/prs/:prID/queue` | POST | 加入队列（可带 schedule_at） |
| `POST /api/v1/repos/:group/queue/recheck` | POST | 触发立即检查 |

---

## 十、配置参考

```toml
[repo_groups]
  [[repo_groups.merge_queue]]
  required_approvals = 2           # 所需审批数
  ci_check_required = true         # 是否需要 CI 通过
  fast_forward_only = false        # 仅允许 fast-forward 合并
  expression = ""                  # 自定义合并表达式
  core_contributors = ["alice", "bob"]  # 核心贡献者名单
```

---

## 十一、错误处理

### 11.1 短暂错误 vs 致命错误

```go
func isTransientError(err error) bool {
    msg := err.Error()
    return strings.Contains(msg, "unexpected EOF") ||
        strings.Contains(msg, "connection reset") ||
        strings.Contains(msg, "connection refused") ||
        strings.Contains(msg, "timeout") ||
        strings.Contains(msg, "rate limit") ||
        // ...
}
```

短暂错误不会将队列项置为 failed，而是保持 waiting，下次检查重试。致命错误（如配置错误、PR 不存在）立即置为 failed。

### 11.2 TransientError 类型

```go
type TransientError struct {
    Err error
}

func (e *TransientError) Error() string {
    return fmt.Sprintf("transient error: %v", e.Err)
}
```

`ShouldMerge` 返回 `TransientError` 时，`CheckQueue` 将状态保持为 waiting：

```go
if isTransientError(err) {
    item.Status = "waiting"  // 下次重试
} else {
    item.Status = "failed"   // 标记失败
    item.FailureReason = err.Error()
}
```

---

## 十二、设计要点总结

1. **幂等设计**：AddToQueue 检查重复，Recover 检测已合并 PR
2. **弹性检查**：3 层 PR 查找 + 3 次审批重试 + 短暂错误自动重试
3. **灵活策略**：自定义表达式引擎覆盖几乎全部合并条件
4. **定时合并**：ScheduleAt 字段支持未来时间执行
5. **串行验证**：Rebase → CI → Ready 三步验证，确保合并安全性
6. **线性历史**：FastForwardOnly + 预变基保证仓库历史整洁
7. **崩复恢复**：启动时扫描 merging/checking 状态并做适当处理
