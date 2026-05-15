# Asika 架构总览

## 1. 项目简介

Asika 是一个统一的多平台 PR（Pull Request）管理与合并队列系统。它通过一个统一的界面和自动化引擎，帮助团队跨多个代码托管平台管理 PR 的生命周期——包括审查、标记、合并队列、同步、反垃圾、通知等。

**支持的平台（7 个）：**
| 平台 | 客户端实现 |
|------|-----------|
| GitHub / GitHub Enterprise | `common/platforms/github.go` |
| GitLab | `common/platforms/gitlab.go` |
| Gitea | `common/platforms/gitea.go` |
| Forgejo / Codeberg | `common/platforms/gitea.go` (复用 Gitea 客户端) |
| Bitbucket | `common/platforms/bitbucket.go` |
| Gerrit | `common/platforms/gerrit.go` |

---

## 2. 完整架构图

```mermaid
graph TB
    subgraph External["外部系统"]
        GH[GitHub / GHE API]
        GL[GitLab API]
        GT[Gitea API]
        FJ[Forgejo / Codeberg API]
        BB[Bitbucket API]
        GR[Gerrit API]
        WH[Webhooks]
    end

    subgraph CLI["CLI (asika)"]
        CM[Cobra 命令]
        SU[自更新]
    end

    subgraph Daemon["Daemon (asikad)"]
        subgraph HTTP["HTTP 服务 (gin)"]
            MW[中间件链]
            RO[API 路由]
        end

        subgraph Core["核心子系统"]
            QC[队列管理器]
            SY[同步器]
            LB[标签器]
            RV[审查者]
            SD[垃圾检测器]
        end

        subgraph Platforms["平台客户端"]
            PC_GH[GitHub / GHE 客户端]
            PC_GL[GitLab 客户端]
            PC_GT[Gitea 客户端]
            PC_FJ[Forgejo / Codeberg 客户端]
            PC_BB[Bitbucket 客户端]
            PC_GR[Gerrit 客户端]
        end

        subgraph Events["事件总线"]
            EB[事件发布/订阅]
        end

        subgraph Actors["Actor 系统 (goroutine 池)"]
            DP[事件分发器]
            WP[Worker 池 动态缩放]
            WA[Writer Actor]
        end

        subgraph Notify["通知系统"]
            SMTP[SMTP 邮件]
            WCN[企业微信]
            DT[钉钉]
            TG_N[Telegram]
            FS_N[飞书]
            DC_N[Discord]
            SL_N[Slack]
            MST[微软 Teams]
            WH_N[Webhook]
        end

        subgraph Bots["平台机器人"]
            TG[telegram/ 机器人]
            FS[feishu/ 机器人]
            DC[discord/ 机器人]
            SL[slack/ 机器人]
        end

        subgraph Feed["RSS Feed"]
            FD[Feed 订阅器]
            FG[RSS 生成器]
        end

        subgraph DB["存储 (bbolt / MongoDB)"]
            BDB[(31 个 Bucket)]
        end
    end

    GH --> PC_GH
    GL --> PC_GL
    GT --> PC_GT
    FJ --> PC_FJ
    BB --> PC_BB
    GR --> PC_GR
    WH --> MW

    CM --> RO
    SU --> GH

    MW --> RO
    RO --> QC
    RO --> SY
    RO --> SD
    RO --> RV

    QC --> EB
    SY --> EB
    EB --> DP
    DP --> WP
    WP --> WA
    WA --> BDB
    WP --> LB
    WP --> RV
    WP --> QC
    WP --> SD

    PC_GH --> SY
    PC_GL --> SY
    PC_GT --> SY
    PC_FJ --> SY
    PC_BB --> SY
    PC_GR --> SY

    QC --> SMTP
    SRV --> TG
    SRV --> FS
    SRV --> DC
    SRV --> SL

    SY --> BDB
    QC --> BDB
    EC --> BDB
    SD --> BDB

    EB --> FD
    FD --> FG
```

---

## 3. 每个子系统的详细介绍

### 3.1 CLI 层 (`cmd/asika/` → `lib/commands/`)

| 模块 | 文件 | 说明 |
|------|------|------|
| 入口点 | `cmd/asika/main.go` | 调用 `commands.RootCmd.Execute()` |
| Cobra 根命令 | `lib/commands/root.go` | 所有子命令的根 |
| 子命令 | `lib/commands/pr.go`, `queue.go`, `sync.go`, `stale.go`, `config.go`, `login.go`, `rules.go`, `stats.go`, `version.go`, `watch.go`, `init.go`, `user.go`, `rebase.go`, `cherry_pick.go`, `apikey.go` | 操作 PR、队列、同步、配置等 |
| 自更新 | `lib/commands/selfupdate.go` | 检查 GitHub Release 并下载新版本 |
| 输出格式化 | `lib/formatter/output.go` | 统一 CLI 输出格式 |

CLI 作为一个**客户端**运行，通过 HTTP API 与守护进程（asikad）通信。

### 3.2 Daemon 层 (`cmd/asikad/` → `daemon/server/`)

| 模块 | 文件 | 说明 |
|------|------|------|
| 入口点 | `cmd/asikad/main.go` | 加载配置 → Bootstrap → 启动 Gin 服务 → 信号处理 → 优雅关闭 |
| HTTP 服务器 | `daemon/server/server.go` | 基于 Gin 框架，支持中间件链、模板渲染 |
| 路由 | `daemon/server/routes.go` | RESTful API 路由 + SSR 页面路由 (~200 行路由定义) |
| 核心启动 | `daemon/server/core/bootstrap.go` | `Bootstrap()` 初始化所有子系统: 数据库、平台客户端、事件总线、Worker、机器人、通知器 |

**中间件链**（`daemon/server/middleware.go`）:
1. `initCheckMiddleware` — 初始化检查
2. `LocaleMiddleware` — 国际化
3. `Logger` — 请求日志
4. `gin.Recovery` — 崩溃恢复
5. `metricsMiddleware` — Prometheus 指标
6. `CORS` — 跨域配置
7. `RateLimit` — 限流
8. `AuthMiddleware` — JWT 认证
9. `FingerprintMiddleware` — 设备指纹（可选）

### 3.3 Core 子系统

#### 队列管理器 (`daemon/queue/`)
- **`manager.go`**: `Manager` 结构体，管理合并队列
  - `CheckQueue()` — 每 30 秒检查一次队列
  - `AddToQueue()` — 批准后自动入队
  - `Recover()` — 启动时恢复崩溃前的 in-flight 项目
  - 支持条件表达式（`expr.go`），支持 `serial_worker.go` 串行验证
- 通过 `common/events/bus.go` 发布事件

#### 同步器 (`daemon/syncer/`)
- **`syncer.go`**: `Syncer` 结构体，跨平台同步 PR 状态
  - `SyncOnMerge()` — PR 合并后同步到其他平台
  - 支持重试（3 次，指数退避）
- **`sync_ops.go`**: 具体同步操作（创建 PR、评论等）
- **`pr_state.go`**: PR 状态迁移逻辑
- **`record.go`**: 同步记录持久化

#### 标签器 (`daemon/labeler/`)
- **`labeler.go`**: `Labeler` 结构体，根据 diff 文件路径匹配标签规则
  - `HandlePROpened()` — PR 打开时自动应用标签
  - 支持 `path/` 前缀匹配、`regexp` 正则匹配等规则

#### 审查者 (`daemon/reviewer/`)
- **`reviewer.go`**: `Reviewer` 结构体，自动分配审查者
  - 根据 `lib/commands/rules.go` 定义的审查规则
  - 支持 CODEOWNERS 文件解析（`codeowners.go`）

#### 垃圾检测器 (`daemon/syncer/spam.go`)
- **`SpamDetector`**: 基于关键词、作者黑名单的垃圾 PR 检测
  - `Scan()` — 定时扫描新 PR
  - `HandleSpam()` — 自动关闭/标记垃圾 PR
  - 支持 `AutoClean` 定时清理配置

### 3.4 平台客户端 (`common/platforms/`)

| 客户端 | 文件 | 依赖 SDK |
|--------|------|---------|
| GitHub / GHE | `github.go` | `google/go-github` |
| GitLab | `gitlab.go` | `xanzy/go-gitlab` |
| Gitea | `gitea.go` | `code.gitea.io/sdk/gitea` |
| Forgejo / Codeberg | `gitea.go` (复用) | `code.gitea.io/sdk/gitea` |
| Bitbucket | `bitbucket.go` | 自实现 HTTP 客户端 |
| Gerrit | `gerrit.go` | `andygrunwald/go-gerrit` |

统一**接口**在 `interface.go` 中定义 `PlatformClient`:
- PR 操作: GetPR, ListPRs, ApprovePR, MergePR, ClosePR, ReopenPR, CommentPR
- 标签: AddLabel, RemoveLabel, CreateLabel
- 分支: GetBranch, ListBranches, DeleteBranch
- 审查: RequestReview
- 其他: GetCIStatus, GetApprovals, VerifyWebhookSignature, RevertPR, GetFileContent

### 3.5 事件总线 (`common/events/bus.go`)

**16 种事件类型**:
| 事件 | 常量名 |
|------|--------|
| PR 打开 | `EventPROpened` |
| PR 关闭 | `EventPRClosed` |
| PR 合并 | `EventPRMerged` |
| PR 批准 | `EventPRApproved` |
| PR 加标签 | `EventPRLabeled` |
| PR 同步 | `EventPRSynced` |
| PR 重开 | `EventPRReopened` |
| PR 评论 | `EventPRComment` |
| 检测到垃圾 | `EventSpamDetected` |
| 分支删除 | `EventBranchDeleted` |
| 同步完成 | `EventSyncCompleted` |
| 同步失败 | `EventSyncFailed` |
| PR 回滚 | `EventPRReverted` |
| 通知升级 | `EventNotificationEscalated` |
| 分支推送 | `EventBranchPushed` |
| 标签推送 | `EventTagPushed` |

**设计特点**:
- 全局单例 `globalBus`
- `Subscribe()` 返回 `chan Event`（容量 100）
- `Publish()` **非阻塞广播**：如果订阅者通道已满，丢弃事件并记录警告
- `PublishPR()` 便利方法

### 3.6 Actor 系统 (`daemon/consumer/`)

组成三个层次：

#### 事件分发器 (`consumer.go`)
- `Consumer` 结构体监听事件总线
- 根据事件类型路由到具体 handler
- 持有 `labeler`、`reviewer`、`syncer`、`spamDetector`、`queue`、`staleMgr` 等子系统引用

#### Worker 池 — 动态缩放 (`pool.go`)
```go
type workerPool struct {
    minWorkers   int           // 最小 Worker 数
    maxWorkers   int           // 最大 Worker 数
    scaleUpPct   int           // 扩容阈值（利用率百分比）
    scaleDownPct int           // 缩容阈值
    cooldown     time.Duration // 缩放冷却时间
}
```
- 任务通过 `chan func()` 分发
- 根据当前利用率自动扩缩容
- 收集指标: workers, totalTasks, activeTasks, utilization, scaleUp/DownEvents

#### Writer Actor — 串行写入 (`writer.go`)
- 所有 bbolt 写操作通过单个 goroutine 串行化
- 消除 bbolt 写事务锁竞争（因为 bbolt 内部也串行写）
- 提供背压机制：写请求带 `chan error` 同步等待结果
- 崩溃后自动重启（最多 3 次）

### 3.7 通知系统 (`common/notifier/`)

**接口** (`interface.go`):
```go
type Notifier interface {
    Type() string
    Send(ctx context.Context, title, body string) error
}
```

**实现**:
| 通知渠道 | 文件 | 说明 |
|---------|------|------|
| SMTP 邮件 | `smtp.go` | 基于 `wneessen/go-mail` |
| 企业微信 | `wecom.go` | 支持 Markdown 消息、自定义签名 |
| 钉钉 | `dingtalk.go` | DingTalk 机器人 Webhook |
| Telegram | `telegram.go` | Telegram Bot API |
| 飞书 | `feishu.go` | 飞书机器人 Webhook |
| Discord | `discord.go` | Discord Webhook |
| Slack | `slack.go` | Slack Webhook |
| 微软 Teams | `msteams.go` | Teams 连接器 Webhook |
| Webhook | `webhook.go` | 通用 Webhook |

附加功能:
- **静默时段** (`quiet_hours.go`): 指定时间段内不发送通知
- **失败追踪** (`failure_tracker.go`): 通知失败次数追踪和升级告警
- **去重 / 摘要** (`daemon/server/core/notifier.go`): 5 分钟窗口内同事件去重，支持 Digest 合并

### 3.8 平台机器人 (`daemon/platform/`)

四个交互式机器人，均实现了各自的对话式 PR 管理命令：

| 机器人 | 目录 | 核心文件 | 框架 |
|--------|------|---------|------|
| Telegram | `daemon/platform/telegram/` | `bot.go`, `commands.go`, `commands_pr.go`, `commands_queue.go`, `commands_admin.go`, `callbacks.go`, `users.go`, `helpers.go` | `telebot.v3` |
| 飞书 | `daemon/platform/feishu/` | `bot.go`, `commands.go`, `commands_pr.go`, `commands_admin.go`, `users.go`, `feishu.go` | 自实现 |
| Discord | `daemon/platform/discord/` | `bot.go`, `commands.go`, `commands_pr.go`, `commands_admin.go`, `users.go` | `discordgo` |
| Slack | `daemon/platform/slack/` | `bot.go`, `commands.go`, `commands_pr.go`, `commands_admin.go`, `users.go` | `slack-go/slack` (socketmode) |

所有机器人在 `daemon/server/core/bootstrap.go` 的 `Bootstrap()` 中启动，通过 `daemon/server/core/bots.go` 中对应的 `StartTelegram()`, `StartFeishu()`, `StartDiscord()`, `StartSlack()` 函数初始化。机器人可以查询 PR、管理队列、执行管理操作。

### 3.9 RSS Feed (`daemon/feed/feed.go`)

- **`Feed` 结构体**: 内存中的环形缓冲区，默认最多保存 50 条记录
- **订阅**: `StartFeedSubscriber()` 订阅事件总线，接收 `pr_opened/merged/closed/approved/reopened` 事件
- **RSS 生成**: `GenerateRSS()` 输出 RSS 2.0 XML
- **管理 API**: 通过 HTTP 接口查看和管理 Feed 配置

### 3.10 存储层 (`common/db/`)

**接口** `Storage` (`common/db/db.go`):
- 定义 ~40 个方法，涵盖 PR、用户、配置、审核日志、空间、通知、webhook 等所有持久化操作

**实现**（两种后端）:
1. **bbolt**: 默认实现（嵌入式 BoltDB），`common/db/bbolt.go`（未读取，但从依赖 `go.etcd.io/bbolt` 可知）
2. **MongoDB**: `common/db/mongo.go`（`NewMongoStorage()`）

**31 个 Bucket** (`common/db/buckets.go`):
| Bucket 名称 | 用途 |
|------------|------|
| `config` | 配置快照 |
| `repos` | 仓库信息 |
| `prs` | PR 记录 |
| `logs` | 日志 |
| `queue_items` | 合并队列 |
| `users` | 用户 |
| `sync_history` | 同步历史 |
| `webhook_retries` | Webhook 重试 |
| `config_history` | 配置历史 |
| `api_keys` | API 密钥 |
| `spam_authors` | 垃圾作者 |
| `webhook_health` | Webhook 健康状态 |
| `report_history` | 报告历史 |
| `notification_prefs` | 通知偏好 |
| `notification_dedup` | 通知去重 |
| `team_spaces` | 团队空间 |
| `space_members` | 空间成员 |
| `space_settings` | 空间设置 |
| `issue_pr_links` | Issue-PR 关联 |
| `pr_dependencies` | PR 依赖 |
| `pr_templates` | PR 模板 |
| `serial_queue` | 串行队列 |
| `cross_space_deps` | 跨空间依赖 |
| `escalation_rules` | 升级规则 |
| `pr_stacks` | PR 堆栈 |
| `audit_log_index` | 审计日志索引 |
| `webhook_dedup` | Webhook 去重 |

---

## 4. 实际项目目录结构

```
b/
├── cmd/
│   ├── asika/                  # CLI 入口
│   │   └── main.go             # Cobra 命令调用
│   └── asikad/                 # Daemon 入口
│       └── main.go             # 加载配置 → Bootstrap → Gin 服务 → 优雅关闭
│
├── lib/                        # CLI 层
│   ├── commands/               # Cobra 子命令实现 (21 文件)
│   │   ├── root.go             # 根命令 & 全局标志
│   │   ├── pr.go               # PR 操作
│   │   ├── queue.go            # 队列管理
│   │   ├── sync.go             # 同步
│   │   ├── stale.go            # 过期 PR
│   │   ├── config.go           # 配置管理
│   │   ├── login.go            # 登录
│   │   ├── rules.go            # 规则管理
│   │   ├── stats.go            # 统计
│   │   ├── version.go          # 版本
│   │   ├── watch.go            # 监听
│   │   ├── init.go             # 初始化
│   │   ├── user.go             # 用户管理
│   │   ├── rebase.go           # Rebase
│   │   ├── cherry_pick.go      # Cherry-pick
│   │   ├── apikey.go           # API 密钥
│   │   ├── selfupdate.go       # 自更新
│   │   └── selfupdate_test.go  # 测试
│   └── formatter/
│       └── output.go           # CLI 输出格式化
│
├── common/                     # 共享库
│   ├── auth/                   # JWT / Hash / 设备指纹
│   │   ├── auth.go
│   │   ├── fingerprint.go
│   │   ├── middleware.go
│   │   └── *_test.go
│   ├── ci/                     # CI 检测
│   ├── config/                 # TOML 配置加载
│   ├── crypto/                 # 加密工具
│   ├── db/                     # 存储接口 + bbolt/MongoDB 实现
│   │   ├── db.go               # Storage 接口 + 全局代理函数 (296 行)
│   │   ├── buckets.go          # 31 个 Bucket 常量
│   │   └── ...
│   ├── events/                 # 事件总线
│   │   ├── bus.go              # 发布/订阅 (109 行)
│   │   └── bus_test.go
│   ├── gitutil/                # Git 操作封装
│   ├── i18n/                   # 国际化
│   ├── models/                 # 数据模型
│   │   ├── models.go           # PRRecord, Config 等核心模型
│   │   ├── config.go           # 配置结构体
│   │   ├── notification.go     # 通知模型
│   │   ├── rules.go            # 规则模型
│   │   ├── space.go            # 团队空间模型
│   │   └── stats.go            # 统计模型
│   ├── notifier/               # 通知系统 (17 文件)
│   │   ├── interface.go        # Notifier 接口
│   │   ├── smtp.go             # SMTP 邮件
│   │   ├── wecom.go            # 企业微信 (567 行)
│   │   ├── dingtalk.go         # 钉钉
│   │   ├── telegram.go         # Telegram 通知
│   │   ├── feishu.go           # 飞书通知
│   │   ├── discord.go          # Discord 通知
│   │   ├── slack.go            # Slack 通知
│   │   ├── slack_bot.go        # Slack Bot 通知
│   │   ├── msteams.go          # 微软 Teams
│   │   ├── webhook.go          # 通用 Webhook
│   │   ├── platform.go         # @提及 (GitHub/GitLab/Gitea)
│   │   ├── quiet_hours.go      # 静默时段
│   │   └── failure_tracker.go  # 失败追踪
│   ├── platforms/              # 代码托管平台客户端 (10 文件)
│   │   ├── interface.go        # PlatformClient 接口
│   │   ├── github.go           # GitHub / GHE
│   │   ├── gitlab.go           # GitLab
│   │   ├── gitea.go            # Gitea / Forgejo / Codeberg
│   │   ├── bitbucket.go        # Bitbucket
│   │   ├── gerrit.go           # Gerrit
│   │   ├── helpers.go          # 共享辅助函数
│   │   └── merge_checker.go    # 合并方式检查
│   ├── platformutil/           # 平台共享工具
│   ├── utils/                  # 通用工具
│   └── version/                # 版本信息
│
├── daemon/                     # Daemon 层
│   ├── server/                 # HTTP 服务
│   │   ├── server.go           # Gin 服务器 (170 行)
│   │   ├── router.go           # Router 配置
│   │   ├── routes.go           # 全部 API 路由 (438 行)
│   │   ├── middleware.go       # 中间件
│   │   ├── cors.go             # CORS
│   │   ├── ratelimit.go        # 限流
│   │   ├── health.go           # 健康检查
│   │   ├── metrics.go          # Prometheus 指标
│   │   └── core/               # 核心初始化 (15 文件)
│   │       ├── bootstrap.go    # Bootstrap 入口 (197 行)
│   │       ├── workers.go      # Worker 启动器 (278 行)
│   │       ├── bots.go         # 机器人启动器 (168 行)
│   │       ├── notifier.go     # 通知器初始化 (418 行)
│   │       ├── escalation.go   # 升级 Worker
│   │       ├── migrate.go      # 数据迁移
│   │       ├── reload.go       # 热重载
│   │       └── update.go       # 自更新检查
│   ├── handlers/               # API 处理器 (43 文件)
│   │   ├── pr/                 # PR 子路由处理器
│   │   ├── webhook/            # Webhook 解析 & 重试
│   │   ├── assign.go           # 审查者分配
│   │   ├── prs.go              # PR 列表/详情
│   │   ├── queue.go            # 队列操作
│   │   ├── sync.go             # 同步控制
│   │   ├── auth.go             # 登录/登出
│   │   ├── config.go           # 配置 CRUD
│   │   ├── apikeys.go          # API 密钥
│   │   ├── stats.go            # 统计
│   │   ├── feed.go             # RSS Feed
│   │   ├── events.go           # 事件流 (SSE)
│   │   ├── selfupdate.go       # Web UI 自更新
│   │   ├── spaces.go           # 团队空间
│   │   ├── rules.go            # 规则管理
│   │   ├── revert.go           # PR 回滚
│   │   ├── rebase.go           # Rebase
│   │   ├── stale.go            # 过期 PR
│   │   ├── usage.go            # 使用统计
│   │   ├── backup.go           # 备份/恢复
│   │   ├── pr_templates.go     # PR 模板
│   │   ├── pr_stacks.go        # PR 堆栈
│   │   ├── issue_links.go      # Issue-PR 关联
│   │   ├── cross_space.go      # 跨空间依赖
│   │   ├── notification_prefs.go # 通知偏好
│   │   ├── notifier.go         # 测试通知
│   │   ├── wizard.go           # 初始化向导
│   │   └── fingerprint.go      # 设备指纹
│   ├── consumer/               # Actor 系统 (9 文件)
│   │   ├── consumer.go         # 事件消费者 & 分发
│   │   ├── handlers.go         # 事件处理 (PR打开/关闭/合并/批准等)
│   │   ├── pool.go             # 动态 Worker 池
│   │   ├── writer.go           # 串行 Writer Actor
│   │   ├── comment.go          # PR 评论处理
│   │   ├── pr_links.go         # Issue-PR 关联处理
│   │   └── *_test.go
│   ├── queue/                  # 合并队列 (7 文件)
│   │   ├── manager.go          # 队列管理器 (452 行)
│   │   ├── checker.go          # 队列检查器
│   │   ├── expr.go             # 条件表达式引擎
│   │   ├── serial_worker.go    # 串行验证 Worker
│   │   └── *_test.go
│   ├── syncer/                 # 跨平台同步器 (8 文件)
│   │   ├── syncer.go           # 同步引擎
│   │   ├── sync_ops.go         # 同步操作
│   │   ├── pr_state.go         # PR 状态迁移
│   │   ├── record.go           # 同步记录
│   │   ├── retry.go            # 重试逻辑
│   │   ├── spam.go             # 垃圾 PR 检测 (226 行)
│   │   └── *_test.go
│   ├── reviewer/               # 审查者分配 (3 文件)
│   │   ├── reviewer.go         # 自动分配
│   │   ├── codeowners.go       # CODEOWNERS 解析
│   │   └── reviewer_test.go
│   ├── labeler/                # 标签器 (2 文件)
│   │   ├── labeler.go          # 按 diff 文件路径自动加标签 (232 行)
│   │   └── labeler_test.go
│   ├── stale/                  # 过期 PR 管理 (3 文件)
│   │   ├── stale.go            # Mark/unmark 过期 PR (374 行)
│   │   ├── template.go         # 过期通知模板
│   │   └── stale_test.go
│   ├── polling/                # 轮询器 (2 文件)
│   │   ├── poller.go           # 定时轮询平台 API
│   │   └── poller_test.go
│   ├── feed/                   # RSS Feed (1 文件)
│   │   └── feed.go             # 环形缓冲区 + RSS 生成 (262 行)
│   ├── hooks/                  # Git 钩子 (2 文件)
│   │   └── runner.go           # 钩子执行器
│   ├── templates/              # WebUI HTML 模板
│   ├── reports/                # 定时报告生成
│   └── platform/               # 交互式机器人
│       ├── telegram/           # Telegram 机器人 (11 文件)
│       ├── feishu/             # 飞书机器人 (8 文件)
│       ├── discord/            # Discord 机器人 (7 文件)
│       └── slack/              # Slack 机器人 (6 文件)
│
├── doc/                        # 文档目录
├── testutil/                   # 测试工具 (3 文件)
│   ├── auth.go                 # 测试用认证
│   ├── db.go                   # 测试用数据库
│   └── mocks.go                # Mock 对象
├── .github/workflows/          # CI/CD
├── go.mod                      # module asika, Go 1.25
├── go.sum
├── build.sh                    # 构建脚本
├── asika.toml.example          # 配置示例
├── PROJECT.md                  # 项目文档
├── README.md / README_CN.md    # 说明文档
└── SECURITY.md / CONTRIBUTING.md / ChangeLog.md / LICENSE.md
```
