# 平台 API 客户端

## PlatformClient 接口

所有平台操作统一通过 `common/platforms/interface.go:23` 定义的 `PlatformClient` 接口调用，共 **22 个方法**:

### PR 操作 (10)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetPR` | `(ctx, owner, repo, number) -> (*PRRecord, error)` | 获取单个 PR/MR/Change |
| `ListPRs` | `(ctx, owner, repo, state) -> ([]*PRRecord, error)` | 按状态列出 PR |
| `ApprovePR` | `(ctx, owner, repo, number) -> error` | 审批通过 |
| `MergePR` | `(ctx, owner, repo, number, method) -> error` | 合并/提交 |
| `ClosePR` | `(ctx, owner, repo, number) -> error` | 关闭/废弃 |
| `ReopenPR` | `(ctx, owner, repo, number) -> error` | 重新打开/恢复 |
| `CommentPR` | `(ctx, owner, repo, number, body) -> error` | 添加评论 |
| `AddLabel` | `(ctx, owner, repo, number, label, color) -> error` | 添加标签 |
| `RemoveLabel` | `(ctx, owner, repo, number, label) -> error` | 移除标签 |
| `CreateLabel` | `(ctx, owner, repo, name, color, description) -> error` | 创建标签 |

### 分支操作 (4)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetBranch` | `(ctx, owner, repo, branch) -> (bool, error)` | 检查分支是否存在 |
| `ListBranches` | `(ctx, owner, repo) -> ([]string, error)` | 列出所有分支 |
| `DeleteBranch` | `(ctx, owner, repo, branch) -> error` | 删除分支 |
| `GetDefaultBranch` | `(ctx, owner, repo) -> (string, error)` | 获取默认分支名 |

### CI 状态 (1)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetCIStatus` | `(ctx, owner, repo, commitSHA) -> (string, error)` | 返回 `success`/`failure`/`pending`/`none`/`unknown` |

### 合并方法检测 (2)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetDefaultMergeMethod` | `(ctx, owner, repo) -> (string, error)` | 获取默认合并方式 |
| `HasMultipleMergeMethods` | `(ctx, owner, repo) -> (bool, error)` | 是否有多种合并方式可用 |

### 审批状态 (1)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetApprovals` | `(ctx, owner, repo, number) -> ([]string, error)` | 返回审批人列表 |

### Webhook (1)
| 方法 | 签名 | 用途 |
|------|------|------|
| `VerifyWebhookSignature` | `(body, signature) -> bool` | 验证 webhook 签名 |

### PR 详情 (3)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetPRCommits` | `(ctx, owner, repo, number) -> ([]string, error)` | 获取 PR 的所有 commit SHA |
| `GetDiffFiles` | `(ctx, owner, repo, number) -> ([]string, error)` | 获取变更文件列表 |
| `GetPRBranchInfo` | `(ctx, owner, repo, number) -> (*PRBranchInfo, error)` | 获取分支元信息(用于 rebase) |

### 审阅人 & 回滚 (2)
| 方法 | 签名 | 用途 |
|------|------|------|
| `RequestReview` | `(ctx, owner, repo, number, reviewers) -> error` | 请求审阅 |
| `RevertPR` | `(ctx, owner, repo, number) -> (*PRRecord, error)` | 创建 revert PR |

### PR 正文 & 文件 (2)
| 方法 | 签名 | 用途 |
|------|------|------|
| `GetPRBody` | `(ctx, owner, repo, number) -> (string, error)` | 获取 PR 描述 |
| `GetFileContent` | `(ctx, owner, repo, path) -> (string, error)` | 获取仓库文件内容 |

---

## GitHub / GHE 客户端 (`github.go`)

- **SDK**: `github.com/google/go-github/v69`
- **认证**: `NewGitHubClient(token, webhookSecret, baseURL)`, 使用 `github.NewTokenClient` 创建 OAuth 令牌客户端
- **Enterprise**: `baseURL` 非空时调用 `httpClient.WithEnterpriseURLs(baseURL, baseURL)` 切换到 GHE API (`github.go:30-36`)

### 分页策略
使用 SDK 内置 `resp.NextPage` 机制。所有列表操作(PR、分支、commit、diff files)统一模式: `PerPage: 100` 循环直到 `NextPage == 0`。例如 `ListPRs` 中的分页 (`github.go:83-119`):

```go
opts := &github.PullRequestListOptions{State: state, ListOptions: github.ListOptions{PerPage: 100}}
for {
    prs, resp, err := c.client.PullRequests.List(ctx, owner, repo, opts)
    // ...
    if resp.NextPage == 0 { break }
    opts.Page = resp.NextPage
}
```

### PR → PRRecord 映射
- `GetPR` → `pr.GetNumber()`, `pr.GetTitle()`, `pr.GetUser().GetLogin()`, `pr.GetState()`, `extractLabels(pr.Labels)`, `pr.GetMergeCommitSHA()`, `!pr.GetMergeable()` 映射为 `HasConflict`, `pr.GetHTMLURL()`
- `BranchInfo`: `HeadBranch = pr.GetHead().GetRef()`, `HeadSHA = pr.GetHead().GetSHA()`, `BaseBranch = pr.GetBase().GetRef()`
- `IsDraft`: 仅在 `ListPRs` 中设置 `pr.GetDraft()`

### 审批
`ApprovePR` → `PullRequests.CreateReview` 传入 `Event: "APPROVE"` (`github.go:133-141`)
`GetApprovals` → `PullRequests.ListReviews`, 筛选 `review.GetState() == "APPROVED"` (`github.go:348-361`)

### 合并
`MergePR` → `PullRequests.Merge` 传入 `MergeMethod` 参数 (`github.go:144-162`)。默认 `"merge"`。检查 `result.GetMerged()` 确认成功。

### 评论
`CommentPR` 复用 GitHub Issues API: `Issues.CreateComment` (`github.go:187-195`)

### 标签
`AddLabel` 先 `CreateLabel` (已存在则跳过), 再 `Issues.AddLabelsToIssue` (`github.go:198-210`)

### Revert
`RevertPR` → 直接 POST REST API `https://api.github.com/repos/{owner}/{repo}/pulls/{number}/revert` 携带 Bearer token (`github.go:455-490`)

---

## GitLab 客户端 (`gitlab.go`)

- **SDK**: `gitlab.com/gitlab-org/api/client-go`
- **认证**: `NewGitLabClient(token, baseURL, webhookSecret)`, 可选 `gitlab.WithBaseURL(baseURL)` 支持自托管
- **项目标识**: 统一使用 `owner + "/" + repo` 格式

### MR → PRRecord 映射
- 方法与 github.go 对称，但 GitLab 概念为 Merge Request (MR)
- `GetPR` → `MergeRequests.GetMergeRequest`, `ListPRs` → `MergeRequests.ListProjectMergeRequests`
- 两套映射函数: `gitLabMRToRecord` (详情)和 `gitLabBasicMRToRecord` (列表简洁版)
- 状态转换: `"opened"` → `"open"`, `"merged"` → `"merged"`, `"closed"` → `"closed"`
- `HasConflict` → `mr.HasConflicts`
- `BranchInfo`: `HeadBranch = mr.SourceBranch`, `BaseBranch = mr.TargetBranch`
- `IsDraft` → `mr.WorkInProgress`

### 分页策略
与 GitHub 一致的 `resp.NextPage` 机制。

### 审批与合并
- `ApprovePR` → `MergeRequestApprovals.ApproveMergeRequest`
- `GetApprovals` → `MergeRequests.GetMergeRequestApprovals`, 遍历 `approvals.ApprovedBy`
- `MergePR` → 仅支持 squash (`gitlab.go:214-229`). switch 命中 `"squash"` 设置 `opts.Squash = true`, 其他 method 不做额外配置. **注意**: GitLab 合并方式由项目配置控制，SDK 不支持 `merge`/`rebase` 参数。

### 标签
- `AddLabel` → 先 `CreateLabel`, 再读取当前 MR 标签列表, 追加后通过 `UpdateMergeRequest` 设置完整标签列表 (`gitlab.go:268-289`)
- `RemoveLabel` → 同理, 读取当前标签, 排除目标后重新设置 (`gitlab.go:291-314`)

---

## Gitea / Forgejo / Codeberg 客户端 (`gitea.go`)

- **SDK**: `code.gitea.io/sdk/gitea`
- **认证**: `NewGiteaClient(baseURL, token, webhookSecret)` 使用 `gitea.NewClient(baseURL, gitea.SetToken(token))`
- **Forgejo**: `NewForgejoClient` 直接调用 `NewGiteaClient` — Forgejo 是 Gitea 的分支, API 兼容 (`gitea.go:497-499`)
- **Codeberg**: `NewCodebergClient(token, webhookSecret)` → `NewForgejoClient("https://codeberg.org", ...)` (`gitea.go:504-506`)

### 手动分页
**SDK 不支持内置 pagination token**, 采用手动 `Page++` 方式 (`gitea.go:54-78`):

```go
opts := gitea.ListPullRequestsOptions{State: gitea.StateType(state), ListOptions: gitea.ListOptions{Page: 1, PageSize: 100}}
for {
    prs, _, err := c.client.ListRepoPullRequests(owner, repo, opts)
    if len(prs) == 0 { break }
    // process...
    if len(prs) < 100 { break }
    opts.Page++
}
```

其他列表操作 (branches) 同理。

### 合并方法
支持 4 种 style: `MergeStyleMerge`, `MergeStyleSquash`, `MergeStyleRebase`, `MergeStyleRebaseMerge` (`gitea.go:149-167`)

### 标签操作
`AddLabel` → 先 `ListRepoLabels` 查找/创建标签 ID, 再 `AddIssueLabels` 按 ID 添加 (`gitea.go:205-242`)

### 限制
- `GetPRCommits`: SDK v0.13.2 无 `GetPullRequestCommits`, 从 `GetPullRequest` 返回的 `MergedCommitID` 和 `Head.Sha` 取 SHA (`gitea.go:431-445`)
- `GetDiffFiles`: 解析原始 diff (`GetPullRequestDiff`) 字符串, 用 `diff --git a/` 前缀提取文件名 (`gitea.go:449-494`)
- `MaintainerCanModify`: SDK 未暴露, 默认 `true` (`gitea.go:473-476`)

---

## Bitbucket 客户端 (`bitbucket.go`)

- **SDK**: `github.com/ktrysmt/go-bitbucket` — **纯 HTTP 封装, 无强类型 SDK**
- **认证**: `NewBitbucketClient(token, webhookSecret)` 使用 `bitbucket.NewAPITokenAuth`
- **适用范围**: Bitbucket Cloud (`api.bitbucket.org/2.0`), **不支持 Bitbucket Server**

### 响应解析
Bitbucket SDK 返回 `interface{}` (实际是 `map[string]interface{}`), 所有字段需手动类型断言 (`bitbucket.go:48-116`):

```go
m, ok := pr.(map[string]interface{})
title, ok := m["title"].(string)
state, ok := m["state"].(string)
```

### 局限性
| 方法 | 行为 | 原因 |
|------|------|------|
| `ReopenPR` | 返回 `error: "bitbucket does not support reopening PRs via API"` | Bitbucket API 无 reopen 端点 |
| `AddLabel` | 返回 error | Bitbucket 不支持 PR 标签 |
| `RemoveLabel` | 返回 error | 同上 |
| `CreateLabel` | 静默 no-op | 同上 |
| `MergePR` | 支持 `MergeStrategy` | 使用 SDK 的 `PullRequestsMergeStrategy` |
| `ClosePR` | 调用 Decline API | Bitbucket 用 "decline" 而非 "close" |
| `GetCIStatus` | 手动解析 pipeline 响应 | SDK 无 CI 状态封装 |
| `HasMultipleMergeMethods` | 固定返回 `false` | Bitbucket 策略由项目统一配置 |

### 分页
Bitbucket SDK 的 `List` 方法同样返回 `map[string]interface{}`, 需从 `"values"` 键提取列表 (`bitbucket.go:155-169`)。`ListBranches` 通过 `Pagelen: 100` 参数控制单页大小。

### 直接 HTTP 调用
`RevertPR`, `GetPRBody`, `GetFileContent` 等使用 `c.client.HttpClient.Do(req)` 直接调用 REST API, 因为 go-bitbucket SDK 不支持这些操作。

---

## Gerrit 客户端 (`gerrit.go`)

- **SDK**: `github.com/andygrunwald/go-gerrit`
- **认证**: Basic Auth (`client.Authentication.SetBasicAuth(username, password)`), 所有方法使用 `context.Context`
- **限制**: `NewGerritClient` 要求 URL、用户名、密码均非空, 否则返回 `nil` 并禁用平台

### Change → PRRecord 映射
- 标识: `"owner~number"` 格式作为 change ID
- 状态映射: `"NEW"/"DRAFT"` → `"open"`, `"MERGED"` → `"merged"`, `"ABANDONED"` → `"closed"`
- `Labels`: 从 `change.Labels` 提取, 格式为 `labelName+"+2"/"+1"/"-1"/"-2"` (`gerrit.go:120-137`)
- `IsApproved`: `change.Labels["Code-Review"]` 有 approved 或 recommended (`gerrit.go:139-147`)

### Code-Review 标签系统
- `ApprovePR` → `SetReview` 设置 `Labels: {"Code-Review": 2}` (`gerrit.go:188-199`)
- `AddLabel` → `SetReview` 设置目标标签为 `1` (`gerrit.go:236-247`)
- `RemoveLabel` → `SetReview` 设置目标标签为 `0` (`gerrit.go:249-260`)
- `GetApprovals` → 检查 `change.Labels["Code-Review"]` 的 approved/recommended 用户 (`gerrit.go:331-348`)
- `GetCIStatus` → 检查 `change.Labels["Verified"]` 的 approved/rejected (`gerrit.go:301-321`)
- `CreateLabel` → 仅记录 warning, Gerrit 标签需在 `project.config` 中手动配置 (`gerrit.go:262-265`)

### 操作映射
| PR 操作 | Gerrit 操作 |
|---------|------------|
| `GetPR` | `Changes.GetChangeDetail` |
| `ListPRs` | `Changes.QueryChanges` (Gerrit query 语法) |
| `MergePR` | `Changes.SubmitChange` |
| `ClosePR` | `Changes.AbandonChange` |
| `ReopenPR` | `Changes.RestoreChange` |
| `CommentPR` | `Changes.SetReview` 设置 `Message` |
| `MergePR` | Gerrit submit type 在 `project.config` 配置, SDK 不可控 |
| `HasMultipleMergeMethods` | 固定返回 `false` — Gerrit submit type 在 project config 中配置 |
| `GetDefaultMergeMethod` | 固定返回 `"merge"` |

---

## 认证方式对比

| 平台 | 客户端创建参数 | 认证方式 | 代码位置 |
|------|---------------|---------|---------|
| GitHub | `token, webhookSecret, baseURL` | OAuth token (`github.NewTokenClient`) | `github.go:29-42` |
| GitLab | `token, baseURL, webhookSecret` | PRIVATE-TOKEN (`gitlab.NewClient`) | `gitlab.go:30-50` |
| Gitea | `baseURL, token, webhookSecret` | Token (`gitea.SetToken`) | `gitea.go:27-40` |
| Forgejo | 复用 Gitea | 同上 | `gitea.go:497-499` |
| Codeberg | `token, webhookSecret` | 同上 (默认 URL `https://codeberg.org`) | `gitea.go:504-506` |
| Bitbucket | `token, webhookSecret` | API Token Auth (`bitbucket.NewAPITokenAuth`) | `bitbucket.go:28-38` |
| Gerrit | `url, username, password, webhookSecret` | HTTP Basic Auth | `gerrit.go:28-48` |

---

## 分页策略对比

| 平台 | 机制 | 每页大小 | 中断条件 | SDK 响应字段 |
|------|------|---------|---------|------------|
| GitHub | `resp.NextPage` (内置) | 100 | `NextPage == 0` | `resp.NextPage` |
| GitLab | `resp.NextPage` (内置) | 100 | `NextPage == 0` | `resp.NextPage` |
| Gitea | 手动 `Page++` | 100 | `len(results) < 100` | 无 pagination token |
| Bitbucket | 手动解析 `values` 数组 | 100 (Pagelen) | SDK 未统一封装 | 无 pagination token |
| Gerrit | `QueryChanges` 带 `Limit: 100` | 100 | 单次查询(无分页) | 无 pagination |

---

## 合并方法检测 (`merge_checker.go`)

`common/platforms/merge_checker.go` 中的 `CheckMergeMethods(cfg, clients)` 在启动时验证所有仓库的合并方法配置一致性。

### 检测流程
1. 遍历所有 `RepoGroups`
2. 对每个已配置的平台仓库, 调用 `checkPlatformMergeMethod`
3. 检查 `HasMultipleMergeMethods`: 如果为 `true`, 则获取 `GetDefaultMergeMethod` 作为运行时的合并方式
4. Gerrit 特殊处理: `checkGerritMergeMethod` 使用空 repo 名 (`merge_checker.go:115-129`)
5. 如果检测失败, `ExitOnCheckFailed` 会 `os.Exit(1)` (`merge_checker.go:132-137`)

### 各平台合并方法检测

| 平台 | `HasMultipleMergeMethods` 判定 | `GetDefaultMergeMethod` 优先级 |
|------|-------------------------------|-------------------------------|
| GitHub | 检查 `AllowMergeCommit`, `AllowSquashMerge`, `AllowRebaseMerge` 中 > 1 为 true | squash > merge > rebase |
| GitLab | 固定返回 `false` | 读取 `p.MergeMethod` (squash / rebase_merge / merge) |
| Gitea | 检查 `AllowMerge`, `AllowSquash`, `AllowRebase`, `AllowRebaseMerge` 中 > 1 为 true | squash > merge > rebase |
| Bitbucket | 固定返回 `false` | 固定 `"merge"` |
| Gerrit | 固定返回 `false` | 固定 `"merge"` |
