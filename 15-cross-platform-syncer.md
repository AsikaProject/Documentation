# 跨平台同步器

## 1. Syncer 结构

位于 `daemon/syncer/syncer.go`。

```go
type Syncer struct {
    cfg          *models.Config
    clients      map[platforms.PlatformType]platforms.PlatformClient
    syncLocks    sync.Map     // per-repo-group 互斥锁
    notifyFn     func(title, body string)
    recordWriter SyncRecordWriter
}
```

- `syncLocks` — `sync.Map`，key = repoGroup，value = `*sync.Mutex`，防止同一 repo group 的并发同步
- `notifyFn` — 同步失败时的通知回调，由 consumer 注入 `handlers.SendNotificationSync`
- `recordWriter` — 同步记录写入器，由 consumer 通过 `SyncRecordWriter` 接口注入（经过 Writer Actor 串行化）

---

## 2. 同步触发

### SyncOnMerge

`SyncOnMerge(ctx, pr)` 是同步的入口，由 Consumer 的 `handlePRMerged` 在 Worker Pool 中调用。

流程：
1. 获取 RepoGroup，检查模式是否为 `"multi"`
2. 获取 per-repo-group 互斥锁
3. 准备 repo 目录（bare cache 或 temp dir）
4. `openOrClone` 打开克隆
5. `FetchRemote` 获取最新数据
6. `preSyncConflictCheck` 预检冲突
7. `syncDefaultBranch` 同步默认分支
8. `syncAllBranches`（可选，`branch_sync = "all"`）
9. `syncAllTags`（可选，`sync_tags = true`）
10. `syncPRState`（可选，`sync_pr_state = true`）
11. 发布 `EventSyncCompleted`

### 目录准备

```go
func (s *Syncer) prepareRepoDir(pr *models.PRRecord, group *models.RepoGroup) (string, bool, error)
```

- 当 `[git] repo_clone_path` 设置时 → 返回持久化路径 `{repo_clone_path}/sync-{safeName}`，无需 cleanup
- 未设置时 → 创建临时目录，需要 cleanup

---

## 3. 两阶段 Cherry-Pick

位于 `daemon/syncer/retry.go`。

```go
func (s *Syncer) cherryPickWithRetry(gitRepo *git.Repository, commitSHA string, pr *models.PRRecord, branch, sourceToken string) error
```

### 第一阶段：标准 Cherry-Pick（3 次，指数退避）

```
Attempt 1: 标准 CherryPick
  → 成功? 返回
  → 冲突? 等待 2s（syncRetryBaseDelay * 2^0）
Attempt 2: 标准 CherryPick（先 Fetch 更新）
  → 冲突? 等待 4s（syncRetryBaseDelay * 2^1）
Attempt 3: 标准 CherryPick（先 Fetch 更新）
  → 冲突? 进入第二阶段
```

- 每次重试前执行 `gitutil.FetchRemote` 获取最新提交
- `syncMaxRetries = 3`，`syncRetryBaseDelay = 2s`
- 非冲突错误直接返回，不重试

### 第二阶段：Merge-Diff 回退

当标准 CherryPick 失败后：

1. `checkoutBranchForRetry` → Fetch + Checkout 分支
2. `CherryPickMergeDiff` → 仅应用 parent1→merge 的 diff

```
标准 CherryPick × 3 都失败
       │
       ▼
  fetch + checkout branch
       │
       ▼
  CherryPickMergeDiff (只应用 merge-introduced 变更)
       │
       ▼
  成功? 返回  失败? 返回最终错误
```

### Mermaid 图

```mermaid
graph TD
    Start[开始 Cherry-Pick] --> Attempt1[Attempt 1: CherryPick]
    Attempt1 -->|成功| Success[返回成功]
    Attempt1 -->|冲突| Wait2[等待 2s + Fetch]
    Wait2 --> Attempt2[Attempt 2: CherryPick]
    Attempt2 -->|成功| Success
    Attempt2 -->|冲突| Wait4[等待 4s + Fetch]
    Wait4 --> Attempt3[Attempt 3: CherryPick]
    Attempt3 -->|成功| Success
    Attempt3 -->|冲突| Fallback[回退: Merge-Diff]
    Fallback --> Checkout[fetch + checkout]
    Checkout --> DiffApply[CherryPickMergeDiff]
    DiffApply -->|成功| Success
    DiffApply -->|失败| Fail[返回失败]

    style Success fill:#4a9,color:#fff
    style Fail fill:#e44,color:#fff
    style Fallback fill:#e94,color:#fff
```

---

## 4. 强制推送

所有 push 操作使用 `Force: true`：

```go
opts := &git.PushOptions{
    RefSpecs: []gogitconfig.RefSpec{...},
    Force:    true,
}
```

跨平台同步是确定性覆盖操作，目标是与源平台完全一致。

---

## 5. 裸仓库缓存

当配置 `[git] repo_clone_path` 时使用持久化裸仓库：

- 首次：`git clone --bare` 到 `{repo_clone_path}/sync-{safeName}`
- 后续：`git PlainOpen` 打开已有 bare repo + `git fetch` 更新
- 避免每次同步都完整克隆，大幅减少同步时间

未配置时使用 temp dir + 事后 cleanup。

---

## 6. 四种同步模式

### 6.1 默认分支同步

- checkout 到 `group.DefaultBranch`
- 可选执行 `pre-sync` hook
- `cherryPickWithRetry` 合并提交
- `pushBranchToTargets` 推送到所有目标平台

### 6.2 全分支同步（branch_sync = "all"）

```go
func (s *Syncer) syncAllBranches(gitRepo *git.Repository, pr *models.PRRecord, group *models.RepoGroup) error
```

- `git for-each-ref` 枚举所有分支（除 HEAD）
- 遍历每个分支，checkout 后 force push 到所有目标
- 部分失败不中断整体流程，记录失败分支列表

### 6.3 标签同步（sync_tags = true）

```go
func (s *Syncer) syncAllTags(gitRepo *git.Repository, pr *models.PRRecord, group *models.RepoGroup) error
```

- `git for-each-ref` 枚举所有标签
- 标签不可变，直接 force push
- 部分失败记录

### 6.4 PR 状态同步（sync_pr_state = true）

详见第 7 节。

---

## 7. PR 状态同步

位于 `daemon/syncer/pr_state.go`。当配置 `sync_pr_state = true` 时，在 git 同步成功后执行。

### preSyncConflictCheck

同步开始前（**git 操作之前**）检查目标平台是否存在相同 head branch 的 PR：

```go
func (s *Syncer) preSyncConflictCheck(ctx context.Context, pr *models.PRRecord, group *models.RepoGroup)
```

- 获取源 PR 的 BranchInfo（head/base branch）
- 列出目标平台 open PRs
- 匹配 head branch → 发出 warn 日志 + 通知告警
- **dabao1955 场景**: 如果目标平台有 PR 使用了相同的 head branch，同步 merge commit 可能导致该 PR 的变更被静默覆盖

### syncPRState

git 同步成功后，在目标平台自动合并或关闭对应的 PR：

```go
func (s *Syncer) syncPRState(ctx context.Context, pr *models.PRRecord, group *models.RepoGroup)
```

1. `fetchBranchInfo` 获取源 PR 分支信息
2. `findTargetPR` 在目标平台按 head branch + base branch 匹配寻找对应 PR
3. `MergePR` 优先合并目标 PR
4. 合并失败 → `ClosePR` 兜底关闭
5. 30s context timeout 防止阻塞

---

## 8. 7 个目标平台

`getTargetPlatforms` 返回所有配置的目标平台（排除源平台、跳过空配置）：

| 平台 | 常量 | 配置字段 |
|------|------|---------|
| GitHub | `github` | `group.GitHub` |
| GitLab | `gitlab` | `group.GitLab` |
| Gitea | `gitea` | `group.Gitea` |
| Forgejo | `forgejo` | `group.Forgejo` |
| Codeberg | `codeberg` | `group.Codeberg` |
| Bitbucket | `bitbucket` | `group.Bitbucket` |
| Gerrit | `gerrit` | `group.Gerrit` |

URL 生成基于各平台的 base URL 配置，GitHub/Codeberg/Bitbucket 使用固定域名，GitLab/Gitea/Forgejo 使用可配置 base URL，Gerrit 使用 `cfg.Tokens.Gerrit.URL`。

---

## 9. 事件发布

| 事件 | 时机 |
|------|------|
| `EventSyncCompleted` | 全部同步成功 |
| `EventSyncFailed` | cherry-pick 失败或 push 部分/全部失败 |

Consumer 中 `EventSyncCompleted` 记录 info 日志，`EventSyncFailed` 记录 error 日志（含 Payload 中的错误信息）。

---

## 10. 同步记录

所有同步尝试写入 `sync_history` bucket（bbolt）。

```go
type SyncRecord struct {
    ID             string    // uuid
    PRID           string
    RepoGroup      string
    SourcePlatform string
    TargetPlatform string
    Branch         string
    CommitSHA      string
    Status         string    // "success" / "failed"
    ErrorMessage   string
    Timestamp      time.Time
}
```

写入通过 `recordSync()` 调用，优先使用 `recordWriter`（经过 Writer Actor 串行化），兜底直接 `db.Put`。

---

## 11. 分支删除同步

`SyncBranchDeletion(repoGroup, sourcePlatform, branch)` 将分支删除操作同步到所有目标平台：

```go
func (s *Syncer) SyncBranchDeletion(repoGroup, sourcePlatform, branch string)
```

- 检查 RepoGroup 模式是否为 `"multi"`
- 遍历目标平台，调用 `client.DeleteBranch`
- 重试 3 次，指数退避，仅 transient 错误可重试
- 非 transient 错误直接 break

---

## 12. 长田修复

**Bug**: `GetRepoGroupByName` 和 `GetRepoGroups` 在 TOML 反序列化时曾静默丢弃 `Gerrit` 字段，导致 Gerrit 平台在同步器和队列系统中始终为空。

**修复**: 正确映射 `Gerrit` 字段到 `RepoGroup.Gerrit`，确保 `getTargetPlatforms` 能正确识别并包含 Gerrit 目标。

```go
// 修复前: Gerrit 字段在反序列化时丢失
// 修复后: Gerrit 字段正确映射
targets := []struct {
    name string
    repo string
}{
    // ...
    {"gerrit", group.Gerrit},  // 现在能正确读取
}
```
