# 跨平台同步器

## 概述

跨平台同步器（Cross-Platform Syncer）是 Asika 的核心功能之一，用于在 PR 合并后将代码变更同步到所有配置的目标平台。它采用 Cherry-Pick 策略确保只有目标 commit 被移植，使用裸仓库缓存提升性能，支持默认分支、全分支、标签和 PR 状态四种同步模式，覆盖 GitHub、GitLab、Gitea、Forgejo、Codeberg、Bitbucket 和 Gerrit 全部 7 个平台。

---

## 一、Syncer 结构

### 1.1 核心结构

定义在 `daemon/syncer/syncer.go`：

```go
type Syncer struct {
    cfg          *models.Config
    clients      map[platforms.PlatformType]platforms.PlatformClient
    syncLocks    sync.Map          // 每个仓库组的互斥锁
    notifyFn     func(title, body string)  // 失败通知回调
    recordWriter SyncRecordWriter  // 同步记录写入器
}
```

| 字段 | 类型 | 作用 |
|------|------|------|
| `syncLocks` | `sync.Map` | 每个 `repoGroup` 一个 `*sync.Mutex`，防止同一 repo group 并行同步 |
| `notifyFn` | `func(title, body string)` | 同步失败时调用，通过 notifier 系统发通知 |
| `recordWriter` | `SyncRecordWriter` | 持久化同步历史记录，可注入 Writer Actor |

### 1.2 锁机制

```go
func (s *Syncer) getOrCreateLock(repoGroup string) *sync.Mutex {
    actual, _ := s.syncLocks.LoadOrStore(repoGroup, &sync.Mutex{})
    return actual.(*sync.Mutex)
}
```

`SyncOnMerge` 入口处加锁：

```go
mu := s.getOrCreateLock(pr.RepoGroup)
mu.Lock()
defer mu.Unlock()
```

确保同一个仓库组不会并发同步，但不同仓库组的同步可以并行。

### 1.3 SyncRecordWriter 接口

```go
type SyncRecordWriter interface {
    WriteSyncRecord(recordID string, data []byte) error
}
```

Consumer 通过 `syncRecordWriter` 适配器将 Syncer 的写入请求路由到 Writer Actor：

```go
type syncRecordWriter struct {
    writer *writerActor
}

func (w *syncRecordWriter) WriteSyncRecord(recordID string, data []byte) error {
    return w.writer.write(recordID, data, "", "", 0)
}
```

---

## 二、同步触发流程

### 2.1 SyncOnMerge — 总入口

当 `handlePRMerged` 收到 `pr_merged` 事件时，异步调用 `Syncer.SyncOnMerge()`（超时 10 分钟）。

```mermaid
flowchart TD
    A[PR merged event] --> B{group.Mode == "multi"?}
    B -->|否| C[return nil<br/>跳过同步]
    B -->|是| D[getOrCreateLock<br/>加互斥锁]

    D --> E[prepareRepoDir]
    E --> F{RepoClonePath 设置?}
    F -->|是| G[使用持久化裸仓库路径]
    F -->|否| H[创建临时目录]
    
    G --> I[openOrClone]
    H --> I
    I --> J[克隆或打开仓库]

    J --> K[FetchRemote origin]
    K --> L[preSyncConflictCheck<br/>dabao1955 检查]

    L --> M[syncDefaultBranch<br/>Cherry-Pick + Push]
    M --> N{branch_sync 配置?}
    N -->|是| O[syncAllBranches]
    N -->|否| P[...]

    O --> Q{sync_tags 配置?}
    Q -->|是| R[syncAllTags]

    R --> S{sync_pr_state 配置?}
    S -->|是| T[syncPRState<br/>合并/关闭目标 PR]

    T --> U[Publish EventSyncCompleted]
    U --> V[记录同步记录]
    V --> W[解锁, 返回 nil]

    style A fill:#3498db,color:#fff
    style M fill:#e74c3c,color:#fff
    style U fill:#2ecc71,color:#fff
```

### 2.2 详细流程

#### Step 1: 验证仓库模式

```go
if group.Mode != "multi" {
    slog.Info("skipping sync: repo group not in multi mode", "repo_group", pr.RepoGroup)
    return nil
}
```

仅 `mode = "multi"` 的仓库组执行跨平台同步。

#### Step 2: 加锁

使用 `sync.Map` 管理的每个仓库组独立互斥锁，防止并发同步。

#### Step 3: 准备仓库目录

```go
func (s *Syncer) prepareRepoDir(pr *models.PRRecord, group *models.RepoGroup) (string, bool, error) {
    if s.cfg.Git.RepoClonePath != "" {
        safeName := strings.ReplaceAll(pr.RepoGroup, "/", "_")
        return filepath.Join(s.cfg.Git.RepoClonePath, "sync-"+safeName), false, nil
    }
    dir, err := gitutil.CreateTempWorkdir("asika-sync-")
    return dir, true, nil
}
```

- 有 `RepoClonePath`：使用持久化路径（不需清理）
- 无 `RepoClonePath`：创建临时目录（需清理）

#### Step 4: 打开或克隆仓库

```go
func (s *Syncer) openOrClone(repoDir string, pr *models.PRRecord, group *models.RepoGroup) (*git.Repository, error) {
    if s.cfg.Git.RepoClonePath != "" {
        if _, err := os.Stat(repoDir); os.IsNotExist(err) {
            git.PlainClone(repoDir, true, &git.CloneOptions{URL: sourceURL, Auth: auth})
        }
        return git.PlainOpen(repoDir)
    }
    return gitutil.CloneOrOpen(repoDir, sourceURL, sourceToken)
}
```

裸仓库模式下，首次克隆后后续通过 `git fetch` 更新。

#### Step 5: FetchRemote

```go
if err := gitutil.FetchRemote(gitRepo, "origin", sourceToken); err != nil {
    slog.Warn("fetch failed, continuing", "error", err)
}
```

获取源平台最新数据。失败不阻断同步（可能已包含足够数据）。

#### Step 6: preSyncConflictCheck

检查目标平台是否存在与源 PR 相同 head branch 的开放 PR（dabao1955 场景）。详见第七节。

#### Step 7: syncDefaultBranch

Cherry-Pick 合并 commit 到默认分支 → 推送到所有目标。

#### Step 8: syncAllBranches（可选）

枚举所有分支，逐分支 force push 到所有目标。

#### Step 9: syncAllTags（可选）

枚举所有标签，逐标签 force push 到所有目标。

#### Step 10: syncPRState（可选）

自动合并或关闭目标平台对应 PR。

#### Step 11: 发布事件

```go
events.PublishPR(events.EventSyncCompleted, pr.RepoGroup, pr.Platform, pr, nil)
```

---

## 三、两阶段 Cherry-Pick

### 3.1 概述

Cherry-Pick 是跨平台同步的核心操作。系统使用**两阶段策略**：先尝试标准 Cherry-Pick，如果失败则回退到 Merge-Diff 方式。每个阶段最多重试 3 次（指数退避）。定义在 `daemon/syncer/retry.go`。

### 3.2 完整重试策略

```mermaid
flowchart TD
    A[cherryPickWithRetry] --> B[attempt=0]

    B --> C{attempt < 3?}
    C -->|否| D[所有重试耗尽<br/>进入第 2 阶段]

    C -->|是| E{attempt > 0?}
    E -->|是| F[指数退避 delay=2s*(2^attempt-1)]
    F --> G[FetchRemote 源平台]
    G --> H[...]
    E -->|否| H

    H --> I[gitutil.CherryPick<br/>标准 Cherry-Pick]
    I --> J{成功?}
    J -->|是| K[return nil ✓]
    J -->|否| L{isConflictError?}
    L -->|是| M[attempt++, 继续下一轮]
    L -->|否| N[返回非冲突错误<br/>×]

    D --> O[第 2 阶段: Merge-Diff 回退]
    O --> P[checkoutBranchForRetry<br/>Fetch + Checkout]
    P --> Q[gitutil.CherryPickMergeDiff<br/>仅应用 parent1→merge 差异]
    Q --> R{成功?}
    R -->|是| S[return nil ✓]
    R -->|否| T[返回最终错误 ×]

    style F fill:#f39c12,color:#fff
    style O fill:#e74c3c,color:#fff
```

```go
func (s *Syncer) cherryPickWithRetry(gitRepo *git.Repository, commitSHA string,
    pr *models.PRRecord, branch, sourceToken string) error {

    var lastErr error
    // 阶段 1: 标准 Cherry-Pick
    for attempt := 0; attempt < syncMaxRetries; attempt++ {
        if attempt > 0 {
            delay := syncRetryBaseDelay * time.Duration(1<<uint(attempt-1))
            time.Sleep(delay)
            gitutil.FetchRemote(gitRepo, "origin", sourceToken)
        }
        if err := gitutil.CherryPick(gitRepo, commitSHA); err != nil {
            lastErr = err
            if isConflictError(err) {
                continue  // 冲突，尝试再次
            }
            return err  // 非冲突错误，立即返回
        }
        return nil  // 成功
    }

    // 阶段 2: Merge-Diff 回退
    s.checkoutBranchForRetry(gitRepo, branch, sourceToken)
    if err := gitutil.CherryPickMergeDiff(gitRepo, commitSHA); err != nil {
        return fmt.Errorf("merge-diff also failed: %w", err)
    }
    return nil
}
```

### 3.3 指数退避

| Attempt | Delay | 累计等待 |
|---------|-------|---------|
| 0 | 0 | 0 |
| 1 | 2s | 2s |
| 2 | 4s | 6s |

```go
delay := syncRetryBaseDelay * time.Duration(1<<uint(attempt-1))
// attempt=1 → 2s
// attempt=2 → 4s
```

每次重试前重新 fetch，确保获取最新数据。

### 3.4 阶段 1: 标准 Cherry-Pick

```go
gitutil.CherryPick(gitRepo, commitSHA)
```

使用 go-git 的 `CherryPick` 操作，将指定 commit 应用到当前 HEAD。它是**硬重置式**的：将工作树完全重置为 commit 的状态后应用。

**适用场景**：目标分支的代码与源分支差异不大，commit 可以直接应用。

### 3.5 阶段 2: Merge-Diff 回退

当标准 Cherry-Pick 在 3 次重试后仍然失败（通常因为复杂冲突），系统切换到 Merge-Diff 模式：

```go
gitutil.CherryPickMergeDiff(gitRepo, commitSHA)
```

Merge-Diff 的核心思路：合并 commit（merge commit）有两个 parent。`CherryPickMergeDiff` 只计算 **parent1（base）到 merge commit** 的差异（即合并引入的变更），然后以补丁形式应用到目标分支。这避免了标准 Cherry-Pick 在处理包含多个 base commit 变更的 merge commit 时产生的冲突。

```mermaid
flowchart LR
    subgraph 标准 Cherry-Pick
        M[merge commit] --> CP[CherryPick M]
        CP -->|冲突| CPF[失败]
        CP -->|成功| CPS[✓]
    end

    subgraph Merge-Diff 回退
        P1[parent1<br/>base] --> DIFF[git diff parent1 M]
        M --> DIFF
        DIFF --> PATCH[应用差异补丁]
        PATCH --> OK[✓]
    end
```

**适用场景**：标准 Cherry-Pick 因复杂历史冲突失败时，仅取合并引入的变更。

### 3.6 冲突检测

```go
func isConflictError(err error) bool {
    if err == nil { return false }
    msg := strings.ToLower(err.Error())
    return strings.Contains(msg, "conflict") ||
        strings.Contains(msg, "merge conflict") ||
        strings.Contains(msg, "cherry-pick conflict") ||
        strings.Contains(msg, "non-fast-forward") ||
        strings.Contains(msg, "rejected") ||
        strings.Contains(msg, "failed to push")
}
```

### 3.7 暂时性错误

```go
func isTransientError(err error) bool {
    msg := strings.ToLower(err.Error())
    return strings.Contains(msg, "timeout") ||
        strings.Contains(msg, "connection refused") ||
        strings.Contains(msg, "connection reset") ||
        strings.Contains(msg, "temporary failure") ||
        strings.Contains(msg, "rate limit") ||
        strings.Contains(msg, "eof") ||
        strings.Contains(msg, "no such host")
}
```

短暂性错误用于 `pushWithRetry` 和 `pushRef`，这些操作中遇到网络错误就重试，非短暂错误则立即返回。

### 3.8 Push 重试

```mermaid
flowchart TD
    A[pushWithRetry] --> B[attempt=0]
    B --> C{attempt < 3}
    C -->|否| D[return error<br/>3次都失败]
    C -->|是| E{attempt > 0?}
    E -->|是| F[指数退避 delay]
    F --> G[...]
    E -->|否| G
    G --> H[gitutil.Push<br/>force push]
    H --> I{成功?}
    I -->|是| J[return nil]
    I -->|否| K{isTransientError?}
    K -->|是| L[attempt++, 重试]
    K -->|否| M[return 非短暂错误]
```

所有 push 操作都使用 `Force: true`：

```go
opts := &git.PushOptions{
    RefSpecs: []gogitconfig.RefSpec{gogitconfig.RefSpec(refSpec)},
    Force:    true,
}
```

跨平台同步是确定性覆盖操作，目标应完全匹配源。

---

## 四、裸仓库缓存

### 4.1 机制

当配置 `[git] repo_clone_path` 时，Syncer 使用持久化裸仓库而非临时目录：

```
[git]
repo_clone_path = "/var/data/asika/repos"
```

```go
safeName := strings.ReplaceAll(pr.RepoGroup, "/", "_")
repoDir = filepath.Join(repoClonePath, "sync-" + safeName)
```

对应于：
- 仓库组 `myorg/myrepo` → 目录 `/var/data/asika/repos/sync-myorg_myrepo`
- 仓库组 `linux/kernel` → 目录 `/var/data/asika/repos/sync-linux_kernel`

### 4.2 生命周期

```mermaid
flowchart TD
    A[首次同步] --> B[目录不存在]
    B --> C[git clone --bare<br/>完整克隆]
    C --> D[git fetch 更新]
    D --> E[后续同步]

    E --> F[目录已存在]
    F --> G[git fetch origin<br/>增量更新]
    G --> H[同步操作]

    H --> I{再次同步?}
    I -->|是| F

    style C fill:#e74c3c,color:#fff
    style G fill:#2ecc71,color:#fff
```

### 4.3 性能对比

| 模式 | 首次 | 第 N 次同步 |
|------|------|-------------|
| 临时目录 | 完整 clone（全量） | 完整 clone（全量） |
| 裸仓库缓存 | 完整 clone（全量） | git fetch（增量） |

对于频繁同步的仓库组，裸仓库缓存可以从分钟级降低到秒级。

### 4.4 清理

裸仓库模式下 `prepareRepoDir` 返回 `cleanup=false`，不会自动删除。管理员可以手动清理 `/var/data/asika/repos/` 目录。

---

## 五、4 种同步模式

### 5.1 默认分支同步

**配置**：总是执行，不可禁用。

```mermaid
flowchart TD
    A[syncDefaultBranch] --> B[git checkout default_branch]
    B --> C{有 HookPath?}
    C -->|是| D[执行 pre-sync hook]
    C -->|否| E[...]
    D --> E
    E --> F[cherryPickWithRetry<br/>merge commit → default branch]
    F --> G{成功?}
    G -->|否| H[notifySyncFailure]
    H --> I[Publish EventSyncFailed]
    I --> J[return error]
    G -->|是| K[pushBranchToTargets]
    K --> L[遍历所有目标平台]
    L --> M[AddRemote target-N]
    M --> N[pushWithRetry<br/>force push]
    N --> O[recordSync<br/>记录结果]
    O --> P{还有目标?}
    P -->|是| L
    P -->|否| Q[return nil]

    style F fill:#f39c12,color:#fff
    style N fill:#3498db,color:#fff
```

**Hook 支持**：

```go
if group.HookPath != "" {
    hookRunner := hooks.NewRunner(group.HookPath)
    hookRunner.Run("pre-sync", "", "", pr.MergeCommitSHA, "refs/heads/"+group.DefaultBranch)
}
```

在 Cherry-Pick 之前执行自定义 hook，可用于准入检查、自定义处理等。

### 5.2 全分支同步

**配置**：`[[repo_groups]] branch_sync = "all"`

```mermaid
flowchart TD
    A[syncAllBranches] --> B[git.Branches<br/>枚举所有引用]
    B --> C[过滤: name != "HEAD"]
    C --> D[遍历 branches]
    
    D --> E[git checkout branch]
    E --> F[遍历目标平台]
    
    F --> G[AddRemote target-N]
    G --> H[pushRef<br/>refs/heads/branch]
    H --> I{push 成功?}
    I -->|是| J[recordSync success]
    I -->|否| K[recordSync failed]
    K --> L[标记失败]
    
    L --> M{还有目标?}
    M -->|是| F
    M -->|否| N{还有分支?}
    N -->|是| D
    N -->|否| O{有失败?}
    O -->|是| P[return error<br/>列出失败分支]
    O -->|否| Q[return nil]

    style H fill:#3498db,color:#fff
```

功能：将源平台上所有分支（除 HEAD）force push 到每个目标平台。常用于镜像仓库场景。

### 5.3 标签同步

**配置**：`[[repo_groups]] sync_tags = true`

```mermaid
flowchart TD
    A[syncAllTags] --> B[git.Tags<br/>枚举所有引用]
    B --> C[遍历 tags]
    
    C --> D[遍历目标平台]
    
    D --> E[pushRef<br/>refs/tags/tag]
    E --> F{成功?}
    F -->|是| G[recordSync success]
    F -->|否| H[recordSync failed]
    
    H --> I{还有目标?}
    I -->|是| D
    I -->|否| J{还有标签?}
    J -->|是| C
    J -->|否| K{有失败?}
    K -->|是| L[return error<br/>列出失败标签]
    K -->|否| M[return nil]

    style E fill:#3498db,color:#fff
```

标签是不可变的，不需要冲突解决，直接 force push。标签同步与分支同步独立控制。

### 5.4 PR 状态同步

**配置**：`[[repo_groups]] sync_pr_state = true`

```mermaid
flowchart TD
    A[syncPRState] --> B{sync_pr_state?}
    B -->|否| X[跳过]
    B -->|是| C[fetchBranchInfo]
    C --> D{BranchInfo 获取成功?}
    D -->|否| X
    D -->|是| E[遍历目标平台]
    
    E --> F[findTargetPR<br/>按 head+base branch 匹配]
    F --> G{找到开放 PR?}
    G -->|否| H[跳过目标]
    G -->|是| I[client.MergePR<br/>先尝试合并]
    I --> J{合并成功?}
    J -->|是| K[日志记录]
    J -->|否| L[client.ClosePR<br/>回退到关闭]
    L --> M{关闭成功?}
    M -->|是| K
    M -->|否| N[notifySyncFailure<br/>合并+关闭都失败]
    
    K --> O{还有目标?}
    O -->|是| E
    O -->|否| P[完成]

    style I fill:#2ecc71,color:#fff
    style L fill:#e67e22,color:#fff
```

PR 状态同步自动处理目标平台的对应 PR：
1. 优先尝试合并（git 同步成功后，代码已在目标分支上）
2. 合并失败则尝试关闭（至少让 PR 不保持开放状态）
3. 两者都失败则发通知

---

## 六、7 个目标平台

### 6.1 平台枚举

```go
func (s *Syncer) getTargetPlatforms(group *models.RepoGroup, sourcePlatform string) []struct {
    name string
    repo string
} {
    targets := []struct {
        name string
        repo string
    }{
        {"github",   group.GitHub},
        {"gitlab",   group.GitLab},
        {"gitea",    group.Gitea},
        {"forgejo",  group.Forgejo},
        {"codeberg", group.Codeberg},
        {"bitbucket", group.Bitbucket},
        {"gerrit",   group.Gerrit},
    }
    // 排除源平台和空 repo 配置
}
```

### 6.2 平台仓库 URL 映射

| 平台 | URL 格式 | 配置依赖 |
|------|---------|---------|
| GitHub | `https://github.com/{owner}/{repo}.git` | 无 |
| GitLab | `{base}/{owner}/{repo}.git` | `GitLabBaseURL`（默认 gitlab.com） |
| Gitea | `{base}/{owner}/{repo}.git` | `GiteaBaseURL`（默认 gitea.example.com） |
| Forgejo | `{base}/{owner}/{repo}.git` | `ForgejoBaseURL`（默认 forgejo.example.com） |
| Codeberg | `https://codeberg.org/{owner}/{repo}.git` | 无 |
| Bitbucket | `https://bitbucket.org/{owner}/{repo}.git` | 无 |
| Gerrit | `{base}/{repo}` | `Tokens.Gerrit.URL`（必填） |

```go
func (s *Syncer) getRepoURL(platform, repo string) (string, error) {
    parts := strings.Split(repo, "/")
    if len(parts) != 2 {
        return "", fmt.Errorf("invalid repo format %q: expected owner/repo", repo)
    }
    switch platforms.PlatformType(platform) {
    case platforms.PlatformGitHub:
        return fmt.Sprintf("https://github.com/%s/%s.git", parts[0], parts[1]), nil
    case platforms.PlatformGitLab:
        base := s.cfg.GitLabBaseURL
        if base == "" { base = "https://gitlab.com" }
        return fmt.Sprintf("%s/%s/%s.git", strings.TrimSuffix(base, "/"), parts[0], parts[1]), nil
    // ... 各平台类似
    }
}
```

### 6.3 Token 获取

```go
sourceToken := config.GetToken(s.cfg, pr.Platform)      // 源平台 token
targetToken := config.GetToken(s.cfg, target.name)       // 目标平台 token
```

每个平台独立配置认证 token：

```toml
[[repo_groups]]
  name = "myorg"
  github = "myorg/repo"
  gitlab = "myorg/repo"
  gerrit = "myorg/repo"

  [[repo_groups.targets]]
    platform = "github"
    token = "ghp_xxx..."
```

---

## 七、同步记录

### 7.1 SyncRecord 结构

```go
type SyncRecord struct {
    ID             string    // UUID
    PRID           string    // 关联 PR ID
    RepoGroup      string
    SourcePlatform string    // 源平台
    TargetPlatform string    // 目标平台
    Branch         string    // 分支名或 "tag:xxx"
    CommitSHA      string    // 同步的 commit SHA
    Status         string    // "success" / "failed"
    ErrorMessage   string    // 错误信息
    Timestamp      time.Time
}
```

### 7.2 记录存储

```go
func (s *Syncer) recordSync(pr *models.PRRecord, branch, targetPlatform, status, errorMsg string) error {
    record := models.SyncRecord{
        ID:        uuid.New().String(),
        // ... 填充字段 ...
    }
    data, _ := json.Marshal(record)

    if s.recordWriter != nil {
        return s.recordWriter.WriteSyncRecord(record.ID, data)  // 通过 Writer Actor
    } else {
        return db.Put(db.BucketSyncHistory, record.ID, data)    // 直接写入
    }
}
```

同步记录存储在 bbolt `BucketSyncHistory` 桶中，每条记录以 UUID 为 key。有两种写入路径：
1. 通过 Writer Actor（Consumer 环境）：串行化写入，避免竞争
2. 直接 `db.Put`（测试或独立运行环境）：直接操作 bbolt

### 7.3 记录覆盖

| 操作 | 记录目标 | 状态 |
|------|---------|------|
| syncDefaultBranch push 到 target-A | `{branch, "target-A", ...}` | "success" | 或 |
| syncDefaultBranch push 失败 | `{branch, "target-A", ...}` | "failed" |
| syncAllBranches 推每个分支 | `{branch, "target-A", ...}` | "success/failed" |
| syncAllTags 推每个标签 | `{"tag:xxx", "target-B", ...}` | "success/failed" |

---

## 八、分支删除同步

### 8.1 触发

当 `handleBranchDeleted` 收到 `branch_deleted` 事件时：

```go
func (c *Consumer) handleBranchDeleted(event events.Event) {
    branch, ok := event.Payload.(string)
    if c.syncer != nil {
        go c.syncer.SyncBranchDeletion(event.RepoGroup, event.Platform, branch)
    }
}
```

### 8.2 实现

```mermaid
flowchart TD
    A[SyncBranchDeletion] --> B[查找 RepoGroup]
    B --> C{mode == multi?}
    C -->|否| D[跳过]
    C -->|是| E[getTargetPlatforms]
    E --> F[遍历目标平台]
    
    F --> G{client 存在?}
    G -->|否| H[跳过]
    G -->|是| I[GetOwnerRepoFromGroup]
    I --> J{owner/repo 有效?}
    J -->|否| H
    J -->|是| K[attempt=0]
    
    K --> L{attempt < 3?}
    L -->|否| M[记录最终错误]
    L -->|是| N{attempt > 0?}
    N -->|是| O[指数退避 delay]
    O --> P[...]
    N -->|否| P
    
    P --> Q[client.DeleteBranch]
    Q --> R{成功?}
    R -->|是| S[日志记录, 继续下一目标]
    R -->|否| T{isTransientError?}
    T -->|是| U[attempt++, 重试]
    T -->|否| V[跳出循环]
    
    M --> W{还有目标?}
    W -->|是| F
    W -->|否| X[完成]

    style Q fill:#e74c3c,color:#fff
```

### 8.3 重试策略

与 push 重试相同：3 次指数退避，仅对短暂错误重试。

```go
for attempt := 0; attempt < syncMaxRetries; attempt++ {
    if attempt > 0 {
        delay := syncRetryBaseDelay * time.Duration(1<<uint(attempt-1))
        time.Sleep(delay)
    }
    if err := client.DeleteBranch(ctx, owner, repo, branch); err != nil {
        lastErr = err
        if isTransientError(err) { continue }
        break  // 非短暂错误，终止
    }
    return  // 成功
}
```

---

## 九、dabao1955 冲突检测

### 9.1 背景

dabao1955 场景：当源 PR A 合并后，同步操作将 A 的变更推送到目标平台。如果目标平台有一个 PR B 使用了与 A 相同的 head branch，那么 B 的变更会被 A 的 merge commit 覆盖（因为 B 基于旧的 base，而 A 的 merge commit 包含了 B 没有的最新内容），导致 B 的变更在目标平台被静默丢弃。

### 9.2 检测流程

`preSyncConflictCheck` 在同步前执行：

```mermaid
flowchart TD
    A[preSyncConflictCheck] --> B[fetchBranchInfo]
    B --> C{BranchInfo?}
    C -->|否| X[跳过]
    C -->|是| D[遍历目标平台]
    
    D --> E[client.ListPRs open]
    E --> F[遍历目标开放 PR]
    
    F --> G{tpr.BranchInfo?}
    G -->|否| H[跳过]
    G -->|是| I{tpr.HeadBranch == source.HeadBranch?}
    I -->|否| H
    I -->|是| J[⚠️ 冲突警告]
    
    J --> K[notifySyncFailure<br/>通知管理员]
    K --> L{还有 PR?}
    L -->|是| F
    L -->|否| M{还有目标?}
    M -->|是| D
    M -->|否| N[完成]

    style J fill:#e74c3c,color:#fff
    style K fill:#f39c12,color:#fff
```

### 9.3 通知内容

```go
slog.Warn("preSyncConflictCheck: target has open PR with same head branch — "+
    "this PR's changes may be silently lost after sync (dabao1955 scenario)",
    "target_pr", tpr.PRNumber, "head_branch", sourceHead, "source_pr", pr.PRNumber)

s.notifySyncFailure(pr, targetPlatform,
    fmt.Sprintf("⚠️ PR #%d on %s has same head branch (%s) as source PR #%d. "+
        "Merging source may cause target PR changes to be lost. "+
        "Consider merging target PR first.",
        tpr.PRNumber, targetPlatform, sourceHead, pr.PRNumber))
```

这是一个**警告而非阻断**——同步仍然继续执行。运维需要人工介入处理目标 PR。

---

## 十、长田修复（Nagata Fix）

### 10.1 问题

在旧版本中，`GetRepoGroupByName` 和 `GetRepoGroups` 函数在解析 TOML 配置时，`Gerrit` 字段被**静默丢弃**。原因是结构体字段映射不正确导致反序列化时 Gerrit 字段被忽略。

### 10.2 修复

```go
// 修复前：Gerrit 字段不被识别，repo 配置丢失
type RepoGroup struct {
    GitHub    string `toml:"github"`
    GitLab    string `toml:"gitlab"`
    Gitea     string `toml:"gitea"`
    // Gerrit string `toml:"gerrit"`  ← 缺失
}

// 修复后：
type RepoGroup struct {
    GitHub    string `toml:"github"`
    GitLab    string `toml:"gitlab"`
    Gitea     string `toml:"gitea"`
    Forgejo   string `toml:"forgejo"`
    Codeberg  string `toml:"codeberg"`
    Bitbucket string `toml:"bitbucket"`
    Gerrit    string `toml:"gerrit"`  // ✓ 正确映射
}
```

### 10.3 影响

修复后：
- 配置了 Gerrit 作为目标平台时可以正确识别
- `getTargetPlatforms` 能正确包含 Gerrit
- `getRepoURL` 能生成 Gerrit 的 clone URL
- Gerrit 的 token 可以通过 `config.GetToken(cfg, "gerrit")` 获取

```go
case platforms.PlatformGerrit:
    base := s.cfg.Tokens.Gerrit.URL
    if base == "" {
        return "", fmt.Errorf("gerrit URL is not configured")
    }
    base = strings.TrimSuffix(base, "/")
    return fmt.Sprintf("%s/%s", base, repo), nil
```

---

## 十一、失败通知

### 11.1 通知流程

```mermaid
flowchart TD
    A[同步失败] --> B[notifySyncFailure]
    B --> C{notifyFn 设置?}
    C -->|否| D[无通知]
    C -->|是| E[构建标题 + 正文]
    E --> F[title: ⚠️ Sync Failed: group#number]
    E --> G[body: PR 标题 / 源平台 / 目标平台 / 原因]
    F --> H[notifyFn(title, body)]
    G --> H
    H --> I[notifier 系统分发<br/>SMTP / Telegram / 自定义]
```

```go
func (s *Syncer) notifySyncFailure(pr *models.PRRecord, targetPlatforms, reason string) {
    if s.notifyFn == nil { return }
    title := fmt.Sprintf("⚠️ Sync Failed: %s#%d", pr.RepoGroup, pr.PRNumber)
    body := fmt.Sprintf("PR: %s\nSource: %s\nTarget: %s\nReason: %s",
        pr.Title, pr.Platform, targetPlatforms, reason)
    s.notifyFn(title, body)
}
```

### 11.2 触发场景

| 场景 | 通知标题 | 目标 |
|------|---------|------|
| Cherry-Pick 失败 | `⚠️ Sync Failed: group#N` | 所有目标 |
| 部分目标 push 失败 | `⚠️ Sync Failed: group#N` | 失败的目标列表 |
| 分支同步失败 | `⚠️ Sync Failed: group#N` | 具体失败分支 |
| 标签同步失败 | `⚠️ Sync Failed: group#N` | 具体失败标签 |
| dabao1955 冲突 | `⚠️ Sync Failed: group#N` | 冲突目标平台 |
| PR 状态同步合并+关闭失败 | `⚠️ Sync Failed: group#N` | 冲突目标平台 |

---

## 十二、配置参考

```toml
[git]
repo_clone_path = "/var/data/asika/repos"   # 可选：裸仓库缓存路径

[[repo_groups]]
  name = "myorg"
  mode = "multi"                              # 必须为 "multi" 才执行同步
  default_branch = "main"                     # 默认分支名
  
  # 7 个平台的 repo 配置（完整列出，空字符串跳过）
  github    = "myorg/repo"
  gitlab    = "myorg/repo"
  gitea     = "myorg/repo"
  forgejo   = "myorg/repo"
  codeberg  = "myorg/repo"
  bitbucket = "myorg/repo"
  gerrit    = "myorg/repo"

  # 同步模式
  branch_sync = "all"                         # 可选："all" 启用全分支同步
  sync_tags   = true                          # 可选：启用标签同步
  sync_pr_state = true                        # 可选：启用 PR 状态同步

  # 预同步 Hook
  hook_path = "/etc/asika/hooks/pre-sync.sh"  # 可选
```

---

## 十三、设计要点总结

1. **两阶段 Cherry-Pick**：标准模式 → Merge-Diff 回退，最大程度处理冲突
2. **指数退避重试**：3 次重试，短暂错误可恢复，致命错误即时终止
3. **裸仓库缓存**：持久化仓库大幅降低同步时间
4. **4 种同步模式**：默认分支 / 全分支 / 标签 / PR 状态，灵活配置
5. **7 平台全覆盖**：统一接口抽象，差异化 clone URL 映射
6. **dabao1955 保护**：同步前检测同 head 分支冲突并告警
7. **串行写入记录**：通过 Writer Actor 避免 bbolt 竞争
8. **热重载配置**：Worker Pool 配置可通过 API/SIGHUP 热更新
9. **完善的通知**：同步失败自动通知管理员
