# 快速开始

## 获取 Asika

从 [GitHub Releases](https://github.com/minibp/asika/releases) 下载预编译二进制，或自行编译：

```bash
git clone https://github.com/minibp/asika.git
cd asika

# 编译两个二进制（CLI + 守护进程），默认启用 strip，版本号自动生成
bash build.sh build

# 或手动编译
go build -o asika ./cmd/asika
go build -o asikad ./cmd/asikad

# 含版本信息
go build -ldflags="-X 'asika/common/version.Version=v1.0.0'" -o asikad ./cmd/asikad
```

编译产物：`asika`（CLI 工具）和 `asikad`（守护进程）。

## 配置文件

完整参考见 `asika.toml.example`。默认配置路径 `/etc/asika_config.toml`，可通过环境变量 `ASIKA_CONFIG` 覆盖。

### 章节说明

| TOML 章节 | 说明 |
|-----------|------|
| `[server]` | HTTP 监听地址（`:8080`）、运行模式（debug/release）、线程数控制、是否允许 WebUI 更新 |
| `[database]` | 数据库后端：`bbolt`（嵌入式，默认）或 `mongo`；bbolt 需指定路径，mongo 需连接字符串和库名 |
| `[auth]` | JWT 密钥、令牌过期时间（默认 72h）、设备指纹认证（可选） |
| `[tokens]` | 各平台 API Token：github、gitlab、gitea、forgejo、codeberg、bitbucket；Gerrit 需单独指定 URL/用户名/密码；也支持环境变量 `ASIKA_GITHUB_TOKEN` 等 |
| `[events]` | 事件模式（webhook/polling）、webhook 密钥、轮询间隔、健康检查间隔和超时阈值 |
| `[git]` | Git 临时裸仓库工作目录、可选的持久化克隆路径（用于 rebase） |
| `[merge_queue]` | 合并队列配置：所需审批数、CI 检查要求、核心贡献者列表、是否仅 fast-forward、合并条件表达式 |
| `[spam]` | 垃圾 PR 检测：时间窗口、阈值、按作者/相似标题/关键词触发 |
| `[close_reasons]` | 关闭 PR 时可选的标签化原因列表 |
| `[quiet_hours]` | 静默时段：通知压制或转给值班人员，可配置时区和绕过事件类型 |
| `[[notify]]` | 通知通道（数组）：支持 smtp、feishu、telegram、discord、slack、wecom、dingtalk、msteams、github_at、gitlab_at、gitea_at |
| `[[label_rules]]` | 标签规则（数组）：按路径 glob 模式自动打标签，支持优先级和互斥标记，支持热加载 |
| `[[review_rules]]` | 审阅规则（数组）：按文件路径、标题关键词或作者自动分配审阅人，支持优先级 |
| `[[repo_groups]]` | 仓库组（数组，多平台模式）：定义跨平台同步的仓库对，可覆盖标签规则、审阅规则和合并队列配置 |
| `[single_repo]` | 单仓库模式：仅在一个平台上操作一个仓库 |
| `[worker_pool]` | 工作池动态伸缩：最小/最大 Worker 数、伸缩百分比、冷却时间 |
| `[reports]` | 定时报告：启用、Cron 表达式、统计周期 |
| `[feed]` | RSS Feed 配置：标题、最大条目数、是否公开 |
| `[updates]` | 自更新检查：是否启用、检查间隔、新版本通知 |
| `[stale]` | 陈旧 PR 管理：检查间隔、标记天数、自动关闭天数、豁免标签、通知、草稿跳过 |
| `[telegram]` | Telegram Bot：令牌、管理员/操作员/观察者 ID、聊天频道 |
| `[feishu]` | 飞书/Lark Bot：App ID/Secret、Webhook URL、事件回调验证 |
| `[discord]` | Discord Bot：令牌、角色 ID 映射、频道 |
| `[slack]` | Slack Bot：Bot Token、App Token（Socket Mode）、角色 ID |
| `[gerrit]` | Gerrit Bot：角色 ID、Webhook 签名密钥 |

## 启动守护进程

守护进程入口 `cmd/asikad/main.go` 的完整启动流程：

1. **解析命令行标志**：`--desktop`（桌面模式，自动打开浏览器）、`--version`、`--shutdown-timeout`（优雅关闭超时，默认 30s）、`--metrics-interval`（指标日志间隔，默认 5 分钟）
2. **加载配置**：从 `ASIKA_CONFIG` 环境变量或默认路径 `/etc/asika_config.toml` 读取；如果配置文件不存在，进入**初始化模式**（只启动 HTTP 服务，等待 Wizard 配置）
3. **Bootstrap**：配置存在时调用 `core.Bootstrap(cfg)` 初始化所有子系统（数据库、事件消费者、合并队列、垃圾检测、轮询器、聊天 Bot）
4. **启动服务**：调用 `ic.Server.Start()` 启动 HTTP 服务
5. **信号等待**：阻塞等待 `SIGINT`/`SIGTERM`
6. **优雅关闭**：按顺序停止 QueueMgr → SpamDetector → EventConsumer → Poller → TgBot/FsBot/DiscordBot → HTTP Server → 关闭数据库

## 初始化向导

首次运行可通过 CLI 向导或 WebUI 配置：

```bash
# CLI 交互式向导
./asika wizard

# 从已有 TOML 文件导入（仅需交互输入管理员密码）
./asika wizard --file /path/to/config.toml

# 或直接启动守护进程，访问 http://localhost:8080 使用 WebUI 向导
sudo ./asikad
```

CLI 向导步骤：模式选择（single/multi）→ 数据库配置 → 平台 Token → 仓库组 → 管理员账号。向导完成后配置写入服务器并创建管理员用户。

## 登录

```bash
# JWT 登录（交互式输入用户名密码）
./asika login

# 指定用户名密码并保存凭据
./asika login -u admin -p secret --save

# 使用 API Key 登录（由管理员创建后下发）
./asika login --api-key ak_xxx... --save
```

登录成功后 JWT Token 保存在 `~/.config/asika/config.json`。后续可免登录使用 CLI。

## 基本操作

```bash
# 查看 PR 列表
./asika pr list my-project
./asika pr list my-project --state open --platform github

# 查看 PR 详情
./asika pr show my-project 42

# 审批 PR
./asika pr approve my-project 42

# 查看合并队列
./asika queue list my-project

# 关闭 PR（可附加原因标签）
./asika pr close my-project 42 --reason "duplicate"

# 标记垃圾 PR
./asika pr spam my-project 42

# Rebase PR 到目标分支
./asika rebase my-project 42
```

## 选择事件模式

Asika 支持两种事件获取方式，通过 `[events].mode` 配置：

**Webhook 模式**（默认）：各平台主动推送事件到 Asika 服务器。配置 webhook_secret 用于签名验证，Asika 会定期健康检查，如果 webhook 失活超过阈值则自动回退到轮询模式。

**Polling 模式**：Asika 按 `polling_interval`（默认 5 分钟）定期轮询各平台 API 拉取 PR 变更。适用于无法配置 Webhook 的内网或受限环境。
