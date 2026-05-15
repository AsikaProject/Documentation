# 事件总线与 Actor 系统

## 1. 事件总线

事件总线位于 `common/events/bus.go`，是 daemon 内部所有事件的统一传输通道。

### Bus 结构

```go
type Bus struct {
    subscribers []chan Event
    mu          sync.RWMutex
}
```

- `subscribers` — 订阅者 channel 切片
- `mu` — 读写锁，保护 subscribers 并发安全

### 核心操作

| 操作 | 行为 |
|------|------|
| `Subscribe()` | 创建缓冲 channel（cap=100），追加到 subscribers 列表 |
| `Unsubscribe(ch)` | 从 subscribers 列表移除指定 channel |
| `Publish(e)` | 遍历所有 subscribers，非阻塞发送；channel 满则丢弃并 warn 日志 |

非阻塞发送（`select { case ch <- e: default: }`）防止慢订阅者阻塞其他订阅者。

### 16 种事件类型

| 常量 | 值 | 触发场景 |
|------|----|---------|
| `EventPROpened` | `pr_opened` | PR 被创建 |
| `EventPRClosed` | `pr_closed` | PR 被关闭 |
| `EventPRMerged` | `pr_merged` | PR 被合并 |
| `EventPRApproved` | `pr_approved` | PR 获得审批 |
| `EventPRLabeled` | `pr_labeled` | PR 标签变动 |
| `EventPRSynced` | `pr_synced` | PR 同步完成 |
| `EventPRReopened` | `pr_reopened` | PR 被重新打开 |
| `EventPRComment` | `pr_comment` | PR 新评论 |
| `EventSpamDetected` | `spam_detected` | 垃圾 PR 检测 |
| `EventBranchDeleted` | `branch_deleted` | 分支被删除 |
| `EventSyncCompleted` | `sync_completed` | 跨平台同步成功 |
| `EventSyncFailed` | `sync_failed` | 跨平台同步失败 |
| `EventPRReverted` | `pr_reverted` | PR 被回退 |
| `EventNotificationEscalated` | `notification_escalated` | 通知升级 |
| `EventBranchPushed` | `branch_pushed` | 分支推送 |
| `EventTagPushed` | `tag_pushed` | 标签推送 |

### Event 结构

```go
type Event struct {
    Type      EventType
    RepoGroup string
    Platform  string
    PR        *models.PRRecord
    Timestamp time.Time
    Payload   interface{}
}
```

`Payload` 用于携带事件附加数据，如 `*models.PRCommentPayload`。

---

## 2. Consumer

位于 `daemon/consumer/consumer.go`。Consumer 订阅事件总线，按事件类型 dispatch 到 Worker Pool。

### 结构

```go
type Consumer struct {
    cfg          *models.Config
    clients      map[platforms.PlatformType]platforms.PlatformClient
    labeler      *labeler.Labeler
    reviewer     *reviewer.Reviewer
    syncer       *syncer.Syncer
    spamDetector *syncer.SpamDetector
    queue        *queue.Manager
    staleMgr     *stale.Manager
    stop         chan struct{}
    ctx          context.Context
    cancel       context.CancelFunc
    writer       *writerActor
    workers      *workerPool
}
```

### dispatch 路由表

| 事件类型 | 处理器 |
|----------|--------|
| `EventPROpened` | `handlePROpened` |
| `EventPRClosed` | `handlePRClosed` |
| `EventPRMerged` | `handlePRMerged` |
| `EventPRApproved` | `handlePRApproved` |
| `EventPRReopened` | `handlePRReopened` |
| `EventPRReverted` | `handlePRReverted` |
| `EventSpamDetected` | `handleSpamDetected` |
| `EventPRComment` | `handlePRComment` |
| `EventPRLabeled` | `handlePRLabeled` |
| `EventBranchDeleted` | `handleBranchDeleted` |
| `EventSyncCompleted` | log info（无 handler） |
| `EventSyncFailed` | log error（无 handler） |

所有事件处理通过 `c.workers.Submit(func() { ... })` 提交到 Worker Pool，实现异步并发放大。

---

## 3. Actor 系统

### 架构总览

```mermaid
graph LR
    Publisher -->|"Event Bus [100 buffer]"| Dispatcher
    Dispatcher --> WorkerPool
    subgraph WorkerPool[Worker Pool min=2..max=8]
        W1[Worker 1]
        W2[Worker 2]
        WN[Worker N]
    end
    WorkerPool --> WriterActor
    WriterActor --> BBolt[(bbolt)]
    
    style Dispatcher fill:#4a9,color:#fff
    style WriterActor fill:#e94,color:#fff
    style BBolt fill:#888,color:#fff
```

### 3.1 Event Dispatcher

- 单个 goroutine，从 event bus channel 读取事件
- 调用 `c.dispatch(event)` 按事件类型路由到 Worker Pool
- panic 恢复：`recover()` 防止单次 panic 导致整个 goroutine 退出

### 3.2 Worker Pool

位于 `daemon/consumer/pool.go`，动态伸缩的 goroutine 池。

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `minWorkers` | 2 | 最小 goroutine 数 |
| `maxWorkers` | 8 | 最大 goroutine 数 |
| `scaleUpPct` | 75% | channel 利用率 >= 75% 时扩容 |
| `scaleDownPct` | 25% | channel 利用率 <= 25% 时缩容 |
| `cooldown` | 30s | 扩缩容冷却时间，防止抖动 |
| `StatsInterval` | 30s | 调整循环间隔 |

- task channel 缓冲大小 = `maxWorkers * 4`
- `adjustLoop` 每 30s 检查 channel 利用率，决定扩缩容
- 缩容时取消最后一个 worker 的 context goroutine
- `poolMetrics` 跟踪 workers/totalTasks/activeTasks/utilization/scaleUpEvents/scaleDownEvents/goroutines
- 配置通过 `UpdateConfig()` 支持运行时热更新

### 3.3 Writer Actor

位于 `daemon/consumer/writer.go`，串行化所有 bbolt 写入。

| 参数 | 值 |
|------|-----|
| buffer | 256 |
| 最大重启 | 3 次 |

- 单个 goroutine 从 `requests` channel 读取 writeRequest
- 每个 write 请求串行执行 `db.PutPRWithIndex`
- panic 恢复：自动重启 goroutine，最多 3 次
- `write()` 方法通过双 select 实现: 提交请求 → 等待结果 / 停止信号

```go
select {
case w.requests <- req:
    select {
    case err := <-req.result:
        return err
    case <-w.stop:
        return fmt.Errorf("writer actor stopped")
    }
case <-w.stop:
    return fmt.Errorf("writer actor stopped")
}
```

syncRecordWriter 适配器将 syncer 的 `WriteSyncRecord` 调用路由到 writer actor。

### 流程总图

```
Publisher → [100 buffer] → Event Dispatcher → Worker Pool (min..max goroutines, dynamic)
                                               ↓
                                         Writer Actor (bbolt)
```

---

## 4. Chat-ops 命令

PR 评论中以 `/` 开头的命令由 `handlePRComment` 处理。

| 命令 | 处理器 | 说明 |
|------|--------|------|
| `/approve` | `cmdApprove` | 批准 PR |
| `/close` | `cmdClose` | 关闭 PR |
| `/reopen` | `cmdReopen` | 重新打开 PR |
| `/merge` | `cmdMerge` | 合并 PR（使用平台默认合并方式） |
| `/spam` | `cmdSpam` | 标记为垃圾 PR（触发 spamDetector + 关闭） |
| `/rebase` | `cmdRebase` | （暂未实现） |
| `/cherry-pick` | `cmdCherryPick` | （暂未实现） |
| `/queue` | `cmdQueue` | 加入合并队列 |
| `/recheck` | `cmdRecheck` | 触发队列重新检查 |
| `/help` | — | 列出所有可用命令 |

执行结果以 `@commentAuthor result` 格式回复到 PR 评论。
