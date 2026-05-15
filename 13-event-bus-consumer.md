# 事件总线与事件消费系统

## 概述

Asika 的事件系统采用**发布-订阅**架构，通过全局事件总线（Event Bus）在系统各组件之间传递异步事件。事件消费者（Event Consumer）从总线读取事件，经由分发器（Dispatcher）路由到动态工作池（Worker Pool），再由序列化写入 Actor（Writer Actor）持久化到 bbolt 数据库。这套架构实现了事件驱动、异步解耦、自适应并发和串行无竞争写入。

### 完整数据管道

```
┌──────────┐   ┌───────────────────┐   ┌──────────────────┐   ┌──────────────────┐   ┌────────────────┐   ┌──────────┐
│ Publisher │──▶│ Event Bus (Bus)  │──▶│ Event Dispatcher │──▶│  Worker Pool     │──▶│  Writer Actor  │──▶│  bbolt   │
│ (Webhook) │   │ subscribers[]    │   │ single goroutine │   │  min=2 max=8     │   │  buffer=256    │   │   DB     │
│ (Poller)  │   │ cap=100 per chan │   │ panic recover    │   │  dynamic scaling │   │  single writer  │   │          │
│ (Syncer)  │   │ non-blocking     │   │                  │   │  cooldown=30s    │   │  panic x3 max   │   │          │
└──────────┘   └───────────────────┘   └──────────────────┘   └──────────────────┘   └────────────────┘   └──────────┘
```

```mermaid
graph LR
    subgraph 事件源
        WH[Webhook]
        PO[Poller]
        SD[SpamDetector]
        SY[Syncer]
    end
    subgraph 事件总线
        EB[Event Bus<br/>cap=100<br/>非阻塞广播]
    end
    subgraph 消费层
        DISP[Event Dispatcher<br/>1 goroutine]
        WP[Worker Pool<br/>2-8 workers]
    end
    subgraph 写入层
        WA[Writer Actor<br/>buffer=256<br/>串行化写入]
    end
    subgraph 存储
        DB[bbolt]
    end
    WH -->|Publish| EB
    PO -->|Publish| EB
    SD -->|Publish| EB
    SY -->|Publish| EB
    EB -->|Subscribe ch| DISP
    DISP -->|Submit| WP
    WP -->|writeRequest| WA
    WA -->|PutPRWithIndex| DB
    style EB fill:#4a90d9,color:#fff
    style DISP fill:#7b68ee,color:#fff
    style WP fill:#2ecc71,color:#fff
    style WA fill:#e74c3c,color:#fff
    style DB fill:#95a5a6,color:#fff
```

管道每一层的职责：
- **事件源层**：Webhook 处理器、定时轮询器(Poller)、垃圾检测器(SpamDetector)、跨平台同步器(Syncer) 通过 `events.Publish()` 向总线投递事件
- **事件总线层**：维护订阅者 channel 列表，每个 channel 容量 100；非阻塞发送保证慢消费者不影响系统
- **消费层**：Event Dispatcher 单 goroutine 专职读取 channel，按事件类型路由到 Worker Pool
- **工作池层**：自适应缩放的工作 goroutine 池，并发执行业务 handler
- **写入层**：Writer Actor 单 goroutine 串行化处理所有 bbolt 写入，消除写竞争
- **存储层**：bbolt 键值数据库，存储 PR 记录和索引

---

## 一、事件总线

### 1.1 核心结构

事件总线定义在 `common/events/bus.go`，代码极其精简但功能完备：

```go
type Bus struct {
    subscribers []chan Event
    mu          sync.RWMutex
}
```

- `subscribers` — 订阅者列表，每个订阅者持有一个带缓冲的 `chan Event`
- `mu` — 读写锁，保障并发安全

全局单例 `globalBus` 通过 `Init()` 或 `InitWithBus()` 初始化。

### 1.2 订阅机制

```go
func Subscribe() <-chan Event {
    ch := make(chan Event, 100)
    globalBus.mu.Lock()
    globalBus.subscribers = append(globalBus.subscribers, ch)
    globalBus.mu.Unlock()
    return ch
}
```

每次订阅创建一个 **容量为 100** 的缓冲 channel，追加到订阅者列表。缓冲 100 意味着在消费者处理速度跟不上时，可以暂存最多 100 个事件而不阻塞发布者。

**取消订阅**通过 `Unsubscribe()` 实现：遍历列表，找到对应 channel 后删除。

### 1.3 发布机制

```go
func Publish(e Event) {
    globalBus.mu.RLock()
    defer globalBus.mu.RUnlock()
    for _, ch := range globalBus.subscribers {
        select {
        case ch <- e:
        default:
            slog.Warn("event dropped: subscriber channel full", "event_type", e.Type)
        }
    }
}
```

关键设计：**非阻塞广播**。每个订阅者都会收到事件，但如果某订阅者的 channel 已满（缓冲 100 耗尽），该事件**被丢弃**并记录 warn 日志。这防止了慢速消费者阻塞整个系统。

### 1.4 Event 结构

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

每个事件携带类型、所属仓库组、平台来源、关联的 PR 记录、时间戳和可选的附加负载。

### 1.5 16 种事件类型

| 事件常量 | 字符串值 | 触发场景 | 消费者处理 |
|----------|----------|----------|-----------|
| `EventPROpened` | `pr_opened` | 新 PR 提交/Webhook 到达 | handlePROpened |
| `EventPRClosed` | `pr_closed` | PR 被关闭 | handlePRClosed |
| `EventPRMerged` | `pr_merged` | PR 被合并 | handlePRMerged |
| `EventPRApproved` | `pr_approved` | PR 获得审批 | handlePRApproved |
| `EventPRLabeled` | `pr_labeled` | PR 被标记标签 | handlePRLabeled |
| `EventPRSynced` | `pr_synced` | PR 同步完成 | 暂无独立 handler |
| `EventPRReopened` | `pr_reopened` | PR 重新打开或从垃圾状态恢复 | handlePRReopened |
| `EventPRComment` | `pr_comment` | PR 上收到评论 | handlePRComment |
| `EventSpamDetected` | `spam_detected` | SpamDetector 检测到垃圾 PR | handleSpamDetected |
| `EventBranchDeleted` | `branch_deleted` | 分支被删除 | handleBranchDeleted |
| `EventSyncCompleted` | `sync_completed` | 跨平台同步成功 | 仅日志记录 |
| `EventSyncFailed` | `sync_failed` | 跨平台同步失败 | 仅日志记录 |
| `EventPRReverted` | `pr_reverted` | PR 被回退 | handlePRReverted |
| `EventNotificationEscalated` | `notification_escalated` | 通知升级（超时未审核） | 暂无独立 handler |
| `EventBranchPushed` | `branch_pushed` | 分支推送 | 暂无独立 handler |
| `EventTagPushed` | `tag_pushed` | 标签推送 | 暂无独立 handler |

辅助函数 `PublishPR()` 封装了创建 `Event` 并发布的常用模式，自动设置 `Timestamp`。

### 1.6 Subscribe/Publish 内部机制

```mermaid
sequenceDiagram
    participant SubA as 订阅者 A<br/>Feed Subscriber
    participant SubB as 订阅者 B<br/>Event Consumer
    participant Bus as Event Bus<br/>globalBus
    participant Pub as 发布者<br/>Webhook/Poller

    Note over Bus: Init() 创建空 subscribers 列表

    SubA->>Bus: Subscribe() <br/>ch = make(chan Event, 100)
    Bus-->>SubA: return ch
    Note over Bus: subscribers = [chA]

    SubB->>Bus: Subscribe() <br/>ch = make(chan Event, 100)
    Bus-->>SubB: return ch
    Note over Bus: subscribers = [chA, chB]

    Pub->>Bus: Publish(event)
    Note over Bus: mu.RLock()<br/>遍历 subscribers
    Bus->>SubA: chA <- event (select)
    Bus->>SubB: chB <- event (select)
    Note over Bus: mu.RUnlock()

    SubA-->>Bus: chA 已满? → default: log warn "event dropped"
    SubB-->>Bus: chB 接收成功

    Pub->>Bus: PublishPR(pr_opened, ...)
    Note over Bus: 构造 Event{Type, RepoGroup, Platform, PR, Timestamp, Payload}<br/>调用 Publish()
```

关键设计细节：
1. **读锁广播**：`Publish()` 使用 `RLock`，允许多个发布者同时发送
2. **select-default 模式**：每个 channel 的发送使用非阻塞 select，channel 满时走 default 分支
3. **丢弃记录**：丢弃事件时记录 `slog.Warn("event dropped", "event_type", ...)`，便于运维发现慢消费者
4. **取消订阅**：`Unsubscribe()` 通过指针比较找到对应 channel 并从切片中删除，时间复杂度 O(n)
5. **无消息持久化**：事件总线完全基于内存，进程重启后事件丢失——这是有意设计，关键状态由 bbolt 持久化

### 1.7 16 种事件类型的触发场景详解

事件类型覆盖了 PR 的完整生命周期、系统内部事件和代码管理操作：

**PR 生命周期事件**（6 种）：

| 事件 | 触发场景 | 发布者 | 消费者行为 |
|------|---------|--------|-----------|
| `pr_opened` | 用户创建新 PR；Webhook 推送 `pull_request.opened`；Poller 首次发现 PR | Webhook/Poller | 生成 UUID、写入 DB、启动 Labeler + Reviewer + 链接解析 |
| `pr_closed` | 用户关闭 PR 未合并；Webhook `pull_request.closed` 且 merged=false | Webhook/Poller | 设置 State=closed、更新事件历史、写入 DB |
| `pr_merged` | PR 被合并；Webhook `pull_request.closed` 且 merged=true | Webhook/Poller | 设置 State=merged、触发 Cross-Platform Syncer、通知跨空间依赖 |
| `pr_reopened` | 关闭的 PR 重新打开；Webhook `pull_request.reopened`；管理员从垃圾状态恢复 | Webhook/Poller/P管理员 | 重置 State=open、清除 SpamFlag、重新触发同步 |
| `pr_approved` | PR 获得审批；Webhook `pull_request_review.submitted` 且 state=approved | Webhook | 将 PR 加入合并队列 `queue.AddToQueue()` |
| `pr_labeled` | 标签被添加/修改；Webhook `pull_request.labeled` | Webhook/Labeler | 提取标签名、更新 PR 标签列表（去重）、写入 DB |

**同步与系统事件**（4 种）：

| 事件 | 触发场景 | 发布者 | 消费者行为 |
|------|---------|--------|-----------|
| `sync_completed` | 跨平台同步成功完成 | Syncer | 仅记录 INFO 日志 |
| `sync_failed` | 跨平台同步失败（网络/API 错误） | Syncer | 仅记录 ERROR 日志 |
| `spam_detected` | SpamDetector 检测到垃圾 PR（标题关键词匹配/作者频率超限） | SpamDetector | 标记 SpamFlag=true、异步关闭远程 PR、发送通知 |
| `pr_reverted` | PR 变更被回退 | Syncer | 预留 handler，当前仅记录日志 |

**代码库操作事件**（4 种）：

| 事件 | 触发场景 | 发布者 | 消费者行为 |
|------|---------|--------|-----------|
| `branch_deleted` | 分支被删除（webhook/手动） | Webhook | 异步同步分支删除到所有目标平台 |
| `branch_pushed` | 分支推送新提交 | Webhook | 暂无独立 handler（预留） |
| `tag_pushed` | 标签被推送 | Webhook | 暂无独立 handler（预留） |
| `pr_synced` | PR 数据同步完成 | Syncer | 暂无独立 handler（预留） |

**互动与通知事件**（2 种）：

| 事件 | 触发场景 | 发布者 | 消费者行为 |
|------|---------|--------|-----------|
| `pr_comment` | PR 上收到评论；Webhook `issue_comment.created` | Webhook | 解析 Chat-Ops 命令、路由到对应处理函数、回复结果 |
| `notification_escalated` | 审批超时未完成，通知升级到更高层级 | Escalation Worker | 暂无独立 handler（预留） |

---

## 二、事件消费者 (Consumer)

### 2.1 整体架构

```
┌─────────────┐   ┌──────────────────────┐   ┌───────────────────┐   ┌──────────────┐
│  Publisher  │──▶│  Event Bus (Buffer)  │──▶│  Event Dispatch   │──▶│  Worker Pool │
│  (webhook)  │   │  cap=100 per sub     │   │  (single goroutine)│   │  (2-8 workers)│
└─────────────┘   └──────────────────────┘   └───────────────────┘   └──────┬───────┘
      │                                                                     │
      │   ┌──────────────┐   ┌───────────────────┐   ┌──────────────┐       │
      │   │  SpamDetector │   │  Stale Manager    │   │  Reviewer    │       │
      │   └──────────────┘   └───────────────────┘   └──────────────┘       │
      │   ┌──────────────┐   ┌───────────────────┐                          │
      │   │  Labeler     │   │  Cross-Platform   │                          │
      │   └──────────────┘   │  Syncer           │                          │
      │                      └───────────────────┘                          │
      │                                                                     │
      │                                                             ┌───────▼────────┐
      │                                                             │  Writer Actor  │
      │                                                             │  (single, buf=256)│
      │                                                             └───────┬────────┘
      │                                                                     │
      │                                                             ┌───────▼────────┐
      │                                                             │  bbolt DB      │
      │                                                             └────────────────┘
```

### 2.2 Consumer 结构

定义在 `daemon/consumer/consumer.go`：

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

    writer  *writerActor   // 串行写入 Actor
    workers *workerPool    // 动态工作池
    stop    chan struct{}
    ctx     context.Context
    cancel  context.CancelFunc
}
```

持有所有子系统的引用，是事件处理的中心枢纽。

### 2.3 Start() — 启动消费循环

```go
func (c *Consumer) Start() {
    c.Stop()  // 先停止旧的
    // 重新初始化
    c.writer = newWriterActor(256)
    c.workers = newWorkerPool(poolCfg)
    ch := events.Subscribe()  // 订阅事件总线
    go func() {
        defer func() {
            if r := recover(); r != nil {
                slog.Error("event consumer panic recovered", "error", r)
            }
        }()
        for {
            select {
            case event, ok := <-ch:
                if !ok { return }
                c.dispatch(event)
            case <-c.stop:
                return
            }
        }
    }()
}
```

启动流程：
1. 安全停止之前的运行实例（幂等设计）
2. 重建 Writer Actor（buffer=256）
3. 重建 Worker Pool（基于配置或默认值 min=2 max=8）
4. 订阅事件总线获得 channel
5. 启动单个 goroutine 专职从 channel 读取并分发事件
6. panic 恢复机制防止意外崩溃

### 2.4 dispatch() — 事件路由

`dispatch()` 是事件的路由入口，根据事件类型将处理任务**提交到 Worker Pool**：

```go
func (c *Consumer) dispatch(event events.Event) {
    switch event.Type {
    case events.EventPROpened:
        c.workers.Submit(func() { c.handlePROpened(event) })
    case events.EventPRClosed:
        c.workers.Submit(func() { c.handlePRClosed(event) })
    // ... 每个事件类型对应一个 Submit 调用
    }
}
```

设计要点：
- 所有 handler 都在 Worker Pool 中执行，不会阻塞 dispatch goroutine
- EventSyncCompleted 和 EventSyncFailed 直接在 dispatch 中日志记录，不提交到池
- 每个 handler 以闭包形式捕获 event

### 2.5 Dispatch 事件路由流程

```mermaid
flowchart TD
    A[dispatch(event)] --> B{event.Type?}
    
    B -->|pr_opened| C[Submit → handlePROpened]
    B -->|pr_closed| D[Submit → handlePRClosed]
    B -->|pr_merged| E[Submit → handlePRMerged]
    B -->|pr_approved| F[Submit → handlePRApproved]
    B -->|pr_reopened| G[Submit → handlePRReopened]
    B -->|pr_reverted| H[Submit → handlePRReverted]
    B -->|spam_detected| I[Submit → handleSpamDetected]
    B -->|pr_comment| J[Submit → handlePRComment]
    B -->|pr_labeled| K[Submit → handlePRLabeled]
    B -->|branch_deleted| L[Submit → handleBranchDeleted]
    B -->|sync_completed| M[日志记录: sync completed]
    B -->|sync_failed| N[日志记录: sync failed]
    B -->|其他| O[无操作<br/>pr_synced/notification_escalated<br/>branch_pushed/tag_pushed]

    C --> P[Worker Pool 执行]
    D --> P
    E --> P
    F --> P
    G --> P
    H --> P
    I --> P
    J --> P
    K --> P
    L --> P
    
    M --> Q[不提交 Worker Pool]
    N --> Q

    style A fill:#7b68ee,color:#fff
    style B fill:#f39c12,color:#fff
    style P fill:#2ecc71,color:#fff
    style Q fill:#95a5a6,color:#fff
```

路由规则说明：
- **同步事件**（`sync_completed`、`sync_failed`）直接在 dispatch goroutine 中记录日志，不占用 Worker Pool 资源
- **预留事件**（`pr_synced`、`notification_escalated`、`branch_pushed`、`tag_pushed`）当前无 handler，不会提交到 Worker Pool
- **所有其他事件**通过 `c.workers.Submit(func())` 异步提交，dispatch goroutine 立即返回
- Worker Pool 的 task channel 提供天然背压——当池满时 dispatch 仍然可以继续读取 channel

### 2.6 各 Handler 详细行为

#### handlePROpened
1. 为 PR 生成 UUID（如果为空）
2. 设置 `CreatedAt` 和 `UpdatedAt`
3. 追加 "opened" 事件到 PR 历史
4. 通过 Writer Actor 更新 bbolt
5. 异步启动 Labeler（带 panic 恢复）
6. 异步启动 Reviewer 自动分配（带 panic 恢复）
7. 驱动 Stale Manager 活动记录
8. 异步解析 PR 文本中的 Issue 引用链接（Fixes/Closes/Resolves）

#### handlePRClosed
1. 设置 PR 状态为 `"closed"`
2. 更新时间戳和事件历史
3. 写入 bbolt

#### handlePRMerged
1. 设置 PR 状态为 `"merged"`
2. 写入 bbolt
3. 异步启动 Cross-Platform Syncer（10 分钟超时）
4. 异步通知跨空间依赖
5. 异步更新栈成员状态

#### handlePRApproved
1. 调用 `queue.AddToQueue(pr)` 将 PR 加入合并队列

#### handlePRReopened
1. 重置状态为 `"open"`，清除垃圾标记
2. 写入 bbolt
3. 驱动 Stale Manager
4. 异步重新触发跨平台同步（垃圾恢复场景）

#### handleSpamDetected
1. 标记 `SpamFlag = true`
2. 写入 bbolt
3. 异步调用 `spamDetector.HandleSpamWithContext()`（30 秒超时）关闭远程 PR 并发送通知

#### handlePRComment
1. 解析评论负载
2. 检查是否以 `/` 开头（Chat-ops 命令）
3. 根据命令词路由到对应的执行方法
4. 将执行结果作为评论回复到 PR

#### handlePRLabeled
1. 从 Payload 提取标签名
2. 追加到 PR 标签列表（去重）
3. 写入 bbolt

#### handlePRReverted
1. 仅日志记录（预留）

#### handleBranchDeleted
1. 从 Payload 提取分支名
2. 异步调用 `syncer.SyncBranchDeletion()` 同步到所有目标平台

---

## 三、Actor 系统

### 3.1 完整 Actor 数据流

```mermaid
graph LR
    subgraph 事件源
        WH[Webhook 处理器]
        PO[轮询器 Poller]
        SD[Spam Detector]
        SY[Syncer]
    end

    subgraph 事件总线
        EB[Event Bus<br/>subscribers: []chan Event<br/>cap=100 per sub]
    end

    subgraph 消费者
        ED[Event Dispatcher<br/>单 Goroutine]
    end

    subgraph 工作池
        WP[Worker Pool<br/>min=2 max=8]
        W1[Worker 1]
        W2[Worker 2]
        WN[Worker N]
    end

    subgraph 串行写入
        WA[Writer Actor<br/>buffer=256<br/>panic 恢复 x3]
    end

    subgraph 持久化
        BB[bbolt DB]
    end

    WH -->|Publish| EB
    PO -->|Publish| EB
    SD -->|Publish| EB
    SY -->|Publish| EB

    EB -->|Subscribe<br/>channel| ED
    ED -->|Submit task| WP
    WP -->|goroutine| W1
    WP -->|goroutine| W2
    WP -->|goroutine| WN

    W1 -->|writeRequest<br/>channel| WA
    W2 -->|writeRequest| WA
    WN -->|writeRequest| WA
    WA -->|PutPRWithIndex| BB

    style EB fill:#4a90d9,color:#fff
    style ED fill:#7b68ee,color:#fff
    style WP fill:#2ecc71,color:#fff
    style WA fill:#e74c3c,color:#fff
    style BB fill:#95a5a6,color:#fff
```

### 3.2 Event Dispatcher — 单 Goroutine 调度器

Event Dispatcher 没有独立的结构体，而是 Consumer 的 `Start()` 方法中启动的一个 goroutine：

```
for {
    select {
    case event, ok := <-ch:   // 从事件总线 channel 读取
        c.dispatch(event)     // 路由到对应 handler，提交到 Worker Pool
    case <-c.stop:
        return
    }
}
```

设计理由：
- **单线程读取**保证事件消费顺序（先到先分发）
- **非阻塞提交**到 Worker Pool，不会因为池满而阻塞
- **panic 保护**：defer recover 捕获意外崩溃

### 3.3 Worker Pool — 动态缩放工作池

Worker Pool 定义在 `daemon/consumer/pool.go`，是整个系统的并发控制核心。

#### 数据结构

```go
type workerPool struct {
    tasks   chan func()          // 任务队列
    stop    chan struct{}
    wg      sync.WaitGroup
    metrics *poolMetrics         // 运行时指标
    cfg     atomic.Value        // 可热更新的配置

    minWorkers   int            // 最小工作者数（默认 2）
    maxWorkers   int            // 最大工作者数（默认 8）
    scaleUpPct   int            // 扩容阈值百分比（默认 75%）
    scaleDownPct int            // 缩容阈值百分比（默认 25%）
    cooldown     time.Duration  // 冷却时间（默认 30 秒）

    mu         sync.Mutex
    cancels    []context.CancelFunc  // 用于停止特定 worker 的 cancel 函数
    lastScaled time.Time             // 上次缩放时间
}
```

#### 启动与初始化

创建 Worker Pool 时：
1. 创建缓冲 `MaxWorkers * 4` 的任务 channel
2. 启动 `MinWorkers`（默认 2）个 worker goroutine
3. 启动 `adjustLoop()` 协程定期执行缩放

```go
func newWorkerPool(cfg models.WorkerPoolConfig) *workerPool {
    w := &workerPool{
        tasks:   make(chan func(), cfg.MaxWorkers*4),
        metrics: &poolMetrics{},
    }
    for i := 0; i < cfg.MinWorkers; i++ {
        w.spawnWorker()   // 启动初始 worker
    }
    go w.adjustLoop()     // 启动缩放循环
    return w
}
```

#### Worker 生命周期

每个 worker 是一个长期运行的 goroutine：

```go
go func() {
    defer w.wg.Done()
    defer w.metrics.workers.Add(-1)
    for {
        select {
        case <-ctx.Done():    // 被缩容取消
            return
        case <-w.stop:        // 池被关闭，drain 剩余任务
            for {
                select {
                case task, ok := <-w.tasks:
                    if !ok { return }
                    w.exec(task)
                default:
                    return
                }
            }
        case task, ok := <-w.tasks:
            if !ok { return }
            w.exec(task)       // 执行任务
        }
    }
}()
```

Worker 通过 `context.WithCancel` 的 cancel 函数来停止。缩容时调用最后一个 cancel 函数优雅退出。

#### 动态缩放算法

```mermaid
flowchart TD
    A[adjust 30s 定时触发] --> B{cap == 0?}
    B -->|yes| END((跳过))
    B -->|no| C[计算利用率 pct = len(tasks) / cap * 100]
    C --> D{距上次缩放 >= cooldown?}
    D -->|no| END
    D -->|yes| E{pct >= scaleUpPct<br/>&& workers < maxWorkers?}
    E -->|yes| F[执行扩容<br/>spawnWorker]
    F --> G[记录缩放时间]
    G --> END
    E -->|no| H{pct <= scaleDownPct<br/>&& workers > minWorkers?}
    H -->|yes| I[执行缩容<br/>取消最后一个 worker]
    I --> G
    H -->|no| END
```

```go
func (w *workerPool) adjust() {
    cap_ := cap(w.tasks)
    used := len(w.tasks)
    pct := (used * 100) / cap_

    if !canScale { return }  // 冷却中

    if pct >= scaleUpPct && currentWorkers < maxWorkers {
        spawnWorker()
        scaleUpEvents++
        return
    }

    if pct <= scaleDownPct && currentWorkers > minWorkers {
        cancelLastWorker()
        scaleDownEvents++
    }
}
```

**缩放阈值**：
- `scale_up_pct = 75%`：当任务队列利用率 ≥75% 时，增加一个 worker
- `scale_down_pct = 25%`：当任务队列利用率 ≤25% 时，减少一个 worker
- `cooldown = 30s`：两次缩放之间至少间隔 30 秒，防止抖动

**默认配置**：
```toml
[worker_pool]
min_workers = 2
max_workers = 8
scale_up_pct = 75
scale_down_pct = 25
cooldown_secs = 30
stats_interval = "30s"
```

#### 缩放场景示例

```mermaid
sequenceDiagram
    participant Load as 负载
    participant Pool as 工作池
    participant W1 as Worker 1
    participant W2 as Worker 2
    participant W3 as Worker 3
    participant Msg as 指标

    Note over Pool: 初始 2 workers, 利用率 20%
    Load->>Pool: 突发 50 个事件
    Pool->>Pool: 队列利用率→80%
    Msg->>Pool: adjust 触发
    Pool->>W3: spawn worker 3
    Note over Pool: 利用率降至 50%

    Load->>Pool: 持续高负载
    Note over Pool: 利用率持续 >75%
    Msg->>Pool: adjust 触发
    Pool->>W3: worker 4 ... 直到 max=8

    Note over Pool: 负载消退
    Msg->>Pool: adjust 触发, 利用率 20%
    Pool->>W3: cancel worker 8
    Note over Pool: 利用率 30%
    Msg->>Pool: 30s 后 adjust 触发, 利用率 15%
    Pool->>W3: cancel worker 7
    Note over Pool: 最终回到 min=2
```

#### 指标追踪

```go
type poolMetrics struct {
    workers         atomic.Int32  // 当前 worker 数
    totalTasks      atomic.Uint64 // 累计处理任务数
    activeTasks     atomic.Int32  // 当前活跃任务数
    utilization     atomic.Int32  // 队列利用率百分比
    scaleUpEvents   atomic.Uint64 // 扩容次数
    scaleDownEvents atomic.Uint64 // 缩容次数
}
```

`snapshot()` 返回完整指标快照（含 `runtime.NumGoroutine()`），暴露给监控端点。

### 3.4 Writer Actor — 串行化 bbolt 写入

Writer Actor 定义在 `daemon/consumer/writer.go`，是保证 bbolt 写入顺序的关键组件。

#### 设计动机

bbolt 要求同一时刻只能有一个读写事务。如果多个 goroutine 同时调用 `db.Put`，会导致锁竞争和事务冲突。Writer Actor 将所有写入请求序列化到单个 goroutine 处理，彻底消除写竞争。

#### 数据结构

```go
type writeRequest struct {
    key       string
    value     []byte
    prID      string
    repoGroup string
    prNumber  int
    result    chan error       // 调用者等待结果的 channel
}

type writerActor struct {
    requests chan writeRequest // 缓冲 channel，默认 256
    stop     chan struct{}
    restarts int               // 重启计数（最多 3 次）
}
```

#### 写入流程

```mermaid
sequenceDiagram
    participant Handler as handler goroutine
    participant WA as Writer Actor<br/>buffer=256
    participant DB as bbolt

    Handler->>WA: write(key, data, ...)
    Note over WA: 创建 writeRequest<br/>发送到 requests channel
    WA->>WA: 从 channel 接收请求
    WA->>DB: db.PutPRWithIndex(key, value, prID, repoGroup, prNumber)
    DB-->>WA: error
    WA-->>Handler: result <- error
    Note over Handler: 继续处理
```

```go
func (w *writerActor) write(key string, value []byte, ...) error {
    req := writeRequest{key, value, prID, repoGroup, prNumber, make(chan error, 1)}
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
}
```

使用了**双 select** 模式：先尝试发送请求，然后等待结果。两者都支持 `<-w.stop` 优雅退出。

#### Panic 恢复

```go
func (w *writerActor) run() {
    defer func() {
        if r := recover(); r != nil {
            slog.Error("writer actor panic recovered", "error", r, "restarts", w.restarts)
            if w.restarts < 3 {
                w.restarts++
                go w.run()  // 最多重启 3 次
            }
        }
    }()
    for {
        select {
        case req := <-w.requests:
            func() {
                defer func() {
                    if r := recover(); r != nil {
                        req.result <- fmt.Errorf("write panic: %v", r)
                    }
                }()
                req.result <- db.PutPRWithIndex(...)
            }()
        case <-w.stop:
            return
        }
    }
}
```

两层 panic 恢复：
1. **外层**：捕获 `run()` 主循环的 panic，最多重启 3 次
2. **内层**：捕获单个 `PutPRWithIndex` 调用的 panic，将错误返回给调用者

每次请求都单独捕获 panic，防止一个写入崩溃影响后续请求的处理结果通道。

#### 跨组件集成

Writer Actor 不仅用于 PR 写入，还作为 `SyncRecordWriter` 接口实现提供给 Syncer：

```go
type syncRecordWriter struct {
    writer *writerActor
}

func (w *syncRecordWriter) WriteSyncRecord(recordID string, data []byte) error {
    return w.writer.write(recordID, data, "", "", 0)
}
```

这样 Syncer 的同步记录也通过同一串行通道写入 db，避免 Syncer 的 goroutine 直接操作 bbolt。

### 3.5 Writer Actor Panic 恢复机制

Writer Actor 的 `run()` 方法包含两层 panic 恢复，确保在发生意外崩溃时系统能自动恢复：

```mermaid
sequenceDiagram
    participant Handler as Worker Handler
    participant WA as Writer Actor (run goroutine)
    participant DB as bbolt

    Note over WA: restarts = 0

    Handler->>WA: write(key, data, ...)
    WA->>DB: PutPRWithIndex(...)
    DB-->>WA: PANIC! (bbolt 写入异常)
    WA->>WA: defer recover() 捕获 panic
    Note over WA: restarts=0 < 3 → 重启
    WA->>WA: restarts++ → restarts=1
    WA->>WA: go w.run() (新 goroutine)

    Handler->>WA: write(key, data, ...)
    WA->>DB: PutPRWithIndex(...)
    DB-->>WA: PANIC! 再次发生
    WA->>WA: defer recover() 捕获 panic
    Note over WA: restarts=1 < 3 → 重启
    WA->>WA: restarts++ → restarts=2
    WA->>WA: go w.run()

    Handler->>WA: write(key, data, ...)
    WA->>DB: PutPRWithIndex(...)
    DB-->>WA: PANIC! 第三次
    WA->>WA: defer recover() 捕获 panic
    Note over WA: restarts=2 < 3 → 重启
    WA->>WA: restarts++ → restarts=3
    WA->>WA: go w.run()

    Handler->>WA: write(key, data, ...)
    WA->>DB: PutPRWithIndex(...)
    DB-->>WA: PANIC! 第四次
    WA->>WA: defer recover() 捕获 panic
    Note over WA: restarts=3 >= 3 → 不再重启
    Note over WA: Writer Actor 永久停止
    WA-->>Handler: 请求无响应
    Note over Handler: write() 返回 error<br/>"writer actor stopped"
```

内层 panic 恢复机制——单个写入请求的 panic 隔离：

```mermaid
sequenceDiagram
    participant Handler as Worker Handler
    participant WA as Writer Actor
    participant DB as bbolt

    Handler->>WA: write(key1, data1, ...)
    WA->>DB: PutPRWithIndex(key1)
    DB-->>WA: PANIC!
    WA->>WA: 内层 defer recover()<br/>捕获单个请求 panic
    WA-->>Handler: result <- error("write panic: ...")
    Note over WA: 主循环继续运行

    Handler->>WA: write(key2, data2, ...)
    WA->>DB: PutPRWithIndex(key2)
    DB-->>WA: 成功
    WA-->>Handler: result <- nil
    Note over WA: 后续请求不受影响
```

关键设计决策：
1. **3 次上限**：避免无限重启消耗资源；如果连续 3 次崩溃，说明存在根本性问题（如 bbolt 文件损坏），需要人工介入
2. **新 goroutine 重启**：使用 `go w.run()` 而不是直接在 recover 中递归调用，防止栈溢出
3. **内层隔离**：每个 `PutPRWithIndex` 单独捕获 panic 并通过 `req.result` 返回错误，单个写入崩溃不会污染整个 channel
4. **写操作不会丢失**：channel 中的未处理请求在旧 goroutine 停止后仍然存在，新 goroutine 会继续处理

### 3.6 完整事件处理链路

```mermaid
flowchart LR
    subgraph 输入
        A1[Webhook POST<br/>/api/webhook]
        A2[定时轮询器<br/>Poller]
    end

    subgraph 事件总线层
        B1[Bus.Publish<br/>非阻塞广播]
        B2[Bus.Subscribe<br/>cap=100 channel]
    end

    subgraph 分发层
        C1[Event Dispatch<br/>单 goroutine]
        C2[panic recover]
    end

    subgraph 工作池层
        D1[Worker Pool<br/>Submit task]
        D2[Worker 1<br/>exec handler]
        D3[Worker 2<br/>exec handler]
        D4[Worker N<br/>exec handler]
    end

    subgraph 业务逻辑层
        E1[PR 状态更新]
        E2[Labeler 自动标签]
        E3[Reviewer 分配]
        E4[Syncer 跨平台同步]
        E5[Spam 检测处理]
        E6[Queue 合并队列]
        E7[Comment Chat-Ops]
        E8[Stale 管理]
        E9[PR 链接解析]
    end

    subgraph 持久化层
        F1[Writer Actor<br/>serialized]
        F2[bbolt<br/>PutPRWithIndex]
    end

    A1 --> B1
    A2 --> B1
    B1 --> B2
    B2 --> C1
    C1 --> D1
    D1 --> D2
    D1 --> D3
    D1 --> D4
    D2 --> E1
    D2 --> E2
    D2 --> E3
    D2 --> E4
    D2 --> E5
    D2 --> E6
    D2 --> E7
    D2 --> E8
    D2 --> E9
    E1 --> F1
    E4 --> F1
    E5 --> F1
    E6 --> F1
    E9 --> F1
    F1 --> F2

    style C1 fill:#7b68ee,color:#fff
    style D1 fill:#2ecc71,color:#fff
    style F1 fill:#e74c3c,color:#fff
```

---

## 四、Chat-Ops 命令系统

### 4.1 命令路由

Chat-Ops 系统定义在 `daemon/consumer/comment.go`，通过 `handlePRComment` 接收事件，解析评论内容：

```mermaid
flowchart TD
    A[收到 pr_comment 事件] --> B{评论以 / 开头?}
    B -->|否| X((忽略))
    B -->|是| C[解析命令和参数]
    C --> D{命令匹配?}
    
    D -->|/approve| E1[ApprovePR + 回复]
    D -->|/close| E2[ClosePR + 回复]
    D -->|/reopen| E3[ReopenPR + 回复]
    D -->|/merge| E4[GetMergeMethod + MergePR + 回复]
    D -->|/spam| E5[HandleSpam + ClosePR + 回复]
    D -->|/rebase| E6["回复: 暂不支持"]
    D -->|/cherry-pick| E7["回复: 暂不支持"]
    D -->|/queue| E8[AddToQueue + 回复]
    D -->|/recheck| E9[CheckQueue + 回复]
    D -->|/help| E10[列出可用命令]
    D -->|未知| X

    E1 --> F[client.CommentPR 回复]
    E2 --> F
    E3 --> F
    E4 --> F
    E5 --> F
    E6 --> F
    E7 --> F
    E8 --> F
    E9 --> F
    E10 --> F
```

### 4.2 详细命令表

| 命令 | 函数 | 行为 | 权限 | 回复模板 |
|------|------|------|------|---------|
| `/approve` | cmdApprove | 调用 `client.ApprovePR()` 批准 PR，将 PR 加入合并队列 | 平台审批权限 | `PR #N approved by @user via comment.` |
| `/close` | cmdClose | 调用 `client.ClosePR()` 关闭 PR | 写入权限 | `PR #N closed by @user via comment.` |
| `/reopen` | cmdReopen | 调用 `client.ReopenPR()` 重新打开 PR | 写入权限 | `PR #N reopened by @user via comment.` |
| `/merge` | cmdMerge | 查询仓库默认合并方法，调用 `client.MergePR()` 合并 | 合并权限 | `PR #N merged by @user via comment.` |
| `/spam` | cmdSpam | 调用 `spamDetector.HandleSpam()` 标记垃圾，调用 `client.ClosePR()` 关闭 | 管理员权限 | `PR #N marked as spam and closed by @user via comment.` |
| `/rebase` | cmdRebase | 回复暂不支持 | — | `Rebase via comment is not yet supported.` |
| `/cherry-pick <branch>` | cmdCherryPick | 回复暂不支持（解析了目标分支参数） | — | `Cherry-pick via comment is not yet supported.` |
| `/queue` | cmdQueue | 调用 `queue.AddToQueue(pr)` 将 PR 加入合并队列 | 写入权限 | `PR #N added to merge queue by @user via comment.` |
| `/recheck` | cmdRecheck | 调用 `queue.CheckQueue()` 重新检查所有队列项 | 读取权限 | `Queue recheck triggered by @user via comment.` |
| `/help` | — | 列出所有可用命令 | — | `Available commands: /approve, /close, /reopen, /merge, /spam, /rebase, /cherry-pick, /queue, /recheck, /help` |

### 4.3 命令详细说明

#### `/approve` — 批准 PR

`cmdApprove` 函数接收 PR 和评论者信息，调用 `client.ApprovePR()` 通过平台 API 对 PR 给予审批。审批成功后，PR 状态在平台上变更为"已批准"，同时 Asika 的 `handlePRApproved` 流程会自动触发——将 PR 加入合并队列等待自动合并。此命令适用于 Code Review 场景，审核者在阅读代码后直接在评论区输入 `/approve` 即可完成审批，无需离开 PR 页面。如果平台 API 调用失败（如权限不足、PR 已关闭），函数会返回包含错误详情的回复消息。

#### `/close` — 关闭 PR

`cmdClose` 调用 `client.ClosePR()` 在平台上关闭 PR。适用于以下场景：PR 内容不符合要求、重复提交需要关闭、作者撤回变更等。关闭后的 PR 会触发 `handlePRClosed` 事件，将 PR 状态更新为 `closed` 并写入 bbolt。如果 PR 已经在合并队列中，它不会被自动移除——管理员需要手动从队列中删除。注意：已关闭的 PR 可以通过 `/reopen` 命令重新打开。

#### `/reopen` — 重新打开 PR

`cmdReopen` 调用 `client.ReopenPR()` 将已关闭的 PR 重新打开为活跃状态。典型使用场景：误关闭后的恢复、垃圾标记纠正、关闭后问题已解决需要继续评审。重新打开后 PR 的状态变为 `open`，如果之前被标记为垃圾（SpamFlag），`handlePRReopened` 事件处理器会自动清除垃圾标记并重新触发跨平台同步（SyncOnMerge）。重新打开的 PR 会重新进入正常的审批和合并流程。

#### `/merge` — 合并 PR

`cmdMerge` 先通过 `client.GetDefaultMergeMethod()` 查询仓库的默认合并方法（merge merge/squash/rebase），然后调用 `client.MergePR()` 执行合并操作。此命令提供手动合并的快捷方式，适用于：紧急修复需要立即合入、配置的自动合并条件尚未满足但需要手动干预、Hotfix 分支的直接合并。合并前建议确认 CI 状态和审批情况。合并成功后 PR 状态变更为 `merged`，触发 `handlePRMerged` 的后续流程（同步、通知等）。

#### `/spam` — 标记垃圾 PR

`cmdSpam` 是管理员工具，执行两步操作：首先调用 `spamDetector.HandleSpam()` 记录垃圾信息（作者频率计数、关键词匹配），然后调用 `client.ClosePR()` 关闭远程 PR。适用于：营销推广 PR、垃圾内容提交、恶意代码注入尝试。被标记的 PR 的 `SpamFlag` 设置为 `true`，后续可以通过 `/reopen` 恢复。SpamDetector 的自动检测和手动 `/spam` 命令共用同一套垃圾处理机制。

#### `/rebase` — 变基 PR

`cmdRebase` 当前返回暂不支持的消息。计划中的实现将包含：获取 PR 分支和目标分支信息、在服务端克隆仓库执行 `git rebase`、将变基后的分支强制推送到源 PR。变基的目的是将 PR 分支更新到目标分支的最新状态，解决冲突并保持线性历史。此功能在 `FastForwardOnly` 模式下尤为重要——合并队列在合并前已经实现了自动变基，评论命令 `/rebase` 将为用户提供手动触发的入口。

#### `/cherry-pick <branch>` — 精选提交

`cmdCherryPick` 接受一个目标分支名作为参数，当前返回暂不支持的消息。计划中的实现：解析目标分支参数、获取 PR 的合并提交 SHA、在目标分支上执行 `git cherry-pick`、推送结果到远程仓库。此命令适用于：将修复从一个分支移植到另一个分支（如 hotfix 到 main）、跨版本发布管理、将特性从开发分支精选到发布分支。目标分支参数支持完整分支名（如 `release/v2.1`）。

#### `/queue` — 加入合并队列

`cmdQueue` 调用 `queue.AddToQueue(pr)` 将 PR 加入合并队列。队列项初始状态为 `waiting`，随后由 Queue Checker（每 30 秒执行）检查合并条件。适用于：审批流程自动触发队列操作未生效时的补充、PR 重新审批后的手动入队、跳过审批阶段直接进入队列的策略绕过。入队前提：PR 状态必须为 `open`、不能是 draft PR、不能已在队列中。入队后可以通过 `/recheck` 触发立即检查。

#### `/recheck` — 重新检查队列

`cmdRecheck` 调用 `queue.CheckQueue()` 强制触发一轮完整的队列检查，遍历所有 `waiting/checking/failed` 状态的队列项，重新评估合并条件。适用于：CI 状态更新后希望立即触发合并、网络故障恢复后重新检查、手动修复了合并冲突后重新评估。正常情况下 Queue Checker 每 30 秒自动执行一次，`/recheck` 提供即时触发的能力，无需等待下一个周期。

#### `/help` — 帮助信息

`/help` 命令返回当前所有可用命令的列表，帮助用户了解 Chat-Ops 支持的操作。命令列表硬编码在代码中，随着新增命令需要同步更新。回复格式为一行字符串，列出所有命令名称，通过空格分隔。未来计划支持按分类显示帮助（如合并操作、管理操作、查询操作等）和带详细说明的帮助信息。

### 4.4 回复机制

所有命令执行后，通过 `client.CommentPR()` 将结果以评论形式回复到 PR：

```go
reply := fmt.Sprintf("@%s %s", commentAuthor, result)
if err := client.CommentPR(ctx, owner, repo, pr.PRNumber, reply); err != nil {
    slog.Error("failed to post command result comment", ...)
}
```

回复统一以 `@作者名` 开头，确保评论者收到平台通知。

### 4.5 Repo 解析链路

```
pr.Platform (e.g. "github")
    → config.GetRepoGroupByName(c.cfg, pr.RepoGroup)
    → config.GetOwnerRepoFromGroup(group, pr.Platform)
    → owner/repo string
    → client (from c.clients map)
```

---

## 五、PR 链接同步

### 5.1 概述

定义在 `daemon/consumer/pr_links.go`。当 PR 打开时，异步解析 PR 标题和正文中的 Issue 引用，建立 PR-Issue 关联关系存储在 bbolt 中。

### 5.2 正则匹配

```go
var issueRefPattern = regexp.MustCompile(
    `(?i)(?:fixes|closes|resolves|references?)` +
    `\s*:?\s*(?:([a-zA-Z0-9_-]+)\/([a-zA-Z0-9_-]+))?#(\d+)`
)
```

支持的引用关键词及映射关系：

| 原文 | 标准化 LinkType |
|------|----------------|
| fixes | fixes |
| closes | closes |
| resolves | resolves |
| references / reference / refs / ref | related |

### 5.3 解析流程

```mermaid
flowchart TD
    A[handlePROpened] --> B[syncPRLinks]
    B --> C[合并 PR.Title + PR.Body]
    C --> D[正则查找所有匹配]
    D --> E{找到匹配?}
    E -->|否| X((跳过))
    E -->|是| F[遍历匹配结果]
    F --> G[判断引用类型]
    G --> H{跨仓库引用?}
    H -->|是 owner/repo#num| I[使用完整跨仓库 ID]
    H -->|否 #num| J[使用 _/_ 占位]
    I --> K[生成 IssueID = owner/repo#num]
    J --> K
    K --> L[生成 去重 key = IssueID:prID]
    L --> M{已存在?}
    M -->|是| N[跳过去重]
    M -->|否| O[创建 IssuePRLink]
    O --> P[writerActor.writeIssueLink]
    P --> Q[db.PutIssuePRLink]
```

### 5.4 IssuePRLink 结构

```go
type IssuePRLink struct {
    IssueID   string   // "owner/repo#123"
    PRID      string   // PR 的 UUID
    RepoGroup string
    Platform  string
    LinkType  string   // fixes/closes/resolves/related
}
```

### 5.5 去重机制

```go
seen := make(map[string]bool)
key := fmt.Sprintf("%s:%s", issueID, pr.ID)
if seen[key] { continue }
seen[key] = true
```

使用 `IssueID:PRID` 组合作为去重 key，防止同一个链接在同一条评论中被重复引用多次。

### 5.6 Fixes/Closes/Resolves 正则解析详细流程

正则表达式 `issueRefPattern` 的分解：

```
(?i)                     ← 不区分大小写
(?:fixes|closes|resolves|references?)  ← 关键词组
\s*                      ← 可选空格
:?                       ← 可选冒号
\s*                      ← 可选空格
(?:([a-zA-Z0-9_-]+)\/([a-zA-Z0-9_-]+))?  ← 可选 owner/repo
#(\d+)                   ← Issue 编号
```

```mermaid
flowchart TD
    A[PR 标题 + 正文] --> B[issueRefPattern.FindAllStringSubmatch]
    B --> C[遍历所有匹配结果]
    C --> D[提取关键词前缀]
    D --> E{关键词类型}
    E -->|fixes| F[linkType = fixes]
    E -->|closes| G[linkType = closes]
    E -->|resolves| H[linkType = resolves]
    E -->|reference/refs/ref| I[linkType = related]
    
    F --> J{跨仓库引用?<br/>owner/repo 存在?}
    G --> J
    H --> J
    I --> J
    
    J -->|是| K[IssueID = owner/repo#number]
    J -->|否| L[IssueID = _/_#number]
    
    K --> M[去重 key = IssueID:PRID]
    L --> M
    M --> N{seen[key] 已存在?}
    N -->|是| O[跳过 - 重复]
    N -->|否| P[创建 IssuePRLink]
    P --> Q[writer.writeIssueLink]
    Q --> R[db.PutIssuePRLink]

    style A fill:#3498db,color:#fff
    style B fill:#e67e22,color:#fff
    style P fill:#2ecc71,color:#fff
```

关键词标准化映射规则：

| 输入关键词 | 标准化 LinkType | 说明 |
|-----------|---------------|------|
| `fixes`、`fixed`、`fix` | `fixes` | 表示 PR 修复了该 Issue |
| `closes`、`closed`、`close` | `closes` | 表示 PR 关闭后该 Issue 也将关闭 |
| `resolves`、`resolved`、`resolve` | `resolves` | 表示 PR 解决了该 Issue |
| `references`、`reference`、`refs`、`ref` | `related` | 表示 PR 引用了该 Issue，不自动关闭 |

跨仓库引用的特殊处理：当引用格式为 `owner/repo#123` 时，完整保留跨仓库 ID；当只写 `#123` 时，使用 `_/_` 作为 owner/repo 占位符，后续可以通过平台前缀补全。这种设计兼容了同仓库简写和跨仓库全写两种引用习惯。

---

## 六、运行时配置热更新

Consumer 支持 `UpdateWorkerPoolConfig()` 方法，接收 `PUT /api/v1/config` 或 `SIGHUP` 信号时热更新 Worker Pool 参数：

```go
func (c *Consumer) UpdateWorkerPoolConfig(cfg models.WorkerPoolConfig) {
    if c.workers != nil {
        c.workers.UpdateConfig(cfg)
    }
}
```

Worker Pool 的 `UpdateConfig` 直接更新 `minWorkers、maxWorkers、scaleUpPct、scaleDownPct` 和 `cooldown` 字段，下次 `adjust()` 调用自动生效。但不调整已有 worker 数量——缩容/扩容仍由 `adjust()` 算法自动触发。

---

## 七、设计亮点总结

1. **非阻塞事件总线**：慢消费者不会影响快速消费者
2. **单分发器 + 多工作池**：顺序分发 + 并行处理，兼顾吞吐量和公平性
3. **自适应缩放**：基于队列利用率的动态调整，避免资源浪费和高峰瓶颈
4. **串行写入 Actor**：消除 bbolt 写竞争，panic 恢复最多 3 次
5. **backpressure 机制**：缓冲 256 的写入 channel 在压力过大时自然反压到 worker，worker 反压到队列
6. **panic 安全**：每个 handler 启动时都带 recover，Writer Actor 双层 recover
7. **Cha t-Ops 统一入口**：评论驱动的运维，降低操作门槛
8. **可观测性**：Worker Pool 指标暴露利用率、缩放事件、goroutine 数
