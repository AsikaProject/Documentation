# 03 — CLI 命令参考

## 1. CLI 概述

Asika 的命令行界面工具 `asika` 是一个基于 [Cobra](https://github.com/spf13/cobra) 框架构建的 Go 二进制文件。入口点位于 `cmd/asika/main.go`，该文件只有十几行代码：调用 `commands.RootCmd.Execute()`，将所有控制权委托给 Cobra 的命令树。`asika` 作为客户端，通过 HTTP 与 `asikad` 守护进程通信，管理拉取请求、合并队列、用户和配置。

### 全局标志

所有命令都继承自根命令的三个持久化标志：

| 标志 | 简写 | 默认值 | 环境变量 | 说明 |
|------|------|--------|----------|------|
| `--token` | `-t` | `""` | `ASIKA_TOKEN` | JWT 或 API 密钥 |
| `--server` | `-s` | `http://localhost:8080` | `ASIKA_SERVER` | asikad 服务器地址 |
| `--output` | `-o` | `table` | — | 输出格式: table, json, yaml |

这三者的解析遵循统一的优先级链：命令行标志 > 环境变量 > 配置文件 (`~/.config/asika/config.json`)。`GetToken()` 和 `GetServer()` 函数在 `lib/commands/root.go:50-90` 中实现了这个链式查找逻辑。

### 构建入口

```
asika/
├── cmd/
│   └── asika/
│       └── main.go          # cobra.Execute
└── lib/
    └── commands/
        ├── root.go          # RootCmd, cliConfig, doRequest, handleResponse
        ├── login.go         # 认证登录
        ├── init.go          # 配置向导
        ├── pr.go            # PR 管理
        ├── queue.go         # 合并队列
        ├── config.go        # 配置管理
        ├── user.go          # 用户管理
        ├── apikey.go        # API 密钥管理
        ├── rules.go         # 标签规则
        ├── stats.go         # DORA 指标
        ├── watch.go         # 实时监控
        ├── stale.go         # 陈旧 PR 管理
        ├── cherry_pick.go   # Cherry-pick 操作
        ├── rebase.go        # Rebase 操作
        ├── sync.go          # 同步历史
        ├── selfupdate.go    # 自更新
        └── version.go       # 版本信息
```

整个 CLI 约有 2500 行代码，涵盖了认证、CRUD、批量操作、实时监控和自更新等完整功能集。

---

## 2. 认证与配置存储

### 认证方式

CLI 支持两种认证方式：JWT Bearer Token 和 API 密钥。两者的区分逻辑非常简单——检查令牌是否以 `ak_` 前缀开头：

```go
func isAPIKey(token string) bool {
    return strings.HasPrefix(token, "ak_")
}
```

认证头设置函数 `setAuthHeader()` (`lib/commands/root.go:69-75`) 根据令牌类型设置不同的 HTTP 头：

- **JWT 令牌**: 设置 `Authorization: Bearer <token>`
- **API 密钥**: 设置 `X-API-Key: <token>`

### 本地配置存储

CLI 将凭证保存在 `~/.config/asika/config.json` 文件中。存储结构非常简单：

```go
type cliConfig struct {
    Token  string `json:"token"`
    Server string `json:"server"`
}
```

核心操作函数：

- `configPath()` — 拼接 `~/.config/asika/` 目录
- `loadCLIConfig()` — 读取 JSON 文件，解析失败时返回空配置
- `saveCLIConfig()` — 创建目录 (`0700`) → 写入文件 (`0600`)

这种"先存目录再写文件"的模式在 Go 中很常见，确保目录不存在时不会失败。

### 环境变量覆盖

`GetToken()` 函数实现了三层优先级链：

```
命令行 --token 标志  (最高优先级)
      ↓
ASIKA_TOKEN 环境变量
      ↓
~/.config/asika/config.json  (最低优先级)
```

`GetServer()` 函数逻辑类似，但有一个特殊行为：当 `--server` 标志的值与默认值 `http://localhost:8080` 相同时会被忽略，这样做是为了允许环境变量覆盖显式提供的默认值。

### Token 解析优先级序列图

```mermaid
sequenceDiagram
    participant Cmd as Cobra Command
    participant GetToken as GetToken()
    participant Flag as --token flag
    participant Env as ASIKA_TOKEN env
    participant File as ~/.config/asika/config.json

    Cmd->>GetToken: 发起请求需要认证
    GetToken->>Flag: 检查 --token 标志
    Flag-->>GetToken: 有值? → 直接返回（最高优先级）
    Flag-->>GetToken: 空字符串
    GetToken->>Env: 检查 ASIKA_TOKEN 环境变量
    Env-->>GetToken: 有值? → 返回
    Env-->>GetToken: 空
    GetToken->>File: 读取 JSON 配置文件
    File-->>GetToken: 有 token 字段? → 返回
    File-->>GetToken: 文件不存在或解析失败 → 返回空
    GetToken-->>Cmd: token 字符串（可能为空）
    Note over Cmd: token 为空 → 无认证请求
    Note over Cmd: token 以 ak_ 开头 → API Key 认证
    Note over Cmd: 其他 → Bearer JWT 认证
```

### 认证选择流程图

```mermaid
flowchart TD
    A[用户执行命令] --> B{GetToken 获取令牌}
    B --> C[令牌为空?]
    C -->|是| D[无认证请求]
    C -->|否| E{isAPIKey?}
    E -->|ak_ 前缀| F[设置 X-API-Key 头]
    E -->|其他| G[设置 Authorization: Bearer 头]
    D --> H[服务端可能返回 401]
    F --> I[发送请求]
    G --> I
    
    subgraph 获取令牌 [GetToken 优先级链]
        T1[--token 标志] --> T2[ASIKA_TOKEN 环境变量]
        T2 --> T3[~/.config/asika/config.json]
    end
    
    subgraph 保存凭证 [login --save]
        S1[服务端返回 JWT] --> S2[写入 config.json]
        S2 --> S3[下次自动使用]
    end
```

对于首次使用，`login` 命令支持两种流程：

1. **JWT 交互登录**: 提示输入用户名和密码 → POST `/api/v1/auth/login` → 返回 JWT → 可选 `--save` 持久化
2. **API 密钥直接使用**: `--api-key ak_xxx` → 无需交互登录 → 可选 `--save`

---

## 3. 完整命令树

```mermaid
graph TD
    R[asika] --> login[login<br/>登录并保存令牌]
    R --> wizard[wizard<br/>交互式配置向导]
    R --> version[version<br/>版本信息]
    version --> vs[server<br/>服务端版本]
    
    R --> config[config<br/>配置管理]
    config --> cs[show<br/>查看配置]
    config --> cset[set<br/>设置配置]
    config --> cr[reload<br/>热重载]
    
    R --> pr[pr<br/>PR 管理]
    pr --> pl[list<br/>列表]
    pr --> ps[show<br/>详情]
    pr --> pa[approve<br/>批准]
    pr --> pc[close<br/>关闭]
    pr --> pro[reopen<br/>重新打开]
    pr --> prt[revert<br/>回滚]
    pr --> psp[spam<br/>标记垃圾]
    pr --> pco[comment<br/>评论]
    pr --> pba[batch-approve<br/>批量批准]
    pr --> pbc[batch-close<br/>批量关闭]
    pr --> pbl[batch-label<br/>批量打标签]
    
    R --> queue[queue<br/>合并队列]
    queue --> ql[list<br/>列表]
    queue --> qr[recheck<br/>重新检查]
    queue --> qc[clear<br/>清空]
    queue --> qrm[remove<br/>移除]
    
    R --> rules[rules<br/>标签规则]
    rules --> rl[list<br/>列表]
    rules --> ra[add<br/>添加]
    rules --> rr[remove<br/>移除]
    
    R --> stale[stale<br/>陈旧 PR]
    stale --> sc[check<br/>检查]
    stale --> su[unmark<br/>取消标记]
    
    R --> stats[stats<br/>DORA 指标]
    R --> watch[watch<br/>实时监控]
    watch --> wp[prs<br/>PR 状态]
    watch --> ws[stats<br/>指标]
    watch --> wt[team<br/>团队]
    watch --> wst[stream<br/>SSE 流]
    
    R --> user[user<br/>用户管理]
    user --> ul[list<br/>列表]
    user --> ua[add<br/>添加]
    user --> uu[update<br/>更新]
    user --> ud[delete<br/>删除]
    
    R --> apikey[apikey<br/>API 密钥]
    apikey --> akc[create<br/>创建]
    apikey --> akl[list<br/>列表]
    apikey --> akr[revoke<br/>撤销]
    
    R --> sync[sync<br/>同步历史]
    sync --> sh[history<br/>历史记录]
    sync --> sry[retry<br/>重试]
    
    R --> cherry[cherry-pick<br/>挑选提交]
    R --> rebase[rebase<br/>变基]
    R --> self[self-update<br/>自更新]
    
    style R fill:#2d3748,color:#fff
    style login fill:#4299e1,color:#fff
    style wizard fill:#9f7aea,color:#fff
    style self fill:#f56565,color:#fff
```

共有 **15 个顶层命令**，约 **40+ 个子命令**。所有命令在各自的 `init()` 函数中通过 `RootCmd.AddCommand()` 注册到命令树中。

---

## 4. 每个命令详解

### 4.1 `login` — 认证登录

**用途**: 通过 JWT 交互认证或 API 密钥方式登录，并可选择保存凭证。

**语法**:
```
asika login [--username <user>] [--password <pass>] [--api-key <key>] [--save]
```

**示例**:
```bash
# 交互式登录
asika login

# 交互式登录并保存凭证
asika login --save

# 非交互式登录
asika login -u admin -p secret --save

# 使用 API 密钥
asika login --api-key ak_xxxxx --save
```

**流程**: 不提供用户名/密码时，命令会通过 `fmt.Scanln` 提示用户输入。API 密钥模式下直接保存，无需调用服务端。JWT 模式下 POST `/api/v1/auth/login`，服务端返回 `{token, username, role}`。`--save` 标志将令牌持久化到 `~/.config/asika/config.json`。

**所需权限**: 无（匿名端点）

---

### 4.2 `wizard` — 交互式配置向导

**用途**: 首次启动时通过交互式问答配置 asikad 服务器，创建管理员账户。

**语法**:
```
asika wizard [--file <toml_path>]
```

**示例**:
```bash
# 完整交互式向导
asika wizard

# 从已有 TOML 文件加载配置，只需输入管理员密码
asika wizard --file /path/to/config.toml
```

**流程**: 向导依次经过 7 个步骤：
1. 模式选择 (single/multi)
2. 数据库配置 (bbolt/mongo, 路径)
3. 平台令牌 (GitHub/GitLab/Gitea)
4. 仓库组配置 (组名、分支、各平台仓库)
5. 通知渠道 (Telegram/SMTP)
6. 服务端与认证 (监听地址、JWT 密钥)
7. 自更新设置

最后 POST `/api/v1/wizard/step/complete` 提交配置和管理员用户。

**所需权限**: 无（服务器未初始化时的匿名端点）

---

### 4.3 `config` — 配置管理

#### `config show`

**用途**: 查看 asikad 当前运行时配置（敏感字段已掩码处理）。

**语法**: `asika config show`

**示例**: `asika config show -s http://192.168.1.100:8080`

**所需权限**: admin

#### `config set`

**用途**: 将 TOML 格式的配置发送到服务端更新。支持从文件或标准输入读取。

**语法**: `asika config set --file <path>` 或 `cat config.toml | asika config set`

**示例**:
```bash
asika config set --file /tmp/new-config.toml
echo 'server.listen = ":9090"' | asika config set
```

**内部流程**: 读取 TOML → `toml.Unmarshal` → `json.Marshal` → PUT `/api/v1/config`。注意 CLI 侧不做深层验证，验证在服务端完成。

**所需权限**: admin

#### `config reload`

**用途**: 触发服务端配置热重载（等价于发送 SIGHUP 信号）。

**语法**: `asika config reload`

**注意**: 这个命令实际上发送的是 PUT 请求到 `/api/v1/config`，与服务端手动的 "重新加载" 端点相同。

**所需权限**: admin

---

### 4.4 `pr` — PR 管理

#### `pr list`

**用途**: 列出指定仓库组的所有 PR，支持按状态和平台过滤。

**语法**: `asika pr list <repo_group> [--state open|merged|closed|spam] [--platform github|gitlab|gitea]`

**示例**:
```bash
asika pr list default
asika pr list frontend --state open --platform github
```

**所需权限**: viewer+ 且在所选仓库组内

#### `pr show`

**用途**: 查看单个 PR 的详细信息。

**语法**: `asika pr show <repo_group> <pr_id>`

**示例**: `asika pr show default 42`

**所需权限**: viewer+

#### `pr approve`

**用途**: 批准一个 PR，将其加入合并队列（如果队列配置了自动入队）。

**语法**: `asika pr approve <repo_group> <pr_id>`

**示例**: `asika pr approve default 42`

**所需权限**: `can_approve` 权限

#### `pr close`

**用途**: 关闭一个 PR，可附加关闭原因作为标签。

**语法**: `asika pr close <repo_group> <pr_id> [--reason <reason>]`

**示例**: `asika pr close default 42 --reason duplicate`

**所需权限**: `can_close` 权限

#### `pr reopen`

**用途**: 重新打开一个已关闭的 PR。

**语法**: `asika pr reopen <repo_group> <pr_id>`

**示例**: `asika pr reopen default 42`

**所需权限**: `can_reopen` 权限

#### `pr revert`

**用途**: 回滚一个已合并 PR 的变更（在目标平台上创建 revert PR）。

**语法**: `asika pr revert <repo_group> <pr_id>`

**示例**: `asika pr revert default 42`

**所需权限**: `can_revert` 权限

#### `pr spam`

**用途**: 将 PR 标记为垃圾 PR（同时关闭 PR 并记录作者）。支持撤销标记。

**语法**: `asika pr spam <repo_group> <pr_id> [--undo]`

**示例**:
```bash
asika pr spam default 42
asika pr spam default 42 --undo
```

**所需权限**: `can_spam` 权限

#### `pr comment`

**用途**: 在 PR 上添加评论。

**语法**: `asika pr comment <repo_group> <pr_id> <comment_body>`

**示例**: `asika pr comment default 42 "LGTM, but please fix the typo in line 5"`

**注意**: 这是唯一一个不使用 `doRequest` 辅助函数的 PR 子命令，因为它需要发送 JSON body。它手动构造了 `http.NewRequest` 并序列化 `{"body": "..."}`。

**所需权限**: viewer+

#### pr approve 完整请求过程

`asika pr approve default 42` 的详细调用链路：

```mermaid
sequenceDiagram
    participant User as 用户终端
    participant CLI as asika CLI
    participant HTTP as net/http Client
    participant MW as asikad 中间件链
    participant Route as Gin 路由
    participant Handler as handlers/pr/approve.go
    participant Platform as GitHub API
    participant EB as Event Bus
    participant WA as Writer Actor
    participant DB as bbolt

    User->>CLI: asika pr approve default 42
    CLI->>CLI: Cobra 解析 -> prApproveCmd.Run
    Note over CLI: fmt.Sprintf(".../repos/%s/prs/%s/approve", "default", "42")
    CLI->>HTTP: doRequest("POST", url)
    Note over HTTP: http.NewRequest + setAuthHeader
    HTTP->>MW: POST /api/v1/repos/default/prs/42/approve
    Note over MW: 9 层中间件链 -> AuthMiddleware JWT 验证
    MW->>Route: 路由匹配
    Route->>Handler: 路由到 approve handler
    Handler->>Handler: RequirePermission("can_approve") 检查
    Handler->>Handler: RequireRepoGroupAccess() 检查
    Handler->>Platform: GitHub/GitLab ApprovePR()
    Platform-->>Handler: approval 成功
    Handler->>EB: PublishPR(pr_approved, ...)
    Handler-->>HTTP: 200 OK {message: "PR approved"}
    HTTP-->>CLI: handleWriteResponse
    CLI->>User: "PR approved successfully"
    Note over EB: 异步下发事件
    EB->>WA: Writer Actor 串行化更新
    WA->>DB: PutPRWithIndex: 更新审批状态
```

设计要点：
1. **认证传递**: JWT 令牌通过 `setAuthHeader` 附加到请求头，服务端 `AuthMiddleware` 验证
2. **权限双检查**: 中间件层 `RequirePermission` + handler 层仓库组访问检查
3. **异步事件**: 返回 200 后通过事件总线异步触发后续处理，不阻塞用户响应
4. **错误处理**: `doRequest` 处理 401（认证失败）和 403（权限不足）两种常见错误

---

### 4.5 `queue` — 合并队列

#### `queue list`

**用途**: 查看指定仓库组的合并队列状态。

**语法**: `asika queue list <repo_group>`

**示例**: `asika queue list default`

**所需权限**: viewer+（或 `can_manage_queue` 查看详细状态）

#### `queue recheck`

**用途**: 触发合并队列的即时重新检查（重新评估每个队列项的合并条件）。

**语法**: `asika queue recheck <repo_group>`

**示例**: `asika queue recheck default`

**所需权限**: `can_manage_queue`

#### `queue clear`

**用途**: 清空指定仓库组的整个合并队列。

**语法**: `asika queue clear <repo_group>`

**示例**: `asika queue clear default`

**所需权限**: `can_manage_queue`

#### `queue remove`

**用途**: 从合并队列中移除特定的 PR。

**语法**: `asika queue remove <repo_group> <pr_id>`

**示例**: `asika queue remove default 42`

**所需权限**: `can_manage_queue`

---

### 4.6 `rules` — 标签规则管理

#### `rules list`

**用途**: 列出所有自动标签规则（文件路径模式 → 标签映射）。

**语法**: `asika rules list`

**示例**: `asika rules list`

**所需权限**: viewer+

#### `rules add`

**用途**: 添加一条标签规则。当 PR 修改匹配指定模式的文件时自动打上指定标签。

**语法**: `asika rules add <pattern> <label>`

**示例**: `asika rules add "docs/*" documentation`

**内部流程**: 此命令使用"读-改-写"模式：GET `/api/v1/rules/labels` → append 新规则 → PUT 回服务端。

**所需权限**: admin

#### `rules remove`

**用途**: 按模式删除标签规则。

**语法**: `asika rules remove <pattern>`

**示例**: `asika rules remove "docs/*"`

**内部流程**: 同样使用"读-改-写"模式：GET → 过滤掉匹配的规则 → PUT。

**所需权限**: admin

---

### 4.7 `stats` — DORA 指标

**用途**: 查看 DORA 四指标和 PR 概览数据。

**语法**: `asika stats [--period <days>]`

**示例**: `asika stats --period 7`

**输出内容**:
```
═══════════════════════════════════════
         DORA Metrics
═══════════════════════════════════════
  Deployments/Day:    3.50
  Lead Time:          2.3 hours
  Failure Rate:       5.0%
  MTTR:               1.5 hours
───────────────────────────────────────
         Overview
───────────────────────────────────────
  Total PRs:          150
  Open PRs:           12
  Merged PRs:         125
  ...
```

`stats` 命令没有使用 `handleResponse`，而是手动解析 JSON 映射并格式化输出。它访问的是 `/api/v1/stats?period=N` 端点。

**所需权限**: viewer+

---

### 4.8 `watch` — 实时监控

`watch` 命令提供了四种实时监控模式，都使用轮询或 SSE 流。

#### `watch prs`

**用途**: 每隔 N 秒轮询 PR 列表并在终端刷新显示（清屏重绘）。

**语法**: `asika watch prs <repo_group> [--interval <sec>]`

**示例**: `asika watch prs default -i 5`

**实现**: 使用 `time.NewTicker`，每次触发时打印 `\033[2J\033[H` ANSI 转义码清屏，然后重新输出 `fetchAndPrintPRs` 的结果。不同的 PR 状态使用 ANSI 颜色区分：open(绿)、merged(紫)、closed(红)、spam(黄)。

#### `watch stats`

**用途**: 类似轮询模式查看 DORA 指标更新。

**语法**: `asika watch stats [--interval <sec>]`

**实现**: 使用 7 天周期查询 `/api/v1/stats?period=7`。

#### `watch team`

**用途**: 查看团队贡献者统计（作者排名、打开/合并/审查数量）。

**语法**: `asika watch team [--interval <sec>]`

**实现**: 查询 `/api/v1/stats/team?period=30`。

#### `watch stream`

**用途**: 通过 Server-Sent Events (SSE) 流式接收实时事件。

**语法**: `asika watch stream`

**实现**: 建立到 `/api/v1/events` 的 HTTP 连接，设置 `Accept: text/event-stream` 头，然后在一个 4KB 缓冲区的循环中持续读取 `resp.Body.Read`。每次读取到的数据立即 `fmt.Print` 到标准输出。连接断开时退出。

**所需权限**: 所有 `watch` 子命令都需 viewer+

---

### 4.9 `stale` — 陈旧 PR 管理

#### `stale check`

**用途**: 扫描并处理陈旧的 PR（超过指定天数未活跃）。支持 `--dry-run` 预览。

**语法**: `asika stale check [repo_group] [--dry-run]`

**示例**:
```bash
asika stale check default
asika stale check --dry-run
```

**Dry-run 模式**: `POST /api/v1/stale/check?dry_run=true` 返回操作列表 `[{type, platform, repo, pr_number, pr_title, reason}]` 而非直接执行操作。CLI 格式化为 `[MARK] github/repo #42 title - reason`。

**运行模式**: 直接 POST 返回 `{message: "..."}`。服务端会标记陈旧 PR 打上 `stale` 标签，并可选在 `days_until_close` 天后关闭。

**所需权限**: `can_close`

#### `stale unmark`

**用途**: 手动移除 PR 上的陈旧标记。

**语法**: `asika stale unmark <repo_group> <pr_number>`

**示例**: `asika stale unmark default 42`

**所需权限**: `can_close`

---

### 4.10 `version` — 版本信息

#### `version`（无参数）

**用途**: 打印 CLI 自身版本号。

**语法**: `asika version`

**示例**: `asika version` → `Asika CLI version 20260516DEV-a1b2c3d`

版本号来自 `common/version.Version` 包变量，在构建时通过 `-ldflags` 注入。

#### `version server`

**用途**: 查询 asikad 服务端的版本和健康状态。

**语法**: `asika version server`

**内部流程**: 先尝试 `/health` 端点获取 `{status, ...}`，如果失败则回退到显示 `/api/v1/stats` 的原始响应。

**所需权限**: viewer+

---

### 4.11 `user` — 用户管理

#### `user list`

**用途**: 列出所有用户及其角色、权限和仓库组访问。

**语法**: `asika user list`

**示例**: `asika user list`

**所需权限**: admin

#### `user add`

**用途**: 创建新用户，指定密码、角色、仓库组和细粒度权限。

**语法**: `asika user add <username> --password <pass> [--role viewer|operator|admin] [--groups <groups>] [--permissions <perms>]`

**示例**:
```bash
asika user add alice --password secret --role operator
asika user add bob --role viewer --groups frontend,backend --permissions approve,close
```

**权限解析**: `--permissions` 支持简写名称: `approve`, `merge`, `close`, `reopen`, `spam`, `queue`。`parsePermFlags()` 函数将这些简写映射为 `can_approve`, `can_merge` 等完整权限字段。

**所需权限**: admin

#### `user update`

**用途**: 更新现有用户的属性（密码、角色、仓库组、权限）。

**语法**: `asika user update <username> [--password <pass>] [--role <role>] [--groups <groups>] [--permissions <perms>] [--no-perms <perms>]`

**示例**:
```bash
asika user update alice --role admin
asika user update bob --password newpass --groups docs
asika user update charlie --permissions approve,close --no-perms spam
```

**增量更新**: 使用 `cmd.Flags().Changed()` 检测哪些标志被显式传递，只有传递了的字段才包含在请求 body 中。`--no-perms` 允许显式禁用某些权限。

**所需权限**: admin

#### `user delete`

**用途**: 永久删除用户。

**语法**: `asika user delete <username>`

**示例**: `asika user delete alice`

**所需权限**: admin

---

### 4.12 `apikey` — API 密钥管理

#### `apikey create`

**用途**: 创建新的 API 密钥，用于 CI/CD 或其他自动化集成。

**语法**: `asika apikey create <name> <role>`

**示例**:
```bash
asika apikey create ci-cd operator
asika apikey create deployer viewer
```

**输出**: 创建后仅显示一次完整密钥，格式为 `ak_...`。提示用户立即复制。

**所需权限**: admin

#### `apikey list`

**用途**: 列出所有 API 密钥及其元数据（ID、名称、角色、创建时间、最后使用时间）。

**语法**: `asika apikey list`

**输出格式**: 手动格式化的表格（非 Formatter），列对齐：ID / NAME / ROLE / CREATED / LAST USED。最后使用时间为零值(`0001-01-01`)时显示 `-`。

**所需权限**: admin

#### `apikey revoke`

**用途**: 撤销指定 API 密钥。

**语法**: `asika apikey revoke <key_id>`

**示例**: `asika apikey revoke abc123`

**所需权限**: admin

---

### 4.13 `cherry-pick` — 挑选提交

**用途**: 将已合并 PR 的提交 cherry-pick 到目标分支。

**语法**: `asika cherry-pick <repo_group> <pr_id> <target_branch>`

**示例**: `asika cherry-pick default 42 release/v2`

**内部流程**: POST `/api/v1/repos/<group>/prs/<id>/cherry-pick`，body: `{"target_branch": "release/v2"}`。服务端在平台侧执行 git cherry-pick。

**所需权限**: `can_merge`

---

### 4.14 `rebase` — 变基操作

**用途**: 将 PR 变基到其基础分支的最新提交上。

**语法**: `asika rebase <repo_group> <pr_id>`

**示例**: `asika rebase default 42`

**注意**: `rebase-queue` 子命令是定义在 `rebase.go` 中的独立命令（通过 `RootCmd.AddCommand(rebaseCmd)` 注册），但它实际上不挂在 `rebase` 命令下——它叫 `rebase-queue` 但不加 "-" 。这实际上是用来批量变基队列中所有冲突 PR 的。

**所需权限**: `can_merge`

---

### 4.15 `sync` — 同步历史

#### `sync history`

**用途**: 查看跨平台同步历史记录。

**语法**: `asika sync history [--repo_group <group>] [--limit <n>]`

**示例**: `asika sync history --repo_group default --limit 50`

**所需权限**: viewer+

#### `sync retry`

**用途**: 重试失败的同步操作。

**语法**: `asika sync retry <sync_id>`

**示例**: `asika sync retry sync_abc123`

**所需权限**: operator+

---

### 4.16 `self-update` — 自更新（详见第 7 节）

---

## 5. HTTP 通信机制

CLI 与服务端的 HTTP 通信通过三个核心函数族完成：

### 5.1 `doRequest` — 通用 GET/DELETE 请求

```go
func doRequest(method, url string, cmd *cobra.Command) *http.Response
```

位于 `lib/commands/pr.go:190`。这是最常用的请求函数：

1. 使用 `http.NewRequest` 创建请求
2. 从 Cobra 命令提取令牌 (`GetToken`)
3. 调用 `setAuthHeader` 设置认证头
4. 执行请求 (`http.DefaultClient.Do`)
5. 状态码 401 → 打印"认证失败"提示 → 返回 nil
6. 状态码 403 → 打印"权限不够" → 返回 nil
7. 其他错误 → 打印连接错误 → 返回 nil
8. 成功 → 返回 `*http.Response`

```mermaid
flowchart TD
    A[doRequest] --> B[NewRequest]
    B --> C{GetToken 获取}
    C --> D[setAuthHeader]
    D --> E[Do 发送请求]
    E --> F{err != nil?}
    F -->|是| G[打印连接错误]
    F -->|否| H{StatusCode?}
    H -->|401| I[打印认证失败提示]
    H -->|403| J[打印权限不够]
    H -->|2xx/其他| K[返回 Response]
    G --> L[返回 nil]
    I --> L
    J --> L
```

### 5.2 `doBatchRequestBytes` — 批量 POST 请求

```go
func doBatchRequestBytes(cmd *cobra.Command, url string, body []byte) *http.Response
```

位于 `lib/commands/pr.go:293`。与 `doRequest` 的区别：
- 设置 `Content-Type: application/json`
- 发送 JSON body
- 不做 401/403 的特殊处理

### 5.3 响应处理三函数

#### `handleResponse` — 数组/列表响应

将 JSON body 反序列化为 `[]interface{}`：

```mermaid
flowchart TD
    A[handleResponse] --> B[ReadAll body]
    B --> C{Unmarshal []interface{}}
    C -->|失败| D{Unmarshal map 对象}
    D -->|有 error 字段| E[stderr 打印错误]
    D -->|有 message 字段| F[stdout 打印消息]
    D -->|有 data 数组| G[遍历 data 打印]
    D -->|其他对象| H[MarshalIndent 打印]
    C -->|成功| I{data 为空?}
    I -->|是| J[打印 emptyMsg]
    I -->|否| K[遍历打印每个 item]
    E --> L[返回 nil]
    F --> L
    J --> L
```

这种设计非常灵活，允许服务端返回不同的 JSON 结构而 CLI 都能正确处理。

#### `handleWriteResponse` — 写操作响应

专门处理 approve/close/reopen 等变更操作的响应。尝试解析 `{message, error}` 对象，如果解析失败则打印默认成功消息。`lib/commands/root.go:145-165`。

#### `handleObjectResponse` — 单对象响应

处理 config show 等返回单对象而非数组的端点。`lib/commands/root.go:168-185`。

### 5.4 服务端地址构建

所有命令通过 `fmt.Sprintf` + `GetServer(cmd)` 构建 URL。示例如下：

```go
url := fmt.Sprintf("%s/api/v1/repos/%s/prs?state=%s&platform=%s",
    GetServer(cmd), repoGroup, state, platform,
)
```

这种模式在 40+ 个子命令中反复使用，保持了一致的 URL 构建风格。

---

## 6. 输出格式化

`lib/formatter/output.go` 中实现了三个输出格式的 Formatter：

### 6.1 格式选择

全局 `--output` 标志 (`-o`) 可选值：

| 值 | 常量 | 说明 |
|----|------|------|
| `table` | `FormatTable` | 默认，使用 `tabwriter` 对齐 |
| `json` | `FormatJSON` | 缩进 JSON |
| `yaml` | `FormatYAML` | YAML 格式 |

```go
func ParseFormat(s string) OutputFormat {
    switch strings.ToLower(s) {
    case "json": return FormatJSON
    case "yaml": return FormatYAML
    default:     return FormatTable
    }
}
```

### 6.2 table 输出的智能类型检测

`outputTable` 使用反射 (`reflect.ValueOf`) 动态检测数据类型：

```mermaid
flowchart TD
    A[Output Table] --> B{数据类型}
    B -->|nil| C[打印 "No data"]
    B -->|slice/array| D{元素类型}
    D -->|map| E[outputMapSliceTable]
    D -->|struct| F[outputStructSliceTable]
    D -->|简单值| G[逐行打印]
    B -->|map| H[outputMapTable<br/>key: value 格式]
    B -->|struct| I[outputStructTable<br/>field: value 格式]
    B -->|其他| J[默认打印]
```

- **Map 切片**: 自动收集所有 map 的 key 作为表头，按字母排序。缺失值留空。
- **Struct 切片**: 使用 `extractStructFields` 读取导出字段，优先使用 JSON tag 作为列名。跳过复杂类型（slice/map/struct 嵌套）。
- **单个 Struct**: 以 `FieldName: value` 格式输出。
- **单个 Map**: 以 `key: value` 格式输出。

### 6.3 JSON/YAML 输出

```go
func (f *Formatter) outputJSON(data interface{}) error {
    encoder := json.NewEncoder(f.writer)
    encoder.SetIndent("", "  ")
    return encoder.Encode(data)
}

func (f *Formatter) outputYAML(data interface{}) error {
    encoder := yaml.NewEncoder(f.writer)
    return encoder.Encode(data)
}
```

两种格式都使用标准库编码器，JSON 缩进 2 空格。

### 6.4 Formatter 三种模式的 Dispatch 流程图

```mermaid
flowchart TD
    A["Formatter.Output(data)"] --> B{ParseFormat(format)}
    B -->|"table"| C["outputTable(data)"]
    B -->|"json"| D["outputJSON(data)"]
    B -->|"yaml"| E["outputYAML(data)"]

    C --> F{reflect.ValueOf(data)}
    F -->|nil| G["打印 'No data'"]
    F -->|slice/array| H{元素类型}
    H -->|map| I["outputMapSliceTable<br/>收集所有 key 作为表头<br/>按字母排序，缺失值留空"]
    H -->|struct| J["outputStructSliceTable<br/>extractStructFields 取 JSON tag<br/>跳过复杂类型"]
    H -->|简单值| K["逐行打印值"]
    F -->|单个 map| L["outputMapTable<br/>key: value 格式"]
    F -->|单个 struct| M["outputStructTable<br/>FieldName: value 格式"]
    F -->|其他| N["fmt.Fprintf 默认"]

    D --> O["json.NewEncoder<br/>SetIndent('', '  ')"]
    E --> P["yaml.NewEncoder<br/>标准 YAML 序列化"]

    O --> Q["os.Stdout"]
    P --> Q
    I --> Q
    J --> Q
    K --> Q
    L --> Q
    M --> Q
    N --> Q
```

### 6.5 实际输出示例

`asika pr list default` 在三种模式下的输出对比：

**table 模式（默认）**：
```
ID                                    TITLE              STATE    PLATFORM   CREATED
550e8400-e29b-41d4-a716-446655440000  修复登录页样式      open     github     2026-05-15
550e8400-e29b-41d4-a716-446655440001  添加 CI 配置        merged   gitlab     2026-05-14
```

**json 模式** (`-o json`)：
```json
[
  {
    "id": "550e8400-e29b-41d4-a716-446655440000",
    "title": "修复登录页样式",
    "state": "open",
    "platform": "github"
  }
]
```

**yaml 模式** (`-o yaml`)：
```yaml
- id: 550e8400-e29b-41d4-a716-446655440000
  title: 修复登录页样式
  state: open
  platform: github
```

### 6.6 当前使用情况

> **注意**: 当前 CLI 中大部分命令直接使用 `handleResponse` 系列函数进行输出，尚未全面迁移到 Formatter。Formatter 存在于代码库中作为基础设施，`--output` 标志在根命令中定义，为未来统一格式化做准备。

---

## 7. 自更新机制详解

`self-update` 命令是 CLI 中最复杂的命令之一，`lib/commands/selfupdate.go` 约有 360 行代码，实现了一个完整的二进制自我替换流程。

### 7.1 总体流程

```mermaid
flowchart TD
    A[执行 self-update] --> B{--rollback?}
    B -->|是| C[doRollback 回滚流程]
    B -->|否| D[获取当前版本]
    D --> E[连接 GitHub Releases API]
    E --> F{--check?}
    F -->|是| G[打印版本信息并退出]
    F -->|否| H{版本比较}
    H -->|已是最新| I[打印 up-to-date]
    H -->|有新版本| J[用户确认?]
    I --> K[exit 0]
    J -->|取消| L[exit]
    J -->|确认| M[确定资产名]
    M --> N{--dry-run?}
    N -->|是| O[打印模拟信息并退出]
    N -->|否| P[创建临时目录]
    
    subgraph 下载与校验 [Download & Verify]
        P --> Q[下载二进制]
        Q --> R{有 sha256sum?}
        R -->|是| S[下载校验和文件]
        S --> T[SHA256 校验]
        T --> U{校验通过?}
        U -->|失败| V[退出]
        U -->|通过| W[准备安装]
        R -->|无校验和| X[打印警告]
        X --> W
    end
    
    subgraph 安装 [Install]
        W --> Y[检测当前可执行路径]
        Y --> Z[解析符号链接]
        Z --> AA[备份: 重命名为 .old]
        AA --> AB[复制新二进制到原位置]
        AB --> AC[设置 0755 权限]
    end
    
    subgraph 重启与回滚 [Restart & Rollback]
        AC --> AD{--restart?}
        AD -->|是| AE[syscall.Exec 原地重启]
        AD -->|否| AF[exit 0<br/>等待进程管理器重启]
        AA -->|备份失败| AG[退出]
        AB -->|复制失败| AH[恢复备份 .old → 原位置]
        AH --> AI[退出]
    end
    
    style A fill:#f56565,color:#fff
    style C fill:#e53e3e,color:#fff
    style T fill:#38a169,color:#fff
    style AA fill:#dd6b20,color:#fff
    style AE fill:#3182ce,color:#fff
    style AF fill:#718096,color:#fff
```

### 7.2 二进制检测

```go
func detectBinary() string {
    path, err := os.Executable()
    if err != nil {
        return "asika"
    }
    return path
}
```

使用 `os.Executable()` 获取当前运行中的二进制路径，同时通过 `filepath.Base()` 提取文件名来判断当前运行的是 `asika`（CLI）还是 `asikad`（守护进程）。Asset 名称格式为 `{binary}-{GOOS}-{GOARCH}`（如 `asika-linux-amd64`）。

### 7.3 GitHub Release 查询

使用 `go-github` 库连接 GitHub Releases API：

```go
client := github.NewClient(nil)
release, err := client.Repositories.GetLatestRelease(ctx, "AsikaProject", "asika")
```

支持两种查询模式：
- **最新版**: `GetLatestRelease(ctx, owner, repo)`
- **指定版本**: `GetReleaseByTag(ctx, owner, repo, tag)`（通过 `--version v1.2.3` 标志）

### 7.4 版本比较

`isNewer()` 函数实现了一个简化的比较逻辑：

```go
func isNewer(latest, current string) bool {
    return latest != current
}
```

当版本号互不相同——或者当前版本是 `dev`（开发版）时——视为需要更新。

### 7.5 Asset 查找

`findAssets()` 遍历 Release 的所有 asset，匹配二进制和对应的 `.sha256sum` 文件：

```go
func findAssets(release, assetName string) (binaryURL, checksumURL string) {
    for _, asset := range release.Assets {
        name := asset.GetName()
        if name == assetName {
            binaryURL = asset.GetBrowserDownloadURL()
        }
        if name == assetName+".sha256sum" {
            checksumURL = asset.GetBrowserDownloadURL()
        }
    }
    // URL 安全检查
    if binaryURL != "" {
        if !strings.HasPrefix(binaryURL, "https://github.com/") && ... {
            binaryURL = ""
        }
    }
    return
}
```

URL 安全检查确保下载来源只能是 `github.com` 或 `objects.githubusercontent.com`，防止中间人攻击。

### 7.6 下载

`downloadFile()` 使用 60 秒超时的 HTTP 客户端下载文件到临时目录。`os.MkdirTemp("", "asika_update")` 创建临时目录，并在更新完成后通过 `defer os.RemoveAll(tmpDir)` 清理。

### 7.7 SHA256 校验

```mermaid
flowchart LR
    A[下载的二进制] --> B[SHA256 哈希]
    C[.sha256sum 文件] --> D[解析第一行]
    B --> E{相等?}
    D --> E
    E -->|匹配| F[✓ 校验通过]
    E -->|不匹配| G[✗ 校验失败]
    G --> H[打印 expected/actual<br/>退出并报错]
```

`verifyChecksum()` 计算下载文件的 SHA256，然后与 `.sha256sum` 文件中的期望值比较。`parseSha256sumFile()` 解析标准格式的校验和文件（类似于 `sha256sum` 命令的输出）。

### 7.8 备份与安装

安装过程严格按照"先备份，再安装"的顺序执行：

```mermaid
flowchart TD
    A[开始安装] --> B[os.Rename 当前 → .old]
    B --> C{成功?}
    C -->|否| D[退出]
    C -->|是| E[copyFile 临时 → 当前]
    E --> F{成功?}
    F -->|是| G[chmod 0755]
    F -->|否| H[os.Rename .old → 当前<br/>恢复备份]
    G --> I[安装成功]
    H --> J[退出]
    I --> K[打印 "update complete"]
    K --> L{--restart?}
    L -->|是| M[syscall.Exec 原地重启]
    L -->|否| N[exit 0]
```

### 7.9 回滚机制

回滚流程 (`doRollback`) 同样使用重命名策略：

1. 检测当前二进制路径，解析符号链接
2. 检查 `{binary}.old` 是否存在；不存在则提示错误退出
3. `os.Rename` 当前 → `.broken`
4. `os.Rename` `.old` → 当前
5. 如果步骤 3 或 4 失败，恢复 `.broken` → 当前

这种"三文件回滚"模式保证了在任何单点故障时都能恢复到上一个已知良好的状态。

### 7.10 重启模式

更新完成后有两种行为：
- **`--restart`**: 使用 `syscall.Exec` 原地重启（调用 `execSelf`，在 Unix 上通过 `syscall.Exec` 用新二进制替换当前进程）
- **默认**: 退出进程（exit 0），让 systemd/supervisor 等进程管理器自动重启服务

`syscall.Exec` 是一个特殊的系统调用，它不会创建新进程——它直接替换当前进程的内存空间，保留 PID 和文件描述符。

### 7.11 回滚命令

```bash
# 回滚到之前的版本
asika self-update --rollback

# 检查更新但不下载
asika self-update --check

# 模拟更新过程
asika self-update --dry-run

# 跳过确认提示
asika self-update --yes

# 安装指定版本
asika self-update --version v1.2.3

# 更新并原地重启
asika self-update --restart
```

---

## 8. 错误处理与边界情况

### 8.1 网络错误

CLI 使用 Go 标准库 `http.DefaultClient`，默认没有超时设置。网络不通时：
- `doRequest` 返回 `Error: failed to connect to server: <details>`
- `doBatchRequestBytes` 返回 `Error: <details>`

建议用户通过 `--server` 或 `ASIKA_SERVER` 环境变量检查服务端地址是否正确。

### 8.2 认证错误

| HTTP 状态码 | CLI 提示 | 建议解决 |
|------------|---------|---------|
| 401 | `Error: authentication failed. Use 'asika login' to authenticate.` | 重新登录或检查 token |
| 403 | `Error: 权限不够` | 联系管理员提升权限 |

### 8.3 空结果处理

所有列表类命令（`pr list`、`queue list`、`user list` 等）在无数据时打印友好提示：
- `"No PRs found"`（pr list）
- `"No PRs in queue"`（queue list）
- `"No users found"`（user list）

而不是输出空表格或 panic。

### 8.4 CLI 版本与服务端版本不匹配

当 CLI 版本落后于服务端时，可能出现 API 路径不匹配或 JSON 字段解析失败。建议：
- 定期运行 `asika self-update` 保持 CLI 最新
- 使用 `asika version server` 检查服务端版本

### 8.5 并发安全

CLI 本身是单线程的串行工具。当多个用户同时使用 CLI 操作同一个 PR 时，服务端的 Writer Actor 通过串行化写入保证数据一致性。CLI 端不维护任何本地状态，每次命令都是独立的 HTTP 请求-响应。

### 8.6 大列表分页

当 PR 列表超过 1000 条时，服务端 API 可能返回分页响应。当前 CLI `handleResponse` 函数尚未处理分页——如果需要全量数据，建议使用 WebUI 或 `asika stats` 查看概览。
```
