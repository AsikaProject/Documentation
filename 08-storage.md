# 存储系统

Asika 的存储层采用可插拔设计，通过统一的 `Storage` 接口抽象底层引擎差异。当前支持 **bbolt**（嵌入式 KV 存储，默认）和 **MongoDB**（文档数据库）两种后端。跨引擎迁移函数 `MigrateBboltToMongo` / `MigrateMongoToBbolt` 支持运行时无缝切换。

所有存储代码位于 `common/db/` 包中，通过 `db.Init()` 或 `db.InitWithStorage()` 在应用启动时初始化。

---

## 1. Storage 接口

位置：`common/db/db.go`

接口定义了 **77 个方法**（含 Close/Ping），分为以下功能组：

### 1.1 基础 KV 操作（5 个）

| 方法 | 签名 | 拓扑 | bbolt 映射 | MongoDB 映射 |
|------|------|------|-----------|-------------|
| `Put` | `(bucket, key string, value []byte) error` | 写入 | `db.Update → b.Put` | `ReplaceOne with Upsert` |
| `Get` | `(bucket, key string) ([]byte, error)` | 读取 | `db.View → b.Get` | `FindOne by _id` |
| `Delete` | `(bucket, key string) error` | 删除 | `db.Update → b.Delete` | `DeleteOne by _id` |
| `ForEach` | `(bucket string, fn func(key, value []byte) error) error` | 全表遍历 | `db.View → b.ForEach` | `Find({})` cursor |
| `BucketForEachPrefix` | `(bucket, prefix string, fn func(key, value []byte) error) error` | 前缀遍历 | `Cursor.Seek` | `$regex` 查询 |

这五个方法构成了存储层的基石，所有高级操作最终都建立在这五个原语之上。

### 1.2 索引遍历（1 个）

`ForEachPrefix(indexBucket, targetBucket, prefix, fn)` 是一个两阶段遍历操作：先在索引 bucket 中按 `prefix` 查找，取每个索引条目的 value 作为目标 key，再从目标 bucket 中读取完整数据。这个模式在日志多维索引查询中被大量使用。

### 1.3 PR 索引操作（2 个）

| 方法 | 签名 | 说明 |
|------|------|------|
| `PutPRWithIndex` | `(key, value, prID, repoGroup, prNumber)` | 写入 PR 主记录 + 同步维护双索引 |
| `GetPRByIndex` | `(prID, repoGroup, prNumber) → ([]byte, error)` | 双键检索 + fallback 全表扫描修复 |

`PutPRWithIndex` 在 bbolt 和 MongoDB 中的行为一致：先写入 `prs` bucket/collection，然后分别向 `pr_index_by_id` 和 `pr_index_by_rg_num` 写入索引条目。

### 1.4 Webhook 操作（6 个）

| 方法 | 说明 |
|------|------|
| `PutWebhookRetry` | 写入退避重试记录 |
| `GetWebhookRetry` | 读取重试记录 |
| `DeleteWebhookRetry` | 删除重试记录 |
| `GetDueWebhookRetries(now)` | 查询已到期的重试任务（用于后台 worker） |
| `PutWebhookDedup(deliveryID, ts)` | 写入 webhook 去重标记 |
| `GetWebhookDedup(deliveryID)` | 查询 webhook 去重标记 |

### 1.5 配置快照（3 个）

| 方法 | 说明 |
|------|------|
| `PutConfigSnapshot(version, data)` | 保存配置快照到 `config_history` bucket |
| `GetConfigSnapshot(version)` | 读取指定版本的快照 |
| `ListConfigSnapshots(limit)` | 列出最近的 N 个快照（按版本降序） |

### 1.6 审计日志（2 个）

| 方法 | 说明 |
|------|------|
| `AppendAuditLog(level, message, ctx)` | 简单日志追加，生成 `{timestamp}_{random}` key |
| `AppendAuditLogEx(entry)` | 多维索引的结构化日志追加 |

### 1.7 API Key 操作（4 个）

| 方法 | 说明 |
|------|------|
| `PutAPIKey(key)` | 创建或更新 API Key |
| `GetAPIKey(id)` | 通过 ID 查询 |
| `DeleteAPIKey(id)` | 删除 |
| `ListAPIKeys()` | 列举所有 API Key |

### 1.8 Spam 操作（3 个）

| 方法 | 说明 |
|------|------|
| `PutSpamAuthor(author)` | 记录/更新垃圾 PR 作者 |
| `GetSpamAuthor(author, platform)` | 查询作者 + 平台的垃圾记录 |
| `ListSpamAuthors()` | 列举所有垃圾作者 |

### 1.9 Webhook 健康检查（3 个）

| 方法 | 说明 |
|------|------|
| `PutWebhookHealth(repoGroup, platform, ts)` | 记录最后成功 webhook 时间戳 |
| `GetWebhookHealth(repoGroup, platform)` | 查询健康时间 |
| `ListWebhookHealth()` | 返回所有仓库组的健康状态 map |

### 1.10 报告历史（2 个）

| 方法 | 说明 |
|------|------|
| `PutReportHistory(id, data)` | 保存生成的报告 |
| `ListReportHistory(limit)` | 列出最近 N 个报告 |

### 1.11 通知操作（6 个）

| 方法 | 说明 |
|------|------|
| `PutNotificationPrefs(username, data)` | 保存用户通知偏好 |
| `GetNotificationPrefs(username)` | 读取通知偏好 |
| `ListNotificationPrefs(usernames)` | 批量查询 |
| `PutNotificationDedup(key, data)` | 写入通知去重标记 |
| `GetNotificationDedup(key)` | 查询去重 |
| `DeleteNotificationDedup(key)` | 删除去重 |

### 1.12 空间操作（10 个）

| 方法 | 说明 |
|------|------|
| `PutTeamSpace(space)` | 创建/更新团队空间 |
| `GetTeamSpace(name)` | 查询空间详情 |
| `ListTeamSpaces()` | 列举所有空间 |
| `DeleteTeamSpace(name)` | 删除空间 |
| `PutSpaceMember(spaceName, username, role)` | 添加空间成员 |
| `RemoveSpaceMember(spaceName, username)` | 移除空间成员 |
| `GetSpaceMembers(spaceName)` | 列出空间所有成员 |
| `GetUserSpaces(username)` | 查询用户所属的所有空间 |
| `PutSpaceSetting(spaceName, key, value)` | 设置空间级配置覆盖 |
| `GetSpaceSetting(spaceName, key)` | 读取空间级配置 |

### 1.13 Issue-PR 链接（3 个）

| 方法 | 说明 |
|------|------|
| `PutIssuePRLink(link)` | 创建双向链接（写入两个 bucket） |
| `GetIssuePRLinksByIssue(issueID)` | 按 Issue 查询关联 PR |
| `GetIssuePRLinksByPR(prID)` | 按 PR 查询关联 Issue |

### 1.14 PR 依赖（3 个）

| 方法 | 说明 |
|------|------|
| `PutPRDependency(dep)` | 创建依赖关系（正向+反向双向写入） |
| `GetPRDependenciesByPR(prID)` | 查询某 PR 依赖的所有上游 PR |
| `GetPRDependentsByPR(prID)` | 查询依赖于某 PR 的所有下游 PR |

### 1.15 PR 模板（2 个）

| 方法 | 说明 |
|------|------|
| `PutPRTemplate(tpl)` | 保存 PR 模板 |
| `GetPRTemplate(repoGroup, platform)` | 读取指定组+平台的模板 |

### 1.16 PR Stack（4 个）

| 方法 | 说明 |
|------|------|
| `PutPRStack(stack)` | 创建/更新 PR 栈 |
| `GetPRStack(id)` | 读取 PR 栈 |
| `ListPRStacks()` | 列举所有 PR 栈 |
| `DeletePRStack(id)` | 删除 PR 栈 |

---

## 2. bbolt 实现

位置：`common/db/bbolt_core.go`（499 行）

### 2.1 结构体

```go
type bboltStorage struct {
    db *bbolt.DB
}
```

bbolt 是 etcd 维护的纯 Go 嵌入式 KV 引擎，底层基于 BoltDB 的 mmap B+tree 实现。单文件持久化，所有数据存储在一个 `.db` 文件中。

### 2.2 初始化流程

`newBboltStorage(dbPath)` 的完整初始化过程：

```mermaid
flowchart TD
    START["newBboltStorage(path)"] --> OPEN["bbolt.Open(path, 0600,\n{Timeout: 30s})"]
    OPEN --> OPEN_OK{"成功？"}
    OPEN_OK -->|"否"| ERR["返回 error"]
    OPEN_OK -->|"是"| CREATE_BUCKETS["db.Update 事务\n批量创建 31 个 bucket"]
    CREATE_BUCKETS --> BUCKET_LOOP["遍历 bucket 名列表"]
    BUCKET_LOOP --> CREATE["tx.CreateBucketIfNotExists(name)"]
    CREATE --> CREATE_OK{"成功？"}
    CREATE_OK -->|"否"| ROLLBACK["db.Close()\n返回 error"]
    CREATE_OK -->|"是"| MORE{"还有更多\nbucket？"}
    MORE -->|"是"| BUCKET_LOOP
    MORE -->|"否"| INIT_OK["返回 *bboltStorage"]
```

在 `db.Update` 事务中调用 `CreateBucketIfNotExists` 确保以下 31 个 bucket 全部存在：

```
config, repos, prs, logs, queue_items, users, sync_history,
pr_index_by_id, pr_index_by_rg_num, webhook_retries, config_history,
api_keys, spam_authors, webhook_health, report_history,
notification_prefs, notification_dedup, team_spaces, space_members,
space_settings, issue_pr_links, issue_pr_links_by_pr,
pr_dependencies, pr_dependents, pr_templates, serial_queue,
cross_space_deps, escalation_rules, pr_stacks, audit_log_index,
webhook_dedup
```

### 2.3 读写并发模型

bbolt 的事务模型决定了其并发特性：

| 操作类型 | 事务函数 | 并发 | 说明 |
|----------|---------|------|------|
| **写操作**（Put, Delete, PutPRWithIndex, AppendAuditLogEx 等） | `db.Update` | **串行** | 全局写锁，同一时刻仅一个写事务 |
| **读操作**（Get, ForEach, GetPRByIndex, Ping 等） | `db.View` | **并行** | 共享读锁，多个读事务可同时进行 |

```mermaid
sequenceDiagram
    participant W1 as 写操作 1
    participant W2 as 写操作 2
    participant DB as bbolt DB
    participant R1 as 读操作 1
    participant R2 as 读操作 2

    Note over DB: 时刻 T1
    W1->>DB: db.Update { Put PR }
    R1->>DB: db.View { Get PR }
    R2->>DB: db.View { ForEach }
    Note over DB: 写锁 → R1,R2 并行读取不受影响

    W1->>DB: Update 完成
    Note over DB: 写锁释放

    W2->>DB: db.Update { Delete }
    Note over DB: 写锁持有中
    R1->>DB: db.View { Get } → 等待写锁释放
    R2->>DB: db.View { ForEach } → 等待写锁释放
    W2->>DB: Update 完成
    Note over DB: 写锁释放
    R1->>DB: db.View 继续
    R2->>DB: db.View 继续
```

### 2.4 PutPRWithIndex 双索引维护

`PutPRWithIndex` 在一次 `db.Update` 事务中完成三条写入操作：

```mermaid
flowchart TD
    START["PutPRWithIndex(key, value,\nprID, repoGroup, prNumber)"] --> TX["db.Update 事务"]
    TX --> P1["b = tx.Bucket(BucketPRs)\nb.Put(key, value)\n写入 PR 主记录"]
    P1 --> IDX_ID{"prID != ''？"}
    IDX_ID -->|"是"| II["tx.Bucket(BucketPRIndexByID)\nidxB.Put(prID, key)\n写入 UUID 索引"]
    IDX_ID -->|"否"| IDX_RG{"repoGroup != ''？"}
    II --> IDX_RG
    IDX_RG -->|"是"| IR["tx.Bucket(BucketPRIndexByRG)\nidxB.Put(rgKey, key)\n写入仓库组+编号索引"]
    IDX_RG -->|"否"| DONE["✅ 事务提交"]
    IR --> DONE
```

索引的 value 是指向 `prs` bucket 的主 key（格式 `{repoGroup}#{prID}`），形成间接引用：

```mermaid
graph LR
    subgraph BucketPRIndexByID
        IDX1["pr-123-abc\n→ team-a#pr-123-abc"]
    end
    subgraph BucketPRIndexByRG
        IDX2["team-a:42\n→ team-a#pr-123-abc"]
    end
    subgraph BucketPRs
        MAIN["team-a#pr-123-abc\n→ {PRRecord JSON}"]
    end
    IDX1 --> MAIN
    IDX2 --> MAIN
```

### 2.5 GetPRByIndex 双键检索 + fallback 修复

`GetPRByIndex` 采用三级检索策略，并具有自我修复能力：

```mermaid
flowchart TD
    START["GetPRByIndex(prID, repoGroup, prNumber)"] --> PRI{"prID != ''？"}
    PRI -->|"是"| IDX_LOOKUP["在 pr_index_by_id 中\n查找 prID"]
    IDX_LOOKUP --> FOUND_ID{"找到？"}
    FOUND_ID -->|"是"| PRS_GET["在 prs 中\n按索引 value 读取"]
    PRS_GET --> RET["返回结果"]
    FOUND_ID -->|"否"| RG_CHECK

    PRI -->|"否"| RG_CHECK{"repoGroup != ''\n&& prNumber > 0？"}
    RG_CHECK -->|"是"| RG_LOOKUP["在 pr_index_by_rg_num\n中查找 repoGroup:prNumber"]
    RG_LOOKUP --> FOUND_RG{"找到？"}
    FOUND_RG -->|"是"| PRS_GET
    FOUND_RG -->|"否"| FALLBACK{"prID != ''？"}
    RG_CHECK -->|"否"| NIL_RET["返回 nil"]

    FALLBACK -->|"是"| SCAN["全表扫描 prs bucket\n遍历每条记录\njson.Unmarshal 比对 pr.ID"]
    SCAN --> FOUND_SCAN{"找到匹配？"}
    FOUND_SCAN -->|"是"| WRITE_IDX["回写索引：\ndb.Update →\nidxB.Put(prID, fallbackKey)"]
    WRITE_IDX --> RET_SCAN["返回扫描结果"]
    FOUND_SCAN -->|"否"| NIL_RET
    FALLBACK -->|"否"| NIL_RET
```

fallback 扫描修复机制的意义：在极端情况下（索引损坏、手动修改数据库等），`GetPRByIndex` 仍能通过 O(n) 全表扫描找到目标 PR，并在找到后自动回写正确的索引条目，修复损坏状态。这一自愈特性减少了运维干预需求。

### 2.6 AppendAuditLogEx 多维索引

审计日志的 key 生成策略和索引结构：

```mermaid
graph TD
    subgraph Key 生成
        TS["entry.Timestamp.UnixNano()\n（纳秒精度）"] --> CONCAT
        RAND["crypto/rand 4 字节\n→ hex"] --> CONCAT
        CONCAT["fmt.Sprintf('%d_%08x',\nts, rand)"] --> KEY["日志 key"]
    end

    subgraph 主记录写入
        KEY --> PUT_LOG["Put(BucketLogs, key, json)"]
    end

    subgraph 五维索引写入
        PUT_LOG --> INDEX["writeAuditLogIndex\n一次性 db.Update"]
        INDEX --> A{"entry.Actor\n!= ''？"}
        A -->|"是"| IA["Put:\nactor:{actor}:{key} → key"]
        INDEX --> RG{"entry.RepoGroup\n!= ''？"}
        RG -->|"是"| IRG["Put:\nrepo_group:{rg}:{key} → key"]
        INDEX --> AC{"entry.Action\n!= ''？"}
        AC -->|"是"| IAC["Put:\naction:{action}:{key} → key"]
        INDEX --> CA{"entry.Category\n!= ''？"}
        CA -->|"是"| ICA["Put:\ncategory:{cat}:{key} → key"]
        INDEX --> PR{"entry.RepoGroup != ''\n&& entry.PRNumber > 0？"}
        PR -->|"是"| IPR["Put:\npr:{rg}:{prNum}:{key} → key"]
    end
```

索引查询示例——查找 actor 为 "alice" 的所有操作：

1. 调用 `BucketForEachPrefix(BucketAuditLogIndex, "actor:alice:", fn)`
2. 遍历所有 `actor:alice:{timestamp_rand}` 格式的索引条目
3. 每个索引条目的 value 即 `{timestamp_rand}`，用它从 `logs` bucket 读取完整 `AuditLog` JSON
4. 返回匹配的日志列表

---

## 3. MongoDB 实现

位置：`common/db/mongo_core.go`（580 行）

### 3.1 结构体

```go
type mongoStorage struct {
    client *mongo.Client
    db     *mongo.Database
}
```

### 3.2 初始化流程

```mermaid
flowchart TD
    START["NewMongoStorage(ctx, connStr, dbName)"] --> CONNECT["mongo.Connect(\noptions.Client().ApplyURI(connStr))"]
    CONNECT --> PING["client.Ping(ctx)"]
    PING --> PING_OK{"成功？"}
    PING_OK -->|"否"| DISC["client.Disconnect\n返回 error"]
    PING_OK -->|"是"| INDEXES["ensureIndexes(ctx)"]
    INDEXES --> CREATE_LOOP["遍历 8 个索引定义\n逐一 CreateOne"]
    CREATE_LOOP --> CREATE_IDX{"所有索引\n创建成功？"}
    CREATE_IDX -->|"是"| OK["返回 mongoStorage"]
    CREATE_IDX -->|"部分失败"| WARN["记录 warn 日志\n仍返回 storage"]
    CREATE_IDX -->|"全部失败"| DISC2["client.Disconnect\n返回 error"]
```

### 3.3 原生索引定义

| 集合 | 索引键 | 唯一 | 索引名 | 用途 |
|------|--------|------|--------|------|
| `prs` | `{id: 1}` | ✅ | `idx_pr_id` | 按 PR UUID 快速查找 |
| `prs` | `{repo_group: 1, pr_number: 1}` | ✅ | `idx_pr_rg_num` | 按仓库组+编号查找 |
| `users` | `{username: 1}` | ✅ | `idx_user_name` | 按用户名查找用户 |
| `api_keys` | `{id: 1}` | ✅ | `idx_apikey_id` | 按 API Key ID 查找 |
| `webhook_retries` | `{next_retry: 1}` | ❌ | `idx_retry_next` | 加速到期重试查询 |
| `webhook_dedup` | `{_id: 1}` | ✅ | `idx_wh_dedup_id` | 幂等去重查找 |
| `issue_pr_links` | `{pr_id: 1}` | ❌ | `idx_ipl_pr_id` | 按 PR 查关联 Issue |
| `pr_dependencies` | `{depends_on_pr_id: 1}` | ❌ | `idx_pr_dep_on` | 查找依赖某 PR 的下游 |

### 3.4 bbolt 与 MongoDB 的关键差异

| 维度 | bbolt | MongoDB |
|------|-------|---------|
| 存储模型 | KV（bucket + key → value） | Document（collection + document） |
| 写事务 | 全局串行（单个 goroutine） | 文档级原子操作 |
| 读事务 | MVCC 快照读 | 非事务读 |
| 索引 | 应用层维护（手动写入索引 bucket） | 数据库原生索引 |
| 数据类型 | `[]byte`（JSON 序列化） | BSON 文档 |
| 前缀遍历 | `Cursor.Seek` O(log n) | `$regex` 全表扫描 |
| 部署 | 嵌入式，无外部进程 | 独立数据库服务 |

### 3.5 Context 超时策略

MongoDB 实现中每个操作都使用独立的 context timeout，确保不因网络问题导致 goroutine 泄漏：

| 操作类型 | 超时时间 |
|----------|---------|
| 点查（Put/Get/Delete/PutAPIKey/GetAPIKey 等） | 10s |
| 遍历（ForEach/ForEachPrefix/BucketForEachPrefix） | 60s |
| Ping | 5s |
| Close（Disconnect） | 10s |

---

## 4. 31 个 Bucket 完整参考

系统中定义并使用了 31 个 bucket（常量定义在 `common/db/buckets.go`），按子系统分组如下：

### 4.1 配置与元数据（3 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `config` | `{key}` | 通用 JSON（config 值、迁移版本、标签规则） | 全局 |
| `config_history` | `{zeroPadded6DigitVersion}`（如 `000001`） | `ConfigSnapshot` JSON | 配置 |
| `repos` | `{key}` | 通用 JSON | 迁移（仅跨引擎迁移时使用） |

**config 特殊 key 说明**：
- `__migration_version__` schema 版本号（整数序列化为字符串）
- `__config_version__` 配置版本号（递增整数）
- label rule key 由 labeler 子系统按约定写入

### 4.2 PR 数据与索引（5 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `prs` | `{repoGroup}#{prID}` | `PRRecord` JSON | PR |
| `pr_index_by_id` | `{prID}` | → `prs` bucket key（如 `team-a#pr-abc`） | PR |
| `pr_index_by_rg_num` | `{repoGroup}:{prNumber}` | → `prs` bucket key | PR |
| `pr_stacks` | `{stackID}` | `PRStack` JSON | PR |

**索引关系**：

```mermaid
graph LR
    subgraph 主数据
        PRS["prs bucket\nkey: {rg}#{prID}\nval: PRRecord"]
    end
    subgraph 索引
        IDX_ID["pr_index_by_id\nkey: {prID}\nval: {rg}#{prID}"]
        IDX_RG["pr_index_by_rg_num\nkey: {rg}:{num}\nval: {rg}#{prID}"]
    end

    IDX_ID -.->|"指向"| PRS
    IDX_RG -.->|"指向"| PRS
```

### 4.3 审计日志与索引（2 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `logs` | `{nanosecondTimestamp}_{randomHex}` | `AuditLog` JSON（含 Before/After diff） | 审计 |
| `audit_log_index` | `actor:{actor}:{logKey}` / `repo_group:{rg}:{logKey}` / `action:{action}:{logKey}` / `category:{cat}:{logKey}` / `pr:{rg}:{prNumber}:{logKey}` | 索引指向 `logKey` | 审计 |

**审计日志多维索引结构**：

```mermaid
flowchart TD
    subgraph 索引维度
        ACTOR["actor:{actor}:{logKey}"]
        RG["repo_group:{rg}:{logKey}"]
        ACTION["action:{action}:{logKey}"]
        CAT["category:{cat}:{logKey}"]
        PR["pr:{rg}:{prNum}:{logKey}"]
    end
    subgraph 日志记录
        LOG["logs bucket\n{logKey} → AuditLog"]
    end
    ACTOR --> LOG
    RG --> LOG
    ACTION --> LOG
    CAT --> LOG
    PR --> LOG
```

### 4.4 队列（2 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `queue_items` | `{repoGroup}#{prID}` | `QueueItem` JSON | 合并队列 |
| `serial_queue` | `{repoGroup}#{prID}` | `QueueItem` JSON（含 `ValidationStatus`） | 队列 |

两个队列的 key 格式一致，但 `serial_queue` 用于串行验证队列，其 `QueueItem` 结构包含额外的 `ValidationStatus` 字段，用于跟踪 CI/检查的通过状态。

### 4.5 用户与认证（2 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `users` | `{username}` | `User` JSON（含角色、权限、仓库白名单） | 认证 |
| `api_keys` | `{keyID}` | `APIKey` JSON（含角色、权限、bcrypt hash、仓库白名单） | 认证 |

### 4.6 Webhook（3 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `webhook_retries` | `{retryID}` | `WebhookRetry` JSON（含 `next_retry` 时间戳） | Webhook |
| `webhook_health` | `{repoGroup}:{platform}` | RFC3339 时间戳 | Webhook |
| `webhook_dedup` | `{deliveryID}` | RFC3339 时间戳 | Webhook |

**Webhook 重试流程**：

```mermaid
flowchart TD
    WH["Webhook 处理失败"] --> RETRY["PutWebhookRetry\n(next_retry = now + backoff)"]
    RETRY --> WORKER["后台 retry worker\n每 30s 轮询"]
    WORKER --> DUE["GetDueWebhookRetries(now)"]
    DUE --> RETRYING["重试发送"]
    RETRYING --> SUCCESS{"成功？"}
    SUCCESS -->|"是"| DELETE["DeleteWebhookRetry"]
    SUCCESS -->|"否"| BACKOFF{"已达最大\n重试次数？"}
    BACKOFF -->|"否"| UPDATE["更新 next_retry\n指数退避"]
    UPDATE --> WORKER
    BACKOFF -->|"是"| FAIL["标记为永久失败\n发送通知"]
```

### 4.7 垃圾检测（1 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `spam_authors` | `{author}:{platform}` | `SpamAuthor` JSON（含 count、timestamps） | Spam |

### 4.8 报告（1 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `report_history` | `{nanosecondTimestamp}` | `ReportHistoryEntry` JSON | 报告 |

### 4.9 通知（2 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `notification_prefs` | `{username}` | `NotificationPreferences` JSON | 通知 |
| `notification_dedup` | `{eventType}:{prID}:{notifierType}` | RFC3339 时间戳；digest 缓冲期用 `{prID}:{notifierType}` | 通知 |

**通知去重机制**：`notification_dedup` 的 key 包含事件类型、PR ID 和通知器类型，确保同一事件不会在 5 分钟内重复通知。digest 缓冲条目使用不同的 key 格式（`{prID}:{notifierType}`），在 digest 周期内累积变更。

### 4.10 团队空间（3 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `team_spaces` | `{spaceName}` | `TeamSpace` JSON（含 RepoGroups 列表） | 空间 |
| `space_members` | `{spaceName}:{username}` | `SpaceMember` JSON（含角色） | 空间 |
| `space_settings` | `{spaceName}:{key}` | 通用 JSON（配置覆盖值） | 空间 |

**空间数据结构关系**：

```mermaid
erDiagram
    TeamSpace {
        string name PK
        string[] repo_groups
        string description
    }
    SpaceMember {
        string composite_key PK "(spaceName:username)"
        string username
        string role
    }
    SpaceSetting {
        string composite_key PK "(spaceName:key)"
        bytes value
    }

    TeamSpace ||--o{ SpaceMember : has
    TeamSpace ||--o{ SpaceSetting : configures
```

### 4.11 Issue-PR 链接（2 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `issue_pr_links` | `{issueID}:{prID}` | `IssuePRLink` JSON | 链接 |
| `issue_pr_links_by_pr` | `{prID}:{issueID}` | `IssuePRLink` JSON | 链接 |

**双向写入模式**：`PutIssuePRLink` 在一次操作中同时写入正向（按 Issue 查 PR）和反向（按 PR 查 Issue）两个 bucket，确保双向查询都能高效执行。正向 bucket 的 key 以 `issueID:` 为前缀，反向 bucket 以 `prID:` 为前缀。

### 4.12 PR 依赖（2 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `pr_dependencies` | `{prID}:{dependsOnPRID}` | `PRDependency` JSON | 依赖 |
| `pr_dependents` | `{dependsOnPRID}:{prID}` | `PRDependency` JSON | 依赖 |

类似 Issue-PR 链接的双向写入模式：`PutPRDependency` 同时写入正向（PR → 它依赖的 PR）和反向（被依赖的 PR → 依赖它的 PR）两个 bucket。

### 4.13 PR 模板（1 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `pr_templates` | `{repoGroup}:{platform}` | `PRTemplate` JSON（含 `HasChecklist`） | 模板 |

### 4.14 跨空间/升级/同步（3 个）

| Bucket | Key 格式 | Value 类型 | 所属子系统 |
|--------|----------|------------|-----------|
| `cross_space_deps` | `{sourcePRID}:{targetPRID}` | `CrossSpaceDep` JSON | 跨空间 |
| `escalation_rules` | `{prID}` 或 `"default"` | Escalation state JSON | 升级 |
| `sync_history` | `{syncRecordID}` | `SyncRecord` JSON | 同步 |

### 4.15 Bucket 子系统全景图

```mermaid
graph TB
    subgraph 配置
        CONFIG["config"]
        CONFIG_HIST["config_history"]
        REPOS["repos"]
    end

    subgraph PR
        PRS["prs"]
        PR_IDX_ID["pr_index_by_id"]
        PR_IDX_RG["pr_index_by_rg_num"]
        PR_STACKS["pr_stacks"]
    end

    subgraph 审计
        LOGS["logs"]
        AUDIT_IDX["audit_log_index"]
    end

    subgraph 队列
        Q["queue_items"]
        SQ["serial_queue"]
    end

    subgraph 认证
        USERS["users"]
        API_KEYS["api_keys"]
    end

    subgraph Webhook
        WH_RETRY["webhook_retries"]
        WH_HEALTH["webhook_health"]
        WH_DEDUP["webhook_dedup"]
    end

    subgraph 通知
        NOTIF_PREF["notification_prefs"]
        NOTIF_DEDUP["notification_dedup"]
    end

    subgraph 空间
        SPACES["team_spaces"]
        S_MEMBERS["space_members"]
        S_SETTINGS["space_settings"]
    end

    subgraph 链接与依赖
        IPL["issue_pr_links"]
        IPL_PR["issue_pr_links_by_pr"]
        PR_DEP["pr_dependencies"]
        PR_DEPT["pr_dependents"]
    end

    subgraph 其他
        SPAM["spam_authors"]
        REPORT["report_history"]
        TEMPLATES["pr_templates"]
        CROSS["cross_space_deps"]
        ESC["escalation_rules"]
        SYNC["sync_history"]
    end
```

---

## 5. 性能优化

### 5.1 O(1) 索引查找

PR 数据是系统中最频繁的读写对象。通过双索引 bucket 将 PR 查找从 O(n) 降为 O(1)：

- **主索引**：`pr_index_by_id` 通过 PR UUID 直接定位
- **辅助索引**：`pr_index_by_rg_num` 通过仓库组+PR 编号定位

两者在 `PutPRWithIndex` 中同步维护，由调用方保证一致性。

### 5.2 前缀遍历

`BucketForEachPrefix` 利用 bbolt `Cursor.Seek` 的 B+tree 特性实现高效前缀扫描——Seek 定位到前缀起始位置，Next 向后遍历直到前缀不匹配为止。这比全表遍历后过滤的效率高一个数量级：

- 队列操作：按 `{repoGroup}#` 前缀只遍历特定仓库组的队列条目
- Issue-PR 链接：按 `{issueID}:` 前缀遍历特定 Issue 关联的所有 PR
- PR 依赖：按 `{prID}:` 前缀遍历特定 PR 的所有依赖

### 5.3 Writer Actor 串行化

在消费者（Consumer）子系统中，`consumer/writer.go` 实现了一个专用的 Writer Actor 模式：

```mermaid
flowchart LR
    subgraph 生产者
        C1["Consumer Goroutine 1"]
        C2["Consumer Goroutine 2"]
        C3["Consumer Goroutine N"]
    end
    subgraph 通道
        CH["buffered channel\n(buffer=256)"]
    end
    subgraph 消费者
        W["Writer Actor\n单 goroutine"]
    end
    subgraph 存储
        DB["bbolt DB"]
    end

    C1 -->|"写入请求"| CH
    C2 -->|"写入请求"| CH
    C3 -->|"写入请求"| CH
    CH --> W
    W -->|"db.Update 串行"| DB
```

- 所有 bbolt 写入请求通过一个 buffered channel（buffer = 256）发送
- 单个 Writer goroutine 串行消费 channel 中的写入请求
- 消除了多个 goroutine 竞争 bbolt 写锁的开销
- channel 的 buffer 空间吸收突发写入峰值

### 5.4 MongoDB 原生索引

MongoDB 的 8 个原生索引（5 个唯一 + 3 个非唯一）由 `ensureIndexes` 在连接时自动创建。关键性能考量：

- `prs` 集合的双唯一索引避免了对应用层索引 bucket 的依赖
- `webhook_retries.next_retry` 非唯一索引使到期重试查询只需扫描到期记录而非全表
- `issue_pr_links.pr_id` 和 `pr_dependencies.depends_on_pr_id` 加速关联查询

---

## 6. Schema 迁移

位置：`common/db/bbolt_migrate.go`

Schema 迁移仅适用于 bbolt 引擎（MongoDB 的 schema 由文档结构隐式定义）。迁移框架通过 `__migration_version__` key 跟踪当前版本，存储在 `config` bucket 中。

### 6.1 迁移框架

```go
type migration struct {
    Version int
    Name    string
    Apply   func(tx *bbolt.Tx) error
}

var migrationRegistry = []migration{...}

func (s *bboltStorage) runMigrations() error {
    currentVersion := getCurrentVersion(tx) // 从 config bucket 读取
    if currentVersion >= len(migrationRegistry) {
        return nil // 已是最新
    }
    for _, m := range migrationRegistry[currentVersion+1...] {
        slog.Info("applying migration", "version", m.Version)
        db.Update(m.Apply)      // 执行迁移
        db.Update(setVersion)   // 更新版本号
    }
}
```

### 6.2 迁移执行时序

```mermaid
sequenceDiagram
    participant APP as 应用启动
    participant BB as bboltStorage
    participant CFG as config bucket
    participant PRS as prs bucket

    APP->>BB: runMigrations()
    BB->>CFG: View → getCurrentVersion
    CFG-->>BB: "0" (version=0)

    BB->>BB: migrationRegistry[0] v1
    BB->>CFG: Update → migration_tracking
    Note over CFG: __migration_version__ = "1"

    BB->>BB: migrationRegistry[1] v2
    BB->>PRS: ForEach → 遍历所有 PR
    PRS-->>BB: PRRecord JSON
    BB->>BB: State=="spam" && !SpamFlag → 设为 true
    BB->>PRS: Update → 回写修改
    BB->>CFG: __migration_version__ = "2"

    BB-->>APP: 迁移完成 (version=2)
```

### 6.3 v1——迁移跟踪初始化

创建 `config` bucket 中的 `__migration_version__` key，初始值为 `"0"`。这一版本为后续所有迁移建立了版本跟踪基础设施。如果 key 已存在则跳过。

### 6.4 v2——SpamFlag 默认值

遍历 `prs` bucket 中所有 PR 记录，对满足 `State == "spam"` 且 `SpamFlag == false` 的记录，将 `SpamFlag` 设为 `true`。这一修复确保已标记为垃圾的 PR 在 schema 更新后仍然具有正确的标记。操作使用 `Cursor.First`/`Next` 顺序遍历，在同一个 `db.Update` 事务中完成。

### 6.5 启动数据迁移

除了 schema 迁移，系统在启动时还会执行三类数据迁移（在 `RunMigrations` 之后执行，独立于版本控制系统）：

1. **仓库组重新索引**：当仓库组名被重命名时，遍历 `prs` bucket 和 `queue_items` bucket，更新所有受影响的 key。这涉及创建新 key 的条目、删除旧 key。

2. **PR 状态修复**：对 `prs` bucket 中状态不一致的记录执行修复——例如已合并但状态未同步、已关闭但未标记等。修复逻辑基于 PR 的平台状态进行对比。

3. **平台间实时状态同步**：从各平台 API 拉取最新 PR 状态，更新本地数据库中的 PR 记录。这一迁移确保启动时系统状态与各平台保持同步。

```mermaid
flowchart TD
    START["应用启动"] --> INIT["db.Init()"]
    INIT --> SCHEMA["runMigrations()\nv1 → v2"]
    SCHEMA --> DATA["启动数据迁移"]

    subgraph 数据迁移
        RG_REKEY["仓库组重命名\n更新 prs/queue_items key"]
        STATE_FIX["PR 状态修复\n对比平台状态"]
        SYNC["平台同步\n从平台API拉取状态"]
    end

    RG_REKEY --> STATE_FIX
    STATE_FIX --> SYNC
    SYNC --> READY["系统就绪"]
```

---

## 7. 配置版本管理

### 7.1 快照存储

每次用户通过 `PUT /api/v1/config` 更新配置时，系统自动在 `config_history` bucket 中创建快照：

```mermaid
sequenceDiagram
    participant Client
    participant API as Config API
    participant DB as DB

    Client->>API: PUT /api/v1/config
    API->>DB: 读取当前 __config_version__
    DB-->>API: 5
    API->>API: version = 6
    API->>DB: PutConfigSnapshot("000006", newConfig)
    API->>DB: 写入新配置到 config bucket
    Note over DB: 自动清理：版本 ≤ 5-20+1 的旧快照
    API->>Client: 200 OK
```

- **Key 格式**：`{zeroPadded6DigitVersion}`，如 `000001`、`000012`
- **Value**：完整 `ConfigSnapshot` JSON（含完整的配置数据和版本号）
- **上限**：保留最新 20 个快照，写入时自动清理超限条目

### 7.2 自动回滚（60 秒健康检查）

配置更新后，系统启动一个 60 秒的异步健康检查定时器：

```mermaid
sequenceDiagram
    participant Client
    participant API as Config API
    participant DB as DB
    participant Notifier
    participant Timer as 60s Timer

    Client->>API: PUT /api/v1/config
    API->>DB: 保存快照 + 更新配置
    API->>Client: 200 OK
    par 健康检查周期 (60s)
        Timer-->>API: 每 10s 触发
        API->>DB: Ping()
        API->>Notifier: HealthCheck()
        alt 所有检查通过
            Note over API: 继续等待
        else 任一检查失败
            API->>DB: GetConfigSnapshot(previous)
            API->>DB: 恢复配置
            API-->>Client: 回滚通知
            Note over API: 停止后续检查
        end
    end
    Note over API: 60 秒后全部通过 → 配置正式生效
```

自动回滚覆盖的检查范围：
1. **DB 连通性**：`db.Ping()` 验证数据库是否可正常响应
2. **Notifier 健康**：验证所有消息通知渠道（Telegram、Discord、Slack、Feishu）是否可达

### 7.3 手动回滚

通过 `POST /api/v1/config/rollback` 触发，从 `config_history` 读取指定版本：

```mermaid
flowchart TD
    REQ["POST /api/v1/config/rollback\n{version: 3}"] --> LOAD["ListConfigSnapshots(20)"]
    LOAD --> FIND{"版本 3 存在？"}
    FIND -->|"否"| ERR["404 版本不存在"]
    FIND -->|"是"| GET["GetConfigSnapshot(3)"]
    GET --> RESTORE["写入 config bucket\n更新 __config_version__"]
    RESTORE --> OK["200 回滚成功"]
```

---

## 8. 跨引擎迁移

位置：`common/db/mongo_migrate.go`

系统提供两个方向的跨引擎迁移函数，支持在 bbolt 和 MongoDB 之间无损迁移数据。

### 8.1 Bbolt→MongoDB 迁移

```mermaid
flowchart LR
    subgraph 源: bbolt
        direction TB
        BB_PRS["prs"]
        BB_CONFIG["config"]
        BB_LOGS["logs"]
        BB_USERS["users"]
        BB_QUEUE["queue_items"]
        BB_API["api_keys"]
        BB_SPAM["spam_authors"]
        BB_TEAM["team_spaces"]
        BB_MEMBERS["space_members"]
        BB_SETTINGS["space_settings"]
        BB_IPL["issue_pr_links"]
        BB_IPL_PR["issue_pr_links_by_pr"]
        BB_DEP["pr_dependencies"]
        BB_DEPT["pr_dependents"]
        BB_TPL["pr_templates"]
        BB_NOTIF["notification_prefs"]
        BB_NOTIF_D["notification_dedup"]
        BB_HEALTH["webhook_health"]
        BB_RETRY["webhook_retries"]
        BB_SYNC["sync_history"]
        BB_REPORT["report_history"]
    end

    subgraph 保护（跳过）
        PR_IDX["pr_index_by_id\n（迁移时自动重建）"]
        PR_IDX_RG["pr_index_by_rg_num\n（迁移时自动重建）"]
    end

    subgraph 目标: MongoDB
        direction TB
        MONGO_PRS["prs"]
        MONGO_CONFIG["config"]
        MONGO_LOGS["logs"]
        MONGO_USERS["users"]
        MONGO_QUEUE["queue_items"]
        MONGO_API["api_keys"]
        MONGO_SPAM["spam_authors"]
        MONGO_TEAM["team_spaces"]
        MONGO_MEMBERS["space_members"]
        MONGO_SETTINGS["space_settings"]
        MONGO_IPL["issue_pr_links"]
        MONGO_IPL_PR["issue_pr_links_by_pr"]
        MONGO_DEP["pr_dependencies"]
        MONGO_DEPT["pr_dependents"]
        MONGO_TPL["pr_templates"]
        MONGO_NOTIF["notification_prefs"]
        MONGO_NOTIF_D["notification_dedup"]
        MONGO_HEALTH["webhook_health"]
        MONGO_RETRY["webhook_retries"]
        MONGO_SYNC["sync_history"]
        MONGO_REPORT["report_history"]
    end

    BB_PRS --> MONGO_PRS
    BB_CONFIG --> MONGO_CONFIG
    BB_LOGS --> MONGO_LOGS
    BB_USERS --> MONGO_USERS
    BB_QUEUE --> MONGO_QUEUE
    BB_API --> MONGO_API
    BB_SPAM --> MONGO_SPAM
    BB_TEAM --> MONGO_TEAM
    BB_MEMBERS --> MONGO_MEMBERS
    BB_SETTINGS --> MONGO_SETTINGS
    BB_IPL --> MONGO_IPL
    BB_IPL_PR --> MONGO_IPL_PR
    BB_DEP --> MONGO_DEP
    BB_DEPT --> MONGO_DEPT
    BB_TPL --> MONGO_TPL
    BB_NOTIF --> MONGO_NOTIF
    BB_NOTIF_D --> MONGO_NOTIF_D
    BB_HEALTH --> MONGO_HEALTH
    BB_RETRY --> MONGO_RETRY
    BB_SYNC --> MONGO_SYNC
    BB_REPORT --> MONGO_REPORT

    BB_PRS -.->|"PutPRWithIndex →\n自动重建"| PR_IDX
    BB_PRS -.->|"PutPRWithIndex →\n自动重建"| PR_IDX_RG
```

### 8.2 MongoDB→Bbolt 迁移

```mermaid
flowchart LR
    subgraph 源: MongoDB
        direction TB
        M_PRS["prs"]
        M_CONFIG["config"]
        M_LOGS["logs"]
        M_USERS["users"]
        M_QUEUE["queue_items"]
        M_API["api_keys"]
        M_SPAM["spam_authors"]
        M_TEAM["team_spaces"]
        M_MEMBERS["space_members"]
        M_SETTINGS["space_settings"]
        M_HEALTH["webhook_health"]
        M_RETRY["webhook_retries"]
        M_SYNC["sync_history"]
        M_REPORT["report_history"]
        M_NOTIF["notification_prefs"]
        M_NOTIF_D["notification_dedup"]
    end

    subgraph 目标: bbolt
        direction TB
        B_PRS["prs"]
        B_CONFIG["config"]
        B_LOGS["logs"]
        B_USERS["users"]
        B_QUEUE["queue_items"]
        B_API["api_keys"]
        B_SPAM["spam_authors"]
        B_TEAM["team_spaces"]
        B_MEMBERS["space_members"]
        B_SETTINGS["space_settings"]
        B_HEALTH["webhook_health"]
        B_RETRY["webhook_retries"]
        B_SYNC["sync_history"]
        B_REPORT["report_history"]
        B_NOTIF["notification_prefs"]
        B_NOTIF_D["notification_dedup"]
    end

    M_PRS --> B_PRS
    M_CONFIG --> B_CONFIG
    M_LOGS --> B_LOGS
    M_USERS --> B_USERS
    M_QUEUE --> B_QUEUE
    M_API --> B_API
    M_SPAM --> B_SPAM
    M_TEAM --> B_TEAM
    M_MEMBERS --> B_MEMBERS
    M_SETTINGS --> B_SETTINGS
    M_HEALTH --> B_HEALTH
    M_RETRY --> B_RETRY
    M_SYNC --> B_SYNC
    M_REPORT --> B_REPORT
    M_NOTIF --> B_NOTIF
    M_NOTIF_D --> B_NOTIF_D
```

### 8.3 迁移 bucket 对比

| 方向 | 源引擎 | 目标引擎 | 迁移 bucket 数 | 排除的 bucket |
|------|--------|---------|---------------|--------------|
| Bbolt→Mongo | bbolt | MongoDB | 21 | `pr_index_by_id`, `pr_index_by_rg_num` |
| Mongo→Bbolt | MongoDB | bbolt | 16 | `pr_index_by_id`, `pr_index_by_rg_num`, `audit_log_index`, `webhook_dedup`, `issue_pr_links`, `issue_pr_links_by_pr`, `pr_dependencies`, `pr_dependents`, `pr_templates`, `pr_stacks`, `serial_queue`, `cross_space_deps`, `escalation_rules` |

保护 bucket `pr_index_by_id` 和 `pr_index_by_rg_num` 在 Bbolt→Mongo 迁移中被跳过，因为索引数据完全由 `PutPRWithIndex` 在写入 PR 时自动维护。迁移后首次写入 PR 时索引会自动重建，不需要迁移存量索引数据。

### 8.4 完整迁移流程

```mermaid
sequenceDiagram
    participant Admin
    participant Bbolt as bbolt 源库
    participant Mongo as MongoDB 目标库

    Admin->>Bbolt: BackupToFile("pre-migrate.db")
    Note over Bbolt: 创建一致性快照备份

    Admin->>Bbolt: 打开 bboltStorage
    Admin->>Mongo: 创建 mongoStorage
    Admin->>Mongo: ensureIndexes → 建 8 个索引

    loop 遍历 21 个 bucket
        Admin->>Bbolt: ForEach(bucket, fn)
        Bbolt-->>Admin: key, value
        Admin->>Mongo: Put(bucket, string(key), value)
    end

    Note over Admin: 关键步骤：排除 pr_index_* bucket

    Admin->>Admin: 验证数据完整性
    Admin->>Admin: 切换配置 db.type = "mongo"
    Admin->>Admin: 重启应用
```

---

## 9. bbolt 备份

位置：`common/db/bbolt_migrate.go`

```go
func BackupToFile(dest string) error
```

- 仅支持 bbolt 引擎
- 在 `db.View` 只读事务中通过 `tx.CopyFile(dest, 0600)` 创建一致性快照
- 备份期间不阻塞并发读操作
- 生成的备份文件可直接用作 `bbolt.Open` 的数据库文件
- 建议在跨引擎迁移前执行备份作为安全网

---

## 10. bbolt 内部实现深入

### 10.1 PutIssuePRLink 双向写入

`PutIssuePRLink` 在 `bbolt_core.go:360-371` 中实现，使用复合键 `{issueID}:{prID}` 同时写入两个 bucket，确保正反向查询均为 O(1) 前缀扫描：

```mermaid
sequenceDiagram
    participant Caller
    participant BB as bboltStorage
    participant IPL as issue_pr_links bucket
    participant IPL_PR as issue_pr_links_by_pr bucket

    Caller->>BB: PutIssuePRLink(link)
    BB->>BB: json.Marshal(link)
    BB->>IPL: Put("{issueID}:{prID}", data)
    BB->>IPL_PR: Put("{prID}:{issueID}", data)
    Note over BB: 单次 db.Update 事务
    BB-->>Caller: nil
```

GetIssuePRLinksByIssue 使用 `BucketForEachPrefix(BucketIssuePRLinks, issueID + ":", fn)` 高效遍历；GetIssuePRLinksByPR 同样使用前缀遍历在反向 bucket 中查找。

### 10.2 PutPRDependency 双向依赖

`PutPRDependency` 在 `bbolt_core.go:401-412` 中实现，使用 `{prID}:{dependsOnPRID}` 为正向 key，`{dependsOnPRID}:{prID}` 为反向 key：

| 方法 | Bucket | 前缀 | 语义 |
|------|--------|------|------|
| GetPRDependenciesByPR | pr_dependencies | `{prID}:` | PR 依赖了哪些上游 |
| GetPRDependentsByPR | pr_dependents | `{prID}:` | 哪些下游依赖此 PR |

二者都在同一个 `db.Update` 事务中完成写入，保证一致性。MongoDB 实现通过 `{pr_id: 1}` 和 `{depends_on_pr_id: 1}` 双索引实现同样的查询效率。

### 10.3 PutPRTemplate 组合键

`PutPRTemplate` 在 `bbolt_core.go:442-449` 中使用 `{repoGroup}:{platform}` 作为复合 key，例如 `"team-a:github"`。`GetPRTemplate` 通过 `Get(BucketPRTemplates, key)` 读取后 `json.Unmarshal` 为 `*models.PRTemplate`。模板包含 `HasChecklist` 布尔字段，用于检测 PR 描述体中的 checklist 完成情况。

### 10.4 PR Stack CRUD

`PRStack` 的完整 CRUD 操作在 `bbolt_core.go:464-499`：

```mermaid
flowchart LR
    subgraph PRStack CRUD
        PS_PUT["PutPRStack(stack)\nkey=stack.ID"] --> PS_GET["GetPRStack(id)\nGet + Unmarshal"]
        PS_GET --> PS_LIST["ListPRStacks()\nForEach + Unmarshal\n过滤无效"]
        PS_LIST --> PS_DEL["DeletePRStack(id)\n直接 Delete"]
    end
```

- `PutPRStack`: `b.Put(BucketPRStacks, stack.ID, data)` 覆盖写入
- `GetPRStack`: `Get(BucketPRStacks, id)` + `json.Unmarshal`
- `ListPRStacks`: `ForEach(BucketPRStacks, fn)` 遍历全部，跳过 Unmarshal 失败的条目
- `DeletePRStack`: `Delete(BucketPRStacks, id)` 直接删除

### 10.5 bbolt 初始化关键参数

```
bbolt.Open(dbPath, 0600, &bbolt.Options{Timeout: 30 * time.Second})
```

- **Timeout=30s**: 文件锁等待超时，防止多个进程同时打开同一 .db 文件导致死锁
- **FileMode=0600**: 仅属主可读写，数据库包含敏感数据（Token hash、API Key 等）
- **FreelistType**: 默认为 hashmap freelist，可切换为 `FreelistArrayType` 提升数据库文件回收效率（在大规模写入场景下）

---

## 11. MongoDB 其他方法实现

### 11.1 Issue-PR 链接的 MongoDB 实现

`mongoStorage.PutIssuePRLink` 在 `mongo_core.go:375-400` 中使用 BSON 文档结构。正向文档 `_id = {issueID}:{prID}`，反向文档 `_id = {prID}:{issueID}`。GetIssuePRLinksByIssue 使用 `Find(ctx, bson.M{"issue_id": issueID})` 查询，利用 MongoDB 的 `idx_ipl_pr_id` 索引（`{pr_id: 1}`）加速 PR 维度的查询。

### 11.2 PR 依赖的 MongoDB 实现

`mongoStorage.PutPRDependency` 在 `mongo_core.go:440-456` 中使用单一集合 `BucketPRDependencies`，但通过两个索引键支持双向查询：

```go
// 正向查询: 按 pr_id 过滤
cursor, err := s.coll(BucketPRDependencies).Find(ctx, bson.M{"pr_id": prID})
// 反向查询: 按 depends_on_pr_id 过滤
cursor, err := s.coll(BucketPRDependencies).Find(ctx, bson.M{"depends_on_pr_id": prID})
```

MongoDB 原生索引 `idx_pr_dep_on`（`{depends_on_pr_id: 1}`）确保反向查询不会触发全集合扫描。

### 11.3 PR 模板和 Stack 的 MongoDB 实现

PR 模板和 PR Stack 在 MongoDB 中采用一致的"先 InsertOne，冲突时 ReplaceOne"模式：

```go
_, err := s.coll(bucket).InsertOne(ctx, doc)
if err != nil {
    _, err = s.coll(bucket).ReplaceOne(ctx, bson.M{"_id": doc["_id"]}, doc, options.Replace().SetUpsert(true))
}
```

这种模式比直接 Upsert 更明确地区分新建和更新操作，并在 InsertOne 成功时减少一次查询开销。

### 11.4 MongoDB Context 超时矩阵

| 方法组 | 超时 | 说明 |
|--------|------|------|
| Put/Get/Delete/PutAPIKey/GetAPIKey 等点操作 | 10s | 单文档操作 |
| ForEach/ForEachPrefix/BucketForEachPrefix 遍历 | 60s | 批量光标遍历 |
| Ping | 5s | 连通性检测 |
| Close/Disconnect | 10s | 优雅关闭连接 |

---

## 12. 双重写入与数据一致性

### 12.1 事务边界对比

| 方法 | 写入操作数 | bbolt 原子性 | MongoDB 原子性 |
|------|-----------|-------------|---------------|
| PutPRWithIndex | 1 主记录 + 2 索引 | ✅ 单 db.Update | ❌ 三个独立操作 |
| AppendAuditLogEx | 1 日志 + 5 索引 | ✅ 单 db.Update | ❌ 六个独立操作 |
| PutIssuePRLink | 2 个 bucket | ✅ 单 db.Update | ❌ 两个独立操作 |
| PutPRDependency | 2 个 bucket | ✅ 单 db.Update | ❌ 两个独立操作 |

bbolt 的全局写锁保证了多 bucket 写入的事务性。MongoDB 缺乏跨文档事务支持（未启用副本集事务），但应用层的幂等设计确保了最终一致性——所有 PUT 操作都是覆盖写入，重放不会产生重复数据。

### 12.2 幂等性保障

所有 PUT 操作均为幂等设计：

- **bbolt**: `b.Put(key, value)` 直接覆盖旧值
- **MongoDB**: `ReplaceOne with Upsert` 覆盖已有文档
- **索引**: 索引 bucket/collection 同样是覆盖语义，重复写入同一索引条目不会产生重复数据

---

## 13. 跨空间依赖与升级规则

### 13.1 CrossSpaceDep 设计

`cross_space_deps` bucket 的 key 格式为 `{sourcePRID}:{targetPRID}`，value 为 `CrossSpaceDep` JSON。当两个属于不同团队空间的 PR 存在依赖关系时，系统通过此 bucket 协调跨空间的合并顺序：

```
sourcePRID = "space-A-pr-123"
targetPRID = "space-B-pr-456"
key = "space-A-pr-123:space-B-pr-456"
```

### 13.2 EscalationRules 工作流

`escalation_rules` bucket 存储 PR 的升级状态，key 可以是 `{prID}`（针对特定 PR）或 `"default"`（全局默认配置）：

```json
{
  "level": "operator",
  "last_escalation": "2026-05-15T10:00:00Z"
}
```

升级规则触发机制：
1. PR 在合并队列中等待超过预设时间
2. 系统检查 `escalation_rules` 中的升级等级
3. 如果 `last_escalation` 超过冷却期，触发下一级通知
4. 升级链：`viewer → operator → admin`
5. 通知途径：根据空间配置的通知渠道发送升级告警

---

## 14. 性能优化总结

### 14.1 索引策略对比

| 策略 | bbolt | MongoDB |
|------|-------|---------|
| PR 主键 | 应用层索引 bucket | 原生唯一索引 `{id: 1}` |
| PR 仓库组+编号 | 应用层索引 bucket | 原生唯一复合索引 `{repo_group: 1, pr_number: 1}` |
| 前缀遍历 | Cursor.Seek O(log n) | `$regex` O(n) |
| 审计日志多维 | 手动 5 维索引 key | 手动 audit_log_index collection |
| 查询性能 | 读 O(log n) + 一次 Get | 原生索引 O(log n) |

### 14.2 Writer Actor 吞吐量分析

Writer Actor 通道容量为 256，在突发写入场景下起到削峰填谷的作用：

- **平均延迟**: 串行化带来的额外延迟约 <100μs（bbolt Update 本身约 50-200μs）
- **背压**: 当 channel 满时，生产者 goroutine 阻塞等待，自然形成背压
- **批量收益**: 多个写入请求在 channel 中排队，bbolt 的 B+tree 批量写入可以减少磁盘回写次数
