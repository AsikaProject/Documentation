# API 参考文档

> 本文档基于 `daemon/server/routes.go`（438 行）实际路由定义自动提取，覆盖所有 ~130 个端点。

## 路由分组结构

```mermaid
graph TD
    Root["/ (根路由)"] --> Public["公开端点<br/>无认证"]
    Root --> WebhookEP["POST /webhook/:repo_group/:platform<br/>无认证"]
    Root --> Feishu["POST /api/v1/feishu/event<br/>无认证"]
    Root --> PProf["/debug/pprof/*<br/>条件启用"]
    Root --> API["/api/v1 API 根"]
    
    Public --> H1["GET /health"]
    Public --> H2["GET /metrics"]
    Public --> H3["GET /manifest.json"]
    Public --> H4["GET /sw.js"]
    Public --> H5["GET /wizard (HTML 页面)"]
    Public --> H6["GET /login (HTML 页面)"]
    Public --> H7["GET /（根路径重定向）"]
    Public --> AuthG["/auth<br/>登录/登出"]
    
    AuthG --> A1["POST /api/v1/auth/login"]
    AuthG --> A2["POST /api/v1/auth/logout"]
    
    API --> Locale["POST /api/v1/locale<br/>公开"]
    API --> WizardAPI["/api/v1/wizard<br/>公开<br/>初始设置向导"]
    API --> Protected["受保护（RequireAuth）"]
    
    WizardAPI --> W1["GET （步骤列表）"]
    WizardAPI --> W2["POST /step/complete"]
    WizardAPI --> W3["POST /step/:step"]
    
    Protected --> APIKeys["/apikeys<br/>admin"]
    Protected --> Users["/users<br/>admin"]
    Protected --> ConfigGroup["/config<br/>admin"]
    Protected --> AdminGroup["/admin<br/>admin"]
    Protected --> Test["/test<br/>admin"]
    Protected --> SelfUpdate["/self-update<br/>admin"]
    Protected --> Stale["/stale<br/>admin"]
    Protected --> FeedAdmin["/feed<br/>admin"]
    Protected --> PRs["/repos/:repo_group/prs<br/>viewer/operator/admin"]
    Protected --> Queue["/queue/:repo_group<br/>viewer/operator/admin"]
    Protected --> Logs["/logs<br/>viewer/operator/admin"]
    Protected --> Sync["/sync<br/>viewer/operator/admin"]
    Protected --> Spaces["/spaces<br/>viewer/operator/admin"]
    Protected --> Stacks["/stacks<br/>viewer/operator/admin"]
    Protected --> Events["GET /events<br/>SSE 流"]
    Protected --> Stats["GET /stats<br/>及子路径"]
    Protected --> Reports["GET /reports"]
    Protected --> Usage["GET /usage"]
    Protected --> Notifs["/users/:username/notifications"]
    Protected --> FP["/auth/fingerprints"]
    Protected --> TempToken["POST /auth/temp-token"]
    Protected --> WebhookHealth["GET /webhooks/health"]
    Protected --> IssueLinks["Issue-PR 关联"]
    Protected --> PRTemplates["PR 模板"]
    Protected --> PRDeps["PR 依赖"]
    Protected --> CrossSpace["跨空间依赖"]
    Protected --> FeedXML["GET /feed.xml"]
    
    APIKeys --> AK1["POST （创建）"]
    APIKeys --> AK2["GET （列表）"]
    APIKeys --> AK3["DELETE /:id"]
    
    Users --> U1["GET （列表）"]
    Users --> U2["POST （创建）"]
    Users --> U3["PUT /:username"]
    Users --> U4["DELETE /:username"]
    
    ConfigGroup --> CG1["GET （读取）"]
    ConfigGroup --> CG2["PUT （更新）"]
    ConfigGroup --> CG3["GET /history"]
    ConfigGroup --> CG4["POST /rollback"]
    ConfigGroup --> CG5["POST /dry-run"]
    
    AdminGroup --> AD1["POST /backup"]
    AdminGroup --> AD2["GET /backups"]
    AdminGroup --> AD3["POST /restore"]
    
    selfUpdate --> SU1["GET /check"]
    selfUpdate --> SU2["GET /run"]
    
    Stale --> ST1["POST /check"]
    Stale --> ST2["POST /check/:repo_group"]
    Stale --> ST3["POST /unmark/:repo_group/:pr_number"]
    
    FeedAdmin --> FA1["GET /config"]
    FeedAdmin --> FA2["PUT /config"]
    
    subgraph "PR 操作（多层权限）"
        PRs --> PRBase["基础操作<br/>viewer/operator/admin"]
        PRBase --> PB1["GET （列表）"]
        PRBase --> PB2["POST /sync"]
        PRBase --> PB3["GET /:pr_id"]
        PRBase --> PB4["POST /:pr_id/comment"]
        PRBase --> PB5["POST /batch/label"]
        
        PRs --> PRApprove["批准操作<br/>approve 权限"]
        PRApprove --> PA1["POST /:pr_id/approve"]
        PRApprove --> PA2["POST /batch/approve"]
        PRApprove --> PA3["POST /:pr_id/assign"]
        PRApprove --> PA4["POST /:pr_id/codeowners-assign"]
        
        PRs --> PRClose["关闭操作<br/>close 权限"]
        PRClose --> PC1["POST /:pr_id/close"]
        PRClose --> PC2["POST /batch/close"]
        
        PRs --> PRReopen["重新打开<br/>reopen 权限"]
        PRReopen --> PRR1["POST /:pr_id/reopen"]
        
        PRs --> PRSpam["标记垃圾<br/>spam 权限"]
        PRSpam --> PS1["POST /:pr_id/spam"]
        
        PRs --> PRMerge["合并操作<br/>merge 权限"]
        PRMerge --> PM1["POST /:pr_id/rebase"]
        PRMerge --> PM2["POST /:pr_id/cherry-pick"]
        PRMerge --> PM3["POST /:pr_id/schedule-merge"]
        
        PRs --> PRRevert["回退操作<br/>revert 权限"]
        PRRevert --> PRV1["POST /:pr_id/revert"]
    end
    
    Queue --> Q1["GET （查看队列）"]
    Queue --> Q2["POST /recheck<br/>manage_queue"]
    Queue --> Q3["POST /rebase<br/>manage_queue"]
    Queue --> Q4["DELETE （清空）<br/>manage_queue"]
    Queue --> Q5["DELETE /:pr_id<br/>manage_queue"]
    
    Logs --> L1["GET （日志列表）"]
    Logs --> L2["GET /export"]
    
    Sync --> S1["GET /history"]
    Sync --> S2["POST /retry/:sync_id"]
    
    Spaces --> SP1["GET （列表）"]
    Spaces --> SP2["GET /:name"]
    Spaces --> SP3["GET /:name/members"]
    Spaces --> SP4["POST （创建）admin"]
    Spaces --> SP5["DELETE /:name admin"]
    Spaces --> SP6["PUT /:name/repo-groups admin"]
    Spaces --> SP7["POST /:name/members admin"]
    Spaces --> SP8["DELETE /:name/members/:username admin"]
    
    Stacks --> SK1["GET （列表）"]
    Stacks --> SK2["GET /:id"]
    Stacks --> SK3["POST （创建）merge"]
    Stacks --> SK4["DELETE /:id merge"]
    Stacks --> SK5["POST /:id/members merge"]
    Stacks --> SK6["DELETE /:id/members/:pr_id merge"]
    Stacks --> SK7["PUT /:id/members/:pr_id/state merge"]
    Stacks --> SK8["POST /repos/:repo_group/prs/:pr_id/sync merge"]
    
    Stats --> STT1["GET /stats"]
    Stats --> STT2["GET /stats/team"]
    Stats --> STT3["GET /stats/bottlenecks"]
    
    FP --> FP1["POST （注册指纹）"]
    FP --> FP2["POST /verify"]
    FP --> FP3["GET （列表）"]
    FP --> FP4["DELETE /:id"]
    FP --> FP5["DELETE （全部吊销）"]
    
    Notifs --> N1["GET （读取偏好）"]
    Notifs --> N2["PUT （更新偏好）"]
    
    subgraph "SSR 页面（SSRAuthRequired）"
        SSR["SSR 路由组"] --> SSR1["GET /dashboard"]
        SSR --> SSR2["GET /prs"]
        SSR --> SSR3["GET /repos/:repo_group/prs/:pr_id"]
        SSR --> SSR4["GET /queue"]
        SSR --> SSR5["GET /users"]
        SSR --> SSR6["GET /config"]
        SSR --> SSR7["GET /apikeys"]
        SSR --> SSR8["GET /settings"]
        SSR --> SSR9["GET /usage"]
        SSR --> SSR10["GET /spaces"]
        SSR --> SSR11["GET /team"]
        SSR --> SSR12["GET /notifications"]
        SSR --> SSR13["GET /reports"]
    end
```

---

## 1. 公开端点（无需认证）

这些端点在 `initCheckMiddleware` 和 `AuthMiddleware` 的跳过路径白名单中，在未初始化和未认证状态下均可访问。

### 1.1 根路径与系统端点

```mermaid
flowchart LR
    A["GET /"] --> B{"config.Current()<br/>== nil?"}
    B -- "是" --> C["302 → /wizard"]
    B -- "否" --> D{"asika_token<br/>cookie 存在?"}
    D -- "是" --> E["302 → /dashboard"]
    D -- "否" --> F["302 → /login"]
```

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/health` | 健康检查。返回数据库连接状态、运行时长（秒）、goroutine 数、内存占用（MB）。数据库离线时返回 503 degraded 状态 |
| GET | `/metrics` | Prometheus 兼容的运行时指标，包含请求数、活跃请求数、goroutine 数、内存使用、GC 次数等。格式：`text/plain; version=0.0.4` |
| GET | `/manifest.json` | PWA 应用清单，包含应用名称 `Asika`、图标（192x192 和 512x512）、主题色 `#0066cc`、起始页 `/dashboard`。`Cache-Control: public, max-age=3600` |
| GET | `/sw.js` | Service Worker 脚本，实现离线缓存策略。缓存 `/`、`/login`、`/dashboard`，激活时清理旧缓存 |
| GET | `/` | 根路径重定向。未初始化→`/wizard`；有 JWT cookie→`/dashboard`；否则→`/login` |
| GET | `/wizard` | 配置向导页面（HTML），渲染 `wizard.html` 模板 |
| GET | `/login` | 登录页面（HTML），渲染 `login.html` 模板 |

### 1.2 认证端点

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/auth/login` | 用户登录。接受 JSON body `{"username": "...", "password": "..."}`。使用 bcrypt 验证密码，成功后生成 JWT token，设置 `asika_token` cookie（HttpOnly），返回 `{"token": "...", "username": "...", "role": "..."}` |
| POST | `/api/v1/auth/logout` | 用户登出。将当前 token 加入黑名单（`auth.BlacklistToken`），清除 `asika_token` cookie（`MaxAge=-1`） |

### 1.3 语言设置

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/locale` | 设置语言偏好。接受 `{"locale": "zh-CN"}`，设置 `asika_lang` cookie（有效期 365 天），同时调用 `i18n.SetLocale()` 立即生效 |

### 1.4 pprof 端点（条件启用）

仅在 `cfg.Server.EnablePprof == true` 时注册：

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/debug/pprof/` | pprof 索引页面 |
| GET | `/debug/pprof/cmdline` | 命令行参数 |
| GET | `/debug/pprof/profile` | CPU 性能分析 |
| POST | `/debug/pprof/symbol` | 符号查询 |
| GET | `/debug/pprof/symbol` | 符号查询 |
| GET | `/debug/pprof/trace` | 执行追踪 |
| GET | `/debug/pprof/allocs` | 内存分配分析 |
| GET | `/debug/pprof/block` | 阻塞分析 |
| GET | `/debug/pprof/goroutine` | goroutine 堆栈 |
| GET | `/debug/pprof/heap` | 堆内存分析 |
| GET | `/debug/pprof/mutex` | 互斥锁分析 |
| GET | `/debug/pprof/threadcreate` | 线程创建分析 |

---

## 2. Webhook 接收端点

这两个端点在全局中间件链中运行（经过 initCheck、Logger、Recovery 等），但在 AuthMiddleware 的跳过列表中，因此无需 JWT/API Key 认证。

### 2.1 平台 Webhook

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/webhook/:repo_group/:platform` | 接收 Git 平台 Webhook 事件 |

支持的 platform 值：`github`、`gitlab`、`gitea`、`forgejo`、`codeberg`、`bitbucket`、`gerrit`

```mermaid
sequenceDiagram
    participant Git as Git 平台
    participant Server as Asika 服务器
    
    Git->>Server: POST /webhook/main/github
    Server->>Server: 验证 platform 是否支持
    Server->>Server: 验证 repo_group 是否存在
    Server->>Server: 限制请求体 1MB (MaxBytesReader)
    Server->>Server: 验证 Webhook 签名（各平台不同）
    Server->>Server: 检查重复 delivery ID（幂等）
    Server->>Server: 存储 WebhookRetry 记录
    Server->>Server: 解析事件（分平台）
    Server->>Server: 发布到 events 系统
    Server->>Git: 200 OK
    Note over Git,Server: 处理失败时自动重试（指数退避）
```

签名验证方式：

| 平台 | 请求头 | 验证方式 |
|------|--------|----------|
| GitHub | `X-Hub-Signature-256` 或 `X-Hub-Signature` | HMAC-SHA256 |
| GitLab | `X-Gitlab-Token` | 令牌对比 |
| Gitea/Forgejo/Codeberg | `X-Gitea-Signature` 或 `X-Forgejo-Signature` | HMAC |
| Bitbucket | `X-Hub-Signature` | HMAC |
| Gerrit | `X-Gerrit-Signature` | HMAC |

幂等处理：
- 提取 delivery ID（各平台不同的请求头，如 GitHub 的 `X-GitHub-Delivery`）
- 存储到 bbolt 的 webhook 去重 bucket
- 重复 delivery ID 返回 `{"duplicate": true}` 并跳过处理

### 2.2 飞书事件回调

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/feishu/event` | 接收飞书平台的事件回调 |

---

## 3. 配置向导端点（公开）

在 AuthMiddleware 的跳过路径中，无需认证。仅在 `config.Current() == nil`（服务器未初始化）时有意义。

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/wizard` | 获取向导步骤列表。返回 7 个步骤：`mode_selection`、`database_config`、`platform_tokens`、`repository_group`、`notification_channels`、`admin_account`、`self_update`。已初始化时返回 400 |
| POST | `/api/v1/wizard/step/complete` | 完成向导。接收完整配置 payload（包含 RepoGroups、Users 等）。写入配置文件、初始化数据库、创建 admin 用户 |
| POST | `/api/v1/wizard/step/:step` | 提交单个向导步骤数据。用于逐步保存中间配置 |

`CompleteWizard` 的处理流程：

```mermaid
flowchart TD
    A["POST /step/complete"] --> B{"已初始化?"}
    B -- "是" --> C["400: already initialized"]
    B -- "否" --> D["解析并验证配置"]
    D --> E["设置默认值<br/>（端口、模式、JWT 密钥等）"]
    E --> F["写入配置文件"]
    F --> G["config.Store(&cfg)"]
    G --> H["创建数据库目录"]
    H --> I["db.Init(cfg.Database)"]
    I --> J["auth.Init(JWTSecret)"]
    J --> K["循环创建 Admin 用户"]
    K --> L["200: setup complete"]
```

---

## 4. 受保护 API 端点

所有以下端点都在 `protected := api.Group("")` + `protected.Use(RequireAuth())` 之下。经过 AuthMiddleware 的 JWT 或 API Key 认证后才能访问。

### 4.1 API 密钥管理

**路由组**: `/api/v1/apikeys`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/apikeys` | 创建 API 密钥。接受 `name`、`role`、`allowed_repo_groups`、`allowed_repos`、`permissions`。生成 `ak_` 前缀的 32 字节随机密钥。密钥明文仅在创建时返回 `key` 字段中 |
| GET | `/api/v1/apikeys` | 列出所有 API 密钥（不包含原始密钥） |
| DELETE | `/api/v1/apikeys/:id` | 吊销指定 ID 的 API 密钥 |

API Key 验证流程（`ValidateAPIKey`）：
1. 计算输入密钥的 HMAC（使用 `asika-apikey-hmac-v1` 秘密）
2. 遍历所有存储的 API Key，匹配 HMAC（O(1) 预检查）
3. HMAC 匹配后再进行 bcrypt 完整验证（O(n) 防碰撞）
4. 双重验证防止时序攻击

### 4.2 用户管理

**路由组**: `/api/v1/users`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/users` | 列出所有用户，密码哈希被替换为 `***` |
| POST | `/api/v1/users` | 创建用户。接受 `username`、`password`、`role`、`allowed_repo_groups`、`allowed_repos`。角色必须是 `viewer`、`operator` 或 `admin` |
| PUT | `/api/v1/users/:username` | 更新用户。支持部分更新：`password`、`role`、`allowed_repo_groups`、`allowed_repos`、`permissions` |
| DELETE | `/api/v1/users/:username` | 删除用户 |

用户角色层级：`admin > operator > viewer`

用户权限模型（`UserPermissions`）：

| 权限字段 | 说明 | 默认 |
|----------|------|------|
| `CanApprove` | 批准 PR | admin 总是有，operator 可配置 |
| `CanMerge` | 合并 PR | 同上 |
| `CanClose` | 关闭 PR | 同上 |
| `CanReopen` | 重新打开 PR | 同上 |
| `CanSpam` | 标记垃圾 PR | 同上 |
| `CanManageQueue` | 管理合并队列 | 同上 |
| `CanRevert` | 回退 PR | 同上 |

### 4.3 PR 操作

**路由组**: `/api/v1/repos/:repo_group/prs`

**基础中间件**: `RequireAnyRole("viewer", "operator", "admin")` + `RequireRepoGroupAccess()` + `RequireSpaceAccess()`

#### 4.3.1 基础操作（基础权限即可）

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/repos/:repo_group/prs` | 获取 PR 列表。支持查询参数过滤 |
| POST | `/api/v1/repos/:repo_group/prs/sync` | 触发 PR 列表同步（复用 ListPRs handler） |
| GET | `/api/v1/repos/:repo_group/prs/:pr_id` | 获取单个 PR 详情 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/comment` | 对 PR 添加评论 |
| POST | `/api/v1/repos/:repo_group/prs/batch/label` | 批量设置 PR 标签 |

#### 4.3.2 批准操作（approve 权限）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/approve` | 批准指定 PR |
| POST | `/api/v1/repos/:repo_group/prs/batch/approve` | 批量批准 PR |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/assign` | 手动分配审查者。接受 `{"reviewers": ["user1", "user2"]}` |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/codeowners-assign` | 基于 CODEOWNERS 文件自动分配审查者。从平台获取 CODEOWNERS 内容，匹配 diff 文件 |

#### 4.3.3 关闭操作（close 权限）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/close` | 关闭指定 PR |
| POST | `/api/v1/repos/:repo_group/prs/batch/close` | 批量关闭 PR |

#### 4.3.4 重新打开（reopen 权限）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/reopen` | 重新打开已关闭的 PR |

#### 4.3.5 垃圾标记（spam 权限）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/spam` | 标记 PR 为垃圾（spam） |

#### 4.3.6 合并操作（merge 权限）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/rebase` | 对 PR 执行 rebase 操作 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/cherry-pick` | 对 PR 执行 cherry-pick 操作 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/schedule-merge` | 安排 PR 定时合并。接受 `{"schedule_at": "2026-05-16T14:00:00+08:00"}`（RFC3339 格式） |

#### 4.3.7 回退操作（revert 权限）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/revert` | 回退 PR（创建回退 PR） |

### 4.4 合并队列

**路由组**: `/api/v1/queue/:repo_group`

**基础中间件**: `RequireAnyRole("viewer", "operator", "admin")` + `RequireRepoGroupAccess()`

| 方法 | 路径 | 额外权限 | 用途 |
|------|------|----------|------|
| GET | `/api/v1/queue/:repo_group` | 无 | 获取合并队列状态（队列 PR 列表） |
| POST | `/api/v1/queue/:repo_group/recheck` | `can_manage_queue` | 重新检查队列（触发队列管理器重新评估） |
| POST | `/api/v1/queue/:repo_group/rebase` | `can_manage_queue` | 对队列中的所有 PR 执行 rebase |
| DELETE | `/api/v1/queue/:repo_group` | `can_manage_queue` | 清空指定仓库组的合并队列 |
| DELETE | `/api/v1/queue/:repo_group/:pr_id` | `can_manage_queue` | 从队列中移除指定 PR |

### 4.5 配置管理

**路由组**: `/api/v1/config`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/config` | 获取当前配置。敏感字段（tokens、JWT secret）被掩码处理（显示前 4 + **** + 后 4 字符） |
| PUT | `/api/v1/config` | 热更新配置。接受 `{"toml": "..."}` 格式。仅支持热重载字段的更新：server.min_procs/max_procs、label_rules、notify、spam、merge_queue.core_contributors、review_rules、close_reasons、worker_pool、quiet_hours、hookpath。修改后保存快照并启动自动回滚监视（60 秒健康检查） |
| GET | `/api/v1/config/history` | 获取配置变更历史（前 20 个版本） |
| POST | `/api/v1/config/rollback` | 回滚到指定版本。接受 `{"version": N}` |
| POST | `/api/v1/config/dry-run` | 配置试运行。验证 TOML 格式和合并结果，但不保存。返回掩码后的预览 |

配置更新流程：

```mermaid
sequenceDiagram
    participant Client as 管理员
    participant API as API 处理器
    participant Config as 配置系统
    
    Client->>API: PUT /api/v1/config {toml: "..."}
    API->>API: 解析 TOML 验证格式
    API->>API: 读取当前配置文件
    API->>Config: 保存当前版本快照（自动回滚用）
    API->>API: 仅合并热重载字段
    API->>API: 写回配置文件
    API->>Config: config.Load() 重新加载
    API->>API: 通知 worker_pool 回调
    API->>API: 通知 procs 回调
    API-->>API: 启动 60 秒异步健康检查
    API->>Client: 200 {"message": "config updated"}
    Note over API: 60 秒后健康检查失败则自动回滚
```

### 4.6 审计日志

**路由组**: `/api/v1/logs`，**基础中间件**: `RequireAnyRole("viewer", "operator", "admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/logs` | 获取审计日志列表 |
| GET | `/api/v1/logs/export` | 导出审计日志 |

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/audit` | 登录用户 | 审计日志页面 (HTML)，渲染 `audit.html` 模板 |

### 4.7 统计与报告

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/stats` | 登录用户 | 全局统计。支持 `?period=30` 参数（默认为 30 天）。返回 DORA 指标：部署频率、前置时间（小时）、变更失败率、MTTR（小时）。以及 PR 分类统计（总/合并/打开/关闭/spam）、队列统计、同步失败数、按仓库组/平台/日期聚合 |
| GET | `/api/v1/stats/team` | 登录用户 | 团队统计。按作者聚合：打开 PR 数、合并 PR 数、审查事件数、平均前置时间。返回 Top 5 贡献者 |
| GET | `/api/v1/stats/bottlenecks` | 登录用户 | 瓶颈分析。返回四类瓶颈 PR：重新打开 PR、长审查 PR（打开 > 48 小时）、陈旧 PR（年龄 > 周期一半）、频繁拒绝 PR（拒绝 >= 2 次）。附带 P90/P95 前置时间 |
| GET | `/api/v1/reports` | 登录用户 | 报告历史记录。支持 `?limit=20` 参数 |

### 4.8 通知偏好

**路由组**: `/api/v1/users/:username/notifications`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/users/:username/notifications` | 获取用户通知偏好设置 |
| PUT | `/api/v1/users/:username/notifications` | 更新用户通知偏好设置 |

### 4.9 同步历史

**路由组**: `/api/v1/sync`，**基础中间件**: `RequireAnyRole("viewer", "operator", "admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/sync/history` | 获取同步历史记录列表 |
| POST | `/api/v1/sync/retry/:sync_id` | 重试失败的同步任务。仅对 `status == "failed"` 的记录可重试。异步触发同步操作 |

### 4.10 Feed / RSS

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/feed.xml` | 获取 RSS Feed。支持 `?repo_group=<name>` 过滤指定仓库组的条目。Feed 未启用时返回 404 |
| GET | `/api/v1/feed/config` | **admin**。获取 Feed 配置 |
| PUT | `/api/v1/feed/config` | **admin**。更新 Feed 配置（enabled、title、maxItems、publicFeed）。同步更新全局配置 |

### 4.11 空间管理

**路由组**: `/api/v1/spaces`，**基础中间件**: `RequireAnyRole("viewer", "operator", "admin")`

查看操作（基础权限即可）：

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/spaces` | 列出所有团队空间 |
| GET | `/api/v1/spaces/:name` | 获取空间详情（包含成员列表） |
| GET | `/api/v1/spaces/:name/members` | 获取空间成员列表 |

管理操作（额外 `RequireRole("admin")`）：

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/spaces` | 创建新空间。创建者自动成为 `space_admin` |
| DELETE | `/api/v1/spaces/:name` | 删除指定空间 |
| PUT | `/api/v1/spaces/:name/repo-groups` | 更新空间关联的仓库组列表 |
| POST | `/api/v1/spaces/:name/members` | 添加空间成员。默认角色 `space_viewer` |
| DELETE | `/api/v1/spaces/:name/members/:username` | 移除空间成员 |

### 4.12 PR 堆栈

**路由组**: `/api/v1/stacks`，**基础中间件**: `RequireAnyRole("viewer", "operator", "admin")`

查看操作：

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/stacks` | 列出所有 PR 堆栈 |
| GET | `/api/v1/stacks/:id` | 获取堆栈详情（含成员 PR 列表） |

写操作（额外 `RequirePermission("merge")`）：

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/stacks` | 创建新堆栈 |
| DELETE | `/api/v1/stacks/:id` | 删除堆栈 |
| POST | `/api/v1/stacks/:id/members` | 向堆栈添加成员 PR |
| DELETE | `/api/v1/stacks/:id/members/:pr_id` | 从堆栈移除成员 PR |
| PUT | `/api/v1/stacks/:id/members/:pr_id/state` | 更新堆栈成员状态 |
| POST | `/api/v1/stacks/repos/:repo_group/prs/:pr_id/sync` | 从 PR 正文中自动检测堆栈链接并创建/更新堆栈。使用正则匹配 URL 中的 PR 编号 |

### 4.13 陈旧 PR 管理

**路由组**: `/api/v1/stale`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/stale/check` | 检查所有仓库组的陈旧 PR。异步执行 |
| POST | `/api/v1/stale/check/:repo_group` | 检查指定仓库组的陈旧 PR。支持 `?dry_run=true` 预览操作 |
| POST | `/api/v1/stale/unmark/:repo_group/:pr_number` | 移除 PR 上的陈旧标记（stale label） |

### 4.14 自更新

**路由组**: `/api/v1/self-update`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/self-update/check` | 检查 GitHub Releases 是否有新版本。Dev 版本（版本号含 `-` 后缀）跳过检查 |
| GET | `/api/v1/self-update/run` | 执行 Web UI 更新。通过 SSE 返回进度事件。流程：获取 release → 匹配平台二进制 → 下载（进度） → 校验 SHA256 → 备份当前二进制 → 替换 → 退出进程重启 |

自更新 SSE 事件流：

```mermaid
sequenceDiagram
    participant Client as 浏览器
    participant Server as Asika 服务器
    participant GitHub as GitHub API
    
    Client->>Server: GET /api/v1/self-update/run
    Server-->>Client: event: progress, data: {"status":"downloading","progress":0}
    Server->>GitHub: 获取最新 Release
    GitHub-->>Server: Release 信息
    Server->>GitHub: 下载二进制（32KB 分块）
    GitHub-->>Server: 二进制数据
    Server-->>Client: event: progress, data: {"status":"downloading","progress":50}
    Server-->>Client: event: progress, data: {"status":"verifying","progress":100}
    Server->>Server: SHA256 校验和验证
    Server-->>Client: event: progress, data: {"status":"installing"}
    Server->>Server: 备份当前 + 替换二进制
    Server-->>Client: event: done, data: {"status":"done"}
    Server->>Server: os.Exit(0)
```

### 4.15 管理功能

**路由组**: `/api/v1/admin`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/admin/backup` | 创建数据库热备份。备份文件存储在与数据库同级的 `backups/` 目录下，命名格式 `asika_YYYYMMDD_HHMMSS.db` |
| GET | `/api/v1/admin/backups` | 列出所有备份文件（含文件名、大小、修改时间） |
| POST | `/api/v1/admin/restore` | 从备份恢复。接受 `{"filename": "..."}`，支持路径遍历保护（验证目标路径在备份目录内）。关闭当前数据库，复制备份覆盖当前 db 文件，要求服务器重启 |

### 4.16 测试端点

**路由组**: `/api/v1/test`，**额外中间件**: `RequireRole("admin")`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/test/notify` | 测试通知发送。触发 notifier 发送测试消息 |

### 4.17 使用统计

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/usage` | 登录用户 | 获取实时资源使用情况。返回 CPU 百分比（从 `/proc/self/stat` 和 `/proc/stat` 计算）、内存分配（Alloc/Total/Sys）、GOMEMLIMIT 百分比、goroutine 数、CPU 核心数、PID |

### 4.18 实时事件流（SSE）

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/events` | 登录用户 | SSE 实时事件流。订阅 PR 相关事件（批准、合并、关闭等），每 30 秒发送 ping 保活。客户端断开自动清理订阅 |

### 4.19 Webhook 健康

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/webhooks/health` | 登录用户 | 获取各平台 Webhook 健康状态（最后一次成功接收事件的时间） |

### 4.20 临时令牌

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| POST | `/api/v1/auth/temp-token` | 登录用户 | 生成短期 JWT 临时令牌。接受 `{"duration": "30m", "permissions": {"can_approve": true}}`。有效期限制在 1 分钟到 24 小时之间。权限映射支持 7 种细粒度权限 |

### 4.21 指纹认证

**路由组**: `/api/v1/auth/fingerprints`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/auth/fingerprints` | 注册新的指纹令牌。生成 HMAC 签名的指纹 token，绑定到当前用户 |
| POST | `/api/v1/auth/fingerprints/verify` | 验证指纹令牌。接受 `{"token": "..."}`，返回关联的用户名 |
| GET | `/api/v1/auth/fingerprints` | 列出当前用户的活跃指纹 ID 列表 |
| DELETE | `/api/v1/auth/fingerprints/:id` | 吊销指定指纹令牌 |
| DELETE | `/api/v1/auth/fingerprints` | 吊销当前用户的所有指纹令牌 |

### 4.22 Issue-PR 关联

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/repos/:repo_group/issues/:issue_id/prs` | 获取与指定 Issue 关联的 PR 列表 |
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/issues` | 获取 PR 关联的 Issue 列表 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/sync-links` | 同步 Issue-PR 关联关系 |

### 4.23 PR 模板

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/repos/:repo_group/template` | 获取仓库组的 PR 模板 |
| POST | `/api/v1/repos/:repo_group/template/fetch` | 从远程仓库拉取 PR 模板 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/checklist` | 检查 PR 描述中的 checklist 完成情况 |

### 4.24 PR 依赖

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/dependencies` | 获取 PR 的依赖列表（此 PR 依赖的其他 PR） |
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/dependents` | 获取依赖此 PR 的其他 PR 列表 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/sync-deps` | 同步 PR 依赖关系 |

### 4.25 跨空间依赖

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/cross-space-deps` | 列出 PR 的跨空间依赖 |
| GET | `/api/v1/cross-space-deps/:source_pr_id/:target_pr_id` | 获取指定跨空间依赖的详情 |
| POST | `/api/v1/cross-space-deps/:source_pr_id/:target_pr_id/resolve` | 解决指定的跨空间依赖（标记为已处理） |

---

## 5. SSR 页面路由

**路由组**: 根路径下的二级路由，**中间件**: `SSRAuthRequired`

SSRAuthRequired 的逻辑：检查 `c.Get("username")` 是否存在且非空。未认证时重定向到 `/login`。

| 方法 | 路径 | HTML 模板 | 页面用途 |
|------|------|-----------|----------|
| GET | `/dashboard` | `dashboard.html` | 仪表盘首页，显示概览信息 |
| GET | `/prs` | `pr_list.html` | PR 列表页面 |
| GET | `/repos/:repo_group/prs/:pr_id` | `pr_detail.html` | PR 详情页面（带 repo_group 和 pr_id 参数） |
| GET | `/queue` | `queue.html` | 合并队列管理页面 |
| GET | `/users` | `users.html` | 用户管理页面 |
| GET | `/config` | `config.html` | 配置管理页面 |
| GET | `/apikeys` | `apikeys.html` | API 密钥管理页面 |
| GET | `/settings` | `settings.html` | 个人设置页面 |
| GET | `/usage` | `usage.html` | 资源使用统计页面 |
| GET | `/spaces` | `spaces.html` | 团队空间管理页面 |
| GET | `/team` | `team.html` | 团队统计页面 |
| GET | `/notifications` | `notifications.html` | 通知偏好设置页面 |
| GET | `/reports` | `reports.html` | 报告历史查看页面 |

所有 SSR 页面共享相同的模板上下文结构：
```go
gin.H{
    "title":    "页面标题 - Asika",
    "username": user,
}
```

PR 详情页面额外包含：
```go
gin.H{
    "repo_group": c.Param("repo_group"),
    "pr_id":      c.Param("pr_id"),
}
```

---

## 6. 权限需求速查表

### 按路由组

| 路由组 | 所需角色 | 额外中间件 |
|--------|----------|-----------|
| `/api/v1/auth/*` | 公开 | 无 |
| `/api/v1/wizard/*` | 公开 | 无 |
| `/webhook/*` | 公开 | 无 |
| `/api/v1/apikeys` | admin | `RequireRole("admin")` |
| `/api/v1/users` | admin | `RequireRole("admin")` |
| `/api/v1/repos/:repo_group/prs` | viewer/operator/admin | + RepoGroupAccess + SpaceAccess |
| `/api/v1/queue/:repo_group` | viewer/operator/admin | + RepoGroupAccess |
| `/api/v1/logs` | viewer/operator/admin | 无 |
| `/api/v1/sync` | viewer/operator/admin | 无 |
| `/api/v1/spaces`（读） | viewer/operator/admin | 无 |
| `/api/v1/spaces`（写） | admin | `RequireRole("admin")` |
| `/api/v1/stacks`（读） | viewer/operator/admin | 无 |
| `/api/v1/stacks`（写） | — | `RequirePermission("merge")` |
| `/api/v1/config` | admin | `RequireRole("admin")` |
| `/api/v1/admin` | admin | `RequireRole("admin")` |
| `/api/v1/stale` | admin | `RequireRole("admin")` |
| `/api/v1/self-update` | admin | `RequireRole("admin")` |

### 按细粒度权限

| 权限字段 | viewer | operator | admin |
|----------|--------|----------|-------|
| 查看 PR 列表/详情/评论 | ✅ | ✅ | ✅ |
| 评论 PR | ✅ | ✅ | ✅ |
| `can_approve` — 批准 PR、分配审查者 | ❌ | 可配置 | ✅ |
| `can_merge` — 合并/Rebase/Cherry-pick、堆栈管理 | ❌ | 可配置 | ✅ |
| `can_close` — 关闭 PR | ❌ | 可配置 | ✅ |
| `can_reopen` — 重新打开 PR | ❌ | 可配置 | ✅ |
| `can_spam` — 标记垃圾 | ❌ | 可配置 | ✅ |
| `can_manage_queue` — 队列管理 | ❌ | 可配置 | ✅ |
| `can_revert` — 回退 PR | ❌ | 可配置 | ✅ |
| 用户管理 | ❌ | ❌ | ✅ |
| API 密钥管理 | ❌ | ❌ | ✅ |
| 配置管理（读和写） | ❌ | ❌ | ✅ |
| 陈旧 PR 管理 | ❌ | ❌ | ✅ |
| 自更新 | ❌ | ❌ | ✅ |
| 备份/恢复 | ❌ | ❌ | ✅ |

### 按端点路径（完整列表）

| 路径 | 方法 | 最低角色 | 额外权限 |
|------|------|---------|----------|
| `/health` | GET | 公开 | — |
| `/metrics` | GET | 公开 | — |
| `/manifest.json` | GET | 公开 | — |
| `/sw.js` | GET | 公开 | — |
| `/wizard` | GET | 公开 | — |
| `/login` | GET | 公开 | — |
| `/` | GET | 公开 | — |
| `/api/v1/auth/login` | POST | 公开 | — |
| `/api/v1/auth/logout` | POST | 公开 | — |
| `/api/v1/locale` | POST | 公开 | — |
| `/api/v1/wizard` | GET | 公开 | — |
| `/api/v1/wizard/step/complete` | POST | 公开 | — |
| `/api/v1/wizard/step/:step` | POST | 公开 | — |
| `/webhook/:repo_group/:platform` | POST | 公开 | 签名验证 |
| `/api/v1/feishu/event` | POST | 公开 | — |
| `/api/v1/apikeys` | POST | admin | — |
| `/api/v1/apikeys` | GET | admin | — |
| `/api/v1/apikeys/:id` | DELETE | admin | — |
| `/api/v1/users` | GET/POST | admin | — |
| `/api/v1/users/:username` | PUT/DELETE | admin | — |
| `/api/v1/repos/:repo_group/prs` | GET | viewer | RepoGroupAccess + SpaceAccess |
| `/api/v1/repos/:repo_group/prs/sync` | POST | viewer | RepoGroupAccess + SpaceAccess |
| `/api/v1/repos/:repo_group/prs/:pr_id` | GET | viewer | RepoGroupAccess + SpaceAccess |
| `/api/v1/repos/:repo_group/prs/:pr_id/comment` | POST | viewer | RepoGroupAccess + SpaceAccess |
| `/api/v1/repos/:repo_group/prs/batch/label` | POST | viewer | RepoGroupAccess + SpaceAccess |
| `/api/v1/repos/:repo_group/prs/:pr_id/approve` | POST | viewer | + `approve` |
| `/api/v1/repos/:repo_group/prs/batch/approve` | POST | viewer | + `approve` |
| `/api/v1/repos/:repo_group/prs/:pr_id/assign` | POST | viewer | + `approve` |
| `/api/v1/repos/:repo_group/prs/:pr_id/codeowners-assign` | POST | viewer | + `approve` |
| `/api/v1/repos/:repo_group/prs/:pr_id/close` | POST | viewer | + `close` |
| `/api/v1/repos/:repo_group/prs/batch/close` | POST | viewer | + `close` |
| `/api/v1/repos/:repo_group/prs/:pr_id/reopen` | POST | viewer | + `reopen` |
| `/api/v1/repos/:repo_group/prs/:pr_id/spam` | POST | viewer | + `spam` |
| `/api/v1/repos/:repo_group/prs/:pr_id/rebase` | POST | viewer | + `merge` |
| `/api/v1/repos/:repo_group/prs/:pr_id/cherry-pick` | POST | viewer | + `merge` |
| `/api/v1/repos/:repo_group/prs/:pr_id/schedule-merge` | POST | viewer | + `merge` |
| `/api/v1/repos/:repo_group/prs/:pr_id/revert` | POST | viewer | + `revert` |
| `/api/v1/queue/:repo_group` | GET | viewer | RepoGroupAccess |
| `/api/v1/queue/:repo_group/recheck` | POST | viewer | + `manage_queue` |
| `/api/v1/queue/:repo_group/rebase` | POST | viewer | + `manage_queue` |
| `/api/v1/queue/:repo_group` | DELETE | viewer | + `manage_queue` |
| `/api/v1/queue/:repo_group/:pr_id` | DELETE | viewer | + `manage_queue` |
| `/api/v1/logs` | GET | viewer | — |
| `/api/v1/logs/export` | GET | viewer | — |
| `/api/v1/config` | GET/PUT | admin | — |
| `/api/v1/config/history` | GET | admin | — |
| `/api/v1/config/rollback` | POST | admin | — |
| `/api/v1/config/dry-run` | POST | admin | — |
| `/api/v1/stats` | GET | 登录 | — |
| `/api/v1/stats/team` | GET | 登录 | — |
| `/api/v1/stats/bottlenecks` | GET | 登录 | — |
| `/api/v1/reports` | GET | 登录 | — |
| `/api/v1/users/:username/notifications` | GET/PUT | 登录 | — |
| `/api/v1/sync/history` | GET | viewer | — |
| `/api/v1/sync/retry/:sync_id` | POST | viewer | — |
| `/api/v1/spaces` | GET | viewer | — |
| `/api/v1/spaces/:name` | GET | viewer | — |
| `/api/v1/spaces/:name/members` | GET | viewer | — |
| `/api/v1/spaces` | POST | admin | — |
| `/api/v1/spaces/:name` | DELETE | admin | — |
| `/api/v1/spaces/:name/repo-groups` | PUT | admin | — |
| `/api/v1/spaces/:name/members` | POST | admin | — |
| `/api/v1/spaces/:name/members/:username` | DELETE | admin | — |
| `/api/v1/stacks` | GET | viewer | — |
| `/api/v1/stacks/:id` | GET | viewer | — |
| `/api/v1/stacks` | POST | viewer | + `merge` |
| `/api/v1/stacks/:id` | DELETE | viewer | + `merge` |
| `/api/v1/stacks/:id/members` | POST | viewer | + `merge` |
| `/api/v1/stacks/:id/members/:pr_id` | DELETE | viewer | + `merge` |
| `/api/v1/stacks/:id/members/:pr_id/state` | PUT | viewer | + `merge` |
| `/api/v1/stacks/repos/:repo_group/prs/:pr_id/sync` | POST | viewer | + `merge` |
| `/api/v1/auth/temp-token` | POST | 登录 | — |
| `/api/v1/auth/fingerprints` | POST | 登录 | — |
| `/api/v1/auth/fingerprints/verify` | POST | 登录 | — |
| `/api/v1/auth/fingerprints` | GET | 登录 | — |
| `/api/v1/auth/fingerprints/:id` | DELETE | 登录 | — |
| `/api/v1/auth/fingerprints` | DELETE | 登录 | — |
| `/api/v1/stale/check` | POST | admin | — |
| `/api/v1/stale/check/:repo_group` | POST | admin | — |
| `/api/v1/stale/unmark/:repo_group/:pr_number` | POST | admin | — |
| `/api/v1/feed.xml` | GET | 登录 | — |
| `/api/v1/feed/config` | GET/PUT | admin | — |
| `/api/v1/admin/backup` | POST | admin | — |
| `/api/v1/admin/backups` | GET | admin | — |
| `/api/v1/admin/restore` | POST | admin | — |
| `/api/v1/self-update/check` | GET | admin | — |
| `/api/v1/self-update/run` | GET | admin | — |
| `/api/v1/events` | GET | 登录 | — |
| `/api/v1/webhooks/health` | GET | 登录 | — |
| `/api/v1/test/notify` | POST | admin | — |
| `/api/v1/usage` | GET | 登录 | — |
| Issue-PR 关联（2 个 GET + 1 个 POST） | — | 登录 | — |
| PR 模板（1 个 GET + 2 个 POST） | — | 登录 | — |
| PR 依赖（2 个 GET + 1 个 POST） | — | 登录 | — |
| 跨空间依赖（1 个 GET + 2 个 POST） | — | 登录 | — |
| SSR 页面（13 个 GET） | — | 登录 | SSRAuthRequired |

---

## 7. 请求处理流程总览

```mermaid
graph TD
    subgraph 中间件链["层 1：全局中间件链"]
        Init["initCheckMiddleware"] --> Locale["LocaleMiddleware"]
        Locale --> Log["Logger"]
        Log --> Recov["Recovery"]
        Recov --> Metr["MetricsMiddleware"]
        Metr --> CORS["CORS"]
        CORS --> RL["RateLimit (可选)"]
        RL --> Auth["AuthMiddleware"]
        Auth --> FP["FingerprintMiddleware (可选)"]
    end

    subgraph 路由分发["层 2：路由分发"]
        FP --> Router{"路由匹配"}
        Router -- "公开端点" --> PublicHandler["公开处理器"]
        Router -- "Webhook" --> WebhookHandler["Webhook 处理器\n(签名验证)"]
        Router -- "SSR 页面" --> SSRCheck["SSRAuthRequired"]
        Router -- "API v1" --> APIRoute["/api/v1 路由组"]
    end

    subgraph API保护["层 3：API 保护"]
        APIRoute --> AuthCheck["RequireAuth()"]
        AuthCheck --> GroupRouter["子路由组分发"]
    end

    subgraph 资源权限["层 4：资源隔离 + 操作权限"]
        GroupRouter --> ResourceM["RequireRepoGroupAccess\nRequireSpaceAccess\n等"]
        ResourceM --> PermM["RequireRole / RequireAnyRole"]
        PermM --> OpM["RequirePermission"]
        OpM --> Handler["最终处理器"]
    end
```

---

## 8. 端点索引统计

| 分类 | 端点数量 |
|------|---------|
| 公开端点（健康/指标/页面） | 9 |
| 公开 API（auth/locale/wizard） | 7 |
| Webhook | 2 |
| 认证管理（用户/API Key） | 9 |
| PR 操作 | 22 |
| 队列管理 | 5 |
| 配置管理 | 5 |
| 审计日志 | 3 |
| 统计与报告 | 4 |
| 空间管理 | 8 |
| PR 堆栈 | 8 |
| 陈旧 PR | 3 |
| 自更新 | 2 |
| 管理功能（备份/恢复） | 3 |
| 同步 | 2 |
| Feed | 3 |
| 指纹认证 | 5 |
| 通知偏好 | 2 |
| Issue-PR 关联 | 3 |
| PR 模板 | 3 |
| PR 依赖 | 3 |
| 跨空间依赖 | 3 |
| 临时令牌 | 1 |
| Webhook 健康 | 1 |
| 实时事件 | 1 |
| 测试 | 1 |
| 使用统计 | 1 |
| SSR 页面 | 13 |
| **总计** | **~135** |

---

*本文档基于 `daemon/server/routes.go`（438 行）的实际路由定义。所有端点路径、中间件和权限要求均来自源代码。*

---

## 9. 端点分类过滤层次（三层过滤）

从公开端点到底层操作，所有 API 端点经过三层过滤。以下 mermaid 图展示了完整的分类层次：

```mermaid
flowchart TD
    subgraph L1["第一层：是否公开（无需任何认证）"]
        direction LR
        Pub1["GET /health"]
        Pub2["GET /metrics"]
        Pub3["GET /manifest.json"]
        Pub4["GET /sw.js"]
        Pub5["GET /、/wizard、/login"]
        Pub6["POST /api/v1/auth/login"]
        Pub7["POST /api/v1/auth/logout"]
        Pub8["POST /api/v1/locale"]
        Pub9["GET /api/v1/wizard"]
        Pub10["POST /api/v1/wizard/step/*"]
        Pub11["POST /webhook/:repo_group/:platform"]
        Pub12["POST /api/v1/feishu/event"]
    end

    L1 --> L2["第二层：需认证（AuthMiddleware + RequireAuth）"]

    subgraph L2_CONTENT["第二层：需 JWT 或 API Key 认证"]
        direction LR
        A1["用户管理（admin）"]
        A2["API Key 管理（admin）"]
        A3["配置管理（admin）"]
        A4["PR 操作（viewer+）"]
        A5["队列管理（viewer+）"]
        A6["日志 / 同步（viewer+）"]
        A7["空间管理（viewer+）"]
        A8["堆栈管理（viewer+）"]
        A9["指纹 / 临时令牌"]
        A10["统计数据 / 报告"]
        A11["SSR 页面"]
    end

    L2_CONTENT --> L3["第三层：需管理员（RequireRole('admin')）"]

    subgraph L3_CONTENT["第三层：仅 admin 可访问"]
        direction LR
        Admin1["POST/PUT/DELETE /users/*"]
        Admin2["CRUD /apikeys"]
        Admin3["GET/PUT /config"]
        Admin4["POST /config/rollback"]
        Admin5["POST /admin/backup"]
        Admin6["POST /admin/restore"]
        Admin7["POST /stale/check"]
        Admin8["GET /self-update/*"]
        Admin9["POST /test/notify"]
        Admin10["空间写操作"]
        Admin11["PUT /feed/config"]
    end
```

**三层过滤对应代码中的三个关键检查点：**

| 过滤层 | 对应代码 | 阻断方式 |
|--------|---------|----------|
| 第一层：公开 | `AuthMiddleware` 中的 skipPaths 白名单 | 无条件放行 |
| 第二层：需认证 | `RequireAuth()` + `AuthMiddleware` | 401 JSON 或 302 重定向 |
| 第三层：需管理员 | `RequireRole("admin")` | 403 Forbidden |

---

## 10. 请求与响应示例

以下为关键端点的完整请求/响应 JSON 示例，基于 `daemon/handlers/` 中各处理函数的实际代码逻辑。

### 10.1 用户登录

```json
// POST /api/v1/auth/login
// 请求
{
  "username": "alice",
  "password": "my-secure-password"
}

// 响应 200
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ1c2VybmFtZSI6ImFsaWNlIiwicm9sZSI6Im9wZXJhdG9yIiwiZXhwIjoxNzAwMDAwMDAwLCJpYXQiOjE2OTk5MTM2MDB9.signature",
  "username": "alice",
  "role": "operator"
}

// 错误响应 401
{
  "error": "invalid username or password"
}
```

### 10.2 获取 PR 列表

```json
// GET /api/v1/repos/team-a/prs
// 支持查询参数：?state=open&limit=20&offset=0&sort=updated&order=desc

// 响应 200
{
  "total": 42,
  "prs": [
    {
      "id": "pr_abc123",
      "title": "Fix login button alignment",
      "author": "bob",
      "state": "open",
      "platform": "github",
      "repo_group": "team-a",
      "pr_number": 1234,
      "created_at": "2026-05-15T10:00:00Z",
      "updated_at": "2026-05-16T08:30:00Z",
      "labels": ["bug", "frontend"],
      "mergeable": true,
      "approvals": 1
    }
  ],
  "page": 1,
  "page_size": 20
}
```

### 10.3 批准 PR（含分配审查者）

```json
// POST /api/v1/repos/team-a/prs/pr_abc123/approve
// 请求（无 body）

// 响应 200
{
  "message": "PR approved",
  "pr_id": "pr_abc123",
  "approver": "alice"
}

// POST /api/v1/repos/team-a/prs/pr_abc123/assign
// 请求
{
  "reviewers": ["charlie", "dave"]
}

// 响应 200
{
  "message": "reviewers assigned",
  "pr_id": "pr_abc123",
  "reviewers": ["charlie", "dave"]
}
```

### 10.4 批量操作

```json
// POST /api/v1/repos/team-a/prs/batch/approve
// 请求
{
  "pr_ids": ["pr_abc123", "pr_def456", "pr_ghi789"]
}

// 响应 200
{
  "message": "batch approve completed",
  "results": {
    "pr_abc123": {"status": "approved"},
    "pr_def456": {"status": "approved"},
    "pr_ghi789": {"status": "not_found", "error": "PR not found"}
  },
  "total": 3,
  "succeeded": 2,
  "failed": 1
}

// POST /api/v1/repos/team-a/prs/batch/close
// 请求
{
  "pr_ids": ["pr_abc123", "pr_def456"]
}

// 响应 200
{
  "message": "batch close completed",
  "results": {
    "pr_abc123": {"status": "closed"},
    "pr_def456": {"status": "already_closed"}
  },
  "total": 2,
  "succeeded": 2,
  "failed": 0
}

// POST /api/v1/repos/team-a/prs/batch/label
// 请求
{
  "pr_ids": ["pr_abc123", "pr_def456"],
  "labels": ["needs-review"],
  "action": "add"
}

// 响应 200
{
  "message": "labels applied",
  "total": 2,
  "failed": 0
}
```

### 10.5 定时合并

```json
// POST /api/v1/repos/team-a/prs/pr_abc123/schedule-merge
// 请求
{
  "schedule_at": "2026-05-16T14:00:00+08:00"
}

// 响应 200
{
  "message": "merge scheduled",
  "pr_id": "pr_abc123",
  "scheduled_at": "2026-05-16T14:00:00+08:00"
}
```

### 10.6 临时令牌

```json
// POST /api/v1/auth/temp-token
// 请求
{
  "duration": "30m",
  "permissions": {
    "can_approve": true,
    "can_merge": true
  }
}

// 响应 200
{
  "token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJ1c2VybmFtZSI6ImFsaWNlIiwicm9sZSI6Im9wZXJhdG9yIiwiZXhwIjoxNzAwMDAwMDAwLCJpYXQiOjE2OTk5MTM2MDAsInRlbXAiOnRydWUsInBlcm1pc3Npb25zIjp7ImFwcHJvdmUiOnRydWUsIm1lcmdlIjp0cnVlfX0.signature",
  "expires_in": 1800,
  "permissions": {
    "approve": true,
    "merge": true
  }
}

// 错误响应 400（duration 超过 24 小时）
{
  "error": "duration must be between 1 minute and 24 hours"
}
```

### 10.7 指纹令牌

```json
// POST /api/v1/auth/fingerprints
// 请求（无 body，当前 JWT 用户自动绑定）

// 响应 200
{
  "token": "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6:abc123def456...signature",
  "expires_at": "2026-05-23T10:00:00Z"
}

// POST /api/v1/auth/fingerprints/verify
// 请求
{
  "token": "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6:abc123def456...signature"
}

// 响应 200
{
  "valid": true,
  "username": "alice"
}

// GET /api/v1/auth/fingerprints
// 响应 200
{
  "fingerprints": [
    {"id": "a1b2c3d4...", "created_at": "2026-05-16T10:00:00Z", "expires_at": "2026-05-23T10:00:00Z"}
  ]
}
```

### 10.8 配置试运行

```json
// POST /api/v1/config/dry-run
// 请求
{
  "toml": "[server]\nmax_procs = 8\n\n[label_rules]\nrule1 = \"regex:.*\""
}

// 响应 200
{
  "valid": true,
  "preview": {
    "server": {"max_procs": 8},
    "label_rules": {"rule1": "regex:.*"}
  },
  "hot_reload_fields": ["server.max_procs", "label_rules"]
}

// 响应 400（TOML 格式错误）
{
  "error": "invalid TOML syntax at line 2: unexpected character"
}
```

### 10.9 瓶颈统计

```json
// GET /api/v1/stats/bottlenecks
// 响应 200
{
  "reopened_prs": [
    {"id": "pr_001", "title": "Fix auth bug", "reopen_count": 3}
  ],
  "long_review_prs": [
    {"id": "pr_002", "title": "Refactor database layer", "open_hours": 72}
  ],
  "stale_prs": [
    {"id": "pr_003", "title": "Old feature branch", "age_hours": 360}
  ],
  "frequently_rejected_prs": [
    {"id": "pr_004", "title": "New UI components", "rejection_count": 5}
  ],
  "p90_lead_time_hours": 48.5,
  "p95_lead_time_hours": 96.2,
  "total_prs_analyzed": 150
}
```

### 10.10 RSS Feed

```xml
// GET /api/v1/feed.xml?repo_group=team-a
// 响应 200 Content-Type: application/rss+xml; charset=utf-8

<rss version="2.0">
  <channel>
    <title>Asika PR Feed</title>
    <link>http://asika.local</link>
    <description>Asika Pull Request Updates</description>
    <item>
      <title>[team-a] PR #1234: Fix login button alignment</title>
      <link>http://asika.local/repos/team-a/prs/1234</link>
      <pubDate>Sat, 16 May 2026 08:30:00 GMT</pubDate>
      <guid>asika-pr-team-a-1234</guid>
    </item>
  </channel>
</rss>
```

---

## 11. 复杂端点详细说明

### 11.1 批量操作（Batch Operations）

系统提供三种批量 PR 操作端点，均位于 `/api/v1/repos/:repo_group/prs/batch/` 路径下：

| 端点 | 所需权限 | 请求体 | 返回值 |
|------|---------|--------|--------|
| `POST /batch/approve` | `approve` | `{"pr_ids": [...]}` | 逐 PR 结果映射 |
| `POST /batch/close` | `close` | `{"pr_ids": [...]}` | 逐 PR 结果映射 |
| `POST /batch/label` | viewer（基础） | `{"pr_ids": [...], "labels": [...], "action": "add"|"remove"}` | 总计数 |

**批量操作特点：**
- **非事务性**：每个 PR 独立处理，部分成功不会回滚已成功的操作
- **结果映射**：响应中包含逐 PR 的结果，通过 `results` 字段返回每个 PR 的处理状态（成功/失败原因）
- **错误容忍**：不存在的 PR ID 不会导致整个请求失败，仅在结果中标记 `not_found`
- **权限统一**：批量端点继承路由组的 `RequireRepoGroupAccess()` + `RequireSpaceAccess()` 检查，所有 PR 必须在同一仓库组内
- **审计日志**：每个成功操作独立记录审计日志，包含操作者和 PR 信息

### 11.2 PR 堆栈管理

PR 堆栈（Stack）是一组按依赖关系排序的 PR 集合，适用于大型功能拆分为多个递送 PR 的场景。

**数据结构映射：**

```
Stack
├── ID (string)          — 唯一标识
├── Name (string)        — 堆栈名称
├── Description (string) — 可选描述
├── CreatedAt (time)
├── Members ([]StackMember)
│   ├── PRID (string)    — PR 标识
│   ├── PRNumber (int)   — PR 编号
│   ├── Position (int)   — 堆栈中的位置顺序
│   └── State (string)   — wait / ready / merged / failed
```

**堆栈同步逻辑（`POST /stacks/repos/:repo_group/prs/:pr_id/sync`）：**

1. 从目标 PR 的 body/description 中提取所有 GitHub/GitLab PR URL
2. 使用正则 `(?:https?://[^/]+/|#)(\d+)` 匹配 PR 编号
3. 按编号排序，构建依赖链
4. 如果已有同名堆栈则更新，否则创建新堆栈
5. 自动设置每个成员的 `Position` 和初始 `State`

**状态流转：**

```mermaid
stateDiagram-v2
    [*] --> wait
    wait --> ready
    ready --> merged
    ready --> failed
    merged --> [*]
    failed --> ready
```

- `wait`：等待前置 PR 合并
- `ready`：前置条件满足，可合并
- `merged`：已合并
- `failed`：合并失败

### 11.3 空间管理（Team Spaces）

空间是组织仓库组的高级抽象，实现多团队隔离。

**空间中的成员角色：**

| 空间角色 | 权限 |
|---------|------|
| `space_admin` | 管理空间、管理成员、访问所有关联仓库组 |
| `space_viewer` | 查看空间信息和仓库组 PR |

**跨空间依赖（Cross-Space Dependencies）：**

当两个不同空间的 PR 存在依赖关系时，使用跨空间依赖机制：

```mermaid
sequenceDiagram
    participant Dev as 开发者
    participant API as API
    participant SpaceA as 空间 A（frontend）
    participant SpaceB as 空间 B（backend）

    Dev->>API: POST /cross-space-deps/:source/:target/resolve
    Note over Dev,API: source=frontend-team/pr-123, target=backend-team/pr-456

    API->>SpaceA: 验证 source PR 存在
    API->>SpaceB: 验证 target PR 存在
    API->>API: 创建跨空间依赖记录
    API-->>Dev: 200 {status: "resolved"}

    Note over SpaceB: 后端 PR 合并后
    API->>API: 自动解除前端 PR 的阻塞状态
```

跨空间依赖的三个端点：

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/cross-space-deps` | 列出指定 PR 的所有跨空间依赖 |
| GET | `/api/v1/cross-space-deps/:source_pr_id/:target_pr_id` | 获取两个 PR 之间的跨空间依赖详情 |
| POST | `/api/v1/cross-space-deps/:source_pr_id/:target_pr_id/resolve` | 标记跨空间依赖为已解决 |

### 11.4 PR 依赖管理

PR 依赖机制用于管理同一仓库组内 PR 之间的依赖关系。

**依赖三种操作：**

| 操作 | 端点 | 逻辑 |
|------|------|------|
| 查询依赖 | `GET /prs/:pr_id/dependencies` | 返回当前 PR 依赖的其他 PR 列表（被阻塞） |
| 查询被依赖 | `GET /prs/:pr_id/dependents` | 返回依赖当前 PR 的其他 PR 列表（阻塞了谁） |
| 同步依赖 | `POST /prs/:pr_id/sync-deps` | 重新扫描 PR body 中的 `Depends-On:` 标记并更新依赖关系 |

**依赖解析规则：**
- 依赖关系的来源是 PR body 中的 `Depends-On: #123` 或 `Depends-On: https://github.com/owner/repo/pull/123`
- 同一仓库组内的依赖自动识别
- 跨仓库组依赖则通过跨空间依赖机制处理
- 循环依赖检测：添加依赖时检查是否形成闭环，如果检测到循环则返回 400 错误

### 11.5 Issue-PR 关联

Issue 和 PR 的关联关系通过 PR body 中的 `Closes #123`、`Fixes #123` 或 `Related to #123` 标记自动建立。

| 端点 | 功能 | 实现细节 |
|------|------|---------|
| `GET /issues/:issue_id/prs` | 查询某 Issue 关联的所有 PR | 扫描所有 PR 的 body，匹配 Issue ID |
| `GET /prs/:pr_id/issues` | 查询某 PR 关联的所有 Issue | 从 PR body 中解析 Issue 引用 |
| `POST /prs/:pr_id/sync-links` | 手动触发关联同步 | 重新解析 PR body 并更新关联记录 |

### 11.6 PR 模板管理

PR 模板帮助团队标准化 PR 描述格式：

| 端点 | 功能 |
|------|------|
| `GET /template` | 获取当前仓库组的 PR 模板（Markdown 格式） |
| `POST /template/fetch` | 从远程仓库拉取最新的 PR 模板文件（跟随 `.github/PULL_REQUEST_TEMPLATE.md`） |
| `POST /prs/:pr_id/checklist` | 解析 PR body 中的 checklist 项（`- [ ]` 和 `- [x]`），返回完成比例 |

---

## 12. 路由分组完整层次结构图（基于 gin 路由组视角）

以下 mermaid 图从 `setupRoutes()` 函数的路由组嵌套结构出发，展示所有 API 端点的完整层次：

```mermaid
graph TD
    Engine["gin.Engine"] --> Health["GET /health"]
    Engine --> Metrics["GET /metrics"]
    Engine --> PProf["/debug/pprof/* (条件)"]
    Engine --> API["/api/v1"]
    Engine --> Webhook["POST /webhook/:repo_group/:platform"]
    Engine --> Feishu["POST /api/v1/feishu/event"]
    Engine --> RootPages["GET /, /wizard, /login"]
    Engine --> SSR["SSR 页面组 (SSRAuthRequired)"]

    API --> AuthG["/auth (公开)"]
    AuthG --> Login["POST /login"]
    AuthG --> Logout["POST /logout"]

    API --> Locale["POST /locale (公开)"]

    API --> Wizard["/wizard (公开)"]
    Wizard --> WizGet["GET ''"]
    Wizard --> WizComplete["POST /step/complete"]
    Wizard --> WizStep["POST /step/:step"]

    API --> Protected["受保护组 (RequireAuth)"]

    Protected --> APIKeys["/apikeys (admin)"]
    APIKeys --> AKCreate["POST ''"]
    APIKeys --> AKList["GET ''"]
    APIKeys --> AKDel["DELETE /:id"]

    Protected --> UsersG["/users (admin)"]
    UsersG --> UList["GET ''"]
    UsersG --> UCreate["POST ''"]
    UsersG --> UUpdate["PUT /:username"]
    UsersG --> UDelete["DELETE /:username"]

    Protected --> PRs["/repos/:repo_group/prs (viewer+)"]
    PRs --> PRBaseOPs["基础操作 (viewer 即可)"]
    PRBaseOPs --> ListPRs["GET ''"]
    PRBaseOPs --> SyncPRs["POST /sync"]
    PRBaseOPs --> GetPR["GET /:pr_id"]
    PRBaseOPs --> CommentPR["POST /:pr_id/comment"]
    PRBaseOPs --> BatchLabel["POST /batch/label"]
    PRs --> PRApprove["批准操作 (approve)"]
    PRApprove --> Approve["POST /:pr_id/approve"]
    PRApprove --> BatchApprove["POST /batch/approve"]
    PRApprove --> Assign["POST /:pr_id/assign"]
    PRApprove --> COAssign["POST /:pr_id/codeowners-assign"]
    PRs --> PRClose["关闭操作 (close)"]
    PRClose --> Close["POST /:pr_id/close"]
    PRClose --> BatchClose["POST /batch/close"]
    PRs --> PRReopen["(reopen)"]
    PRReopen --> Reopen["POST /:pr_id/reopen"]
    PRs --> PRSpam["(spam)"]
    PRSpam --> Spam["POST /:pr_id/spam"]
    PRs --> PRMerge["合并操作 (merge)"]
    PRMerge --> Rebase["POST /:pr_id/rebase"]
    PRMerge --> CherryPick["POST /:pr_id/cherry-pick"]
    PRMerge --> ScheduleMerge["POST /:pr_id/schedule-merge"]
    PRs --> PRRevert["(revert)"]
    PRRevert --> Revert["POST /:pr_id/revert"]

    Protected --> Queue["/queue/:repo_group (viewer+)"]
    Queue --> QGet["GET ''"]
    Queue --> QRecheck["POST /recheck (manage_queue)"]
    Queue --> QRebase["POST /rebase (manage_queue)"]
    Queue --> QClear["DELETE '' (manage_queue)"]
    Queue --> QRemove["DELETE /:pr_id (manage_queue)"]

    Protected --> Logs["/logs (viewer+)"]
    Logs --> LGet["GET ''"]
    Logs --> LExport["GET /export"]

    Protected --> Config["/config (admin)"]
    Config --> CGet["GET ''"]
    Config --> CPut["PUT ''"]
    Config --> CHistory["GET /history"]
    Config --> CRollback["POST /rollback"]
    Config --> CDryRun["POST /dry-run"]

    Protected --> Sync["/sync (viewer+)"]
    Sync --> SyncHist["GET /history"]
    Sync --> SyncRetry["POST /retry/:sync_id"]

    Protected --> Test["/test (admin)"]
    Test --> TestNotify["POST /notify"]

    Protected --> Admin["/admin (admin)"]
    Admin --> Backup["POST /backup"]
    Admin --> Backups["GET /backups"]
    Admin --> Restore["POST /restore"]

    Protected --> SelfUpd["/self-update (admin)"]
    SelfUpd --> SUCheck["GET /check"]
    SelfUpd --> SURun["GET /run"]

    Protected --> Stale["/stale (admin)"]
    Stale --> StaleCheck["POST /check"]
    Stale --> StaleCheckRG["POST /check/:repo_group"]
    Stale --> StaleUnmark["POST /unmark/:repo_group/:pr_number"]

    Protected --> Spaces["/spaces (viewer+)"]
    Spaces --> SPList["GET ''"]
    Spaces --> SPGet["GET /:name"]
    Spaces --> SPMembers["GET /:name/members"]
    Spaces --> SPCreate["POST '' (admin)"]
    Spaces --> SPDelete["DELETE /:name (admin)"]
    Spaces --> SPRepoGroups["PUT /:name/repo-groups (admin)"]
    Spaces --> SPAddMember["POST /:name/members (admin)"]
    Spaces --> SPRemoveMember["DELETE /:name/members/:username (admin)"]

    Protected --> Stacks["/stacks (viewer+)"]
    Stacks --> SKList["GET ''"]
    Stacks --> SKGet["GET /:id"]
    Stacks --> SKCreate["POST '' (merge)"]
    Stacks --> SKDelete["DELETE /:id (merge)"]
    Stacks --> SKAddMember["POST /:id/members (merge)"]
    Stacks --> SKRemoveMember["DELETE /:id/members/:pr_id (merge)"]
    Stacks --> SKUpdateState["PUT /:id/members/:pr_id/state (merge)"]
    Stacks --> SKSync["POST /repos/:repo_group/prs/:pr_id/sync (merge)"]

    Protected --> Feed["/feed (admin)"]
    Feed --> FGetConfig["GET /config"]
    Feed --> FPutConfig["PUT /config"]

    Protected --> FP["/auth/fingerprints"]
    FP --> FPRegister["POST ''"]
    FP --> FPVerify["POST /verify"]
    FP --> FPList["GET ''"]
    FP --> FPRevoke["DELETE /:id"]
    FP --> FPRevokeAll["DELETE ''"]

    Protected --> Extras["其他端点"]
    Extras --> Stats["GET /stats"]
    Extras --> TeamStats["GET /stats/team"]
    Extras --> Bottlenecks["GET /stats/bottlenecks"]
    Extras --> Reports["GET /reports"]
    Extras --> Usage["GET /usage"]
    Extras --> Audit["GET /audit (HTML)"]
    Extras --> Events["GET /events (SSE)"]
    Extras --> WebhookHealth["GET /webhooks/health"]
    Extras --> FeedXML["GET /feed.xml"]
    Extras --> TempToken["POST /auth/temp-token"]
    Extras --> NotifPrefs["GET/PUT /users/:username/notifications"]

    Protected --> IssueLinks["Issue-PR 关联"]
    IssueLinks --> ILIssue["GET /repos/:repo_group/issues/:issue_id/prs"]
    IssueLinks --> ILPR["GET /repos/:repo_group/prs/:pr_id/issues"]
    IssueLinks --> ILSync["POST /repos/:repo_group/prs/:pr_id/sync-links"]

    Protected --> PRTemplates["PR 模板"]
    PRTemplates --> PTGet["GET /repos/:repo_group/template"]
    PRTemplates --> PTFetch["POST /repos/:repo_group/template/fetch"]
    PRTemplates --> PTChecklist["POST /repos/:repo_group/prs/:pr_id/checklist"]

    Protected --> PRDeps["PR 依赖"]
    PRDeps --> Deps["GET /repos/:repo_group/prs/:pr_id/dependencies"]
    PRDeps --> Dependents["GET /repos/:repo_group/prs/:pr_id/dependents"]
    PRDeps --> DepsSync["POST /repos/:repo_group/prs/:pr_id/sync-deps"]

    Protected --> CrossSpace["跨空间依赖"]
    CrossSpace --> CSList["GET /repos/:repo_group/prs/:pr_id/cross-space-deps"]
    CrossSpace --> CSGet["GET /cross-space-deps/:source/:target"]
    CrossSpace --> CSResolve["POST /cross-space-deps/:source/:target/resolve"]
```

---

## 13. 端点索引（按 HTTP 方法分组）

以下索引按 HTTP 方法对全部 ~135 个端点进行归类，便于快速查找：

### GET 请求（~50 个）

| 路径 | 认证 | 权限 |
|------|------|------|
| `/health` | 公开 | — |
| `/metrics` | 公开 | — |
| `/manifest.json` | 公开 | — |
| `/sw.js` | 公开 | — |
| `/` | 公开 | — |
| `/wizard` | 公开 | — |
| `/login` | 公开 | — |
| `/api/v1/wizard` | 公开 | — |
| `/api/v1/apikeys` | JWT | admin |
| `/api/v1/users` | JWT | admin |
| `/api/v1/repos/:repo_group/prs` | JWT/API Key | viewer+ + RGAccess + SpaceAccess |
| `/api/v1/repos/:repo_group/prs/:pr_id` | JWT/API Key | viewer+ + RGAccess + SpaceAccess |
| `/api/v1/queue/:repo_group` | JWT/API Key | viewer+ + RGAccess |
| `/api/v1/logs` | JWT | viewer+ |
| `/api/v1/logs/export` | JWT | viewer+ |
| `/api/v1/config` | JWT | admin |
| `/api/v1/config/history` | JWT | admin |
| `/api/v1/stats` | JWT | 登录 |
| `/api/v1/stats/team` | JWT | 登录 |
| `/api/v1/stats/bottlenecks` | JWT | 登录 |
| `/api/v1/reports` | JWT | 登录 |
| `/api/v1/usage` | JWT | 登录 |
| `/api/v1/audit` | JWT | 登录 |
| `/api/v1/sync/history` | JWT | viewer+ |
| `/api/v1/spaces` | JWT | viewer+ |
| `/api/v1/spaces/:name` | JWT | viewer+ |
| `/api/v1/spaces/:name/members` | JWT | viewer+ |
| `/api/v1/stacks` | JWT | viewer+ |
| `/api/v1/stacks/:id` | JWT | viewer+ |
| `/api/v1/auth/fingerprints` | JWT | 登录 |
| `/api/v1/feed.xml` | JWT | 登录 |
| `/api/v1/feed/config` | JWT | admin |
| `/api/v1/admin/backups` | JWT | admin |
| `/api/v1/self-update/check` | JWT | admin |
| `/api/v1/self-update/run` | JWT | admin |
| `/api/v1/events` | JWT | 登录 |
| `/api/v1/webhooks/health` | JWT | 登录 |
| `/api/v1/users/:username/notifications` | JWT | 登录 |
| 6 个 SSR GET 页面 | JWT | SSRAuthRequired |

### POST 请求（~35 个）

| 路径 | 认证 | 权限 |
|------|------|------|
| `/api/v1/auth/login` | 公开 | — |
| `/api/v1/auth/logout` | 公开 | — |
| `/api/v1/locale` | 公开 | — |
| `/api/v1/wizard/step/complete` | 公开 | — |
| `/api/v1/wizard/step/:step` | 公开 | — |
| `/webhook/:repo_group/:platform` | 公开 | 签名验证 |
| `/api/v1/feishu/event` | 公开 | — |
| `/api/v1/apikeys` | JWT | admin |
| `/api/v1/users` | JWT | admin |
| 10+ 个 PR 操作 POST | JWT/API Key | 各权限要求 |
| 3 个队列管理 POST | JWT/API Key | manage_queue |
| `/api/v1/config/rollback` | JWT | admin |
| `/api/v1/config/dry-run` | JWT | admin |
| `/api/v1/sync/retry/:sync_id` | JWT | viewer+ |
| `/api/v1/spaces` | JWT | admin |
| `/api/v1/spaces/:name/members` | JWT | admin |
| 6 个堆栈操作 POST | JWT | merge |
| `/api/v1/stale/check` | JWT | admin |
| `/api/v1/admin/backup` | JWT | admin |
| `/api/v1/admin/restore` | JWT | admin |
| `/api/v1/test/notify` | JWT | admin |
| `/api/v1/auth/temp-token` | JWT | 登录 |
| `/api/v1/auth/fingerprints` | JWT | 登录 |
| `/api/v1/auth/fingerprints/verify` | JWT | 登录 |
| Issue-PR 同步 | JWT | 登录 |
| PR 模板 fetch | JWT | 登录 |
| PR checklist | JWT | 登录 |
| 依赖同步 | JWT | 登录 |
| 跨空间依赖 resolve | JWT | 登录 |

### PUT 请求（~6 个）

| 路径 | 认证 | 权限 |
|------|------|------|
| `/api/v1/users/:username` | JWT | admin |
| `/api/v1/config` | JWT | admin |
| `/api/v1/users/:username/notifications` | JWT | 登录 |
| `/api/v1/spaces/:name/repo-groups` | JWT | admin |
| `/api/v1/stacks/:id/members/:pr_id/state` | JWT | merge |
| `/api/v1/feed/config` | JWT | admin |

### DELETE 请求（~10 个）

| 路径 | 认证 | 权限 |
|------|------|------|
| `/api/v1/apikeys/:id` | JWT | admin |
| `/api/v1/users/:username` | JWT | admin |
| `/api/v1/queue/:repo_group` | JWT/API Key | manage_queue |
| `/api/v1/queue/:repo_group/:pr_id` | JWT/API Key | manage_queue |
| `/api/v1/spaces/:name` | JWT | admin |
| `/api/v1/spaces/:name/members/:username` | JWT | admin |
| `/api/v1/stacks/:id` | JWT | merge |
| `/api/v1/stacks/:id/members/:pr_id` | JWT | merge |
| `/api/v1/auth/fingerprints/:id` | JWT | 登录 |
| `/api/v1/auth/fingerprints` | JWT | 登录 |

---

## 14. 端点与处理函数映射

以下表格将每个路由端点映射到其在 `daemon/handlers/` 包中的具体 Go 函数：

| 端点路径 | 处理函数 | 源文件 |
|---------|---------|--------|
| `GET /health` | `healthHandler` | server/handlers.go |
| `GET /metrics` | `metricsHandler` | server/handlers.go |
| `POST /api/v1/auth/login` | `handlers.Login` | handlers/auth.go |
| `POST /api/v1/auth/logout` | `handlers.Logout` | handlers/auth.go |
| `POST /api/v1/locale` | `handlers.SetLocale` | handlers/locale.go |
| `GET /api/v1/wizard` | `handlers.GetWizardSteps` | handlers/wizard.go |
| `POST /api/v1/wizard/step/complete` | `handlers.CompleteWizard` | handlers/wizard.go |
| `POST /api/v1/wizard/step/:step` | `handlers.SubmitWizardStep` | handlers/wizard.go |
| `POST /api/v1/apikeys` | `handlers.CreateAPIKey` | handlers/apikeys.go |
| `GET /api/v1/apikeys` | `handlers.ListAPIKeys` | handlers/apikeys.go |
| `DELETE /api/v1/apikeys/:id` | `handlers.RevokeAPIKey` | handlers/apikeys.go |
| `POST/PUT/DELETE /api/v1/users/*` | User CRUD | handlers/users.go |
| `GET /api/v1/repos/:repo_group/prs` | `handlers.ListPRs` | handlers/prs.go |
| `POST /api/v1/repos/:repo_group/prs/sync` | `handlers.ListPRs`（同 handler） | handlers/prs.go |
| `GET /api/v1/repos/:repo_group/prs/:pr_id` | `handlers.GetPR` | handlers/prs.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/comment` | `handlers.CommentPR` | handlers/pr/comment.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/approve` | `handlers.ApprovePR` | handlers/pr/approve.go |
| `POST /api/v1/repos/:repo_group/prs:/batch/approve` | `handlers.BatchApprovePR` | handlers/pr/approve.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/close` | `handlers.ClosePR` | handlers/pr/close.go |
| `POST /api/v1/repos/:repo_group/prs/batch/close` | `handlers.BatchClosePR` | handlers/pr/close.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/reopen` | `handlers.ReopenPR` | handlers/pr/reopen.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/spam` | `handlers.MarkSpam` | handlers/pr/spam.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/rebase` | `handlers.RebaseSinglePR` | handlers/rebase.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/cherry-pick` | `handlers.CherryPickSinglePR` | handlers/rebase.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/schedule-merge` | `handlers.ScheduleMerge` | handlers/pr/schedule.go |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/revert` | `handlers.RevertPR` | handlers/revert.go |
| `POST /api/v1/repos/:repo_group/prs/batch/label` | `handlers.BatchLabelPR` | handlers/pr/label.go |
| `POST /assign` | `handlers.AssignReviewers` | handlers/assign.go |
| `POST /codeowners-assign` | `handlers.TriggerCodeOwnersAssign` | handlers/assign.go |
| `GET /api/v1/queue/:repo_group` | `handlers.GetQueue` | handlers/queue.go |
| `POST /api/v1/queue/:repo_group/recheck` | `handlers.RecheckQueue` | handlers/queue.go |
| `POST /api/v1/queue/:repo_group/rebase` | `handlers.RebaseQueue` | handlers/queue.go |
| `DELETE /api/v1/queue/:repo_group` | `handlers.ClearQueue` | handlers/queue.go |
| `DELETE /api/v1/queue/:repo_group/:pr_id` | `handlers.RemoveFromQueue` | handlers/queue.go |
| `GET/PUT /api/v1/config` | `handlers.GetConfig` / `handlers.UpdateConfig` | handlers/config.go |
| `GET /api/v1/config/history` | `handlers.GetConfigHistory` | handlers/config.go |
| `POST /api/v1/config/rollback` | `handlers.RollbackConfig` | handlers/config.go |
| `POST /api/v1/config/dry-run` | `handlers.DryRunConfig` | handlers/config.go |
| `GET /api/v1/stats` | `handlers.GetStats` | handlers/stats.go |
| `GET /api/v1/stats/team` | `handlers.GetTeamStats` | handlers/stats.go |
| `GET /api/v1/stats/bottlenecks` | `handlers.GetBottleneckStats` | handlers/stats.go |
| `GET /api/v1/events` | `handlers.StreamEvents` | handlers/events.go |
| `GET /api/v1/feed.xml` | `handlers.GetFeed` | handlers/feed.go |
| `GET/PUT /api/v1/feed/config` | `handlers.GetFeedConfig` / `handlers.UpdateFeedConfig` | handlers/feed.go |
| `POST /api/v1/auth/temp-token` | `handlers.CreateTempToken` | handlers/auth.go |
| 指纹端点 | 5 个 handler | handlers/fingerprint.go |
| 空间端点 | 8 个 handler | handlers/spaces.go |
| 堆栈端点 | 8 个 handler | handlers/pr_stacks.go |
| 同步端点 | 2 个 handler | handlers/sync.go |
| 备份端点 | 3 个 handler | handlers/backup.go |
| 自更新端点 | 2 个 handler | handlers/selfupdate.go |
| 陈旧 PR 端点 | 3 个 handler | handlers/stale.go |
| Issue-PR 关联端点 | 3 个 handler | handlers/issue_links.go |
| PR 模板端点 | 3 个 handler | handlers/pr_templates.go |
| PR 依赖端点 | 3 个 handler | handlers/pr_deps.go |
| 跨空间依赖端点 | 3 个 handler | handlers/cross_space.go |
| Webhook 端点 | `webhook.WebhookHandler` | handlers/webhook/ |
| 飞书端点 | `feishu.FeishuEventHandler` | platform/feishu/ |

---

## 15. 速率限制与安全策略

### RateLimit 中间件

可选中间件，在配置中启用 `server.rate_limit` 后生效：

- 算法：**令牌桶**（Token Bucket）
- 每 IP 独立桶，默认容量 100 令牌
- 每秒补充速率可配置（默认 10/s）
- 超过限制时返回 429 Too Many Requests
- 绕过：本地回环地址（127.0.0.1, ::1）不限制

### 请求体大小限制

| 端点类型 | 限制 |
|---------|------|
| Webhook 接收 | 1MB（`MaxBytesReader`） |
| 配置更新 | 1MB |
| 其余 API | 默认 32KB（gin 默认） |

### CORS 配置

全局 CORS 中间件允许的配置参数：

- `AllowedOrigins`：可跨域来源（默认 `*`）
- `AllowedMethods`：GET, POST, PUT, DELETE, OPTIONS
- `AllowedHeaders`：Authorization, X-API-Key, X-Fingerprint-Token, Content-Type
- `MaxAge`：预检请求缓存时间

### 安全响应头

所有响应自动包含以下安全头：

- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Content-Security-Policy: default-src 'self'`
