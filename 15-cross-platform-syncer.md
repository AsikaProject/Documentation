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
    A["PR merged event"] --> B{"group.Mode == multi?"}
    B -->|否| C["return nil\n跳过同步"]
    B -->|是| D["getOrCreateLock\n加互斥锁"]

    D --> E["prepareRepoDir"]
    E --> F{"RepoClonePath 设置?"}
    F -->|是| G["使用持久化裸仓库路径"]
    F -->|否| H["创建临时目录"]
    
    G --> I["openOrClone"]
    H --> I
    I --> J["克隆或打开仓库"]

    J --> K["FetchRemote origin"]
    K --> L["preSyncConflictCheck\ndabao1955 检查"]

    L --> M["syncDefaultBranch\nCherry-Pick + Push"]
    
    M --> N{"branch_sync == all?"}
    N -->|是| O["syncAllBranches\n枚举所有分支推送"]
    N -->|否| Q
    
    O --> Q{"sync_tags == true?"}
    Q -->|是| R["syncAllTags\n枚举所有标签推送"]
    Q -->|否| S
    
    R --> S{"sync_pr_state == true?"}
    S -->|是| T["syncPRState\n合并或关闭目标 PR"]
    S -->|否| U

    T --> U["Publish EventSyncCompleted"]
    U --> V["记录同步记录"]
    V --> W["解锁, 返回 nil"]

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
    A["cherryPickWithRetry"] --> B["attempt = 0"]

    B --> C{"attempt < 3?"}
    C -->|否| D["所有重试耗尽\n进入第 2 阶段"]

    C -->|是| E{"attempt > 0?"}
    E -->|是| F["指数退避\n2s * 2^(attempt-1)"]
    F --> G["FetchRemote 源平台"]
    G --> MERGE["合并点"]
    E -->|否| MERGE

    MERGE --> I["gitutil.CherryPick\n标准 Cherry-Pick"]
    I --> J{"成功?"}
    J -->|是| K["return nil"]
    J -->|否| L{"isConflictError?"}
    L -->|是| M["attempt += 1\n继续下一轮"]
    M --> C
    L -->|否| N["返回非冲突错误"]

    D --> O["第 2 阶段: Merge-Diff 回退"]
    O --> P["checkoutBranchForRetry\nFetch + Checkout"]
    P --> Q["gitutil.CherryPickMergeDiff\n仅应用 parent1→merge 差异"]
    Q --> R{"成功?"}
    R -->|是| S["return nil"]
    R -->|否| T["返回最终错误"]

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
    A["syncAllBranches"] --> B["git.Branches\n枚举所有引用"]
    B --> C["过滤: name != HEAD"]
    C --> D["遍历 branches"]
    
    D --> E["git checkout branch"]
    E --> F["遍历目标平台"]
    
    F --> G["AddRemote target-N"]
    G --> H["pushRef\nrefs/heads/branch"]
    H --> I{"push 成功?"}
    I -->|是| J["recordSync success"]
    I -->|否| K["recordSync failed"]
    K --> L["标记失败"]
    
    J --> M{"还有目标?"}
    L --> M
    M -->|是| F
    M -->|否| N{"还有分支?"}
    N -->|是| D
    N -->|否| O{"有失败?"}
    O -->|是| P["return error\n列出失败分支"]
    O -->|否| Q["return nil"]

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
    A["同步失败"] --> B["notifySyncFailure"]
    B --> C{"notifyFn 设置?"}
    C -->|否| D["无通知"]
    C -->|是| E["构建标题 + 正文"]
    E --> F["title: Sync Failed: group#number"]
    E --> G["body: PR 标题 + 源平台 + 目标平台 + 原因"]
    F --> H["notifyFn(title, body)"]
    G --> H
    H --> I["notifier 系统分发\nSMTP / Telegram / 自定义"]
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

---

## 十四、SyncOnMerge 完整触发 Sequence 图

### 14.1 组件交互时序

以下 sequence 图展示了从 PR 合并事件触发到所有目标平台同步完成的完整组件交互时序：

```mermaid
sequenceDiagram
    participant W as Webhook/Poller
    participant EB as Event Bus
    participant C as Consumer
    participant S as Syncer
    participant G as Git Repo
    participant T as Target Platform
    participant N as Notifier

    W->>EB: Publish pr_merged 事件
    EB->>C: 事件分发
    C->>S: SyncOnMerge(ctx, pr)
    activate S
    S->>S: getOrCreateLock(pr.RepoGroup)
    Note over S: per-repo-group 互斥锁
    S->>S: prepareRepoDir(pr, group)
    alt RepoClonePath 已设置
        S->>G: git clone --bare (首次)
        S->>G: git fetch (后续)
    else 临时目录
        S->>G: git clone (每次全量)
    end
    S->>G: FetchRemote origin
    S->>S: preSyncConflictCheck
    Note over S: dabao1955 场景检测
    S->>G: Checkout 默认分支
    S->>G: CherryPick 合并 commit
    alt CherryPick 成功
        S->>T: pushWithRetry (force push)
        alt push 成功
            S->>S: recordSync(success)
        else push 失败
            S->>S: recordSync(failed)
            S->>N: notifySyncFailure
        end
    else CherryPick 全部失败
        S->>S: checkoutBranchForRetry
        S->>G: CherryPickMergeDiff (回退)
        alt MergeDiff 成功
            S->>T: pushWithRetry
        else MergeDiff 失败
            S->>N: notifySyncFailure
        end
    end
    opt branch_sync == "all"
        S->>G: syncAllBranches
    end
    opt sync_tags == true
        S->>G: syncAllTags
    end
    opt sync_pr_state == true
        S->>T: syncPRState (MergePR/ClosePR)
    end
    S->>EB: Publish EventSyncCompleted
    S->>S: 解锁
    deactivate S
```

SyncOnMerge 的完整流程从上到下依次经过 11 个关键步骤：加锁、准备仓库、克隆/打开仓库、Fetch 最新数据、冲突检测、默认分支 Cherry-Pick、推送到所有目标平台、全分支同步（可选）、标签同步（可选）、PR 状态同步（可选）、发布完成事件。每一步失败都会触发相应的事件通知和记录。

### 14.2 超时控制

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
defer cancel()
go func() {
    if err := s.syncer.SyncOnMerge(ctx, pr); err != nil {
        slog.Error("sync failed", "error", err)
    }
}()
```

10 分钟超时确保同步操作不会无限阻塞。如果 Cherry-Pick 或 Push 在 10 分钟内无法完成，整个同步被取消，不会影响下一次同步尝试。

### 14.3 事件发布细节

| 事件 | 触发条件 | Payload |
|------|---------|---------|
| EventSyncCompleted | 所有目标同步成功 | PR 记录 |
| EventSyncFailed | 部分或全部目标失败 | PR 记录 + 错误信息 |

---

## 十五、两阶段 Cherry-Pick 重试策略详解

### 15.1 阶段 1: 标准模式 3 次指数退避

阶段 1 执行标准 Cherry-Pick，最多重试 3 次，使用指数退避。每次重试前重新 Fetch 源仓库以确保获取最新数据：

```mermaid
flowchart TD
    A["cherryPickWithRetry<br/>commitSHA"] --> B1["阶段 1: 标准模式"]
    B1 --> C1{attempt < 3?}
    C1 -->|否| D1["3 次全部失败<br/>进入阶段 2"]
    C1 -->|是| E1{attempt > 0?}
    E1 -->|否| F1["gitutil.CherryPick<br/>标准 Cherry-Pick"]
    E1 -->|是| G1["指数退避: 2s * 2^(attempt-1)"]
    G1 --> H1["FetchRemote origin<br/>重新获取"]
    H1 --> F1
    F1 --> I1{成功?}
    I1 -->|是| J1["return nil ✓"]
    I1 -->|否| K1{isConflictError?}
    K1 -->|是| L1["attempt++<br/>继续下一轮"]
    K1 -->|否| M1["return error<br/>非冲突错误 ×"]

    D1 --> N1["阶段 2: Merge-Diff 回退"]
    N1 --> O1["checkoutBranchForRetry<br/>Fetch + Checkout"]
    O1 --> P1["gitutil.CherryPickMergeDiff<br/>仅应用 parent1->merge 差异"]
    P1 --> Q1{成功?}
    Q1 -->|是| R1["return nil ✓"]
    Q1 -->|否| S1["return error<br/>最终错误 ×"]

    style G1 fill:#f39c12,color:#fff
    style P1 fill:#e74c3c,color:#fff
    style N1 fill:#e74c3c,color:#fff
```

阶段 1 的 3 次重试分别等待 0s、2s、4s，累计最多 6 秒。每次重试前的 Fetch 操作确保不会因为源仓库被 force push 而反复冲突。

### 15.2 阶段 2: Merge-Diff 回退

当标准 Cherry-Pick 在 3 次重试后仍然失败时，系统自动切换到 Merge-Diff 回退模式：

```mermaid
flowchart LR
    subgraph "Merge Commit 结构"
        P1["parent1 (base)"] --> M["merge commit"]
        P2["parent2 (feature)"] --> M
    end

    subgraph "CherryPickMergeDiff 策略"
        DIFF["git diff parent1 merge"] --> PATCH["差异补丁"]
        PATCH --> APPLY["应用到目标 HEAD"]
        APPLY --> RESULT["仅引入合并变更"]
    end

    subgraph "优势"
        ADV1["避免标准 Cherry-Pick 的<br/>历史冲突"]
        ADV2["只传输语义变更<br/>同基准 diff"]
    end
```

Merge-Diff 的核心原理：合并 commit 包含两个 parent。CherryPickMergeDiff 只取 parent1（merge 时的 base）到 merge commit 之间的 diff，这个 diff 代表了合并操作实际引入的变更。然后以补丁形式应用到目标分支的 HEAD，避免了标准 Cherry-Pick 在处理多 parent 历史时产生的复杂冲突。

### 15.3 重试策略对比

| 策略 | 重试次数 | 退避算法 | 适用场景 |
|------|---------|---------|---------|
| cherryPickWithRetry | 3 | 指数退避 | Cherry-Pick 冲突 |
| pushWithRetry | 3 | 指数退避 | 网络/临时 Push 错误 |
| pushRef | 3 | 指数退避 | 分支/标签 Push |
| SyncBranchDeletion | 3 | 指数退避 | 分支删除 API 错误 |

所有重试策略共享相同的指数退避公式 `delay = 2s * 2^(attempt-1)`，确保在短暂问题恢复后迅速重试，同时避免过快的重试导致问题恶化。

### 15.4 错误分类

```mermaid
flowchart TD
    A[同步错误] --> B{isConflictError?}
    A --> C{isTransientError?}

    B -->|是| D["Cherry-Pick 冲突<br/>继续重试"]
    B -->|否| C

    C -->|是| E["网络/限流错误<br/>继续重试"]
    C -->|否| F["致命错误<br/>立即返回"]

    D --> G["仅影响 Cherry-Pick<br/>不影响 Push"]
    E --> H["影响 Push/Branch 删除<br/>不影响 Cherry-Pick"]
```

系统将错误分为三类：冲突错误（Cherry-Pick 重试）、短暂错误（Push/Branch 删除重试）、致命错误（立即返回）。这种分类确保只有可恢复的错误会触发重试。

---

## 十六、裸仓库缓存初始化和使用流程图

### 16.1 初始化和使用流程

当配置了 `[git] repo_clone_path` 时，Syncer 使用持久化裸仓库而非每次新建临时目录：

```mermaid
flowchart TD
    A["配置检查: RepoClonePath?"] -->|空| B["每次使用临时目录<br/>完整 clone + 清理"]
    A -->|非空| C["构造缓存目录路径<br/>repo_clone_path/sync-{safeName}"]

    C --> D{目录已存在?}
    D -->|否| E["首次同步:<br/>git clone --bare<br/>从源平台完整克隆"]
    D -->|是| F["后续同步:<br/>git fetch origin<br/>增量更新"]

    E --> G["git.PlainClone<br/>(repoDir, true, opts)"]
    G --> H["git.PlainOpen<br/>打开已有仓库"]
    F --> H

    H --> I["FetchRemote origin<br/>获取最新数据"]
    I --> J["执行同步操作<br/>Cherry-Pick + Push"]

    J --> K{再次同步?}
    K -->|是| F
    K -->|否| L["缓存保留在磁盘<br/>不被清理"]

    style E fill:#e74c3c,color:#fff
    style F fill:#2ecc71,color:#fff
```

### 16.2 目录命名规则

```go
safeName := strings.ReplaceAll(pr.RepoGroup, "/", "_")
repoDir = filepath.Join(s.cfg.Git.RepoClonePath, "sync-"+safeName)
```

| 仓库组名称 | 缓存目录路径 |
|-----------|-------------|
| myorg/myrepo | /var/data/asika/repos/sync-myorg_myrepo |
| linux/kernel | /var/data/asika/repos/sync-linux_kernel |

`/` 被替换为 `_`，目录前缀为 `sync-`，避免与其他缓存目录冲突。

### 16.3 性能对比

| 指标 | 临时目录模式 | 裸仓库缓存模式 |
|------|------------|--------------|
| 首次同步时间 | 完整 clone 时间 | 完整 clone 时间 |
| 后续同步时间 | 完整 clone 时间 | git fetch 时间（增量） |
| 磁盘空间 | 临时使用，同步后释放 | 持久占用（可手动清理） |
| 网络传输 | 每次全量 | 后续仅增量 |
| 适用场景 | 低频同步 | 高频同步 |
| 管理成本 | 无 | 需定期清理 |

---

## 十七、四种同步模式并行执行时序图

### 17.1 执行顺序

SyncOnMerge 按确定性顺序执行四种同步模式：默认分支 → 全分支 → 标签 → PR 状态。后三种是可选模式，通过配置控制是否启用。

```mermaid
sequenceDiagram
    participant S as Syncer
    participant G as Git Repo
    participant T1 as Target-1
    participant T2 as Target-2
    participant TN as Target-N

    Note over S: 模式 1: 默认分支同步 (总是执行)
    S->>G: Checkout default_branch
    S->>G: CherryPick merge commit
    S->>T1: pushWithRetry (force push)
    S->>T2: pushWithRetry (force push)
    S->>TN: pushWithRetry (force push)

    Note over S: 模式 2: 全分支同步 (branch_sync = "all")
    alt branch_sync == "all"
        S->>G: Branches() 枚举所有引用
        loop 每个分支
            S->>G: Checkout branch
            S->>T1: pushRef refs/heads/branch
            S->>T2: pushRef refs/heads/branch
            S->>TN: pushRef refs/heads/branch
        end
    end

    Note over S: 模式 3: 标签同步 (sync_tags = true)
    alt sync_tags == true
        S->>G: Tags() 枚举所有标签
        loop 每个标签
            S->>T1: pushRef refs/tags/tag
            S->>T2: pushRef refs/tags/tag
            S->>TN: pushRef refs/tags/tag
        end
    end

    Note over S: 模式 4: PR 状态同步 (sync_pr_state = true)
    alt sync_pr_state == true
        S->>T1: findTargetPR (head+base 匹配)
        S->>T1: MergePR / ClosePR
        S->>T2: findTargetPR
        S->>T2: MergePR / ClosePR
    end

    Note over S: 完成
    S->>S: Publish EventSyncCompleted
```

四种模式按顺序串行执行，确保前一步的结果不影响下一步。例如，标签同步不会影响分支同步的结果，PR 状态同步依赖于默认分支同步的完成。

### 17.2 模式依赖关系

```mermaid
flowchart TD
    A["SyncOnMerge 入口"] --> B["模式 1: syncDefaultBranch\n总是执行"]
    B --> C{"branch_sync == all?"}
    C -->|是| D["模式 2: syncAllBranches\n枚举所有分支 force push"]
    C -->|否| TAG_CHECK{"sync_tags == true?"}
    D --> TAG_CHECK
    TAG_CHECK -->|是| F["模式 3: syncAllTags\n枚举所有标签 force push"]
    TAG_CHECK -->|否| STATE_CHECK{"sync_pr_state == true?"}
    F --> STATE_CHECK
    STATE_CHECK -->|是| H["模式 4: syncPRState\n匹配目标 PR Merge 或 Close"]
    STATE_CHECK -->|否| I["完成"]

    style B fill:#3498db,color:#fff
    style D fill:#2ecc71,color:#fff
    style F fill:#e67e22,color:#fff
    style H fill:#9b59b6,color:#fff
```

### 17.3 模式特性对比

| 特性 | 默认分支 | 全分支 | 标签 | PR 状态 |
|------|---------|--------|------|---------|
| 配置需求 | 默认启用 | branch_sync = all | sync_tags = true | sync_pr_state = true |
| 同步方式 | Cherry-Pick + Force Push | Force Push | Force Push | API Merge/Close |
| 冲突处理 | 两阶段重试 | 无冲突（直接覆盖） | 无冲突（不可变） | 先 Merge 再 Close |
| 操作单位 | 1 个分支 | N 个分支 | M 个标签 | K 个目标 PR |
| 失败影响 | 整体同步失败 | 仅失败分支 | 仅失败标签 | 仅失败目标 |

---

## 十八、preSyncConflictCheck dabao1955 场景检测详解

### 18.1 检测流程图

preSyncConflictCheck 在同步执行前对每个目标平台进行检查，识别 dabao1955 冲突场景：

```mermaid
flowchart TD
    A["preSyncConflictCheck<br/>(ctx, pr, group)"] --> B["fetchBranchInfo<br/>获取源 PR 分支信息"]
    B --> C{BranchInfo 为空?}
    C -->|是| X["跳过检查<br/>无法获取分支信息"]
    C -->|否| D["getTargetPlatforms<br/>获取所有目标平台"]
    D --> E["遍历目标平台"]
    E --> F["client.ListPRs<br/>获取目标开放 PR 列表"]
    F --> G["遍历目标开放 PR"]
    G --> H{tpr.BranchInfo 为空?}
    H -->|是| I["跳过该 PR"]
    H -->|否| J{tpr.HeadBranch == source.HeadBranch?}
    J -->|否| I
    J -->|是| K["冲突检测:<br/>head branch 相同"]
    K --> L["slog.Warn<br/>记录警告日志"]
    L --> M["notifySyncFailure<br/>通知管理员"]
    M --> N{"还有更多目标 PR?"}
    N -->|是| G
    N -->|否| O{"还有更多目标平台?"}
    O -->|是| E
    O -->|否| P["检查完成"]

    style K fill:#e74c3c,color:#fff
    style M fill:#f39c12,color:#fff
```

### 18.2 dabao1955 场景说明

dabao1955 场景的发生条件：

1. 源平台 PR A 使用 head branch feature-x，base branch main
2. 目标平台存在 PR B，也使用 head branch feature-x，base branch main
3. 源平台 PR A 被合并到 main
4. 同步操作将 PR A 的 merge commit Cherry-Pick 到目标平台的 main
5. 目标平台 PR B 的变更被 A 的 merge commit 静默覆盖

这个场景的危险性在于：没有显式冲突（因为 PR B 没有在目标平台合并），PR B 的变更看起来似乎已经存在于目标分支上（被 A 的 merge commit 包含），但实际上 PR B 可能包含了 A 没有的重要变更。

### 18.3 通知示例

```
Sync Failed: myorg/repo#42
PR: Fix login bug
Source: github
Target: gitlab
Reason: PR #18 on gitlab has same head branch (fix-login) as source PR #42.
Merging source may cause target PR changes to be lost.
Consider merging target PR first.
```

通知中包含源 PR 和目标 PR 的编号、相同的 head branch 名称，以及建议的解决方案（先合并目标 PR）。

---

## 十九、syncPRState 自动合并/关闭 Sequence 图

### 19.1 完整 Sequence

syncPRState 在默认分支同步成功后执行，自动处理目标平台上的对应 PR：

```mermaid
sequenceDiagram
    participant S as Syncer
    participant C as Platform Client
    participant T as Target Platform

    Note over S: syncPRState 入口
    S->>S: group.SyncPRState == true?
    alt SyncPRState 未启用
        S->>S: return (跳过)
    end

    S->>S: fetchBranchInfo(ctx, pr, group)
    S->>C: GetPRBranchInfo(owner, repo, prNumber)
    C->>T: API 获取 PR 详情
    T-->>C: BranchInfo (head + base)
    C-->>S: BranchInfo

    alt BranchInfo 为空
        S->>S: return (无法匹配)
    end

    S->>S: getTargetPlatforms 获取目标列表
    loop 每个目标平台
        S->>C: ListPRs(owner, repo, "open")
        C->>T: API 列出开放 PR
        T-->>C: PR 列表
        C-->>S: PR 列表

        S->>S: 匹配 head + base branch
        alt 未找到匹配 PR
            S->>S: continue (跳过该目标)
        end

        S->>C: MergePR(owner, repo, targetPR, "merge")
        C->>T: API 合并 PR
        alt 合并成功
            T-->>C: 200 OK
            C-->>S: nil
            S->>S: 记录日志
        else 合并失败
            T-->>C: 错误
            C-->>S: error
            S->>C: ClosePR(owner, repo, targetPR)
            C->>T: API 关闭 PR
            alt 关闭成功
                T-->>C: 200 OK
                C-->>S: nil
                S->>S: 记录日志
            else 关闭也失败
                T-->>C: 错误
                C-->>S: error
                S->>S: notifySyncFailure
            end
        end
    end
```

### 19.2 匹配逻辑

```go
func (s *Syncer) findTargetPR(ctx context.Context, pr *models.PRRecord,
    group *models.RepoGroup, targetPlatform string) (*models.PRRecord, error) {
    targetPRs, err := client.ListPRs(ctx, owner, repo, "open")
    for _, tpr := range targetPRs {
        if tpr.BranchInfo == nil { continue }
        if tpr.BranchInfo.HeadBranch == pr.BranchInfo.HeadBranch &&
            tpr.BranchInfo.BaseBranch == pr.BranchInfo.BaseBranch {
            return tpr, nil
        }
    }
    return nil, nil
}
```

匹配条件是双字段精确匹配：head branch 和 base branch 都必须完全一致。这确保了不会误匹配到不相关的 PR。

### 19.3 合并 vs 关闭策略

| 条件 | 操作 | 原因 |
|------|------|------|
| 目标 PR 可以合并 | MergePR | 代码已在目标分支存在 |
| MergePR 失败 | ClosePR | 至少不让 PR 保持开放 |
| ClosePR 也失败 | 通知管理员 | 需要人工介入 |

合并优先的原因是：由于默认分支同步已经将代码推送到了目标平台，目标 PR 的内容已经在目标分支上，合并应该成功。如果合并失败（如平台要求无冲突历史），则至少关闭 PR 避免混淆。

---

## 二十、7 平台 URL 映射和 Clone URL 构造方法

### 20.1 URL 构造流程图

getRepoURL 根据平台类型和 repo 格式（owner/repo）构造具体的 Git Clone URL：

```mermaid
flowchart TD
    A["getRepoURL(platform, repo)"] --> B["Split(repo, '/')"]
    B --> C{"len(parts) == 2?"}
    C -->|否| D["return error\n格式错误"]
    C -->|是| E{"switch platform"}

    E -->|github| F1["github.com/owner/repo.git"]
    E -->|gitlab| F2{"GitLabBaseURL 配置?"}
    E -->|gitea| F3{"GiteaBaseURL 配置?"}
    E -->|forgejo| F4{"ForgejoBaseURL 配置?"}
    E -->|codeberg| F5["codeberg.org/owner/repo.git"]
    E -->|bitbucket| F6["bitbucket.org/owner/repo.git"]
    E -->|gerrit| F7{"Gerrit URL 配置?"}

    F2 --> G2{"base 为空?"}
    G2 -->|是| H2["默认 gitlab.com"]
    G2 -->|否| I2["使用配置的 base URL"]
    H2 --> J2["base/owner/repo.git"]
    I2 --> J2

    F3 --> G3{"base 为空?"}
    G3 -->|是| H3["默认 gitea 地址"]
    G3 -->|否| I3["使用配置的 base URL"]
    H3 --> J3["base/owner/repo.git"]
    I3 --> J3

    F4 --> G4{"base 为空?"}
    G4 -->|是| H4["默认 forgejo 地址"]
    G4 -->|否| I4["使用配置的 base URL"]
    H4 --> J4["base/owner/repo.git"]
    I4 --> J4

    F7 --> G7{"URL 为空?"}
    G7 -->|是| H7["return error\nGerrit URL 未配置"]
    G7 -->|否| J7["base/repo\n无需 .git 后缀"]

    style D fill:#e74c3c,color:#fff
    style H7 fill:#e74c3c,color:#fff
```

### 20.2 各平台 URL 构造详述

GitHub 和 Codeberg 使用固定的公开域名，不需要额外配置：

```go
case platforms.PlatformGitHub:
    return fmt.Sprintf("https://github.com/%s/%s.git", parts[0], parts[1]), nil
case platforms.PlatformCodeberg:
    return fmt.Sprintf("https://codeberg.org/%s/%s.git", parts[0], parts[1]), nil
```

GitLab、Gitea、Forgejo 支持自定义域名，通过配置中的 BaseURL 控制：

```go
case platforms.PlatformGitLab:
    base := s.cfg.GitLabBaseURL
    if base == "" { base = "https://gitlab.com" }
    return fmt.Sprintf("%s/%s/%s.git", strings.TrimSuffix(base, "/"), parts[0], parts[1]), nil
```

Gerrit 最特殊：不需要 .git 后缀，URL 必须由管理员配置：

```go
case platforms.PlatformGerrit:
    base := s.cfg.Tokens.Gerrit.URL
    if base == "" {
        return "", fmt.Errorf("gerrit URL is not configured")
    }
    return fmt.Sprintf("%s/%s", strings.TrimSuffix(base, "/"), repo), nil
```

### 20.3 平台 Token 配置

| 平台 | Token 配置字段 | Token 用途 |
|------|--------------|-----------|
| GitHub | Tokens.GitHub | git clone/push + API |
| GitLab | Tokens.GitLab | git clone/push + API |
| Gitea | Tokens.Gitea | git clone/push + API |
| Forgejo | Tokens.Forgejo | git clone/push + API |
| Codeberg | Tokens.Codeberg | git clone/push + API |
| Bitbucket | Tokens.Bitbucket | git clone/push + API |
| Gerrit | Tokens.Gerrit.URL + Tokens.Gerrit.Token | git clone/push + API |

所有平台的 Token 通过统一的 `config.GetToken(cfg, platform)` 函数获取，根据平台类型从配置中查找对应的 Token 字段。

---

## 二十一、同步记录写入流程

### 21.1 双路径写入

recordSync 函数支持两种写入路径，通过 SyncRecordWriter 接口实现：

```mermaid
flowchart TD
    A["recordSync(pr, branch, target,<br/>status, errorMsg)"] --> B["构建 SyncRecord<br/>UUID + 时间戳 + 状态"]
    B --> C{s.recordWriter != nil?}

    C -->|是| D["Writer Actor 路径"]
    C -->|否| E["直接写入路径"]

    D --> F["recordWriter.WriteSyncRecord(id, data)"]
    F --> G["Writer Actor 内部 channel"]
    G --> H["串行写入 bbolt"]
    H --> I["BucketSyncHistory"]

    E --> J["db.Put(BucketSyncHistory, id, data)"]
    J --> I

    style D fill:#3498db,color:#fff
    style E fill:#2ecc71,color:#fff
```

### 21.2 Writer Actor 适配器

```go
type syncRecordWriter struct {
    writer *writerActor
}

func (w *syncRecordWriter) WriteSyncRecord(recordID string, data []byte) error {
    return w.writer.write(recordID, data, "", "", 0)
}
```

Writer Actor 通过内部 channel 将所有写入请求串行化，避免 bbolt 的并发写入竞争。在测试环境或独立运行环境中，可以直接使用 db.Put 简化部署。

---

## 二十二、并发锁机制详解

### 22.1 per-repo-group 互斥锁时序

```mermaid
sequenceDiagram
    participant S as Syncer
    participant LM as sync.Map
    participant M as *sync.Mutex

    Note over S: 仓库组 A 的同步
    S->>LM: LoadOrStore("group-A", new Mutex)
    LM-->>S: Mutex for group-A
    S->>M: Lock()
    Note over S: 同步操作进行中...

    Note over S: 仓库组 B 的同步 (可并行)
    S->>LM: LoadOrStore("group-B", new Mutex)
    LM-->>S: Mutex for group-B
    S->>M: Lock()
    Note over S: 仓库组 B 同步与 A 并行执行

    Note over S: 仓库组 A 的另一次同步 (阻塞)
    S->>LM: LoadOrStore("group-A", existing Mutex)
    LM-->>S: 同一个 Mutex
    S->>M: Lock() - 阻塞等待

    Note over S: 仓库组 A 同步完成
    S->>M: Unlock()
    Note over S: 等待中的同步获取锁后继续
```

不同仓库组的同步完全并行，同一仓库组内的同步串行执行。这确保了同一个仓库的多个 PR 不会因为并发同步而产生冲突。

### 22.2 锁属性

| 属性 | 值 |
|------|-----|
| 锁对象 | *sync.Mutex |
| 存储 | sync.Map |
| Key | repoGroup 名称 |
| 创建时机 | 第一次同步该仓库组时 |
| 释放时机 | 程序退出时自动回收 |
| 超时 | 无内置超时（依靠 context 超时控制） |

---

## 二十三、架构模式总结

### 23.1 设计模式清单

| 模式 | 应用位置 | 说明 |
|------|---------|------|
| 策略模式 | Cherry-Pick | 标准模式 -> Merge-Diff 回退 |
| 重试模式 | 所有网络操作 | 指数退避 + 错误分类 |
| 缓存 Aside | 裸仓库 | 持久化缓存 + 增量 fetch |
| 互斥锁 | 并发控制 | per-repo-group 独立锁 |
| 适配器模式 | 记录写入 | Writer Actor 串行化 |
| 模板方法 | 同步流程 | 确定步骤序列 + 可选模式 |
| 观察者模式 | 事件发布 | EventSyncCompleted/Failed |

### 23.2 错误恢复层级

```mermaid
flowchart TD
    A[错误恢复层级] --> B["层级 1: 操作内重试<br/>Cherry-Pick/Push 3 次重试"]
    A --> C["层级 2: 策略切换<br/>标准 -> Merge-Diff"]
    A --> D["层级 3: 模式隔离<br/>分支/标签失败不影响其他"]
    A --> E["层级 4: 通知告警<br/>自动通知管理员介入"]
    A --> F["层级 5: 下次同步<br/>修复后重新触发同步"]

    B --> G["自动恢复<br/>短暂问题"]
    C --> G
    D --> H["部分成功<br/>不影响整体"]
    E --> I["人工介入"]
    F --> I
```

多层级的错误恢复策略确保了系统的鲁棒性。大多数短暂问题（网络抖动、临时冲突）会在层级 1-2 自动解决，持久性问题（配置错误、权限问题）通过层级 4-5 通知管理员处理。
