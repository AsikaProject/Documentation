# HTTP 服务器与中间件

## Gin 框架概述

Asika 使用 [Gin](https://github.com/gin-gonic/gin) 作为 HTTP 框架。Gin 是一个高性能的 Go HTTP 框架，基于 `net/http` 构建，提供了路由分组、中间件链、请求绑定验证、模板渲染等核心能力。

### 引擎创建与模式设置

```go
// daemon/server/server.go:40-65
func NewServer(cfg *models.Config, clients map[platforms.PlatformType]platforms.PlatformClient) *Server {
    if cfg != nil && cfg.Server.Mode == "release" {
        gin.SetMode(gin.ReleaseMode)                    // 生产模式
    }
    engine := gin.New()                                  // 裸引擎，不含默认中间件
    // ...
    s.setupMiddleware()                                  // 手动挂载所有中间件
    s.setupRoutes()                                      // 注册路由
}
```

关键设计决策：
- 使用 `gin.New()` 而非 `gin.Default()`：Gin 默认包含 Logger 和 Recovery 中间件，但 Asika 需要完全控制中间件顺序和实现，因此从头构建
- 模式切换由 `cfg.Server.Mode` 控制：`release`、`debug`、`test` 三种模式影响 Gin 的日志输出和行为
- `Server` 结构体封装引擎、HTTP 服务器、配置和平台客户端

### 模板渲染

```go
t, err := template.New("").
    Funcs(template.FuncMap{
        "t":           tFunc,           // 国际化翻译函数
        "currentLang": currentLangFunc, // 当前语言获取函数
    }).
    ParseFS(templates.FS, "*.html")     // 从嵌入文件系统解析模板
engine.SetHTMLTemplate(t)
```

模板引擎特性：
- 使用 `embed.FS` 嵌入所有 HTML 模板
- 通过 `template.FuncMap` 注册两个自定义函数：
  - `t(key, args...)`：调用 `i18n.T()` 实现多语言翻译
  - `currentLang()`：返回当前语言代码
- 所有 SSR 页面（dashboard、pr_list、config 等）均通过此模板引擎渲染

### 服务器启动与优雅关闭

```go
// daemon/server/server.go:128-170
func (s *Server) Start() error {
    s.httpSrv = &http.Server{
        Addr:         addr,            // 默认 :8080
        Handler:      s.engine,        // Gin 引擎作为处理器
        ReadTimeout:  readTimeout,     // 默认 30s
        WriteTimeout: writeTimeout,    // 默认 30s
    }
    return s.httpSrv.ListenAndServe()
}

func (s *Server) Stop() error {
    ctx, cancel := context.WithTimeout(context.Background(), timeout) // 默认 30s 关闭超时
    defer cancel()
    return s.httpSrv.Shutdown(ctx)     // 优雅关闭：等待活跃请求完成
}
```

### Server 结构体

```go
type Server struct {
    engine  *gin.Engine                              // Gin 引擎
    httpSrv *http.Server                             // 底层 HTTP 服务器
    cfg     *models.Config                           // 全局配置
    clients map[platforms.PlatformType]platforms.PlatformClient  // 多平台客户端
}
```

四个字段对应服务器运行的四个核心要素：请求路由引擎、网络服务器实例、运行时配置和外部平台连接。

---

## 完整中间件链

来源：`daemon/server/server.go:101-118`（`setupMiddleware()`）

9 个中间件按严格的注册顺序依次执行，每个请求都会经过这条完整的处理链。中间件在 `gin.New()` 创建的裸引擎上通过 `s.engine.Use()` 注册，顺序决定了请求处理的先后次序。

### 中间件链总览

```mermaid
graph TD
    Client["客户端请求"] --> M1["1. initCheckMiddleware<br/>初始化检查"]
    M1 --> M2["2. LocaleMiddleware<br/>语言检测"]
    M2 --> M3["3. Logger<br/>请求日志"]
    M3 --> M4["4. Recovery<br/>Panic 恢复"]
    M4 --> M5["5. MetricsMiddleware<br/>指标记录"]
    M5 --> M6["6. CORS<br/>跨域"]
    M6 --> M7{"RateLimitEnabled?"}
    M7 -- "是" --> M7a["7. RateLimit<br/>令牌桶限流"]
    M7 -- "否" --> M8
    M7a --> M8["8. AuthMiddleware<br/>JWT / API Key 认证"]
    M8 --> M9{"FingerprintEnabled?"}
    M9 -- "是" --> M9a["9. FingerprintMiddleware<br/>HMAC 指纹验证"]
    M9 -- "否" --> Route
    M9a --> Route["路由处理 + 路由特定中间件"]
    Route --> Response["响应返回"]
```

### 9 个中间件各自详解

---

#### 1. initCheckMiddleware — 初始化守卫

来源：`daemon/server/server.go:67-99`

```mermaid
flowchart TD
    A["请求到达"] --> B{"路径匹配跳过列表?"}
    B -- "是" --> C["c.Next()<br/>放行"]
    B -- "否" --> D{"config.Current() == nil?"}
    D -- "否" --> C
    D -- "是" --> E{"路径以 /api/ 开头?"}
    E -- "是" --> F["返回 503 JSON<br/>{error: server not initialized}"]
    E -- "否" --> G["302 重定向 /wizard"]
    F --> H["c.Abort()<br/>终止链"]
    G --> H
```

跳过路径白名单：
- `/api/v1/auth/*` — 登录/登出必须在未初始化时可用
- `/api/v1/wizard/*` — 配置向导必须在未初始化时运行
- `/api/v1/feishu/*` — 飞书事件回调需要独立处理
- `/login` — 登录页面
- `/wizard` — 向导页面
- `/health` — 健康检查（监控系统独立于应用状态）
- `/metrics` — 指标暴露（Prometheus 抓取独立于应用状态）

放行后的处理：
- `config.Current() == nil` 意味着服务器未通过 wizard 完成初始配置
- API 路径返回 503 状态码，便于负载均衡器识别并移除后端
- 非 API 路径（浏览器页面）重定向到 `/wizard`，引导用户完成初始设置

---

#### 2. LocaleMiddleware — 语言偏好检测

来源：`daemon/server/middleware.go:101-114`

```mermaid
flowchart TD
    A["请求到达"] --> B{"Cookie asika_lang 存在?"}
    B -- "是" --> C["i18n.SetLocale(lang)"]
    C --> D["c.Next()"]
    B -- "否" --> E["解析 Accept-Language 头"]
    E --> F["i18n.ParseAcceptLanguage"]
    F --> G["i18n.SetLocale(locale)"]
    G --> D
```

检测优先级：
1. **Cookie `asika_lang`**（最高优先级）：用户通过 `POST /api/v1/locale` 设置的偏好。`SetLocale` 处理器将语言写入 cookie（有效期 365 天），此后所有请求都会携带此 cookie
2. **`Accept-Language` 请求头**（回退）：浏览器自动发送的客户端语言偏好。通过 `i18n.ParseAcceptLanguage()` 解析并匹配系统支持的语言

实现要点：
- Cookie 检测：`c.Cookie("asika_lang")` — 使用 Gin 的 Cookie 解析
- 全局状态：`i18n.SetLocale()` 设置包级全局变量，在模板渲染时通过 `currentLang` 函数使用
- 每次请求都会重新设置，因此是请求级别的语言隔离（虽然不是 goroutine-safe 的全局变量，但 Asika 设计上每个请求依次处理语言切换，适合小型部署场景）

---

#### 3. Logger — 结构化请求日志

来源：`daemon/server/middleware.go:22-40`

```mermaid
flowchart TD
    A["请求到达"] --> B["记录 start = time.Now()"]
    B --> C["c.Next()<br/>执行后续中间件和路由"]
    C --> D["计算 latency = time.Since(start)"]
    D --> E["slog.Info('request',<br/>method, path, status,<br/>latency, ip)"]
    E --> F["响应返回"]
```

日志字段：

| 字段 | 来源 | 示例 |
|------|------|------|
| `method` | `c.Request.Method` | `POST` |
| `path` | `c.Request.URL.Path` | `/api/v1/repos/main/prs` |
| `status` | `c.Writer.Status()` | `200` |
| `latency` | `time.Since(start)` | `15ms` |
| `ip` | `c.ClientIP()` | `10.0.0.1` |

使用 Go 1.21+ 标准库 `log/slog` 实现结构化日志。对比 Gin 默认 Logger 的优势：
- 使用 `slog` 而非 Gin 的 `fmt.Fprintf`，输出格式统一
- 日志级别统一为 `Info`，便于集中采集
- 不记录请求体和响应体，避免敏感信息泄露

---

#### 4. Recovery — Panic 恢复

来源：Gin 内置 `gin.Recovery()`

Gin 的 Recovery 中间件捕获请求处理过程中发生的 panic（运行时恐慌），返回 500 状态码，避免整个进程崩溃。它会在日志中输出堆栈跟踪，便于调试。

```go
s.engine.Use(gin.Recovery())  // 使用 Gin 默认的 Recovery 实现
```

---

#### 5. MetricsMiddleware — 请求指标计数

来源：`daemon/server/metrics.go:26-36`

```mermaid
flowchart TD
    A["请求到达"] --> B["requestCount.Add(1)"]
    B --> C["activeRequests.Add(1)"]
    C --> D["start = time.Now()"]
    D --> E["c.Next()<br/>执行后续中间件和路由"]
    E --> F["duration = time.Since(start)"]
    F --> G["requestDuration.Add<br/>(duration 微秒)"]
    G --> H["activeRequests.Add(-1)"]
    H --> I["响应返回"]
```

使用 `sync/atomic` 包中的 `atomic.Int64` 实现无锁并发计数。每次请求递增加法，请求结束时递减 `activeRequests`。总请求数和总延迟在 `GET /metrics` 端点以 Prometheus 文本格式暴露。

三个核心指标：
- `requestCount` — 总请求数（单调递增计数器）
- `activeRequests` — 当前活跃请求数（仪表盘类型，增减交替）
- `requestDuration` — 请求延迟总和（微秒，与 requestCount 配合计算平均值）

---

#### 6. CORS — 跨域资源共享

来源：`daemon/server/cors.go:8-44`

```mermaid
flowchart TD
    A["请求到达"] --> B{"Origin 头为空?"}
    B -- "是" --> C["c.Next()<br/>放行"]
    B -- "否" --> D{"allowAll == true<br/>(配置为 ['*'])?"}
    D -- "是" --> E["设置 Access-Control-Allow-Origin: *"]
    D -- "否" --> F{"Origin 在 origins<br/>白名单中?"}
    F -- "是" --> G["设置 Access-Control-Allow-Origin: origin"]
    F -- "否" --> C
    E --> H["设置 Allow-Methods<br/>Allow-Headers<br/>Max-Age=86400"]
    G --> H
    H --> I{"Method == OPTIONS?"}
    I -- "是" --> J["AbortWithStatus(204)"]
    I -- "否" --> C
```

CORS 响应头设置：

| 响应头 | 值 | 说明 |
|--------|-----|------|
| `Access-Control-Allow-Origin` | `*` 或匹配的 origin | 允许的源 |
| `Access-Control-Allow-Methods` | `GET, POST, PUT, DELETE, OPTIONS` | 允许的 HTTP 方法 |
| `Access-Control-Allow-Headers` | `Content-Type, Authorization` | 允许的自定义头 |
| `Access-Control-Max-Age` | `86400` | 预检结果缓存 24 小时 |

关键行为：
- `allowedOrigins = ["*"]` 时启用通配符模式（不验证具体 origin）
- 特定源列表时精确匹配 `Origin` 请求头
- 未匹配的 Origin 不设置任何 CORS 头（不阻断请求，但浏览器会拒绝跨域读取）
- `OPTIONS` 预检请求直接返回 204 No Content 并中止链

---

#### 7. RateLimit — 每 IP 令牌桶限流

来源：`daemon/server/ratelimit.go:48-60`

```mermaid
flowchart TD
    A["请求到达"] --> B["ip = c.ClientIP()"]
    B --> C{"sync.Map 中查找 ip"}
    C -- "未找到" --> D["创建新 rate.NewLimiter(r, b)"]
    D --> E["存入 sync.Map"]
    C -- "已存在" --> F["更新 lastSeen"]
    E --> G{"limiter.Allow()?"}
    F --> G
    G -- "是（有令牌）" --> H["c.Next()<br/>放行"]
    G -- "否（已耗尽）" --> I["返回 429 JSON<br/>{error: rate limit exceeded}"]
    I --> J["c.Abort()"]
```

令牌桶数据结构：

```go
type visitor struct {
    limiter  *rate.Limiter  // 每个 IP 独立的令牌桶
    lastSeen time.Time      // 最近活跃时间，用于清理
}

var visitors sync.Map      // 并发安全，无需外部锁
```

`sync.Map` 的优势：
- 读多写少的场景下性能优于 `map + sync.RWMutex`
- 自动处理并发访问，无需显式加锁
- 使用 `Load`、`Store`、`Range`、`Delete` 方法操作

周期性清理：

```go
func cleanupVisitors(interval time.Duration) {
    go func() {
        ticker := time.NewTicker(interval)  // 每分钟触发
        for range ticker.C {
            visitors.Range(func(key, value interface{}) bool {
                v := value.(*visitor)
                if time.Since(v.lastSeen) > 3*time.Minute {
                    visitors.Delete(key)     // 删除超过 3 分钟未活跃的 IP
                }
                return true                  // 继续遍历
            })
        }
    }()
}
```

清理机制使用独立的 goroutine，以 1 分钟为间隔遍历整个 `sync.Map`，清除 `lastSeen` 超过 3 分钟的条目。这防止了 `sync.Map` 无限增长（在 NAT 环境下同一个公网 IP 可能代表多个用户）。

配置项（由 `cfg.Server` 控制）：

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `rate_limit_enabled` | `true` | 是否启用限流中间件 |
| `rate_limit_rps` | `10` | 每秒允许的请求数（令牌桶填充速率） |
| `rate_limit_burst` | `20` | 令牌桶容量（突发请求数） |

---

#### 8. AuthMiddleware — 认证

来源：`daemon/server/middleware.go:43-97`

```mermaid
flowchart TD
    A["请求到达"] --> B{"路径在跳过列表?"}
    B -- "是" --> C["c.Next()<br/>放行"]
    B -- "否" --> D{"token != ''?<br/>(JWT)"}
    D -- "是" --> E["auth.ValidateJWT(token)"]
    E -- "成功" --> F["设置 username, role, claims"]
    F --> C
    E -- "失败" --> G
    D -- "否" --> G{"apiKey != ''?<br/>(X-API-Key)"}
    G -- "是" --> H["ValidateAPIKey(apiKey)"]
    H -- "有效" --> I["设置 username (apikey:name),<br/>role, api_key_id,<br/>allowed_repo_groups, allowed_repos"]
    I --> C
    H -- "无效" --> J
    G -- "否" --> J{"以 /api/ 开头?"}
    J -- "是" --> K["返回 401 JSON<br/>{error: missing or invalid token}"]
    J -- "否" --> L["302 重定向 /login"]
    K --> M["c.Abort()"]
    L --> M
```

JWT 令牌提取逻辑（`extractToken`，`middleware.go:556-569`）：

```mermaid
flowchart LR
    A["请求"] --> B{"Authorization: Bearer<br/>头存在?"}
    B -- "是" --> C["提取 token"]
    B -- "否" --> D{"asika_token<br/>Cookie 存在?"}
    D -- "是" --> E["提取 token"]
    D -- "否" --> F["返回空字符串"]
```

API Key 提取逻辑（`extractAPIKey`，`middleware.go:571-574`）：

```
仅支持 X-API-Key 请求头，格式固定。
```

认证降级路径：
1. JWT 认证（Bearer Token 或 Cookie）— 用于浏览器会话
2. API Key 认证（X-API-Key 头）— 用于程序化访问
3. 两种均失败时：
   - API 请求返回 401 JSON
   - 非 API 请求（浏览器页面）重定向到 `/login`

重要：跳过列表包含 `/api/v1/auth/*`、`/api/v1/wizard/*`、`/login`、`/wizard`、`/health`，确保登录页面和向导页面在未认证时可用。

---

#### 9. FingerprintMiddleware — 可选 HMAC 指纹验证

来源：`daemon/server/middleware.go:579-619`

```mermaid
flowchart TD
    A["请求到达"] --> B{"fingerprint_enabled<br/>上下文为 true?"}
    B -- "否" --> C["c.Next()<br/>放行（空操作）"]
    B -- "是" --> D{"提取 fingerprint<br/>令牌成功?"}
    D -- "否" --> C
    D -- "是" --> E["auth.VerifyFingerprintToken<br/>(token)"]
    E -- "成功" --> F["设置 fingerprint_user<br/>fingerprint_verified"]
    F --> C
    E -- "失败" --> G["slog.Warn<br/>记录验证失败"]
    G --> C
```

令牌提取（`extractFingerprintToken`，`middleware.go:605-619`）：
- 优先从 `X-Fingerprint-Token` 请求头获取
- 其次从 `Authorization: Fingerprint <token>` 获取
- 未找到令牌时直接跳过（不阻断请求）

设计要点：
- **可选中间件**：仅在 `cfg.Auth.FingerprintEnabled == true` 时注册
- **不阻断请求**：无令牌或验证失败都放行，仅设置上下文标记
- **辅助中间件**：`fingerprintContextMiddleware()` 在验证前设置 `fingerprint_enabled` 标志，供验证中间件使用

```go
func fingerprintContextMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        c.Set("fingerprint_enabled", true)
        c.Next()
    }
}
```

### setupMiddleware 完整代码

```go
func (s *Server) setupMiddleware() {
    s.engine.Use(initCheckMiddleware())     // 1. 初始化守卫
    s.engine.Use(LocaleMiddleware())        // 2. 语言检测
    s.engine.Use(Logger())                  // 3. 请求日志
    s.engine.Use(gin.Recovery())            // 4. Panic 恢复
    s.engine.Use(metricsMiddleware())       // 5. 指标计数
    if s.cfg != nil {
        s.engine.Use(CORS(s.cfg.Server.CORSOrigins))  // 6. CORS
        if s.cfg.Server.RateLimitEnabled {
            s.engine.Use(RateLimit(          // 7. 速率限制
                rate.Limit(s.cfg.Server.RateLimitRPS),
                s.cfg.Server.RateLimitBurst,
            ))
        }
    }
    s.engine.Use(AuthMiddleware())          // 8. 认证
    if s.cfg != nil && s.cfg.Auth.FingerprintEnabled {
        s.engine.Use(FingerprintMiddleware())       // 9a. 指纹验证
        s.engine.Use(fingerprintContextMiddleware()) // 9b. 指纹上下文标记
    }
}
```

---

## 路由特定中间件

来源：`daemon/server/middleware.go:116-554`

这些中间件不在全局链中注册，而是在特定路由组上按需组合使用。每个中间件针对不同的访问控制场景。

### 中间件执行流程

```mermaid
graph TD
    subgraph "全局中间件链"
        Init["initCheck"] --> Locale["Locale"] --> Logger["Logger"] --> Recovery["Recovery"] --> Metrics["Metrics"] --> CORS["CORS"] --> RateLimit["RateLimit"]
    end
    subgraph "路由组级别"
        RateLimit --> Auth["AuthMiddleware"]
        Auth --> Route["路由分发"]
    end
    subgraph "路由特定（按需）"
        Route --> RoleCheck["RequireRole / RequireAnyRole"]
        RoleCheck --> ResourceCheck["RequireRepoGroupAccess<br/>RequireRepoAccess<br/>RequireSpaceAccess"]
        ResourceCheck --> PermissionCheck["RequirePermission"]
        PermissionCheck --> Handler["处理器"]
    end
```

### RequireAuth — 认证确认

来源：`middleware.go:117-127`

```go
func RequireAuth() gin.HandlerFunc {
    return func(c *gin.Context) {
        _, exists := c.Get("username")
        if !exists {
            c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": 401})
            c.Abort()
            return
        }
        c.Next()
    }
}
```

在 `AuthMiddleware` 已经通过后会设置 `username` 上下文。`RequireAuth` 作为二次确认：如果没有 `username`（AuthMiddleware 放行了路径但后续路由需要强制认证），返回 401。

用于 `protected := api.Group("")` + `protected.Use(RequireAuth())`，作为所有受保护 API 路由的入口守卫。

### SSRAuthRequired — 浏览器页面保护

来源：`middleware.go:130-140`

```mermaid
flowchart TD
    A["请求 SSR 页面"] --> B{"username 上下文存在<br/>且非空?"}
    B -- "是" --> C["c.Next()<br/>渲染 HTML 页面"]
    B -- "否" --> D["302 重定向 /login"]
    D --> E["c.Abort()"]
```

与 `RequireAuth` 的区别：
- `RequireAuth`：API 返回 401 JSON
- `SSRAuthRequired`：浏览器重定向到 `/login` 页面

用于所有 SSR 页面路由（/dashboard、/prs、/config 等）。

### RequireRole — 角色层级检查

来源：`middleware.go:142-159`

```mermaid
flowchart TD
    A["请求到达"] --> B{"role 上下文中存在?"}
    B -- "否" --> C["返回 401 JSON"]
    C --> D["c.Abort()"]
    B -- "是" --> E{"auth.HasPermission(userRole,<br/>required) 通过?"}
    E -- "是" --> F["c.Next()"]
    E -- "否" --> G["返回 403 JSON<br/>{error: 权限不够}"]
    G --> D
```

角色层次：`admin > operator > viewer`。`HasPermission` 检查逻辑：
- `admin` 拥有所有权限（通过所有角色检查）
- `operator` 只能满足 `operator` 或 `viewer` 的要求
- `viewer` 只能满足 `viewer` 的要求

用于场景：API 密钥管理（`RequireRole("admin")`）、用户管理（`RequireRole("admin")`）。

### RequireAnyRole — 多角色匹配

来源：`middleware.go:422-441`

```go
func RequireAnyRole(roles ...string) gin.HandlerFunc {
    return func(c *gin.Context) {
        userRole, exists := c.Get("role")
        if !exists {
            c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": 401})
            c.Abort()
            return
        }
        for _, r := range roles {
            if auth.HasPermission(userRole.(string), r) {
                c.Next()
                return
            }
        }
        c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "code": 403})
        c.Abort()
    }
}
```

遍历角色列表，任一匹配即通过。用于 PR 列表查询、队列查看、日志查看等基础操作路由。

### RequirePermission — 细粒度权限

来源：`middleware.go:446-554`

```mermaid
flowchart TD
    A["请求到达"] --> B{"role == admin?"}
    B -- "是" --> C["c.Next()<br/>admin 总是放行"]
    B -- "否" --> D{"请求来自 API Key?"}
    D -- "是" --> E["从 API Key 的 Permissions<br/>字段检查指定权限"]
    E -- "有权限" --> C
    E -- "无权限" --> F["返回 403"]
    D -- "否" --> G{"请求中有 JWT claims<br/>且是 temp-token?"}
    G -- "是" --> H["从 temp-token 的<br/>permissions 映射检查"]
    H -- "有权限" --> C
    H -- "无权限" --> F
    G -- "否" --> I["从 DB 加载 User 记录"]
    I --> J["检查 User.Permissions"]
    J -- "有权限" --> C
    J -- "无权限" --> F
    F --> K["c.Abort()"]
```

支持 7 种细粒度权限，映射到对应的 PR 操作：

| 权限字段 | PR 操作 | 使用路由 |
|----------|---------|----------|
| `approve` | 批准 PR、分配审查者 | `POST /:pr_id/approve`、`POST /:pr_id/assign` |
| `merge` | Rebase、Cherry-pick、定时合并、堆栈管理 | `POST /:pr_id/rebase`、堆栈 CRUD |
| `close` | 关闭 PR | `POST /:pr_id/close` |
| `reopen` | 重新打开 PR | `POST /:pr_id/reopen` |
| `spam` | 标记垃圾 | `POST /:pr_id/spam` |
| `manage_queue` | 队列操作 | `POST /queue/:repo_group/recheck` |
| `revert` | 回退 PR | `POST /:pr_id/revert` |

支持三种认证源的权限检查：
1. **JWT 用户**：从 bbolt 数据库加载 User 记录，检查 `User.Permissions` 结构体
2. **API Key**：直接从 `APIKey.Permissions` 字段读取，无需查 DB
3. **临时令牌（temp-token）**：从 JWT Claims 中的 `permissions` 映射读取，支持临时授权

### RequireRepoGroupAccess — 仓库组隔离

来源：`middleware.go:164-230`

```mermaid
flowchart TD
    A["请求到达"] --> B{"role == admin?"}
    B -- "是" --> C["c.Next()"]
    B -- "否" --> D{"repo_group URL 参数为空?"}
    D -- "是" --> C
    D -- "否" --> E{"API Key 认证?"}
    E -- "是" --> F{"API Key 的 AllowedRepoGroups<br/>包含 repo_group?"}
    F -- "是" --> C
    F -- "否" --> G["返回 403: 无权访问仓库组"]
    E -- "否" --> H["从 DB 加载 User"]
    H --> I{"User.AllowedRepoGroups 为空?"}
    I -- "是" --> C
    I -- "否" --> J{"用户列表包含<br/>repo_group?"}
    J -- "是" --> C
    J -- "否" --> G
    G --> K["c.Abort()"]
```

作用机制：
- admin 无条件放行（全局访问）
- 从 `c.Param("repo_group")` 获取 URL 中的仓库组名
- API Key 认证时检查 `key.AllowedRepoGroups` 列表
- JWT 认证时检查 `User.AllowedRepoGroups` 列表
- 两者列表为空时默认放行（不限访问）
- 列表非空时必须匹配才能访问

### RequireRepoAccess — 精确仓库访问

来源：`middleware.go:234-305`

比 `RequireRepoGroupAccess` 更细粒度。在仓库组访问控制之上，进一步限制到具体的 `owner/repo`。

```mermaid
flowchart TD
    A["请求到达"] --> B{"role == admin?"}
    B -- "是" --> C["c.Next()"]
    B -- "否" --> D["resolveRepoFromRequest(c)"]
    D --> E{"resolvedRepo 为空?"}
    E -- "是" --> C
    E -- "否" --> F{"API Key 认证?"}
    F -- "是" --> G{"AllowedRepos 包含<br/>resolvedRepo?"}
    G -- "是" --> C
    G -- "否" --> H["返回 403"]
    F -- "否" --> I{"User.AllowedRepos 为空?"}
    I -- "是" --> C
    I -- "否" --> J{"用户列表包含<br/>resolvedRepo?"}
    J -- "是" --> C
    J -- "否" --> H
    H --> K["c.Abort()"]
```

`resolveRepoFromRequest`（`middleware.go:308-350`）解析流程：

```mermaid
flowchart LR
    A["repo_group<br/>URL 参数"] --> B["从 config 获取<br/>RepoGroup 配置"]
    B --> C["获取平台类型"]
    C --> D["GetOwnerRepoFromGroup"]
    D --> E["返回 owner/repo"]
```

该函数从请求参数中提取 `repo_group` 和 `pr_id`，通过 bbolt 数据库查找 PR 记录，然后从配置中解析出对应平台的 owner 和 repo 名称。

### RequireSpaceAccess — 空间成员检查

来源：`middleware.go:356-419`

```mermaid
flowchart TD
    A["请求到达"] --> B{"role == admin?"}
    B -- "是" --> C["c.Next()"]
    B -- "否" --> D{"repo_group 为空?"}
    D -- "是" --> C
    D -- "否" --> E["从 config 获取<br/>RepoGroup 对象"]
    E --> F["遍历所有 TeamSpace"]
    F --> G{"RepoGroups 包含<br/>当前 repo_group?"}
    G -- "是" --> H["获取空间成员列表"]
    H --> I{"当前用户是成员?"}
    I -- "是" --> J["设置 space_name,<br/>space_role 上下文"]
    J --> C
    I -- "否" --> K["返回 403: 不属于空间"]
    G -- "否" --> F
    F -- "未匹配" --> C
    K --> L["c.Abort()"]
```

设计意图：
- TeamSpace 是一组用户的集合，每个空间拥有一个或多个 RepoGroup
- 此中间件确保用户不能访问不属于其团队的仓库组
- 检查过程涉及遍历所有空间，性能上适合空间数量较小的场景
- 成功时在上下文中设置 `space_name` 和 `space_role`，供后续处理使用

### 路由组合示例

以 PR 路由组为例，展示这些中间件如何组合使用：

```go
// routes.go:72-130
prs := protected.Group("/repos/:repo_group/prs")
prs.Use(RequireAnyRole("viewer", "operator", "admin")) // ① 角色门禁
prs.Use(RequireRepoGroupAccess())                        // ② 仓库组隔离
prs.Use(RequireSpaceAccess())                            // ③ 空间隔离
{
    prs.GET("", handlers.ListPRs)  // 基础操作：无权限要求
    
    // 批准操作子路由组
    prsApprove := prs.Group("")
    prsApprove.Use(RequirePermission("approve"))  // ④ 细粒度权限
    {
        prsApprove.POST("/:pr_id/approve", handlers.ApprovePR)
        prsApprove.POST("/batch/approve", handlers.BatchApprovePR)
    }
    
    // 关闭操作子路由组
    prsClose := prs.Group("")
    prsClose.Use(RequirePermission("close"))
    {
        prsClose.POST("/:pr_id/close", handlers.ClosePR)
        prsClose.POST("/batch/close", handlers.BatchClosePR)
    }
    
    // 合并操作子路由组
    prsMerge := prs.Group("")
    prsMerge.Use(RequirePermission("merge"))
    {
        prsMerge.POST("/:pr_id/rebase", handlers.RebaseSinglePR)
        prsMerge.POST("/:pr_id/cherry-pick", handlers.CherryPickSinglePR)
        prsMerge.POST("/:pr_id/schedule-merge", handlers.ScheduleMerge)
    }
}
```

请求通过 4 层检查：角色 → 仓库组 → 空间 → 操作权限。每层都在之前的全局认证（AuthMiddleware）基础上做更精细的控制。

---

## Rate Limiting — 令牌桶算法详解

来源：`daemon/server/ratelimit.go`

### 算法原理

令牌桶算法是一种流量整形算法。核心思想：
1. 一个固定容量的桶以固定速率填充令牌
2. 每个请求消耗一个令牌
3. 桶满时令牌溢出（不累积）
4. 桶空时请求被拒绝（限流）

### 数据结构

```go
type visitor struct {
    limiter  *rate.Limiter  // Go 标准库实现的令牌桶
    lastSeen time.Time      // 最近活跃时间
}

var visitors sync.Map       // 并发安全 map，键为 IP 地址字符串
```

`sync.Map` 适用于读多写少的场景，这里每个请求都需要读取（更新 `lastSeen`），新的 IP 需要写入，过期的需要删除。`sync.Map` 内部采用读写分离的设计，对不存在的键的写操作使用锁，对已存在键的读操作使用原子操作。

### 核心函数

```go
func getVisitor(ip string, r rate.Limit, b int) *rate.Limiter {
    v, exists := visitors.Load(ip)
    if !exists {
        limiter := rate.NewLimiter(r, b)  // 创建新令牌桶
        visitors.Store(ip, &visitor{limiter: limiter, lastSeen: time.Now()})
        return limiter
    }
    vv := v.(*visitor)
    vv.lastSeen = time.Now()  // 更新活跃时间
    return vv.limiter
}
```

### 清理机制

```go
func cleanupVisitors(interval time.Duration) {
    go func() {
        ticker := time.NewTicker(interval)  // 默认每 1 分钟触发
        defer ticker.Stop()
        for range ticker.C {
            visitors.Range(func(key, value interface{}) bool {
                v := value.(*visitor)
                if time.Since(v.lastSeen) > 3*time.Minute {
                    visitors.Delete(key)     // 清理超过 3 分钟不活跃的 IP
                }
                return true
            })
        }
    }()
}
```

清理周期为 1 分钟（由 `RateLimit()` 启动时调用 `cleanupVisitors(time.Minute)`）。每次清理遍历整个 `sync.Map`，使用 `Delete` 移除过期条目。3 分钟不活跃的判断标准意味着如果客户端持续以低于 1/180 的速率发送请求（例如每 5 分钟一个请求），其条目最终会被清理，下次请求时会重建。

### 配置项

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| `server.rate_limit_enabled` | `true` | 全局开关 |
| `server.rate_limit_rps` | `10` | 每个 IP 每秒请求数 |
| `server.rate_limit_burst` | `20` | 每个 IP 突发请求数 |

---

## CORS — 通配符与特定源

来源：`daemon/server/cors.go`

### 初始化逻辑

```go
func CORS(allowedOrigins []string) gin.HandlerFunc {
    allowAll := len(allowedOrigins) == 1 && allowedOrigins[0] == "*"
    origins := make(map[string]bool)
    for _, o := range allowedOrigins {
        if o != "*" {
            origins[o] = true
        }
    }
    // ...
}
```

两种模式：

| 模式 | 配置 | 行为 |
|------|------|------|
| **通配符** | `cors_origins = ["*"]` | 响应 `Access-Control-Allow-Origin: *` |
| **白名单** | `cors_origins = ["https://app.example.com"]` | 精确匹配 Origin 头，回显 origin |

### 预检请求处理

```mermaid
sequenceDiagram
    participant Browser as 浏览器
    participant Server as Asika 服务器
    
    Browser->>Server: OPTIONS /api/v1/prs (Origin: https://app.example.com)
    Server->>Server: 检查 Origin 是否在白名单
    Server->>Browser: 204 No Content (Allow-Origin, Allow-Methods, Max-Age:86400)
    Browser->>Server: GET /api/v1/prs (Origin: https://app.example.com)
    Server->>Browser: 200 OK (Access-Control-Allow-Origin: https://app.example.com)
```

预检响应包含 `Access-Control-Max-Age: 86400`（24 小时），浏览器会在 24 小时内缓存此预检结果，减少 OPTIONS 请求次数。

---

## Metrics — Prometheus 风格指标

来源：`daemon/server/metrics.go`

### 指标定义

6 个包级 `atomic.Int64` 变量作为指标数据的存储：

```go
var (
    requestCount    atomic.Int64  // 总请求数
    requestDuration atomic.Int64  // 总请求耗时（微秒）
    activeRequests  atomic.Int64  // 当前活跃请求数
    healthStatus    atomic.Int64  // 健康状态（1/0）
    serverStartTime = time.Now()  // 服务器启动时间
)
```

### 指标端点输出

`GET /metrics` 返回 Prometheus 文本格式（`text/plain; version=0.0.4`），包含以下指标：

| 指标名 | 类型 | 说明 |
|--------|------|------|
| `asika_requests_total` | counter | 累计请求数 |
| `asika_request_duration_microseconds` | counter | 累计请求耗时 |
| `asika_active_requests` | gauge | 当前活跃请求 |
| `asika_up` | gauge | 健康状态 |
| `asika_uptime_seconds` | counter | 运行时长 |
| `asika_goroutines` | gauge | goroutine 数 |
| `asika_memory_alloc_bytes` | gauge | 堆分配内存 |
| `asika_memory_sys_bytes` | gauge | OS 获取内存 |
| `asika_gc_runs_total` | counter | GC 次数 |

### 指标采集流程

```mermaid
flowchart TD
    subgraph "每请求"
        M1["MetricsMiddleware<br/>requestCount++<br/>activeRequests++"] --> M2["路由处理"]
        M2 --> M3["requestDuration += latency<br/>activeRequests--"]
    end
    subgraph "每抓取"
        P1["Prometheus 请求 /metrics"] --> P2["读取 atomic 变量"]
        P2 --> P3["读取 runtime.ReadMemStats"]
        P3 --> P4["格式化 Prometheus 文本"]
    end
    subgraph "定期日志"
        L1["LogMetrics goroutine<br/>默认 60s 间隔"] --> L2["slog.Info<br/>输出关键指标"]
    end
```

`LogMetrics` 函数在独立的 goroutine 中运行，定期输出服务器指标日志，便于运维监控：

```go
func LogMetrics(interval time.Duration) {
    go func() {
        ticker := time.NewTicker(interval)
        for range ticker.C {
            metrics := GetMetrics()
            slog.Info("server metrics",
                "requests_total", metrics["requests_total"],
                "active_requests", metrics["active_requests"],
                "goroutines", metrics["goroutines"],
                "memory_alloc_mb", float64(metrics["memory_alloc_bytes"].(uint64))/1024/1024,
            )
        }
    }()
}
```

---

## SSE 事件流

来源：`routes.go:216` + `daemon/handlers/events.go`

### 端点

```go
protected.GET("/events", handlers.StreamEvents)
```

### 实现

```go
func StreamEvents(c *gin.Context) {
    c.Writer.Header().Set("Content-Type", "text/event-stream")
    c.Writer.Header().Set("Cache-Control", "no-cache")
    c.Writer.Header().Set("Connection", "keep-alive")

    ch := events.Subscribe()
    defer events.Unsubscribe(ch)

    fmt.Fprintf(c.Writer, "event: connected\ndata: %s\n\n", `{"status":"connected"}`)

    ticker := time.NewTicker(30 * time.Second)
    defer ticker.Stop()

    for {
        select {
        case evt, ok := <-ch:
            if !ok { return }
            data, _ := json.Marshal(evt)
            fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", evt.Type, string(data))
        case <-ticker.C:
            fmt.Fprintf(c.Writer, "event: ping\ndata: %s\n\n", ...)
        case <-c.Request.Context().Done():
            return
        }
    }
}
```

### 工作流程

```mermaid
sequenceDiagram
    participant Client as WebUI 客户端
    participant Server as Asika 服务器
    participant Events as 事件系统
    
    Client->>Server: GET /api/v1/events (SSE)
    Server->>Client: event: connected, data: {"status":"connected"}
    loop 每 30 秒
        Server->>Client: event: ping, data: {"time":"..."}
    end
    Events-->>Server: 有新 PR 事件
    Server->>Client: event: pr_approved, data: {...}
    Events-->>Server: 有新 PR 事件
    Server->>Client: event: pr_merged, data: {...}
    Client->>Server: 断开连接
    Server->>Server: defer events.Unsubscribe(ch)
```

关键设计：
- **事件订阅**：`events.Subscribe()` 返回一个 channel，通过发布-订阅模式接收 PR 事件
- **30 秒保活**：定时发送 `event: ping` 维持连接，防止代理/负载均衡器超时断开
- **连接检测**：`c.Request.Context().Done()` 监听客户端断开，自动清理订阅
- **SSE 协议**：使用 `text/event-stream` MIME 类型，每行以 `event:` 和 `data:` 前缀标记

### 事件类型

常见的 PR 事件（来自 `events` 包）：
- `pr_opened` — PR 被创建
- `pr_approved` — PR 被批准
- `pr_merged` — PR 被合并
- `pr_closed` — PR 被关闭
- `pr_reopened` — PR 被重新打开
- `pr_commented` — 有新评论
- `pr_synced` — PR 被同步

---

## 服务器配置

来源：`daemon/server/server.go:128-170` + 配置默认值

### 配置项参考

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `server.listen` | string | `:8080` | HTTP 监听地址 |
| `server.mode` | string | `release` | Gin 运行模式（`release`/`debug`/`test`） |
| `server.read_timeout_seconds` | int | `30` | HTTP 读超时 |
| `server.write_timeout_seconds` | int | `30` | HTTP 写超时 |
| `server.shutdown_timeout_seconds` | int | `30` | 优雅关闭的等待超时 |
| `server.rate_limit_enabled` | bool | `true` | 是否启用速率限制 |
| `server.rate_limit_rps` | float | `10` | 每个 IP 的每秒请求数 |
| `server.rate_limit_burst` | int | `20` | 每个 IP 的突发请求数 |
| `server.cors_origins` | []string | `[]` | CORS 允许的源 |
| `server.enable_pprof` | bool | `false` | 是否启用 pprof 端点 |
| `server.enable_web_update` | bool | `false` | 是否允许 WebUI 执行更新 |
| `server.min_procs` | int | `0` | GOMAXPROCS 下限 |
| `server.max_procs` | int | `0` | GOMAXPROCS 上限 |

### 启动配置

```go
func (s *Server) Start() error {
    var addr string
    if s.cfg == nil {
        addr = ":8080"          // 无配置时默认 8080
    } else {
        addr = s.cfg.Server.Listen
    }
    
    s.httpSrv = &http.Server{
        Addr:         addr,
        Handler:      s.engine,
        ReadTimeout:  readTimeout,    // 默认 30s
        WriteTimeout: writeTimeout,   // 默认 30s
    }
    
    return s.httpSrv.ListenAndServe()
}
```

### pprof 端点

当 `cfg.Server.EnablePprof == true` 时，注册以下 pprof 端点：

| 路径 | 用途 |
|------|------|
| `/debug/pprof/` | pprof 索引页 |
| `/debug/pprof/cmdline` | 命令行参数 |
| `/debug/pprof/profile` | CPU 性能分析 |
| `/debug/pprof/symbol` | 符号查询 |
| `/debug/pprof/trace` | 执行追踪 |
| `/debug/pprof/allocs` | 内存分配分析 |
| `/debug/pprof/block` | 阻塞分析 |
| `/debug/pprof/goroutine` | goroutine 堆栈 |
| `/debug/pprof/heap` | 堆内存分析 |
| `/debug/pprof/mutex` | 互斥锁分析 |
| `/debug/pprof/threadcreate` | 线程创建分析 |

使用 `gin.WrapF` 将标准 `net/http/pprof` 处理函数包装为 Gin 处理器。

### 健康检查端点

`GET /health` 在 `health.go:12-32` 中实现：

```go
func healthHandler(c *gin.Context) {
    dbHealthy := db.Ping() == nil
    metrics := GetMetrics()
    status := "healthy"
    statusCode := http.StatusOK
    if !dbHealthy {
        status = "degraded"
        statusCode = http.StatusServiceUnavailable
    }
    c.JSON(statusCode, gin.H{
        "status":    status,
        "uptime":    fmt.Sprintf("%.0fs", metrics["uptime_seconds"]),
        "database":  map[string]bool{"connected": dbHealthy},
        "metrics": map[string]interface{}{
            "goroutines": metrics["goroutines"],
            "memory_mb":  float64(metrics["memory_alloc_bytes"].(uint64)) / 1024 / 1024,
        },
    })
}
```

响应示例（健康）：
```json
{
    "status": "healthy",
    "uptime": "3600s",
    "database": {"connected": true},
    "metrics": {"goroutines": 42, "memory_mb": 8.5}
}
```

响应示例（数据库离线）：
```json
{
    "status": "degraded",
    "uptime": "3600s",
    "database": {"connected": false},
    "metrics": {"goroutines": 42, "memory_mb": 8.5}
}
```

### PWA 端点

`GET /manifest.json` 返回 PWA 应用清单（`health.go:34-58`），包含应用名称、图标、主题色等。

`GET /sw.js` 返回 Service Worker 脚本（`health.go:61-107`），实现离线缓存策略：
- 安装时缓存 `/`、`/login`、`/dashboard`
- 激活时清理旧缓存
- 网络优先，缓存回退的策略

---

## 中间件链总结

```mermaid
graph TD
    subgraph "全 局 中 间 件（注册顺序严格）"
        direction TB
        M1["initCheckMiddleware<br/>初始化守卫"] --> M2["LocaleMiddleware<br/>语言检测"]
        M2 --> M3["Logger<br/>请求日志"]
        M3 --> M4["Recovery<br/>Panic 恢复"]
        M4 --> M5["MetricsMiddleware<br/>指标计数"]
        M5 --> M6["CORS<br/>跨域共享"]
        M6 --> M7["RateLimit（可选）<br/>令牌桶限流"]
        M7 --> M8["AuthMiddleware<br/>JWT/API Key"]
        M8 --> M9["FingerprintMiddleware（可选）<br/>HMAC 指纹"]
    end
    
    M9 --> RouteGroup["路由分组"]
    
    subgraph "路 由 级 中 间 件（按需组合）"
        direction TB
        RG["路由组"] --> AMW["RequireAuth / SSRAuthRequired<br/>认证确认"]
        AMW --> Role["RequireRole / RequireAnyRole<br/>角色检查"]
        Role --> Resource["RequireRepoGroupAccess<br/>RequireRepoAccess<br/>RequireSpaceAccess"]
        Resource --> Perm["RequirePermission<br/>细粒度权限"]
        Perm --> Handler["处理器函数"]
    end
    
    RouteGroup --> RG
```

中间件分为三个层级：
1. **全局中间件**：注册在根引擎上，所有请求必经（9 个固定顺序）
2. **路由组中间件**：注册在 API 路由组上，保护所有 API 端点
3. **操作级中间件**：注册在具体操作子路由组上，按需添加

这种分层设计确保了安全检查无处不在，同时保持了代码的清晰和可维护性。

---

## 中间件设计原理与边界情况

### 1. initCheckMiddleware — 初始化守卫

initCheckMiddleware 的设计遵循"安全失败"原则：在服务器未初始化时，阻止所有非必要流量进入后端处理流程。

**设计原理**：
- **最小白名单**：仅放行认证（`/api/v1/auth`）、向导（`/wizard`）、健康检查（`/health`）和指标（`/metrics`）等最少路径。不在白名单中的路径在未初始化时全部被拦截——确保攻击者无法在服务器配置完成前访问任何业务 API。
- **API 与非 API 分离**：API 路径返回 503（`Service Unavailable`），便于负载均衡器自动摘除后端；浏览器路径重定向到向导页面，引导管理员完成首次配置。
- **配置就绪后零开销**：`config.Current() == nil` 是唯一的开销判断，一旦配置就绪，每次请求仅做一次 nil 检查后放行——无额外内存分配或 I/O 操作。

**边界情况**：
- 竞态条件：`config.Current()` 检查与后续操作之间理论上存在竞态——同一时刻 Bootstrap 可能在另一个 goroutine 中设置配置。但在实际中，Bootstrap 在 `main()` 中同步执行且 HTTP 服务器在其后启动，因此不存在真正的竞态窗口。
- 飞书事件回调（`/api/v1/feishu`）在跳过列表中，因为飞书回调可能在服务器初始化之前到达（用户在向导过程中配置飞书）。
- 如果 wizard 后配置保存失败（磁盘写入错误），`config.Current()` 仍为 nil，系统停留在初始模式，直到配置被正确保存。

### 2. LocaleMiddleware — 语言偏好检测

LocaleMiddleware 的设计重点在于用户偏好持久化和优雅降级。

**设计原理**：
- **Cookie 优先**：Cookie 代表用户的显式偏好（通过 `POST /api/v1/locale` 设置），优先级高于浏览器自动发送的 `Accept-Language` 头。Cookie 有效期 365 天，用户不必每次访问都重新选择语言。
- **标准内容协商**：回退到 `Accept-Language` 头时，使用 `i18n.ParseAcceptLanguage()` 实现标准 HTTP 内容协商算法，支持质量值（`q=0.5`）匹配和语言范围（`zh-CN` → `zh`）回退。
- **请求级隔离**：`i18n.SetLocale()` 修改包级全局变量。虽然这不是 goroutine-safe 的，但在 Gin 的请求处理模型中，单个请求的中间件和处理器在同一 goroutine 中顺序执行，下一个请求不会覆盖当前请求的全局状态——这是同步 HTTP 模型的合理简化。

**边界情况**：
- 不支持的 Cookie 语言值：`SetLocale` 静默忽略未知语言代码，回退到默认语言（如 `en`）。
- 缺少 `Accept-Language` 头：部分 CLI 工具（如 curl）不发送此头，此时使用默认语言。
- Cookie 被浏览器阻止：在隐私模式下或禁用了 Cookie 的浏览器中，每次请求都使用 `Accept-Language` 头检测。

### 3. Logger — 结构化请求日志

Logger 的设计围绕"非侵入式结构化日志记录"展开。

**设计原理**：
- **后记录模式**：`c.Next()` 在后续中间件和路由处理器全部执行完毕后返回，日志在完整请求生命周期结束时输出——确保日志包含最终状态码和完整延迟。
- **零敏感数据**：明确不记录请求体（body）和响应体，避免令牌、密码、API Key 等敏感信息在日志系统中暴露。这对 SOC2 等审计合规要求至关重要。
- **标准化输出**：使用 Go 1.21 标准库 `log/slog` 的键值对格式，而非 Gin 默认的 `fmt.Fprintf` 终端格式。slog 的结构化输出与日志采集系统（Loki、ELK、Datadog）天然兼容。

**边界情况**：
- 请求被中间件中止（`c.Abort()`）：`c.Next()` 立即返回，日志仍然记录——包括中止时的状态码和部分延迟。
- 长请求和短请求：30s 超时的下载请求和 1ms 的 API 调用都使用同一 `time.Since(start)` 计算延迟——无需区分处理。
- `c.ClientIP()` 的准确性：在反向代理后面，`ClientIP()` 可能返回代理 IP 而非真实客户端 IP，需配置 `gin.TrustedProxies` 或 `ForwardedByClientIP`。

### 4. Recovery — Panic 恢复

Recovery 中间件是请求处理安全的最后一道防线。

**设计原理**：
- **进程隔离**：Go 中未被 recover 的 panic 会导致整个进程崩溃。对于 HTTP 服务器，单个请求的 bug 不应影响整个服务。Recovery 确保每个请求的 panic 被隔离在请求 goroutine 内，转换为 `500 Internal Server Error` 响应。
- **堆栈追踪**：Gin 的 Recovery 在服务器 stderr 输出完整的 goroutine 堆栈（包括所有 goroutine 的调用链），便于定位崩溃根因。在生产模式下，堆栈输出可能被日志系统捕获。
- **位置在链前部**：Recovery 是第 4 个中间件，在 Metrics 和 CORS 之后但在 Auth 之前。这确保所有后续中间件和路由处理器中的 panic 都能被捕获。

**边界情况**：
- **无法恢复的场景**：
  - 非请求 goroutine 中的 panic（如定时器回调、独立 goroutine 的后台任务）
  - `os.Exit()` 或 `runtime.Goexit()` 调用
  - 在 `c.Next()` 调用之后才发生的 panic 且未被子中间件 recover
- **Recovery 后仍返回 500**：即使 recover 了 panic，客户端收到的永远是 `500` 状态码，且响应体可能为空或包含默认错误信息。

### 5. MetricsMiddleware — 请求指标计数

MetricsMiddleware 是服务可观测性的基石。

**设计原理**：
- **无锁原子计数**：使用 `sync/atomic.Int64` 而非 `sync.Mutex` 或 channel，实现无锁的并发安全计数。在高并发下（数千 QPS），原子操作比 Mutex 快一个数量级。
- **指标类型区分**：
  - `requestCount` 和 `requestDuration`：单调递增计数器（Prometheus `counter` 语义）
  - `activeRequests`：增减交替（Prometheus `gauge` 语义）
  - 这种区分符合 Prometheus 指标类型的最佳实践，便于在 Grafana 中使用 `rate()` 和 `avg_over_time()` 等函数。
- **延迟累积而非直方图**：累积总延迟而非记录分位数分布——这意味着只能计算平均延迟（`duration/count`），无法获得 P50/P99。这是设计权衡：保持实现简单，如果需要分位数可在 Prometheus 端使用 `histogram_quantile` 或升级为 `prometheus/client_golang` 的 Histogram。

**边界情况**：
- 启动初期：`requestCount = 0` 且 `requestDuration = 0`，平均延迟为 NaN，在 Prometheus 中表现为 `no data`——属于正常启动阶段行为。
- `atomic.Int64` 溢出：以 10000 QPS 计算，需要约 580 亿年才能溢出，无需担心。
- 活跃请求数精确性：`activeRequests.Add(-1)` 在 `c.Next()` 返回后执行，确保即使后续中间件 panic 也不会导致计数不匹配——但在 Recovery 提前 abort 的情况下，递减仍在 defer 或 recover 之后执行。

### 6. CORS — 跨域资源共享

CORS 中间件围绕安全性与易用性的平衡设计。

**设计原理**：
- **双模式设计**：
  - 通配符模式（`cors_origins = ["*"]`）：响应 `Access-Control-Allow-Origin: *`，适用于开发环境或公开 API
  - 白名单模式（多个特定 origin）：精确匹配 `Origin` 请求头并回显，适用于生产环境的 WebUI + API 分离部署
- **预检优化**：`OPTIONS` 请求直接返回 `204 No Content` 并中止中间件链，不进入 RateLimit、AuthMiddleware 等后续处理。`Access-Control-Max-Age: 86400`（24 小时）让浏览器缓存预检结果，大量减少 OPTIONS 请求。
- **不阻断请求**：当 Origin 不在白名单且非通配符模式时，中间件不设置任何 CORS 头——请求继续进入后续中间件执行，但浏览器因缺少 `Allow-Origin` 响应头而阻止 JS 读取响应。这是浏览器安全策略而非服务器端阻断。

**边界情况**：
- 空 Origin 头：同源请求（非跨域场景），直接放行。
- 通配符 + 凭据（Cookie/Authorization）：`Access-Control-Allow-Origin: *` 不能与 `Access-Control-Allow-Credentials: true` 共存（浏览器限制）。如果需要发送 Cookie，必须使用白名单模式。
- 多 origin 配置中的 `*`：如果配置中第一项为 `"*"`，触发通配符模式，后续特定 origin 被忽略——因为 `allowAll` 在第一个元素时即判定为 true。
- Max-Age 生效限制：某些浏览器（如 Safari）对 `Access-Control-Max-Age` 有更严格的限制（仅接受 600 秒），实际缓存时长可能短于配置的 86400 秒。

### 7. RateLimit — 每 IP 令牌桶限流

RateLimit 基于令牌桶算法实现每 IP 独立限流。

**设计原理**：
- **独立桶隔离**：每个客户端 IP 拥有独立的 `rate.Limiter` 实例。恶意客户端只能耗尽自己的配额，不影响其他用户。`sync.Map` 以 IP 字符串为键，实现 O(1) 查找。
- **令牌桶 vs 滑动窗口**：令牌桶允许突发流量（通过 burst 参数），更适合 Web API 场景——客户端在页面加载时可能并发请求多个资源（如图片、API 数据），然后在用户阅读期间保持静默。
- **内存安全清理**：独立的 goroutine 每分钟扫描一次 `sync.Map`，清除 `lastSeen` 超过 3 分钟的条目。这防止了在 NAT 环境下大量短寿命 IP 导致的内存泄漏。

**边界情况**：
- NAT 环境：多用户共享一个公网 IP（如公司出口 NAT），限流可能误伤正常用户。这是 IP 级限流的固有局限——更精确的限流需要在应用层使用 Token/User-ID。
- `RPS = 0` 且 `Burst = 0`：`rate.NewLimiter(0, 0)` 仍允许每个请求获得一个令牌（Go 标准库的 `rate.Limiter` 保证至少一个令牌的余量），因此不会完全拒绝所有请求——除非是长期持续请求。
- 被禁用时：`rate_limit_enabled = false` 时此中间件完全不注册，请求路径中完全跳过限流检查。

### 8. AuthMiddleware — JWT / API Key 认证

AuthMiddleware 实现了三层认证降级策略。

**设计原理**：
- **JWT 优先**：先尝试从 `Authorization: Bearer` 头或 `asika_token` Cookie 中提取 JWT。验证签名、过期时间和黑名单后，将用户名、角色、claims 存入请求上下文。
- **API Key 回退**：JWT 失败或不存在时，尝试从 `X-API-Key` 头提取 API Key，在数据库中查找匹配的 Key。API Key 支持仓库组和仓库级访问控制，适用于 CI/CD 自动化场景。
- **未认证降级**：两种方式都失败时，API 请求返回 `401 JSON`（机器可读），浏览器请求重定向到 `/login`（用户友好）。

**边界情况**：
- JWT 过期后自动降级到 API Key：`ValidateJWT` 返回错误并不意味着请求应被拒绝——API Key 可能仍然有效。这种降级策略的假设是：如果客户端同时提供了有效 JWT 和有效 API Key，JWT 优先；如果 JWT 过期但 API Key 有效，使用 API Key。
- 黑名单中的 JWT（用户登出后）：`ValidateJWT` 检查黑名单，告知令牌已失效，降级到 API Key。
- 临时令牌（temp-token）：虽然也是 JWT 格式，但仅在 `RequirePermission` 中间件中特殊处理（从 claims 中读取 permissions 映射），普通的 `AuthMiddleware` 不区分临时令牌和普通令牌。
- 跳过列表的路径：`/api/v1/auth/*`、`/api/v1/wizard/*`、`/login`、`/wizard`、`/health` 在 AuthMiddleware 中完全跳过——后续的 `RequireAuth` 路由组中间件仍可对子路径启用认证。

### 9. FingerprintMiddleware — HMAC 指纹验证

FingerprintMiddleware 作为可选的辅助认证层增强客户端识别能力。

**设计原理**：
- **可选且无侵入**：仅在 `cfg.Auth.FingerprintEnabled == true` 时注册。如果未启用指纹认证，中间件完全不存在于链中，零运行时开销。
- **不阻断原则**：无论指纹令牌是否存在、是否有效，请求不会被拒绝。中间件仅在上下文中设置 `fingerprint_verified` 标记，后续路由处理器或业务逻辑可以选择依据此标记做差异化处理。
- **双重提取方式**：支持 `X-Fingerprint-Token` 请求头和 `Authorization: Fingerprint` 两种方式，与 JWT 的提取方式保持一致，降低客户端的集成复杂度。

**边界情况**：
- 配置未启用但请求携带指纹令牌：中间件不注册，令牌被忽略——请求正常通过 AuthMiddleware。
- 验证失败不记录客户端 IP 之外的详细信息：这是有意设计——避免攻击者通过端点响应差异探测有效指纹格式。失败仅记录 WARN 日志，请求继续放行。
- 指纹令牌过期：`auth.VerifyFingerprintToken` 返回错误，中间件记录 WARN 后继续放行。
- 辅助中间件 `fingerprintContextMiddleware()` 必须在指纹验证中间件之前注册——它在上下文中设置 `fingerprint_enabled = true`，供验证中间件使用。

### 路由特定中间件的检查优先级

```mermaid
flowchart TD
    subgraph 请求入口
        REQ["请求"] --> GLOBAL["9 层全局中间件链<br/>按顺序执行完毕"]
        GLOBAL --> PROTECTED{"路由属于<br/>protected 组?"}
    end

    subgraph 认证确认层
        PROTECTED -->|是| RA["RequireAuth<br/>确认 username 上下文存在"]
        PROTECTED -->|否| SSR{"路由属于<br/>SSR 页面组?"}
        SSR -->|是| SSRA["SSRAuthRequired<br/>未认证 → 302 重定向 /login"]
        SSR -->|否| PUBLIC["公开路由<br/>无需认证"]
    end

    subgraph 角色检查层
        RA --> ROLE{"RequireRole 或<br/>RequireAnyRole 注册?"}
        ROLE -->|RequireAnyRole| ANY["检查任一角色匹配<br/>viewer/operator/admin"]
        ROLE -->|RequireRole| ROL["检查指定角色<br/>如 admin 仅管理员"]
    end

    subgraph 资源访问层
        ROLE --> ACCESS{"RequireRepoGroupAccess<br/>RequireRepoAccess<br/>RequireSpaceAccess?"}
        ACCESS -->|按序执行| RG["RequireRepoGroupAccess<br/>仓库组隔离"]
        RG --> SP["RequireSpaceAccess<br/>团队空间成员检查"]
        SP --> RP["RequireRepoAccess<br/>精确 owner/repo 级控制"]
    end

    subgraph 操作权限层
        RP --> PERM{"RequirePermission<br/>注册?"}
        PERM -->|approve| P1["批准操作<br/>POST /:pr_id/approve"]
        PERM -->|merge| P2["合并操作<br/>POST /:pr_id/rebase"]
        PERM -->|close| P3["关闭操作<br/>POST /:pr_id/close"]
        PERM -->|reopen| P4["重新打开<br/>POST /:pr_id/reopen"]
        PERM -->|spam| P5["垃圾标记<br/>POST /:pr_id/spam"]
        PERM -->|manage_queue| P6["队列管理<br/>POST /queue/recheck"]
        PERM -->|revert| P7["回退操作<br/>POST /:pr_id/revert"]
    end

    PERM --> HANDLER["处理器函数"]
```

### 令牌桶算法完整流程

```mermaid
sequenceDiagram
    participant Client as 客户端 (IP)
    participant MW as RateLimit 中间件
    participant SM as sync.Map
    participant TB as 令牌桶
    participant Cleaner as 清理 Goroutine

    Client->>MW: 请求到达
    MW->>MW: ip = c.ClientIP()
    MW->>SM: visitors.Load(ip)

    alt 首次请求 — 桶不存在
        SM-->>MW: nil
        MW->>MW: rate.NewLimiter(r, b)
        Note over TB: 初始容量 = burst 个令牌
        MW->>SM: visitors.Store(ip, {limiter, time.Now()})
    else 已有桶
        SM-->>MW: visitor 对象
        MW->>MW: vv.lastSeen = time.Now()
    end

    MW->>TB: limiter.Allow()
    alt 桶中有令牌 (true)
        TB-->>MW: Allow = true
        Note over TB: 消耗 1 个令牌<br/>剩余: burst-1
        MW->>Client: c.Next() — 放行
    else 桶已空 (false)
        TB-->>MW: Allow = false
        Note over TB: 无可用令牌<br/>以 r/s 速率补充
        MW->>Client: 429 Too Many Requests
        MW->>MW: c.Abort() — 终止链
    end

    Note over TB: 令牌以 r/s 固定速率补充<br/>桶满时溢出 (不累积)
    Note over TB: burst = 20, r = 10/s<br/>⇒ 突发 20 请求后降为 10/s

    loop 每分钟
        Cleaner->>SM: visitors.Range 遍历所有条目
        SM->>Cleaner: 条目列表
        loop 每个 visitor
            Cleaner->>Cleaner: time.Since(lastSeen) > 3min?
            alt 超过 3 分钟未活跃
                Cleaner->>SM: visitors.Delete(ip)
            end
        end
    end
```

### SSE 事件流完整生命周期

```mermaid
sequenceDiagram
    participant Client as WebUI 客户端
    participant Server as HTTP Server
    participant SSE as SSE Handler
    participant Bus as Event Bus
    participant Timer as 心跳定时器 (30s)

    Note over Client,Server: 1. 连接建立
    Client->>Server: GET /api/v1/events (SSE)
    Server->>SSE: StreamEvents(c)
    SSE->>SSE: 设置 SSE 响应头
    Note right of SSE: Content-Type: text/event-stream<br/>Cache-Control: no-cache<br/>Connection: keep-alive
    SSE->>Bus: events.Subscribe()
    Bus-->>SSE: channel (chan Event)
    SSE->>Client: event: connected<br/>data: {"status":"connected"}

    Note over Client,Server: 2. 运行阶段 (事件推送 + 心跳 + 断开检测)

    par 心跳保活
        loop 每 30 秒
            Timer->>SSE: tick
            SSE->>Client: event: ping<br/>data: {"time":"2026-05-16T12:00:00Z"}
        end
    and 事件推送
        Bus->>SSE: event data (pr_approved)
        SSE->>Client: event: pr_approved<br/>data: {"id":"123","action":"approved","by":"alice"}
        Bus->>SSE: event data (pr_merged)
        SSE->>Client: event: pr_merged<br/>data: {"id":"123","action":"merged","by":"bob"}
        Bus->>SSE: event data (pr_commented)
        SSE->>Client: event: pr_commented<br/>data: {"id":"456","action":"commented","by":"charlie"}
    and 断开检测
        alt 客户端主动断开
            Client-->>SSE: TCP 连接关闭
            SSE->>SSE: c.Request.Context().Done()
        else 网络超时
            Note over SSE: 代理/负载均衡器断开
            SSE->>SSE: c.Request.Context().Done()
        end
    end

    Note over Client,Server: 3. 断开清理
    SSE->>SSE: defer events.Unsubscribe(ch)
    Bus-->>SSE: 取消订阅
    SSE->>SSE: return — goroutine 结束
```
