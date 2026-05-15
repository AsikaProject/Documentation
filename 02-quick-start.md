# Asika 快速上手

## 1. 获取 Asika

### 1.1 下载 Release 二进制文件

最简单的方式是从 GitHub Releases 页面下载预编译的二进制文件：

```bash
# 下载最新版本
# 访问 https://github.com/minibp/asika/releases/latest
# 选择对应操作系统和架构的压缩包

# Linux amd64
wget https://github.com/minibp/asika/releases/latest/download/asika-linux-amd64.tar.gz
tar xzf asika-linux-amd64.tar.gz
sudo cp asika asikad /usr/local/bin/

# 验证安装
asika version
asikad --version
```

Release 包含两个二进制文件：

| 文件 | 用途 |
|------|------|
| `asika` | CLI 客户端工具 |
| `asikad` | 守护进程（服务器） |

### 1.2 自行编译

```bash
# 克隆仓库
git clone https://github.com/minibp/asika.git
cd asika

# 查看 build.sh 支持的子命令
bash build.sh help

# 下载依赖
bash build.sh dep

# 构建所有二进制文件（默认：strip，版本号自动从日期生成）
bash build.sh build

# 运行测试
bash build.sh test

# 清理构建产物
bash build.sh clean
bash build.sh distclean  # 深度清理（包括 Go 模块缓存）
```

编译后的二进制文件位于项目根目录：

```bash
# 版本号自动生成格式：YYYYMMDDDEV
# 例如 version 20260516DEV
./asika version
```

**构建脚本详解**：`build.sh` 是项目的主要构建入口。它自动检测 Go 版本，设置 `-ldflags` 注入版本号和构建时间，并使用 `-s -w` 标志剥离调试信息以减小二进制体积。

**Go 版本要求**：`go.mod` 中声明 `go 1.25.0`，建议使用 Go 1.25 或更高版本进行编译。

### 1.3 Docker 部署

项目根目录包含 `Dockerfile`（如果存在），也可以手动构建 Docker 镜像：

```bash
# 构建镜像
docker build -t asika:latest .

# 运行容器
docker run -d \
  --name asika \
  -p 8080:8080 \
  -v /path/to/config:/etc/asika_config.toml \
  -v /path/to/data:/var/lib/asika \
  asika:latest
```

### 1.4 获取方式对比

```mermaid
graph TB
    A["如何获取 Asika?"]
    A --> B["下载 Release<br/>最快、最稳定"]
    A --> C["自行编译<br/>需要最新功能"]
    A --> D["Docker 部署<br/>容器化环境"]
    
    B --> B1["从 GitHub Releases 下载"]
    B --> B2["解压后复制到 PATH"]
    
    C --> C1["git clone"]
    C --> C2["bash build.sh build"]
    C --> C3["二进制文件在项目目录"]
    
    D --> D1["docker build"]
    D --> D2["docker run"]
```

## 2. 配置文件详解

Asika 使用 **TOML** 格式的配置文件。默认路径为 `/etc/asika_config.toml`，也可通过环境变量 `ASIKA_CONFIG` 覆盖。完整的配置示例见 `asika.toml.example`。

### 2.1 [server] — 服务器配置

```toml
[server]
listen    = ":8080"
mode      = "release"       # "debug" | "release"
min_procs = 0               # 最小 OS 线程数
max_procs = 0               # 最大 OS 线程数
enable_web_update = false   # 是否允许通过 WebUI 更新
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `listen` | `":8080"` | 监听地址和端口。`":8080"` 表示所有接口的 8080 端口 |
| `mode` | `"release"` | Gin 框架运行模式。`"release"` 禁用调试日志，`"debug"` 输出详细请求信息 |
| `min_procs` | `0` | `GOMAXPROCS` 最小值。0 使用 Go 默认值（1），否则为 floor |
| `max_procs` | `0` | `GOMAXPROCS` 最大值。0 使用所有 CPU 核心数 |
| `enable_web_update` | `false` | 允许管理员从 WebUI 设置页面触发自我更新 |

**CORS 和速率限制**（也属于 server 节）：

```toml
cors_origins    = ["https://example.com"]
rate_limit_enabled = true
rate_limit_rps  = 10
rate_limit_burst = 20
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `cors_origins` | `[]` | 允许跨域访问的来源（空数组 = 允许所有） |
| `rate_limit_enabled` | `true` | 是否启用令牌桶速率限制 |
| `rate_limit_rps` | `10` | 每秒允许的请求数 |
| `rate_limit_burst` | `20` | 令牌桶突发容量 |

**超时设置**：

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `read_timeout_seconds` | `30` | HTTP 读取超时 |
| `write_timeout_seconds` | `30` | HTTP 写入超时 |
| `shutdown_timeout_seconds` | `30` | 优雅关闭等待时间 |

### 2.2 [database] — 数据库配置

```toml
# bbolt（默认，嵌入式）
[database]
type = "bbolt"
path = "/var/lib/asika/asika.db"

# MongoDB（可选）
# [database]
# type = "mongo"
# path = "mongodb://localhost:27017"
# name = "asika"
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `type` | `"bbolt"` | 存储后端类型：`"bbolt"` 或 `"mongo"` |
| `path` | `"/var/lib/asika/asika.db"` | bbolt: 数据库文件路径；MongoDB: 连接 URI |
| `name` | `""` | 仅 MongoDB：数据库名称 |

**选择建议**：
- **bbolt**：单机部署，零依赖，嵌入式，适合小型团队和个人使用
- **MongoDB**：集群部署，高可用，适合大型团队和多节点场景

### 2.3 [auth] — 认证配置

```toml
[auth]
jwt_secret           = "change-me-in-production"
token_expiry         = "72h"
fingerprint_enabled  = false
fingerprint_secret   = "change-me-fingerprint-secret"
fingerprint_expiry   = "168h"
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `jwt_secret` | 无默认（必须设置） | JWT 签名密钥，生产环境务必改为随机字符串 |
| `token_expiry` | `"72h"` | JWT token 过期时间 |
| `fingerprint_enabled` | `false` | 是否启用设备指纹认证 |
| `fingerprint_secret` | 无默认 | 指纹签名密钥 |
| `fingerprint_expiry` | `"168h"` | 指纹 token 过期时间（7 天） |

**安全建议**：在生产环境中使用至少 32 字节的随机字符串作为 `jwt_secret`。可以使用以下命令生成：

```bash
openssl rand -base64 32
```

### 2.4 [tokens] — 平台令牌

```toml
[tokens]
github   = "ghp_xxxxxxxxxxxxxxxxxxxx"
gitlab   = "glpat-xxxxxxxxxxxx"
gitea    = ""
forgejo   = ""
codeberg  = ""
bitbucket = ""
gerrit.url      = "https://gerrit.example.com"
gerrit.username = ""
gerrit.password = ""
```

| 配置项 | 说明 |
|--------|------|
| `github` | GitHub 个人访问令牌（需要 `repo` 权限） |
| `gitlab` | GitLab 个人访问令牌 |
| `gitea` | Gitea API 令牌 |
| `forgejo` | Forgejo API 令牌 |
| `codeberg` | Codeberg API 令牌 |
| `bitbucket` | Bitbucket App Password |
| `gerrit.url` | Gerrit 服务器地址 |
| `gerrit.username` | Gerrit HTTP 用户名 |
| `gerrit.password` | Gerrit HTTP 密码 |

**令牌安全性**：
- 令牌可以通过环境变量注入：`ASIKA_GITHUB_TOKEN`、`ASIKA_GITLAB_TOKEN`、`ASIKA_GITEA_TOKEN`
- 支持 AES-256-GCM 加密存储。设置 `ASIKA_MASTER_KEY` 环境变量自动启用加密
- 在 `asika config show` 输出中，令牌值会被自动遮盖

### 2.5 [events] — 事件配置

```toml
[events]
mode                   = "webhook"       # "webhook" | "polling"
webhook_secret         = "change-me-webhook-secret"
polling_interval       = "5m"
health_check_interval  = "2m"
health_check_threshold = "5m"
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `mode` | `"webhook"` | 事件获取模式 |
| `webhook_secret` | 无默认 | Webhook 签名验证密钥 |
| `polling_interval` | `"5m"` | 轮询模式下的检查间隔 |
| `health_check_interval` | `"2m"` | Webhook 健康检查频率 |
| `health_check_threshold` | `"5m"` | 超过此时间未收到 webhook 视为不健康 |

**健康检查 + 自动故障转移**：当 webhook 长时间未收到事件时，系统会自动切换到轮询模式作为故障转移。Webhook 恢复后自动切回。

### 2.6 [[notify]] — 通知渠道

通知使用 TOML 的数组表语法（`[[notify]]`）。可以添加多个通知渠道，每个渠道独立配置。

**11 种支持的通知类型**：

```mermaid
graph TB
    subgraph N["通知类型"]
        A["smtp<br/>邮件"]
        B["telegram<br/>Telegram 消息"]
        C["feishu<br/>飞书/Lark"]
        D["discord<br/>Discord"]
        E["slack / slack_bot<br/>Slack"]
        F["wecom<br/>企业微信"]
        G["dingtalk<br/>钉钉"]
        H["msteams<br/>Microsoft Teams"]
        I["webhook<br/>HTTP 回调"]
        J["github_at<br/>GitHub @提及"]
        K["gitlab_at<br/>GitLab @提及"]
        L["gitea_at<br/>Gitea @提及"]
    end
```

每个通知类型的配置示例：

```toml
# SMTP 邮件
[[notify]]
type   = "smtp"
config = { host = "smtp.example.com", port = 587, username = "bot@example.com",
           password = "change-me", to = ["admin@example.com"] }

# Telegram（Bot API + 接收频道）
[[notify]]
type   = "telegram"
config = { token = "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
           to = ["@mychannel", "12345678"] }

# 飞书 Webhook
[[notify]]
type   = "feishu"
config = { webhook_url = "https://open.feishu.cn/open-apis/bot/v2/hook/xxx" }

# 飞书 App（主动推送）
[[notify]]
type   = "feishu"
config = { app_id = "cli_xxx", app_secret = "yyy",
           to = ["oc_xxx", "ou_xxx"], receive_id_type = "chat_id" }

# Discord
[[notify]]
type   = "discord"
config = { token = "your-bot-token", channel_ids = ["channel_id_1"] }

# Slack Webhook
[[notify]]
type   = "slack"
config = { webhook_url = "https://hooks.slack.com/services/...",
           channel = "#deployments", username = "Asika Bot" }

# Slack Bot API
[[notify]]
type   = "slack_bot"
config = { token = "xoxb-your-bot-token", channel_id = "#general" }

# 企业微信 Webhook
[[notify]]
type   = "wecom"
[notify.config]
webhook_url = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxx"

# 企业微信 App
[[notify]]
type   = "wecom"
[notify.config]
corp_id = "wwxxxxxxxxxx"
corp_secret = "xxxxxxxx"
agent_id = 1000001
to_user = ["zhangsan", "lisi"]

# 钉钉
[[notify]]
type   = "dingtalk"
[notify.config]
webhook_url = "https://oapi.dingtalk.com/robot/send?access_token=xxx"
secret = "SECxxx"  # 可选，HMAC-SHA256 签名

# Microsoft Teams
[[notify]]
type   = "msteams"
config = { webhook_url = "https://outlook.office.com/webhook/xxx/IncomingWebhook/yyy" }

# HTTP Webhook（通用）
[[notify]]
type   = "webhook"
config = { url = "https://example.com/webhook", method = "POST" }

# GitHub @提及
[[notify]]
type   = "github_at"
config = { owner = "your-org", repo = "your-repo", to = ["admin1"] }

# GitLab @提及
[[notify]]
type   = "gitlab_at"
config = { owner = "your-org", repo = "your-repo", to = ["admin1"] }
```

**通知摘要与去重**：同一个 PR 在 5 分钟内发生多个事件时，会合并为一条摘要通知，避免通知轰炸。

**故障告警**：当某个通知渠道连续失败 3 次，自动通过其他渠道发送告警。

### 2.7 [[repo_groups]] — 仓库组配置

仓库组是 Asika 的核心概念，它将多个平台上的同一仓库关联起来，实现跨平台管理。

```toml
# 多平台模式（跨平台同步）
[[repo_groups]]
name           = "my-project"
mode           = "multi"
github         = "my-org/my-repo"
gitlab         = "my-org/my-repo"
gitea          = "my-org/my-repo"
forgejo        = "my-org/my-repo"
codeberg       = "my-org/my-repo"
bitbucket      = "my-org/my-repo"
gerrit         = "my-project"
default_branch = "main"
sync_pr_state  = true
ci_provider    = "github_actions"  # github_actions | gitlab_ci | gitea_actions | none

# 每个仓库组可以覆盖合并队列配置
[repo_groups.merge_queue]
required_approvals = 2
ci_check_required  = true
core_contributors  = ["senior-dev1", "senior-dev2"]

# 每个仓库组可以有独立的标签规则
# [[repo_groups.label_rules]]
# pattern = "frontend/**"
# label   = "frontend"

# 每个仓库组可以有独立的审查规则
# [[repo_groups.review_rules]]
# pattern   = "frontend/**"
# reviewers = ["frontend-lead"]
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `name` | 必填 | 仓库组名称，在 CLI 和 WebUI 中标识此仓库组 |
| `mode` | 继承全局 | `"multi"` 多平台同步，`"single"` 单平台 |
| `github/gitlab/etc` | `""` | 各平台的 owner/repo |
| `default_branch` | `"main"` | 默认分支名称 |
| `sync_pr_state` | `true` | 同步后是否自动合并/关闭目标平台的 PR |
| `ci_provider` | `""` | CI 提供商，用于 CI 状态检查 |
| `hookpath` | `""` | 自定义 hook 路径 |

### 2.8 [merge_queue] — 合并队列

```toml
[merge_queue]
required_approvals = 1
ci_check_required  = true
core_contributors  = ["admin1", "admin2"]
fast_forward_only  = false
expression         = "approvals >= 2 AND ci == success AND NOT conflict"
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `required_approvals` | `1` | 合并需要的审批人数 |
| `ci_check_required` | `true` | 是否要求 CI 通过 |
| `core_contributors` | `[]` | 核心贡献者列表（绕过部分检查） |
| `fast_forward_only` | `false` | 是否只允许快进合并（自动变基） |
| `expression` | `""` | 合并条件表达式，空 = 使用默认逻辑 |

**表达式变量**：

| 变量 | 类型 | 说明 |
|------|------|------|
| `approvals` | int | 当前审批人数 |
| `required` | int | 所需审批人数 |
| `ci` | string | CI 状态（`success`/`failure`/`pending`） |
| `conflict` | bool | 是否有冲突 |
| `draft` | bool | 是否是草稿 |
| `core_approved` | int | 核心贡献者审批人数 |
| `author` | string | PR 作者 |
| `age_hours` | float | PR 存活小时数 |
| `label` | string | 标签名 |

### 2.9 [spam] — 垃圾检测

```toml
[spam]
enabled                    = true
time_window                = "10m"
threshold                  = 3
trigger_on_author          = true
trigger_on_similar_title   = true
title_similarity_threshold = 0.6
trigger_on_title_kw        = ["spam", "fix typo", "readme update"]

# 自动清理（定期重置检测状态）
auto_clean_enabled    = false
auto_clean_interval   = "24h"
```

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `enabled` | `true` | 是否启用垃圾检测 |
| `time_window` | `"10m"` | 检测时间窗口 |
| `threshold` | `3` | 时间窗口内最大允许 PR 数 |
| `trigger_on_author` | `true` | 是否基于作者频率检测 |
| `trigger_on_similar_title` | `true` | 是否基于标题相似度检测 |
| `title_similarity_threshold` | `0.6` | 标题相似度阈值 |
| `trigger_on_title_kw` | `[]` | 标题关键词列表 |

### 2.10 [worker_pool] — 工作池

```toml
[worker_pool]
min_workers    = 2
max_workers    = 8
scale_up_pct   = 75
scale_down_pct = 25
cooldown_secs  = 30
stats_interval = "30s"
```

参考架构篇的 Worker Pool 详解。这些参数控制事件处理 goroutine 池的动态缩放行为。

### 2.11 [reports] — 定时报告

```toml
[reports]
enabled     = false
cron        = "weekly"     # hourly | daily | weekly | monthly | raw duration
period_days = 7            # 统计周期天数
```

生成 DORA 指标报告，包含合并时间、审批时间、吞吐量等。报告存储在数据库中，可通过 WebUI 查看。

### 2.12 [feed] — RSS Feed

```toml
[feed]
enabled     = true
title       = "Asika PR Feed"
max_items   = 50
public_feed = false
```

生成 RSS 2.0 订阅源，可通过 `GET /feed.xml` 访问。使用环形缓冲区最多保留 `max_items` 个事件。

### 2.13 [updates] — 自我更新

```toml
[updates]
check         = false
interval      = "24h"
notify_on_new = false
```

守护进程定期检查 GitHub Releases 是否有新版本。发现新版本时通过配置的通知渠道推送消息。

### 2.14 [stale] — 陈旧 PR 管理

```toml
[stale]
enabled           = false
check_interval    = "6h"
days_until_stale  = 21
days_until_close  = 0           # 0 = 永不自动关闭
stale_label       = "stale"
exempt_labels     = ["long-term"]
notify_on_stale   = true
remove_stale_on_activity = true
skip_draft_prs    = true
```

### 2.15 平台机器人配置

```toml
# Telegram 机器人
[telegram]
enabled      = false
token        = "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
admin_ids    = [12345678, 87654321]
operator_ids = [11111111]
viewer_ids   = [22222222]
chat_ids     = ["@mychannel", "-1001234567890"]

# 飞书机器人
[feishu]
enabled     = false
app_id      = "cli_xxx"
app_secret  = "yyy"
admin_ids   = ["ou_xxx", "oc_xxx"]
operator_ids = ["ou_yyy"]
viewer_ids  = ["ou_zzz"]

# Discord 机器人
[discord]
enabled      = false
token        = "your-bot-token"
admin_ids    = ["user_id_1"]
operator_ids = ["user_id_3"]
viewer_ids   = ["user_id_4"]
channel_id   = "your-channel-id"

# Slack 机器人
[slack]
enabled      = false
token        = "xoxb-your-bot-token"    # Bot User OAuth Token
app_token    = "xapp-your-app-token"     # App-Level Token (Socket Mode)
admin_ids    = ["U0123456789"]
operator_ids = ["U0987654321"]
viewer_ids   = ["U0555566666"]
```

### 2.16 自托管平台配置

```toml
# 自定义基础 URL（自托管实例）
gitlab_base_url   = "https://gitlab.example.com"
gitea_base_url    = "https://gitea.example.com"
forgejo_base_url  = "https://forgejo.example.com"
github_base_url   = "https://github.example.com/api/v3"  # GHE
```

### 2.17 其他可选配置

```toml
# 静默时段
[quiet_hours]
enabled          = false
start_time       = "22:00"
end_time         = "08:00"
timezone         = "Asia/Shanghai"
escalation_role  = "admin"
bypass_for_urgent = ["spam_detected", "sync_failed"]

# 关闭原因列表
[close_reasons]
reasons = ["no longer needed", "duplicate", "invalid", "won't fix"]

# Git 配置
[git]
workdir = "/var/lib/asika/work"
# repo_clone_path = "/var/lib/asika/repos"
```

## 3. 启动守护进程

### 3.1 配置项在系统中的位置图

```mermaid
graph TB
    subgraph CFG["配置文件 /etc/asika_config.toml"]
        SRV["[server]<br/>listen, mode, procs"]
        DB["[database]<br/>type, path, name"]
        AUTH["[auth]<br/>jwt_secret, token_expiry"]
        TOK["[tokens]<br/>github, gitlab..."]
        EVT["[events]<br/>mode, webhook_secret"]
        NFY["[[notify]]<br/>smtp, telegram..."]
        RG["[[repo_groups]]<br/>跨平台仓库映射"]
        MQ["[merge_queue]<br/>合并条件"]
        SPAM["[spam]<br/>检测参数"]
        WP["[worker_pool]<br/>动态扩缩容"]
        ST["[stale]<br/>陈旧 PR"]
        FB["[feed]<br/>RSS 订阅"]
        UP["[updates]<br/>自我更新"]
        RP["[reports]<br/>定时报告"]
        TB["[telegram]<br/>机器人配置"]
    end

    SRV --> SRV_USED["asikad HTTP 服务器"]
    DB --> DB_USED["bbolt / MongoDB"]
    AUTH --> AUTH_USED["JWT + 设备指纹"]
    TOK --> TOK_USED["平台客户端初始化"]
    EVT --> EVT_USED["Webhook / Polling"]
    NFY --> NFY_USED["通知系统 (common/notifier/)"]
    RG --> RG_USED["仓库组管理 (handlers/prs.go)"]
    MQ --> MQ_USED["合并队列 (daemon/queue/)"]
    SPAM --> SPAM_USED["垃圾检测 (daemon/syncer/spam.go)"]
    WP --> WP_USED["Worker Pool (daemon/consumer/pool.go)"]
    ST --> ST_USED["Stale Checker (daemon/stale/)"]
    FB --> FB_USED["RSS Feed (daemon/feed/)"]
    UP --> UP_USED["更新检查 (daemon/server/core/update.go)"]
    RP --> RP_USED["定时报告 (daemon/reports/)"]
    TB --> TB_USED["平台机器人 (daemon/platform/)"]
```

### 3.2 启动命令

```bash
# 使用默认配置路径 (/etc/asika_config.toml)
sudo ./asikad

# 指定配置路径
ASIKA_CONFIG=/path/to/config.toml ./asikad

# 桌面模式（自动打开浏览器）
./asikad --desktop

# 查看版本
./asikad --version

# 自定义优雅关闭超时
./asikad --shutdown-timeout=60s
```

**支持的启动参数**：

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `--desktop` | `false` | 桌面前台模式（自动打开浏览器到 WebUI） |
| `--version` | `false` | 打印版本信息并退出 |
| `--shutdown-timeout` | `30s` | 优雅关闭超时时间 |
| `--metrics-interval` | `5m` | 指标日志输出间隔（设为 0 禁用） |

### 3.3 完整启动流程（Bootstrap 15 步）

```mermaid
graph TB
    A["1. 加载配置<br/>config.Load(configPath)"] --> B{"配置存在?"}
    B -->|否| B1["初始化模式<br/>NewServer(nil, nil)<br/>启动 WebUI 向导"]
    B -->|是| C["2. 初始化数据库<br/>InitWithRetry (5 次重试)"]
    C --> D["3. 设置 GOMAXPROCS<br/>runtime.GOMAXPROCS"]
    D --> E["4. 运行数据库迁移<br/>db.RunMigrations()"]
    E --> F["5. 初始化 JWT 认证<br/>auth.Init()"]
    F --> G["6. 初始化平台客户端<br/>创建 7 种客户端"]
    G --> H["7. 初始化事件总线<br/>events.Init()"]
    H --> I["8. 检查合并方法<br/>CheckMergeMethods()"]
    I --> J["9. 数据迁移<br/>MigrateRepoGroupNames<br/>MigratePRStates<br/>SyncPRStates"]
    J --> K["10. 启动工作者<br/>StartWorkers()"]
    K --> L["11. 初始化通知系统<br/>InitNotifiers()"]
    L --> M["12. 设置配置热重载<br/>SetupConfigReload()"]
    M --> N["13. 启动平台机器人<br/>Telegram / Feishu / Discord / Slack"]
    N --> O["14. 启动更新检查<br/>startUpdateCheck()"]
    O --> P["15. 定时报告<br/>reportScheduler.Start()"]
    P --> Q["创建 HTTP 服务器<br/>server.NewServer()"]
    Q --> R["开始监听信号<br/>SIGINT / SIGTERM"]
```

**第 1 步详解**（`main.go`）：

```go
configPath := os.Getenv("ASIKA_CONFIG")
if configPath == "" {
    configPath = "/etc/asika_config.toml"
}
cfg, err := config.Load(configPath)
```

如果配置文件不存在，asikad 进入**初始化模式**：直接启动 Web 服务器并打开 WebUI 向导页面。用户可以通过浏览器完成初始配置。

**第 10 步详解**（`StartWorkers` 启动的所有工作者）：

| 工作者 | 启动方式 | 说明 |
|--------|----------|------|
| Syncer | 初始化 | 跨平台同步引擎 |
| Queue Manager | 30s ticker | 合并队列检查 |
| Spam Detector | time_window/2 ticker | 垃圾 PR 扫描 |
| Spam Auto-Clean | auto_clean_interval ticker | 自动清理检测状态 |
| Poller | 按需启动 | 轮询模式事件获取 |
| Event Consumer | 立即启动 | 事件订阅和分发 |
| Webhook Retry Worker | 立即启动 | Webhook 失败重试 |
| Stale Checker | check_interval ticker | 陈旧 PR 检查 |
| Webhook Health Checker | health_check_interval ticker | Webhook 健康监视 |
| Serial Validation Worker | 立即启动 | 串行合并验证 |
| Escalation Worker | 立即启动 | PR 自动升级 |
| RSS Feed Subscriber | 立即启动 | 订阅事件生成 RSS |
| Token Cleanup Worker | 1h ticker | 清除过期 token |

### 3.4 优雅关闭流程

```mermaid
sequenceDiagram
    participant OS as 操作系统
    participant Main as main()
    participant QM as Queue Manager
    participant SD as Spam Detector
    participant EC as Event Consumer
    participant PL as Poller
    participant Bot as Bots
    participant SRV as HTTP Server
    participant DB as Database

    OS->>Main: SIGINT / SIGTERM
    Main->>Main: SetHealth(false) ← 健康检查返回 503
    Main->>QM: Stop() ← 停止合并队列
    Main->>SD: Stop() ← 停止垃圾检测
    Main->>EC: Stop() ← 停止事件消费
    Main->>PL: Stop() ← 停止轮询
    Main->>Bot: Stop() ← 停止所有机器人
    Main->>SRV: Shutdown(ctx) ← 等待当前请求完成
    SRV-->>Main: HTTP 服务器关闭
    Main->>DB: Close() ← 关闭数据库连接
    Main->>Main: shutdownCancel()
    Note over Main: 等待 shutdownCtx.Done()<br/>超时后强制退出
```

**关闭顺序**严格遵循"从外到内"的原则：
1. 先标记健康状态为不健康（停止接收新请求）
2. 停止所有后台工作线程（队列、垃圾检测、事件消费、轮询、机器人）
3. 停止 HTTP 服务器（等待当前请求在超时内完成）
4. 关闭数据库连接
5. 如果超过 `--shutdown-timeout`（默认 30 秒），强制退出

### 3.5 初始化模式

当配置文件不存在时，asikad 进入**初始化模式**：

```go
slog.Warn("config not found, starting in initialization mode", "error", err)
srv := server.NewServer(nil, nil)
```

此时：
- HTTP 服务器在 `:8080` 启动
- 所有未初始化的请求被重定向到 `/wizard` 页面
- API 请求返回 `503 Service Unavailable`
- `--desktop` 模式会自动打开浏览器

初始化模式的目的是让用户可以**通过 WebUI 完成配置向导**，无需手动编辑 TOML 文件。

## 4. 初始化向导

### 4.1 CLI 向导（7 步）

```bash
./asika wizard
```

CLI 向导通过交互式命令行逐步引导用户完成配置：

```mermaid
graph LR
    A["步骤 1:<br/>选择模式<br/>single / multi"] -->
    B["步骤 2:<br/>平台令牌<br/>输入各平台 token"] -->
    C["步骤 3:<br/>仓库配置<br/>设置仓库组"] -->
    D["步骤 4:<br/>事件源<br/>webhook / polling"] -->
    E["步骤 5:<br/>通知设置<br/>选择通知渠道"] -->
    F["步骤 6:<br/>管理员账号<br/>创建初始用户"] -->
    G["步骤 7:<br/>生成配置<br/>写入 TOML 文件"]
```

**各步骤详情**：

| 步骤 | 标题 | 输入字段 |
|------|------|----------|
| 1 | 模式选择 | `mode`: `single` 或 `multi` |
| 2 | 平台令牌 | GitHub、GitLab、Gitea 等平台的 access token |
| 3 | 仓库配置 | 仓库组名称、各平台的 owner/repo |
| 4 | 事件源 | 选择 webhook 或 polling 模式 |
| 5 | 通知 | 配置邮件、Telegram 等通知渠道 |
| 6 | 管理员账号 | 用户名和密码 |

### 4.2 WebUI 向导

启动 asikad 后，访问 `http://localhost:8080`。如果配置不存在，会自动重定向到 `/wizard` 页面。

WebUI 向导同 CLI 向导一样，分步骤引导用户完成配置。完成后自动生成 TOML 配置文件并写入磁盘。

### 4.3 向导生成配置

向导生成的配置包含：

```go
cfg := models.Config{
    Server: models.ServerConfig{
        Listen: ":8080",
        Mode:   "release",
    },
    Database: models.DatabaseConfig{
        Path: "/var/lib/asika/asika.db",
    },
    Auth: models.AuthConfig{
        JWTSecret:   GenerateUUID(),  // 自动生成随机密钥
        TokenExpiry: "72h",
    },
    // ... 用户输入的 tokens、events、notify 等
}
```

管理员密码使用 bcrypt 哈希存储。配置写入后权限设为 `0600`（仅所有者可读）。

## 5. 登录与认证

### 5.1 首次登录

```bash
# CLI 登录（JWT token）
asika login
# 输入用户名和密码
# token 保存在 ~/.config/asika/config.json

# 或使用 API Key 登录
asika login --api-key ak_xxxxxxxxx

# 使用环境变量（适用于 CI/CD）
export ASIKA_TOKEN="your-jwt-or-api-key"
```

### 5.2 认证方式对比

```mermaid
graph TB
    subgraph AUTH["Asika 认证方式"]
        JWT["JWT Token<br/>用户密码登录获取<br/>有效期 72h<br/>存储在 ~/.config/asika/config.json"]
        AK["API Key<br/>管理员创建<br/>长期有效<br/>可绑定角色和权限<br/>使用 X-API-Key header"]
        FP["设备指纹<br/>可选<br/>无密码快速认证<br/>有效期 168h"]
    end
    
    subgraph USE["使用场景"]
        U1["CLI 交互式操作"]
        U2["CI/CD 自动化"]
        U3["脚本调用"]
    end
    
    JWT --> U1
    AK --> U2
    AK --> U3
    FP --> U1
```

### 5.3 API Key 管理

API Key 是长期有效的认证凭据，适用于 CI/CD 管道和外部集成：

```bash
# 创建 API Key（需要 admin 角色）
asika apikey create my-key-name admin
# 输出: ak_xxxxxxxxx... (仅在创建时显示一次)

# 列出所有 API Key
asika apikey list

# 撤销 API Key
asika apikey revoke <key_id>

# 也可以通过 WebUI 管理
# 访问 /apikeys 页面
# 或通过机器人命令
# /apikey new my-key admin
```

**安全特性**：
- Key 在创建时只显示一次，之后仅显示哈希值
- 通过 DM 渠道发送给管理员，2 分钟后自动删除消息
- 每个 Key 可以绑定角色（admin/operator/viewer）和细粒度权限
- 可选限制允许访问的仓库组

### 5.4 权限模型

```mermaid
graph TB
    subgraph ROLE["三级角色"]
        ADMIN["admin<br/>完全访问<br/>用户管理/配置/API Key/所有 PR 操作"]
        OPERATOR["operator<br/>PR 操作<br/>审批/关闭/变基/队列/列出用户"]
        VIEWER["viewer<br/>只读<br/>列出 PR/查看队列/统计"]
    end
    
    subgraph PERM["六种细粒度权限"]
        P1["approve<br/>审批"]
        P2["merge<br/>合并"]
        P3["close<br/>关闭"]
        P4["reopen<br/>重新打开"]
        P5["spam<br/>标记垃圾"]
        P6["queue<br/>管理队列"]
    end
    
    ADMIN --> P1 & P2 & P3 & P4 & P5 & P6
    OPERATOR --> P1 & P2 & P3 & P4 & P5 & P6
    VIEWER
```

## 6. 基本操作流程

### 6.1 PR 从创建到合并的完整生命周期

```mermaid
stateDiagram-v2
    [*] --> Opened: 开发者创建 PR
    Opened --> Labeled: 自动打标签<br/>(Labeler - 基于文件路径)
    Opened --> Checking_CI: CI 开始运行
    Labeled --> Reviewers_Assigned: 分配审查者<br/>(Reviewer - 基于文件/标题/作者)
    Opened --> Spam_Flagged: 垃圾检测触发<br/>(Spam Detector)
    Spam_Flagged --> [*]: 自动关闭
    Reviewers_Assigned --> Approved: 审查者批准
    Approved --> In_Queue: 加入合并队列
    Checking_CI --> CI_Passed: CI 通过
    CI_Passed --> In_Queue: 加入合并队列
    In_Queue --> Validating: 串行验证
    Validating --> Rebase: 变基到最新 main
    Validating --> Conflict: 存在冲突
    Conflict --> In_Queue: 等待解决
    Rebase --> Recheck_CI: 重新检查 CI
    Recheck_CI --> Merging: CI 通过
    Merging --> Merged: Git 合并
    Merged --> Notifying: 通知所有相关方
    Notifying --> Cross_Sync: 同步到其他平台
    Cross_Sync --> [*]
    Merged --> Branch_Deleted: 自动删除源分支
    Branch_Deleted --> [*]
```

### 6.2 CLI 操作示例

```bash
# 列出所有 PR
asika pr list
asika pr list my-project
asika pr list my-project --state open
asika pr list my-project --platform github

# 查看 PR 详情
asika pr show my-project 42

# 审批 PR
asika pr approve my-project 42

# 关闭 PR（附带原因）
asika pr close my-project 42

# 标记垃圾
asika pr spam my-project 42
# 取消垃圾标记
asika pr spam my-project 42 --undo

# 变基
asika pr rebase my-project 42

# 摘樱桃
asika pr cherry-pick my-project 42 release-v2.0

# 定时合并
asika pr schedule-merge my-project 42 --at "2026-05-20T14:00:00+08:00"

# 批量操作
asika pr batch-approve my-project 42,43,44
asika pr batch-label my-project 42,43 --label urgent --color "#FF0000"
```

### 6.3 合并队列操作

```bash
# 查看队列
asika queue list my-project

# 触发重新检查
asika queue recheck my-project

# 清除队列
asika queue clear my-project

# 移除特定 PR
asika queue remove my-project 42
```

### 6.4 WebUI 操作

访问 `http://localhost:8080`，登录后可以看到：

| 页面 | 路径 | 功能 |
|------|------|------|
| 仪表盘 | `/dashboard` | DORA 指标、活跃 PR 概览 |
| PR 列表 | `/prs` | 所有 PR 的列表和批量操作 |
| PR 详情 | `/repos/:rg/prs/:id` | 单 PR 详细视图 |
| 队列 | `/queue` | 合并队列状态 |
| 用户 | `/users` | 用户管理 |
| 配置 | `/config` | 配置查看和编辑 |
| API Keys | `/apikeys` | API 密钥管理 |
| 设置 | `/settings` | 垃圾检测、标签规则等 |
| 团队统计 | `/team` | 团队成员贡献统计 |
| 审计日志 | `/audit` | 操作审计 |
| 通知偏好 | `/notifications` | 个人通知设置 |
| 报告 | `/reports` | 定时报告查看 |

### 6.5 浏览器指令

也可以在浏览器中使用机器人风格的命令：

```bash
# Telegram
/prs my-project
/approve my-project 42

# Discord
!prs my-project
!approve my-project 42

# Slack / Feishu
prs my-project
approve my-project 42
```

## 7. 选择事件模式

Asika 支持两种事件获取模式：**Webhook** 和 **Polling**。

### 7.1 模式对比

```mermaid
graph TB
    subgraph WEBHOOK["Webhook 模式（推荐）"]
        W1["平台事件 → 立即推送<br/>POST /webhook/:rg/:platform"]
        W2["实时通知<br/>延迟 < 1 秒"]
        W3["需要公网可访问的 URL<br/>或反向代理"]
        W4["需要配置各平台 webhook"]
    end
    
    subgraph POLLING["Polling 模式"]
        P1["守护进程 → 定期轮询 API"]
        P2["延迟取决于 polling_interval<br/>默认 5 分钟"]
        P3["无需公网访问<br/>适合内网部署"]
        P4["无需配置 webhook"]
    end
    
    subgraph HYBRID["混合模式（默认）"]
        H1["主: Webhook<br/>延迟低"]
        H2["备: Health Check → Auto Polling<br/>Webhook 故障时自动切换"]
        H3["health_check_interval: 2m"]
        H4["health_check_threshold: 5m"]
    end
```

### 7.2 Webhook 模式配置

```toml
[events]
mode = "webhook"
webhook_secret = "your-webhook-secret"   # 用于签名验证
```

**Webhook URL 格式**：`POST http://your-server:8080/webhook/{repo_group}/{platform}`

例如，为 `my-project` 仓库组配置 GitHub webhook，URL 为：
```
https://asika.example.com/webhook/my-project/github
```

**平台特有的验证方式**：

| 平台 | 请求头 | 验证机制 |
|------|--------|----------|
| GitHub | `X-Hub-Signature-256` | HMAC-SHA256，使用 webhook_secret |
| GitLab | `X-Gitlab-Token` | 令牌比对 |
| Gitea/Forgejo | `X-Gitea-Signature` | HMAC-SHA256 |
| Bitbucket | `X-Hub-Signature` | HMAC-SHA256 |
| Gerrit | `X-Gerrit-Signature` | 预共享密钥 |

### 7.3 Polling 模式配置

```toml
[events]
mode = "polling"
polling_interval = "5m"    # 轮询间隔
```

Polling 模式适合以下场景：
- 内网部署，无法暴露公网端口
- 开发/测试环境，不需要实时更新
- 临时故障转移（当 Webhook 健康检查触发时自动进入 Polling）

### 7.4 推荐配置

**生产环境（有公网访问）**：
- 使用 Webhook 模式 + Health Check 自动故障转移
- 设置合理的 `health_check_threshold`（建议 5-10 分钟）
- 确保 `webhook_secret` 使用强随机字符串

**内网/开发环境**：
- 使用 Polling 模式
- `polling_interval` 设置为 1-5 分钟（根据实时性需求调整）
- 无需配置 webhook

**混合方案**（Webhook 为主，Polling 为备）：
- 主模式设置为 `webhook`
- Health Check 自动检测 Webhook 健康状态
- Webhook 不健康时自动启用 Polling
- Webhook 恢复后自动切回

---

## 附录：快速参考

### 配置文件最小示例

```toml
[server]
listen = ":8080"

[database]
type = "bbolt"
path = "/var/lib/asika/asika.db"

[auth]
jwt_secret = "your-random-secret-here"

[tokens]
github = "ghp_xxxxxxxxxxxxxxxxxxxx"

[events]
mode = "webhook"
webhook_secret = "your-webhook-secret"

[[repo_groups]]
name   = "my-project"
github = "org/repo"
```

### 常用命令速查

```bash
# 守护进程
asikad                              # 启动
asikad --desktop                    # 启动并打开浏览器
ASIKA_CONFIG=/path/cfg asikad       # 指定配置路径

# CLI 认证
asika login                         # 登录
asika login --api-key ak_xxx        # API Key 登录

# PR 操作
asika pr list                       # 列出 PR
asika pr show my-project 42         # 查看 PR
asika pr approve my-project 42      # 审批

# 用户管理
asika user add alice --password secret --role admin

# 配置
asika config show                   # 查看配置
asika config reload                  # 热重载
```

### 环境变量

| 变量 | 说明 |
|------|------|
| `ASIKA_CONFIG` | 配置文件路径 |
| `ASIKA_TOKEN` | CLI 认证 token |
| `ASIKA_MASTER_KEY` | Token 加密主密钥 |
| `ASIKA_GITHUB_TOKEN` | GitHub token（覆盖 TOML） |
| `ASIKA_GITLAB_TOKEN` | GitLab token（覆盖 TOML） |
| `ASIKA_GITEA_TOKEN` | Gitea token（覆盖 TOML） |
