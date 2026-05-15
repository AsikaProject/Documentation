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

### 1.4 完整数据流时序

从 PR 获批到最终合并的完整交互过程，涉及 Consumer、Manager、Checker、PlatformClient 和 Git 五个角色：

```mermaid
sequenceDiagram
    participant Consumer as Event Consumer
    participant Mgr as Queue Manager
    participant Chk as Checker
    participant Client as Platform Client
    participant Git as gitutil

    Consumer->>Mgr: AddToQueue(pr)
    Note over Mgr: 创建 QueueItem<br/>Status=waiting
    Mgr->>Mgr: 检查 PR 是否已在队列
    Mgr->>Mgr: 检查是否 draft/non-open
    Mgr-->>Consumer: nil (ok)

    loop 每 30 秒 Queue Checker
        Mgr->>Mgr: CheckQueue()
        Mgr->>Chk: ShouldMerge(item)
        Chk->>Chk: getPRFromDB (3 层查找)
        Chk->>Chk: tryAutoRebase (if conflict)
        Chk->>Client: fetchApprovals<br/>(最多 3 次重试)
        Client-->>Chk: approval list
        Chk->>Client: checkCI<br/>(GetPRCommits + GetCIStatus)
        Client-->>Chk: CI status
        Chk->>Chk: Eval(expression, context)
        Chk-->>Mgr: (true, nil) or (false, err)
        Mgr->>Mgr: Status=merging
        Mgr->>Client: MergePR<br/>(可选尝试RebaseBeforeMerge)
        Mgr->>Mgr: Status=done/failed
    end
```

这个时序图展示了从 PR 被 Consumer 接收后，Manager 和 Checker 之间的完整交互循环。每个 30 秒的检查周期内，Checker 依次执行 PR 查找、冲突处理、审批获取（含重试）、CI 状态查询和表达式求值。只有全部条件满足时，Manager 才会执行合并操作。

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

### 2.3 状态转换的详细条件

状态转换不仅取决于当前状态，还取决于检查结果和错误类型：

```mermaid
stateDiagram-v2
    [*] --> waiting: AddToQueue<br/>PR open 且不在队列
    waiting --> checking: ScheduleAt 已到<br/>或未设置
    waiting --> waiting: ScheduleAt 未来<br/>跳过本次检查
    
    checking --> waiting: ShouldMerge=false<br/>(条件不满足)
    checking --> waiting: transient error<br/>(网络/API临时故障)
    checking --> merging: ShouldMerge=true<br/>(全部检查通过)
    checking --> failed: fatal error<br/>(PR不存在/配置错误)
    
    merging --> done: MergePR 成功
    merging --> failed: MergePR 拒绝<br/>或 fast-forward rebase 失败
    
    done --> [*]: CheckQueue 清理
    failed --> waiting: CheckQueue 自动重试
    failed --> [*]: 管理员手动删除
    
    note right of waiting
        可以含 ScheduleAt<br/>实现定时合并
    end note
    
    note right of checking
        PR查找(3层) → 冲突处理<br/>→ 审批(3重试) → CI检查<br/>→ 表达式求值 → 回退
    end note
    
    note right of merging
        如果 FastForwardOnly<br/>先 rebase 再 merge
    end note
```

错误类型对状态转换的影响：
- **短暂错误**（TransientError）：网络超时、连接重置、速率限制等临时故障 → 状态保持 `waiting`，下次检查重试
- **致命错误**（fatal error）：PR 不存在、配置缺失、平台客户端未找到等 → 状态置为 `failed`，记录错误原因
- **条件不满足**：审批不足、CI 未通过、表达式返回 false → 状态退回 `waiting`，等待下次检查

### 2.4 关键转换规则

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
    A["tryAutoRebase"] --> B["获取 PlatformClient"]
    B --> C["GetOwnerRepoFromGroup"]
    C --> D["GetPRBranchInfo"]
    D --> E{"MaintainerCanModify?"}
    E -->|否| F["return false\n无操作权限"]
    E -->|是| G["构造 cloneURL + token"]
    G --> H["gitutil.Rebase\n(workdir, cloneURL, token, head, base, clonePath)"]
    H --> I{"rebase 成功?"}
    I -->|是| J["return true\n冲突已解决"]
    I -->|否| K["return false\n冲突无法自动化解决"]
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
    A["checkCI"] --> B["查找 PlatformClient"]
    B --> C["GetOwnerRepoFromGroup"]
    C --> D["GetPRCommits 获取最新 commit"]
    D --> E{"有 commits?"}
    E -->|否| F["return true, 'none'"]
    E -->|是| G["取最后一个 commit SHA"]
    G --> H["GetCIStatus\n查询该 commit 的 CI 状态"]
    H --> I{"成功?"}
    I -->|是| J["return status='success'"]
    I -->|否| K["return false + TransientError"]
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

### 3.8 六步骤的交互时序

```mermaid
sequenceDiagram
    participant Mgr as Manager (CheckQueue)
    participant Chk as Checker
    participant Client as Platform API
    participant Git as Git Repo

    Mgr->>Mgr: ForEach 遍历队列项
    Mgr->>Chk: ShouldMerge(item)

    Chk->>Chk: Step 1: PR 查找 (3 层策略)
    Note right of Chk: PRIndex → 直接 key → 前缀扫描

    alt HasConflict 且 Expression 为空
        Chk->>Chk: Step 2: 尝试自动变基
        Chk->>Client: GetPRBranchInfo
        Client-->>Chk: head + base branch
        Chk->>Git: gitutil.Rebase
        Git-->>Chk: success/failure
    else 无冲突或有自定义表达式
        Note right of Chk: 跳过冲突处理
    end

    Chk->>Client: Step 3: 获取审批列表
    loop 最多 3 次重试
        Client-->>Chk: approval list / error
    end
    Note right of Chk: 同时计算 core_approved

    alt CICheckRequired 且配置了 CI
        Chk->>Client: Step 4: CI 检查
        Client-->>Chk: commit SHA + CI status
    else
        Note right of Chk: CI=none, 跳过
    end

    alt Expression 不为空
        Chk->>Chk: Step 5: 表达式求值
        Note right of Chk: Eval(expr, context) → bool
    else
        Chk->>Chk: Step 6: 回退逻辑
        Note right of Chk: approvals >= required AND CI == success
    end

    Chk-->>Mgr: shouldMerge (true/false) + error
    Mgr->>Mgr: 更新状态 waiting/merging/failed
```

### 3.9 步骤细节说明

**Step 1 — PR 查找（3 层策略）**：
- 第一层：`db.GetPRByIndex(prID)` 通过 PRIndex 索引桶快速定位，时间复杂度 O(1)
- 第二层（回退）：`db.Get(BucketPRs, repoGroup#prID)` 直接按键读取，适合索引不存在时的降级
- 第三层（兜底）：`db.BucketForEachPrefix(BucketPRs, repoGroup#)` 按仓库组前缀扫描，是最慢但最可靠的方案
- 第三层扫描会跳过 JSON 解析失败的损坏记录，并记录 `corrupted_count` 警告日志

**Step 2 — 冲突处理**：
- 仅在 `HasConflict=true` 且未配置自定义表达式时触发自动变基
- 前提条件：PR 作者必须勾选"允许维护者修改"（`MaintainerCanModify`）
- 变基失败不会导致检查失败，而是返回 `false` 让 PR 继续等待，下次检查再试
- 自动变基使用 `gitutil.Rebase()` —— 在服务端克隆仓库、执行 rebase、强制推送到 PR 分支

**Step 3 — 审批检查**：
- `fetchApprovals` 通过平台 API 获取当前 PR 的所有审批用户列表
- 3 次重试机制仅针对网络短暂错误（`isTransientError`），其他错误直接返回
- 同时维护 `coreSet` 统计核心贡献者的审批数（`coreApproved`），供表达式使用
- 审批列表也写入 `item.Criteria.ApprovedBy`，供外部查询

**Step 4 — CI 检查**：
- 仅在 `mq.CICheckRequired=true` 且仓库组配置了 CI 时执行
- 流程：获取最新 commit → 查询该 commit 的 CI 状态
- 空 commit 列表视为"无 CI 需要检查"，返回 `(true, "none", nil)`
- CI 查询失败返回 `TransientError`，不会置为 failed

**Step 5 — 表达式求值**：
- 将当前 PR 上下文（审批数、CI 状态、标签、年龄等）注入 `EvalContext`
- 调用 `Eval(expression, context)` 返回布尔值
- 表达式语法错误导致检查失败，状态变为 `failed`

**Step 6 — 回退逻辑**：
- 未配置表达式时的默认合并条件：`approvals >= RequiredApprovals && (ciStatus == "none" || ciStatus == "success")`
- 逐个检查审批数和 CI 状态，全部满足返回 `true`
- 这是系统的安全兜底策略，确保即使不配置表达式也有合理的合并门槛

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
    A["Eval(expr, ctx)"] --> B["TrimSpace"]
    B --> C{"空字符串?"}
    C -->|是| D["return true"]
    C -->|否| E["evalExpr"]

    E --> F{"括号包裹?"}
    F -->|是 且 平衡| G["递归 evalExpr 去掉括号"]
    F -->|否| H{"包含 OR?"}
    H -->|是| I["分割左右"]
    I --> J["evalExpr left"]
    J --> K{"left=true?"}
    K -->|是| L["短路 return true"]
    K -->|否| M["evalExpr right"]
    
    H -->|否| N{"包含 AND?"}
    N -->|是| O["分割左右"]
    O --> P["evalExpr left"]
    P --> Q{"left=false?"}
    Q -->|是| R["短路 return false"]
    Q -->|否| S["evalExpr right"]
    
    N -->|否| T{"NOT 开头?"}
    T -->|是| U["evalExpr inner"]
    U --> V["return !result"]
    
    T -->|否| W["evalComparison"]
    
    W --> X{"包含比较运算符?"}
    X -->|是| Y["resolve left + right"]
    Y --> Z["compare"]
    
    X -->|否| AA{"包含 IN?"}
    AA -->|是| AB["resolve left + right"]
    AB --> AC["checkIn"]
    
    AA -->|否| AD["resolve 单个变量作为 boolean"]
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

### 4.8 表达式求值示例详解

以下通过具体示例展示表达式引擎的递归下降求值过程：

```mermaid
flowchart TD
    subgraph 示例1["简单表达式求值"]
        A1["approvals >= 2 AND ci == 'success'"] --> B1["parse: 最外层 AND"]
        B1 --> C1["左: approvals >= 2"]
        B1 --> D1["右: ci == 'success'"]
        
        C1 --> C1a["evalComparison"]
        C1a --> C1b["resolve(approvals) → 3"]
        C1a --> C1c["resolve(2) → 2"]
        C1a --> C1d["3 >= 2 → true"]
        
        D1 --> D1a["evalComparison"]
        D1a --> D1b["resolve(ci) → 'success'"]
        D1a --> D1c["resolve('success') → 'success'"]
        D1a --> D1d["'success' == 'success' → true"]
        
        C1d --> E1{"AND 短路?"}
        D1d --> E1
        E1 -->|左 true, 右 true| F1["最终结果: true"]
    end

    subgraph 示例2["复杂表达式求值"]
        A2["(approvals >= 1 AND ci == 'success') OR (age_hours > 24)"] --> B2["parse: 最外层 OR"]
        B2 --> C2["左: (approvals >= 1 AND ci == 'success')"]
        B2 --> D2["右: age_hours > 24"]
        
        C2 --> C2a["去掉括号"]
        C2a --> C2b["parse: AND"]
        C2b --> C2c["左: approvals >= 1 → true"]
        C2b --> C2d["右: ci == 'success' → false"]
        C2c --> C2e{"AND 短路?"}
        C2d --> C2e
        C2e --> C2f["左 true, 右 false → false"]
        
        C2f --> E2{"OR 短路?"}
        D2 --> D2a["evalComparison"]
        D2a --> D2b["age_hours=12 > 24 → false"]
        D2b --> E2
        E2 -->|左 false, 右 false| F2["最终结果: false"]
    end
```

**示例 1：基础审批 + CI 通过**
```
表达式: approvals >= 2 AND ci == "success"
上下文: Approvals=3, CIStatus="success"
求值: true AND true → true ✓
```

**示例 2：核心贡献者 + 无冲突**
```
表达式: core_approved >= 1 AND NOT conflict AND NOT draft  
上下文: CoreApproved=2, HasConflict=false, IsDraft=false
求值: true AND true AND true → true ✓
```
典型场景：至少一位核心成员审批，代码无冲突且非草稿即可合并。适用于中小型团队，对核心成员的审批给予更高权重。

**示例 3：作者白名单**
```
表达式: author IN ["bot", "admin"] AND ci == "success"
上下文: Author="bot", CIStatus="success"
求值: true AND true → true ✓
```
典型场景：自动化机器人（dependabot/renovate）和 CI 管理员的 PR 在 CI 通过后自动合并。其他人需要人工审批。

**示例 4：寿命令牌（时间放宽条件）**
```
表达式: (approvals >= 1 AND ci == "success") OR (age_hours > 48 AND approvals >= 2)
上下文: Approvals=2, CIStatus="pending", AgeHours=72
求值: (true AND false) OR (true AND true) → false OR true → true ✓
```
典型场景：PR 等待超过 48 小时后放宽合并条件，即使在 CI 未完成时也允许合并。适用于实验性分支或低风险变更。

**示例 5：标签驱动合并**
```
表达式: label IN ["auto-merge", "LGTM"] AND NOT conflict
上下文: Labels={"auto-merge": true}, HasConflict=false
求值: true AND true → true ✓
```
典型场景：维护者打上 `auto-merge` 标签后，PR 自动走合并流程。多标签通过 `OR` 连接实现灵活匹配。

**示例 6：严格模式（全核心审批 + CI）**
```
表达式: core_approved >= 3 AND ci == "success" AND NOT conflict AND age_hours > 1
上下文: CoreApproved=3, CIStatus="success", HasConflict=false, AgeHours=4
求值: true AND true AND true AND true → true ✓
```
典型场景：核心项目需要至少 3 位核心成员审批、CI 通过、无冲突且 PR 存在超过 1 小时（防止刚创建就被合并）。

**示例 7：无条件通过**
```
表达式: "" (空字符串)
求值: true ✓
```
适用于无需任何检查的内部仓库或文档仓库。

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

### 6.5 Serial Worker 6 阶段处理时序

```mermaid
sequenceDiagram
    participant Trigger as Queue Checker 30s
    participant SW as Serial Worker
    participant Git as gitutil
    participant Client as Platform API
    participant DB as bbolt

    Trigger->>SW: process()
    SW->>DB: ForEach BucketSerialQueue
    DB-->>SW: items list

    loop 每个队列项
        SW->>SW: processOne - switch(ValidationStatus)

        alt validating
            SW->>Client: GetPRBranchInfo
            Client-->>SW: head + base branch
            SW->>Git: RebaseAndPush(clonePath, cloneURL, token, head, base)
            alt 成功
                Git-->>SW: ok
                SW->>DB: ValidationStatus=waiting_ci
            else 失败
                Git-->>SW: error
                SW->>DB: ValidationStatus=validation_failed
            end
        end

        alt waiting_ci
            SW->>Client: GetPRCommits + GetCIStatus
            alt status == pending/running
                SW->>DB: ValidationStatus=ci_running
            else status == success
                SW->>DB: ValidationStatus=ready
            else status == failure
                SW->>DB: ValidationStatus=validation_failed, reason="CI failed"
            end
        end

        alt ci_running
            SW->>Client: 轮询 GetCIStatus
            alt success
                SW->>DB: ValidationStatus=ready
            else failure
                SW->>DB: ValidationStatus=validation_failed
            else 超时 30 分钟
                SW->>DB: ValidationStatus=validation_failed, reason="timeout"
            end
        end

        alt ready
            SW->>DB: Status=ready, ready for merge
        end
    end
```

### 6.6 阶段间关键时间约束

| 阶段 | 超时时间 | 超时处理 |
|------|---------|---------|
| `validating → rebasing` | 10 分钟（`checkRebaseStatus`） | 置为 `validation_failed` |
| `waiting_ci → ci_running` | 无独立超时，依赖下一阶段 | 持续等待 CI 返回确定状态 |
| `ci_running → ready/failed` | 30 分钟（从 `ValidationStarted` 算起） | 置为 `validation_failed` |

### 6.7 与 CheckQueue 的协作关系

串行验证路径和标准 CheckQueue 路径可以同时存在，但一个 PR 在任意时刻只能在一个路径中。协作方式：

1. PR 先通过标准 CheckQueue 的审批和 CI 检查
2. 如果仓库配置了串行验证，PR 被 Enqueue 到 `BucketSerialQueue`
3. Serial Worker 执行 Rebase+Push → 等待 CI 重新运行 → 标记 Ready
4. 标记 Ready 后（`item.Status=ready`），PR 从串行队列中被移除
5. 随后 CheckQueue 再次检查该 PR 时发现条件已满足（包括新 CI 通过），执行合并

这种设计实现了"变基前检查 → 变基后重新验证 → 合并"的三段式安全保证，是保障 main 分支质量的关键防线。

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

### 7.4 崩溃恢复完整时序

当 daemon 意外崩溃后重启时，`Recover()` 机制处理卡住（stuck）队列项的完整流程：

```mermaid
sequenceDiagram
    participant Daemon as Daemon 启动
    participant Mgr as Manager.Recover
    participant DB as bbolt
    participant Client as Platform API

    Note over Daemon: 之前运行的 daemon<br/>在处理 merging 时崩溃

    Daemon->>Mgr: Recover() (启动时调用)
    Mgr->>DB: ForEach BucketQueueItems
    DB-->>Mgr: 扫描所有队列项

    loop 每个队列项
        Mgr->>Mgr: 检查 Status

        alt Status == merging
            Note right of Mgr: 合并过程中崩溃
            Mgr->>Client: GetPR (fetch 当前 PR 状态)

            alt PR 已合并 (State == merged)
                Note right of Mgr: 平台已合并成功，只是状态未同步
                Mgr->>DB: Delete(队列项)
                Note right of Mgr: ✓ 安全删除，防重複合併
            else PR 未合并
                Note right of Mgr: 合併尚未執行或失敗
                Mgr->>DB: Status=waiting, FailureReason=""
                Note right of Mgr: ✓ 重置後重新檢查
            end

        else Status == checking
            Note right of Mgr: 檢查過程中崩潰
            Mgr->>DB: Status=waiting, FailureReason=""
            Note right of Mgr: ✓ 安全重置，下次重試

        else Status == waiting/done/failed
            Note right of Mgr: 不需要處理
        end
    end

    Note over Mgr: 恢復完成
    Daemon->>Daemon: 後續: CheckQueue 定時觸發<br/>重新評估所有 waiting 項
```

**崩溃恢复的关键判断逻辑**：

```
队列项状态 = merging？
  ├─ PR 在平台上已合并 → 删除队列项（防止二次合并）
  └─ PR 在平台上未合并 → 重置为 waiting（重新走合并流程）

队列项状态 = checking？
  └─ 无条件重置为 waiting（检查结果丢失，下次重新检查）
```

这种设计确保崩溃恢复的**幂等性**：即使 `Recover()` 被重复调用（如 daemon 反复崩溃重启），也不会导致 PR 被重复合并。关键在于每次恢复时都通过平台 API 验证 PR 的当前状态，而不是盲目重置。

### 7.5 队列项生命周期中的恢复点

```mermaid
flowchart LR
    subgraph 正常路径
        A[waiting] --> B[checking]
        B --> C[merging]
        C --> D[done]
        D --> E[已清理]
    end

    subgraph 崩溃恢复点
        F[ ⚡ crash]
        G[ ⚡ crash]
    end

    B -->|崩溃| F
    C -->|崩溃| G
    F -.->|Recover 重置| A
    G -.->|Recover 检查平台状态| A

    style F fill:#e74c3c,color:#fff
    style G fill:#e74c3c,color:#fff
```

崩溃恢复的设计哲学：**宁可延迟合并，不可重复合并**。从 `merging` 恢复时通过 API 确认 PR 状态再决策，正是这一原则的体现。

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
