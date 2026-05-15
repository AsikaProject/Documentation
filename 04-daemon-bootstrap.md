# 04 — 守护进程启动与引导

## 1. 入口点

守护进程 `asikad` 的入口位于 `cmd/asikad/main.go`，约 176 行代码。它不使用 Cobra，而是使用标准库 `flag` 包解析命令行参数：

| 标志 | 类型 | 默认值 | 说明 |
|------|------|--------|------|
| `--desktop` | bool | false | 桌面前台模式（打开浏览器） |
| `--version` | bool | false | 打印版本并退出 |
| `--shutdown-timeout` | duration | 30s | 优雅关闭超时 |
| `--metrics-interval` | duration | 5m | 指标日志间隔（0 禁用） |

### 启动流程概览

```
main()
  │
  ├── 1. 解析标志
  ├── 2. 读取 ASIKA_CONFIG 环境变量（默认 /etc/asika_config.toml）
  ├── 3. config.Load(path)
  │     ├── 成功 → core.Bootstrap(cfg) → 完整启动
  │     └── 失败 → 初始模式（空服务，无数据库）
  │              └── server.NewServer(nil, nil) → 引导 WebUI
  ├── 4. 注册 SIGINT/SIGTERM 信号
  ├── 5. ic.Server.Start() — 非阻塞
  └── 6. 等待信号 → 优雅关闭
```

两个关键的启动路径：

**路径 A — 完整引导**（配置文件存在且有效）：
```
config.Load → core.Bootstrap → 15 步初始化 → 开始服务 → 等待信号 → 优雅关闭
```

**路径 B — 初始模式**（无配置文件或配置无效）：
```
config.Load 失败 → server.NewServer(nil, nil) → 提供 WebUI 引导页面 → 等待信号
```

这种设计允许用户通过 WebUI 完成首次配置，而不必先在服务器上放置配置文件。

---

## 2. 配置加载流程

配置加载由 `common/config/config.go` 中的 `Load()` 函数处理。这是一个精心设计的"加载→验证→解密→存储"管道：

### 2.1 加载流程图

```mermaid
flowchart TD
    A[config.Load(path)] --> B[os.ReadFile 读取文件]
    B --> C{错误?}
    C -->|文件不存在/权限错误| D[返回错误<br/>调用者进入初始模式]
    C -->|成功| E[创建 Config 结构体<br/>并设置所有默认值]
    
    subgraph 默认值 [默认值注入]
        E --> F[Server: 8080/release/30s 超时]
        E --> G[MergeQueue: 1 批准/需 CI]
        E --> H[Stale: 21 天/6h 间隔/stale 标签]
        E --> I[WorkerPool: 2-8 工作线程]
    end
    
    F --> J[toml.Unmarshal 覆盖默认值]
    G --> J
    H --> J
    I --> J
    J --> K[环境变量覆盖令牌]
    
    K --> L{cfg.QuietHours.Enabled?}
    L -->|是| M[设置默认值: 22:00-08:00]
    L -->|否| N[跳过]
    M --> N
    
    N --> O[validate 验证]
    O --> P{验证通过?}
    P -->|否| Q[返回具体错误]
    P -->|是| R[crypto.DecryptTokensInConfig]
    R --> S[config.Store 原子替换]
    S --> T[设置 ConfigPath 全局变量]
    T --> U[返回 cfg]
    
    style O fill:#38a169,color:#fff
    style S fill:#3182ce,color:#fff
    style T fill:#805ad5,color:#fff
```

### 2.2 原子替换模式

`Store()` 函数使用 `atomic.Value` 实现无锁的全局配置替换：

```go
var current atomic.Value

func Store(cfg *models.Config) {
    current.Store(cfg)
}

func Current() *models.Config {
    v := current.Load()
    if v == nil {
        return nil
    }
    return v.(*models.Config)
}
```

这种模式确保任意时刻对 `Current()` 的调用获取的都是一个完整的、一致的配置快照，无需加锁。整个代码库（工作线程、HTTP 处理器、中间件）都通过 `config.Current()` 获取最新配置。

### 2.3 配置文件写入原子性

`SaveToFile()` 函数同样遵循原子写入模式：

```
1. 创建临时文件 config.toml.tmp
2. 加密密钥
3. TOML 编码写入临时文件
4. 关闭临时文件
5. os.Rename 临时文件 → 正式文件（原子操作）
```

在 POSIX 系统上，`os.Rename` 是原子操作——要么全部成功，要么全部失败，不会出现"写了一半"的损坏状态。如果任何前置步骤失败，临时文件会被删除，原文件保持不变。

### 2.4 验证规则

`validate()` 函数检查以下约束：

| 配置项 | 规则 |
|--------|------|
| `repo_groups` | 至少一个 |
| `repo_groups[].mode` | 必须是 `single` 或 `multi` |
| `single` 模式 | 至少一个平台仓库 + `mirror_platform` |
| `database.type` | `bbolt` 或 `mongo` |
| `database.path` | 必填 |
| `server.min/max_procs` | `>= 0`，且 `max >= min` |
| `auth.jwt_secret` | 必填 |
| `spam.trigger_on_*` | 至少启用一种触发器 |
| 时间相关 | 所有 duration 字符串必须可解析 |

### 2.5 环境变量覆盖

TOML 文件解析后，`Load()` 还检查三个环境变量以覆盖令牌：

```go
if token := os.Getenv("ASIKA_GITHUB_TOKEN"); token != "" {
    cfg.Tokens.GitHub = token
}
```

同样适用于 `ASIKA_GITLAB_TOKEN` 和 `ASIKA_GITEA_TOKEN`。这些覆盖发生在加密解密之前，因此用户可以在环境变量中使用纯文本令牌。

---

## 3. core.Bootstrap — 15 步初始化序列

`Bootstrap()` 函数位于 `daemon/server/core/bootstrap.go:58-187`，是守护进程的核心初始化函数。它按严格顺序执行 15 个步骤：

### 3.1 完整序列图

```mermaid
sequenceDiagram
    participant M as main()
    participant B as Bootstrap()
    participant DB as 数据库
    participant A as Auth
    participant P as 平台客户端
    participant E as Event Bus
    participant W as Workers
    participant N as Notifiers
    participant S as HTTP Server

    M->>B: Bootstrap(cfg)
    
    par 步骤 1-5: 基础设施初始化
        B->>DB: 1. InitWithRetry (5 次重试)
        DB-->>B: 数据库就绪
        B->>B: 2. Set GOMAXPROCS
        B->>DB: 3. RunMigrations
        DB-->>B: 迁移完成
        B->>A: 4. Auth Init (JWT + 指纹)
        A-->>B: 认证就绪
    end
    
    par 步骤 5-6: 平台与事件
        B->>P: 5. 创建平台客户端
        P-->>B: GitHub/GitLab/Gitea/... 就绪
        B->>E: 6. Event Bus Init
    end
    
    par 步骤 7: 合并方法检查
        B->>P: 7. CheckMergeMethods
        P-->>B: 合并方法验证通过
    end
    
    par 步骤 8: 数据迁移
        B->>DB: 8a. MigrateRepoGroupNames
        B->>DB: 8b. MigratePRStates
        B->>P: 8c. SyncPRStates
    end
    
    par 步骤 9-13: 后台服务启动
        B->>W: 9. StartWorkers
        W-->>B: Queue/Spam/Poller/Consumer/Stale
        B->>W: 10. WorkerPool 热重载回调
        B->>N: 11. InitNotifiers
        B->>B: 12. SetupConfigReload (SIGHUP)
        B->>W: 13. Start Chat Bots
        W-->>B: Telegram/Feishu/Discord/Slack
    end
    
    par 步骤 14-15: 周期性服务和 HTTP
        B->>B: 14. 启动更新检查器
        B->>B: 15. 启动报告调度器 (可选)
        B->>S: 创建 HTTP Server
        S-->>B: 服务就绪
    end
    
    B-->>M: 返回 InitConfig
    
    Note over S: HTTP 服务器随后<br/>由 main() 启动<br/>ic.Server.Start()
```

### 3.2 步骤详解

#### 步骤 1: 数据库初始化 (InitWithRetry)

```go
if err := InitWithRetry(cfg, 5); err != nil {
    return nil, err
}
```

`InitWithRetry` 最多尝试 5 次数据库初始化，每次失败后等待 2 秒。这对于 bbolt 数据库的锁争用特别重要——如果另一个进程正在执行迁移，bbolt 会锁定文件，重试让出时间窗口。

#### 步骤 2: GOMAXPROCS 设置

```go
procs := runtime.NumCPU()
if cfg.Server.MaxProcs > 0 {
    procs = cfg.Server.MaxProcs
}
if cfg.Server.MinProcs > 0 && procs < cfg.Server.MinProcs {
    procs = cfg.Server.MinProcs
}
runtime.GOMAXPROCS(procs)
```

有效值 = `max(max_procs, min_procs, 1)`，但实际逻辑是：

- 如果 `max_procs > 0`：先取 `max_procs`
- 如果 `min_procs > 0` 且 `procs < min_procs`：取 `min_procs`

所以最终结果是 `max(max_procs || NumCPU, min_procs)`。

#### 步骤 3: 数据库迁移 (RunMigrations)

```go
if err := db.RunMigrations(); err != nil {
    return nil, fmt.Errorf("database migration failed: %w", err)
}
```

执行所有待处理的数据库模式变更。迁移通过版本号追踪，确保向前/向后兼容。

#### 步骤 4: 认证初始化 (Auth Init)

```go
auth.Init(cfg.Auth.JWTSecret, config.GenerateTokenExpiry(cfg.Auth.TokenExpiry))
if cfg.Auth.FingerprintEnabled {
    auth.InitFingerprint(cfg.Auth.FingerprintSecret, fpExpiry)
}
```

JWT 初始化：设置签名密钥和令牌过期时间。指纹认证初始化（可选）：创建 HMAC 指纹验证器。指纹密钥是独立的，与 JWT 密钥不同。

#### 步骤 5: 平台客户端创建

根据配置中的令牌为每个启用的平台创建客户端：

| 平台 | 令牌配置 | 客户端构造函数 |
|------|----------|----------------|
| GitHub | `tokens.github` | `platforms.NewGitHubClient` |
| GitLab | `tokens.gitlab` | `platforms.NewGitLabClient` |
| Gitea | `tokens.gitea` | `platforms.NewGiteaClient` |
| Forgejo | `tokens.forgejo` | `platforms.NewForgejoClient` |
| Codeberg | `tokens.codeberg` | `platforms.NewForgejoClient` |
| Bitbucket | `tokens.bitbucket` | `platforms.NewBitbucketClient` |
| Gerrit | `tokens.gerrit.*` | `platforms.NewGerritClient` |

每个客户端都封装了对应平台的 API 通信逻辑（REST API、webhook 解析、PR 操作等）。

#### 步骤 6: 事件总线初始化

```go
events.Init()
```

事件总线是内存中的发布-订阅系统，用于在 daemon 内部各组件之间传递 PR 事件（opened/merged/closed/approved/reopened）。消费者（如 RSS feed、通知系统、webhook 重试）订阅这些事件。

#### 步骤 7: 合并方法检查

```go
if err := platforms.CheckMergeMethods(cfg, clients); err != nil {
    platforms.ExitOnCheckFailed(err)
}
```

检查每个已配置仓库的合并方法是否可用。例如，验证 GitHub API 是否支持 squash merge、rebase merge 等设置。如果检查失败，`ExitOnCheckFailed` 会记录错误并触发 `os.Exit(3)`。

#### 步骤 8: 数据迁移

三个连续的数据迁移步骤：

1. **MigrateRepoGroupNames**: 将旧的仓库组名称格式迁移到新的格式
2. **MigratePRStates**: 将 PR 状态字段从旧的值更新为新的规范值
3. **SyncPRStates**: 同步所有 PR 的当前状态（从平台拉取最新数据）

顺序重要：必须先迁移组名，才能按组名迁移 PR，才能同步最新状态。

#### 步骤 9: 启动后台 Workers

```go
ic.QueueMgr, ic.SpamDetector, ic.Poller, ic.EventConsumer, _ = StartWorkers(cfg, clients)
```

这是最复杂的一步（详见第 4 节）。启动所有的常驻后台工作线程，包括队列检查器、垃圾检测器、轮询器、事件消费者和过期 PR 检查器。

#### 步骤 10: Worker Pool 热重载配置

```go
handlers.OnWorkerPoolConfigReload(func(cfg models.WorkerPoolConfig) {
    if ic.EventConsumer != nil {
        ic.EventConsumer.UpdateWorkerPoolConfig(cfg)
    }
})
handlers.OnProcsReload(func(minProcs, maxProcs int) {
    // GOMAXPROCS 更新逻辑
})
```

注册两个回调函数，供后续配置热重载时使用：
- Worker Pool 配置更新 → 传递给事件消费者
- GOMAXPROCS 变更 → 运行时调整 Go 运行时线程数

#### 步骤 11: 通知器初始化

```go
InitNotifiers(cfg, clients)
```

初始化通知通道（Telegram、SMTP 等），并将其连接到平台客户端，以便在 PR 事件发生时发送通知。

#### 步骤 12: 配置热重载 (SIGHUP)

```go
SetupConfigReload()
```

注册 SIGHUP 信号处理器（详见第 7 节）。

#### 步骤 13: 聊天机器人启动

```go
ic.TgBot = StartTelegram(cfg, clients, ic.QueueMgr, nil, ic.SpamDetector)
ic.FsBot = StartFeishu(cfg, clients, ic.QueueMgr, nil, ic.SpamDetector)
ic.DiscordBot = StartDiscord(cfg, clients, ic.QueueMgr, nil, ic.SpamDetector)
ic.SlackBot = StartSlack(cfg, clients, ic.QueueMgr, nil, ic.SpamDetector)
```

启动各平台的聊天机器人。如果平台没有配置令牌，相应的 `Start*` 函数返回 nil。

#### 步骤 14: 更新检查器

```go
startUpdateCheck(cfg)
```

如果启用了自更新检查，启动一个周期性检查新版本的 goroutine。

#### 步骤 15: 报告调度器 + HTTP 服务器创建

```go
if cfg.Reports.Enabled {
    reportScheduler := reports.NewScheduler(cfg.Reports)
    reportScheduler.Start()
}
srv := server.NewServer(cfg, clients)
ic.Server = srv
```

如果配置了定期报告，启动 cron 调度器。最后创建 HTTP 服务器（包括路由注册、中间件链构建），但不启动监听——启动在 `main()` 中通过 `ic.Server.Start()` 完成。

---

## 4. 后台 Workers 详解

`StartWorkers()` 函数 (`daemon/server/core/workers.go:28-155`) 是所有后台线程的编排者。它创建并启动以下工作线程：

### 4.1 Worker 总览图

```mermaid
flowchart TD
    subgraph 短间隔 [短间隔 < 5 分钟]
        QC[Queue Checker<br/>30s 间隔] -->|检查合并条件| QM[(Merge Queue)]
        WC[Webhook Retry<br/>1min 间隔] -->|指数退避重试| WH[(Webhook DB)]
    end
    
    subgraph 中间隔 [中间隔 5-30 分钟]
        SD[Spam Detector<br/>动态间隔] -->|扫描垃圾 PR| SP[(Spam DB)]
        EC[Event Consumer<br/>持续运行] -->|分派事件| WP[Worker Pool]
        SV[Serial Validation<br/>持续运行] -->|变基+验证| QM
    end
    
    subgraph 长间隔 [长间隔 ≥ 1 小时]
        SAC[Spam Auto-Clean<br/>24h 间隔] -->|清理触发条件| SP
        SC[Stale Checker<br/>6h 间隔] -->|标记关闭陈旧 PR| ST[(Stale DB)]
        EW[Escalation Worker<br/>1h 间隔] -->|升级通知| NT[通知器]
        TC[Token Cleanup<br/>1h 间隔] -->|清理黑名单| AT[(Auth)]
    end
    
    subgraph 特殊 [特殊调度]
        PO[Poller<br/>按配置间隔] -->|拉取 PR| PL[(Platform API)]
        WHC[Webhook Health<br/>2min 间隔] -->|检查健康| WH
        FS[Feed Subscriber<br/>事件驱动] -->|生成 RSS| RS[(Ring Buffer)]
        ML[Metrics Logger<br/>5min 间隔] -->|记录指标| LOG[日志]
    end
    
    style QC fill:#3182ce,color:#fff
    style SC fill:#dd6b20,color:#fff
    style EW fill:#e53e3e,color:#fff
    style PO fill:#38a169,color:#fff
    style FS fill:#805ad5,color:#fff
```

### 4.2 各 Worker 详述

#### 队列检查器 (Queue Checker) — 30 秒

```go
queueMgr = queue.NewManager(cfg, clients)
go func() {
    ticker := time.NewTicker(30 * time.Second)
    for {
        select {
        case <-ticker.C:
            queueMgr.CheckQueue()
        case <-queueMgr.StopChan():
            return
        }
    }
}()
```

- **功能**: 检查合并队列中所有待处理项目的合并就绪状态
- **条件**: 是否获得足够的批准、CI 是否通过、是否存在冲突
- **定时跳过**: 具有未来 `ScheduleAt` 时间的项目会跳过直到计划时间到达
- **关闭**: 通过 `queueMgr.Stop()` 触发 `StopChan()` 关闭

#### 垃圾检测器 (Spam Detector) — 动态间隔

```go
window := utils.ParseDuration(cfg.Spam.TimeWindow, 10*time.Minute)
ticker := time.NewTicker(window / 2)
```

- **功能**: 扫描新 PR 并根据作者频率和标题关键字检测垃圾
- **间隔**: 配置的 `time_window` 的一半（默认 5 分钟）
- **条件**: 仅当 `cfg.Spam.Enabled` 为 true 时启动
- **关闭**: 通过 `spamDetector.Stop()` 触发 `StopChan()`

#### 垃圾自动清理 (Spam Auto-Clean) — 24 小时

```go
autoCleanInterval := utils.ParseDuration(cfg.Spam.AutoCleanInterval, 24*time.Hour)
```

- **功能**: 定期重置垃圾检测触发条件（清除标题关键字黑名单、重置作者触发标志）
- **副作用**: 将清理后的配置写回磁盘配置文件（通过 `persistSpamClean()`）
- **条件**: 仅当 `cfg.Spam.AutoCleanEnabled` 为 true 时启动

`persistSpamClean()` 函数使用读-改-写模式：读取 TOML 配置文件 → in-place 修改 spam 字段 → 写回。这是一个少见的"直接从工作线程写配置文件"的模式，其他配置变更都通过 API 完成。

#### 轮询器 (Poller) — 按配置间隔

```go
poller = polling.NewPoller(cfg, clients)
poller.PollOnce() // 立即执行一次初始拉取
if cfg.Events.Mode == "polling" {
    go poller.Start()
}
```

- **功能**: 从平台拉取最新 PR 数据（在轮询模式下）
- **初始拉取**: 无论模式如何，立即执行一次 `PollOnce()` 确保启动时快速同步
- **条件**: 仅当 `events.mode == "polling"` 时持续运行
- **强制轮询**: Webhook Health Checker 可以调用 `poller.SetForcePoll()` 在 webhook 不健康时启用强制轮询

#### 事件消费者 (Event Consumer) — 持续运行

```go
eventConsumer = consumer.NewConsumerWithClients(cfg, clients)
eventConsumer.Start()
```

- **功能**: 从事件总线消费事件并分派到工作线程池
- **工作线程池**: 可配置最小/最大工作线程数、扩容/缩容阈值
- **配置热重载**: 支持运行时调整线程池配置（通过 `UpdateWorkerPoolConfig`）

#### Webhook 重试 Worker — 1 分钟

```go
webhook.StartWebhookRetryWorker()
```

- **功能**: 重试失败的 webhook 投递
- **退避策略**: 指数退避
- **去重**: 使用 `webhook_dedup` bucket 按投递 ID 去重，防止重复处理

#### 过期 PR 检查器 (Stale Checker) — 6 小时

```go
func startStaleCheck(cfg *models.Config, mgr *stale.Manager) {
    if !cfg.Stale.Enabled { return }
    interval := utils.ParseDuration(cfg.Stale.CheckInterval, 6*time.Hour)
    go func() {
        ticker := time.NewTicker(interval)
        mgr.CheckAllGroups() // 启动时立即执行
        for range ticker.C {
            mgr.CheckAllGroups()
        }
    }()
}
```

- **功能**: 扫描所有仓库组的开放 PR，发现超过 `days_until_stale` 天的 PR
- **行动**: 标记 `stale` 标签；如果配了 `days_until_close`，到期后自动关闭
- **启动时立即执行**: 注册 ticker 之前先调一次 `CheckAllGroups()`
- **豁免**: `exempt_labels` 中的标签可防止 PR 被标记为过期

#### Webhook 健康检查器 — 2 分钟

```go
func checkWebhookHealth(cfg *models.Config, poller *polling.Poller, threshold time.Duration) {
    healthData, err := db.ListWebhookHealth()
    for _, rg := range cfg.RepoGroups {
        // 检查每个平台最后可见时间
        if !exists || time.Since(lastSeen) > threshold {
            // 不健康！
        }
        // 切换强制轮询状态
        poller.SetForcePoll(rg.Name, shouldForce)
    }
}
```

- **功能**: 检查每个仓库组/平台的 webhook 健康状态
- **阈值**: 默认 5 分钟未收到 webhook 视为不健康
- **自动故障转移**: 不健康时自动启用强制轮询，恢复后自动关闭

#### 串行验证 Worker (Serial Validation) — 持续运行

```go
serialWorker := queue.NewSerialWorker(cfg, clients)
serialWorker.Start()
```

- **功能**: 处理 `serial_queue` bucket 中的项目，通过验证状态机流转
- **流程**: rebase 到最新主干 → 重新验证 CI → 标记为合并就绪
- **目的**: 防止合并后 CI 失败（确保合并前 CI 已通过最新代码）

#### 升级 Worker (Escalation Worker) — 1 小时

```go
escalationWorker := NewEscalationWorker()
escalationWorker.Start()
```

- **功能**: 每小时扫描所有开放 PR
- **优先级计算**: 基于标签和文件路径
- **分层通知**: reviewer → team → tech_lead，根据优先级和开放时间

#### Feed 订阅器 — 事件驱动

```go
feed.InitGlobalFeed(cfg.Feed)
feed.StartFeedSubscriber()
```

- **功能**: 订阅事件总线，将 PR 事件写入内存环形缓冲区
- **用途**: 为 RSS 订阅提供数据源
- **输出**: 提供 `/api/v1/feed` 端点

#### 令牌清理 Worker — 1 小时

```go
go func() {
    ticker := time.NewTicker(1 * time.Hour)
    for range ticker.C {
        auth.CleanupBlacklist()
        auth.CleanupExpiredFingerprints()
    }
}()
```

- **功能**: 清理 JWT 黑名单和过期的指纹令牌
- **间隔**: 固定 1 小时
- **影响**: 防止内存泄漏

#### 指标日志记录 — 5 分钟

在 `main()` 中通过 `server.LogMetrics(*metricsInterval)` 启动，每 5 分钟记录一次 Go runtime 指标。

---

## 5. CPU 线程控制

CPU 线程控制通过配置文件的 `[server]` 节实现：

```toml
[server]
min_procs = 2
max_procs = 4
```

### 5.1 生效逻辑

```mermaid
flowchart TD
    A[开始] --> B{max_procs > 0?}
    B -->|否| C[procs = NumCPU]
    B -->|是| D[procs = max_procs]
    C --> E{min_procs > 0<br/>且 procs < min_procs?}
    D --> E
    E -->|是| F[procs = min_procs]
    E -->|否| G[runtime.GOMAXPROCS procs]
    
    subgraph 验证 [配置验证]
        V1[min_procs >= 0] --> V2[max_procs >= 0]
        V2 --> V3{两者非零?}
        V3 -->|是| V4[max_procs >= min_procs]
        V3 -->|否| V5[跳过交叉验证]
    end
    
    style F fill:#e53e3e,color:#fff
    style G fill:#38a169,color:#fff
```

### 5.2 验证规则

`validate()` 函数检查：
- `min_procs >= 0`
- `max_procs >= 0`
- 当两者都非零时：`max_procs >= min_procs`
- 如果任一为零，跳过交叉验证（零表示"使用 Go 默认值"）

### 5.3 运行时调整

通过注册的 `OnProcsReload` 回调，配置热重载时可以动态调整 GOMAXPROCS，无需重启：

```go
handlers.OnProcsReload(func(minProcs, maxProcs int) {
    procs := runtime.NumCPU()
    if maxProcs > 0 { procs = maxProcs }
    if minProcs > 0 && procs < minProcs { procs = minProcs }
    runtime.GOMAXPROCS(procs)
})
```

---

## 6. 配置加密

### 6.1 加密架构

配置加密使用 AES-256-GCM（Go 标准库 `crypto/aes` + `crypto/cipher`）实现，由 `common/crypto/crypto.go` 提供。

```mermaid
flowchart LR
    subgraph 加密 [EncryptTokensInConfig]
        PT[平台令牌<br/>明文] -->|Encrypt| CT["enc:base64(ciphertext)"]
    end
    
    subgraph 解密 [DecryptTokensInConfig]
        CT2["enc:base64(ciphertext)"] -->|Decrypt| PT2[平台令牌<br/>明文]
    end
    
    subgraph 密钥派生 [Key Derivation]
        ENV[ASIKA_MASTER_KEY<br/>环境变量] -->|SHA256| K[32 字节密钥]
    end
    
    K --> 加密
    K --> 解密
```

### 6.2 密钥派生

```go
func deriveKey(input string) []byte {
    h := sha256.Sum256([]byte(input))
    return h[:]
}
```

`ASIKA_MASTER_KEY` 环境变量通过 SHA256 派生为 32 字节的 AES-256 密钥。任何长度的输入都可以被接受（SHA256 始终生成 32 字节）。

### 6.3 加密格式

加密后的令牌格式为：`enc:` + Base64(nonce(12 字节) + ciphertext)。

```go
const (
    prefix    = "enc:"
    keyLength = 32
    nonceSize = 12
)

func Encrypt(plaintext string) (string, error) {
    // 已经是加密格式？直接返回
    if strings.HasPrefix(plaintext, prefix) {
        return plaintext, nil
    }
    block, _ := aes.NewCipher(masterKey)
    gcm, _ := cipher.NewGCM(block)
    nonce := make([]byte, nonceSize)
    rand.Read(nonce)
    ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
    return prefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}
```

### 6.4 解密重入安全

解密函数同样检查前缀：如果输入不以 `enc:` 开头，直接返回原始字符串（可能是未加密的旧配置或新环境变量覆盖）：

```go
func Decrypt(ciphertext string) (string, error) {
    if !strings.HasPrefix(ciphertext, prefix) {
        return ciphertext, nil // 未加密，直接返回
    }
    // ... 解密逻辑
}
```

这种设计使得系统可以同时处理已加密和未加密的令牌，保证了向后兼容性。

### 6.5 配置保存时的加密

`SaveToFile()` 在写入 TOML 文件前调用 `crypto.EncryptTokensInConfig(&cfg)`，加密所有平台令牌。`Load()` 在读取后调用 `crypto.DecryptTokensInConfig(cfg)` 解密。这样磁盘上的配置文件永远存储加密后的令牌。

```mermaid
flowchart LR
    A[保存配置] --> B[EncryptTokensInConfig]
    B --> C[令牌明文 → enc:...]
    C --> D[TOML 编码]
    D --> E[写入磁盘]
    
    F[读取配置] --> G[读取 TOML]
    G --> H[DecryptTokensInConfig]
    H --> I[enc:... → 令牌明文]
    I --> J[运行时使用]
```

### 6.6 未启用加密时的行为

如果 `ASIKA_MASTER_KEY` 未设置：
- `IsEncryptionEnabled()` 返回 false
- `EncryptTokensInConfig()` 和 `DecryptTokensInConfig()` 直接返回 nil（跳过加密步骤）
- 启动日志中有一个 WARN 级别的提示
- 令牌以明文存储在配置文件中

---

## 7. 配置热重载

配置热重载有两种触发方式：SIGHUP 信号和 API 触发。两者的最终效果相同——重新加载配置文件并更新全局配置。

### 7.1 SIGHUP 信号处理

```go
func SetupConfigReload() {
    sigChan := make(chan os.Signal, 1)
    signal.Notify(sigChan, syscall.SIGHUP)
    go func() {
        for range sigChan {
            cfg, err := config.Load(config.ConfigPath)
            if err != nil {
                slog.Error("failed to reload config", "error", err)
                continue
            }
            config.Store(cfg)
            slog.Info("config reloaded successfully")
        }
    }()
}
```

```mermaid
sequenceDiagram
    participant Admin as 管理员
    participant OS as 操作系统
    participant Handler as SIGHUP Handler
    participant Config as config.Load
    participant Store as config.Store
    participant Workers as 工作线程

    Admin->>OS: kill -HUP <pid>
    OS->>Handler: syscall.SIGHUP
    Handler->>Config: config.Load(ConfigPath)
    Config->>Config: 读取 TOML 文件
    Config->>Config: 验证配置
    Config->>Config: 解密令牌
    Config-->>Handler: 返回新 cfg
    Handler->>Store: config.Store(cfg)
    Note over Store: atomic.Value 原子替换
    Note over Workers: 下次读取 Current()<br/>自动获取新配置
    Store-->>Handler: OK
    Handler->>Handler: slog.Info 记录
```

### 7.2 API 触发热重载

当通过 WebUI 或 `asika config set` 更新配置时，`ReloadConfigAfterUpdate()` 被调用：

```go
func ReloadConfigAfterUpdate(cfg *models.Config, clients map[platforms.PlatformType]platforms.PlatformClient) {
    loadedCfg, err := config.Load(config.ConfigPath)
    if err != nil {
        slog.Error("failed to reload config after update", "error", err)
        return
    }
    config.Store(loadedCfg)
    InitNotifiers(loadedCfg, clients)
    slog.Info("config reloaded after update")
}
```

与 SIGHUP 的关键区别在于：API 触发后还会重新初始化通知器。这是因为 API 更新可能修改了通知通道的配置（如 Telegram token、SMTP 服务器等），需要重新建立连接。

### 7.3 回调链

配置变更时，以下系统需要更新：

```mermaid
flowchart TD
    A[配置更新] --> B[config.SaveToFile<br/>写入磁盘]
    B --> C[ReloadConfigAfterUpdate]
    C --> D[config.Load 重新加载]
    D --> E[config.Store 原子替换]
    E --> F[InitNotifiers 重新初始化]
    
    F --> G{WorkerPool 变更?}
    G -->|是| H[OnWorkerPoolConfigReload 回调]
    H --> I[EventConsumer.UpdateWorkerPoolConfig]
    
    G -->|否| J{Proc 配置变更?}
    J -->|是| K[OnProcsReload 回调]
    K --> L[runtime.GOMAXPROCS 更新]
    
    G -->|否| M[其他配置]
    M --> N[工作线程下次读取 Current()<br/>自动生效]
```

注意：Worker Pool 和 GOMAXPROCS 的回调是在 `Bootstrap()` 步骤 10 中注册的，通过 `handlers` 包中的函数指针模式实现解耦。

---

## 8. 配置版本管理

配置系统实现了快照式版本管理，支持历史回滚。这是 WebUI 中"配置历史"功能的后端支持。

### 8.1 版本快照

```go
func SaveConfigSnapshot() error {
    cfg := Current()
    data, _ := json.Marshal(cfg)
    v := incrementConfigVersion()
    db.PutConfigSnapshot(v, data)
    pruneConfigSnapshots(20)
    return nil
}
```

每次配置变更时（通过 API PUT 更新后），当前完整配置被序列化为 JSON 快照，并分配一个递增版本号。快照存储在数据库的 `config_history` bucket 中。

### 8.2 版本号管理

```go
func currentConfigVersion() int {
    data, _ := db.Get(db.BucketConfig, configVersionKey)
    var v int
    fmt.Sscanf(string(data), "%d", &v)
    return v
}

func incrementConfigVersion() int {
    v := currentConfigVersion() + 1
    db.Put(db.BucketConfig, configVersionKey, []byte(fmt.Sprintf("%d", v)))
    return v
}
```

版本号存储在 `config` bucket 的 `__config_version__` 键中，每次更新递增 1。

### 8.3 快照上限

```go
func pruneConfigSnapshots(keep int) {
    snapshots, _ := db.ListConfigSnapshots(0)
    for i := keep; i < len(snapshots); i++ {
        key := fmt.Sprintf("%06d", snapshots[i].Version)
        db.Delete(db.BucketConfigHistory, key)
    }
}
```

保留最近 20 个快照（通过 `pruneConfigSnapshots(20)`），超出部分自动删除。版本号在删除快照时并不重置，因此版本号是严格递增的。

### 8.4 回滚流程

```go
func RollbackConfig(version int) error {
    data, _ := db.GetConfigSnapshot(version)
    var cfg models.Config
    json.Unmarshal(data, &cfg)
    SaveToFile(cfg)  // 写入磁盘
    Store(&cfg)      // 更新运行时
    return nil
}
```

回滚流程：
1. 从数据库读取指定版本的 JSON 快照
2. 反序列化为 `models.Config`
3. `SaveToFile(cfg)` → 加密令牌 → 写入 TOML → 原子重命名
4. `Store(&cfg)` → 更新运行时配置

### 8.5 60 秒健康检查回滚

在 WebUI 的配置更新流程中，有一个 60 秒的健康检查机制：

```mermaid
sequenceDiagram
    participant User as 用户
    participant API as API Handler
    participant Config as config
    participant Health as 健康检查

    User->>API: PUT /api/v1/config
    API->>Config: SaveConfigSnapshot (v.N)
    API->>Config: SaveToFile (写入磁盘)
    API->>Config: ReloadConfigAfterUpdate
    API-->>User: 配置更新成功
    
    Note over Health: 启动 60 秒定时器
    Health->>Health: 检查 /health 端点
    Health->>Health: 检查数据库响应
    Health->>Health: 检查平台客户端连接
    
    alt 健康检查通过
        Health-->>User: 配置生效，保持 v.N
    else 60 秒内检测到故障
        Health->>Config: RollbackConfig(v.N-1)
        Config->>Config: 恢复上一个版本
        Health-->>User: 自动回滚到 v.N-1
    end
```

如果新配置导致服务器不可用（如端口冲突、数据库连接失败），60 秒健康检查定时器会自动将配置回滚到上一个版本。

---

## 9. 优雅关闭

优雅关闭处理 SIGINT 和 SIGTERM 信号，确保所有子系统有序停止。

### 9.1 关闭顺序

```mermaid
sequenceDiagram
    participant OS as 操作系统
    participant M as main()
    participant IC as InitConfig
    participant Q as Queue Manager
    participant SD as Spam Detector
    participant EC as Event Consumer
    participant P as Poller
    participant Bot as Chat Bots
    participant S as Server
    participant DB as 数据库

    OS->>M: SIGINT / SIGTERM
    M->>M: server.SetHealth(false)
    M->>M: 设置超时上下文 (30s default)
    
    par 并发关闭
        M->>IC: QueueMgr.Stop()
        activate Q
        Q-->>M: 队列处理完成
        deactivate Q
        
        M->>IC: SpamDetector.Stop()
        activate SD
        SD-->>M: 垃圾检测停止
        deactivate SD
        
        M->>IC: EventConsumer.Stop()
        activate EC
        EC-->>M: 消费者停止
        deactivate EC
        
        M->>IC: Poller.Stop()
        activate P
        P-->>M: 轮询停止
        deactivate P
        
        M->>IC: TgBot.Stop()
        M->>IC: FsBot.Stop()
        M->>IC: DiscordBot.Stop()
        activate Bot
        Bot-->>M: 机器人停止
        deactivate Bot
    end
    
    M->>IC: Server.Stop()
    activate S
    S-->>M: HTTP 服务器停止
    deactivate S
    
    M->>DB: db.Close()
    activate DB
    DB-->>M: 数据库关闭
    deactivate DB
    
    M->>M: shutdownCancel()
    M->>M: os.Exit(0)
```

### 9.2 超时控制

```go
shutdownTimeout := flag.Duration("shutdown-timeout", defaultShutdownTimeout, "...")

sig := <-sigChan
slog.Info("received signal, shutting down", "signal", sig, "timeout", *shutdownTimeout)

shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), *shutdownTimeout)
defer shutdownCancel()

select {
case <-shutdownCtx.Done():
    if shutdownCtx.Err() == context.DeadlineExceeded {
        slog.Warn("shutdown timed out, forcing exit")
    }
case err := <-serverErrors:
    if err != nil && err != http.ErrServerClosed {
        slog.Error("server error during shutdown", "error", err)
    }
}
```

关键点：
- 默认超时 30 秒（可通过 `--shutdown-timeout` 标志调整）
- 到达超时后，即使子系统未完全停止也强制退出
- `context.WithTimeout` 用于驱动所有关闭操作的时限
- HTTP 服务器的 `Shutdown` 会在超时后被 `DeadlineExceeded` 取消

### 9.3 关闭哪个优先？

```go
go func() {
    ic.QueueMgr.Stop()     // 1. 先停工作线程
    ic.SpamDetector.Stop()
    ic.EventConsumer.Stop()
    ic.Poller.Stop()
    ic.TgBot.Stop()        // 2. 再停聊天机器人
    ic.FsBot.Stop()
    ic.DiscordBot.Stop()
    ic.Server.Stop()       // 3. 然后停 HTTP 服务器
    db.Close()             // 4. 最后关数据库
    shutdownCancel()
}()
```

关闭顺序体现了一个关键原则：**先停止生产者，再停止消费者，最后关闭持久化层**。

1. 先停工作线程（队列、垃圾检测、轮询）——停止新的数据处理
2. 再停聊天机器人——停止对外通信
3. 然后停 HTTP 服务器——停止接受新请求，完成当前请求
4. 最后关数据库——确保所有数据已持久化

如果顺序反了（先关数据库再停工作线程），工作线程可能在关闭过程中尝试写数据库导致 panic。
