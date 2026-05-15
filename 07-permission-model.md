# 认证与授权模型

Asika 的认证与授权系统是一个多层次、可组合的安全框架。它支持四种认证机制、三阶角色层次、七种细粒度权限，以及仓库组/仓库/团队空间三级资源隔离。所有认证逻辑集中在 `common/auth/`，中间件编排在 `daemon/server/middleware.go`，权限检查贯穿整个 API 层。

---

## 1. 四种认证机制

系统支持 JWT、API Key、指纹令牌和临时令牌四种认证方式。`AuthMiddleware` 按优先级依次尝试 JWT → API Key，指纹令牌作为可选补充层，临时令牌则内嵌在 JWT 结构中。

### 1.1 JWT 令牌认证

JWT（JSON Web Token）是系统的主力认证方式，适用于 Web UI 登录和 API 调用。

**算法与密钥**

签名算法为 **HS256**（HMAC-SHA256），对称密钥通过配置文件传入。在应用启动时调用 `auth.Init(secret, expiry)` 完成全局初始化，设置 JWT 密钥和默认过期时间。

```go
func Init(secret string, expiry time.Duration) {
    jwtSecret = []byte(secret)
    tokenExpiry = expiry
}
```

**令牌结构**

标准 HS256 JWT，payload 包含三个声明：

```json
{
  "username": "alice",
  "role": "operator",
  "exp": 1700000000,
  "iat": 1699913600
}
```

- `username`：用户标识符
- `role`：角色名（viewer / operator / admin）
- `exp`：过期时间（Unix 时间戳）
- `iat`：签发时间（Unix 时间戳）

**令牌生成**

`GenerateJWT(username, role)` 构造 Claims 并使用 `jwt.SignedString(jwtSecret)` 签发。所有令牌共用同一密钥，无 refresh token 机制——过期后需重新登录。

```mermaid
sequenceDiagram
    participant C as Client
    participant A as Auth Handler
    participant J as JWT Engine
    participant B as Blacklist

    C->>A: POST /login (username, password)
    A->>A: CheckPassword
    alt 密码正确
        A->>J: GenerateJWT("alice", "operator")
        J->>J: jwt.NewWithClaims(HS256, claims)
        J->>J: token.SignedString(secret)
        J-->>A: eyJhbGci...
        A-->>C: 200 {token: "eyJhbGci..."}
    else 密码错误
        A-->>C: 401 Unauthorized
    end
    Note over C,A: 后续请求携带 Authorization: Bearer <token>
    C->>A: GET /api/v1/prs (with Bearer token)
    A->>J: ValidateJWT(token)
    J->>J: jwt.Parse + verify HS256 sig
    J->>B: Check blacklist
    alt 有效
        A-->>C: 200 OK
    else 过期/黑名单
        A-->>C: 401 Invalid token
    end
```

**令牌验证**

`ValidateJWT(tokenString)` 执行三层检查：

1. **签名验证**：`jwt.Parse` 内部校验 HS256 签名，若算法不匹配则返回 `jwt.ErrSignatureInvalid`
2. **过期检查**：JWT 库自动校验 `exp` 声明，过期令牌直接拒绝
3. **黑名单检查**：在内存 `blacklist map[string]time.Time` 中查找令牌是否已被撤销

```go
func ValidateJWT(tokenString string) (jwt.MapClaims, error) {
    token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
        if token.Method != jwt.SigningMethodHS256 {
            return nil, jwt.ErrSignatureInvalid
        }
        return jwtSecret, nil
    })
    // ... 签名 + 过期由 jwt.Parse 处理
    // 手动检查黑名单
    blacklistMu.RLock()
    _, blacklisted := blacklist[tokenString]
    blacklistMu.RUnlock()
    if blacklisted {
        return nil, errors.New("token is blacklisted")
    }
    return claims, nil
}
```

**黑名单机制**

登出时调用 `BlacklistToken(token)` 将令牌加入 `map[string]time.Time`，记录加入时间。黑名单在内存中维护，不持久化——重启后清空。

`CleanupBlacklist()` 由后台定时任务每小时执行一次，清理超过 **2 倍过期时间** 的条目。例如过期时间为 24 小时，则加入黑名单超过 48 小时的令牌被移除。这一策略确保 (a) 过期令牌不可能再被使用，(b) 黑名单大小有上界。

```mermaid
graph TD
    subgraph 黑名单生命周期
        A["令牌签发"] --> B["正常使用"]
        B --> C["用户登出"]
        C --> D["BlacklistToken(token)\n加入黑名单 + 记录时间"]
        D --> E["后台 CleanupBlacklist\n每小时运行"]
        E --> F{"现在 - 加入时间\n> 2 × tokenExpiry？"}
        F -->|"是"| G["从黑名单删除"]
        F -->|"否"| H["保留"]
    end
```

**令牌提取**

`extractToken` 支持两种来源，优先级：`Authorization: Bearer <token>` 头 > `asika_token` Cookie。Web UI 使用 Cookie 方式保持会话，API 客户端使用 Authorization 头。

### 1.2 API Key 认证

API Key 适用于机器间通信场景（CI/CD 流水线、自动化脚本），通过 `X-API-Key` 请求头传递。

**存储结构**

API Key 存储在数据库 `api_keys` bucket 中，以 `{keyID}` 为主键。核心模型字段：

| 字段 | 类型 | 说明 |
|------|------|------|
| `ID` | string | 唯一标识符（存储密文 hash） |
| `Name` | string | 可读名称（用于日志中显示为 `apikey:<Name>`） |
| `Role` | string | 角色（viewer/operator/admin） |
| `Key` | string | 原始密钥（前端传入，后端存 bcrypt hash） |
| `AllowedRepoGroups` | []string | 可访问的仓库组列表，空=全部 |
| `AllowedRepos` | []string | 可访问的精确仓库列表，格式 `"owner/repo"` |
| `Permissions` | APIKeyPermissions | 七种细粒度权限 |
| `LastUsedAt` | time.Time | 最后使用时间，每次请求后更新 |

**验证流程**

`handlers.ValidateAPIKey(apiKey)` 遍历 `api_keys` bucket，用 `bcrypt.CompareHashAndPassword` 比对每个 key 的哈希。找到匹配后：

1. 设置 gin.Context 中的标识字段：`username = "apikey:<Name>"`、`role = key.Role`、`api_key_id = key.ID`
2. 设置授权字段：`allowed_repo_groups = key.AllowedRepoGroups`、`allowed_repos = key.AllowedRepos`
3. 更新 `key.LastUsedAt = time.Now()` 并写回数据库
4. 请求通过，继续执行后续中间件

```mermaid
flowchart TD
    A["AuthMiddleware 收到请求"] --> B{"Authorization: Bearer\nJWT 有效？"}
    B -->|"是"| C["JWT 会话"]
    B -->|"否"| D{"X-API-Key 头存在？"}
    D -->|"否"| E["返回 401"]
    D -->|"是"| F["遍历 api_keys bucket\nbcrypt 比对"]
    F --> G{"匹配成功？"}
    G -->|"否"| E
    G -->|"是"| H["设置 Context:\nusername = apikey:<Name>\nrole = key.Role\napi_key_id = key.ID\nallowed_repo_groups\nallowed_repos"]
    H --> I["更新 LastUsedAt\n写入 DB"]
    I --> J["放行请求"]
```

**用户名格式**

API Key 的用户名以 `apikey:` 为前缀（如 `apikey:ci-bot`），这一约定在日志、审计记录和权限检查中被多处使用：
- `RequirePermission` 通过 `strings.HasPrefix(uname, "apikey:")` 识别 API Key 请求
- 审计日志中操作者记录为 `apikey:ci-bot`，与常规用户区分
- 权限检查路径不同：API Key 直接读取 `key.Permissions` 结构体，而非从 DB 加载 User

### 1.3 指纹令牌认证

指纹令牌（fingerprint token）是一种轻量级设备标识机制，用于跨会话识别可信设备。它是 JWT 认证的补充层，**可选** 且 **不阻断** 无令牌请求。

**令牌格式**

`id:HMAC-SHA256(secret, username:id:expiry)`

令牌由冒号分隔的两部分组成：
- **id**：16 字节的随机标识，编码为 hex 字符串（32 字符），由时间戳（8 字节纳秒 + 8 字节秒）构造
- **HMAC**：对 `username:id:expiry` 的 HMAC-SHA256 签名，编码为 hex 字符串

签名确保了令牌的不可伪造性——即使攻击者窃听到 id，也无法构造有效令牌。

**配置**

在 `[auth]` 配置节中设置：
- `fingerprint_enabled`：是否启用手印认证
- `fingerprint_secret`：HMAC 密钥
- `fingerprint_expiry`：令牌有效期（默认 168h / 7 天）

启动时调用 `auth.InitFingerprint(secret, expiry)` 初始化，并将 `fingerprint_enabled` 标志写入 gin.Context。

**存储与清理**

指纹令牌存储在进程内存在 `fingerprints map[string]fingerprintEntry` 中，使用 `sync.RWMutex` 保护：
- `fingerprintEntry` 包含 `Username`、`CreatedAt`、`ExpiresAt`
- `CleanupExpiredFingerprints()` 后台每小时执行一次，删除所有过期的 `fingerprintEntry`
- 重启后所有指纹令牌丢失（内存存储，无持久化）

```mermaid
flowchart LR
    subgraph 指纹令牌生命周期
        A["用户 JWT 认证"] --> B["POST /fingerprints\n生成指纹令牌"]
        B --> C["内存存储:\nid → {username, expiresAt}"]
        C --> D["返回 token:\nid:HMAC-SHA256"]
        D --> E["客户端保存令牌\n后续请求携带"]
        E --> F["每小时 Cleanup\n删除过期条目"]
        C --> F
    end
```

**五个 REST 端点**

所有端点均要求 JWT 认证（先通过 `AuthMiddleware`）：

| 方法 | 路径 | 功能 | 实现 |
|------|------|------|------|
| POST | `/api/v1/auth/fingerprints` | 注册新指纹 | `GenerateFingerprintToken(username)` |
| POST | `/api/v1/auth/fingerprints/verify` | 验证指纹 | `VerifyFingerprintToken(token)` |
| GET | `/api/v1/auth/fingerprints` | 列出用户活跃指纹 | `ListUserFingerprints(username)` |
| DELETE | `/api/v1/auth/fingerprints/:id` | 撤销特定指纹 | `InvalidateFingerprint(id)` |
| DELETE | `/api/v1/auth/fingerprints` | 撤销用户所有指纹 | `InvalidateUserFingerprints(username)` |

**中间件处理**

`FingerprintMiddleware` 是一个可选中间件：

1. 检查 `fingerprint_enabled` 标志——未启用时直接跳过
2. 从 `X-Fingerprint-Token` 头或 `Authorization: Fingerprint <token>` 提取令牌
3. 无令牌时跳过（不阻断请求）
4. 验证签名和有效期
5. 成功时设置 `fingerprint_user` 和 `fingerprint_verified` 到 gin.Context
6. 失败时仅记录日志，不阻断请求

这种"静默验证"设计使得指纹认证可以作为 JWT 的补充而非替代。前端设备可以发送指纹令牌获取设备标识，即使验证失败也不影响 JWT 认证的主流程。

### 1.4 临时令牌

临时令牌（temporary token）是 JWT 的一个变种，用于短期权限提升场景。用户可以在现有 JWT 认证基础上，生成一个具备额外细粒度权限的短期令牌。

**令牌结构**

临时令牌在标准 JWT Claims 基础上增加两个额外声明：

```json
{
  "username": "alice",
  "role": "operator",
  "exp": 1700000100,
  "iat": 1700000040,
  "temp": true,
  "permissions": {
    "approve": true,
    "merge": true
  }
}
```

- `temp: true`：标记此为临时令牌
- `permissions`：授予的权限映射（key=权限名, value=是否启用）

**生成**

`GenerateTempToken(username, role, duration, permissions)` 构造含 `temp` 和 `permissions` 声明的 JWT，使用相同的 HS256 密钥签发。duration 限制在 1 分钟到 24 小时之间。

```go
func GenerateTempToken(username, role string, duration time.Duration, permissions map[string]bool) (string, error) {
    claims := jwt.MapClaims{
        "username":    username,
        "role":        role,
        "exp":         time.Now().Add(duration).Unix(),
        "iat":         time.Now().Unix(),
        "temp":        true,
        "permissions": permissions,
    }
    token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
    return token.SignedString(jwtSecret)
}
```

**权限检查优先级**

`RequirePermission` 中间件在执行权限检查时的决定顺序：

```mermaid
flowchart TD
    A["RequirePermission(permField)"] --> B{"角色是 admin？"}
    B -->|"是"| C["✅ 通过"]
    B -->|"否"| D{"是 API Key 请求？\n(apikey: 前缀)"}
    D -->|"是"| E["检查 APIKey.Permissions"]
    E -->|"有权限"| C
    E -->|"无权限"| F["❌ 403"]
    D -->|"否"| G{"Claims 中有 temp:true？"}
    G -->|"是"| H["从 claims 提取 permissions map"]
    H --> I{"permField 在 map 中\n且值为 true？"}
    I -->|"是"| C
    I -->|"否"| F
    G -->|"否"| J["从 DB 加载 User"]
    J --> K["检查 User.Permissions"]
    K -->|"有权限"| C
    K -->|"无权限"| F
```

临时令牌的检查优先于数据库 User 权限——这意味着即使数据库中的用户没有 `can_approve` 权限，通过临时令牌也能获得。这一设计用于工作流中的临时授权场景，如审批者临时授权他人代为操作。

**辅助函数**

`IsTempToken(claims)` 检查 `claims["temp"]` 是否为 `true`。`GetTempPermissions(claims)` 将 `claims["permissions"]` 从 `map[string]interface{}` 转换为 `map[string]bool`。

---

## 2. 完整认证决策树

当请求到达 `AuthMiddleware` 时，执行以下完整判断流程：

```mermaid
graph TD
    REQ["HTTP 请求到达"] --> SKIP{"路径前缀匹配\n/api/v1/auth /api/v1/wizard\n/login /wizard /health？"}
    SKIP -->|"是"| PASS["✅ 跳过认证\n直接放行"]
    SKIP -->|"否"| EXTRACT["提取 Token\n(Authorization 头 / Cookie)"]
    EXTRACT --> JWT{"JWT 存在\n且 ValidateJWT 成功？"}

    JWT -->|"✅ JWT 有效"| JWT_SET["设置 Context:\nusername / role / claims"]
    JWT_SET --> DONE["✅ 放行请求"]

    JWT -->|"❌"| APIKEY{"X-API-Key 头存在？"}
    APIKEY -->|"是"| APIVAL["遍历 api_keys bucket\nbcrypt 比对"]
    APIVAL --> APIMATCH{"匹配成功？"}
    APIMATCH -->|"✅"| API_SET["设置 Context:\nusername=apikey:<Name>\nrole / api_key_id\nallowed_repo_groups\nallowed_repos"]
    API_SET --> UPDATE_LU["更新 LastUsedAt"]
    UPDATE_LU --> DONE
    APIMATCH -->|"❌"| FAIL

    APIKEY -->|"否"| FAIL{"路径以 /api/ 开头？"}
    FAIL -->|"是"| A["返回 401 JSON\n{error, code}"]
    FAIL -->|"否"| B["重定向 /login"]

    subgraph 指纹层（可选，不阻断）
        F1["FingerprintMiddleware"] --> F2{"enabled？"}
        F2 -->|"否"| F_SKIP["跳过"]
        F2 -->|"是"| F3{"X-Fingerprint-Token\n或 Authorization: Fingerprint？"}
        F3 -->|"否"| F_SKIP
        F3 -->|"是"| F4["VerifyFingerprintToken"]
        F4 -->|"成功"| F5["设置 fingerprint_user\nfingerprint_verified"]
        F4 -->|"失败"| F_LOG["仅记录日志\n不阻断"]
    end
```

---

## 3. 三阶角色层次

角色系统采用严格的数值层级模型，定义在 `auth.go:173-191`。每个角色映射到一个整数级别，权限检查即为级别比较。

```go
roleHierarchy := map[string]int{
    "viewer":   1,
    "operator": 2,
    "admin":    3,
}

func HasPermission(role, required string) bool {
    userLevel := roleHierarchy[role]     // 当前角色级别
    requiredLevel := roleHierarchy[required] // 需求角色级别
    return userLevel >= requiredLevel      // 只有 >= 才通过
}
```

**角色能力表**

| 能力领域 | viewer (1) | operator (2) | admin (3) |
|----------|-----------|-------------|----------|
| PR 查看和浏览 | ✅ 完整 | ✅ 完整 | ✅ 完整 |
| PR 操作审批合并 | ❌ | ✅ 可配置 | ✅ 完整 |
| 仓库组/仓库访问 | ❌ | ✅ 可配置 | ✅ 完整 |
| 用户管理 | ❌ | ❌ | ✅ 完整 |
| 配置管理 | ❌ | ❌ | ✅ 完整 |
| 团队空间管理 | ❌ | ❌ | ✅ 完整 |
| 系统维护操作 | ❌ | ❌ | ✅ 完整 |

**角色层级语义**

- **viewer（1）**：只读角色。可以查看 PR、浏览队列、读取审计日志，但不能执行任何状态变更操作。适用于外部协作者或只读监控场景。
- **operator（2）**：操作角色。可以执行被授予的特定操作（审批、合并、关闭等），功能范围通过 `Permissions` 结构体细粒度控制。适用于日常 PR 维护人员。
- **admin（3）**：管理角色。拥有所有权限，绕过所有 `RequireRole`、`RequirePermission`、`RequireRepoGroupAccess`、`RequireRepoAccess`、`RequireSpaceAccess` 检查。适用于系统管理员。

**HasPermission 与 RequireRole 的协作**

`RequireRole(role)` 中间件在内部调用 `HasPermission(role, required)`。这意味着：
- `RequireRole("viewer")`：允许 viewer、operator、admin
- `RequireRole("operator")`：允许 operator 和 admin
- `RequireRole("admin")`：仅允许 admin

`RequireAnyRole("operator", "admin")` 则遍历列表，任一匹配即通过。

---

## 4. 七种细粒度权限

在角色层级之上，系统定义了七种操作级权限，用于在 operator 层面进行精细控制。这些权限定义在 `models` 包中，适用于 User 和 APIKey 两种身份。

### 权限定义

| 权限字段 | 对应操作 | APIKeyPerm 字段 | UserPerm 字段 |
|----------|---------|-----------------|---------------|
| `approve` | 审批 PR | `CanApprove` | `CanApprove` |
| `merge` | 合并/变基 PR | `CanMerge` | `CanMerge` |
| `close` | 关闭 PR | `CanClose` | `CanClose` |
| `reopen` | 重新打开 PR | `CanReopen` | `CanReopen` |
| `spam` | 标记为垃圾 | `CanSpam` | `CanSpam` |
| `manage_queue` | 管理合并队列 | `CanManageQueue` | `CanManageQueue` |
| `revert` | 回滚 PR | `CanRevert` | `CanRevert` |

### 权限检查完整流程

`RequirePermission(permField)` 中间件的完整检查逻辑，基于三种身份来源分三条路径：

```mermaid
flowchart TD
    START["RequirePermission(field)"] --> ADMIN{"role == admin？"}
    ADMIN -->|"是"| OK["✅ 通过"]
    ADMIN -->|"否"| IDENT{"当前用户身份类型？"}

    IDENT -->|"API Key\n(username 以 apikey: 开头)"| API_PATH
    IDENT -->|"Temp Token\n(claims.temp == true)"| TEMP_PATH
    IDENT -->|"常规 User"| USER_PATH

    subgraph API_PATH [API Key 路径]
        A1["从 Context 获取 api_key_id"] --> A2["db.GetAPIKey(id)"]
        A2 --> A3{"switch permField"}
        A3 --> A4{"对应 Permission\n字段为 true？"}
        A4 -->|"是"| OK
        A4 -->|"否"| DENY
    end

    subgraph TEMP_PATH [临时令牌路径]
        T1["auth.GetTempPermissions(claims)"] --> T2{"permField 存在\n且值为 true？"}
        T2 -->|"是"| OK
        T2 -->|"否"| DENY
    end

    subgraph USER_PATH [数据库用户路径]
        U1["db.Get(BucketUsers, username)"] --> U2["json.Unmarshal → User"]
        U2 --> U3{"switch permField"}
        U3 --> U4{"user.Permissions.\n对应字段为 true？"}
        U4 -->|"是"| OK
        U4 -->|"否"| DENY
    end

    DENY["❌ 403 权限不够"]
```

**每个权限的检查代码**（以 `approve` 为例的 API Key 和 User 路径）：

API Key 路径的 switch-case：
```go
case "approve":
    hasPerm = key.Permissions.CanApprove
case "merge":
    hasPerm = key.Permissions.CanMerge
// ... 其他权限
```

User 路径的 switch-case：
```go
case "approve":
    hasPerm = user.Permissions.CanApprove
// ...
```

临时令牌路径则直接通过 `auth.GetTempPermissions(claims)` 获取 map 后进行布尔判断。

### 权限配置示例

operator 角色的用户可以在用户管理界面（或通过 API）配置其 Permissions 结构体：

```json
{
  "can_approve": true,
  "can_merge": false,
  "can_close": true,
  "can_reopen": true,
  "can_spam": false,
  "can_manage_queue": true,
  "can_revert": false
}
```

---

## 5. 权限矩阵表

以下为角色 × 权限的完整交叉矩阵，展示每级角色默认拥有的功能：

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
| Team Space Management | ❌ | ❌ | ✅ |

"Configurable" 表示该权限可通过 `Permissions` 结构体的对应布尔字段单独启用或禁用。admin 拥有所有权限，且无法被 `Permissions` 限制。

---

## 6. 仓库组隔离

系统支持两级仓库隔离：仓库组级别和精确仓库级别。这两级隔离同时作用于 JWT 认证用户和 API Key。

### AllowedRepoGroups（仓库组级别）

`AllowedRepoGroups []string` 控制用户/API Key 可以访问哪些仓库组。语义：

- **空切片**：向后兼容模式，可以访问 **所有** 仓库组
- **非空切片**：只能访问列表中匹配的仓库组

### AllowedRepos（精确仓库级别）

`AllowedRepos []string` 在仓库组之上提供更细粒度的控制，格式为 `"owner/repo"`。语义：

- **空切片**：可以访问仓库组内 **所有** 仓库
- **非空切片**：只能访问列表中匹配的精确仓库

### RequireRepoGroupAccess 完整流程

```mermaid
flowchart TD
    START["RequireRepoGroupAccess()"] --> R{"当前角色 == admin？"}
    R -->|"是"| PASS["✅ 通过"]
    R -->|"否"| RG{"repo_group URL 参数为空？"}
    RG -->|"是"| PASS
    RG -->|"否"| CTX{"Context 中有\nallowed_repo_groups？\n(API Key 来源)"}
    CTX -->|"是"| CTX_IT["遍历 allowed_repo_groups"]
    CTX_IT --> CTX_M{"repo_group 在其中？"}
    CTX_M -->|"是"| PASS
    CTX_M -->|"否"| DENY_RG["❌ 403\n无权访问仓库组"]

    CTX -->|"否"| DB_LOAD["从 DB 加载 User"]
    DB_LOAD --> EMPTY{"user.AllowedRepoGroups\n为空？"}
    EMPTY -->|"是"| PASS
    EMPTY -->|"否"| DB_IT["遍历 user.AllowedRepoGroups"]
    DB_IT --> DB_M{"repo_group 在其中？"}
    DB_M -->|"是"| PASS
    DB_M -->|"否"| DENY_RG
```

### RequireRepoAccess 完整流程

`RequireRepoAccess()` 执行类似的逻辑，但匹配的是精确仓库名。它通过 `resolveRepoFromRequest(c)` 从请求上下文中解析当前 PR 的 `"owner/repo"` 字符串：

```mermaid
flowchart TD
    START["RequireRepoAccess()"] --> R{"role == admin？"}
    R -->|"是"| PASS
    R -->|"否"| CTX{"Context 中有 allowed_repos？\n(API Key 来源)"}
    CTX -->|"是"| RESOLVE_A["resolveRepoFromRequest"]
    RESOLVE_A --> EMPTY_A{"allowed_repos 为空？"}
    EMPTY_A -->|"是"| PASS
    EMPTY_A -->|"否"| IT_A["遍历 allowed_repos"]
    IT_A --> M_A{"resolvedRepo\n在列表中？"}
    M_A -->|"是"| PASS
    M_A -->|"否"| DENY

    CTX -->|"否"| DB["从 DB 加载 User"]
    DB --> EMPTY_U{"user.AllowedRepos\n为空？"}
    EMPTY_U -->|"是"| PASS
    EMPTY_U -->|"否"| RESOLVE_U["resolveRepoFromRequest"]
    RESOLVE_U --> IT_U["遍历 user.AllowedRepos"]
    IT_U --> M_U{"owner/repo\n在列表中？"}
    M_U -->|"是"| PASS
    M_U -->|"否"| DENY

    DENY["❌ 403\n无权访问仓库"]
```

### 仓库组隔离交互示例

考虑以下配置：

```yaml
# User / API Key 配置
allowed_repo_groups: ["team-a", "team-b"]
allowed_repos: ["team-a/frontend", "team-a/api"]
```

- 用户可访问仓库组 `team-a` 和 `team-b`
- 在 `team-a` 组中，只能访问 `frontend` 和 `api` 两个仓库
- `team-a` 组中的 `mobile` 仓库不可访问
- `team-b` 组中的所有仓库都可以访问（AllowedRepos 空 = 全部）

---

## 7. 团队空间访问控制

`RequireSpaceAccess()` 在仓库组隔离之上提供第三层控制——团队空间维度。一个空间可以拥有多个仓库组，用户必须显式加入空间才能访问其仓库组。

**检查流程**

```mermaid
flowchart TD
    START["RequireSpaceAccess()"] --> R{"role == admin？"}
    R -->|"是"| PASS["✅ 通过"]
    R -->|"否"| U{"username 存在？"}
    U -->|"否"| UNAUTH["401 Unauthorized"]
    U -->|"是"| RG{"repo_group 参数空？"}
    RG -->|"是"| PASS
    RG -->|"否"| CFG{"config.Current() 存在？"}
    CFG -->|"否"| PASS
    CFG -->|"是"| GROUP{"GetRepoGroupByName\n仓库组存在？"}
    GROUP -->|"否"| PASS
    GROUP -->|"是"| SPACES["db.ListTeamSpaces()"]
    SPACES --> SP_EXIST{"有团队空间？"}
    SP_EXIST -->|"否"| PASS
    SP_EXIST -->|"是"| LOOP["遍历 spaces\n检查每个 space.RepoGroups"]
    LOOP --> IN{"当前 repo_group\n在 space.RepoGroups 中？"}
    IN -->|"否"| NEXT["检查下一个 space"]
    NEXT --> LOOP
    IN -->|"是"| MEMBERS["db.GetSpaceMembers(space.Name)"]
    MEMBERS --> MEMBER{"username 在成员列表中？"}
    MEMBER -->|"是"| SET["设置 space_name\n和 space_role 到 Context"]
    SET --> PASS
    MEMBER -->|"否"| DENY_SPACE["❌ 403\n不属于此空间"]

    LOOP --> ALL_CHECKED["所有 space 检查完毕\n仍未匹配"]
    ALL_CHECKED --> PASS
```

**关键设计要点**

1. **admin 绕过**：admin 角色用户无需空间成员关系即可访问所有仓库组
2. **无空间时的降级**：如果没有团队空间被创建，该中间件直接通过（向后兼容）
3. **仓库组不存在时的降级**：如果请求的仓库组不存在于配置中，直接通过
4. **空间归属的判断**：从 `db.ListTeamSpaces()` 获取所有空间，逐一检查请求的仓库组是否属于该空间的 `RepoGroups` 列表
5. **成员验证**：调用 `db.GetSpaceMembers(space.Name)` 获取空间成员列表，匹配 username
6. **上下文注入**：成功时将 `space_name` 和 `space_role` 注入 gin.Context，供后续处理函数使用

**空间与仓库组的关系**

```mermaid
erDiagram
    TeamSpace {
        string Name
        string[] RepoGroups
    }
    SpaceMember {
        string Username
        string Role
    }
    RepoGroup {
        string Name
        string[] Repos
    }

    TeamSpace ||--o{ SpaceMember : contains
    TeamSpace ||--o{ RepoGroup : owns
    RepoGroup ||--o{ Repo : has
```

---

## 8. 中间件链编排

实际请求的处理是多个中间件组合使用的结果。以下是 API 路由上典型的中间件链完整流程：

```mermaid
graph LR
    REQ["请求"] --> AM["AuthMiddleware\nJWT / API Key 认证"]
    AM --> FM["FingerprintMiddleware\n（可选，不阻断）"]
    FM --> RA["RequireAuth\n确保已认证"]
    RA --> RR["RequireRole(viewer)\n最低角色要求"]
    RR --> RRG["RequireRepoGroupAccess\n仓库组隔离"]
    RRG --> RRA["RequireRepoAccess\n精确仓库隔离"]
    RRA --> RSA["RequireSpaceAccess\n团队空间准入"]
    RSA --> RP["RequirePermission\n细粒度操作权限"]
    RP --> HANDLER["请求处理函数"]
```

### 各中间件的职责

| 中间件 | 检查内容 | 失败响应 | 适用场景 |
|--------|---------|----------|----------|
| `AuthMiddleware` | JWT 签名 + 过期 + API Key 匹配 | 401 / 重定向登录 | 所有需认证路由 |
| `FingerprintMiddleware` | 指纹令牌签名 + 有效期 | 仅日志，不阻断 | 设备识别场景 |
| `RequireAuth` | username 存在于 Context | 401 | 已认证路由保护 |
| `RequireRole(x)` | HasPermission(user.role, x) | 403 | 角色授权路由 |
| `RequireAnyRole(x,y,z)` | HasPermission 任一为 true | 403 | 多角色路由 |
| `RequireRepoGroupAccess` | 仓库组白名单 | 403 | 仓库组隔离路由 |
| `RequireRepoAccess` | 精确仓库白名单 | 403 | 精确仓库隔离路由 |
| `RequireSpaceAccess` | 团队空间成员 | 403 | 空间隔离路由 |
| `RequirePermission(x)` | 三种来源的权限检查 | 403 | 操作权限路由 |

### 路由组合示例

以 PR 审批为例，实际的路由注册如下：

```go
router.PUT("/api/v1/repo/:repo_group/pr/:pr_id/approve",
    AuthMiddleware(),
    RequireAuth(),
    RequireRole("operator"),
    RequireRepoGroupAccess(),
    RequireRepoAccess(),
    RequireSpaceAccess(),
    RequirePermission("approve"),
    ApprovePRHandler,
)
```

### 完整检查流程 mermaid 展开

```mermaid
flowchart TD
    REQ["PUT /api/v1/repo/team-a/pr/42/approve"] --> AM["AuthMiddleware"]
    AM --> AM_JWT{"JWT 有效？"}
    AM_JWT -->|"是"| AM_OK["username=alice\nrole=operator"]
    AM_JWT -->|"否"| AM_API{"API Key 有效？"}
    AM_API -->|"是"| AM_OK["username=apikey:ci\nrole=operator\nallowed_repos=[...]"]
    AM_API -->|"否"| AM_401["401"]

    AM_OK --> RA["RequireAuth"]
    RA --> RA_OK{"username 存在？"}
    RA_OK -->|"是"| RR["RequireRole(operator)"]
    RA_OK -->|"否"| RA_401["401"]
    RR --> RR_OK{"HasPermission(\nuser.role, 'operator')？"}
    RR_OK -->|"operator ≥ operator\n✅"| RRG["RequireRepoGroupAccess"]
    RR_OK -->|"否"| RR_403["403"]

    RRG --> RRG_ADMIN{"role == admin？"}
    RRG_ADMIN -->|"否"| RRG_ALLOWED{"allowed_repo_groups\n匹配 team-a？"}
    RRG_ALLOWED -->|"是"| RRA["RequireRepoAccess"]
    RRG_ALLOWED -->|"否"| RRG_DB["从 DB 加载 User"]
    RRG_DB --> RRG_DB_EMPTY{"AllowedRepoGroups\n为空？"}
    RRG_DB_EMPTY -->|"否"| RRG_ITER{"team-a 在列表中？"}
    RRG_ITER -->|"是"| RRA
    RRG_ITER -->|"否"| RRG_403["403\n无权访问仓库组"]
    RRG_DB_EMPTY -->|"是"| RRA
    RRG_ADMIN -->|"是"| RRA

    RRA --> RRA_ADMIN{"role == admin？"}
    RRA_ADMIN -->|"否"| RRA_RESOLVE["resolveRepoFromRequest\n→ team-a/frontend"]
    RRA_RESOLVE --> RRA_ALLOWED{"AllowedRepos\n包含 team-a/frontend？"}
    RRA_ALLOWED -->|"是"| RSA["RequireSpaceAccess"]
    RRA_ALLOWED -->|"否"| RRA_DB["从 DB 加载 User"]
    RRA_DB --> RRA_DB_EMPTY{"AllowedRepos\n为空？"}
    RRA_DB_EMPTY -->|"否"| RRA_ITER{"team-a/frontend\n在列表中？"}
    RRA_ITER -->|"是"| RSA
    RRA_ITER -->|"否"| RRA_403["403\n无权访问仓库"]
    RRA_DB_EMPTY -->|"是"| RSA
    RRA_ADMIN -->|"是"| RSA

    RSA --> RSA_ADMIN{"role == admin？"}
    RSA_ADMIN -->|"否"| RSA_SPACES["List team spaces"]
    RSA_SPACES --> RSA_IN{"team-a 属于\n某个 space？"}
    RSA_IN -->|"是"| RSA_MEMBER{"alice 是 space 成员？"}
    RSA_MEMBER -->|"是"| RP["RequirePermission(approve)"]
    RSA_MEMBER -->|"否"| RSA_403["403\n不属于此空间"]
    RSA_IN -->|"否"| RP
    RSA_ADMIN -->|"是"| RP

    RP --> RP_ADMIN{"role == admin？"}
    RP_ADMIN -->|"否"| RP_ID{"身份类型？"}
    RP_ID -->|"API Key"| RP_API["检查 key.Permissions.CanApprove"]
    RP_ID -->|"Temp Token"| RP_TEMP["检查 temp perms['approve']"]
    RP_ID -->|"User"| RP_USER["检查 user.Permissions.CanApprove"]
    RP_API -->|"true"| OK["✅ 调用 ApprovePRHandler"]
    RP_TEMP -->|"true"| OK
    RP_USER -->|"true"| OK
    RP_API -->|"false"| RP_403["403 权限不够"]
    RP_TEMP -->|"false"| RP_403
    RP_USER -->|"false"| RP_403
    RP_ADMIN -->|"是"| OK
```

### 跳过路径

某些路径绕过 `AuthMiddleware` 的认证检查：

| 路径前缀 | 用途 |
|----------|------|
| `/api/v1/auth` | 认证端点（登录、注册、令牌管理） |
| `/api/v1/wizard` | 初始化向导 |
| `/login` | 登录页面 |
| `/wizard` | 向导页面 |
| `/health` | 健康检查端点 |

这些路径在 `AuthMiddleware` 中通过前缀匹配跳过，直接放行。
