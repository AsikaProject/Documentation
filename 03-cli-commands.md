# CLI 命令参考

## 入口

`cmd/asika/main.go` 是 CLI 入口，调用 `commands.RootCmd.Execute()`。所有命令使用 [cobra](https://github.com/spf13/cobra) 框架实现。

```go
func main() {
    if err := commands.RootCmd.Execute(); err != nil {
        os.Exit(1)
    }
}
```

## 全局标志

通过在 `commands/root.go` 的 `init()` 中注册 `PersistentFlags`，所有子命令均可使用：

| 标志 | 简写 | 默认值 | 说明 |
|------|------|--------|------|
| `--token` | `-t` | `""` | JWT Token 或 API Key；也支持 `ASIKA_TOKEN` 环境变量或 `~/.config/asika/config.json` |
| `--server` | `-s` | `http://localhost:8080` | Asikad 服务器地址；也支持 `ASIKA_SERVER` 环境变量 |
| `--output` | `-o` | `table` | 输出格式：`table`、`json`、`yaml` |

**Token 与 API Key 的区别**：JWT Token 通过 `asika login` 获取，使用 `Authorization: Bearer` 头；API Key 以 `ak_` 开头，使用 `X-API-Key` 自定义头，用于 CI/CD 等长期集成场景。

## 配置存储

CLI 配置保存在 `~/.config/asika/config.json`（JSON 格式），包含 `server` 地址和 `token`。由 `login` 命令的 `--save` 标志写入。

## 完整命令树

```mermaid
graph TB
    asika[asika - PR 管理 CLI] --> login[login - JWT 登录或保存 API Key]
    asika --> wizard[wizard - 交互式配置向导]
    asika --> config[config - 配置管理]
    asika --> pr[pr - PR 操作]
    asika --> queue[queue - 合并队列]
    asika --> rules[rules - 标签规则管理]
    asika --> stats[stats - DORA 指标统计]
    asika --> watch[watch - 实时监控]
    asika --> stale[stale - 陈旧 PR 管理]
    asika --> sync[sync - 同步历史]
    asika --> version[version - 版本信息]
    asika --> user[user - 用户管理]
    asika --> apikey[apikey - API 密钥管理]
    asika --> self-update[self-update - 自更新]
    asika --> cherry-pick[cherry-pick - Cherry-Pick 提交]
    asika --> rebase[rebase - Rebase PR]
```

## 各命令详细说明

### `asika login` — JWT 登录或保存 API Key

- **文件**: `lib/commands/login.go`
- **用途**: 向服务端 `/api/v1/auth/login` 发送用户名密码获取 JWT Token，或直接使用 API Key
- **标志**:
  - `--username` / `-u` — 用户名（为空时交互提示）
  - `--password` / `-p` — 密码（为空时交互提示）
  - `--api-key` — 直接使用 API Key 而非 JWT，适合从 WebUI 获取的 Key
  - `--save` — 将 Token/Server 保存到 `~/.config/asika/config.json`

### `asika wizard` — 交互式配置向导

- **文件**: `lib/commands/init.go`
- **用途**: 连接 asikad 服务器，分步引导配置（模式 → 数据库 → 平台 Token → 仓库组 → 管理员账号），最终通过 `POST /api/v1/wizard/step/complete` 将配置写入服务端并创建管理员用户
- **标志**:
  - `--file` — 从已有 TOML 配置文件预填（仍需要交互输入管理员密码）
- **向导步骤**: 操作模式选择（single/multi）→ 数据库类型和路径（bbolt/mongo）→ 平台 Token → 仓库组配置 → 管理员用户名/密码
- 如果服务器已初始化，向导会提示使用 `asika login` 登录

### `asika config` — 配置管理

- **文件**: `lib/commands/config.go`
- **子命令**:
  - `config show` — 查看当前配置（敏感字段已脱敏），GET `/api/v1/config`
  - `config set --file <path>` — 从 TOML 文件更新配置
  - `config reload` — 热加载配置（无需重启服务）

### `asika pr` — PR 操作

- **文件**: `lib/commands/pr.go`
- **子命令**:
  - `pr list [repo_group]` — 列出 PR，支持 `--state`（open/closed/merged）和 `--platform` 过滤
  - `pr show [repo_group] [pr_id]` — 显示 PR 详情
  - `pr approve [repo_group] [pr_id]` — 审批 PR
  - `pr close [repo_group] [pr_id]` — 关闭 PR，支持 `--reason` 附加原因标签
  - `pr reopen [repo_group] [pr_id]` — 重新打开 PR
  - `pr revert [repo_group] [pr_id]` — 回滚已合并的 PR
  - `pr spam [repo_group] [pr_id]` — 标记为垃圾 PR（关闭 + 记录作者），`--undo` 撤销
  - `pr comment [repo_group] [pr_id] [body]` — 评论 PR
  - `pr schedule-merge [repo_group] [pr_id] --at <time>` — 定时合并
  - `pr batch-approve [repo_group] [id1,id2,...]` — 批量审批
  - `pr batch-close [repo_group] [id1,id2,...]` — 批量关闭
  - `pr batch-label [repo_group] [id1,id2,...] --label <name>` — 批量打标签
- 所有写操作使用 `handleWriteResponse` 统一处理响应（显示 message 或 error）

### `asika queue` — 合并队列管理

- **文件**: `lib/commands/queue.go`
- **子命令**:
  - `queue list [repo_group]` — 查看合并队列，GET `/api/v1/queue/{repo_group}`
  - `queue recheck [repo_group]` — 触发队列重新检查
  - `queue clear [repo_group]` — 清空队列
  - `queue remove [repo_group] [pr_id]` — 从队列中移除指定 PR

### `asika rules` — 标签规则管理

- **文件**: `lib/commands/rules.go`
- **子命令**:
  - `rules list` — 列出所有标签规则，GET `/api/v1/rules/labels`
  - `rules add [pattern] [label]` — 添加标签规则
  - `rules remove [pattern]` — 删除标签规则

### `asika stats` — DORA 指标统计

- **文件**: `lib/commands/stats.go`
- **用途**: 显示 DORA 指标和概览统计，GET `/api/v1/stats`
- **标志**:
  - `--period` — 统计周期（天数）

### `asika watch` — 实时监控

- **文件**: `lib/commands/watch.go`
- **用途**: 轮询 asikad 服务器，实时显示 PR 和队列状态变化
- **子命令**:
  - `watch prs [repo_group]` — 实时查看 PR 变更，`--interval` 指定轮询间隔（秒）
  - `watch stats` — 实时查看 DORA 指标和队列状态
  - `watch team` — 实时查看团队贡献者统计
  - `watch stream` — 通过 SSE 流式接收实时事件

### `asika stale` — 陈旧 PR 管理

- **文件**: `lib/commands/stale.go`
- **用途**: 扫描并管理长时间未活动的 PR，支持 `--dry-run` 预览
- **子命令**:
  - `stale check [repo_group]` — 执行陈旧 PR 检查，根据配置标记或关闭，`--dry-run` 仅预览
  - `stale unmark [repo_group] [pr_id]` — 移除陈旧标签

### `asika sync` — 同步历史

- **文件**: `lib/commands/sync.go`
- **用途**: 跨平台同步历史记录管理
- **子命令**:
  - `sync history` — 查看同步历史，支持 `--repo_group` 和 `--limit` 过滤
  - `sync retry [sync_id]` — 重试失败的同步

### `asika user` — 用户管理

- **文件**: `lib/commands/user.go`
- **用途**: 基于角色的用户 CRUD，支持角色：admin（全部权限）、operator（继承 viewer + 操作权限）、viewer（只读）
- **子命令**:
  - `user list` — 列出所有用户（含角色、权限、仓库组）
  - `user add <username> --password <pwd> --role <role>` — 添加用户，支持 `--groups` 和 `--permissions`
  - `user update <username>` — 更新用户（密码/角色/权限/仓库组）
  - `user delete <username>` — 删除用户

### `asika apikey` — API 密钥管理

- **文件**: `lib/commands/apikey.go`
- **用途**: 为 CI/CD 和外部集成创建长期 API Key（管理员操作）
- **子命令**:
  - `apikey create <name> <role>` — 创建 API Key，角色：admin/operator/viewer
  - `apikey list` — 列出所有 API Key
  - `apikey revoke <key_id>` — 吊销 API Key

### `asika cherry-pick` — Cherry-Pick 提交

- **文件**: `lib/commands/cherry_pick.go`
- **用途**: 将已合并 PR 的提交 Cherry-Pick 到目标分支
- **用法**: `asika cherry-pick [repo_group] [pr_id] [target_branch]`
- 发送 `POST /api/v1/repos/{group}/prs/{id}/cherry-pick`

### `asika rebase` — Rebase PR

- **文件**: `lib/commands/rebase.go`
- **用途**: 将 PR Rebase 到其基础分支顶部
- **子命令**:
  - `rebase [repo_group] [pr_id]` — Rebase 指定 PR
  - `rebase-queue [repo_group]` — Rebase 仓库组队列中所有冲突的 PR
- 发送 `POST /api/v1/repos/{group}/prs/{id}/rebase`

### `asika version` — 版本信息

- **文件**: `lib/commands/version.go`
- **子命令**:
  - `version` — 显示 CLI 版本（来自 `common/version.Version`）
  - `version server` — 显示服务器版本，GET `/api/v1/stats`

### `asika self-update` — 自更新

- **文件**: `lib/commands/selfupdate.go`
- **用途**: 将当前二进制更新到 GitHub Release 上的最新版本
- **标志**:
  - `--version` — 安装指定版本标签
  - `--check` — 仅检查新版本，不下载
  - `--dry-run` — 预览操作但不执行
  - `--yes` — 跳过确认提示
  - `--rollback` — 回滚到上一个版本（使用 `.old` 备份）
  - `--restart` — 更新后原地重启（独立模式）
- **更新流程**:
  1. **检测二进制名**: 使用 `os.Executable()` + `filepath.Base()` 获取当前文件名（asika 或 asikad）
  2. **查询 GitHub Release**: 通过 `go-github` 客户端查询 `AsikaProject/asika` 仓库的 Releases
  3. **版本比较**: 使用 `isNewer()` 函数比较语义版本；dev 版本始终允许更新
  4. **确认提示**: 除非指定 `--yes`，否则交互确认
  5. **下载二进制**: 按 `{binary}-{os}-{arch}` 模式匹配资产，下载到临时目录
  6. **SHA256 校验**: 下载对应的 `.sha256sum` 文件，计算下载文件的 SHA256 并比对
  7. **备份**: 将当前二进制重命名为 `{current}.old`
  8. **安装**: 复制新二进制到原路径，设置 `0755` 权限
  9. **回滚**: 安装失败时自动恢复备份；用户可随时通过 `--rollback` 手动回滚
  10. **重启**: `--restart` 标志会使二进制原地重启（exec）；否则退出让进程管理器（systemd 等）自动重启
