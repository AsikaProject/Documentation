# 认证与授权模型

## 认证方式

Asika 支持三种认证机制，以 `AuthMiddleware` 为中心依次尝试：

```mermaid
graph TD
    A["HTTP 请求到达 AuthMiddleware"] --> B{"提取 Authorization 头\n或 Cookie"}
    B --> C["JWT 令牌验证"]
    C --> D{"验证成功？"}
    D -->|"是"| E["设置 username/role/claims\n到 gin.Context"]
    D -->|"否"| F["API Key 验证"]
    F --> G{"验证成功？"}
    G -->|"是"| H["设置 username/role/api_key_id\n及权限到 gin.Context"]
    G -->|"否"| I{"请求路径前缀"}
    I -->|"/api/"| J["返回 401 JSON"]
    I -->|"其他"| K["重定向 /login"]
```

### JWT 认证（HS256）

来源：`common/auth/auth.go`

- **算法**：`HS256`（HMAC-SHA256）
- **密钥**：`cfg.Auth.JWTSecret`，通过 `auth.Init(secret, expiry)` 设置
- **令牌结构**：
  ```json
  {
    "username": "alice",
    "role": "operator",
    "exp": 1700000000,
    "iat": 1699913600
  }
  ```
- **生成**：`GenerateJWT(username, role)` → `jwt.SignedString(jwtSecret)`
- **验证**：`ValidateJWT(token)` → 校验签名 + 过期 + 黑名单
- **黑名单**：`BlacklistToken(token)` 加入内存 map，`CleanupBlacklist()` 每小时清理过期超过 2x expiry 的令牌
- **提取方式**：`Authorization: Bearer <token>` 或 `asika_token` cookie

### API Key 认证

来源：`daemon/server/middleware.go:72-87`

- **头**：`X-API-Key`
- **存储**：数据库 `api_keys` bucket
- **字段**：`Name`、`Role`、`AllowedRepoGroups`、`AllowedRepos`、`Permissions`
- **用户名格式**：`apikey:<Name>`（用于日志和审计）
- **验证**：`handlers.ValidateAPIKey(apiKey)` → 查找匹配的 key
- **LastUsedAt**：每次使用后更新

### 指纹认证

来源：`common/auth/fingerprint.go` + `PROJECT.md:180-195`

- **配置**：`[auth] fingerprint_enabled`、`fingerprint_secret`、`fingerprint_expiry`（默认 168h/7天）
- **令牌格式**：`id:HMAC-SHA256(secret, username:id:expiry)`
- **存储**：内存 map + `sync.RWMutex`，每小时清理过期项
- **提取方式**：`X-Fingerprint-Token` 头或 `Authorization: Fingerprint <token>`
- **可选中间件**：无令牌时跳过，不阻断请求
- **验证成功**：设置 `fingerprint_user` 和 `fingerprint_verified` 到 gin.Context

**5 个端点**（来源：routes.go:260-267）：

| 方法 | 路径 | 功能 |
|------|------|------|
| POST | `/api/v1/auth/fingerprints` | 注册新指纹令牌 |
| POST | `/api/v1/auth/fingerprints/verify` | 验证指纹令牌 |
| GET | `/api/v1/auth/fingerprints` | 列出当前用户的活跃指纹 |
| DELETE | `/api/v1/auth/fingerprints/:id` | 撤销特定指纹 |
| DELETE | `/api/v1/auth/fingerprints` | 撤销当前用户所有指纹 |

### 临时令牌

来源：`common/auth/auth.go:58-101`

- **生成**：`POST /api/v1/auth/temp-token`
- **标记**：JWT claims 含 `temp: true`
- **权限映射**：`permissions` map（如 `{"approve": true, "merge": true}`）
- **有效期**：1 分钟到 24 小时
- **检查流程**：`RequirePermission` 中间件优先检查临时令牌权限，再回退到数据库权限

```go
// auth.go:60-72
func GenerateTempToken(username, role string, duration time.Duration, permissions map[string]bool) (string, error) {
    claims := jwt.MapClaims{
        "username":    username,
        "role":        role,
        "exp":         time.Now().Add(duration).Unix(),
        "temp":        true,
        "permissions": permissions,
    }
    return token.SignedString(jwtSecret)
}
```

## 三阶角色

来源：`common/auth/auth.go:173-191`

```go
roleHierarchy := map[string]int{
    "viewer":   1,
    "operator": 2,
    "admin":    3,
}
// HasPermission: userLevel >= requiredLevel
```

- **viewer**（1）：只读访问，可查看 PR
- **operator**（2）：可执行配置的操作权限
- **admin**（3）：完全控制，包括用户管理和配置管理

## 权限矩阵

来源：`PROJECT.md:155-174`

| 权限 | viewer | operator | admin |
|------|--------|----------|-------|
| View PRs | ✅ | ✅ | ✅ |
| Approve PRs | ❌ | Configurable | ✅ |
| Merge/Rebase | ❌ | Configurable | ✅ |
| Close PRs | ❌ | Configurable | ✅ |
| Reopen PRs | ❌ | Configurable | ✅ |
| Mark Spam | ❌ | Configurable | ✅ |
| Manage Queue | ❌ | Configurable | ✅ |
| Revert PRs | ❌ | Configurable | ✅ |
| User Management | ❌ | ❌ | ✅ |
| Config Management | ❌ | ❌ | ✅ |

## 仓库组隔离

来源：`PROJECT.md:172-176` + `middleware.go:164-230`

- `AllowedRepoGroups []string` — 空切片 = 访问所有组（向后兼容）
- `AllowedRepos []string` — 空切片 = 访问所有仓库；格式 `"owner/repo"`
- 同时支持 `User`（JWT 认证）和 `APIKey`（API 密钥认证）

`RequireRepoGroupAccess()` 检查流程：

```mermaid
graph TD
    A["RequireRepoGroupAccess"] --> B{"角色是 admin？"}
    B -->|"是"| C["通过"]
    B -->|"否"| D{"repo_group 参数空？"}
    D -->|"是"| C
    D -->|"否"| E{"有 allowed_repo_groups\n上下文 (API Key)？"}
    E -->|"有"| F["遍历匹配"]
    F -->|"匹配"| C
    F -->|"不匹配"| G["403 无权访问"]
    E -->|"无"| H["从数据库加载 User"]
    H --> I{"AllowedRepoGroups\n为空？"}
    I -->|"是"| C
    I -->|"否"| J["遍历匹配"]
    J -->|"匹配"| C
    J -->|"不匹配"| G
```

同一模式也应用于 `RequireRepoAccess()`（`AllowedRepos` 匹配）和 `RequireSpaceAccess()`（TeamSpace 成员匹配）。

## 中间件检查流程

来源：`routes.go` 的组合使用

```mermaid
graph LR
    A["请求到达路由组"] --> B["RequireAuth"]
    B --> C["RequireRole\n(viewer|operator|admin)"]
    C --> D["RequireRepoGroupAccess"]
    D --> E["RequireSpaceAccess"]
    E --> F["RequirePermission\n(approve|merge|close|...)"]
    F --> G["处理函数"]
```

`RequirePermission` 检查优先级：

```mermaid
graph TD
    A["RequirePermission(field)"] --> B{"角色是 admin？"}
    B -->|"是"| C["通过"]
    B -->|"否"| D{"是 API Key 请求？"}
    D -->|"是"| E["检查 API Key 的 Permissions"]
    E -->|"有权限"| C
    E -->|"无权限"| F["403 权限不够"]
    D -->|"否"| G{"有 JWT claims？"}
    G -->|"是"| H{"是临时令牌？"}
    H -->|"是"| I["检查 temp permissions"]
    I -->|"有权限"| C
    I -->|"无权限"| F
    H -->|"否"| J["从 DB 加载 User"]
    J --> K["检查 user.Permissions"]
    K -->|"有权限"| C
    K -->|"无权限"| F
    G -->|"否"| J
```
