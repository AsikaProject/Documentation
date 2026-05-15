# 平台 API 客户端

所有平台操作统一通过 `common/platforms/interface.go:23` 定义的 `PlatformClient` 接口调用。系统支持 7 大平台（GitHub、GitLab、Gitea、Forgejo、Codeberg、Bitbucket、Gerrit），每个平台有独立实现但共享同一接口契约。Forgejo 和 Codeberg 复用 Gitea 客户端。

```mermaid
graph TB
    subgraph "PlatformClient 接口"
        GetPR
        ListPRs
        ApprovePR
        MergePR
        ClosePR
        ReopenPR
        CommentPR
        AddLabel
        RemoveLabel
        CreateLabel
        GetBranch
        ListBranches
        DeleteBranch
        GetDefaultBranch
        GetCIStatus
        GetDefaultMergeMethod
        HasMultipleMergeMethods
        GetApprovals
        VerifyWebhookSignature
        GetPRCommits
        GetDiffFiles
        GetPRBranchInfo
        RequestReview
        RevertPR
        GetPRBody
        GetFileContent
    end

    subgraph "实现客户端"
        GitHubClient
        GitLabClient
        GiteaClient
        BitbucketClient
        GerritClient
    end

    PlatformClient --- GitHubClient
    PlatformClient --- GitLabClient
    PlatformClient --- GiteaClient
    PlatformClient --- BitbucketClient
    PlatformClient --- GerritClient

    GiteaClient -.->|NewForgejoClient| ForgejoClient["复用"]
    GiteaClient -.->|NewCodebergClient| CodebergClient["复用"]
```

---

## 1. PlatformClient 接口

共 **22 个方法**，按功能分为 8 组。所有方法都接受 `context.Context` 作为第一个参数，支持超时传播和取消。

### 1.1 PR 操作 (10 个)

这是最核心的方法组，涵盖 PR/MR/Change 的完整生命周期管理。

| 方法 | 签名 | 用途描述 |
|------|------|----------|
| `GetPR` | `(ctx, owner, repo, number) -> (*PRRecord, error)` | 获取单个 PR 的完整信息。`owner/repo` 标识仓库位置，`number` 是平台内的 PR 编号。 |
| `ListPRs` | `(ctx, owner, repo, state) -> ([]*PRRecord, error)` | 按状态列出仓库的所有 PR。`state` 取值为 `"open"`、`"closed"`、`"merged"` 或空字符串（全部）。 |
| `ApprovePR` | `(ctx, owner, repo, number) -> error` | 审批通过 PR。GitHub/GitLab/Gitea 各自使用平台的审批 API，Bitbucket 调用 Approve，Gerrit 设置 Code-Review +2。 |
| `MergePR` | `(ctx, owner, repo, number, method) -> error` | 合并 PR。`method` 为合并方式：`"merge"`、`"squash"`、`"rebase"`。各平台支持情况不同。 |
| `ClosePR` | `(ctx, owner, repo, number) -> error` | 关闭 PR。GitHub 编辑 State 为 "closed"，GitLab 调用 Close API，Gitea 编辑状态，Bitbucket 调用 Decline，Gerrit 调用 Abandon。 |
| `ReopenPR` | `(ctx, owner, repo, number) -> error` | 重新打开已关闭的 PR。Bitbucket 不支持此操作，返回错误。Gerrit 调用 RestoreChange。 |
| `CommentPR` | `(ctx, owner, repo, number, body) -> error` | 在 PR 上添加评论。GitHub 复用 Issues API，GitLab 使用 Notes API，Gitea 使用 IssueComment API，Gerrit 通过 SetReview 设置 Message。 |
| `AddLabel` | `(ctx, owner, repo, number, label, color) -> error` | 添加标签。如果标签不存在则自动创建。Bitbucket 不支持，返回错误。 |
| `RemoveLabel` | `(ctx, owner, repo, number, label) -> error` | 移除标签。Bitbucket 不支持。 |
| `CreateLabel` | `(ctx, owner, repo, name, color, description) -> error` | 创建仓库级的标签定义。如果标签已存在则静默跳过。Gerrit 不支持通过 API 创建标签（需在 project.config 中手动配置）。 |

### 1.2 分支操作 (4 个)

```mermaid
flowchart LR
    subgraph 分支操作
        GetBranch -->|获取单个分支| A{存在?}
        A -->|是| true[return true]
        A -->|否| false[return false]
        ListBranches -->|列出所有| names["[]string"]
        DeleteBranch -->|删除| ok["error"]
        GetDefaultBranch -->|获取默认| name["string: main/master"]
    end
```

### 1.3 CI 状态 (1 个)

`GetCIStatus(ctx, owner, repo, commitSHA) -> (string, error)`

返回标准化 CI 状态：`"success"` | `"failure"` | `"pending"` | `"none"` | `"unknown"`。各平台实现：

| 平台 | API | 状态映射 |
|------|-----|----------|
| GitHub | `Repositories.GetCombinedStatus` | success/failure/pending/error=状态 |
| GitLab | `Pipelines.ListProjectPipelines` 按 `SHA` 过滤 | success/failed/canceled/running/pending=状态 |
| Gitea | `GetCombinedStatus` | StatusSuccess/StatusFailure/StatusError/StatusWarning/StatusPending=状态 |
| Bitbucket | `Pipelines.List` 解析 `state.result.name` | COMPLETED+SUCCESSFUL=成功, FAILED=失败 |
| Gerrit | `Labels["Verified"]` 的 approved/rejected | approved=成功, rejected=失败 |

### 1.4 合并方法 (2 个)

`GetDefaultMergeMethod(ctx, owner, repo) -> (string, error)` 和 `HasMultipleMergeMethods(ctx, owner, repo) -> (bool, error)`。用于启动时验证合并方法配置，详见第 9 节。

### 1.5 审批状态 (1 个)

`GetApprovals(ctx, owner, repo, number) -> ([]string, error)` 返回已审批该 PR 的用户列表。

### 1.6 Webhook 验证 (1 个)

`VerifyWebhookSignature(body, signature) -> bool` 验证传入的 webhook 请求体的 HMAC 签名。不同平台使用不同的签名算法，详见各平台实现。

### 1.7 PR 详情 (3 个)

| 方法 | 用途 |
|------|------|
| `GetPRCommits` | 返回 PR 中所有 commit 的 SHA 列表。用于验证是否包含预期提交。 |
| `GetDiffFiles` | 返回 PR 变更的文件路径列表。用于标签规则匹配和审查者分配。 |
| `GetPRBranchInfo` | 返回分支元信息（BaseBranch、HeadBranch、HeadSHA），用于 rebase 操作。 |

### 1.8 审查与回滚 (2 个)

**RequestReview**: 请求指定的用户进行代码审查。各平台实现方式有显著差异：
- GitHub：通过 `PullRequests.RequestReviewers` API 正式邀请
- GitLab：通过评论提及（@方式），因为 GitLab API 没有专门的审查者请求端点
- Gitea：同样通过评论提及
- Bitbucket：通过 `PullRequests.RequestChanges` API
- Gerrit：通过 `Changes.AddReviewer` API

**RevertPR**: 为已合并的 PR 创建一个 revert PR。各平台实现差异很大：
- GitHub：直接 POST REST API `/pulls/{number}/revert`（REST API，非 SDK）
- GitLab：POST REST API `/merge_requests/{number}/revert`
- Gitea：使用 `CreatePullRequest` 创建反向 PR
- Bitbucket：POST REST API `/pullrequests/{number}/revert`
- Gerrit：使用 `Changes.RevertChange` API

### 1.9 PR 正文与文件内容 (2 个)

| 方法 | 用途 |
|------|------|
| `GetPRBody` | 获取 PR 的描述/正文内容。用于检查 checklist 和模板匹配。 |
| `GetFileContent` | 获取仓库中指定文件的原始内容。用于读取配置文件、模板文件等。 |

---

## 2. GitHub / GHE 客户端

文件: `common/platforms/github.go`

### 2.1 SDK 与初始化

- **SDK**: `github.com/google/go-github/v69`
- **客户端结构**:
```go
type GitHubClient struct {
    client        *github.Client  // go-github SDK 客户端
    token         string          // OAuth Token（用于 RevertPR 的直接 HTTP 调用）
    webhookSecret string          // Webhook 签名密钥
}
```

- **`NewGitHubClient(token, webhookSecret, baseURL)`**:
  - 使用 `github.NewTokenClient(context.Background(), token)` 创建 OAuth 令牌客户端
  - 如果 `baseURL` 非空（GitHub Enterprise），调用 `httpClient.WithEnterpriseURLs(baseURL, baseURL)` 切换到 GHE API
  - 返回的 `*github.Client` 封装在 `GitHubClient.client` 中
  - 代码位置: `github.go:29-42`

### 2.2 PR 获取与分页

**`GetPR`** (`github.go:45-73`):
- 调用 `c.client.PullRequests.Get(ctx, owner, repo, number)`
- 将 `*github.PullRequest` 映射为 `*models.PRRecord`：
  - `ID = fmt.Sprintf("%d", pr.GetID())` — 使用 GitHub 的全局 ID（int64 字符串化）
  - `HasConflict = !pr.GetMergeable()` — 当 `Mergeable` 为 `false` 时视为有冲突
  - 注意：`GetPR` 中不设置 `IsDraft`（仅 ListPRs 中设置），因为 Get 返回的 Draft 状态不可靠

**`ListPRs`** (`github.go:76-122`):
- 使用 `github.PullRequestListOptions` 配置 `State` 和 `PerPage: 100`
- 分页循环直到 `resp.NextPage == 0`

```go
// 分页模式: 所有列表操作共享此模式
opts := &github.PullRequestListOptions{
    State:       state,
    ListOptions: github.ListOptions{PerPage: 100},
}
for {
    prs, resp, err := c.client.PullRequests.List(ctx, owner, repo, opts)
    // 处理 prs...
    if resp.NextPage == 0 {
        break
    }
    opts.Page = resp.NextPage
}
```

相同的分页模式也应用于 `ListBranches`、`GetPRCommits`、`GetDiffFiles`。

### 2.3 标签系统

**`extractLabels`** (`github.go:124-130`): 遍历 `[]*github.Label` 提取标签名字符串。

**`AddLabel`** (`github.go:198-210`):
1. 如果 `color` 为空则使用默认色 `"ededed"`
2. 先调用 `CreateLabel` 确保标签存在（已存在则跳过）
3. 调用 `c.client.Issues.AddLabelsToIssue(ctx, owner, repo, number, []string{label})`

**`CreateLabel`** (`github.go:221-235`):
- 调用 `c.client.Issues.CreateLabel(ctx, owner, repo, lbl)`
- 如果返回 `"already_exists"` 错误则静默忽略

### 2.4 审批

**`ApprovePR`** (`github.go:133-141`):
```go
c.client.PullRequests.CreateReview(ctx, owner, repo, number,
    &github.PullRequestReviewRequest{
        Event: github.String("APPROVE"),
    })
```

**`GetApprovals`** (`github.go:348-361`):
- 调用 `c.client.PullRequests.ListReviews(ctx, owner, repo, number, nil)`
- 筛选 `review.GetState() == "APPROVED"` 的 review 的用户名

### 2.5 合并

**`MergePR`** (`github.go:144-162`):
```go
opts := &github.PullRequestOptions{
    MergeMethod: method, // "merge" | "squash" | "rebase"
}
result, _, err := c.client.PullRequests.Merge(ctx, owner, repo, number, "", opts)
if !result.GetMerged() {
    return fmt.Errorf("merge returned merged=false, message: %s", result.GetMessage())
}
```

方法映射:
| `method` 参数 | GitHub MergeMethod | 实际行为 |
|---------------|-------------------|----------|
| `"merge"` | merge | 创建合并提交 |
| `"squash"` | squash | 将全部 commit 压缩为一个后合并 |
| `"rebase"` | rebase | 变基后 Fast-forward |

### 2.6 评论与状态

**`CommentPR`** 使用 Issues API (`github.go:187-195`):
```go
c.client.Issues.CreateComment(ctx, owner, repo, number, &github.IssueComment{
    Body: github.String(body),
})
```

**`GetCIStatus`** (`github.go:288-305`):
- 调用 `c.client.Repositories.GetCombinedStatus(ctx, owner, repo, commitSHA, nil)`
- 状态映射: `"success"` → success, `"failure"/"error"` → failure, `"pending"` → pending, 其他 → none

### 2.7 Revert 操作

**`RevertPR`** (`github.go:455-490`):
- 使用直接 HTTP POST 到 `https://api.github.com/repos/{owner}/{repo}/pulls/{number}/revert`
- 携带 `Authorization: Bearer {token}` 和 `Accept: application/vnd.github+json`
- 解析响应体中的 `github.PullRequest` 提取新 PR 的 title 和 number
- **注意**: 这是一个 REST API 调用而非 SDK 方法，因为 go-github SDK 在 v69 中尚未封装 revert 端点

### 2.8 Webhook 签名验证

**`VerifyWebhookSignature`** (`github.go:366-386`):
- GitHub 支持两种签名: `X-Hub-Signature-256` (sha256) 和 `X-Hub-Signature` (sha1)
- 优先使用 SHA256，仅当签名以 `"sha256="` 开头时使用 SHA256
- 回退到 SHA1 以兼容旧版 webhook 配置
- 两者都失败时返回 `false`

```go
func (c *GitHubClient) VerifyWebhookSignature(body []byte, signature string) bool {
    if strings.HasPrefix(signature, "sha256=") {
        mac := hmac.New(sha256.New, []byte(c.webhookSecret))
        mac.Write(body)
        expectedMAC := "sha256=" + hex.EncodeToString(mac.Sum(nil))
        return hmac.Equal([]byte(signature), []byte(expectedMAC))
    }
    if strings.HasPrefix(signature, "sha1=") {
        mac := hmac.New(sha1.New, []byte(c.webhookSecret))
        mac.Write(body)
        expectedMAC := "sha1=" + hex.EncodeToString(mac.Sum(nil))
        return hmac.Equal([]byte(signature), []byte(expectedMAC))
    }
    return false
}
```

---

## 3. GitLab 客户端

文件: `common/platforms/gitlab.go`

### 3.1 SDK 与初始化

- **SDK**: `gitlab.com/gitlab-org/api/client-go`（GitLab 官方 Go SDK）
- **客户端结构**:
```go
type GitLabClient struct {
    client        *gitlab.Client
    token         string
    baseURL       string          // 用于自托管 GitLab 的 URL
    webhookSecret string
}
```

- **`NewGitLabClient(token, baseURL, webhookSecret)`** (`gitlab.go:30-50`):
  - 如果有 `baseURL`，使用 `gitlab.WithBaseURL(baseURL)` 创建客户端（支持自托管 GitLab）
  - 否则使用默认的 `gitlab.NewClient(token)` 连接 gitlab.com
  - 项目标识统一使用 `owner + "/" + repo` 格式（GitLab 的 "namespace/project" 模式）

### 3.2 MR → PRRecord 映射

GitLab 使用 Merge Request (MR) 而非 Pull Request。有两种映射函数：

**`gitLabMRToRecord`** (`gitlab.go:98-144`): 用于 `GetPR` 的完整 MR 信息映射
- `ID = fmt.Sprintf("%d", mr.ID)` — 全局 ID
- `PRNumber = int(mr.IID)` — 项目内的 IID（Human-readable 编号）
- `State` 转换: `"opened"` → `"open"`, `"merged"` → `"merged"`, `"closed"` → `"closed"`
- `HasConflict = mr.HasConflicts`
- `BranchInfo.HeadBranch = mr.SourceBranch`, `BaseBranch = mr.TargetBranch`
- `IsDraft = mr.WorkInProgress`

**`gitLabBasicMRToRecord`** (`gitlab.go:146-184`): 用于 `ListPRs` 的简洁版 MR 信息映射
- 与完整版基本相同，但不包含 `HasConflict` 和 `IsDraft`（BasicMergeRequest 不提供这些字段）

**`gitLabState`** (`gitlab.go:190-201`): 标准化状态字符串

**`gitLabHasConflict`** (`gitlab.go:186-188`): 简单的 `mr.HasConflicts` 透传

### 3.3 分页

与 GitHub 一致的 `resp.NextPage` 机制。SDK 的 `gitlab.ListOptions` 内置分页支持。

```go
opts := &gitlab.ListProjectMergeRequestsOptions{
    State:       strPtr(state),
    ListOptions: gitlab.ListOptions{PerPage: 100},
}
for {
    mrs, resp, err := c.client.MergeRequests.ListProjectMergeRequests(project, opts)
    if resp.NextPage == 0 {
        break
    }
    opts.Page = resp.NextPage
}
```

### 3.4 审批

**`ApprovePR`** (`gitlab.go:204-211`):
```go
c.client.MergeRequestApprovals.ApproveMergeRequest(project, int64(number),
    &gitlab.ApproveMergeRequestOptions{})
```

**`GetApprovals`** (`gitlab.go:436-450`):
```go
approvals, _, err := c.client.MergeRequests.GetMergeRequestApprovals(project, int64(number))
for _, approver := range approvals.ApprovedBy {
    if approver.User != nil {
        approvers = append(approvers, approver.User.Username)
    }
}
```

### 3.5 合并

**`MergePR`** (`gitlab.go:214-229`):
- GitLab 的合并方式由项目配置控制，SDK 不支持 `merge`/`rebase` 参数
- 唯一可配置的是 `Squash`（压缩合并）
- 当 `method == "squash"` 时，设置 `opts.Squash = true`

```go
opts := &gitlab.AcceptMergeRequestOptions{}
switch strings.ToLower(method) {
case "squash":
    opts.Squash = boolPtr(true)
}
_, _, err := c.client.MergeRequests.AcceptMergeRequest(project, int64(number), opts)
```

### 3.6 标签操作 (特殊模式)

GitLab 的标签操作比较特殊：**没有独立的 Add/Remove 标签 API**，必须读取当前标签列表后在 `UpdateMergeRequest` 中设置完整标签列表。

**`AddLabel`** (`gitlab.go:268-289`):
1. 先调用 `CreateLabel` 确保标签存在
2. 读取 MR 的当前标签列表: `MergeRequests.GetMergeRequest`
3. 追加新标签后通过 `UpdateMergeRequest` 设置完整列表

**`RemoveLabel`** (`gitlab.go:291-314`):
1. 读取 MR 当前标签列表
2. 排除目标标签
3. 通过 `UpdateMergeRequest` 设置剩余标签

### 3.7 审查与 CI

**`RequestReview`** (`gitlab.go:529-535`):
- GitLab API 没有专门的审查者请求端点
- 通过 `Notes.CreateMergeRequestNote` 发布评论提及审查者

**`GetCIStatus`** (`gitlab.go:390-409`):
- 调用 `Pipelines.ListProjectPipelines` 按 `SHA` 过滤
- 取最近的 pipeline 状态
- 状态映射: `"success"` → success, `"failed"/"canceled"` → failure, `"running"/"pending"` → pending

### 3.8 Revert 与 Diff

**`RevertPR`** (`gitlab.go:538-567`):
- 使用直接 HTTP POST 到 `${baseURL}/projects/${project}/merge_requests/${number}/revert`
- 携带 `PRIVATE-TOKEN` 头

**`GetDiffFiles`** (`gitlab.go:509-526`):
- 使用 `MergeRequests.ListMergeRequestDiffs` API
- 对每个 diff 条目同时收集 `NewPath` 和 `OldPath`（防止重命名/删除场景下的路径丢失）

---

## 4. Gitea / Forgejo / Codeberg 客户端

文件: `common/platforms/gitea.go`

### 4.1 SDK 与初始化

- **SDK**: `code.gitea.io/sdk/gitea`
- **客户端结构**:
```go
type GiteaClient struct {
    client        *gitea.Client
    token         string
    baseURL       string
    webhookSecret string
}
```

- **`NewGiteaClient(baseURL, token, webhookSecret)`** (`gitea.go:27-40`):
  - 使用 `gitea.NewClient(baseURL, gitea.SetToken(token))` 创建客户端
  - 如果创建失败（URL 无效、网络不通等），返回 `nil` 并记录警告日志
  - 注意：`NewGiteaClient` 可能返回 `nil`，调用方需要做空值检查

- **Forgejo 复用** (`gitea.go:497-499`):
```go
func NewForgejoClient(baseURL, token string, webhookSecret string) *GiteaClient {
    return NewGiteaClient(baseURL, token, webhookSecret)
}
```
Forgejo 是 Gitea 的社区分支，API 完全兼容，直接复用 Gitea 客户端。

- **Codeberg 复用** (`gitea.go:504-506`):
```go
func NewCodebergClient(token string, webhookSecret string) *GiteaClient {
    return NewForgejoClient("https://codeberg.org", token, webhookSecret)
}
```
Codeberg 是托管的 Forgejo 实例，默认 URL 为 `https://codeberg.org`。

### 4.2 手动分页

Gitea SDK **不支持内置 pagination token**，使用手动 `Page++` 方式。这是与 GitHub/GitLab 最大的实现差异。

```go
opts := gitea.ListPullRequestsOptions{
    State:       gitea.StateType(state),
    ListOptions: gitea.ListOptions{Page: 1, PageSize: 100},
}
for {
    prs, _, err := c.client.ListRepoPullRequests(owner, repo, opts)
    if len(prs) == 0 {
        break
    }
    // 处理 prs...
    if len(prs) < 100 {
        break  // 返回少于 PageSize 说明已到最后一页
    }
    opts.Page++
}
```

同样的手动分页策略也应用于 `ListBranches`。

### 4.3 PR → PRRecord 映射

**`giteaPRToRecord`** (`gitea.go:83-126`):

```go
func giteaPRToRecord(pr *gitea.PullRequest) *models.PRRecord {
    state := "open"
    if pr.HasMerged {
        state = "merged"
    } else if pr.State == gitea.StateClosed {
        state = "closed"
    }
    // ...
    record := &models.PRRecord{
        ID:             fmt.Sprintf("%d", pr.ID),
        Platform:       "gitea",
        PRNumber:       int(pr.Index),
        Author:         pr.Poster.UserName,
        Labels:         extractGiteaLabels(pr.Labels),
        HasConflict:    !pr.Mergeable,
        HTMLURL:        pr.HTMLURL,
    }
}
```

状态判断使用 Gitea 特有的 `HasMerged` 字段（而非 `State` 字段）。`Mergeable` 取反后映射为 `HasConflict`。

### 4.4 审批

**`ApprovePR`** (`gitea.go:137-146`):
```go
c.client.CreatePullReview(owner, repo, int64(number), gitea.CreatePullReviewOptions{
    State: gitea.ReviewStateApproved,
    Body:  "Approved by Asika",
})
```
使用 `CreatePullReview` API，设置 ReviewState 为 `ReviewStateApproved`。

**`GetApprovals`** (`gitea.go:401-414`):
- 调用 `ListPullReviews` 获取所有审查
- 筛选 `review.State == gitea.ReviewStateApproved` 且 `Reviewer` 非空的条目

### 4.5 合并 — 4 种 Style

**`MergePR`** (`gitea.go:149-167`):
Gitea 支持最多 4 种合并方式，通过 `MergeStyle` 枚举控制：

```go
style := gitea.MergeStyleMerge
switch strings.ToLower(method) {
case "squash":
    style = gitea.MergeStyleSquash
case "rebase":
    style = gitea.MergeStyleRebase
case "rebase-merge":
    style = gitea.MergeStyleRebaseMerge  // 创建 rebase merge commit
}
_, _, err := c.client.MergePullRequest(owner, repo, int64(number),
    gitea.MergePullRequestOption{Style: style})
```

| `method` 参数 | Gitea MergeStyle | 行为 |
|---------------|------------------|------|
| `"merge"` | `MergeStyleMerge` | 创建合并提交 |
| `"squash"` | `MergeStyleSquash` | 压缩后合并 |
| `"rebase"` | `MergeStyleRebase` | 变基后 Fast-forward，不保留合并分叉 |
| `"rebase-merge"` | `MergeStyleRebaseMerge` | 变基后创建合并提交，保留分叉历史 |

### 4.6 标签操作

**`AddLabel`** (`gitea.go:205-242`):
1. 调用 `ListRepoLabels` 获取仓库现有标签列表
2. 在列表中查找目标标签名；如果不存在则调用 `CreateLabel` 创建
3. 使用标签 ID 调用 `AddIssueLabels` 按 ID 添加

### 4.7 已知限制

| 功能 | 限制 | 代码位置 |
|------|------|----------|
| `GetPRCommits` | SDK v0.13.2 无 `GetPullRequestCommits` API，只能从 `GetPullRequest` 返回的 `MergedCommitID` 和 `Head.Sha` 取 | `gitea.go:431-445` |
| `GetDiffFiles` | 无结构化 diff API，调用 `GetPullRequestDiff` 获取原始 diff 文本，使用 `diff --git a/` 前缀解析文件名 | `gitea.go:449-494` |
| `MaintainerCanModify` | SDK 未暴露此字段，默认设为 `true` | `gitea.go:473-476` |

### 4.8 原始 Diff 解析

```go
func parseDiffFiles(diff string) []string {
    files := make([]string, 0)
    lines := strings.Split(diff, "\n")
    for _, line := range lines {
        if strings.HasPrefix(line, "diff --git a/") {
            parts := strings.SplitN(line, " b/", 2)
            if len(parts) == 2 {
                filePath := strings.TrimPrefix(parts[0], "diff --git a/")
                files = append(files, filePath)
            }
        }
    }
    return files
}
```

---

## 5. Bitbucket 客户端

文件: `common/platforms/bitbucket.go`

### 5.1 SDK 与初始化

- **SDK**: `github.com/ktrysmt/go-bitbucket`
- **特点**: go-bitbucket 是纯 HTTP 封装库，**非强类型 SDK**。绝大多数 API 返回 `interface{}`（实际是 `map[string]interface{}`），所有字段需要手动类型断言。
- **适用范围**: Bitbucket Cloud (`api.bitbucket.org/2.0`)，**不支持 Bitbucket Server**
- **客户端结构**:
```go
type BitbucketClient struct {
    client        *bitbucket.Client
    token         string
    webhookSecret string
}
```

- **`NewBitbucketClient(token, webhookSecret)`** (`bitbucket.go:28-38`):
  - 使用 `bitbucket.NewAPITokenAuth("", token)` 创建客户端
  - 如果创建失败（如空 token），仍返回一个 `webhookSecret` 已设置的客户端，其他方法会因 `client` 为 nil 而失败

### 5.2 PR 映射 — 手动类型断言

由于 go-bitbucket 返回 `interface{}`，`prToRecord` 方法完全依赖类型断言 (`bitbucket.go:48-116`):

```go
func (c *BitbucketClient) prToRecord(pr interface{}, owner, repo string) *models.PRRecord {
    m, ok := pr.(map[string]interface{})
    if !ok {
        return &models.PRRecord{Platform: "bitbucket"}
    }
    record := &models.PRRecord{
        Platform: "bitbucket",
        Events:   []models.PREvent{},
    }
    if id, ok := m["id"].(float64); ok {
        record.ID = fmt.Sprintf("%d", int(id))
        record.PRNumber = int(id)
    }
    if title, ok := m["title"].(string); ok {
        record.Title = title
    }
    // ... 更多字段手动解析
}
```

重要字段解析：
- `state` → 通过 `bbStateToPRState` 转换: `"OPEN"` → `"open"`, `"MERGED"` → `"merged"`, `"DECLINED"/"SUPERSEDED"` → `"closed"`
- `author` → 优先使用 `display_name`，回退到 `username`
- `source.branch.name` → `BranchInfo.HeadBranch`
- `destination.branch.name` → `BranchInfo.BaseBranch`
- `created_on`/`updated_on` → RFC3339 时间解析

### 5.3 局限性

Bitbucket 客户端有最多的平台限制：

| 方法 | 行为 | 说明 |
|------|------|------|
| `ReopenPR` | 返回错误 | Bitbucket API 无 reopen 端点 |
| `AddLabel` | 返回错误 | Bitbucket 不支持 PR 标签 |
| `RemoveLabel` | 返回错误 | 同上 |
| `CreateLabel` | 静默 no-op | 同上 |
| `ClosePR` | 调用 Decline API | Bitbucket 用 "decline"（拒绝）而非 "close" |
| `HasMultipleMergeMethods` | 固定返回 `false` | Bitbucket 合并策略在项目级别统一配置 |
| `GetDefaultMergeMethod` | 固定返回 `"merge"` | 同上 |

### 5.4 CI 状态 — Pipelines API

**`GetCIStatus`** (`bitbucket.go:292-349`):
- 调用 `Pipelines.List` 获取项目的 pipeline 列表
- 按 `-created_on` 排序（最新的在前）
- 遍历 pipeline 查找目标 commit 对应的状态
- 解析 `state.name` 和 `state.result.name` 的嵌套结构
- 状态映射: `COMPLETED + SUCCESSFUL` → `"success"`, `FAILED` → `"failure"`, `IN_PROGRESS/PENDING` → `"pending"`

```go
// Bitbucket pipeline 状态嵌套结构
// pipeline.state.name: "COMPLETED" | "IN_PROGRESS" | "PENDING"
// pipeline.state.result.name: "SUCCESSFUL" | "FAILED"
```

### 5.5 直接 HTTP 调用

由于 go-bitbucket SDK 功能有限，以下方法使用 `c.client.HttpClient.Do(req)` 直接调用 Bitbucket REST API：

| 方法 | REST 端点 |
|------|-----------|
| `RevertPR` | `POST /2.0/repositories/{owner}/{repo}/pullrequests/{number}/revert` |
| `GetPRBody` | `GET /2.0/repositories/{owner}/{repo}/pullrequests/{number}`（解析 `description` 字段） |
| `GetFileContent` | `GET /2.0/repositories/{owner}/{repo}/src/HEAD/{path}` |

---

## 6. Gerrit 客户端

文件: `common/platforms/gerrit.go`

### 6.1 SDK 与初始化

- **SDK**: `github.com/andygrunwald/go-gerrit`
- **特点**: Gerrit SDK 使用 `context.Context` 贯穿所有 API 调用
- **客户端结构**:
```go
type GerritClient struct {
    client        *gerrit.Client
    webhookSecret string
    baseURL       string
    username      string
    password      string
}
```

- **`NewGerritClient(url, username, password, webhookSecret)`** (`gerrit.go:28-48`):
  - 如果 URL、用户名、密码任一为空，返回 `nil`（禁用平台）
  - 使用 `gerrit.NewClient(context.Background(), url, nil)` 创建客户端
  - 设置 Basic Auth: `client.Authentication.SetBasicAuth(username, password)`

### 6.2 Change → PRRecord 映射

Gerrit 使用 "Change" 概念（每个 Gerrit 评审单元是一个 Change）。

**`gerritChangeToRecord`** (`gerrit.go:50-89`)：
- Change ID 格式: `"{owner}~{number}"`（`owner` 是 Gerrit 项目名）
- 状态映射: `"NEW"/"DRAFT"` → `"open"`, `"MERGED"` → `"merged"`, `"ABANDONED"` → `"closed"`
- `BranchInfo` 通过 `change.Branch` 和 `change.Revisions` 映射（Gerrit 的 `HeadBranch` 不可直接获取）

### 6.3 Code-Review 标签系统

Gerrit 使用特有的标签系统（Label），最核心的是 `"Code-Review"` 标签。

**标签值含义**:
| 标签值 | 含义 | `extractGerritLabels` 输出 |
|--------|------|--------------------------|
| +2 | Approved | `"Code-Review+2"` |
| +1 | Recommended | `"Code-Review+1"` |
| -1 | Disliked | `"Code-Review-1"` |
| -2 | Rejected | `"Code-Review-2"` |

**`extractGerritLabels`** (`gerrit.go:120-137`):
```go
for name, labelInfo := range change.Labels {
    if labelInfo.Approved.AccountID > 0 {
        labels = append(labels, name+"+2")
    } else if labelInfo.Rejected.AccountID > 0 {
        labels = append(labels, name+"-2")
    } else if labelInfo.Recommended.AccountID > 0 {
        labels = append(labels, name+"+1")
    } else if labelInfo.Disliked.AccountID > 0 {
        labels = append(labels, name+"-1")
    }
}
```

**`gerritIsApproved`** (`gerrit.go:139-147`): 检查 `change.Labels["Code-Review"]` 中被 approved 或 recommended。

### 6.4 审批与提交

**`ApprovePR`** (`gerrit.go:188-199`):
```go
review := &gerrit.ReviewInput{
    Labels: map[string]int{
        "Code-Review": 2,  // +2 审批
    },
}
_, _, err := c.client.Changes.SetReview(ctx, changeID, "current", review)
```

**`MergePR`** (`gerrit.go:201-207`):
```go
_, _, err := c.client.Changes.SubmitChange(ctx, changeID, &gerrit.SubmitInput{})
```
Gerrit 的 submit type（merge/squash/fast-forward-only/cherry-pick）在 `project.config` 中配置，SDK 不可控制。

### 6.5 Webhook 签名验证

**`VerifyWebhookSignature`** (`gerrit.go:350-356`):
```go
func (c *GerritClient) VerifyWebhookSignature(body []byte, signature string) bool {
    if c.webhookSecret == "" {
        slog.Warn("Gerrit webhook secret not configured, rejecting all webhooks")
        return false
    }
    return hmac.Equal([]byte(signature), []byte(c.webhookSecret))
}
```
Gerrit 使用简单的密钥对比（HMAC 直接比较），非 SHA256 哈希计算。

### 6.6 操作映射总表

| PlatformClient 方法 | Gerrit SDK 方法 |
|--------------------|-----------------|
| `GetPR` | `Changes.GetChangeDetail` |
| `ListPRs` | `Changes.QueryChanges`（使用 Gerrit Query 语法） |
| `ApprovePR` | `Changes.SetReview`（Code-Review: +2） |
| `MergePR` | `Changes.SubmitChange` |
| `ClosePR` | `Changes.AbandonChange` |
| `ReopenPR` | `Changes.RestoreChange` |
| `CommentPR` | `Changes.SetReview`（设置 Message） |
| `AddLabel` | `Changes.SetReview`（设置标签值 1） |
| `RemoveLabel` | `Changes.SetReview`（设置标签值 0） |
| `CreateLabel` | 不支持（需在 project.config 中手动配置） |
| `GetBranch` | `Projects.GetBranch` |
| `ListBranches` | `Projects.ListBranches` |
| `DeleteBranch` | `Projects.DeleteBranch` |
| `GetDefaultBranch` | `Projects.GetHEAD`（回退 "master"） |
| `GetCIStatus` | `Changes.QueryChanges` + 解析 `Labels["Verified"]` |
| `GetApprovals` | `Changes.GetChangeDetail` + 解析 `Code-Review` 标签 |
| `GetPRCommits` | `Changes.GetCommit` |
| `GetDiffFiles` | `Changes.ListFiles`（排除 `/COMMIT_MSG`） |
| `GetPRBranchInfo` | `Changes.GetChange` + 解析 `Branch`/`Revisions` |
| `RequestReview` | `Changes.AddReviewer` |
| `RevertPR` | `Changes.RevertChange` |
| `GetPRBody` | `Changes.GetChange`（取 `Subject`） |
| `GetFileContent` | 直接 HTTP GET |

---

## 7. 认证方式对比表

| 平台 | 客户端构造参数 | 认证方式 | SDK 调用 | 代码位置 |
|------|---------------|---------|----------|----------|
| GitHub | `token, webhookSecret, baseURL` | OAuth Token | `github.NewTokenClient(ctx, token)` | `github.go:29-42` |
| GitLab | `token, baseURL, webhookSecret` | PRIVATE-TOKEN | `gitlab.NewClient(token, gitlab.WithBaseURL(baseURL))` | `gitlab.go:30-50` |
| Gitea | `baseURL, token, webhookSecret` | Token (Bearer) | `gitea.NewClient(baseURL, gitea.SetToken(token))` | `gitea.go:27-40` |
| Forgejo | (复用 Gitea) | 同上 | 同上 | `gitea.go:497-499` |
| Codeberg | `token, webhookSecret` | 同上（默认 URL `https://codeberg.org`） | `NewForgejoClient("https://codeberg.org", token, webhookSecret)` | `gitea.go:504-506` |
| Bitbucket | `token, webhookSecret` | API Token Auth | `bitbucket.NewAPITokenAuth("", token)` | `bitbucket.go:28-38` |
| Gerrit | `url, username, password, webhookSecret` | HTTP Basic Auth | `client.Authentication.SetBasicAuth(username, password)` | `gerrit.go:28-48` |

```mermaid
graph TD
    subgraph 认证方式
        GitHub --> OAuth[OAuth Token Bearer]
        GitLab --> PrivateToken[PRIVATE-TOKEN]
        Gitea --> BearerToken[Token Bearer]
        Forgejo --> BearerToken
        Codeberg --> BearerToken
        Bitbucket --> APIToken[API Token Auth]
        Gerrit --> BasicAuth[HTTP Basic Auth]
    end
```

---

## 8. 分页策略对比表

| 平台 | 分页机制 | 每页大小 | 中断条件 | 代码模式 |
|------|----------|---------|----------|----------|
| GitHub | `resp.NextPage`（SDK 内置） | 100 | `NextPage == 0` | `for { ... if resp.NextPage == 0 { break } opts.Page = resp.NextPage }` |
| GitLab | `resp.NextPage`（SDK 内置） | 100 | `NextPage == 0` | 同上（与 GitHub 完全一致） |
| Gitea | 手动 `Page++` | 100 | `len(results) < PageSize` | `for { ... if len(prs) < 100 { break } opts.Page++ }` |
| Bitbucket | 手动解析 `values` 数组 | 100 (Pagelen) | SDK 未统一封装 | `result.(map[string]interface{})["values"].([]interface{})` |
| Gerrit | `QueryChanges` 带 `Limit` | 100 | 单次查询无分页 | `opt.Limit = 100` |

### 分页模式对比图

```mermaid
sequenceDiagram
    participant App
    participant API as 平台 API
    participant DB as 本地存储

    Note over App,DB: GitHub/GitLab 模式
    App->>API: ListPRs(page=1, per_page=100)
    API-->>App: 100 条 + resp.NextPage=2
    App->>DB: 存储
    App->>API: ListPRs(page=2, per_page=100)
    API-->>App: 100 条 + resp.NextPage=3
    App->>DB: 存储
    App->>API: ListPRs(page=3, per_page=100)
    API-->>App: 50 条 + resp.NextPage=0
    App->>DB: 存储
    Note over App: 结束: NextPage==0

    Note over App,DB: Gitea 手动模式
    App->>API: ListPRs(page=1, page_size=100)
    API-->>App: 100 条
    App->>DB: 存储
    App->>API: ListPRs(page=2, page_size=100)
    API-->>App: 100 条
    App->>DB: 存储
    App->>API: ListPRs(page=3, page_size=100)
    API-->>App: 30 条
    App->>DB: 存储
    Note over App: 结束: len(30) < 100
```

---

## 9. 合并方法检测

文件: `common/platforms/merge_checker.go`

### 9.1 检测流程

`CheckMergeMethods(cfg, clients)` 在系统启动时验证所有仓库的合并方法配置一致性。

```mermaid
flowchart TD
    A[CheckMergeMethods] --> B[遍历 RepoGroups]
    B --> C[对每个已配置的平台]
    C --> D{平台客户端存在?}
    D -->|是| E[checkPlatformMergeMethod]
    D -->|否| C
    E --> F[HasMultipleMergeMethods?]
    F -->|是| G[GetDefaultMergeMethod]
    G --> H[记录到日志]
    F -->|否| I[跳过]
    H --> C
    I --> C
    C --> J{所有平台检查完毕}
    J -->|是| K[ExitOnCheckFailed]
    K --> L{有错误?}
    L -->|是| M[os.Exit(1)]
    L -->|否| N[启动继续]
```

### 9.2 检查函数

**`checkPlatformMergeMethod`** (`merge_checker.go:88-112`):
1. 解析 `repo` 为 `owner/name` 格式
2. 调用 `client.HasMultipleMergeMethods` 检查是否有多种合并方式
3. 如果为 `true`，调用 `client.GetDefaultMergeMethod` 获取默认方式并记录日志
4. 如果获取默认方式失败，返回错误

**`checkGerritMergeMethod`** (`merge_checker.go:115-129`):
- Gerrit 特殊处理，因为 Gerrit 的合并类型在项目级别配置（submit type）
- 使用空 repo 名调用 `HasMultipleMergeMethods` 和 `GetDefaultMergeMethod`

### 9.3 各平台合并方法检测

| 平台 | `HasMultipleMergeMethods` 判定依据 | `GetDefaultMergeMethod` 优先级 |
|------|-----------------------------------|-------------------------------|
| GitHub | 检查 `AllowMergeCommit`、`AllowSquashMerge`、`AllowRebaseMerge` 中 > 1 为 true | squash > merge > rebase |
| GitLab | 固定返回 `false`（项目只允许一种配置） | 读取 `p.MergeMethod`（squash / rebase_merge / merge） |
| Gitea | 检查 `AllowMerge`、`AllowSquash`、`AllowRebase`、`AllowRebaseMerge` 中 > 1 为 true | squash > merge > rebase |
| Forgejo | 同 Gitea | 同 Gitea |
| Codeberg | 同 Gitea | 同 Gitea |
| Bitbucket | 固定返回 `false` | 固定返回 `"merge"` |
| Gerrit | 固定返回 `false`（submit type 在 project.config 中） | 固定返回 `"merge"` |

---

## 10. 平台对比总览

```mermaid
graph TB
    subgraph PlatformClient["PlatformClient Interface (common/platforms/interface.go)"]
        direction TB
        PR["PR Operations: GetPR, ListPRs, ApprovePR, MergePR, ClosePR, ReopenPR, CommentPR"]
        Label["Label Operations: AddLabel, RemoveLabel, CreateLabel"]
        Branch["Branch Operations: GetBranch, ListBranches, DeleteBranch, GetDefaultBranch"]
        CI["CI: GetCIStatus"]
        Merge["Merge Method: GetDefaultMergeMethod, HasMultipleMergeMethods"]
        Approval["Approval: GetApprovals"]
        Webhook["Webhook: VerifyWebhookSignature"]
        Detail["PR Detail: GetPRCommits, GetDiffFiles, GetPRBranchInfo"]
        Extra["Extra: RequestReview, RevertPR, GetPRBody, GetFileContent"]
    end

    subgraph Implementations["各平台实现"]
        GH["GitHubClient
        SDK: google/go-github/v69
        分页: NextPage 内置
        签名: HMAC-SHA256+SHA1
        特点: 最完整的实现"]
        GL["GitLabClient
        SDK: gitlab-org/api/client-go
        分页: NextPage 内置
        特点: 仅支持 squash 合并控制"]
        GT["Gitea/Forgejo/Codeberg
        SDK: code.gitea.io/sdk/gitea
        分页: 手动 Page++
        特点: 4 种合并 Style
        限制: 无 GetCommit API"]
        BB["BitbucketClient
        SDK: ktrysmt/go-bitbucket
        分页: 手动解析 values
        特点: 全部 map 手动断言
        限制: 无 Reopen/Labels"]
        GR["GerritClient
        SDK: andygrunwald/go-gerrit
        分页: Limit 限制
        特点: Code-Review 标签系统
        认证: HTTP Basic Auth"]
    end

    PlatformClient --> GH
    PlatformClient --> GL
    PlatformClient --> GT
    PlatformClient --> BB
    PlatformClient --> GR
```

### 各平台 Webhook 签名方式

| 平台 | HTTP 头部 | 签名算法 | 实现位置 |
|------|-----------|----------|----------|
| GitHub | `X-Hub-Signature-256` (优先), `X-Hub-Signature` (兼容) | HMAC-SHA256, HMAC-SHA1 | `github.go:366-386` |
| GitLab | `X-Hub-Signature-256` 或 `X-GitLab-Token` | HMAC-SHA256 或直接密钥对比 | `gitlab.go:455-473` |
| Gitea | `X-Hub-Signature` | HMAC-SHA256 | `gitea.go:417-427` |
| Bitbucket | `X-Hub-Signature` | HMAC-SHA256 (`sha256=` 前缀) | `bitbucket.go:390-398` |
| Gerrit | 自定义头部 | 直接 HMAC 密钥对比 | `gerrit.go:350-356` |

---

## 11. 错误处理与降级策略

当平台客户端调用失败时，系统采用统一的错误处理框架：

1. **短期失败**（网络超时、限流）：重试 `FailCount` 次，指数退避（`WebhookRetry` 机制）
2. **配置错误**（Token 无效、权限不足）：记录 AuditLog 并通知管理员
3. **功能不支持**（Bitbucket 的 Reopen/Labels、Gerrit 的 CreateLabel）：返回明确错误信息

```mermaid
flowchart TD
    A[API 调用] --> B{成功?}
    B -->|是| C[正常返回]
    B -->|否| D{错误类型?}
    D -->|"网络/限流"| E[重试（指数退避）]
    E --> F{重试成功?}
    F -->|是| C
    F -->|否| G[记录 WebhookRetry]
    D -->|"权限/Token"| H[记录 AuditLog]
    D -->|"功能不支持"| I[返回 Error 给调用方]
    D -->|"平台内部错误"| J[记录 + 通知]
    G --> K{超过重试次数?}
    K -->|是| L[标记为永久失败]
    L --> M[通知管理员]
```
