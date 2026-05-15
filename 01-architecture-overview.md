# Asika 架构总览

## 1. 项目简介

### 1.1 Asika 是什么

Asika（读作 /əˈsiːkə/，uh-SEE-kuh）是一个开源的跨平台 PR（Pull Request）管理工具。名称源自 **Akira**（日语"明"，意为明亮、智慧）和 **seeker**（探索者）的组合——像一个智慧的探索者，扫描你的仓库，找到 PR，检测垃圾，自动打标签，让一切清晰可控。

Asika 诞生的初衷很简单：管理多个平台上的 PR 是一件混乱的事。开发者需要在 GitHub、GitLab、Gitea、Forgejo、Codeberg、Bitbucket 之间来回切换，打开十几个标签页，却仍然可能过早合并或遗漏重要变更。Asika 用一个统一的控制面板解决了这个问题。

### 1.2 七种支持的平台

Asika 原生支持 **七种** 代码托管平台。每种平台都有专用的 SDK 客户端实现，抽象为统一的 `PlatformClient` 接口：

| 平台 | 类型 | SDK 库 | 文件名 |
|------|------|--------|--------|
| GitHub / GHE | SaaS / 自托管 | `google/go-github/v69` | `common/platforms/github.go` |
| GitLab | SaaS / 自托管 | 原生 REST API | `common/platforms/gitlab.go` |
| Gitea | 自托管 | `code.gitea.io/sdk/gitea` | `common/platforms/gitea.go` |
| Forgejo | 自托管 (Gitea 分支) | 同 Gitea SDK | 同 gitea.go |
| Codeberg | SaaS (基于 Forgejo) | 同 Forgejo SDK | 同 gitea.go |
| Bitbucket Cloud | SaaS | `ktrysmt/go-bitbucket` | `common/platforms/bitbucket.go` |
| Gerrit | 自托管 | `andygrunwald/go-gerrit` | `common/platforms/gerrit.go` |

### 1.3 核心功能清单

- **多平台统一管理**: 在单一仪表盘上查看和管理来自 7 个平台的 PR
- **跨平台同步**: 在多个平台之间同步 PR（例如 GitHub → GitLab 双向同步）
- **合并队列**: 内置队列管理器，确保 PR 满足审批和 CI 条件后再合并
- **自动打标签**: 基于文件路径通配符（glob）或正则表达式自动为 PR 打标签
- **自动审查分配**: 基于文件路径、标题关键词或作者自动分配审查者
- **垃圾检测**: 时间窗口 + 标题关键词 + 作者多重维度的垃圾 PR 检测
- **陈旧 PR 管理**: 自动标记和关闭长时间无活动的 PR
- **11 种通知渠道**: 邮件、Telegram、飞书、Discord、Slack、企微、钉钉、Teams 等
- **4 个平台机器人**: Telegram、飞书、Discord、Slack 机器人，可直接在聊天中操作 PR
- **RSS Feed**: 内置 RSS 2.0 订阅源，环形缓冲区存储
- **WebUI**: 嵌入式 HTML 模板 + Gin 框架，PWA 支持
- **细粒度权限**: 三级角色（admin/operator/viewer）+ 六种细粒度权限
- **双存储后端**: 默认嵌入式 bbolt，可选 MongoDB
- **事件驱动架构**: 16 种事件类型的事件总线 + Actor 系统
- **自我更新**: 自动检查并应用新版本
- **CLI 工具**: 完整的命令行工具集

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
        WH[Webhooks 来自各平台]
    end

    subgraph CLI["CLI (asika 命令行)"]
        CM[Cobra 命令树<br/>pr / user / queue / config…]
        SU[自我更新模块<br/>从 GitHub Release 下载]
    end

    subgraph Daemon["守护进程 (asikad)"]
        subgraph HTTP["HTTP 服务器 (Gin 框架)"]
            MW[中间件链<br/>9 层管道]
            RO[API 路由<br/>RESTful + SSR 页面]
        end

        subgraph Core["核心子系统"]
            QC[Queue Manager<br/>合并队列调度器]
            SY[Syncer<br/>跨平台同步引擎]
            LB[Labeler<br/>自动标签引擎]
            RV[Reviewer<br/>审查者分配引擎]
            SD[Spam Detector<br/>垃圾 PR 检测器]
        end

        subgraph Platforms["平台客户端层"]
            PC_GH[GitHub / GHE 客户端]
            PC_GL[GitLab 客户端]
            PC_GT[Gitea 客户端]
            PC_FJ[Forgejo / Codeberg 客户端]
            PC_BB[Bitbucket 客户端]
            PC_GR[Gerrit 客户端]
        end

        subgraph Events["事件总线 Event Bus"]
            EB[事件发布/订阅<br/>16 种事件类型]
        end

        subgraph Actors["Actor 系统 (goroutine 池)"]
            DP[Event Dispatcher<br/>事件分发器]
            WP[Worker Pool<br/>动态缩放的工作池]
            WA[Writer Actor<br/>串行化数据库写入]
        end

        subgraph Notify["通知系统"]
            SMTP[SMTP 邮件]
            WCN[企业微信 WeCom]
            DT[钉钉 DingTalk]
            TG_N[Telegram 通知]
            FS_N[飞书 Feishu 通知]
            DC_N[Discord 通知]
            SL_N[Slack 通知]
            MST[Microsoft Teams]
            WH_N[Webhook 通知]
        end

        subgraph Bots["平台机器人"]
            TG[Telegram 机器人]
            FS[飞书 Feishu 机器人]
            DC[Discord 机器人]
            SL[Slack 机器人]
        end

        subgraph Feed["RSS Feed"]
            FD[Feed Subscriber<br/>订阅事件总线]
            FG[RSS Generator<br/>生成 RSS 2.0 XML]
        end

        subgraph DB["存储层 (bbolt / MongoDB)"]
            BDB[33 个数据桶<br/>PR / 用户 / 配置 / 日志…]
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

## 3. 子系统逐一详解

### 3.1 CLI 层 (asika)

CLI 工具 `asika` 使用 **Cobra** 框架（`spf13/cobra`）构建命令树。代码位于 `cmd/asika/` 和 `lib/commands/`。

**命令树结构：**

```
asika
├── login              # 登录并保存 token
├── wizard             # 交互式配置向导
├── pr
│   ├── list           # 列出 PR
│   ├── show           # PR 详情
│   ├── approve        # 审批
│   ├── close          # 关闭
│   ├── reopen         # 重新打开
│   ├── spam           # 标记垃圾
│   ├── comment        # 评论
│   ├── rebase         # 变基
│   ├── cherry-pick    # 摘樱桃
│   ├── batch-approve  # 批量审批
│   ├── batch-close    # 批量关闭
│   ├── batch-label    # 批量打标签
│   └── schedule-merge # 定时合并
├── queue
│   ├── list / recheck / clear / remove
├── apikey
│   ├── create / list / revoke
├── user
│   ├── list / add / update / delete
├── rules
│   ├── list / add / remove
├── stale
│   ├── check / unmark
├── sync
│   ├── history / retry
├── stats              # DORA 指标
├── config
│   ├── show / set / reload
├── watch
│   ├── prs / stats / team / stream
├── self-update
│   ├── --check / --rollback / --dry-run
└── version
```

**认证方式**：CLI 支持三种认证方式，按优先级递减排列：

1. **`--token` 命令行标志**：最高优先级，用于脚本和 CI
2. **`ASIKA_TOKEN` 环境变量**：次高优先级
3. **`~/.config/asika/config.json`**：由 `asika login` 保存，持久化

其中 token 可以是 **JWT**（来自 `asika login` 登录）或 **API Key**（以 `ak_` 开头）。API Key 使用 `X-API-Key` 请求头，JWT 使用 `Authorization: Bearer`。

**通信模式**：CLI 通过与守护进程（asikad）的 **HTTP API** 通信。默认连接 `http://localhost:8080`，可通过 `--server` 标志或配置中的 `server` 字段覆盖。

#### 3.1.1 CLI → Daemon 调用流程

以下 sequence diagram 展示 CLI 执行 `asika pr list default` 时的完整调用链路：

```mermaid
sequenceDiagram
    participant User as 用户终端
    participant CLI as asika CLI (Cobra)
    participant Config as ~/.config/asika/config.json
    participant HTTP as HTTP 客户端 (net/http)
    participant Daemon as asikad (Gin Server)

    User->>CLI: asika pr list default --output table
    CLI->>CLI: Cobra 解析命令树<br/>prCmd → prListCmd
    CLI->>Config: GetToken(): 读取 JWT 令牌
    Config-->>CLI: jwt_token
    CLI->>CLI: GetServer(): 构建 API URL
    Note over CLI: fmt.Sprintf("%s/api/v1/repos/%s/prs?state=&platform=",<br/>GetServer(cmd), "default")
    CLI->>HTTP: doRequest("GET", url)
    Note over HTTP: http.NewRequest → setAuthHeader<br/>Authorization: Bearer jwt_token
    HTTP->>Daemon: GET /api/v1/repos/default/prs
    Daemon->>Daemon: 中间件链验证<br/>AuthMiddleware 解析 JWT
    Daemon>>HTTP: 200 OK + JSON [{pr_id, title, ...}]
    HTTP-->>CLI: io.ReadAll(resp.Body)
    CLI->>CLI: handleResponse():<br/>json.Unmarshal → []interface{}
    CLI->>User: tabwriter 格式化表格输出
    Note over CLI,User: ID  TITLE  STATE  PLATFORM  CREATED
```

**自我更新**：`asika self-update` 命令从 GitHub Releases 下载最新版本。支持 `--check`（检查更新）、`--dry-run`（预览）、`--rollback`（回滚到上一个版本）。

### 3.2 HTTP 服务器 (Gin 框架)

HTTP 服务器基于 **Gin** 框架构建，代码位于 `daemon/server/`。核心结构体 `Server` 包含 `engine`（Gin 引擎）、`httpSrv`（标准 `http.Server`）、`cfg`（配置）、`clients`（平台客户端映射）。

在 `NewServer` 中，`parseFS` 从嵌入式模板文件系统加载 HTML 模板，支持 `t` 和 `currentLang` 两个模板函数——前者用于国际化翻译，后者获取当前语言。

**9 层中间件链**（注册顺序即执行顺序）：

```mermaid
graph LR
    A["1. initCheckMiddleware<br/>初始化检查"] -->
    B["2. LocaleMiddleware<br/>国际化语言检测"] -->
    C["3. Logger<br/>请求日志"] -->
    D["4. gin.Recovery<br/>panic 恢复"] -->
    E["5. metricsMiddleware<br/>Prometheus 指标"] -->
    F["6. CORS<br/>跨域配置"] -->
    G["7. RateLimit<br/>速率限制"] -->
    H["8. AuthMiddleware<br/>JWT + API Key 认证"] -->
    I["9. FingerprintMiddleware<br/>设备指纹认证"]
```

每一层的职责：

1. **initCheckMiddleware**: 检查配置是否已加载。未初始化时，API 返回 503，浏览器重定向到 `/wizard` 设置向导
2. **LocaleMiddleware**: 先检查 `asika_lang` cookie，若不存在则解析 `Accept-Language` 请求头，设置 i18n 区域设置
3. **Logger**: 记录每次请求的方法、路径、状态码、延迟、客户端 IP
4. **gin.Recovery**: Gin 内置，捕获 panic 防止服务器崩溃
5. **metricsMiddleware**: 跟踪请求总数、活跃连接数和延迟分布（P50/P90/P99）
6. **CORS**: 配置跨域允许的来源，对 preflight 请求返回 204
7. **RateLimit**: 基于 token bucket 的速率限制，默认每秒 10 个请求，burst 20
8. **AuthMiddleware**: JWT 认证（支持 Bearer header 和 cookie 两种方式），回退到 API Key（`X-API-Key` header），跳过 `/health`、`/login`、`/wizard`、`/api/v1/auth` 等公开路径
9. **FingerprintMiddleware**: 设备指纹认证，检查 `X-Fingerprint-Token` header 或 `Authorization: Fingerprint` 格式

**路由注册**（`setupRoutes` 方法）分为四个区域：

- **公开路由**: `/health`（健康检查）、`/metrics`（指标端点）、`/debug/pprof`（性能分析，可选）
- **认证路由**: `/api/v1/auth/login`、`/api/v1/auth/logout`
- **向导路由**: `/api/v1/wizard`（GET 步骤列表、提交步骤、完成向导）
- **受保护路由**（`/api/v1` 下）: 使用 `RequireAuth()` 中间件保护，覆盖 PR 操作、队列管理、用户管理、配置管理、API 密钥、统计数据、审计日志、备份等所有功能

SSR 页面路由（`/dashboard`、`/prs`、`/queue`、`/config` 等）使用 `SSRAuthRequired()` 中间件，未认证时重定向到 `/login`。

#### 3.2.1 Webhook → 中间件 → 核心子系统数据流

Webhook 请求经过完整的中间件链后，由 webhook handler 解析并发布事件到事件总线，触发各核心子系统：

```mermaid
flowchart LR
    subgraph Input["Webhook 入口"]
        WH_REQ["POST /webhook/:rg/:platform<br/>来自 GitHub/GitLab/Gitea 等"]
    end

    subgraph MW["中间件链 (9 层)"]
        IC["1. initCheckMiddleware<br/>初始化检查"]
        LOC["2. LocaleMiddleware<br/>语言检测"]
        LOG["3. Logger<br/>slog 结构化日志"]
        REC["4. Recovery<br/>panic 恢复"]
        MET["5. MetricsMiddleware<br/>请求计数/P50/P90/P99"]
        CORS["6. CORS<br/>跨域配置"]
        RL["7. RateLimit<br/>token bucket 限流"]
        AUTH["8. AuthMiddleware<br/>JWT + API Key"]
        FP["9. FingerprintMiddleware<br/>设备指纹"]
    end

    subgraph WH_Handler["Webhook 路由处理器"]
        WH_VERIFY["验证签名<br/>按平台不同算法"]
        WH_DEDUP["去重检查<br/>webhook_dedup 桶"]
        WH_PARSE["解析事件<br/>按平台解析 payload"]
        WH_STORE["存储重试记录<br/>webhook_retries 桶"]
    end

    subgraph EB_Pub["事件发布"]
        PUBPR["PublishPR(pr_opened, ...)<br/>非阻塞广播"]
    end

    subgraph Core_Trigger["核心子系统响应"]
        QCT["Queue Manager<br/>检查合并条件"]
        SYT["Syncer<br/>跨平台同步"]
        SDT["Spam Detector<br/>关键词/频率检测"]
        LBT["Labeler<br/>文件模式匹配标签"]
        RVT["Reviewer<br/>规则/CODEOWNERS"]
    end

    WH_REQ --> IC --> LOC --> LOG --> REC --> MET --> CORS --> RL --> AUTH --> FP
    FP --> WH_VERIFY --> WH_DEDUP --> WH_PARSE --> WH_STORE
    WH_STORE --> PUBPR
    PUBPR --> QCT
    PUBPR --> SYT
    PUBPR --> SDT
    PUBPR --> LBT
    PUBPR --> RVT
```

每一层中间件都有明确的职责边界，保证了认证、授权、限流、日志等横切关注点与业务逻辑分离。Webhook handler 处理完后不直接返回数据给核心子系统，而是通过事件总线异步触发——这种设计使系统具有高度可扩展性。

### 3.3 Core 子系统

Core 子系统的五个核心组件在 `daemon/` 的多个包中实现。它们在 `Bootstrap` 阶段被初始化并相互连接。

#### 3.3.1 Queue Manager (合并队列)

**位置**: `daemon/queue/manager.go`

`Manager` 结构体是合并队列的核心。它维护一个配置引用和平台客户端映射，内含一个 `Checker` 负责实际的条件验证。

**核心流程**：

1. **Recover**: 启动时扫描队列中遗留的 `merging` 或 `checking` 状态项。如果上一次运行时守护进程崩溃，这些项会卡住。Recover 检查 PR 是否已实际合并（若是则移除），否则重置为 `waiting` 状态
2. **CheckQueue**: 30 秒一次的 ticker 驱动。遍历所有 `waiting` 状态的队列项，检查每个 PR 的合并条件是否全部满足
3. **合并条件**（通过 `MergeCriteria` 结构体定义）：
   - **RequiredApprovals**: 所需审批人数（默认 1）
   - **ApprovedBy**: 已批准的用户列表
   - **CIStatus**: CI 状态（`success` / `failure` / `pending`）
   - **FastForwardOnly**: 是否只允许快进合并，此时自动变基
   - **Expression**: 可选的合并条件表达式（支持变量：`approvals`、`required`、`ci`、`conflict`、`draft`、`core_approved`、`author`、`age_hours`、`label`），例如 `"approvals >= 2 AND ci == success AND NOT conflict"`
4. **Scheduled Merge**: 通过 `POST /api/v1/repos/:rg/prs/:id/schedule-merge` 可以设置 PR 在未来某个时间点自动排入合并队列

#### 3.3.2 Syncer (跨平台同步)

**位置**: `daemon/syncer/syncer.go`

`Syncer` 负责在多个代码托管平台之间同步 PR。它使用 `sync.Map` 以仓库组为粒度管理锁，防止同一组同时进行多个同步操作。

**工作流程**：

1. 当一个 PR 在源平台被创建或更新时，Syncer 获取该 PR 的完整信息
2. 通过 `getTargetPlatforms` 确定所有目标平台（排除源平台）
3. 对于每个目标平台，使用 `git clone` 将源仓库克隆到工作目录
4. 将变更推送到目标平台的对应仓库
5. 在目标平台上创建或更新对应的 PR/MR
6. 记录同步记录到数据库（使用 Writer Actor 串行化写入）

**同步记录** (`SyncRecord`) 包含：ID、PR ID、仓库组、源平台、目标平台、分支、提交 SHA、状态、错误信息、时间戳。

**配置选项**：
- `sync_pr_state`: 是否在同步后自动合并/关闭目标平台上的对应 PR
- 每个仓库组可以独立设置同步行为

#### 3.3.3 Labeler (自动标签)

**位置**: `daemon/labeler/labeler.go`

`Labeler` 根据预定义的标签规则自动为 PR 打标签。规则支持两种匹配方式：

1. **Glob 模式**: `"**/*.go"` → 标签 `"go"`，颜色 `"#00ADD8"`
2. **正则模式**: `"regex:^.*test.*$"` → 标签 `"has-tests"`

**规则特性**：
- **优先级**: 数字越大越优先评估
- **独占标志**: `exclusive = true` 时，匹配后停止后续规则
- **热重载**: 标签规则存储在配置中，修改后无需重启
- **每仓库组覆盖**: 全局规则基础上，每个仓库组可以有额外的标签规则

#### 3.3.4 Reviewer (审查分配)

**位置**: `daemon/reviewer/reviewer.go`

`Reviewer` 自动分配 PR 审查者。规则支持三种作用域：

1. **文件路径匹配** (`file:`): 匹配 PR 变更的文件路径，例如 `"src/frontend/**"` → 审查者 `["frontend-lead", "ux-reviewer"]`
2. **标题匹配** (`title:`): 匹配 PR 标题关键词，例如 `"title:security"` → 审查者 `["security-team"]`
3. **作者匹配** (`author:`): 匹配 PR 创建者，例如 `"author:bot-account"` → 审查者 `["admin1"]`

**CODEOWNERS 支持**：Reviewer 还包含 `codeowners.go`，可以解析仓库中的 `CODEOWNERS` 文件来分配审查者。

#### 3.3.5 Spam Detector (垃圾检测)

**位置**: `daemon/syncer/spam.go` + `daemon/syncer/spam_detector_test.go`

`SpamDetector` 使用三重检测机制识别垃圾 PR：

**检测维度**：

| 触发条件 | 描述 | 配置参数 |
|----------|------|----------|
| `trigger_on_author` | 同一作者在时间窗口内创建过多 PR | `threshold` (默认 3) + `time_window` (默认 10m) |
| `trigger_on_similar_title` | 标题相似度超过阈值 | `title_similarity_threshold` (默认 0.6) |
| `trigger_on_title_kw` | 标题包含关键词列表 | 关键词数组，如 `["spam", "fix typo"]` |

**自动清理**：当 `auto_clean_enabled = true` 时，Spam Detector 会定期重置关键词列表和作者触发器，防止攻击者了解检测机制后绕过。

**检测流程**：

```mermaid
flowchart LR
    A["新 PR 到达"] --> B{"时间窗口内<br/>该作者 PR 数 > 阈值?"}
    B -->|是| C["垃圾标记"]
    B -->|否| D{"标题相似度<br/>> 阈值?"}
    D -->|是| C
    D -->|否| E{"标题包含<br/>关键词?"}
    E -->|是| C
    E -->|否| F["正常 PR"]
```

### 3.4 平台客户端层

平台客户端位于 `common/platforms/` 包中，所有实现都遵循统一的 `PlatformClient` 接口。该接口定义了 20+ 个方法，涵盖 PR 生命周期中的全部操作。

**接口定义** (`common/platforms/interface.go`)：

```go
type PlatformClient interface {
    // PR 操作
    GetPR(ctx, owner, repo, number) *PRRecord
    ListPRs(ctx, owner, repo, state) []*PRRecord
    ApprovePR(ctx, owner, repo, number) error
    MergePR(ctx, owner, repo, number, method) error
    ClosePR(ctx, owner, repo, number) error
    ReopenPR(ctx, owner, repo, number) error
    CommentPR(ctx, owner, repo, number, body) error
    AddLabel/RemoveLabel/CreateLabel(ctx, ...)
    
    // 分支操作
    GetBranch/ListBranches/DeleteBranch/GetDefaultBranch
    
    // CI 状态
    GetCIStatus(ctx, owner, repo, commitSHA) (string, error)
    
    // 合并方式
    GetDefaultMergeMethod/HasMultipleMergeMethods
    
    // 审批
    GetApprovals(ctx, owner, repo, number) ([]string, error)
    
    // Webhook 验证
    VerifyWebhookSignature(body, signature) bool
    
    // 增强功能
    GetPRCommits / GetDiffFiles / GetPRBranchInfo
    RequestReview / RevertPR / GetPRBody / GetFileContent
}
```

**各平台实现特点**：

- **GitHub**: 使用 `google/go-github/v69` SDK，支持 GitHub Enterprise Server（通过 `github_base_url` 配置）
- **GitLab**: 使用原生 REST API，支持自托管实例（通过 `gitlab_base_url` 配置）
- **Gitea**: 使用 `code.gitea.io/sdk/gitea` SDK
- **Forgejo**: 复用 Gitea SDK，通过 `forgejo_base_url` 配置
- **Codeberg**: 复用 Forgejo 客户端实现，默认使用 `https://codeberg.org`
- **Bitbucket**: 使用 `ktrysmt/go-bitbucket` SDK
- **Gerrit**: 使用 `andygrunwald/go-gerrit` SDK，需要用户名 + 密码认证

### 3.5 Event Bus (事件总线)

**位置**: `common/events/bus.go`

事件总线是 Asika 的神经中枢。基于内存中的发布/订阅模式实现，提供一个全局单例 `globalBus`。

**16 种事件类型**：

```go
EventPROpened              = "pr_opened"               // PR 被创建
EventPRClosed              = "pr_closed"               // PR 被关闭
EventPRMerged              = "pr_merged"               // PR 被合并
EventPRApproved            = "pr_approved"             // PR 获得审批
EventPRLabeled             = "pr_labeled"              // PR 被标记标签
EventPRSynced              = "pr_synced"               // PR 被同步
EventPRReopened            = "pr_reopened"             // PR 被重新打开
EventPRComment             = "pr_comment"              // PR 收到评论
EventSpamDetected          = "spam_detected"           // 检测到垃圾 PR
EventBranchDeleted         = "branch_deleted"          // 分支被删除
EventSyncCompleted         = "sync_completed"          // 平台同步完成
EventSyncFailed            = "sync_failed"             // 平台同步失败
EventPRReverted            = "pr_reverted"             // PR 被回滚
EventNotificationEscalated = "notification_escalated"  // 通知被升级
EventBranchPushed          = "branch_pushed"           // 分支推送
EventTagPushed             = "tag_pushed"              // 标签推送
```

**技术细节**：

- `Subscribe()` 返回一个带缓冲（100）的 channel。订阅者（Consumer、Feed Subscriber、SSE 流）在初始化时注册
- `Publish()` 对每个 subscriber 使用非阻塞发送——如果某 subscriber 的 channel 满了，事件被丢弃并记录警告，防止慢 subscriber 阻塞整个系统。丢弃阈值在 `bus.go` 中通过 channel buffer 大小控制
- `PublishPR()` 快捷方法自动填充 RepoGroup、Platform、PR 和时间戳，减少重复代码
- 订阅者可以随时调用 `Unsubscribe()` 取消订阅，内部通过切片删除实现 O(n) 复杂度。实际运行中订阅者数量很少（通常 2~5 个），因此这不是性能瓶颈

**事件处理模式**：事件从产生到被处理，遵循"发布-订阅-分发-执行"四步模式：

1. **发布**：系统中任何位置（Webhook handler、API handler、定时任务）调用 `Publish()` 或 `PublishPR()`
2. **订阅**：`Consumer.Start()` 中调用 `events.Subscribe()` 获取事件 channel
3. **分发**：`Consumer.dispatch()` 使用类型 switch 将不同事件路由到不同处理函数
4. **执行**：处理函数通过 `workerPool.Submit()` 提交到 goroutine 池异步执行

这种模式的好处是发布者不需要知道谁在消费事件，新增事件类型不需要修改事件总线的核心代码。

**背压与慢消费者处理**：事件总线本身没有背压机制——buffer 满了就丢弃。真正的背压由 Actor 系统提供。Worker Pool 的任务队列满了之后，`Submit()` 会阻塞，从而让事件分发器停止消费，形成从数据库写入到事件源的反压链路。

### 3.6 Actor 系统

Actor 系统实现了从事件到数据库写入的完整流水线，代码位于 `daemon/consumer/`。

```mermaid
sequenceDiagram
    participant EB as Event Bus
    participant DP as Event Dispatcher
    participant WP as Worker Pool
    participant LB as Labeler
    participant RV as Reviewer
    participant QC as Queue Manager
    participant SD as Spam Detector
    participant WA as Writer Actor
    participant DB as bbolt/MongoDB

    EB->>DP: 发布事件
    DP->>WP: 提交任务到工作池
    WP->>LB: 执行自动标签
    WP->>RV: 执行审查分配
    WP->>QC: 检查合并队列
    WP->>SD: 检测垃圾
    WP->>WA: 提交写入请求
    WA->>DB: 串行化写入 PR 数据
```

#### 3.6.1 Event Dispatcher (事件分发器)

`Consumer` 结构体是事件分发器的实现。它订阅事件总线，在 `Start()` 方法中启动一个 goroutine 持续监听事件 channel。

`dispatch` 方法使用类型 switch 将不同事件路由到对应的处理函数，并通过 `c.workers.Submit()` 提交到 Worker Pool：

```go
switch event.Type {
case EventPROpened:   workers.Submit(func() { c.handlePROpened(event) })
case EventPRClosed:   workers.Submit(func() { c.handlePRClosed(event) })
case EventPRMerged:   workers.Submit(func() { c.handlePRMerged(event) })
case EventPRApproved: workers.Submit(func() { c.handlePRApproved(event) })
// ... 其他事件类型
}
```

#### 3.6.2 Worker Pool (动态缩放工作池)

**位置**: `daemon/consumer/pool.go`

Worker Pool 是一个动态缩放的 goroutine 池，根据任务队列的利用率自动调整工作 goroutine 的数量。

**配置参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `min_workers` | 2 | 最小工作 goroutine 数 |
| `max_workers` | 8 | 最大工作 goroutine 数 |
| `scale_up_pct` | 75 | 队列利用率超过此百分比时扩容 |
| `scale_down_pct` | 25 | 队列利用率低于此百分比时缩容 |
| `cooldown_secs` | 30 | 扩缩容后的冷却时间 |
| `stats_interval` | "30s" | 指标统计间隔 |

**扩缩容逻辑**（`adjust` 方法）：

```
队列利用率 = (已用容量 / 总容量) × 100

如果 利用率 >= scale_up_pct  且 当前 worker 数 < max_workers → 新增一个 worker
如果 利用率 <= scale_down_pct 且 当前 worker 数 > min_workers → 移除一个 worker
```

**优雅关闭**：当 `Stop()` 被调用时，停止 channel 被关闭。剩余的 worker 会继续处理队列中已有的任务直到完成，然后退出。

#### 3.6.3 Writer Actor (串行化 bbolt 写入)

**位置**: `daemon/consumer/writer.go`

bbolt 内部已经序列化写入事务，但如果多个 goroutine 同时写入，仍然会产生锁竞争。Writer Actor 通过将所有写入集中到 **单一 goroutine** 解决了这个问题——同时提供了背压机制。

**架构**：

```mermaid
flowchart LR
    A["Worker 1"] --> C["write request channel<br/>buffer: 256"]
    B["Worker 2"] --> C
    C --> D["Writer Goroutine<br/>单线程处理"]
    D --> E["bbolt DB"]
```

**写入请求** (`writeRequest`) 包含：key、value 字节数组、PR ID（用于索引）、仓库组、PR 编号，以及一个 `result chan error` 用于同步等待结果。

**恐慌恢复**：Writer Actor 如果 panic，会在最多 3 次内重启自身，防止单个写入错误导致整个系统崩溃。

#### 3.6.4 完整事件处理流水线图

从事件源到数据库持久化的完整 pipeline：

```mermaid
flowchart TD
    subgraph Sources["事件源"]
        S1["Webhook 处理完成<br/>daemon/handlers/webhook/"]
        S2["Poller 轮询发现变更<br/>daemon/polling/poller.go"]
        S3["API 操作<br/>approve/close/reopen"]
        S4["定时任务<br/>checker/detector"]
    end

    subgraph EB["事件总线 (common/events/bus.go)"]
        PUB["Publish(event)<br/>sync.RWMutex 保护"]
        CH["Channel<br/>buffer=100"]
    end

    subgraph DISP["Event Dispatcher (daemon/consumer/consumer.go)"]
        SUB["Subscribe() → 注册 channel"]
        SWITCH["dispatch()<br/>switch event.Type"]
    end

    subgraph WP["Worker Pool (daemon/consumer/pool.go)"]
        Q["任务队列<br/>channel 缓冲"]
        ADJ["adjust()<br/>每 30s 检查利用率"]
        W1["Worker 1"]
        W2["Worker 2"]
        WN["Worker N<br/>(min=2, max=8)"]
    end

    subgraph Handlers["处理函数"]
        H_OPEN["handlePROpened()"]
        H_CLOSE["handlePRClosed()"]
        H_MERGE["handlePRMerged()"]
        H_APPR["handlePRApproved()"]
        H_REOP["handlePRReopened()"]
        H_SPAM["handleSpamDetected()"]
    end

    subgraph WA["Writer Actor (daemon/consumer/writer.go)"]
        W_CH["writeRequest chan<br/>buffer=256"]
        W_GO["Writer Goroutine<br/>串行化 db.Put"]
    end

    subgraph DB["数据库持久化"]
        BDB["bbolt DB<br/>db.Update(fn)"]
        IDX["PR 索引写入<br/>PutPRWithIndex()"]
    end

    S1 --> PUB
    S2 --> PUB
    S3 --> PUB
    S4 --> PUB
    PUB --> CH
    CH --> SUB
    SUB --> SWITCH
    SWITCH -->|EventPROpened| WQ["workers.Submit()"]
    SWITCH -->|EventPRClosed| WQ
    SWITCH -->|EventPRMerged| WQ
    SWITCH -->|EventPRApproved| WQ
    WQ --> Q
    Q --> W1
    Q --> W2
    Q --> WN
    ADJ -->|scale up/down| WN
    W1 --> H_OPEN
    W2 --> H_CLOSE
    WN --> H_MERGE
    W1 --> H_APPR
    W2 --> H_REOP
    WN --> H_SPAM
    H_OPEN --> W_CH
    H_CLOSE --> W_CH
    H_MERGE --> W_CH
    H_APPR --> W_CH
    H_REOP --> W_CH
    H_SPAM --> W_CH
    W_CH --> W_GO
    W_GO -->|serial write| BDB
    W_GO -->|maintain indices| IDX
```

这条 pipeline 的核心设计原则是：**事件处理并行化，数据库写入串行化**。由于 bbolt 本身要求单 goroutine 写入，Writer Actor 将所有写入操作集中在一条 goroutine 中，避免了锁竞争。而 Worker Pool 则提供了弹性计算能力，在负载高时自动扩容、低负载时自动缩容。

### 3.7 通知系统

通知系统位于 `common/notifier/` 包和 `daemon/server/core/notifier.go`。

**11 种通知渠道**：

```mermaid
graph TB
    subgraph N["Asika 通知系统"]
        SMTP["SMTP 邮件<br/>smtp"]
        WCN["企业微信 WeCom<br/>wecom"]
        DT["钉钉 DingTalk<br/>dingtalk"]
        TGN["Telegram<br/>telegram"]
        FSN["飞书 Feishu<br/>feishu"]
        DCN["Discord<br/>discord"]
        SLN["Slack<br/>slack / slack_bot"]
        MST["Microsoft Teams<br/>msteams"]
        WHN["Webhook<br/>webhook"]
        GHA["GitHub @提及<br/>github_at"]
        GLA["GitLab @提及<br/>gitlab_at"]
    end
```

**通知去重与摘要**：

当同一个 PR 在 5 分钟内发生多个事件时，只有第一个事件立即发送通知。后续事件被缓存到去重缓冲区。5 分钟后，所有缓存的事件被合并为一条摘要通知：

```
📋 PR uuid-123: 3 个事件
  • approved
  • ci_passed
  • labeled ×2
```

**故障告警**：当某个通知渠道连续发送失败 3 次后，Asika 自动通过其他所有配置的渠道发送故障告警。每个渠道独立跟踪失败次数，成功发送后计数器重置。

**静默时段**：可配置 `[quiet_hours]`，在指定时间段内抑制非紧急通知。紧急事件类型（`spam_detected`、`sync_failed`）可以配置为绕过静默时段。升级角色决定静默时隙哪些通知类型保持活动。

**通知首选项**：每个用户可以设置自己的通知偏好，包括启用/禁用特定通知渠道和事件类型。系统维护一个 30 秒 TTL 的缓存来优化频繁检查。

**通知过滤器**：系统支持多种过滤条件决定是否发送通知：
- **事件类型过滤**：每个用户可以独立开启或关闭每种事件的推送
- **摘要模式过滤**：`realtime`（即时发送）、`hourly`（每小时汇总）、`daily`（每日汇总）
- **静默时段覆盖**：用户级别的静默时段覆盖全局配置，适合跨时区团队协作
- **关键事件绕过**：`spam_detected`、`sync_failed` 等关键事件类型配置为总是发送，不受静默时段影响

**故障告警链路**：`failure_tracker.go` 中的 `FailureTracker` 结构体维护一个 `sync.Map`，key 为 notifier 类型，value 为连续失败次数。每成功发送一次重置计数器。当连续失败达到阈值（默认 3 次）时，调用 `SendFaultAlert()` 通过其他所有正常渠道发送告警。

```mermaid
sequenceDiagram
    participant NT as Notifier Channel
    participant FT as FailureTracker
    participant FA as Fault Alert
    participant Other as 其他通知渠道

    NT->>NT: SendNotification()<br/>调用外部 API
    NT->>FT: RecordFailure()
    FT->>FT: failures[channel]++
    FT->>FT: 检查连续失败次数
    FT->>FT: 达到阈值(3)?
    FT->>FA: 是，触发故障告警
    FA->>Other: 通过其他渠道发送<br/>[Fault Alert] 通知
    Note over Other: "Notifier telegram failed<br/>3 consecutive times"
    NT->>NT: 下次发送成功
    NT->>FT: RecordSuccess()
    FT->>FT: failures[channel] = 0
```

### 3.8 平台机器人

Asika 为四个聊天平台实现了机器人，允许用户直接在聊天中执行 PR 操作。

**通用命令集**（各平台语法略有差异）：

| 命令 | 功能 |
|------|------|
| `prs <group>` | 列出 PR |
| `pr <group> <id>` | 显示 PR 详情 |
| `approve <group> <id>` | 审批 PR |
| `close <group> <id>` | 关闭 PR |
| `reopen <group> <id>` | 重新打开 |
| `spam <group> <id>` | 标记垃圾 |
| `rebase <group> <id>` | 变基 |
| `cherrypick <group> <id> <branch>` | 摘樱桃 |
| `queue <group>` | 查看队列 |
| `recheck <group>` | 重新检查 |
| `config` | 显示配置 |
| `help` | 帮助 |

**各机器人实现位置**：

| 平台 | 位置 | SDK |
|------|------|-----|
| Telegram | `daemon/platform/telegram/` | Bot API（HTTP） |
| 飞书 Feishu | `daemon/platform/feishu/` | `larksuite/oapi-sdk-go/v3` |
| Discord | `daemon/platform/discord/` | `bwmarrin/discordgo` |
| Slack | `daemon/platform/slack/` | `slack-go/slack` |

**权限模型**（TOML 配置）：

```toml
[telegram]
admin_ids    = [123456789]    # 管理员：完全访问
operator_ids = [987654321]    # 操作员：PR 操作
viewer_ids   = [111222333]    # 查看者：只读
```

当三个列表都为空时，机器人对所有人开放（向后兼容）。只有 `admin_ids` 设置时，只有列表中的用户是管理员，其他人被拒绝。

### 3.9 RSS Feed

RSS Feed 系统位于 `daemon/feed/feed.go`，使用环形缓冲区存储最近的 PR 事件。

**核心数据结构**：`Feed` 结构体维护一个 `[]FeedItem` 切片，容量上限由配置中的 `max_items`（默认 50）控制。

**事件订阅**：`StartFeedSubscriber()` 订阅事件总线，监听 `pr_opened`、`pr_merged`、`pr_closed`、`pr_approved`、`pr_reopened` 五种事件类型，将其转换为 `FeedItem` 并追加到环形缓冲区。

**RSS 生成**：`GenerateRSS()` 方法将 `[]FeedItem` 转换为 RSS 2.0 XML 格式（`<rss version="2.0">`），包含 title、link、description、author、pubDate、guid 等标准元素。

**访问端点**：通过 `GET /feed.xml` 访问 RSS 订阅源。支持按仓库组过滤。

### 3.10 存储层

存储层位于 `common/db/` 包，定义了完整的 `Storage` 接口和两种实现。

**双后端策略**：

```mermaid
graph TB
    subgraph APP["应用层"]
        API["db.Put('prs', key, value)"]
        API2["db.Get('users', username)"]
        API3["db.ForEach('queue_items', fn)"]
    end
    
    subgraph ADAPTER["统一 Storage 接口"]
        PUT["Put(bucket, key, value)"]
        GET["Get(bucket, key)"]
        FOREACH["ForEach(bucket, fn)"]
    end
    
    subgraph BBOLT["bbolt 实现<br/>common/db/bbolt_core.go"]
        BDB["go.etcd.io/bbolt<br/>嵌入式数据库"]
    end
    
    subgraph MONGO["MongoDB 实现<br/>common/db/mongo_core.go"]
        MDB["MongoDB<br/>远程数据库"]
    end
    
    APP --> ADAPTER
    ADAPTER --> BBOLT
    ADAPTER --> MONGO
```

**33 个数据桶**（`common/db/buckets.go`）：

| 桶名 | 用途 |
|------|------|
| `config` | 活跃配置 |
| `repos` | 仓库信息 |
| `prs` | PR 记录 |
| `logs` | 审计日志 |
| `queue_items` | 合并队列 |
| `users` | 用户数据 |
| `sync_history` | 同步历史 |
| `pr_index_by_id` | PR ID 索引 |
| `pr_index_by_rg_num` | 仓库组+编号索引 |
| `webhook_retries` | Webhook 重试队列 |
| `config_history` | 配置变更历史 |
| `api_keys` | API 密钥 |
| `spam_authors` | 垃圾作者记录 |
| `webhook_health` | Webhook 健康状态 |
| `report_history` | 报告历史 |
| `notification_prefs` | 通知偏好 |
| `notification_dedup` | 通知去重 |
| `team_spaces` | 团队空间 |
| `space_members` | 空间成员 |
| `space_settings` | 空间设置 |
| `issue_pr_links` | Issue-PR 链接 |
| `pr_dependencies` | PR 依赖 |
| `pr_templates` | PR 模板 |
| `serial_queue` | 串行合并验证 |
| `cross_space_deps` | 跨空间依赖 |
| `escalation_rules` | 升级规则 |
| `pr_stacks` | PR 栈/链 |
| `audit_log_index` | 审计日志索引 |
| `webhook_dedup` | Webhook 去重 |

#### 存储操作的读写模式

系统中的数据访问模式可以分为三个类别：

**读密集操作**：
- 用户频繁查询 `/api/v1/repos/:rg/prs`，通过 `GetPRByIndex()` 使用二级索引 O(1) 查找
- 队列检查器每 30s 扫描所有 `queue_items`，通过 `BucketForEachPrefix` 按仓库组前缀遍历
- 配置读取通过缓存优化，减少对 `config` 桶的直接访问

**写密集操作**：
- Webhook 处理为每个事件写入 PR 记录和审计日志
- Worker Pool 中的多个 goroutine 同时产生写入请求，全部通过 Writer Actor 串行化
- 同步操作记录 `sync_history`，每条同步尝试都写入完整记录

**事务性操作**：
- `PutPRWithIndex()` 同时写入 `prs`、`pr_index_by_id`、`pr_index_by_rg_num` 三个桶，保证原子性
- 配置更新写入 `config` 桶的同时在 `config_history` 创建快照，支持回滚
- 用户删除需要清理关联的 `notification_prefs` 和 API 密钥

#### 数据迁移

跨引擎迁移通过 `common/db/bbolt_migrate.go` 和 `common/db/mongo_migrate.go` 实现：

```go
func MigrateBboltToMongo(bboltDB *bboltStorage, mongoDB *mongoStorage) error
func MigrateMongoToBbolt(mongoDB *mongoStorage, bboltDB *bboltStorage) error
```

迁移过程会枚举所有桶，逐条复制数据。对于大型数据库，这可能是一个长时间操作。迁移过程中系统进入只读模式。

## 4. 数据流描述

以下是一个 PR 从 Webhook 接收到合并完成的完整数据流：

```mermaid
sequenceDiagram
    participant GH as GitHub
    participant WH as Webhook Handler
    participant EB as Event Bus
    participant DP as Event Dispatcher
    participant WP as Worker Pool
    participant LB as Labeler
    participant RV as Reviewer
    participant QC as Queue Manager
    participant WA as Writer Actor
    participant DB as bbolt 存储
    participant NF as Notifier
    participant FS as RSS Feed

    GH->>WH: POST /webhook/:rg/github (pr_opened)
    WH->>WH: 验证签名<br/>去重检查<br/>存储重试记录
    WH->>WH: 解析事件 (parseGitHubWebhook)
    WH->>EB: PublishPR(pr_opened, ...)
    EB->>DP: 订阅者收到事件
    DP->>WP: Submit(handlePROpened)
    WP->>LB: 执行自动标签
    LB->>GH: AddLabel(ctx, ...)
    WP->>RV: 执行审查分配
    RV->>GH: RequestReview(ctx, ...)
    WP->>WA: write(key, data, prID)
    WA->>DB: db.PutPRWithIndex(key, value, ...)
    WP->>QC: 检查是否需要加入合并队列
    QC->>GH: GetApprovals(ctx, ...)
    QC->>GH: GetCIStatus(ctx, ...)
    QC->>DB: 存储队列项
    QC->>EB: PublishPR(pr_approved, ...)
    EB->>FS: Feed Subscriber 收到事件
    FS->>FS: FeedItem 追加到环形缓冲区
    EB->>NF: SendNotification
    NF->>GH: github_at @提及
    NF->>NF: SMTP 邮件 / Telegram / ...
```

**合并阶段**：

```mermaid
sequenceDiagram
    participant QC as Queue Manager
    participant SV as Serial Validator
    participant WP as Worker Pool
    participant WA as Writer Actor
    participant DB as bbolt 存储
    participant GH as GitHub
    participant NF as Notifier

    QC->>QC: CheckQueue: 检查所有 waiting 项
    QC->>QC: 条件全部满足?<br/>(approvals >= N, CI = success, 无冲突)
    QC->>SV: 串行合并验证
    SV->>SV: 变基到最新 main
    SV->>GH: GetCIStatus(变基后 SHA)
    GH-->>SV: CI 通过
    SV->>SV: 验证通过
    SV->>QC: 验证结果
    QC->>GH: MergePR(ctx, method)
    GH-->>QC: 合并成功
    QC->>WA: write(merged PR)
    WA->>DB: 更新 PR 状态
    QC->>EB: PublishPR(pr_merged, ...)
    EB->>NF: SendNotification(PR 已合并)
    QC->>QC: 从队列中移除
```

### PR 状态转换图

PR 在 Asika 系统中的完整生命周期状态转换：

```mermaid
stateDiagram-v2
    [*] --> Opened: Webhook pr_opened / Poller
    Opened --> Approved: API approve / Bot approve
    Approved --> Queued: 自动入队 / 手动入队
    Queued --> Checking: 队列检查器
    Checking --> MergeReady: 条件满足<br/>(approvals >= N, CI=success, 无冲突)
    MergeReady --> Merging: 调度合并
    Merging --> Merged: MergePR() 成功
    Merging --> MergeFailed: 合并冲突 / API 错误
    MergeFailed --> Queued: 重试入队
    Opened --> Closed: close / spam
    Approved --> Closed: close
    Queued --> Closed: close
    Merged --> Reopened: reopen
    Closed --> Reopened: reopen API
    Reopened --> Approved: approve
    Reopened --> Closed: close
    Merged --> [*]
    Closed --> [*]

    note right of Opened: Spam Detector 触发时<br/>Opened → 带 spam 标记的 Closed
    note right of Queued: Scheduled Merge 支持<br/>未来时间自动入队
    note right of MergeReady: Serial Validator 执行<br/>变基 + 重新验证 CI
```

这个状态图展示了 PR 在系统中的完整生命周期。值得注意的是 `MergeFailed` 状态——如果合并失败（如目标分支有新的冲突提交），系统不会直接丢弃 PR，而是将其重新放入队列等待下次检查，这种设计提高了系统的容错性。

## 5. 实际项目目录树

```
asika/
├── cmd/
│   ├── asika/
│   │   └── main.go              # CLI 入口: RootCmd.Execute()
│   └── asikad/
│       └── main.go              # 守护进程入口: 启动/Bootstrap
├── common/
│   ├── auth/
│   │   ├── auth.go              # JWT 签发/验证
│   │   ├── middleware.go        # Gin 认证中间件
│   │   └── fingerprint.go       # HMAC 设备指纹
│   ├── ci/
│   │   └── detector.go          # CI 状态检测
│   ├── config/
│   │   ├── config.go            # TOML 加载/验证/热重载
│   │   ├── watcher.go           # fsnotify 文件监听
│   │   ├── wizard.go            # 交互式设置向导
│   │   └── config_test.go
│   ├── crypto/
│   │   └── crypto.go            # AES-256-GCM 令牌加密
│   ├── db/
│   │   ├── db.go                # Storage 接口 (15 方法)
│   │   ├── buckets.go           # 33 个桶名常量
│   │   ├── bbolt_core.go        # bbolt 核心 CRUD
│   │   ├── bbolt_users.go       # 用户 CRUD
│   │   ├── bbolt_config.go      # 配置快照/版本管理
│   │   ├── bbolt_migrate.go     # 版本迁移 / 跨引擎迁移
│   │   ├── bbolt_notifications.go
│   │   ├── bbolt_spaces.go      # 团队空间
│   │   ├── bbolt_webhook.go     # Webhook 重试/去重
│   │   ├── mongo_core.go        # MongoDB 核心操作
│   │   ├── mongo_users.go
│   │   ├── mongo_config.go
│   │   ├── mongo_migrate.go
│   │   ├── mongo_notifications.go
│   │   ├── mongo_spaces.go
│   │   ├── mongo_webhook.go
│   │   ├── db_test.go
│   │   ├── serialization_test.go
│   │   ├── report_history_test.go
│   │   └── migrations_test.go
│   ├── events/
│   │   ├── bus.go               # 事件总线: Publish/Subscribe
│   │   └── bus_test.go
│   ├── gitutil/
│   │   ├── git.go               # 底层 git 命令封装
│   │   ├── git_ops.go           # 高级 Git 操作
│   │   ├── git_util.go          # 辅助函数
│   │   └── git_test.go
│   ├── i18n/
│   │   ├── locales/
│   │   │   ├── en.json           # 英文本地化
│   │   │   └── zh.json           # 中文本地化
│   │   ├── i18n.go              # T() 翻译函数
│   │   └── i18n_test.go
│   ├── models/
│   │   ├── models.go            # PRRecord/User/APIKey/QueueItem
│   │   ├── config.go            # Config 全量配置结构体
│   │   ├── rules.go             # LabelRule/ReviewRule
│   │   ├── notification.go      # NotificationPreferences
│   │   ├── stats.go             # DORA 指标/Stats
│   │   └── space.go             # TeamSpace/SpaceMember
│   ├── notifier/
│   │   ├── interface.go         # Notifier 接口
│   │   ├── smtp.go              # SMTP 邮件
│   │   ├── telegram.go          # Telegram
│   │   ├── feishu.go            # 飞书
│   │   ├── discord.go           # Discord
│   │   ├── slack.go             # Slack Webhook
│   │   ├── slack_bot.go         # Slack Bot API
│   │   ├── wecom.go             # 企业微信
│   │   ├── dingtalk.go          # 钉钉
│   │   ├── msteams.go           # Microsoft Teams
│   │   ├── webhook.go           # HTTP Webhook 通知
│   │   ├── platform.go          # 平台 @提及
│   │   ├── quiet_hours.go       # 静默时段
│   │   └── failure_tracker.go   # 故障告警
│   ├── platforms/
│   │   ├── interface.go         # PlatformClient 接口 (20+ 方法)
│   │   ├── github.go            # google/go-github v69
│   │   ├── gitlab.go            # GitLab REST API
│   │   ├── gitea.go             # Gitea/Forgejo/Codeberg SDK
│   │   ├── bitbucket.go         # ktrysmt/go-bitbucket
│   │   ├── gerrit.go            # andygrunwald/go-gerrit
│   │   ├── helpers.go           # 共享辅助
│   │   └── merge_checker.go     # 合并方式检测
│   ├── platformutil/
│   │   ├── shared.go            # 机器人共享工具
│   │   └── shared_test.go
│   ├── utils/
│   │   ├── utils.go             # 通用工具
│   │   ├── retry.go             # 指数退避重试
│   │   ├── format.go            # 时间格式化
│   │   └── browser.go           # 浏览器打开
│   └── version/
│       ├── version.go           # ldflags 注入版本号
│       └── version_test.go
├── daemon/
│   ├── consumer/
│   │   ├── consumer.go          # Event Consumer: 订阅/分发
│   │   ├── pool.go              # 动态 Worker Pool
│   │   ├── writer.go            # 串行 bbolt Writer Actor
│   │   ├── handlers.go          # 事件处理函数 (open/close/merge...)
│   │   ├── comment.go           # PR 评论处理
│   │   ├── pr_links.go          # Issue-PR 链接解析
│   │   ├── consumer_test.go
│   │   ├── pool_test.go
│   │   └── writer_test.go
│   ├── feed/
│   │   └── feed.go              # RSS Feed (环形缓冲区 + 生成器)
│   ├── handlers/
│   │   ├── prs.go               # PR CRUD 操作
│   │   ├── queue.go             # 合并队列管理
│   │   ├── auth.go              # 登录/登出
│   │   ├── apikeys.go           # API 密钥 CRUD
│   │   ├── config.go            # 配置管理 (GET/PUT/rollback)
│   │   ├── rules.go             # 标签规则
│   │   ├── assign.go            # 审查者手动分配
│   │   ├── sync.go              # 同步历史
│   │   ├── stats.go             # DORA 指标
│   │   ├── events.go            # SSE 实时流
│   │   ├── wizard.go            # Web 配置向导
│   │   ├── spaces.go            # 团队空间管理
│   │   ├── backup.go            # 数据库备份恢复
│   │   ├── selfupdate.go        # 服务端自更新
│   │   ├── rebase.go            # 变基
│   │   ├── revert.go            # 回滚
│   │   ├── stale.go             # 陈旧 PR
│   │   ├── usage.go             # 系统资源使用
│   │   ├── notification_prefs.go # 通知偏好
│   │   ├── cross_space.go       # 跨空间依赖
│   │   ├── fingerprint.go       # 设备指纹管理
│   │   ├── pr_templates.go      # PR 模板
│   │   ├── pr_stacks.go         # PR 栈跟踪
│   │   ├── webhook/
│   │   │   ├── webhook.go       # Webhook 核心处理器
│   │   │   ├── github.go        # GitHub 事件解析
│   │   │   ├── gitlab.go        # GitLab 事件解析
│   │   │   ├── gitea.go         # Gitea 事件解析
│   │   │   ├── bitbucket.go     # Bitbucket 事件解析
│   │   │   ├── gerrit.go        # Gerrit 事件解析
│   │   │   ├── comment.go       # 评论提取
│   │   │   ├── health.go        # Webhook 健康检查
│   │   │   └── retry.go         # 重试机制
│   │   └── pr/                  # PR 子包
│   │       ├── pr.go            # ListPR/GetPR 共享
│   │       ├── approve.go       # ApprovePR
│   │       ├── close.go         # ClosePR/MarkSpam
│   │       ├── reopen.go        # ReopenPR
│   │       ├── comment.go       # CommentPR
│   │       ├── label.go         # BatchLabelPR
│   │       └── logs.go          # GetLogs/ExportLogs
│   ├── hooks/
│   │   ├── runner.go            # Git 钩子执行器
│   │   └── runner_test.go
│   ├── labeler/
│   │   └── labeler.go           # 自动标签引擎 (glob/regex)
│   ├── platform/
│   │   ├── telegram/
│   │   │   ├── bot.go           # Telegram 机器人初始化
│   │   │   ├── commands.go      # 命令路由
│   │   │   ├── commands_pr.go   # PR 操作命令
│   │   │   ├── commands_queue.go
│   │   │   ├── commands_admin.go
│   │   │   ├── callbacks.go     # 内联按钮回调
│   │   │   ├── users.go         # 用户权限
│   │   │   └── helpers.go       # 格式化辅助
│   │   ├── slack/
│   │   │   ├── bot.go           # Slack 机器人
│   │   │   ├── commands.go
│   │   │   ├── commands_pr.go
│   │   │   ├── commands_admin.go
│   │   │   └── users.go
│   │   ├── feishu/              # 飞书机器人 (larksuite SDK)
│   │   └── discord/             # Discord 机器人 (discordgo)
│   ├── polling/
│   │   ├── poller.go            # PR 轮询器
│   │   └── poller_test.go
│   ├── queue/
│   │   ├── manager.go           # 队列管理器
│   │   ├── checker.go           # 条件检查器
│   │   ├── serial_worker.go     # 串行合并验证
│   │   ├── expr.go              # 合并表达式引擎
│   │   ├── queue_test.go
│   │   ├── serial_worker_test.go
│   │   └── expr_test.go
│   ├── reports/
│   │   └── reports.go           # 定时报告 (cron)
│   ├── reviewer/
│   │   ├── reviewer.go          # 审查分配器
│   │   └── codeowners.go        # CODEOWNERS 解析 + TTL 缓存
│   ├── server/
│   │   ├── server.go            # Gin 服务器创建/启动/停止
│   │   ├── routes.go            # /api/v1 路由注册
│   │   ├── middleware.go        # 自定义中间件
│   │   ├── cors.go              # CORS 配置
│   │   ├── ratelimit.go         # Token Bucket 限流
│   │   ├── metrics.go           # Prometheus 指标
│   │   ├── health.go            # 健康检查端点
│   │   ├── router.go            # 路由封装
│   │   ├── core/
│   │   │   ├── bootstrap.go     # Bootstrap(): 启动总调度
│   │   │   ├── workers.go       # 启动所有后台工作者
│   │   │   ├── notifier.go      # 通知系统初始化
│   │   │   ├── migrate.go       # 启动数据迁移
│   │   │   ├── reload.go        # 配置热重载
│   │   │   ├── helpers.go       # 辅助函数
│   │   │   ├── bots.go          # 机器人启动
│   │   │   ├── update.go        # 启动时版本检查
│   │   │   ├── escalation.go    # 升级工作器
│   │   │   └── notifier_fail_test.go
│   │   ├── cors_test.go
│   │   ├── ratelimit_test.go
│   │   ├── metrics_test.go
│   │   ├── middleware_test.go
│   │   └── core/
│   │       ├── reload_test.go
│   │       └── *_test.go
│   ├── stale/
│   │   ├── stale.go             # 陈旧 PR 扫描/标记
│   │   ├── stale_test.go
│   │   └── template.go          # 评论模板
│   ├── syncer/
│   │   ├── syncer.go            # 跨平台同步器
│   │   ├── sync_ops.go          # git cherry-pick + push
│   │   ├── pr_state.go          # PR 状态同步
│   │   ├── record.go            # 同步记录
│   │   ├── retry.go             # 同步重试
│   │   ├── spam.go              # 垃圾检测器
│   │   ├── syncer_test.go
│   │   └── *_test.go
│   └── templates/
│       ├── embed.go             # go:embed 模板文件系统
│       ├── embed_test.go
│       ├── layout.html          # 基础布局模板
│       ├── login.html
│       ├── wizard.html
│       ├── dashboard.html       # DORA 指标面板
│       ├── pr_list.html         # PR 列表页
│       ├── pr_detail.html       # PR 详情页
│       ├── queue.html           # 合并队列页
│       ├── config.html          # 配置页
│       ├── settings.html        # 设置页 (含关键词管理)
│       ├── users.html           # 用户管理页
│       ├── notifications.html   # 通知偏好页
│       ├── reports.html         # 报告页
│       ├── spaces.html          # 团队空间页
│       ├── team.html            # 团队统计页
│       ├── usage.html           # 系统资源使用页
│       └── index.html           # 首页
├── lib/
│   ├── commands/
│   │   ├── root.go              # RootCmd + CLI 配置 + 响应处理
│   │   ├── login.go             # asika login
│   │   ├── init.go              # asika wizard
│   │   ├── pr.go                # asika pr {list,show,approve,...}
│   │   ├── queue.go             # asika queue {list,recheck,...}
│   │   ├── config.go            # asika config {show,set,reload}
│   │   ├── user.go              # asika user {list,add,update,delete}
│   │   ├── apikey.go            # asika apikey {create,list,revoke}
│   │   ├── rules.go             # asika rules {list,add,remove}
│   │   ├── stats.go             # asika stats
│   │   ├── watch.go             # asika watch {prs,stats,team,stream}
│   │   ├── stale.go             # asika stale {check,unmark}
│   │   ├── sync.go              # asika sync {history,retry}
│   │   ├── cherry_pick.go       # asika cherry-pick
│   │   ├── rebase.go            # asika rebase + rebase-queue
│   │   ├── selfupdate.go        # asika self-update (360 行)
│   │   └── version.go           # asika version
│   └── formatter/
│       └── output.go            # Formatter: table/json/yaml
├── doc/                         # 22 篇中文技术文档
│   ├── 01-architecture-overview.md  # ← 本文档
│   ├── 02-quick-start.md
│   ├── 03-cli-commands.md
│   ├── 04-daemon-bootstrap.md
│   ├── 05-server-http.md
│   ├── 06-api-reference.md
│   ├── 07-permission-model.md
│   ├── 08-storage.md
│   ├── 09-models.md
│   ├── 10-platform-clients.md
│   ├── 11-notifications.md
│   ├── 12-webhook-processing.md
│   ├── 13-event-bus-consumer.md
│   ├── 14-merge-queue.md
│   ├── 15-cross-platform-syncer.md
│   ├── 16-labeler-reviewer.md
│   ├── 17-spam-detector.md
│   ├── 18-polling-stale.md
│   ├── 19-rss-feed-reports.md
│   ├── 20-chat-bots.md
│   ├── 21-webui-templates.md
│   ├── 22-testing.md
│   ├── 23-build-deploy.md
│   └── 24-code-conventions.md
├── testutil/                    # 测试辅助 (NewTestDB 等)
├── Documentation/               # GitBook 文档备份
├── asika.toml.example           # 完整配置示例 (含所有平台/通知)
├── build.sh                     # 构建/测试/清理脚本
├── ChangeLog.md                 # 变更日志
├── CONTRIBUTING.md              # 贡献指南
├── go.mod / go.sum              # Go 模块依赖
├── LICENSE.md                   # BSD 3-Clause 许可证
├── PROJECT.md                   # 开发者技术文档 (含 mermaid 架构图)
├── README.md                    # 项目英文说明
├── README_CN.md                 # 项目中文说明
└── SECURITY.md                  # 安全策略
```
