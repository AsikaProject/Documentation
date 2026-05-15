# 存储系统

## Storage 接口

位置: `common/db/db.go`

定义两个数据库后端的统一操作接口，共 **61 个方法**，按功能分组如下：

### KV 基础操作（5 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `Put` | `(bucket, key string, value []byte) error` | 写入 key-value |
| `Get` | `(bucket, key string) ([]byte, error)` | 读取 value |
| `Delete` | `(bucket, key string) error` | 删除 key |
| `ForEach` | `(bucket string, fn func(key, value []byte) error) error` | 遍历 bucket 全部条目 |
| `BucketForEachPrefix` | `(bucket, prefix string, fn func(key, value []byte) error) error` | 按前缀遍历单个 bucket |

### 索引遍历（1 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `ForEachPrefix` | `(indexBucket, targetBucket, prefix string, fn) error` | 在索引 bucket 中按前缀遍历，通过索引 value 指向目标 bucket |

### PR 索引操作（2 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutPRWithIndex` | `(key string, value []byte, prID, repoGroup string, prNumber int) error` | 写入 PR 并自动维护 `pr_index_by_id` 和 `pr_index_by_rg_num` 索引 |
| `GetPRByIndex` | `(prID, repoGroup string, prNumber int) ([]byte, error)` | 通过 UUID 或 repoGroup+prNumber 检索，含 fallback 全表扫描 |

### Webhook 操作（4 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutWebhookRetry` | `(retry *WebhookRetry) error` | 写入重试记录 |
| `GetWebhookRetry` | `(id string) (*WebhookRetry, error)` | 读取重试记录 |
| `DeleteWebhookRetry` | `(id string) error` | 删除重试记录 |
| `GetDueWebhookRetries` | `(now time.Time) ([]*WebhookRetry, error)` | 查询到期重试 |
| `PutWebhookDedup` | `(deliveryID string, ts []byte) error` | 写入去重标记 |
| `GetWebhookDedup` | `(deliveryID string) ([]byte, error)` | 查询去重标记 |

### 配置快照（3 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutConfigSnapshot` | `(version int, data []byte) error` | 保存配置快照 |
| `GetConfigSnapshot` | `(version int) ([]byte, error)` | 读取配置快照 |
| `ListConfigSnapshots` | `(limit int) ([]ConfigSnapshotEntry, error)` | 列出最新 N 个快照 |

### 审计日志（2 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `AppendAuditLog` | `(level, message string, ctx map[string]interface{}) error` | 简单日志追加 |
| `AppendAuditLogEx` | `(entry AuditLog) error` | 带多维索引的结构化日志追加 |

### API Key 操作（4 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutAPIKey` | `(key *APIKey) error` | 创建/更新 API Key |
| `GetAPIKey` | `(id string) (*APIKey, error)` | 读取 API Key |
| `DeleteAPIKey` | `(id string) error` | 删除 API Key |
| `ListAPIKeys` | `() ([]*APIKey, error)` | 列举全部 |

### Spam 操作（3 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutSpamAuthor` | `(author *SpamAuthor) error` | 记录/更新垃圾作者 |
| `GetSpamAuthor` | `(author, platform string) (*SpamAuthor, error)` | 查询垃圾作者 |
| `ListSpamAuthors` | `() ([]*SpamAuthor, error)` | 列举全部 |

### Webhook 健康检查（3 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutWebhookHealth` | `(repoGroup, platform string, ts time.Time) error` | 记录健康时间戳 |
| `GetWebhookHealth` | `(repoGroup, platform string) (time.Time, error)` | 查询健康时间戳 |
| `ListWebhookHealth` | `() (map[string]time.Time, error)` | 列举全部 |

### 报告历史（2 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutReportHistory` | `(id string, data []byte) error` | 保存报告 |
| `ListReportHistory` | `(limit int) ([]ReportHistoryEntry, error)` | 列出最近报告 |

### 通知（5 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutNotificationPrefs` | `(username string, data []byte) error` | 保存用户通知偏好 |
| `GetNotificationPrefs` | `(username string) ([]byte, error)` | 读取通知偏好 |
| `ListNotificationPrefs` | `(usernames []string) ([]NotificationPreferences, error)` | 批量查询 |
| `PutNotificationDedup` | `(key string, data []byte) error` | 写入去重标记 |
| `GetNotificationDedup` | `(key string) ([]byte, error)` | 查询去重 |
| `DeleteNotificationDedup` | `(key string) error` | 删除去重标记 |

### 空间操作（10 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutTeamSpace` | `(space *TeamSpace) error` | 创建/更新团队空间 |
| `GetTeamSpace` | `(name string) (*TeamSpace, error)` | 查询空间 |
| `ListTeamSpaces` | `() ([]*TeamSpace, error)` | 列举全部 |
| `DeleteTeamSpace` | `(name string) error` | 删除空间 |
| `PutSpaceMember` | `(spaceName, username, role string) error` | 添加成员 |
| `RemoveSpaceMember` | `(spaceName, username string) error` | 移除成员 |
| `GetSpaceMembers` | `(spaceName string) ([]SpaceMember, error)` | 列出成员 |
| `GetUserSpaces` | `(username string) ([]string, error)` | 查询用户所属空间 |
| `PutSpaceSetting` | `(spaceName, key string, value []byte) error` | 空间配置覆盖 |
| `GetSpaceSetting` | `(spaceName, key string) ([]byte, error)` | 读取空间配置 |

### Issue-PR 链接（3 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutIssuePRLink` | `(link *IssuePRLink) error` | 创建 Issue↔PR 链接（双向写） |
| `GetIssuePRLinksByIssue` | `(issueID string) ([]*IssuePRLink, error)` | 查询某 Issue 的 PR |
| `GetIssuePRLinksByPR` | `(prID string) ([]*IssuePRLink, error)` | 查询某 PR 的 Issue |

### PR 依赖（3 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutPRDependency` | `(dep *PRDependency) error` | 创建依赖（双向写） |
| `GetPRDependenciesByPR` | `(prID string) ([]*PRDependency, error)` | 查询某 PR 依赖 |
| `GetPRDependentsByPR` | `(prID string) ([]*PRDependency, error)` | 查询被依赖者 |

### PR 模板（2 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutPRTemplate` | `(tpl *PRTemplate) error` | 保存模板 |
| `GetPRTemplate` | `(repoGroup, platform string) (*PRTemplate, error)` | 读取模板 |

### PR Stack（4 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutPRStack` | `(stack *PRStack) error` | 创建/更新 PR 栈 |
| `GetPRStack` | `(id string) (*PRStack, error)` | 读取 PR 栈 |
| `ListPRStacks` | `() ([]*PRStack, error)` | 列举全部 |
| `DeletePRStack` | `(id string) error` | 删除 PR 栈 |

### 杂项（2 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `Close` | `() error` | 关闭数据库连接 |
| `Ping` | `() error` | 健康检查 |

---

## bbolt 实现

位置: `common/db/bbolt_core.go`（共 499 行）

### 结构

```go
type bboltStorage struct {
    db *bbolt.DB
}
```

通过 `go.etcd.io/bbolt` 嵌入，单文件持久化。所有写操作通过 `db.Update` 串行化，读操作通过 `db.View` 并行。

### 初始化流程

`newBboltStorage(dbPath)`:

1. `bbolt.Open(dbPath, 0600, &bbolt.Options{Timeout: 30s})` 打开数据库文件
2. 在 `db.Update` 事务中批量 `CreateBucketIfNotExists` 全部 bucket（见下）
3. 返回 `*bboltStorage` 实例

初始化创建的 bucket 列表（31 个）：

```go
BucketConfig, BucketRepos, BucketPRs, BucketLogs, BucketQueueItems,
BucketUsers, BucketSyncHistory, BucketPRIndexByID, BucketPRIndexByRG,
BucketWebhookRetries, BucketConfigHistory, BucketAPIKeys, BucketSpamAuthors,
BucketWebhookHealth, BucketReportHistory, BucketNotificationPrefs,
BucketNotificationDedup, BucketTeamSpaces, BucketSpaceMembers,
BucketSpaceSettings, BucketIssuePRLinks, BucketIssuePRLinksByPR,
BucketPRDependencies, BucketPRDependents, BucketPRTemplates,
BucketSerialQueue, BucketCrossSpaceDeps, BucketEscalationRules,
BucketPRStacks, BucketAuditLogIndex, BucketWebhookDedup
```

### 读写模式

| 操作 | 事务类型 | 并发 |
|------|----------|------|
| `Put`, `Delete`, `PutPRWithIndex` 等写操作 | `db.Update` | **串行**（全局写锁） |
| `Get`, `ForEach`, `GetPRByIndex` 等纯读操作 | `db.View` | **并行**（共享读锁） |

### 索引查找

**PutPRWithIndex** 写 PR 时同时写入两个索引:

1. `pr_index_by_id` → key=`{prID}`, value=`{prs bucket key}`
2. `pr_index_by_rg_num` → key=`{repoGroup}:{prNumber}`, value=`{prs bucket key}`

**GetPRByIndex** 检索顺序:
1. 优先按 `prID` 查 `pr_index_by_id`
2. 若无结果则按 `repoGroup:prNumber` 查 `pr_index_by_rg_num`
3. 若都无结果且 prID 不为空，fallback 全表扫描 `prs` bucket（O(n)），找到后回写索引

### 审计日志多维索引

**AppendAuditLogEx** 生成 key: `{nanosecondTimestamp}_{randomHex}`（4 字节随机避免碰撞）

写入日志后在 `audit_log_index` bucket 同时写入最多 5 个索引条目:

| 索引 key 格式 | 条件 |
|---------------|------|
| `actor:{actor}:{logKey}` | `entry.Actor != ""` |
| `repo_group:{rg}:{logKey}` | `entry.RepoGroup != ""` |
| `action:{action}:{logKey}` | `entry.Action != ""` |
| `category:{cat}:{logKey}` | `entry.Category != ""` |
| `pr:{rg}:{prNumber}:{logKey}` | `entry.RepoGroup != "" && entry.PRNumber > 0` |

---

## MongoDB 实现

位置: `common/db/mongo_core.go`（共 580 行）

### 结构

```go
type mongoStorage struct {
    client *mongo.Client
    db     *mongo.Database
}
```

### 初始化流程

`NewMongoStorage(ctx, connStr, dbName)`:

1. `mongo.Connect(options.Client().ApplyURI(connStr))` 连接 MongoDB
2. `client.Ping(ctx)` 验证连通性
3. `s.ensureIndexes(ctx)` 创建原生索引
4. 返回 `*mongoStorage` 实例

### 原生索引列表

| 集合 | 索引字段 | 唯一 | 名称 |
|------|----------|------|------|
| `prs` | `{id: 1}` | 是 | `idx_pr_id` |
| `prs` | `{repo_group: 1, pr_number: 1}` | 是 | `idx_pr_rg_num` |
| `users` | `{username: 1}` | 是 | `idx_user_name` |
| `api_keys` | `{id: 1}` | 是 | `idx_apikey_id` |
| `webhook_retries` | `{next_retry: 1}` | 否 | `idx_retry_next` |
| `webhook_dedup` | `{_id: 1}` | 是 | `idx_wh_dedup_id` |
| `issue_pr_links` | `{pr_id: 1}` | 否 | `idx_ipl_pr_id` |
| `pr_dependencies` | `{depends_on_pr_id: 1}` | 否 | `idx_pr_dep_on` |

### Context 超时策略

| 操作类型 | 超时 |
|----------|------|
| 点查（Get/Put/Delete） | 10s |
| 遍历（ForEach/ForEachPrefix） | 60s |
| Ping | 5s |
| Close | 10s |

### MongoDB 特殊处理

- **Put**: 尝试用 `bson.UnmarshalExtJSON` 解析 value，失败则包装为 `{_id, data}` 结构。通过 `ReplaceOne` with `Upsert(true)` 实现幂等写入。
- **Get**: 返回 `bson.MarshalExtJSON` 格式的扩展 JSON。
- **前缀遍历**: 用 MongoDB `$regex` 实现前缀匹配。
- **索引遍历 (ForEachPrefix)**: 读出索引文档中的 `target` 字段，再查询目标集合。

---

## Bucket 完整列表

共 **31 个 bucket**（定义在 `common/db/buckets.go`）：

| 序号 | Bucket 名称 | Key 格式 | Value 类型 | 说明 |
|------|-------------|----------|------------|------|
| 1 | `config` | `{key}` | JSON (Config value) | 全局配置键值，含 `__migration_version__`、`__config_version__`、label rules |
| 2 | `repos` | `{key}` | JSON | 仓库记录（仅跨引擎迁移时使用） |
| 3 | `prs` | `{repoGroup}#{prID}` | PRRecord (JSON) | PR 主数据 |
| 4 | `logs` | `{nanosecondTimestamp}_{randomHex}` | AuditLog (JSON) | 审计日志，含 Before/After diff |
| 5 | `queue_items` | `{repoGroup}#{prID}` | QueueItem (JSON) | 合并队列 |
| 6 | `users` | `{username}` | User (JSON) | 用户账户 |
| 7 | `sync_history` | `{syncRecordID}` | SyncRecord (JSON) | 同步历史 |
| 8 | `pr_index_by_id` | `{prID}` | → `prs` bucket key | PR 索引（按 UUID） |
| 9 | `pr_index_by_rg_num` | `{repoGroup}:{prNumber}` | → `prs` bucket key | PR 索引（按仓库组+编号） |
| 10 | `webhook_retries` | `{retryID}` | WebhookRetry (JSON) | Webhook 退避重试 |
| 11 | `config_history` | `{zeroPadded6DigitVersion}` | ConfigSnapshot (JSON) | 配置版本历史，最多 20 个 |
| 12 | `api_keys` | `{keyID}` | APIKey (JSON) | API 密钥 |
| 13 | `spam_authors` | `{author}:{platform}` | SpamAuthor (JSON) | 垃圾 PR 作者跟踪 |
| 14 | `webhook_health` | `{repoGroup}:{platform}` | RFC3339 timestamp | 最后成功 webhook 时间 |
| 15 | `report_history` | `{nanosecondTimestamp}` | ReportHistoryEntry (JSON) | 生成报告缓存 |
| 16 | `notification_prefs` | `{username}` | NotificationPreferences (JSON) | 用户通知偏好 |
| 17 | `notification_dedup` | `{eventType}:{prID}:{notifierType}` | RFC3339 timestamp | 通知去重（5 分钟 TTL）；digest 缓冲期 key=`{prID}:{notifierType}` |
| 18 | `team_spaces` | `{spaceName}` | TeamSpace (JSON) | 团队空间 |
| 19 | `space_members` | `{spaceName}:{username}` | SpaceMember (JSON) | 空间成员 |
| 20 | `space_settings` | `{spaceName}:{key}` | JSON | 空间级配置覆盖 |
| 21 | `issue_pr_links` | `{issueID}:{prID}` | IssuePRLink (JSON) | Issue↔PR 正向链接 |
| 22 | `issue_pr_links_by_pr` | `{prID}:{issueID}` | IssuePRLink (JSON) | Issue↔PR 反向链接 |
| 23 | `pr_dependencies` | `{prID}:{dependsOnPRID}` | PRDependency (JSON) | PR 依赖正向 |
| 24 | `pr_dependents` | `{dependsOnPRID}:{prID}` | PRDependency (JSON) | PR 依赖反向 |
| 25 | `pr_templates` | `{repoGroup}:{platform}` | PRTemplate (JSON) | PR 模板 |
| 26 | `serial_queue` | `{repoGroup}#{prID}` | QueueItem (JSON) | 串行验证队列，含 ValidationStatus |
| 27 | `cross_space_deps` | `{sourcePRID}:{targetPRID}` | CrossSpaceDep (JSON) | 跨空间依赖 |
| 28 | `escalation_rules` | `{prID}` 或 `"default"` | Escalation state (JSON) | 升级规则状态 |
| 29 | `pr_stacks` | `{stackID}` | PRStack (JSON) | PR 链跟踪 |
| 30 | `audit_log_index` | `actor:{actor}:{logKey}` / `repo_group:{rg}:{logKey}` / `action:{action}:{logKey}` / `category:{cat}:{logKey}` / `pr:{rg}:{prNumber}:{logKey}` | 索引指向 logs | 审计日志多维索引 |
| 31 | `webhook_dedup` | `{deliveryID}` | RFC3339 timestamp | Webhook 去重 |

---

## 性能优化

### 索引 O(1) 查找

`pr_index_by_id` 和 `pr_index_by_rg_num` 两个索引 bucket 将 PR 查找从 O(n) 降为 O(1)：
- `PutPRWithIndex` 写入 PR 时同步维护索引
- `GetPRByIndex` 支持双键查询，含自动回写 fallback 索引

### 前缀遍历

`BucketForEachPrefix` 利用 bbolt `Cursor.Seek` 实现前缀扫描，只遍历相关范围：
- 队列按 `{repoGroup}#` 前缀遍历，只扫描特定仓库组
- Issue/PR 链接和依赖按 `{id}:` 前缀遍历

### Writer Actor 串行化

`consumer/writer.go` 实现单 Writer Actor，通过带缓冲 channel（buffer=256）串行化所有 bbolt 写操作，消除写竞争。

### MongoDB 原生索引

8 个原生 MongoDB 索引（含 5 个唯一索引）保障查询性能：
- `prs` 集合有 `id` 和 `(repo_group, pr_number)` 双重唯一索引
- `webhook_retries.next_retry` 非唯一索引加速到期查询
- `issue_pr_links.pr_id` 和 `pr_dependencies.depends_on_pr_id` 加速关联查询

---

## Schema 迁移

位置: `common/db/bbolt_migrate.go`

迁移版本通过 `config` bucket 中的 `__migration_version__` key 跟踪（初始值 `"0"`）。

### v1 — 迁移跟踪初始化

在 `config` bucket 中写入 `__migration_version__ = "0"`，建立版本跟踪。

### v2 — SpamFlag 默认值

遍历 `prs` bucket 所有 PR，对 `State == "spam"` 且 `SpamFlag == false` 的记录，将 `SpamFlag` 设为 `true`。

### 迁移执行流程

```go
runMigrations() {
    currentVersion = getCurrentVersion(tx) // 从 config bucket 读取
    for m := migrationRegistry[currentVersion+1...] {
        db.Update(m.Apply)
        db.Update(setVersion) // 更新版本号
    }
}
```

### 启动时数据迁移

除 schema 迁移外还有三类数据迁移（在 `RunMigrations` 后执行）:
1. Repo group 重新索引
2. PR 状态修正
3. 平台间实时状态同步

---

## 配置版本管理

### 快照存储

- 每次配置更新时通过 `PutConfigSnapshot` 写入 `config_history` bucket
- Key 格式: `{zeroPadded6DigitVersion}`（如 `000001`、`000002`）
- 自动清理: 保留最新 20 个快照

### 回滚

通过 `POST /api/v1/config/rollback` 触发，从 `config_history` 读取指定版本恢复。

### 自动回滚（60 秒）

`PUT /api/v1/config` 更新后启动 60 秒健康检查定时器：
1. 验证 DB 连通性（Ping）
2. 验证 Notifier 健康
3. 若任一检查失败，自动恢复到上一个配置快照

```mermaid
sequenceDiagram
    participant Client
    participant API
    participant DB
    participant Notifier

    Client->>API: PUT /api/v1/config
    API->>DB: 保存配置快照
    API->>Client: 200 OK
    Note over API: 启动 60s 健康检查
    API->>DB: Ping
    API->>Notifier: 健康检查
    alt 任一失败
        API->>DB: 读取上一快照
        API->>DB: 恢复配置
        API-->>Client: (异步) 回滚通知
    else 全部通过
        Note over API: 配置生效
    end
```

---

## 跨引擎迁移

位置: `common/db/mongo_migrate.go`

### MigrateBboltToMongo

```go
func MigrateBboltToMongo(ctx, bboltPath, mongoConnStr, mongoDBName) error
```

1. 打开 bbolt 源库
2. 连接 MongoDB 目标库
3. 遍历可迁移 bucket（21 个，排除 `pr_index_by_id` 和 `pr_index_by_rg_num` 两个保护 bucket）
4. 逐 key 写入 MongoDB（通过 `mongoStorage.Put`）

### MigrateMongoToBbolt

```go
func MigrateMongoToBbolt(ctx, mongoConnStr, mongoDBName, bboltPath) error
```

1. 连接 MongoDB 源库
2. 打开 bbolt 目标库
3. 遍历可迁移 bucket（15 个）
4. 逐 key 写入 bbolt

### 迁移 bucket 对比

| 方向 | 源 | 目标 | bucket 数 |
|------|----|------|-----------|
| Bbolt→Mongo | bbolt | MongoDB | 21（排除 `pr_index_by_id`, `pr_index_by_rg_num`） |
| Mongo→Bbolt | MongoDB | bbolt | 15 |

### 保护 bucket

`pr_index_by_id` 和 `pr_index_by_rg_num` 在 Bbolt→Mongo 迁移中被跳过，因为这些索引由 `PutPRWithIndex` 在写入时自动维护，迁移时会重建。

```mermaid
flowchart LR
    subgraph Bbolt
        B1[prs]
        B2[其他数据 bucket]
        B3[pr_index_*<br/>只读跳过]
    end
    subgraph Mongo
        M1[prs]
        M2[其他数据 bucket]
    end

    B1 -->|逐 key 写入| M1
    B2 -->|逐 key 写入| M2
    B3 -.->|跳过| M2
```

---

## bbolt 备份

位置: `common/db/bbolt_migrate.go`

```go
func BackupToFile(dest string) error
```

- 仅支持 bbolt 引擎
- 在 `db.View` 事务中通过 `tx.CopyFile(dest, 0600)` 创建一致性快照备份
- 备份时不会阻塞并发读操作
