# 守护进程启动与配置加载

## 入口点

`cmd/asikad/main.go` 是 Asika 守护进程的入口。启动流程：

1. 解析命令行标志：`-desktop`（桌面前台模式）、`-version`（打印版本）、`-shutdown-timeout`（优雅关闭超时，默认 30s）、`-metrics-interval`（指标日志间隔，默认 5m）
2. 从环境变量 `ASIKA_CONFIG` 读取配置路径，未设置时默认 `/etc/asika_config.toml`
3. 调用 `config.Load(configPath)` 加载配置
4. **初始化模式**：若配置加载失败（首次运行），创建未初始化 `Server`，启动 WebUI 初始化向导
5. **正常模式**：配置加载成功后，调用 `core.Bootstrap(cfg)` 完成 15 步初始化
6. 注册 `SIGINT`/`SIGTERM` 信号处理，启动 HTTP 服务器后等待信号
7. 收到信号后依次关闭所有子系统

```go
// main.go — 核心流程
cfg, err := config.Load(configPath)
if err != nil {
    // 初始化模式：启动向导服务器
    srv := server.NewServer(nil, nil)
    srv.Start()
    return
}
ic, err := core.Bootstrap(cfg)  // 15步初始化
ic.Server.Start()                // 启动 HTTP
sig := <-sigChan                 // 等待信号
// 优雅关闭...
```

## 配置加载 — 原子替换模式

`config.Load()` + `config.Store()` 构成原子替换模式：

```
config.Load(path)
  ├─ os.ReadFile → TOML 解析 → 设置默认值
  ├─ 环境变量覆盖 (ASIKA_GITHUB_TOKEN 等)
  ├─ validate() 校验
  ├─ crypto.DecryptTokensInConfig() 解密令牌
  ├─ config.Store(cfg)          ← atomic.Value 原子存储
  └─ config.ConfigPath = path
```

`config.Current()` 通过 `atomic.Value.Load()` 返回当前配置指针，保证并发安全。

`SaveToFile()` 使用 `临时文件 + os.Rename` 的原子写入模式：先写入 `path.tmp`，成功后再重命名覆盖原文件。

## core.Bootstrap 完整 15 步初始化序列

来源：`daemon/server/core/bootstrap.go`

```
Bootstrap(cfg)
 1. InitWithRetry(cfg, 5)      — 数据库初始化，锁冲突时最多重试 5 次
 2. runtime.GOMAXPROCS(procs)   — CPU 线程控制
 3. db.RunMigrations()          — 数据库迁移
 4. auth.Init(JWTSecret, expiry) — JWT 认证模块初始化
 5. auth.InitFingerprint()      — 指纹认证初始化 (条件：fingerprint_enabled)
 6. 创建 Platform Clients       — GitHub/GitLab/Gitea/Forgejo/Codeberg/Bitbucket/Gerrit
 7. events.Init()               — 事件总线初始化
 8. platforms.CheckMergeMethods — 验证合并方法
 9. 数据迁移和同步               — MigrateRepoGroupNames + MigratePRStates + SyncPRStates
10. StartWorkers()              — 启动所有后台 Worker
11. 注册热重载回调              — WorkerPool 和 Procs 的动态更新
12. InitNotifiers()             — 通知系统初始化
13. SetupConfigReload()         — SIGHUP 信号监听
14. 启动 Bot                    — Telegram/Feishu/Discord/Slack
15. server.NewServer(cfg,clients) — 创建 HTTP 服务器
```

## 后台 Worker 完整列表

来源：`daemon/server/core/workers.go` + `PROJECT.md`

| Worker | 间隔 | 功能 | 代码位置 |
|--------|------|------|----------|
| **Queue Checker** | 30s | 检查组队项合并就绪状态（审批/CI/冲突），跳过未到调度时间的项 | workers.go:46-58 |
| **Spam Detector** | `cfg.Spam.TimeWindow/2` | 扫描垃圾 PR（基于作者频率和标题关键词） | workers.go:62-80 |
| **Spam Auto-Clean** | `cfg.Spam.AutoCleanInterval`（默认 24h） | 清理垃圾关键词和重置作者触发，持久化到配置文件 | workers.go:83-102 |
| **Poller** | 按配置间隔 | 轮询模式获取 PR（初始立即轮询一次），支持强制轮询回退 | workers.go:105-110 |
| **Event Consumer** | 事件驱动 | 从事件总线分发事件到工作池 | workers.go:113-115 |
| **Webhook Retry Worker** | 指数退避 | 重试失败的 webhook 交付，使用 delivery ID 去重 | workers.go:118（StartWebhookRetryWorker） |
| **Stale Checker** | `cfg.Stale.CheckInterval`（默认 6h） | 扫描并处理过期 PR | workers.go:120-124, 188-203 |
| **Webhook Health Checker** | `cfg.Events.HealthCheckInterval`（默认 2m） | 检查各仓库组/平台的 webhook 健康状态，超时 5m 自动启用强制轮询 | workers.go:127, 205-252 |
| **Serial Validation Worker** | 队列驱动 | 串行验证状态机：rebase → 重新验证 CI → 标记可合并 | workers.go:130-132 |
| **Escalation Worker** | 1h | 扫描开放 PR，计算优先级，按层级发送通知（reviewer → team → tech_lead） | workers.go:135-136 |
| **Feed Subscriber** | 事件驱动 | 订阅事件总线，将 PR 事件写入内存环形缓冲区用于 RSS 生成 | workers.go:139-140 |
| **黑名单 & 指纹清理** | 1h | 清理过期 JWT 黑名单项和过期指纹令牌 | workers.go:144-152 |

## CPU 线程控制

来源：`PROJECT.md:306-315` + `bootstrap.go:64-72`

配置项 `[server] min_procs` 和 `max_procs` 控制 `runtime.GOMAXPROCS`：

- `min_procs`（默认 0）：OS 线程下限，0 = Go 默认值（1）
- `max_procs`（默认 0）：OS 线程上限，0 = NumCPU
- 校验规则：两者非零时需满足 `max_procs >= min_procs`
- 有效值公式：`max(max_procs, min_procs)`，两者均为 0 时使用 NumCPU
- 应用时机：启动时 `Bootstrap()` + 运行时通过 `PUT /api/v1/config` 热重载

```go
procs := runtime.NumCPU()
if cfg.Server.MaxProcs > 0 {
    procs = cfg.Server.MaxProcs
}
if cfg.Server.MinProcs > 0 && procs < cfg.Server.MinProcs {
    procs = cfg.Server.MinProcs
}
runtime.GOMAXPROCS(procs)
```

运行时重载通过 `handlers.OnProcsReload` 回调实现，`PUT /api/v1/config` 触发重算并重新设置。

## 配置加密

来源：`common/crypto/crypto.go`

使用 **AES-256-GCM** 加密存储在配置文件中的平台令牌：

- **主密钥**：通过环境变量 `ASIKA_MASTER_KEY` 提供
- **密钥派生**：`SHA-256(key)` → 32 字节 AES 密钥
- **加密格式**：`enc:<base64(nonce + ciphertext)>`
- **Nonce**：12 字节随机数，每次加密重新生成
- **加密粒度**：仅加密 Token 字段（GitHub/GitLab/Gitea/Forgejo/Codeberg/Bitbucket）
- **调用时机**：`config.Load()` 时解密，`SaveToFile()` 时加密
- **未配置时**：记录警告 "encryption not enabled"，令牌明文存储

```go
// 加密流程
block, _ := aes.NewCipher(masterKey)
gcm, _ := cipher.NewGCM(block)
nonce := random(12)
ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
return "enc:" + base64(ciphertext)
```

## 热重载

来源：`daemon/server/core/reload.go`

两种触发方式：

### SIGHUP 信号

`SetupConfigReload()` 在 goroutine 中监听 `syscall.SIGHUP`：

```go
signal.Notify(sigChan, syscall.SIGHUP)
for range sigChan {
    cfg, err := config.Load(config.ConfigPath)
    config.Store(cfg)
}
```

### API 触发

`ReloadConfigAfterUpdate()` 在 `PUT /api/v1/config` 处理中被调用：

1. `config.Load(config.ConfigPath)` 重新读取磁盘
2. `config.Store(loadedCfg)` 原子替换
3. `InitNotifiers(loadedCfg, clients)` 重新初始化通知器

## 配置版本管理

来源：`common/config/config.go:543-642`

每次配置更新自动创建版本快照：

- **版本号**：自增整数，存储在数据库 `__config_version__` 键中
- **快照存储**：序列化为 JSON 存入 `config_history` bucket
- **清理策略**：最多保留 20 个快照（`pruneConfigSnapshots(20)`）
- **回滚**：`RollbackConfig(version)` 从快照恢复配置并写到文件
- **配置历史 API**：`GET /api/v1/config/history` 查看所有版本
- **自动回滚（60s 健康检查）**：通过 `SetHealth` 标记健康状态，若配置更新后健康检查失败（health=0），可触发回滚

```go
func SaveConfigSnapshot() error {
    cfg := Current()
    data, _ := json.Marshal(cfg)
    v := incrementConfigVersion()
    db.PutConfigSnapshot(v, data)
    pruneConfigSnapshots(20)
}
```

## 优雅关闭

来源：`cmd/asikad/main.go:83-161`

```
收到 SIGINT/SIGTERM
  → SetHealth(false)            ← 标记不健康，LB 停止引流
  → 并行停止所有子系统：
     1. QueueMgr.Stop()
     2. SpamDetector.Stop()
     3. EventConsumer.Stop()
     4. Poller.Stop()
     5. TgBot.Stop()
     6. FsBot.Stop()
     7. DiscordBot.Stop()
     8. Server.Stop()           ← http.Server.Shutdown()
     9. db.Close()              ← 关闭数据库
  → 等待 30s (默认) 或上下文超时
  → os.Exit(0)
```

`defaultShutdownTimeout = 30s`，可通过 `-shutdown-timeout` 标志自定义。若超时仍有关闭中的子系统，强制退出。
