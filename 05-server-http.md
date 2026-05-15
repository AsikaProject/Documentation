# HTTP 服务器与中间件

## Gin 框架

Asika 使用 [Gin](https://github.com/gin-gonic/gin) 作为 HTTP 框架。关键实现：

- `gin.New()` 创建引擎（非默认，手动挂载所有中间件）
- `gin.SetMode(gin.ReleaseMode)` 模式切换（由 `cfg.Server.Mode` 控制）
- 模板引擎：`ParseFS` + `FuncMap`（`t` 国际化函数、`currentLang`）
- `Server` 结构体封装 `*gin.Engine`、`*http.Server` 和配置

## 完整中间件链

来源：`daemon/server/server.go:101-118`（`setupMiddleware()`）

9 个中间件按如下顺序注册（与 PROJECT.md 完全一致）：

```go
func (s *Server) setupMiddleware() {
    s.engine.Use(initCheckMiddleware())     // 1. 初始化检查
    s.engine.Use(LocaleMiddleware())        // 2. 语言检测
    s.engine.Use(Logger())                  // 3. 请求日志
    s.engine.Use(gin.Recovery())            // 4. 恐慌恢复
    s.engine.Use(metricsMiddleware())       // 5. 指标记录
    if s.cfg != nil {
        s.engine.Use(CORS(s.cfg.Server.CORSOrigins))  // 6. CORS
        if s.cfg.Server.RateLimitEnabled {
            s.engine.Use(RateLimit(...))    // 7. 速率限制
        }
    }
    s.engine.Use(AuthMiddleware())          // 8. 认证
    if s.cfg != nil && s.cfg.Auth.FingerprintEnabled {
        s.engine.Use(FingerprintMiddleware())           // 9. 指纹
        s.engine.Use(fingerprintContextMiddleware())    // 9b. 指纹上下文标记
    }
}
```

### 请求流程 mermaid

```mermaid
graph LR
    A["客户端请求"] --> B["1. initCheckMiddleware"]
    B --> C["2. LocaleMiddleware"]
    C --> D["3. Logger"]
    D --> E["4. Recovery"]
    E --> F["5. MetricsMiddleware"]
    F --> G["6. CORS"]
    G --> H["7. RateLimit"]
    H --> I["8. AuthMiddleware"]
    I --> J["9. FingerprintMiddleware"]
    J --> K["路由处理"]
    K --> L["响应返回"]
```

### 中间件详解

#### 1. initCheckMiddleware（初始化检查）
来源：`server.go:67-99`

- 放行路径：`/api/v1/auth`、`/api/v1/wizard`、`/api/v1/feishu`、`/login`、`/wizard`、`/health`、`/metrics`
- 若 `config.Current() == nil`（未初始化）：
  - API 请求返回 `503 {"error":"server not initialized"}`
  - 非 API 请求重定向到 `/wizard`
- 已初始化则 `c.Next()`

#### 2. LocaleMiddleware（语言检测）
来源：`middleware.go:99-114`

- 优先检查 `asika_lang` cookie（用户偏好覆盖）
- 回退到 `Accept-Language` 请求头解析
- 调用 `i18n.SetLocale()` 设置全局语言

#### 3. Logger（请求日志）
来源：`middleware.go:22-40`

- 记录方法、路径、状态码、延迟、客户端 IP
- 使用 `slog.Info("request", ...)`

#### 4. Recovery（恐慌恢复）
Gin 内置 `gin.Recovery()`

#### 5. MetricsMiddleware（指标记录）
来源：`metrics.go:26-36`

- 原子计数器：`requestCount` +1，`activeRequests` +1
- 记录延迟累加到 `requestDuration`（微秒）
- 请求结束后 `activeRequests` -1
- 配合 `GET /metrics` 暴露 Prometheus 格式指标

#### 6. CORS（跨域资源共享）
来源：`cors.go:9-45`

- 允许通配符 `*` 或特定源列表
- 设置头：`Access-Control-Allow-Origin`、`Allow-Methods`、`Allow-Headers`、`Max-Age=86400`
- `OPTIONS` 预检请求返回 204 并中止
- 未匹配的 Origin 直接 `c.Next()`（不拦截）

#### 7. RateLimit（速率限制）
来源：`ratelimit.go:49-61`

- 令牌桶算法：`rate.Limit`（RPS）+ `burst`
- 以客户端 IP 为键，`sync.Map` 存储
- 每 1 分钟清理超过 3 分钟未活动的 IP
- 超限返回 `429 {"error":"rate limit exceeded"}`
- 可选：由 `cfg.Server.RateLimitEnabled` 控制

#### 8. AuthMiddleware（认证）
来源：`middleware.go:43-97`

- 放行路径：`/api/v1/auth`、`/api/v1/wizard`、`/login`、`/wizard`、`/health`
- **JWT 认证**：从 `Authorization: Bearer <token>` 或 `asika_token` cookie 提取
- **API Key 认证**：从 `X-API-Key` 头提取
- 两种认证均通过后设置 `username`、`role` 等上下文
- 未认证：API 返回 401，非 API 重定向到 `/login`

#### 9. FingerprintMiddleware（指纹认证）
来源：`middleware.go:579-603`

- 可选中间件：仅 `fingerprint_enabled=true` 时注册
- 从 `X-Fingerprint-Token` 头或 `Authorization: Fingerprint <token>` 提取
- 无令牌时跳过（不阻断请求）
- 验证成功后设置 `fingerprint_user` 和 `fingerprint_verified` 上下文

## 路由特定中间件

来源：`daemon/server/middleware.go:116-554` + `routes.go`

所有路由特定中间件均在 Gin 路由组上按需组合：

| 中间件 | 作用 | 逻辑 | 用于 |
|--------|------|------|------|
| `RequireAuth()` | 要求已认证 | 检查 `username` 上下文是否存在 | 所有保护路由 |
| `SSRAuthRequired()` | 服务端渲染认证 | 未认证时重定向 `/login` | SSR 页面路由 |
| `RequireRole(role)` | 角色层级检查 | `HasPermission(userRole, required)`：admin > operator > viewer | admin 专属 API |
| `RequireAnyRole(roles...)` | 多角色任选其一 | 遍历 roles，任一满足即通过 | PR/Queue 列表 |
| `RequirePermission(field)` | 细粒度权限检查 | 支持 JWT 用户/API Key/临时令牌的权限映射 | approve/merge/close 等 |
| `RequireRepoGroupAccess()` | 仓库组访问控制 | 非 admin 检查 `AllowedRepoGroups`，支持 API Key | PR/Queue 路由 |
| `RequireRepoAccess()` | 仓库级访问控制 | 从 PR 记录解析 `owner/repo`，检查 `AllowedRepos` | PR 详情 |
| `RequireSpaceAccess()` | 团队空间访问控制 | 检查用户是否属于拥有该仓库组的 TeamSpace | PR 路由 |

### 组合示例

```go
// routes.go:72-75 — PR 路由的中等件链
prs.Use(RequireAnyRole("viewer", "operator", "admin"))   // 角色门禁
prs.Use(RequireRepoGroupAccess())                          // 仓库组隔离
prs.Use(RequireSpaceAccess())                              // 空间访问
// PR 操作
prsApprove.Use(RequirePermission("approve"))               // 操作权限
prsMerge.Use(RequirePermission("merge"))
```

## Rate Limiting — 令牌桶算法

来源：`daemon/server/ratelimit.go`

```go
type visitor struct {
    limiter  *rate.Limiter
    lastSeen time.Time
}
var visitors sync.Map
```

- **算法**：`golang.org/x/time/rate` 标准令牌桶
- **键**：`c.ClientIP()` 字符串
- **存储**：`sync.Map`（并发安全，无需锁）
- **清理**：`cleanupVisitors()` 每分钟遍历，删除 `lastSeen > 3min` 的条目
- **默认**：RateLimitRPS=10，RateLimitBurst=20（`config.go:52-53`）

## CORS — 通配符或特定源

来源：`daemon/server/cors.go`

- `allowedOrigins` 包含 `"*"` 时允许所有源
- 特定源列表时精确匹配 Origin 头
- 未匹配的 Origin 不设置 CORS 头（不阻断，由浏览器处理）
- OPTIONS 请求直接返回 204

## Metrics — Prometheus 风格

来源：`daemon/server/metrics.go`

`GET /metrics` 返回 Prometheus 文本格式（`text/plain; version=0.0.4`）：

```
# HELP asika_requests_total Total number of HTTP requests.
# TYPE asika_requests_total counter
asika_requests_total 1234

# HELP asika_active_requests Current number of active HTTP requests.
# TYPE asika_active_requests gauge
asika_active_requests 3

# HELP asika_up Health status of the server (1 = healthy, 0 = unhealthy).
# TYPE asika_up gauge
asika_up 1

# HELP asika_goroutines Current number of goroutines.
# TYPE asika_goroutines gauge
asika_goroutines 42

# HELP asika_memory_alloc_bytes Currently allocated memory in bytes.
# TYPE asika_memory_alloc_bytes gauge
asika_memory_alloc_bytes 8388608

# HELP asika_gc_runs_total Total number of GC runs.
# TYPE asika_gc_runs_total counter
asika_gc_runs_total 15
```

- `activeRequests` 通过 `atomic.Int64` 跟踪并发请求
- `healthStatus` 通过 `SetHealth(bool)` 控制，关闭时标记 0
- `LogMetrics()` 按可配置间隔周期性日志输出指标

## SSE 事件流

来源：`routes.go:216`

```go
protected.GET("/events", handlers.StreamEvents)
```

实时推送 PR 事件（批准、合并、关闭等），用于 WebUI 的实时更新。

## 服务器配置

来源：`server.go:128-170` + `config.go:45-57`

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `server.listen` | `:8080` | 监听地址 |
| `server.mode` | `release` | Gin 模式（`release`/`debug`/`test`） |
| `server.read_timeout_seconds` | 30 | HTTP 读取超时 |
| `server.write_timeout_seconds` | 30 | HTTP 写入超时 |
| `server.shutdown_timeout_seconds` | 30 | 优雅关闭超时 |
| `server.rate_limit_enabled` | true | 启用速率限制 |
| `server.rate_limit_rps` | 10 | 每秒请求数 |
| `server.rate_limit_burst` | 20 | 突发大小 |
| `server.cors_origins` | `[]` | CORS 允许源（`["*"]` 允许所有） |
| `server.enable_pprof` | false | 启用 pprof 调试端点 |
| `server.min_procs` | 0 | GOMAXPROCS 下限 |
| `server.max_procs` | 0 | GOMAXPROCS 上限 |
