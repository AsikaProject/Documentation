# API 参考文档

> 基于 `routes.go` (438行) 实际路由定义自动提取。

## 路由分组结构

```mermaid
graph TD
    Root["/"] --> Health["GET /health"]
    Root --> Metrics["GET /metrics"]
    Root --> Manifest["GET /manifest.json"]
    Root --> SW["GET /sw.js"]
    Root --> WizardPage["GET /wizard"]
    Root --> LoginPage["GET /login"]
    Root --> PProf["/debug/pprof/*"]
    Root --> Webhook["POST /webhook/:repo_group/:platform"]
    Root --> Feishu["POST /api/v1/feishu/event"]
    Root --> API["/api/v1"]

    API --> Auth["/auth<br/>(公开)"]
    API --> Locale["POST /locale<br/>(公开)"]
    API --> Wizard["/wizard<br/>(公开)"]
    API --> Protected["(需认证)"]

    Protected --> APIKeys["/apikeys<br/>admin"]
    Protected --> Users["/users<br/>admin"]
    Protected --> PRs["/repos/:repo_group/prs<br/>viewer/operator/admin"]
    Protected --> Queue["/queue/:repo_group<br/>viewer/operator/admin"]
    Protected --> Logs["/logs<br/>viewer/operator/admin"]
    Protected --> Config["/config<br/>admin"]
    Protected --> Sync["/sync<br/>viewer/operator/admin"]
    Protected --> Test["/test<br/>admin"]
    Protected --> Feed["/feed<br/>admin 管理"]
    Protected --> Admin["/admin<br/>admin"]
    Protected --> Spaces["/spaces<br/>viewer/operator/admin"]
    Protected --> Stacks["/stacks<br/>viewer/operator/admin"]
    Protected --> Stale["/stale<br/>admin"]
    Protected --> SelfUpdate["/self-update<br/>admin"]
    Protected --> Fingerprints["/auth/fingerprints"]
    Protected --> SSR["SSR 页面<br/>(SSRAuthRequired)"]

    PRs --> PRRead["列表/详情/评论<br/>基础权限"]
    PRs --> PRApprove["approve 权限"]
    PRs --> PRClose["close 权限"]
    PRs --> PRReopen["reopen 权限"]
    PRs --> PRSpam["spam 权限"]
    PRs --> PRMerge["merge 权限"]
    PRs --> PRRevert["revert 权限"]
    PRs --> PRBatch["batch/label<br/>无额外权限"]
```

## 1. 公开端点（无需认证）

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/health` | 健康检查，返回数据库连接状态、运行时长、goroutine 数、内存占用 |
| GET | `/metrics` | 运行时指标 |
| GET | `/manifest.json` | PWA 应用清单 |
| GET | `/sw.js` | Service Worker 脚本 |
| GET | `/` | 根路径重定向：未配置→`/wizard`，有 token→`/dashboard`，否则→`/login` |
| GET | `/wizard` | 配置向导页面 (HTML) |
| GET | `/login` | 登录页面 (HTML) |
| POST | `/api/v1/auth/login` | 用户登录，返回 JWT token |
| POST | `/api/v1/auth/logout` | 用户登出 |
| POST | `/api/v1/locale` | 设置语言偏好 |
| GET | `/debug/pprof/*` | pprof 性能分析端点（仅在 `Server.EnablePprof` 为 true 时注册） |

## 2. 配置向导端点

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/wizard` | 获取向导步骤列表 |
| POST | `/api/v1/wizard/step/complete` | 完成向导所有步骤 |
| POST | `/api/v1/wizard/step/:step` | 提交单个向导步骤数据 |

## 3. Webhook 接收端点

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/webhook/:repo_group/:platform` | 接收来自 Git 平台的 Webhook 事件 (`github`, `gitlab`, `gitea`, `bitbucket`, `gerrit`) |
| POST | `/api/v1/feishu/event` | 接收飞书平台事件回调 |

## 4. API 密钥管理

**权限**: `admin`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/apikeys` | 创建新的 API 密钥 |
| GET | `/api/v1/apikeys` | 列出所有 API 密钥 |
| DELETE | `/api/v1/apikeys/:id` | 吊销指定 API 密钥 |

## 5. 用户管理

**权限**: `admin`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/users` | 列出所有用户 |
| POST | `/api/v1/users` | 创建新用户 |
| PUT | `/api/v1/users/:username` | 更新指定用户信息 |
| DELETE | `/api/v1/users/:username` | 删除指定用户 |

## 6. PR 操作端点

**基础权限**: `viewer` / `operator` / `admin` + `RequireRepoGroupAccess` + `RequireSpaceAccess`

### 6.1 查询与基础操作

| 方法 | 路径 | 权限要求 | 用途 |
|------|------|----------|------|
| GET | `/api/v1/repos/:repo_group/prs` | viewer/operator/admin | 获取 PR 列表 |
| POST | `/api/v1/repos/:repo_group/prs/sync` | viewer/operator/admin | 同步 PR 列表（复用 ListPRs handler） |
| GET | `/api/v1/repos/:repo_group/prs/:pr_id` | viewer/operator/admin | 获取单个 PR 详情 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/comment` | viewer/operator/admin | 评论 PR |
| POST | `/api/v1/repos/:repo_group/prs/batch/label` | viewer/operator/admin | 批量打标签 |

### 6.2 Approve（批准）

**权限**: `approve`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/approve` | 批准 PR |
| POST | `/api/v1/repos/:repo_group/prs/batch/approve` | 批量批准 PR |

### 6.3 Close（关闭）

**权限**: `close`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/close` | 关闭 PR |
| POST | `/api/v1/repos/:repo_group/prs/batch/close` | 批量关闭 PR |

### 6.4 Reopen（重新打开）

**权限**: `reopen`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/reopen` | 重新打开已关闭的 PR |

### 6.5 Spam（标记垃圾）

**权限**: `spam`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/spam` | 标记 PR 为垃圾 |

### 6.6 Merge（合并相关）

**权限**: `merge`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/rebase` | 对 PR 执行 rebase |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/cherry-pick` | 对 PR 执行 cherry-pick |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/schedule-merge` | 安排 PR 定时合并 |

### 6.7 Revert（回退）

**权限**: `revert`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/revert` | 回退 PR |

### 6.8 Assign（分配）

**权限**: `approve`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/assign` | 手动分配审查者 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/codeowners-assign` | 基于 CODEOWNERS 重新分配审查者 |

## 7. 合并队列端点

**基础权限**: `viewer` / `operator` / `admin` + `RequireRepoGroupAccess`

| 方法 | 路径 | 额外权限 | 用途 |
|------|------|----------|------|
| GET | `/api/v1/queue/:repo_group` | — | 获取合并队列状态 |
| POST | `/api/v1/queue/:repo_group/recheck` | `manage_queue` | 重新检查队列 |
| POST | `/api/v1/queue/:repo_group/rebase` | `manage_queue` | 对队列执行 rebase |
| DELETE | `/api/v1/queue/:repo_group` | `manage_queue` | 清空合并队列 |
| DELETE | `/api/v1/queue/:repo_group/:pr_id` | `manage_queue` | 从队列中移除指定 PR |

## 8. 配置管理

**权限**: `admin`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/config` | 获取当前配置 |
| PUT | `/api/v1/config` | 更新配置 |
| GET | `/api/v1/config/history` | 获取配置变更历史 |
| POST | `/api/v1/config/rollback` | 回滚配置到历史版本 |
| POST | `/api/v1/config/dry-run` | 配置变更试运行（验证不保存） |

## 9. 统计与报告

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/stats` | 登录用户 | 全局统计概览 |
| GET | `/api/v1/stats/team` | 登录用户 | 团队统计 |
| GET | `/api/v1/stats/bottlenecks` | 登录用户 | 瓶颈分析统计 |
| GET | `/api/v1/reports` | 登录用户 | 报告历史记录 |

## 10. 审计日志

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/logs` | viewer/operator/admin | 获取操作日志列表 |
| GET | `/api/v1/logs/export` | viewer/operator/admin | 导出操作日志 |
| GET | `/api/v1/audit` | 登录用户 | 审计日志页面 (HTML) |

## 11. 通知

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/users/:username/notifications` | 登录用户 | 获取用户通知偏好 |
| PUT | `/api/v1/users/:username/notifications` | 登录用户 | 更新用户通知偏好 |
| POST | `/api/v1/test/notify` | admin | 测试通知发送 |

## 12. 同步历史

**权限**: `viewer` / `operator` / `admin`

| 方法 | 路径 | 用途 |
|------|------|------|
| GET | `/api/v1/sync/history` | 获取同步历史记录 |
| POST | `/api/v1/sync/retry/:sync_id` | 重试失败的同步任务 |

## 13. 空间管理

**基础权限**: `viewer` / `operator` / `admin`

| 方法 | 路径 | 额外权限 | 用途 |
|------|------|----------|------|
| GET | `/api/v1/spaces` | — | 列出所有空间 |
| GET | `/api/v1/spaces/:name` | — | 获取空间详情 |
| GET | `/api/v1/spaces/:name/members` | — | 获取空间成员列表 |
| POST | `/api/v1/spaces` | admin | 创建新空间 |
| DELETE | `/api/v1/spaces/:name` | admin | 删除空间 |
| PUT | `/api/v1/spaces/:name/repo-groups` | admin | 更新空间的仓库组关联 |
| POST | `/api/v1/spaces/:name/members` | admin | 添加空间成员 |
| DELETE | `/api/v1/spaces/:name/members/:username` | admin | 移除空间成员 |

## 14. PR 堆栈

**基础权限**: `viewer` / `operator` / `admin`

| 方法 | 路径 | 额外权限 | 用途 |
|------|------|----------|------|
| GET | `/api/v1/stacks` | — | 列出所有 PR 堆栈 |
| GET | `/api/v1/stacks/:id` | — | 获取堆栈详情 |
| POST | `/api/v1/stacks` | `merge` | 创建新堆栈 |
| DELETE | `/api/v1/stacks/:id` | `merge` | 删除堆栈 |
| POST | `/api/v1/stacks/:id/members` | `merge` | 向堆栈添加成员 PR |
| DELETE | `/api/v1/stacks/:id/members/:pr_id` | `merge` | 从堆栈移除成员 PR |
| PUT | `/api/v1/stacks/:id/members/:pr_id/state` | `merge` | 更新堆栈成员状态 |
| POST | `/api/v1/stacks/repos/:repo_group/prs/:pr_id/sync` | `merge` | 从 PR 同步堆栈信息 |

## 15. 陈旧 PR

**权限**: `admin`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/stale/check` | 检查所有陈旧 PR |
| POST | `/api/v1/stale/check/:repo_group` | 检查指定仓库组的陈旧 PR |
| POST | `/api/v1/stale/unmark/:repo_group/:pr_number` | 取消 PR 的陈旧标记 |

## 16. RSS Feed

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/feed.xml` | 登录用户 | 获取全局 RSS Feed（支持 `?repo_group=<name>` 过滤） |
| GET | `/api/v1/feed/config` | admin | 查看 Feed 配置 |
| PUT | `/api/v1/feed/config` | admin | 更新 Feed 配置 |

## 17. 指纹认证

**基础权限**: 登录用户（JWT auth）

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/auth/fingerprints` | 注册新指纹令牌 |
| POST | `/api/v1/auth/fingerprints/verify` | 验证指纹令牌 |
| GET | `/api/v1/auth/fingerprints` | 列出当前用户的活跃指纹 |
| DELETE | `/api/v1/auth/fingerprints/:id` | 吊销指定指纹 |
| DELETE | `/api/v1/auth/fingerprints` | 吊销当前用户所有指纹 |

## 18. 临时令牌

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| POST | `/api/v1/auth/temp-token` | 登录用户 | 生成短期 JWT 临时令牌（有效期 1m–24h），携带 `permissions` 映射用于细粒度授权 |

## 19. Webhook 健康

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/webhooks/health` | 登录用户 | 获取各平台 Webhook 健康状态 |

## 20. 其他端点

### 20.1 Issue-PR 关联

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/repos/:repo_group/issues/:issue_id/prs` | 登录用户 | 获取与 Issue 关联的 PR 列表 |
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/issues` | 登录用户 | 获取 PR 关联的 Issue 列表 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/sync-links` | 登录用户 | 同步 Issue-PR 关联 |

### 20.2 PR 模板

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/repos/:repo_group/template` | 登录用户 | 获取 PR 模板 |
| POST | `/api/v1/repos/:repo_group/template/fetch` | 登录用户 | 拉取远程 PR 模板 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/checklist` | 登录用户 | 检查 PR checklist 完成情况 |

### 20.3 PR 依赖

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/dependencies` | 登录用户 | 获取 PR 的依赖列表 |
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/dependents` | 登录用户 | 获取依赖此 PR 的 PR 列表 |
| POST | `/api/v1/repos/:repo_group/prs/:pr_id/sync-deps` | 登录用户 | 同步 PR 依赖关系 |

### 20.4 跨空间依赖

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/repos/:repo_group/prs/:pr_id/cross-space-deps` | 登录用户 | 列出 PR 的跨空间依赖 |
| GET | `/api/v1/cross-space-deps/:source_pr_id/:target_pr_id` | 登录用户 | 获取指定跨空间依赖详情 |
| POST | `/api/v1/cross-space-deps/:source_pr_id/:target_pr_id/resolve` | 登录用户 | 解决跨空间依赖 |

### 20.5 管理功能

**权限**: `admin`

| 方法 | 路径 | 用途 |
|------|------|------|
| POST | `/api/v1/admin/backup` | 创建备份 |
| GET | `/api/v1/admin/backups` | 列出备份 |
| POST | `/api/v1/admin/restore` | 从备份恢复 |
| GET | `/api/v1/self-update/check` | 检查应用更新 |
| GET | `/api/v1/self-update/run` | 执行 Web 更新 |

### 20.6 实时事件

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/events` | 登录用户 | SSE 实时事件流，订阅 PR 事件（每 30s 发送 ping 保活） |

### 20.7 用量统计

| 方法 | 路径 | 权限 | 用途 |
|------|------|------|------|
| GET | `/api/v1/usage` | 登录用户 | 获取用量统计 |

## 21. SSR 页面路由

**中间件**: `SSRAuthRequired`

| 方法 | 路径 | 页面 | 用途 |
|------|------|------|------|
| GET | `/dashboard` | `dashboard.html` | 仪表盘 |
| GET | `/prs` | `pr_list.html` | PR 列表 |
| GET | `/repos/:repo_group/prs/:pr_id` | `pr_detail.html` | PR 详情 |
| GET | `/queue` | `queue.html` | 合并队列 |
| GET | `/users` | `users.html` | 用户管理 |
| GET | `/config` | `config.html` | 配置管理 |
| GET | `/apikeys` | `apikeys.html` | API 密钥管理 |
| GET | `/settings` | `settings.html` | 个人设置 |
| GET | `/usage` | `usage.html` | 用量统计 |
| GET | `/spaces` | `spaces.html` | 团队空间 |
| GET | `/team` | `team.html` | 团队统计 |
| GET | `/notifications` | `notifications.html` | 通知偏好 |
| GET | `/reports` | `reports.html` | 报告页面 |

## 权限模型速查

| 权限 | viewer | operator | admin |
|------|--------|----------|-------|
| 查看 PR | ✅ | ✅ | ✅ |
| 批准 PR | ❌ | 可配置 | ✅ |
| 合并/Rebase | ❌ | 可配置 | ✅ |
| 关闭 PR | ❌ | 可配置 | ✅ |
| 重新打开 | ❌ | 可配置 | ✅ |
| 标记垃圾 | ❌ | 可配置 | ✅ |
| 管理队列 | ❌ | 可配置 | ✅ |
| 回退 PR | ❌ | 可配置 | ✅ |
| 用户管理 | ❌ | ❌ | ✅ |
| 配置管理 | ❌ | ❌ | ✅ |

## 中间件链说明

```
全局: initCheck → Locale → Logger → Recovery → Metrics → CORS → RateLimit
路由级: AuthMiddleware → FingerprintMiddleware (可选)
操作级: RequireRole / RequireAnyRole / RequirePermission
资源级: RequireRepoGroupAccess / RequireRepoAccess / RequireSpaceAccess
SSR 页: SSRAuthRequired (JWT 会话校验)
```

---

*本文档基于 `daemon/server/routes.go` 自动提取，所有端点路径均来自实际路由定义。*
