# Webhook 处理管道

## 概述

Webhook 处理管道是 Asika 系统中连接外部代码托管平台（GitHub、GitLab、Gitea、Bitbucket、Gerrit 等）与内部事件系统的桥梁。它负责接收平台的 Webhook 请求，验证签名，解析事件负载，发布到事件总线，并在失败时自动重试。

### 系统上下文图

```mermaid
graph TB
    subgraph 外部平台
        GH[GitHub]
        GL[GitLab]
        GT[Gitea/Forgejo/Codeberg]
        BB[Bitbucket]
        GR[Gerrit]
    end

    subgraph Webhook 处理管道
        ENTRY[POST /webhook/:repo_group/:platform]
        ENTRY --> VALIDATE[平台/仓库组验证]
        VALIDATE --> SIG[签名验证]
        SIG --> DEDUP[去重检查]
        DEDUP --> PARSE[事件解析]
        PARSE --> PUBLISH[事件发布]
    end

    subgraph 内部系统
        PUBLISH --> EB[事件总线 EventBus]
        EB --> NOTIFY[通知系统]
        EB --> SYNC[轮询同步器]
        EB --> OTHER[其他消费者]
    end

    subgraph 容错
        PARSE -->|失败| RETRY[重试 Worker]
        RETRY -->|指数退避 x10| PARSE
        RETRY -->|永久失败| ALERT[故障告警]
    end

    GH -->|Webhook POST| ENTRY
    GL -->|Webhook POST| ENTRY
    GT -->|Webhook POST| ENTRY
    BB -->|Webhook POST| ENTRY
    GR -->|Webhook POST| ENTRY
```

### 包结构 (`daemon/handlers/webhook/`)

| 文件 | 职责 | 行数 |
|------|------|------|
| `webhook.go` | 核心处理器、入口、签名验证、事件分发 | 224 |
| `github.go` | GitHub 平台事件解析（pull_request、issue_comment、review） | 232 |
| `gitlab.go` | GitLab 平台事件解析（Merge Request Hook、Note Hook） | 136 |
| `gitea.go` | Gitea/Forgejo/Codeberg 事件解析 | 147 |
| `bitbucket.go` | Bitbucket Cloud 事件解析（comment_created） | 57 |
| `gerrit.go` | Gerrit 事件解析（patchset、merge、abandon、comment） | 81 |
| `comment.go` | 跨平台评论负载提取 | 68 |
| `retry.go` | 重试 Worker 调度与清理 | 117 |
| `health.go` | Webhook 健康检查 API 端点 | 141 |

---

## Webhook 入口

### 路由定义

```
POST /webhook/:repo_group/:platform
```

定义于 `daemon/handlers/webhook/webhook.go:63-157` → `WebhookHandler(c *gin.Context)`

### 支持的平台 (`webhook.go:67-70`)

| `platform` 参数值 | 对应平台 |
|-----------------|---------|
| `github` | GitHub |
| `gitlab` | GitLab |
| `gitea` | Gitea |
| `forgejo` | Forgejo |
| `codeberg` | Codeberg |
| `bitbucket` | Bitbucket Cloud |
| `gerrit` | Gerrit |

注意：`forgejo` 和 `codeberg` 复用 Gitea 的解析器（`parseGiteaWebhook`），但签名验证略有不同（见下文签名验证章节）。

### 入口逻辑流程

```mermaid
sequenceDiagram
    participant C as Gin Context
    participant H as WebhookHandler
    participant CFG as config.Current
    participant CLI as webhookClients
    participant DB as Database

    C->>H: POST /webhook/:repo_group/:platform
    H->>H: 提取 repo_group 和 platform 参数
    H->>H: 验证 platform 是否支持
    alt 不支持的平台
        H-->>C: 400 unsupported platform
    end
    H->>CFG: 获取当前配置
    alt config nil
        H-->>C: 503 config not loaded
    end
    H->>CFG: 按名称查找 RepoGroup
    alt 未找到
        H-->>C: 404 repo group not found
    end
    H->>CLI: 获取 PlatformClient
    alt client nil
        H-->>C: 400 unsupported platform
    end
    H->>H: http.MaxBytesReader 限制 1MB
    H->>H: c.GetRawData() 读取 body
    alt 读取失败
        H-->>C: 400 failed to read body
    end
    H->>H: verifyWebhookSignature
    alt 签名无效
        H-->>C: 401 invalid webhook signature
    end
    H->>DB: 提取 delivery ID + 去重检查
    H-->>C: 最终响应
```

---

## 完整处理管道

### 10 步处理流程

```mermaid
flowchart TD
    A[1. 接收 POST 请求<br/>repo_group + platform] --> B[2. 验证平台合法性<br/>7 个有效平台]
    B --> C[3. 解析仓库组<br/>从配置中查找]
    C --> D[4. 获取平台客户端<br/>webhookClients map]
    D --> E[5. 请求体限制<br/>http.MaxBytesReader 1MB]
    E --> F[6. 签名验证<br/>verifyWebhookSignature]
    F --> G[7. 去重检查<br/>delivery ID + dedup bucket]
    G --> H[8. 存储重试记录<br/>用于失败恢复]
    H --> I[9. ProcessWebhook<br/>解析 + 发布事件]
    I --> J[10. 更新健康状态<br/>存储 last_seen 时间]
    J --> K[返回响应]

    I -->|解析失败| L[更新 retry<br/>FailCount++]
    I -->|无事件类型| M[删除 retry 记录]
    I -->|成功发布| N[删除 retry 记录]

    style A fill:#4a9eff,color:#fff
    style K fill:#4a9eff,color:#fff
    style L fill:#ff6b6b,color:#fff
    style M fill:#ffd43b,color:#000
    style N fill:#51cf66,color:#fff
```

### 步骤详解

#### 步骤 1-2：平台验证 (`webhook.go:67-74`)

```go
validPlatforms := map[string]bool{
    "github": true, "gitlab": true, "gitea": true, "forgejo": true,
    "codeberg": true, "bitbucket": true, "gerrit": true,
}
if !validPlatforms[platform] {
    c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported platform: " + platform})
    return
}
```

使用 map 查找的 O(1) 复杂度验证。不在列表中的 platform 值返回 400 错误。

#### 步骤 3：解析仓库组 (`webhook.go:76-86`)

```go
cfg := config.Current()
if cfg == nil {
    c.JSON(http.StatusServiceUnavailable, gin.H{"error": "config not loaded"})
    return
}
group := config.GetRepoGroupByName(cfg, repoGroup)
if group == nil {
    c.JSON(http.StatusNotFound, gin.H{"error": "repo group not found"})
    return
}
```

从全局配置中根据 `repoGroup` 名称查找对应的仓库组配置。如果配置未加载或仓库组不存在，分别返回 503 和 404。

#### 步骤 4：获取平台客户端 (`webhook.go:88-93`)

```go
pt := platforms.PlatformType(platform)
client := webhookClients[pt]
if client == nil {
    c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported platform: " + platform})
    return
}
```

`webhookClients` 是包级别的全局变量，由 `SetClients()` 在初始化时注入（`webhook.go:25-27`）。

#### 步骤 5：1MB 请求体限制 (`webhook.go:95`)

```go
c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
```

使用 Go 标准库的 `http.MaxBytesReader` 限制最大读取 1 MiB（1 << 20 = 1048576 字节）。超过限制时，读取操作会返回错误，由 `c.GetRawData()` 捕获并返回 400 响应。这是防止恶意大请求的基础防护。

#### 步骤 6：签名验证 (`webhook.go:103-106`)

```go
if !verifyWebhookSignature(platform, client, body, c) {
    c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid webhook signature"})
    return
}
```

#### 步骤 7：去重检查 (`webhook.go:108-118`)

```go
deliveryID := extractDeliveryID(platform, c)
dedupMu.Lock()
if isDuplicateWebhook(deliveryID) {
    dedupMu.Unlock()
    c.JSON(http.StatusOK, gin.H{"message": "webhook already processed", "duplicate": true})
    return
}
markWebhookProcessed(deliveryID)
dedupMu.Unlock()
```

使用 `dedupMu` 互斥锁保护去重检查与标记操作的原子性。

#### 步骤 8：存储重试记录 (`webhook.go:120-133`)

```go
retry := &models.WebhookRetry{
    ID:         uuid.New().String(),
    DeliveryID: deliveryID,
    RepoGroup:  repoGroup,
    Platform:   platform,
    Body:       body,
    FailCount:  0,
}
db.PutWebhookRetry(retry)
```

在**解析之前**就存储重试记录。这意味着即使首次解析失败，Webhook 内容也不会丢失，可以被重试 Worker 拾取。

#### 步骤 9：ProcessWebhook (`webhook.go:135-145`)

```go
eventType, _, err := ProcessWebhook(platform, repoGroup, body)
if err != nil {
    retry.FailCount++
    retry.LastError = err.Error()
    retry.LastFailed = time.Now()
    retry.NextRetry = time.Now().Add(time.Duration(1<<uint(retry.FailCount)) * time.Second)
    db.PutWebhookRetry(retry)
    c.JSON(http.StatusBadRequest, gin.H{"error": "failed to process webhook"})
    return
}
```

解析失败时更新重试记录的失败计数和下次重试时间（指数退避的首次退避为 2^1 = 2 秒）。

#### 步骤 10：更新健康状态 (`webhook.go:154-156`)

```go
db.DeleteWebhookRetry(webhookID)
db.PutWebhookHealth(repoGroup, platform, time.Now())
c.JSON(http.StatusOK, gin.H{"message": "webhook received", "event": eventType})
```

解析成功且产生事件时，删除重试记录并更新时间戳到 `webhook_health` bucket，供健康检查使用。

### ProcessWebhook 函数 (`webhook.go:160-175`)

```go
func ProcessWebhook(platform, repoGroup string, body []byte) (eventType string, pr *models.PRRecord, err error) {
    eventType, pr, err = parseWebhookEvent(platform, body, repoGroup)
    if err != nil { return }
    if eventType != "" && pr != nil {
        var payload interface{}
        if events.EventType(eventType) == events.EventPRComment {
            payload = extractCommentPayload(platform, body)
        }
        events.PublishPR(events.EventType(eventType), repoGroup, platform, pr, payload)
    }
    return
}
```

此函数被两个地方调用：
1. `WebhookHandler`——同步处理入口请求
2. 重试 Worker——异步重试失败的解析

对于 `pr_comment` 事件，会额外提取评论负载（`extractCommentPayload`）并通过 `events.PublishPR` 发布。

### ProcessWebhook 内部序列

```mermaid
sequenceDiagram
    participant H as WebhookHandler
    participant P as ProcessWebhook
    participant PARSE as parseWebhookEvent
    participant EXTRACT as extractCommentPayload
    participant EB as events.PublishPR

    H->>P: ProcessWebhook(platform, repoGroup, body)
    P->>PARSE: 按平台分发解析
    PARSE->>PARSE: JSON unmarshal + 条件判断
    PARSE-->>P: (eventType, pr, err)

    alt 解析错误
        P-->>H: error
    else 无事件（空 eventType）
        P-->>H: ("", nil, nil)
    else 成功解析事件
        alt 是 PR 评论事件
            P->>EXTRACT: 提取评论内容
            EXTRACT-->>P: PRCommentPayload
        end
        P->>EB: 发布到事件总线
        EB-->>P: 完成
        P-->>H: (eventType, pr, nil)
    end
```

---

## 签名验证

### verifyWebhookSignature (`webhook.go:177-208`)

```mermaid
flowchart TD
    A[verifyWebhookSignature<br/>platform, client, body, c] --> B{platform}
    B -->|github| C[读取 X-Hub-Signature-256]
    C -->|空| D[读取 X-Hub-Signature]
    D -->|空| E[return false]
    C -->|非空| F[client.VerifyWebhookSignature]
    D -->|非空| F

    B -->|gitlab| G[读取 X-Gitlab-Token]
    G -->|空| H[return false]
    G -->|非空| F

    B -->|gitea| I[读取 X-Gitea-Signature]
    I -->|空| J[return false]
    I -->|非空| F

    B -->|forgejo/codeberg| K[读取 X-Gitea-Signature]
    K -->|空| L[读取 X-Forgejo-Signature]
    L -->|空| M[return false]
    K -->|非空| F
    L -->|非空| F

    B -->|bitbucket| N[读取 X-Hub-Signature]
    N -->|空| O[return false]
    N -->|非空| F

    B -->|gerrit| P[读取 X-Gerrit-Signature]
    P -->|空| Q[return false]
    P -->|非空| F

    B -->|其他| R[return false]

    F --> S{验证结果}
    S -->|通过| T[return true]
    S -->|失败| U[return false]
```

### 各平台签名头对照表

| 平台 | 签名头（优先） | 签名头（备选） | 算法 |
|------|--------------|--------------|------|
| GitHub | `X-Hub-Signature-256` | `X-Hub-Signature` | HMAC-SHA256 / HMAC-SHA1 |
| GitLab | `X-Gitlab-Token` | 无 | 直接 token 比较 |
| Gitea | `X-Gitea-Signature` | 无 | HMAC-SHA256 |
| Forgejo | `X-Gitea-Signature` | `X-Forgejo-Signature` | HMAC-SHA256 |
| Codeberg | `X-Gitea-Signature` | `X-Forgejo-Signature` | HMAC-SHA256 |
| Bitbucket | `X-Hub-Signature` | 无 | HMAC-SHA256 |
| Gerrit | `X-Gerrit-Signature` | 无 | HMAC 直接比较 |

### 各平台签名算法详解

#### GitHub 签名验证

GitHub 使用 **HMAC-SHA256** 作为首选，HMAC-SHA1 作为向后兼容的备选。签名头内容格式为 `sha256=<hex>` 或 `sha1=<hex>`。

在 GitHub 平台的 `PlatformClient` 实现中（`platforms/github/github.go`）：

```go
func (c *Client) VerifyWebhookSignature(body []byte, signature string) bool {
    if strings.HasPrefix(signature, "sha256=") {
        // HMAC-SHA256
        mac := hmac.New(sha256.New, []byte(c.secret))
        mac.Write(body)
        expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
        return hmac.Equal([]byte(signature), []byte(expected))
    }
    if strings.HasPrefix(signature, "sha1=") {
        // HMAC-SHA1（向后兼容）
        mac := hmac.New(sha1.New, []byte(c.secret))
        mac.Write(body)
        expected := "sha1=" + hex.EncodeToString(mac.Sum(nil))
        return hmac.Equal([]byte(signature), []byte(expected))
    }
    return false
}
```

注意事项：
- Secret 为空时返回 `false`
- 签名头为空时 `verifyWebhookSignature` 在 switch 中返回 `false`
- 使用 `hmac.Equal` 进行**常数时间比较**，防止时序攻击

#### GitLab 签名验证

GitLab 使用 **X-Gitlab-Token** 进行验证。实现方式有两种尝试：

1. 直接比较 token：`hmac.Equal([]byte(signature), []byte(secret))`
2. 尝试 `sha256=` 前缀的 HMAC-SHA256 验证

GitLab 的 Webhook 配置中会设置一个 Secret Token，平台客户端在发送请求时会将此 Token 放入 `X-Gitlab-Token` 请求头中，接收方直接比较该 Token 与本地配置的 Secret。

#### Forgejo / Codeberg 签名验证

```go
case "forgejo", "codeberg":
    sig := c.GetHeader("X-Gitea-Signature")
    if sig == "" {
        sig = c.GetHeader("X-Forgejo-Signature")
    }
    return client.VerifyWebhookSignature(body, sig)
```

Forgejo 和 Codeberg 优先使用 `X-Gitea-Signature`（兼容 Gitea），如果没有则尝试 `X-Forgejo-Signature`。签名算法与 Gitea 相同。

#### Bitbucket 签名验证

Bitbucket 使用 `X-Hub-Signature`，格式与 GitHub 的 `sha256=` 前缀兼容：

```go
// 在 bitbucket client 中的实现
if strings.HasPrefix(signature, "sha256=") {
    // HMAC-SHA256 验证
}
```

#### Gerrit 签名验证

Gerrit 签名使用直接的 token 比较：`hmac.Equal([]byte(signature), []byte(secret))`。如果 Secret 为空，打印警告日志并拒绝所有请求。

### 完整签名头与算法矩阵

```mermaid
flowchart LR
    subgraph 请求头
        H1[X-Hub-Signature-256]
        H2[X-Hub-Signature]
        H3[X-Gitlab-Token]
        H4[X-Gitea-Signature]
        H5[X-Forgejo-Signature]
        H6[X-Hub-Signature]
        H7[X-Gerrit-Signature]
    end

    subgraph 平台
        GH[GitHub]
        GL[GitLab]
        GT[Gitea]
        FJ[Forgejo]
        CB[Codeberg]
        BB[Bitbucket]
        GR[Gerrit]
    end

    subgraph 算法
        A1[HMAC-SHA256]
        A2[HMAC-SHA1]
        A3[Token 比较]
    end

    H1 --> GH --> A1
    H2 --> GH --> A2
    H3 --> GL --> A3
    H4 --> GT --> A1
    H4 --> FJ --> A1
    H5 --> FJ --> A1
    H4 --> CB --> A1
    H5 --> CB --> A1
    H6 --> BB --> A1
    H7 --> GR --> A3
```

---

## 去重

### 存储

使用 DB bucket `webhook_dedup`（`common/db/buckets.go:35`）。键为 `deliveryID`，值为处理时间（RFC3339 格式字符串）。

### Delivery ID 提取 (`webhook.go:29-43`)

```mermaid
flowchart TD
    A[extractDeliveryID<br/>platform, c] --> B{platform}
    B -->|github| C[c.GetHeader X-GitHub-Delivery]
    B -->|gitlab| D[c.GetHeader X-Gitlab-Event-ID]
    B -->|gitea/forgejo/codeberg| E[c.GetHeader X-Gitea-Delivery]
    B -->|bitbucket| F[c.GetHeader X-Request-UUID]
    B -->|gerrit| G[c.GetHeader X-Gerrit-Event-ID]
    B -->|其他| H[return ""]
```

各平台的 Delivery ID Header：

| 平台 | Header | 示例值 |
|------|--------|--------|
| GitHub | `X-GitHub-Delivery` | `a1b2c3d4-...` |
| GitLab | `X-Gitlab-Event-ID` | `evt_12345` |
| Gitea / Forgejo / Codeberg | `X-Gitea-Delivery` | UUID 格式 |
| Bitbucket | `X-Request-UUID` | `abc-def-123` |
| Gerrit | `X-Gerrit-Event-ID` | 字符串 |

### 去重逻辑 (`webhook.go:45-61`)

```mermaid
flowchart TD
    A[WebhookHandler] --> B[提取 deliveryID]
    B --> C{deliveryID 为空?}
    C -->|是| D[跳过去重]
    C -->|否| E[锁定 dedupMu]
    E --> F[isDuplicateWebhook]
    F --> G[到 DB 查询 deliveryID]
    G --> H{存在?}
    H -->|是| I[解锁]
    I --> J[返回 200 duplicate]
    H -->|否| K[markWebhookProcessed]
    K --> L[写入 DB: deliveryID + 时间戳]
    L --> M[解锁]
    M --> N[继续处理]
    D --> N
```

关键设计：

- `deliveryID == ""` 时**不进行去重**——某些老版本或自定义平台可能不发送 Delivery ID
- 使用 `dedupMu` 互斥锁确保**检查-标记**操作的原子性
- 重复请求返回 HTTP 200 而非 4xx/5xx，避免平台侧的重试队列堆积
- 去重不使用 TTL 自动过期——由存储层自行处理（MongoDB 可设置 TTL index，BoltDB 需要定期清理）

### isDuplicateWebhook (`webhook.go:45-54`)

```go
func isDuplicateWebhook(deliveryID string) bool {
    if deliveryID == "" { return false }
    data, err := db.GetWebhookDedup(deliveryID)
    if err != nil || data == nil { return false }
    return true
}
```

### markWebhookProcessed (`webhook.go:56-61`)

```go
func markWebhookProcessed(deliveryID string) {
    if deliveryID == "" { return }
    db.PutWebhookDedup(deliveryID, []byte(time.Now().Format(time.RFC3339)))
}
```

---

## 各平台事件解析

### parseWebhookEvent 分发 (`webhook.go:210-224`)

```go
func parseWebhookEvent(platform string, body []byte, repoGroup string) (string, *models.PRRecord, error) {
    switch platform {
    case "github":
        return parseGitHubWebhook(body, repoGroup)
    case "gitlab":
        return parseGitLabWebhook(body, repoGroup)
    case "gitea", "forgejo", "codeberg":
        return parseGiteaWebhook(body, repoGroup, platform)
    case "bitbucket":
        return parseBitbucketWebhook(body, repoGroup)
    case "gerrit":
        return parseGerritWebhook(body, repoGroup)
    }
    return "", nil, nil
}
```

---

### GitHub (`daemon/handlers/webhook/github.go`)

#### 单次检测 + 按类型分发

```mermaid
flowchart TD
    A[parseGitHubWebhook] --> B[通用 unmarshal 检测事件类型]
    B --> C{comment.body 非空<br/>且 issue.pull_request 非空?}
    C -->|是| D[parseGitHubIssueComment]
    C -->|否| E{review.state 非空?}
    E -->|是| F[解析 review 事件]
    F --> G{state == approved?}
    G -->|是| H[return pr_approved]
    G -->|否| I[return 空, pr]
    E -->|否| J[解析 pull_request 事件]
    J --> K{action}
    K -->|opened| L[return pr_opened]
    K -->|closed + merged| M[return pr_merged]
    K -->|closed + not merged| N[return pr_closed]
    K -->|reopened| O[return pr_reopened]
    K -->|labeled| P[return pr_labeled]
```

GitHub 的解析器使用**单次 unmarshal**先检测事件类型，再按类型完整解析。避免了多次 JSON 解析（但首次检测只提取部分字段）。

#### 事件类型映射表

| 事件源 | 触发条件 | 事件类型 | PR 字段 |
|-------|---------|---------|---------|
| `pull_request` | `action == "opened"` | `pr_opened` | 所有字段 |
| `pull_request` | `action == "closed"` + `merged=false` | `pr_closed` | 所有字段 |
| `pull_request` | `action == "closed"` + `merged=true` | `pr_merged` | 所有字段 |
| `pull_request` | `action == "reopened"` | `pr_reopened` | 所有字段 |
| `pull_request` | `action == "labeled"` | `pr_labeled` | 所有字段 |
| `pull_request_review` | `review.state == "approved"` | `pr_approved` | 部分字段 |
| `issue_comment` | `action == "created"` + `issue.pull_request != nil` | `pr_comment` | 从 `issue` 对象提取 |

#### PRRecord 字段来源

GitHub 的 `PullRequest` 结构体映射（`github.go:102-128`）：

| PRRecord 字段 | 来源 JSON 路径 |
|--------------|---------------|
| `PRNumber` | `pull_request.number` |
| `Title` | `pull_request.title` |
| `Body` | `pull_request.body`（仅在 pull_request 事件中） |
| `Author` | `pull_request.user.login` |
| `State` | `pull_request.state`，如果 `merged=true` 则覆盖为 `"merged"` |
| `IsDraft` | `pull_request.draft` |
| `Labels` | `pull_request[].labels[].name` |
| `RepoGroup` | 从 URL 参数注入 |

对于 **review 事件**（`github.go:41-99`），由于 GitHub 的 `pull_request_review` 事件结构与 `pull_request` 不同，解析器使用独立的结构体进行 unmarshal。Review 事件中的 PR 信息是嵌入式而非顶级对象。

对于 **issue_comment 事件**，PR 字段从 `issue` 对象中提取（包括 `issue.number`、`issue.title`、`issue.user.login` 等），通过 `issue.pull_request.url` 非空判断是否为 PR 评论。

---

### GitLab (`daemon/handlers/webhook/gitlab.go`)

#### 事件分发

```mermaid
flowchart TD
    A[parseGitLabWebhook] --> B[提取 object_kind]
    B --> C{object_kind == note?}
    C -->|是| D[parseGitLabNoteWebhook]
    C -->|否| E[继续解析 MR Hook]
    D --> F{noteable_type == MergeRequest<br/>且 action == create?}
    F -->|是| G[return pr_comment]
    F -->|否| H[return 空]
    E --> I{state}
    I -->|opened| J[return pr_opened]
    I -->|reopened| K[return pr_reopened]
    I -->|closed| L[return pr_closed]
    I -->|merged| M[return pr_merged]
```

#### 事件类型映射表

| `object_kind` | 条件 | 事件类型 |
|--------------|------|---------|
| `merge_request` | `state == "opened"` | `pr_opened` |
| `merge_request` | `state == "reopened"` | `pr_reopened` |
| `merge_request` | `state == "closed"` | `pr_closed` |
| `merge_request` | `state == "merged"` | `pr_merged` |
| `note` | `noteable_type == "MergeRequest"` + `action == "create"` | `pr_comment` |

#### WIP/Draft 检测 (`gitlab.go:47-54`)

```go
isDraft := false
title := payload.ObjectAttributes.Title
if len(title) >= 4 && (title[:4] == "WIP:" || title[:4] == "wip:") {
    isDraft = true
}
if len(title) >= 6 && (title[:6] == "Draft:" || title[:6] == "draft:") {
    isDraft = true
}
```

GitLab 中 WIP（Work In Progress）和 Draft 状态通过标题前缀表示。解析器检查 `WIP:`、`wip:`、`Draft:`、`draft:` 四种前缀。

注意：`wip:` 和 `draft:` 是小写形式。GitLab 官方标准是 `WIP:` 和 `Draft:`，这里额外支持了小写变体以兼容不同设置。

#### 注释事件详情 (`gitlab.go:93-136`)

GitLab 的 Note Hook 需要验证：
1. `noteable_type == "MergeRequest"`——确保注释是在 MR 上的
2. `action == "create"`——只处理新建注释（编辑或删除跳过）
3. 当 `action` 为空字符串时也当作新建处理（第 120-124 行）

---

### Gitea / Forgejo / Codeberg (`daemon/handlers/webhook/gitea.go`)

#### 事件分发

```mermaid
flowchart TD
    A[parseGiteaWebhook] --> B[预检: comment.body + issue.pull_request]
    B --> C{评论事件?}
    C -->|是| D[parseGiteaIssueCommentWebhook]
    D --> E{action == created<br/>且 issue.pull_request 非空?}
    E -->|是| F[return pr_comment]
    E -->|否| G[return 空]
    C -->|否| H[解析 pull_request 事件]
    H --> I{action}
    I -->|opened| J[return pr_opened]
    I -->|closed + merged| K[return pr_merged]
    I -->|closed + not merged| L[return pr_closed]
    I -->|reopened| M[return pr_reopened]
    I -->|labeled| N[return pr_labeled]
    I -->|approved| O[return pr_approved]
```

#### 事件类型映射表

| `action` | 子条件 | 事件类型 |
|---------|--------|---------|
| `opened` | - | `pr_opened` |
| `closed` | `merged=false` | `pr_closed` |
| `closed` | `merged=true` | `pr_merged` |
| `reopened` | - | `pr_reopened` |
| `labeled` | - | `pr_labeled` |
| `approved` | - | `pr_approved` |
| `created`（评论） | `comment.body != ""` + `issue.pull_request != nil` | `pr_comment` |

#### Author 回退 (`gitea.go:50-53`)

```go
author := payload.PullRequest.Poster.Login
if author == "" {
    author = payload.Sender.Login
}
```

Gitea 的 Webhook 负载中，`pull_request.poster` 是 PR 创建者的登录名。如果该字段为空（某些旧版本或特定事件类型），则回退到 `sender.login`。

#### 平台参数传递

Gitea 的解析函数接收 `platform` 参数（如 `"gitea"`、`"forgejo"`、`"codeberg"`），用于填充 `PRRecord.Platform` 字段，确保不同平台在数据库中的记录可区分。

---

### Bitbucket (`daemon/handlers/webhook/bitbucket.go`)

Bitbucket 是支持的事件类型最少的平台——**仅处理 `pullrequest:comment_created` 事件**。

#### 结构体定义 (`bitbucket.go:13-36`)

```go
type payload struct {
    Comment struct {
        Content struct { Raw string } `json:"content"`
        User    struct { DisplayName string } `json:"user"`
    } `json:"comment"`
    PullRequest struct {
        ID     int    `json:"id"`
        Title  string `json:"title"`
        State  string `json:"state"`
        Author struct { DisplayName string } `json:"author"`
    } `json:"pullrequest"`
    Repository struct {
        FullName string `json:"full_name"`
    } `json:"repository"`
    Actor struct {
        DisplayName string `json:"display_name"`
    } `json:"actor"`
}
```

#### 检测条件

```go
if payload.Comment.Content.Raw == "" || payload.PullRequest.ID == 0 {
    return "", nil, nil
}
```

两个条件同时满足才认为是有效的 PR 评论事件：
1. `comment.content.raw` 非空——有评论内容
2. `pullrequest.id` 非 0——关联到有效的 PR

其他 Bitbucket Webhook 事件类型（push、fork、pull request 状态变更等）被静默忽略。

#### `state` 标准化 (`bitbucket.go:46`)

```go
state := strings.ToLower(payload.PullRequest.State)
```

Bitbucket 的 PR 状态可能是大写（如 `"OPEN"`），需要统一转为小写。

---

### Gerrit (`daemon/handlers/webhook/gerrit.go`)

Gerrit 的事件模型与其他平台差异最大。它使用 `type` 字段区分事件类型，且变更集（Change）的概念与 PR 不同。

#### 事件处理

```mermaid
flowchart TD
    A[parseGerritWebhook] --> B[单一结构体 unmarshal]
    B --> C{type?}
    C -->|patchset-created| D[return pr_opened]
    C -->|change-merged| E[return pr_merged]
    C -->|change-abandoned| F[return pr_closed]
    C -->|change-restored| G[return pr_reopened]
    C -->|comment-added| H{comment 非空?}
    H -->|是| I[return pr_comment]
    H -->|否| J[return 空]
    C -->|其他| J
```

#### 事件类型映射表

| `type` | 事件类型 | PR State |
|--------|---------|---------|
| `patchset-created` | `pr_opened` | `"open"` |
| `change-merged` | `pr_merged` | `"merged"` |
| `change-abandoned` | `pr_closed` | `"closed"` |
| `change-restored` | `pr_reopened` | `"open"` |
| `comment-added`（含 comment 文本） | `pr_comment` | 根据 `change.status` |
| 其他 | 空 | 根据 `change.status` |

#### State 转换 (`gerrit.go:53-63`)

Gerrit 的 Change 状态定义在 `change.status` 字段中，需要映射为系统内部的状态值：

| Gerrit 状态 | 映射值 | IsDraft |
|-------------|--------|---------|
| `NEW` | `"open"` | `false` |
| `DRAFT` | `"open"` | `true` |
| `MERGED` | `"merged"` | `false` |
| `ABANDONED` | `"closed"` | `false` |

#### Author 回退 (`gerrit.go:47-51`)

```go
if event.Change.Owner.Name != "" {
    pr.Author = event.Change.Owner.Name
} else if event.Change.Owner.Username != "" {
    pr.Author = event.Change.Owner.Username
}
```

优先使用 Change Owner 的完整名称，如果没有则回退到用户名。最后再回退到邮箱（虽然代码中没有直接使用，但结构体中定义了 Email 字段可供外部使用）。

#### Gerrit Webhook 触发

Gerrit 的 Webhook 通常通过以下两种插件之一触发：
- `gerrit-events-processor`——将 Gerrit 事件转换为 HTTP 请求
- `gerrit-trigger`——Jenkins 的 Gerrit 触发器插件

两种插件都会向配置的 Webhook URL 发送符合 Gerrit Event 格式的 JSON 负载。

---

### 跨平台评论负载提取 (`daemon/handlers/webhook/comment.go`)

`extractCommentPayload` 函数（`comment.go:10-68`）为评论事件提取结构化的 `PRCommentPayload`（包含 `CommentBody` 和 `CommentAuthor`）。

各平台提取方式：

| 平台 | CommentBody 来源 | CommentAuthor 来源 |
|------|-----------------|-------------------|
| GitHub | `comment.body` | `comment.user.login` |
| GitLab | `object_attributes.note` | `user.username` |
| Gitea/Forgejo/Codeberg | `comment.body` | `comment.user.login` |
| Bitbucket | `comment.content.raw` | `actor.display_name` |

---

## 重试 Worker

### 架构

```mermaid
graph TB
    subgraph Webhook 处理
        A[WebhookHandler] -->|首次失败| B[写入 webhook_retries]
    end

    subgraph 重试 Worker
        C[StartWebhookRetryWorker] --> D[1 分钟定时器]
        D --> E[db.GetDueWebhookRetries]
        E --> F{遍历到期记录}
        F --> G[ProcessWebhook 重试]
        G --> H{成功?}
        H -->|是| I[删除 retry 记录]
        H -->|否| J{FailCount >= 10?}
        J -->|否| K[FailCount++]
        K --> L[指数退避计算]
        L --> M[更新 NextRetry]
        M --> N[写回 DB]
        J -->|是| O[删除记录 + notifyPermanentFailure]
    end

    subgraph 启停
        P[StartWebhookRetryWorker] --> Q[Stop 旧 Worker]
        Q --> R[cleanupLegacyWebhookRetries]
        R --> S[启动新 Goroutine]
        T[StopWebhookRetryWorker] --> U[close retryWorkerStop]
    end
```

### 启动过程 (`retry.go:53-108`)

```go
func StartWebhookRetryWorker() {
    StopWebhookRetryWorker()          // 1. 停止旧的 worker
    cleanupLegacyWebhookRetries()     // 2. 清理无 DeliveryID 的旧记录
    retryWorkerStop = make(chan struct{})
    go func() {                       // 3. 启动新 goroutine
        ticker := time.NewTicker(1 * time.Minute)
        // ...
    }()
}
```

#### 清理旧记录 (`retry.go:39-51`)

```go
func cleanupLegacyWebhookRetries() {
    retries, err := db.GetDueWebhookRetries(time.Now().Add(100 * 365 * 24 * time.Hour))
    // 查询未来 100 年的所有记录
    for _, retry := range retries {
        if retry.DeliveryID == "" {
            db.DeleteWebhookRetry(retry.ID)  // 删除没有 Delivery ID 的旧记录
        }
    }
}
```

启动时清理**所有没有 `DeliveryID`** 的遗留重试记录。使用 `100 * 365 * 24 * time.Hour` 作为上限时间是巧妙的设计——这相当于"未来的 100 年"，实际上就是**扫描所有记录**。

### 调度周期

- 使用 `time.NewTicker(1 * time.Minute)` ——每分钟扫描一次
- 查询 `db.GetDueWebhookRetries(time.Now())` 获取所有到期记录
- 通过 channel 机制支持优雅关闭

### 指数退避 (`retry.go:85-89`)

```go
backoff := time.Duration(1<<uint(min(retry.FailCount, 10))) * time.Second
if backoff > time.Hour {
    backoff = time.Hour
}
```

退避计算公式：`backoff = 2^min(failCount, 10) 秒`，上限 1 小时。

| 失败次数 | 退避时间 | 累计等待 |
|---------|---------|---------|
| 1 | 2s | 2s |
| 2 | 4s | 6s |
| 3 | 8s | 14s |
| 4 | 16s | 30s |
| 5 | 32s | 62s |
| 6 | 64s | 2m 6s |
| 7 | 128s | 4m 14s |
| 8 | 256s | 8m 30s |
| 9 | 512s | 17m 2s |
| 10 | 1024s (17m 4s) | 34m 6s |
| 10+ | 3600s (1h) | 每小时一次 |

### 上限处理 (`retry.go:91-96`)

```go
if retry.FailCount >= 10 {
    slog.Error("webhook retry max attempts reached, giving up", "id", retry.ID)
    db.DeleteWebhookRetry(retry.ID)
    notifyWebhookPermanentFailure(retry)
    continue
}
```

达到 10 次后：
1. 删除重试记录（避免重复清理）
2. 调用 `notifyWebhookPermanentFailure` 发送永久失败通知
3. 通知通过 `notifyFn` 调用 `SendNotificationSync`（`retry.go:13-18`）

### 永久失败通知格式 (`retry.go:110-117`)

```go
func notifyWebhookPermanentFailure(retry *models.WebhookRetry) {
    title := "⚠️ Webhook Permanent Failure"
    body := fmt.Sprintf("Webhook processing has permanently failed after %d retries.\n\nRepo Group: %s\nPlatform: %s\nWebhook ID: %s\nLast Error: %s\nFailed At: %s",
        retry.FailCount, retry.RepoGroup, retry.Platform, retry.ID, retry.LastError, retry.LastFailed.Format(time.RFC3339))
    if notifyFn != nil {
        notifyFn(title, body)
    }
}
```

### 优雅停止 (`retry.go:25-37`)

```go
func StopWebhookRetryWorker() {
    retryWorkerStopMu.Lock()
    defer retryWorkerStopMu.Unlock()
    if retryWorkerStop != nil {
        select {
        case <-retryWorkerStop:
        default:
            close(retryWorkerStop)
        }
        retryWorkerStop = nil
    }
}
```

通过关闭 channel 通知 goroutine 退出。使用 `select` 防止重复关闭导致 panic。

### Webhook 存储与重试序列图

```mermaid
sequenceDiagram
    participant H as WebhookHandler
    participant DB as Database
    participant W as Retry Worker

    H->>DB: PutWebhookRetry(创建)
    alt 解析成功
        H->>DB: DeleteWebhookRetry
        DB-->>H: 完成
    else 解析失败
        H->>DB: PutWebhookRetry(更新: FailCount=1, NextRetry=+2s)
        loop 每分钟扫描
            W->>DB: GetDueWebhookRetries(now)
            DB-->>W: [retry 记录]
            W->>W: ProcessWebhook 重试
            alt 成功
                W->>DB: DeleteWebhookRetry
            else 失败且 < 10 次
                W->>DB: PutWebhookRetry(更新: FailCount++, NextRetry=2^N)
            else 失败且 >= 10 次
                W->>DB: DeleteWebhookRetry
                W->>W: notifyWebhookPermanentFailure
            end
        end
    end
```

---

## Webhook 健康检查

### API 端点

```
GET /api/v1/webhooks/health
```

定义于 `daemon/handlers/webhook/health.go:29-90` → `WebhookHealthHandler(c *gin.Context)`

### 响应格式 (`health.go:15-27`)

```json
{
    "entries": [
        {
            "repo_group": "mygroup",
            "platform": "github",
            "last_seen": "2025-01-01T12:00:00Z",
            "healthy": true,
            "message": "Last webhook received 2m ago"
        },
        {
            "repo_group": "mygroup",
            "platform": "gitlab",
            "last_seen": "0001-01-01T00:00:00Z",
            "healthy": false,
            "message": "No webhook received yet"
        }
    ],
    "overall": "degraded",
    "check_interval": "5m0s"
}
```

### 健康判定逻辑

```mermaid
flowchart TD
    A[WebhookHealthHandler] --> B[获取所有配置的 RepoGroup]
    B --> C[collectPlatforms]
    C --> D[ListWebhookHealth 获取所有记录]
    D --> E[遍历每个 repo_group:platform 组合]
    E --> F{在 healthData 中存在?}
    F -->|否| G[healthy=false, msg=No webhook yet]
    F -->|是| H[计算 elapsed = now - lastSeen]
    H --> I{elapsed <= threshold?}
    I -->|是| J[healthy=true, msg=Last webhook ... ago]
    I -->|否| K[healthy=false, msg=No webhook for ...]
    G --> L{allHealthy?}
    J --> L
    K --> L
    L --> M{所有 entry 都 healthy?}
    M -->|是| N[overall=healthy]
    M -->|否| O[overall=degraded]
    N --> P[返回 JSON 响应]
    O --> P
```

### 健康检查指标

| 条件 | 结果 | `healthy` | `message` |
|------|------|-----------|-----------|
| 无任何 webhook 记录 | 不健康 | `false` | `"No webhook received yet"` |
| 最后一次接收 ≤ 阈值 | 健康 | `true` | `"Last webhook received Xm ago"` |
| 最后一次接收 > 阈值 | 不健康 | `false` | `"No webhook received for Xm (threshold: 5m)"` |

### 阈值配置 (`health.go:42-46`)

```go
threshold := cfg.Events.HealthCheckThreshold
if threshold == "" {
    threshold = "5m"
}
thresholdDuration := parseHealthThreshold(threshold, cfg.Events.PollingInterval)
```

配置来源：

| 来源 | 默认值 | 说明 |
|------|--------|------|
| `cfg.Events.HealthCheckThreshold` | `"5m"` | 主配置项 |
| `cfg.Events.PollingInterval` | `"30s"` | 后备（用于 `parseHealthThreshold` 中的回退计算） |

如果 `HealthCheckThreshold` 无效（无法解析为 duration），则回退为 `PollingInterval * 2`（`health.go:122-124`）。

### collectPlatforms (`health.go:92-116`)

收集每个仓库组的所有配置平台，与 `common/platforms/helpers.go` 中的 `GroupPlatforms` 逻辑一致：

```go
func collectPlatforms(rg models.RepoGroupConfig) []string {
    platforms := make([]string, 0)
    if rg.GitHub != "" { platforms = append(platforms, "github") }
    if rg.GitLab != "" { platforms = append(platforms, "gitlab") }
    if rg.Gitea != ""  { platforms = append(platforms, "gitea") }
    if rg.Forgejo != "" { platforms = append(platforms, "forgejo") }
    if rg.Codeberg != "" { platforms = append(platforms, "codeberg") }
    if rg.Bitbucket != "" { platforms = append(platforms, "bitbucket") }
    if rg.Gerrit != "" { platforms = append(platforms, "gerrit") }
    return platforms
}
```

### 与轮询模式的关系

健康检查虽然本身不执行降级操作，但外部的事件调度器可以基于此健康状态做决策：如果某平台的 webhook 长时间不健康，系统可以自动切换到轮询模式。这是由事件调度器在**健康检查的外部**判断并触发的（`health.go` 注释中提及）。

### 平台配置与健康检查关联

```mermaid
flowchart LR
    subgraph 配置
        A[repo_group config] --> B[collectPlatforms]
    end

    subgraph 运行时
        C[Webhook 处理] -->|成功| D[PutWebhookHealth<br/>key=repo:platform]
    end

    subgraph 健康检查
        B --> E[生成所有检查条目]
        D --> F[healthData map]
        F --> G[WebhookHealthHandler]
        E --> G
        G --> H[判定每个条目]
        H --> I[返回 overall]
    end

    subgraph 影响
        I --> J[外部调度器<br/>决定是否降级到轮询]
    end
```

---

## 请求体限制

### 1MB 限制 (`webhook.go:95`)

```go
c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
```

使用 Go 标准库 `net/http` 提供的 `MaxBytesReader`，在读取请求体之前包装 `Body`。当请求体超过 1 MiB（1048576 字节）时，`MaxBytesReader` 的 `Read()` 方法会返回一个非 EOF 错误，阻止后续读取。

```mermaid
flowchart TD
    A[请求到达] --> B[http.MaxBytesReader<br/>包装 Body]
    B --> C[c.GetRawData]
    C --> D[内部调用 ioutil.ReadAll]
    D --> E{Body 大小?}
    E -->|<= 1MB| F[读取完整 Body]
    E -->|> 1MB| G[MaxBytesReader 返回错误]
    F --> H[继续处理]
    G --> I[c.GetRawData 返回错误]
    I --> J[JSON 400<br/>failed to read body]
```

注意：`MaxBytesReader` 的限制是针对**读取**操作的，如果 Body 超过限制但尚未读取完毕，Gin 框架已经默认限制了请求体大小。这里进一步强化了限制。

### 配置中各通知器的请求体限制

除了 Webhook 入口的 1MB 限制外，某些通知器也有自己的请求体限制：

| 通知器 | 限制常量 | 值 |
|--------|---------|-----|
| WeCom | `wecomMaxBodyRead` | 1 MiB (1 << 20) |
| DingTalk | `dingtalkMaxBodyRead` | 1 MiB (1 << 20) |

这些限制用于读取**响应体**而非请求体，防止下游服务的响应过大。

---

## 事件总线集成

### 事件类型定义 (`common/events/bus.go:15-22`)

```go
const (
    EventPROpened   EventType = "pr_opened"
    EventPRClosed   EventType = "pr_closed"
    EventPRMerged   EventType = "pr_merged"
    EventPRApproved EventType = "pr_approved"
    EventPRLabeled  EventType = "pr_labeled"
    EventPRReopened EventType = "pr_reopened"
    EventPRComment  EventType = "pr_comment"
)
```

### Webhook 事件 -> 事件总线 -> 通知系统

```mermaid
sequenceDiagram
    participant PL as Platform (GitHub/GitLab/...)
    participant WH as WebhookHandler
    participant PARSE as parseWebhookEvent
    participant EB as EventBus
    participant C as Event Consumer
    participant NOT as SendNotification

    PL->>WH: POST webhook payload
    WH->>WH: 验证 + 去重
    WH->>PARSE: 解析事件
    PARSE-->>WH: eventType + PRRecord

    alt 有事件类型
        WH->>EB: PublishPR(event, repo, plat, pr)
        EB->>C: PR 事件到达
        C->>NOT: 发送通知
    else 无事件类型
        WH->>WH: 记录 "no actionable event"
    end
```

### 各平台 -> 事件类型映射汇总

| 平台 | 平台事件 | 系统事件类型 |
|------|---------|-------------|
| GitHub | `pull_request opend` | `pr_opened` |
| GitHub | `pull_request closed` (not merged) | `pr_closed` |
| GitHub | `pull_request closed` (merged) | `pr_merged` |
| GitHub | `pull_request reopened` | `pr_reopened` |
| GitHub | `pull_request labeled` | `pr_labeled` |
| GitHub | `pull_request_review approved` | `pr_approved` |
| GitHub | `issue_comment created` (on PR) | `pr_comment` |
| GitLab | Merge Request Hook state=opened | `pr_opened` |
| GitLab | Merge Request Hook state=reopened | `pr_reopened` |
| GitLab | Merge Request Hook state=closed | `pr_closed` |
| GitLab | Merge Request Hook state=merged | `pr_merged` |
| GitLab | Note Hook on MergeRequest | `pr_comment` |
| Gitea/Forgejo/Codeberg | pull_request action=opened | `pr_opened` |
| Gitea/Forgejo/Codeberg | pull_request action=closed | `pr_closed` / `pr_merged` |
| Gitea/Forgejo/Codeberg | pull_request action=reopened | `pr_reopened` |
| Gitea/Forgejo/Codeberg | pull_request action=labeled | `pr_labeled` |
| Gitea/Forgejo/Codeberg | pull_request action=approved | `pr_approved` |
| Gitea/Forgejo/Codeberg | issue_comment created (on PR) | `pr_comment` |
| Bitbucket | pullrequest:comment_created | `pr_comment` |
| Gerrit | patchset-created | `pr_opened` |
| Gerrit | change-merged | `pr_merged` |
| Gerrit | change-abandoned | `pr_closed` |
| Gerrit | change-restored | `pr_reopened` |
| Gerrit | comment-added (with text) | `pr_comment` |
