# 合并队列系统

## 1. Manager + Checker 架构

合并队列由两个核心组件构成：

### Manager（`daemon/queue/manager.go`）

```go
type Manager struct {
    cfg     *models.Config
    clients map[platforms.PlatformType]platforms.PlatformClient
    checker *Checker
    stop    chan struct{}
}
```

- 管理队列项的添加、检查、合并、清除
- bbolt 存储，Bucket: `queue_items`，key: `{repoGroup}#{prID}`
- 后台 goroutine 每 30s 执行 `CheckQueue()`

### Checker（`daemon/queue/checker.go`）

```go
type Checker struct {
    cfg     *models.Config
    clients map[platforms.PlatformType]platforms.PlatformClient
}
```

- 判断队列项是否满足合并条件
- 通过 `ShouldMerge(item)` 返回 `(bool, error)`

---

## 2. 队列项状态机

```
     ┌─────────┐
     │ waiting │ ←────────────┐
     └────┬────┘              │
          │ CheckQueue        │
          ▼                   │
     ┌──────────┐             │
     │ checking │             │
     └────┬─────┘             │
          │                   │
     ┌────▼─────┐             │
     │ ShouldMerge?           │
     └────┬─────┘             │
          │                   │
    ┌─────┴─────┐            │
    ▼           ▼             │
┌────────┐ ┌────────┐        │
│ merging│ │waiting │────────┘
└───┬────┘ └────────┘
    │
┌───▼────┐
│  done  │  → 清理（删除 key）
└────────┘

  失败:
  checking → failed (非 transient 错误)
  checking → waiting (transient 错误)
  merging → failed
```

**状态说明：**

| 状态 | 含义 |
|------|------|
| `waiting` | 等待下次检查 |
| `checking` | 正在检查合并条件 |
| `merging` | 条件满足，正在执行合并 |
| `done` | 合并成功，下次 CheckQueue 时删除 |
| `failed` | 合并失败，保留以便重试 |

ScheduleAt：当 `item.ScheduleAt` 不为零且晚于当前时间时，跳过该 item，实现定时合并。

---

## 3. 合并检查 6 步骤

`ShouldMerge()` 按顺序执行以下步骤：

### Step 1: PR 查找

通过 `getPRFromDB()` 从 bbolt 查找 PRRecord：
1. 索引查找（`GetPRByIndex`，快速路径）
2. 直接 key 查找（`{repoGroup}#{prID}`）
3. repoGroup prefix 扫描（兜底）

### Step 2: 冲突处理（tryAutoRebase）

```go
if pr.HasConflict && mq.Expression == "" {
    if c.tryAutoRebase(ctx, pr, group) {
        pr.HasConflict = false
    } else {
        return false, nil  // 跳过
    }
}
```

`tryAutoRebase` 流程：
1. 获取 PR BranchInfo（head/base branch）
2. 检查 `MaintainerCanModify`（必须为 true）
3. 调用 `gitutil.Rebase()` 自动变基
4. 成功 → `HasConflict = false`；失败 → 返回 `false`（不阻塞队列）

### Step 3: 审批检查

- `fetchApprovals` 从平台 API 获取审批人列表
- 计算 core contributor 审批数（`CoreContributors` 集合匹配）
- 失败重试：3 次，transient 错误指数退避

### Step 4: CI 检查

- 当 `CICheckRequired = true` 且 CIProvider 已配置时
- 获取 PR 最新 commit 的 CI 状态
- 失败重试：transient 错误转为 `TransientError`

### Step 5: 表达式求值

当配置了 `Expression`（如 `"approvals >= 2 AND ci == 'success'"`）时，使用表达式引擎求值，跳过默认的逻辑判断。

### Step 6: 回退逻辑

无 Expression 时，回退到默认判断：
- `len(approvals) >= RequiredApprovals`（审批数达标）
- `ciStatus == "success"` 或 `"none"`（CI 通过或无 CI）

---

## 4. 表达式引擎

位于 `daemon/queue/expr.go`。

### 操作符

| 操作符 | 说明 |
|--------|------|
| `AND` | 逻辑与 |
| `OR` | 逻辑或 |
| `NOT` | 逻辑非 |
| `==` | 相等 |
| `!=` | 不等 |
| `>=` / `<=` / `>` / `<` | 数值比较 |
| `IN` | 成员检查（右侧必须是 `map[string]bool`） |

括号 `()` 支持分组。

### 变量

| 变量 | 类型 | 说明 |
|------|------|------|
| `approvals` | int | 审批人数 |
| `required` | int | 所需审批数 |
| `ci` | string | CI 状态（success/pending/failure/none） |
| `conflict` | bool | 是否有冲突 |
| `draft` | bool | 是否为 Draft PR |
| `core_approved` | int | Core contributor 审批数 |
| `author` | string | PR 作者 |
| `age_hours` | float64 | PR 存在时间（小时） |
| `label` | map[string]bool | PR 标签集合 |

### 示例表达式

```
approvals >= 2 AND ci == 'success'
approvals >= 1 AND NOT conflict
approvals >= 1 AND (label IN "urgent" OR core_approved >= 1)
```

---

## 5. 定时合并

`AddToQueueScheduled(pr, scheduleAt)` 将 PR 加入队列并设置 `ScheduleAt` 时间。

```go
func (m *Manager) AddToQueueScheduled(pr *models.PRRecord, scheduleAt time.Time) error
```

- `scheduleAt` 为零值时立即入队
- `CheckQueue` 中跳过 `ScheduleAt.After(now)` 的项
- 适用于预定的合并窗口

---

## 6. 串行验证 Worker

位于 `daemon/queue/serial_worker.go`。

### 状态机

```
validating → rebasing → waiting_ci → ci_running → ready → mergeable
                                                          
任何步骤失败 → validation_failed
```

| 状态 | 动作 |
|------|------|
| `validating` | 开始 rebase：gitutil.RebaseAndPush |
| `rebasing` | 检查 rebase 超时（10 分钟） |
| `waiting_ci` | 查询 CI 状态 → pending 转为 ci_running，success 转为 ready |
| `ci_running` | 轮询 CI 状态（超时 30 分钟） |
| `ready` | `markMergeable`: 标记 `Status = "ready"`，等待合并 |

### 作用

在合并前串行执行 rebase + CI 验证，防止 post-merge CI 失败。存储于独立的 `serial_queue` bucket。

---

## 7. 恢复机制

`Recover()` 在 daemon 启动时执行，扫描卡在 `merging` 或 `checking` 状态的队列项：

1. 遍历 `queue_items` bucket
2. 对每项状态为 `merging`/`checking` 的：
   - 通过 `FindPRByID` 验证 PR 是否已合并
   - 如果已在平台合并 → 直接从队列删除
   - 否则 → 重置为 `waiting`，清除 FailureReason
3. 输出恢复计数日志

此机制处理 daemon 崩溃后残留的 inflight 队列项。
