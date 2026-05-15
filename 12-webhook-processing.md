# Webhook 处理管道

## 入口

`POST /webhook/:repo_group/:platform`

定义于 `daemon/handlers/webhook/webhook.go:63-157` → `WebhookHandler(c *gin.Context)`

支持的 platform 值: `github`, `gitlab`, `gitea`, `forgejo`, `codeberg`, `bitbucket`, `gerrit`

---

## 完整处理流程

```mermaid
flowchart TD
    A[POST /webhook/:repo_group/:platform] --> B{验证平台}
    B -->|不支持| C[400 unsupported platform]
    B -->|有效| D[解析 repo_group]
    D -->|不存在| E[404 repo group not found]
    D -->|存在| F[获取 PlatformClient]
    F -->|nil| G[400 unsupported]
    F -->|有 client| H[1MB 请求体限制]
    H --> I[读取 body]
    I -->|超限| J[400 body too large]
    I -->|成功| K[签名验证]
    K -->|失败| L[401 invalid signature]
    K -->|通过| M[提取 delivery ID]
    M --> N{去重检查}
    N -->|重复| O[200 duplicate]
    N -->|新事件| P[标记已处理]
    P --> Q[生成 webhookID + 存储 retry]
    Q --> R[ProcessWebhook]
    R -->|解析失败| S[FailCount++ 指数退避]
    R -->|解析成功, 无事件| T[删除 retry, 200 no action]
    R -->|有事件| U[发布事件 + 更新健康]
    U --> V[删除 retry, 200 success]
    S --> W{重试 Worker}
    W -->|≤10次| X[指数退避重试]
    W -->|>10次| Y[永久失败通知]
```

### 步骤详解

1. **验证平台**: `webhook.go:67-74` — 检查 platform 参数是否在允许集合中
2. **解析仓库组**: `webhook.go:76-86` — 从 `config.Current()` 获取配置, 按名称查找 `RepoGroup`
3. **获取客户端**: `webhook.go:88-93` — 从 `webhookClients` map 中获取对应平台的 `PlatformClient`
4. **1MB 限制**: `webhook.go:95` — `http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)`
5. **签名验证**: `webhook.go:103-106` — 调用 `verifyWebhookSignature()`
6. **去重**: `webhook.go:110-118` — 锁定 `dedupMu`, 检查 `isDuplicateWebhook()`, 标记 `markWebhookProcessed()`
7. **存储重试**: `webhook.go:120-133` — 创建 `WebhookRetry` 记录存入 DB
8. **ProcessWebhook**: `webhook.go:135` — 调用 `ProcessWebhook(platform, repoGroup, body)`
   - 内部调用 `parseWebhookEvent()` 按平台分发解析 (`webhook.go:210-224`)
   - 成功且 `eventType != ""` 时调用 `events.PublishPR()` 发布事件 (`webhook.go:166-173`)
9. **更新健康**: `webhook.go:155` — `db.PutWebhookHealth(repoGroup, platform, time.Now())`

### ProcessWebhook 函数 (`webhook.go:160-175`)

```go
func ProcessWebhook(platform, repoGroup string, body []byte) (eventType string, pr *models.PRRecord, err error)
```

被 Webhook 入口和重试 Worker 共同使用。

---

## 各平台事件解析

### GitHub (`daemon/handlers/webhook/github.go`)

使用单次 JSON unmarshal 先检测事件类型, 再按类型分发:

| 检测条件 | 事件类型 | 说明 |
|---------|---------|------|
| `action == "opened"` | `pr_opened` | `pull_request` 事件 |
| `action == "closed"` + `merged == false` | `pr_closed` | |
| `action == "closed"` + `merged == true` | `pr_merged` | |
| `action == "reopened"` | `pr_reopened` | |
| `action == "labeled"` | `pr_labeled` | |
| `action == "approved"` | `pr_approved` | |
| `review.state == "approved"` | `pr_approved` | `pull_request_review` 事件 |
| `action == "created"` + `comment.body != ""` + `issue.pull_request != nil` | `pr_comment` | `issue_comment` 事件 |

**注意**: GitHub 使用 `pull_request` 和 `pull_request_review` 两种不同的事件类型, 解析器同时处理。

### GitLab (`daemon/handlers/webhook/gitlab.go`)

先检查 `object_kind` 区分事件大类:

| `object_kind` | 子条件 | 事件类型 |
|--------------|--------|---------|
| `merge_request` | `state == "opened"` | `pr_opened` |
| | `state == "reopened"` | `pr_reopened` |
| | `state == "closed"` | `pr_closed` |
| | `state == "merged"` | `pr_merged` |
| `note` | `noteable_type == "MergeRequest"` + `action == "create"` | `pr_comment` |

WIP/Draft 检测: 通过标题前缀 `WIP:`, `wip:`, `Draft:`, `draft:` (`gitlab.go:47-54`)。

### Gitea / Forgejo / Codeberg (`daemon/handlers/webhook/gitea.go`)

先检查是否有 `comment.body` + `issue.pull_request`, 区分评论事件和 PR 事件:

| 检测 | 子条件 | 事件类型 |
|------|--------|---------|
| `action == "opened"` | | `pr_opened` |
| `action == "closed"` + `merged == false` | | `pr_closed` |
| `action == "closed"` + `merged == true` | | `pr_merged` |
| `action == "reopened"` | | `pr_reopened` |
| `action == "labeled"` | | `pr_labeled` |
| `action == "approved"` | | `pr_approved` |
| `comment.body != ""` + `issue.pull_request != nil` | `action == "created"` | `pr_comment` |

### Bitbucket (`daemon/handlers/webhook/bitbucket.go`)

仅支持 `comment_created` 事件:

| 检测条件 | 事件类型 |
|---------|---------|
| `comment.content.raw != ""` + `pullrequest.id != 0` | `pr_comment` |

仅解析 `comment` 事件, 其他 Bitbucket webhook 事件被忽略。

### Gerrit (`daemon/handlers/webhook/gerrit.go`)

Gerrit 使用事件类型 (`type` 字段):

| `type` | 事件类型 |
|--------|---------|
| `patchset-created` | `pr_opened` |
| `change-merged` | `pr_merged` |
| `change-abandoned` | `pr_closed` |
| `change-restored` | `pr_reopened` |
| `comment-added` (有 `comment` 内容) | `pr_comment` |

Gerrit webhook 由 `gerrit-events-processor` 或 `gerrit-trigger` 插件发送。

---

## 签名验证

`verifyWebhookSignature` 函数 (`webhook.go:177-208`) 按平台提取签名头并委派给 `PlatformClient.VerifyWebhookSignature`:

| 平台 | 签名头 | 签名算法 | 客户端实现位置 |
|------|--------|---------|--------------|
| GitHub | `X-Hub-Signature-256` (优先) / `X-Hub-Signature` (备选) | HMAC-SHA256 / HMAC-SHA1 | `github.go:366-386` |
| GitLab | `X-Gitlab-Token` | HMAC-SHA256 (直接比较或 prefix 解析) | `gitlab.go:455-473` |
| Gitea | `X-Gitea-Signature` | HMAC-SHA256 | `gitea.go:417-427` |
| Forgejo/Codeberg | `X-Gitea-Signature` (优先) / `X-Forgejo-Signature` (备选) | HMAC-SHA256 | 复用 Gitea |
| Bitbucket | `X-Hub-Signature` | HMAC-SHA256 (sha256= 前缀) | `bitbucket.go:390-398` |
| Gerrit | `X-Gerrit-Signature` | HMAC 直接比较 | `gerrit.go:350-356` |

### 各平台签名算法细节

**GitHub** (`github.go:366-386`):
- 优先 `sha256=` 前缀 → HMAC-SHA256
- 后备 `sha1=` 前缀 → HMAC-SHA1 (向后兼容)
- Secret 为空或签名头为空时返回 `false`

**GitLab** (`gitlab.go:455-473`):
- 先直接比较 `hmac.Equal([]byte(signature), []byte(secret))` (X-Gitlab-Token 直接对比)
- 再尝试 `sha256=` 前缀的 HMAC-SHA256 验证

**Gerrit** (`gerrit.go:350-356`):
- Secret 为空时打印 warning 并拒绝所有
- 直接 `hmac.Equal([]byte(signature), []byte(secret))`

**Forgejo/Codeberg** (`webhook.go:194-199`):
- 优先 `X-Gitea-Signature`, 无则尝试 `X-Forgejo-Signature`
- 签名算法同 Gitea

---

## 去重

使用 DB bucket `webhook_dedup` (`common/db/buckets.go:35`)。

### delivery ID 提取 (`webhook.go:29-43`)

| 平台 | Header | 示例 |
|------|--------|------|
| GitHub | `X-GitHub-Delivery` | `abc123-...` |
| GitLab | `X-Gitlab-Event-ID` | `evt-...` |
| Gitea/Forgejo/Codeberg | `X-Gitea-Delivery` | `...` |
| Bitbucket | `X-Request-UUID` | `...` |
| Gerrit | `X-Gerrit-Event-ID` | `...` |

### 去重流程
1. `isDuplicateWebhook(deliveryID)`: 在 `webhook_dedup` bucket 中查询, 存在即重复 (`webhook.go:45-54`)
2. `markWebhookProcessed(deliveryID)`: 存储当前时间 `time.RFC3339` 为 value (`webhook.go:56-61`)
3. 使用 `dedupMu sync.Mutex` 保护竞争条件 (`webhook.go:110-118`)
4. `deliveryID == ""` 时不做去重 (通过 `deliveryID` 空值检查)

---

## 重试 Worker

启动于 `StartWebhookRetryWorker()` (`daemon/handlers/webhook/retry.go:53-108`):

### 调度
- 使用 `time.NewTicker(1 * time.Minute)` 每分钟扫描一次
- 查询 `db.GetDueWebhookRetries(time.Now())` 获取到期重试记录
- 通过 channel 机制支持优雅关闭 (`retryWorkerStop`)

### 指数退避

```go
backoff := time.Duration(1<<uint(min(retry.FailCount, 10))) * time.Second
if backoff > time.Hour {
    backoff = time.Hour
}
```

| 失败次数 | 退避时间 |
|---------|---------|
| 1 | 2s |
| 2 | 4s |
| 3 | 8s |
| 4 | 16s |
| 5 | 32s |
| 6 | 64s |
| 7 | 128s |
| 8 | 256s |
| 9 | 512s |
| 10 | 1024s (上限 1h) |

### 上限 (`retry.go:91-96`)
- 达到 10 次时: 删除 retry 记录, 调用 `notifyWebhookPermanentFailure()` 发送永久失败通知
- 通知格式: 标题 `⚠️ Webhook Permanent Failure`, 正文包含 repo group、platform、webhook ID、last error、failed at

### 启动顺序
1. `StopWebhookRetryWorker()`: 停止旧的 worker (如有)
2. `cleanupLegacyWebhookRetries()`: 清理没有 `DeliveryID` 的旧记录 (`retry.go:39-51`)
3. 启动 goroutine 开始轮询

---

## 健康检查

`GET /api/v1/webhooks/health` (`daemon/handlers/webhook/health.go:29-90`)

### 响应格式

```json
{
  "entries": [
    {
      "repo_group": "mygroup",
      "platform": "github",
      "last_seen": "2025-01-01T12:00:00Z",
      "healthy": true,
      "message": "Last webhook received 2m ago"
    }
  ],
  "overall": "healthy",
  "check_interval": "5m0s"
}
```

### 健康判定

| 条件 | 结果 | 消息 |
|------|------|------|
| 无任何 webhook 记录 | unhealthy | "No webhook received yet" |
| 最后一次接收时间 ≤ threshold | healthy | "Last webhook received {duration} ago" |
| 最后一次接收时间 > threshold | unhealthy | "No webhook received for {duration} (threshold: {threshold})" |

### 阈值配置
- 使用 `cfg.Events.HealthCheckThreshold` (默认 `"5m"`)
- 如果未配置, 使用 `PollingInterval * 2` 作为后备
- 按 `repo_group:platform` 组合分别检查

### 总体状态
- 所有 entry 健康 → `"healthy"`
- 任一 entry 不健康 → `"degraded"`

`collectPlatforms()` 收集每个 repo group 的所有已配置平台 (`health.go:92-116`), 与 `common/platforms/helpers.go` 中的 `GroupPlatforms` 逻辑一致。

### 自动降级
健康检查本身不执行降级操作, 但系统可以根据 webhook 健康状态自动切换到轮询模式 (由事件调度器在外部判断)。
