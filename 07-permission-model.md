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

---

## 9. JWT 令牌生成与验证完整流程图

以下 mermaid 图完整展示了 JWT 令牌从签发到验证再到吊销的全生命周期：

```mermaid
flowchart TD
    subgraph 签发阶段
        S1["用户提交用户名 + 密码"] --> S2["auth.CheckPassword<br/>bcrypt 比对"]
        S2 --> S3{"密码正确？"}
        S3 -->|"是"| S4["auth.GenerateJWT(username, role)"]
        S4 --> S5["构造 jwt.MapClaims:<br/>username, role, exp, iat"]
        S5 --> S6["jwt.NewWithClaims(HS256)"]
        S6 --> S7["token.SignedString(jwtSecret)"]
        S7 --> S8["返回 token 字符串<br/>设置 asika_token cookie"]
        S3 -->|"否"| S9["返回 401"]
    end

    subgraph 验证阶段
        V1["请求到达 AuthMiddleware"] --> V2{"Authorization: Bearer<br/>是否存在？"}
        V2 -->|"是"| V3["extractToken → token 字符串"]
        V2 -->|"否"| V4{"asika_token cookie<br/>是否存在？"}
        V4 -->|"是"| V3
        V4 -->|"否"| V_DONE["跳转到 API Key 验证"]
        V3 --> V5["jwt.Parse(token, keyFunc)"]
        V5 --> V6{"签名算法 = HS256？"}
        V6 -->|"否"| V_BAD["jwt.ErrSignatureInvalid"]
        V6 -->|"是"| V7["验证 HMAC 签名"]
        V7 --> V8{"签名有效？"}
        V8 -->|"否"| V_BAD
        V8 -->|"是"| V9{"exp 未过期？"}
        V9 -->|"否"| V_BAD
        V9 -->|"是"| V10["提取 claims (jwt.MapClaims)"]
        V10 --> V11["黑名单检查"]
        V11 --> V12{"token 在黑名单中？"}
        V12 -->|"是"| V_BAD
        V12 -->|"否"| V13["✅ 设置 Context:<br/>username, role, claims"]
        V13 --> V14["放行请求"]
        V_BAD --> V15["返回 401<br/>invalid token"]
    end

    subgraph 黑名单管理
        B1["用户调用 POST /logout"] --> B2["BlacklistToken(token)"]
        B2 --> B3["map[token] = time.Now()"]
        B3 --> B4["清除 asika_token cookie"]
        B4 --> B5["每小时执行 CleanupBlacklist"]
        B5 --> B6{"现在 - 加入时间<br/>> 2 × tokenExpiry？"}
        B6 -->|"是"| B7["从黑名单删除"]
        B6 -->|"否"| B8["保留"]
    end
```

**JWT 令牌验证的五个检查层次：**

| 层次 | 检查内容 | 失败后果 | 绕过方式 |
|------|---------|---------|---------|
| 1. 令牌存在性 | Authorization 头或 Cookie | 401 Missing token | — |
| 2. 签名算法 | `token.Method == HS256` | 401 Signature Invalid | — |
| 3. HMAC 签名 | `jwtSecret` 验证 | 401 Signature Invalid | — |
| 4. 过期时间 | `exp` 声明 vs 当前时间 | 401 Token expired | 重新登录 |
| 5. 黑名单 | `blacklist[token]` 存在性 | 401 Token revoked | 重新登录 |

**密钥管理要点：**
- JWT 密钥在首次配置向导中自动生成（随机 32 字节 hex 字符串）
- 密钥存储在配置文件中，重启后不变
- 所有令牌使用同一对称密钥，无 refresh token 机制
- 密钥变更后，所有已签发的令牌立即失效

---

## 10. API Key 验证流程（含允许仓库组检查）

API Key 验证在 JWT 验证失败后作为 fallback 执行。其核心流程涉及双重哈希验证和仓库组匹配：

```mermaid
flowchart TD
    START["AuthMiddleware: JWT 验证失败"] --> EXTRACT["从 X-API-Key 请求头<br/>提取 API Key"]
    EXTRACT --> EMPTY{"X-API-Key 为空？"}
    EMPTY -->|"是"| SKIP["跳过 API Key 验证<br/>返回 401"]
    EMPTY -->|"否"| HASH1["使用 hmac-short 秘密<br/>计算输入 key 的 HMAC"]
    HASH1 --> ITER["遍历 api_keys bucket"]

    subgraph 逐条比对
        ITER --> NEXT["下一条 API Key 记录"]
        NEXT --> HASH2["从 DB 记录中读取 key_hash<br/>(bcrypt hash)"]
        HASH2 --> HMAC_MATCH{"HMAC 预检查<br/>匹配？"}
        HMAC_MATCH -->|"否"| AGN["还有下一条？"]
        HMAC_MATCH -->|"是"| BCRYPT["bcrypt.CompareHashAndPassword<br/>(完整验证)"]
        BCRYPT --> MATCH{"bcrypt 匹配？"}
        MATCH -->|"否"| AGN
        MATCH -->|"是"| FOUND["✅ 找到匹配的 API Key"]
        AGN -->|"否"| NFOUND["❌ 未找到匹配"]
    end

    FOUND --> SET_CTX["设置 Context 字段"]
    SET_CTX --> SET1["username = apikey:<Name>"]
    SET1 --> SET2["role = key.Role"]
    SET2 --> SET3["api_key_id = key.ID"]
    SET3 --> SET4["allowed_repo_groups = key.AllowedRepoGroups"]
    SET4 --> SET5["allowed_repos = key.AllowedRepos"]
    SET5 --> UPDATE_LU["更新 key.LastUsedAt = now()"]
    UPDATE_LU --> DB_SAVE["db.PutAPIKey(key)"]
    DB_SAVE --> PASS["✅ 放行请求"]

    NFOUND --> FAIL["返回 401<br/>invalid API Key"]
```

**API Key 的双重哈希验证机制详解：**

`AuthMiddleware` 首先对比 HMAC 预检查哈希（快速过滤，O(1)），命中后再执行完整的 bcrypt 比对（O(n) 防碰撞）。这种设计平衡了安全性和性能：

```go
// 简化示意
func ValidateAPIKey(inputKey string) *models.APIKey {
    hmacShort := hmacSha256("asika-apikey-hmac-v1", inputKey)
    ForEachAPIKey(func(key *models.APIKey) {
        if key.KeyHMAC == hmacShort {            // O(1) 预检查
            if bcrypt.Compare(inputKey, key.Key) { // O(n) 完整验证
                return key
            }
        }
    })
    return nil
}
```

**API Key 的用户名前缀约定：**

| 前缀 | 含义 | 审计日志显示 |
|------|------|------------|
| `apikey:` + Name | API Key 发起的请求 | `apikey:ci-bot` |
| 无前缀 | 常规用户请求 | `alice` |

代码中通过 `strings.HasPrefix(uname, "apikey:")` 判断请求是否来自 API Key。这一判断在以下位置使用：

1. **RequirePermission**：API Key 直接从 `key.Permissions` 读取权限，而非从 DB 加载 User
2. **审计日志**：操作者记录为 `apikey:<Name>`，便于区分人工操作和自动化操作
3. **仓库组检查**：API Key 的 `AllowedRepoGroups` 从 Context 直接读取，而非从 DB 加载

**API Key 的 AllowedRepoGroups 检查流程（在 RequireRepoGroupAccess 中间件中）：**

```mermaid
flowchart TD
    START["RequireRepoGroupAccess()"] --> ADMIN{"role == admin？"}
    ADMIN -->|"是"| PASS["✅ 通过"]
    ADMIN -->|"否"| RGP{"URL 参数 repo_group<br/>是否为空？"}
    RGP -->|"是"| PASS
    RGP -->|"否"| CTX{"Context 中<br/>allowed_repo_groups<br/>是否存在？"}
    
    CTX -->|"是 (API Key)"| API_GROUPS{"key.AllowedRepoGroups<br/>长度 > 0？"}
    API_GROUPS -->|"否（空=全部允许）"| PASS
    API_GROUPS -->|"是"| API_ITER["遍历 key.AllowedRepoGroups"]
    API_ITER --> API_MATCH{"repo_group<br/>匹配任一？"}
    API_MATCH -->|"是"| PASS
    API_MATCH -->|"否"| DENY["❌ 403<br/>无权访问仓库组"]

    CTX -->|"否 (JWT User)"| DB_LOAD["从 DB 加载 User"]
    DB_LOAD --> DB_EMPTY{"User.AllowedRepoGroups<br/>为空？"}
    DB_EMPTY -->|"是（空=全部允许）"| PASS
    DB_EMPTY -->|"否"| DB_ITER["遍历 User.AllowedRepoGroups"]
    DB_ITER --> DB_MATCH{"repo_group<br/>匹配任一？"}
    DB_MATCH -->|"是"| PASS
    DB_MATCH -->|"否"| DENY
```

**关键边界情况：**

1. **空切片 = 全部允许**：`AllowedRepoGroups` 和 `AllowedRepos` 的空切片语义是"无限制"而非"无权限"，这是为了向后兼容已有配置
2. **URL 参数空时跳过**：如果请求路径中没有 `repo_group` 参数（如 `/api/v1/stats`），仓库组检查跳过
3. **admin 完全绕过**：admin 角色跳过所有仓库组/仓库级检查，这是通过 `HasPermission` 的 `userLevel >= requiredLevel` 隐式保证的

---

## 11. 指纹认证令牌格式解析

指纹令牌是轻量级设备标识机制，以下 mermaid 图详细解析其令牌格式和验证过程：

### 令牌格式

```mermaid
graph LR
    subgraph 令牌结构
        TOKEN["a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6:7c6b5a4e3d2f1a0b9c8d7e6f5a4b3c2d1e0f1a2b3c4d5e6f7a8b9c0d1e2f"]
        TOKEN --> ID["id 部分（前半）<br/>32 字符 hex"]
        TOKEN --> COLON["冒号分隔符"]
        TOKEN --> HMAC["HMAC 部分（后半）<br/>64 字符 hex"]
    end

    subgraph ID 构造
        ID_BYTES["16 字节随机值"] --> ID_HEX["hex 编码 → 32 字符"]
        ID_HEX --> TS1["前 8 字节：UnixNano<br/>(time.Now().UnixNano())"]
        ID_HEX --> TS2["后 8 字节：Unix 秒<br/>(time.Now().Unix())"]
    end

    subgraph HMAC 构造
        HMAC_INPUT["HMAC-SHA256 输入"] --> H1["username（从 JWT 获取）"]
        HMAC_INPUT --> H2["冒号 ':'"]
        HMAC_INPUT --> H3["id（上述 32 字符）"]
        HMAC_INPUT --> H4["冒号 ':'"]
        HMAC_INPUT --> H5["expiresAt（Unix 时间戳字符串）"]
        H1 --> MAC["hmac.New(sha256.New, fingerprintSecret)"]
        H2 --> MAC
        H3 --> MAC
        H4 --> MAC
        H5 --> MAC
        MAC --> MAC_RES["32 字节 HMAC"]
        MAC_RES --> MAC_HEX["hex 编码 → 64 字符"]
    end
```

### 生成与验证流程

```mermaid
flowchart TD
    subgraph 生成
        G1["GenerateFingerprintToken(username)"] --> G2{"fingerprintSecret<br/>已初始化？"}
        G2 -->|"否"| G_ERR["返回 error"]
        G2 -->|"是"| G3["generateFingerprintID()<br/>→ 16 字节随机 hex"]
        G3 --> G4["expiresAt = now + expiry"]
        G4 --> G5["内存存储:<br/>fingerprints[id] = {username, expiresAt}"]
        G5 --> G6["HMAC-SHA256(secret, username:id:expiresAt)"]
        G6 --> G7["返回 id:hmac<br/>格式的令牌字符串"]
    end

    subgraph 验证
        V1["VerifyFingerprintToken(token)"] --> V2{"fingerprintSecret<br/>已初始化？"}
        V2 -->|"否"| V_ERR
        V2 -->|"是"| V3["strings.SplitN(token, ':', 2)"]
        V3 --> V4{"parts 长度 == 2？"}
        V4 -->|"否"| V_ERR_FMT["返回 error: invalid format"]
        V4 -->|"是"| V5["id = parts[0], sig = parts[1]"]
        V5 --> V6["从内存 map 查询 id"]
        V6 --> V7{"id 存在？"}
        V7 -->|"否"| V_ERR_NF["返回 error: not found"]
        V7 -->|"是"| V8{"now < expiresAt？"}
        V8 -->|"否"| V9["InvalidateFingerprint(id)<br/>删除过期条目"]
        V9 --> V_ERR_EXP["返回 error: expired"]
        V8 -->|"是"| V10["重新计算 HMAC:<br/>HMAC-SHA256(secret, entry.Username:id:entry.ExpiresAt)"]
        V10 --> V11{"hmac.Equal(sig, expected)？"}
        V11 -->|"否"| V_ERR_SIG["返回 error: invalid signature"]
        V11 -->|"是"| V12["返回 entry.Username"]
        V_ERR --> V_ERR_SYS["返回 error: not initialized"]
    end

    subgraph FingerprintMiddleware
        M1["FingerprintMiddleware"] --> M2{"fingerprint_enabled？"}
        M2 -->|"否"| M_SKIP["跳过（no-op）"]
        M2 -->|"是"| M3["提取令牌:<br/>X-Fingerprint-Token 头<br/>或 Authorization: Fingerprint"]
        M3 --> M4{"令牌存在？"}
        M4 -->|"否"| M_SKIP
        M4 -->|"是"| M5["auth.VerifyFingerprintToken(token)"]
        M5 --> M6{"验证成功？"}
        M6 -->|"是"| M7["设置 Context:<br/>fingerprint_user = username<br/>fingerprint_verified = true"]
        M6 -->|"否"| M8["仅记录警告日志<br/>slog.Warn(...)"]
        M7 --> M_CONT["继续处理请求"]
        M8 --> M_CONT
        M_SKIP --> M_CONT
    end
```

### 指纹令牌与 JWT 的关系

| 特性 | JWT 令牌 | 指纹令牌 |
|------|---------|---------|
| 签名算法 | HS256（HMAC-SHA256） | HMAC-SHA256 |
| 存储位置 | 无状态（仅在 JWT 中） | 有状态（内存 map） |
| 会话绑定 | 每次请求携带 | 设备和用户绑定 |
| 过期策略 | `exp` 声明 | expiresAt 时间戳 |
| 撤销 | 黑名单 map（内存） | 删除 map 条目 |
| 跨服务使用 | 是（共享密钥即可） | 否（单一进程内存） |
| 是否阻断请求 | 是（验证失败则 401） | 否（静默失败，仅日志） |

---

## 12. 中间件链完整检查序列图

以下 sequence diagram 展示从 `RequireRole` 到 `RequireSpaceAccess` 的完整链式检查过程，以一个 operator 角色用户请求批准 PR 为例：

```mermaid
sequenceDiagram
    participant C as 客户端
    participant RR as RequireRole("viewer")
    participant RAR as RequireAnyRole
    participant RPG as RequireRepoGroupAccess
    participant RPA as RequireRepoAccess
    participant RSA as RequireSpaceAccess
    participant RP as RequirePermission("approve")
    participant H as 处理函数

    C->>RR: 请求 /api/v1/repos/team-a/prs/42/approve

    RR->>RR: c.Get("role") → "operator"
    RR->>RR: auth.HasPermission("operator", "viewer")
    Note over RR: roleHierarchy["operator"]=2 ≥ roleHierarchy["viewer"]=1 ✅
    RR->>RAR: c.Next()

    RAR->>RAR: c.Get("role") → "operator"
    RAR->>RAR: auth.HasPermission("operator", "viewer")? ✅
    Note over RAR: 任一角色匹配即可
    RAR->>RPG: c.Next()

    RPG->>RPG: c.Get("role") == "admin"? 否 (operator)
    RPG->>RPG: c.Param("repo_group") = "team-a"
    RPG->>RPG: c.Get("allowed_repo_groups")? 无 (JWT 用户)
    RPG->>RPG: db.Get(BucketUsers, "alice")
    RPG->>RPG: user.AllowedRepoGroups = ["team-a", "team-b"]
    RPG->>RPG: "team-a" 在列表中? ✅
    RPG->>RPA: c.Next()

    RPA->>RPA: c.Get("role") == "admin"? 否
    RPA->>RPA: c.Get("allowed_repos")? 无
    RPA->>RPA: db.Get(BucketUsers, "alice")
    RPA->>RPA: user.AllowedRepos = [] (空=全部允许)
    RPA->>RSA: c.Next()

    RSA->>RSA: c.Get("role") == "admin"? 否
    RSA->>RSA: c.Get("username") → "alice"
    RSA->>RSA: c.Param("repo_group") = "team-a"
    RSA->>RSA: config.Current() 存在
    RSA->>RSA: config.GetRepoGroupByName("team-a") 存在
    RSA->>RSA: db.ListTeamSpaces()
    RSA->>RSA: 找到 space: {Name: "frontend-team", RepoGroups: ["team-a", "team-b"]}
    RSA->>RSA: "team-a" 在 space.RepoGroups? ✅
    RSA->>RSA: db.GetSpaceMembers("frontend-team")
    RSA->>RSA: "alice" 在成员列表? ✅
    RSA->>RSA: c.Set("space_name", "frontend-team")
    RSA->>RSA: c.Set("space_role", "space_viewer")
    RSA->>RP: c.Next()

    RP->>RP: c.Get("role") == "admin"? 否
    RP->>RP: c.Get("username") → apikey:? 否 (普通用户)
    RP->>RP: c.Get("claims") → 存在
    RP->>RP: auth.IsTempToken(claims)? 否
    RP->>RP: db.Get(BucketUsers, "alice")
    RP->>RP: user.Permissions.CanApprove? ✅
    RP->>H: c.Next()

    H->>H: ApprovePR handler 执行
    H-->>C: 200 OK
```

**各中间件的执行顺序和通关条件：**

| 顺序 | 中间件 | 通关条件 | 失败原因示例 |
|------|--------|---------|------------|
| 1 | RequireRole("viewer") | `auth.HasPermission(userRole, "viewer") == true` | 未设置 role / 角色未知 |
| 2 | RequireAnyRole(...) | 任一 `HasPermission(userRole, r) == true` | 所有指定角色都不匹配 |
| 3 | RequireRepoGroupAccess | admin / group 为空 / AllowedRepoGroups 包含目标 | 仓库组不在白名单中 |
| 4 | RequireRepoAccess | admin / AllowedRepos 包含解析后的 owner/repo | 精确仓库不在白名单中 |
| 5 | RequireSpaceAccess | admin / 无空间 / repo_group 不属于任何空间 / 用户是空间成员 | 非空间成员 |
| 6 | RequirePermission | admin / API Key 有对应权限 / temp token 有对应权限 / User 有对应权限 | 所有路径均无权限 |

---

## 13. 各中间件详细说明

### 13.1 RequireRole 中间件

**位置**: `daemon/server/middleware.go:142-159`

```go
func RequireRole(role string) gin.HandlerFunc {
    return func(c *gin.Context) {
        userRole, exists := c.Get("role")
        if !exists {
            c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "code": 401})
            c.Abort()
            return
        }
        if !auth.HasPermission(userRole.(string), role) {
            c.JSON(http.StatusForbidden, gin.H{"error": "权限不够", "code": 403})
            c.Abort()
            return
        }
        c.Next()
    }
}
```

**检查逻辑：**
1. 从 gin.Context 中提取 `role` 字段，该字段由 `AuthMiddleware`（JWT 的 `claims["role"]` 或 API Key 的 `key.Role`）设置
2. 如果 role 不存在，返回 401（表示未认证）
3. 调用 `auth.HasPermission(userRole, requiredRole)` 比较角色层级
4. 如果比较失败（用户角色级别低于要求），返回 403（权限不够）

**边界情况：**
- **role 不存在**：如果请求到达此中间件时 `AuthMiddleware` 未设置 role（理论上不应发生），返回 401
- **角色名无效**：`HasPermission` 中的 `roleHierarchy` map 只包含 viewer/operator/admin 三个键，未知角色返回 false
- **空字符串角色**：`GetUserRole(claims)` 在 role 不存在时返回 `""`，导致 `roleHierarchy[""]` 返回 0，所有比较都返回 false

**业务用途：** 这是 Asika 中最基础的授权中间件，用于路由组的入口级别控制。例如：
- `/api/v1/apikeys` 使用 `RequireRole("admin")` 确保只有管理员可以管理 API 密钥
- `/api/v1/repos/:repo_group/prs` 使用 `RequireAnyRole("viewer", "operator", "admin")` 确保至少是 viewer

### 13.2 RequireAnyRole 中间件

**位置**: `daemon/server/middleware.go:422-441`

**检查逻辑：**
1. 从 Context 获取 `role`
2. 遍历提供的角色列表，对每个角色调用 `auth.HasPermission(userRole, targetRole)`
3. 只要任意一个返回 true，立即放行
4. 全部不匹配则返回 403

**与 RequireRole 的对比：**

| 特性 | RequireRole | RequireAnyRole |
|------|------------|---------------|
| 参数 | 单个角色 | 可变参数列表 |
| 匹配逻辑 | `HasPermission(role, required)` | 任一 `HasPermission(role, r)` 为 true |
| 典型用法 | admin-only 路由 | 多角色共享路由 |
| 代码示例 | `RequireRole("admin")` | `RequireAnyRole("viewer", "operator", "admin")` |

**边界情况：**
- **空角色列表**：如果传入 `RequireAnyRole()` 无参数，循环不会执行，直接返回 403
- **角色不存在**：同 RequireRole，未知角色导致 `HasPermission` 返回 false
- **admin 角色**：admin 的级别为 3，`HasPermission` 对所有 viewer/operator 要求都返回 true

### 13.3 RequirePermission 中间件

**位置**: `daemon/server/middleware.go:446-554`

这是 Asika 中最复杂的中间件，支持三种身份来源的权限检查：

```mermaid
flowchart TD
    START["RequirePermission(field)"] --> ADMIN{"role == admin？"}
    ADMIN -->|"是"| OK["✅ 通过"]

    ADMIN -->|"否"| APIKEY{"username 前缀<br/>'apikey:'？"}
    APIKEY -->|"是"| AK_PATH["API Key 路径"]
    AK_PATH --> AK_ID["c.Get('api_key_id')"]
    AK_ID --> AK_DB["db.GetAPIKey(id)"]
    AK_DB --> AK_SWITCH["switch(permField)"]
    AK_SWITCH --> AK_CHECK{"key.Permissions.<Field><br/>== true？"}
    AK_CHECK -->|"是"| OK
    AK_CHECK -->|"否"| DENY["❌ 403"]

    APIKEY -->|"否"| TEMP{"claims 存在且<br/>auth.IsTempToken(claims)？"}
    TEMP -->|"是"| TP_PATH["临时令牌路径"]
    TP_PATH --> TP_PERMS["auth.GetTempPermissions(claims)"]
    TP_PERMS --> TP_CHECK{"permField 在 map 中<br/>且值为 true？"}
    TP_CHECK -->|"是"| OK
    TP_CHECK -->|"否"| DENY

    TEMP -->|"否"| USER_PATH["数据库用户路径"]
    USER_PATH --> U_GET["db.Get(BucketUsers, username)"]
    U_GET --> U_UNMARSHAL["json.Unmarshal → User"]
    U_UNMARSHAL --> U_SWITCH["switch(permField)"]
    U_SWITCH --> U_CHECK{"user.Permissions.<Field><br/>== true？"}
    U_CHECK -->|"是"| OK
    U_CHECK -->|"否"| DENY
```

**检查优先级：admin 绕过 → API Key → 临时令牌 → 数据库用户**

**边界情况：**
- **admin 绕过**：这是最优先的检查，admin 角色跳过所有权限比较
- **API Key 加载失败**：如果 `db.GetAPIKey(id)` 返回错误（如 key 已被删除），fallthrough 到 403
- **临时令牌权限 map 为空**：`GetTempPermissions` 返回 nil，for-range 不会执行，进入数据库用户路径
- **数据库用户不存在**：`db.Get(BucketUsers, username)` 返回错误，返回 403
- **未知 permField**：switch default 设置 `hasPerm = false`，返回 403

### 13.4 RequireRepoGroupAccess 中间件

**位置**: `daemon/server/middleware.go:164-230`

**检查逻辑：**
1. admin 直接通过
2. `repo_group` URL 参数为空时跳过（非仓库组相关端点）
3. 优先检查 Context 中的 `allowed_repo_groups`（API Key 来源）
4. 如果 `allowed_repo_groups` 不存在（JWT 用户），从 DB 加载 User 检查
5. `AllowedRepoGroups` 空切片 = 全部允许

**代码中的五个退出点：**

| 退出点 | 条件 | 响应 |
|--------|------|------|
| 1 | `role == "admin"` | ✅ Next() |
| 2 | `repoGroup == ""` | ✅ Next() |
| 3 | `allowedGroups` 包含目标 | ✅ Next() |
| 4 | `AllowedRepoGroups` 为空切片 | ✅ Next() |
| 5 | 以上都不满足 | ❌ 403 |

**边界情况：**
- **username 不存在**：如果 username 未设置（理论上不可能，因为前面有 RequireAuth），返回 401
- **DB 读取失败**：返回 403（非 500，因为更可能是权限问题而非服务器错误）
- **切片为空 vs nil**：Go 中空切片 `[]string{}` 和 nil 切片 `[]string(nil)` 的 `len()` 都是 0，所以空=全部允许的判断对两者都生效

### 13.5 RequireRepoAccess 中间件

**位置**: `daemon/server/middleware.go:234-305`

**检查逻辑：**
- 核心区别：使用 `resolveRepoFromRequest(c)` 从 PR 记录中解析出 `"owner/repo"` 格式的精确仓库名
- 该函数通过 PR 记录的平台信息，调用 `config.GetOwnerRepoFromGroup(group, platform)` 解析仓库信息
- 如果无法解析仓库名（如 PR 不存在），跳过检查（不阻断）
- 在 API Key 和 User 的 `AllowedRepos` 中精确匹配 `"owner/repo"`

**resolveRepoFromRequest 的三种结果：**

| 条件 | 返回值 | 后果 |
|------|--------|------|
| PR 存在，平台匹配 | `"owner/repo"` | 执行精确匹配 |
| PR 不存在或 group 不存在 | `""` | 跳过检查 |
| 配置未初始化 | `""` | 跳过检查 |

**边界情况：**
- **repos 切片为空**：空 = 全部允许，跳过匹配
- **PR ID 不存在**：`resolveRepoFromRequest` 返回 `""`，跳过检查
- **跨仓库组场景**：由于父路由组已经经过了 `RequireRepoGroupAccess`，这里不需要重复检查

### 13.6 RequireSpaceAccess 中间件

**位置**: `daemon/server/middleware.go:356-419`

**检查逻辑：**
1. admin 直接通过
2. 从 `db.ListTeamSpaces()` 获取所有团队空间
3. 遍历每个空间，检查请求的 `repo_group` 是否属于该空间的 `RepoGroups` 列表
4. 如果找到所属空间，检查用户是否是空间成员
5. 如果是成员，注入 `space_name` 和 `space_role` 到 Context
6. 如果不是成员，返回 403
7. 如果没有空间定义或仓库组不属于任何空间，跳过

**六个退出点：**

| 退出点 | 条件 | 响应 |
|--------|------|------|
| 1 | `role == "admin"` | ✅ Next() |
| 2 | `username == nil` | ❌ 401 |
| 3 | `repoGroup == ""` | ✅ Next() |
| 4 | `config.Current() == nil` | ✅ Next() |
| 5 | `group == nil`（仓库组不存在） | ✅ Next() |
| 6 | 无空间或仓库组不属于任何空间 | ✅ Next() |
| 7 | 找到所属空间且用户是成员 | ✅ Next() + 设置 Context |
| 8 | 找到所属空间但用户不是成员 | ❌ 403 |

**边界情况：**
- **无空间时降级**：这是关键设计——如果系统未使用团队空间功能，中间件直接放行，不影响已有工作流
- **仓库组不存在时降级**：如果请求的仓库组在配置中不存在（可能已被删除），跳过检查
- **ListTeamSpaces 返回空**：无空间时跳过
- **GetSpaceMembers 失败**：如果读取成员列表出错（`continue`），跳过该空间继续检查下一个

---

## 14. 临时令牌的创建和使用流程图

临时令牌是 JWT 的一个扩展子类型，用于短期权限提升场景。以下流程图完整展示其创建、传递和验证的全过程：

### 临时令牌生命周期

```mermaid
flowchart LR
    subgraph 创建阶段
        C1["用户已 JWT 认证"] --> C2["POST /auth/temp-token<br/>body: {duration, permissions}"]
        C2 --> C3["验证 duration 范围<br/>1m ≤ duration ≤ 24h"]
        C3 --> C4["验证 permissions key<br/>必须为 7 种权限之一"]
        C4 --> C5["GenerateTempToken(username, role, duration, permissions)"]
        C5 --> C6["构造 claims:<br/>username, role, exp, iat,<br/>temp: true,<br/>permissions: {...}"]
        C6 --> C7["HS256 签名（同 JWT 密钥）"]
        C7 --> C8["返回临时令牌"]
    end

    subgraph 使用阶段
        U1["客户端获取临时令牌"] --> U2["使用标准 JWT 方式传递<br/>Authorization: Bearer <temp_token>"]
        U2 --> U3["AuthMiddleware 认证<br/>（同标准 JWT 流程）"]
    end

    subgraph 验证阶段（RequirePermission 中）
        V1["RequirePermission(field)"] --> V2{"role == admin？"}
        V2 -->|"是"| V_OK["✅ 通过"]
        V2 -->|"否"| V3{"is apikey？"}
        V3 -->|"是"| V_API["API Key 权限检查"]
        V3 -->|"否"| V4{"claims.temp == true？"}
        V4 -->|"否"| V_DB["DB 用户权限检查"]
        V4 -->|"是"| V5["GetTempPermissions(claims)<br/>提取 permissions map"]
        V5 --> V6{"permissions[field]<br/>== true？"}
        V6 -->|"是"| V_OK
        V6 -->|"否"| V_DENY["❌ 403"]
    end

    subgraph 过期
        E1["duration 到期"] --> E2["JWT 的 exp 声明过期"]
        E2 --> E3["ValidateJWT 返回过期错误"]
    end

    C8 --> U1
```

### 临时令牌的 Claims 结构

```json
{
  "username": "alice",
  "role": "operator",
  "exp": 1700000100,
  "iat": 1700000040,
  "temp": true,
  "permissions": {
    "approve": true,
    "merge": false,
    "close": true,
    "reopen": false,
    "spam": false,
    "manage_queue": true,
    "revert": false
  }
}
```

**临时令牌的生成函数：**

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

**权限提取函数：**

```go
func GetTempPermissions(claims jwt.MapClaims) map[string]bool {
    raw, ok := claims["permissions"]
    if !ok { return nil }
    m, ok := raw.(map[string]interface{})
    if !ok { return nil }
    result := make(map[string]bool, len(m))
    for k, v := range m {
        if b, ok := v.(bool); ok {
            result[k] = b
        }
    }
    return result
}
```

**临时令牌的使用场景：**

1. **审批人临时授权**：审批人出差期间，生成 2 小时临时令牌给 deputy，允许其代为审批 PR
   ```json
   {"duration": "2h", "permissions": {"can_approve": true, "can_merge": true}}
   ```

2. **CI/CD 流水线临时提升权限**：自动化流水线需要关闭陈旧 PR，生成 30 分钟令牌
   ```json
   {"duration": "30m", "permissions": {"can_close": true}}
   ```

3. **队列管理临时授权**：运维人员临时管理队列
   ```json
   {"duration": "1h", "permissions": {"can_manage_queue": true}}
   ```

**安全注意事项：**
- 临时令牌使用与标准 JWT 相同的 HS256 密钥，这意味着读取了 JWT 密钥的攻击者也可以伪造临时令牌
- 临时令牌的权限是正向授权（仅增加不减少），不能吊销用户已有的权限
- 建议 duration 不应超过实际需要的时间窗口
- 临时令牌需要被签名算法的密钥保护，建议在安全环境中使用 HTTPS

---

## 15. 角色层次比较与权限解析细节

### 角色层级的数学定义

角色系统定义在 `common/auth/auth.go:173-191`，采用数值层级模型：

```go
roleHierarchy := map[string]int{
    "viewer":   1,
    "operator": 2,
    "admin":    3,
}

func HasPermission(role, required string) bool {
    userLevel, ok := roleHierarchy[role]
    if !ok { return false }
    requiredLevel, ok := roleHierarchy[required]
    if !ok { return false }
    return userLevel >= requiredLevel
}
```

**层级比较的数学性质：**

| 性质 | 说明 | 示例 |
|------|------|------|
| 自反性 | 每个角色 >= 自己 | viewer >= viewer ✅ |
| 传递性 | a >= b 且 b >= c ⟹ a >= c | admin >= operator >= viewer |
| 反对称性 | a >= b 且 b >= a ⟹ a == b | operator >= viewer 但 viewer < operator |
| 全序性 | 任意两个角色可比较 | admin >= operator, operator >= viewer |

**角色层次数值映射表：**

```mermaid
graph BT
    subgraph 层级坐标
        A["admin (3)"] --- B["operator (2)"]
        B --- C["viewer (1)"]
    end

    subgraph 比较结果
        COMP1["admin (3) >= viewer (1) ? ✅"]
        COMP2["viewer (1) >= operator (2) ? ❌"]
        COMP3["operator (2) >= admin (3) ? ❌"]
        COMP4["viewer (1) >= viewer (1) ? ✅"]
        COMP5["operator (2) >= operator (2) ? ✅"]
    end

    subgraph 权限边界
        BOX1["viewer: 只能读"]
        BOX2["operator: 可读可写（配置化）"]
        BOX3["admin: 完全控制"]
    end
```

### 未定义角色和非法值的处理

`HasPermission` 对未知角色返回 false 而不是 panic：

```go
func HasPermission(role, required string) bool {
    userLevel, ok := roleHierarchy[role]
    if !ok { return false }   // 未知用户角色 → 拒绝
    requiredLevel, ok := roleHierarchy[required]
    if !ok { return false }   // 未知需求角色 → 拒绝
    return userLevel >= requiredLevel
}
```

**错误注入测试中的行为：**

| 角色值 | userLevel | requiredLevel | 结果 |
|--------|-----------|--------------|------|
| `""` | 0（不存在） | 任意 | false |
| `"superadmin"` | 0（不存在） | 任意 | false |
| `"admin"` | 3 | `"unknown"`（不存在） | false |
| `"viewer"` | 1 | `""` | false |
| `"admin"` | 3 | `"admin"` | true |

### RequireAnyRole 的工作机制

```go
func RequireAnyRole(roles ...string) gin.HandlerFunc {
    return func(c *gin.Context) {
        userRole, exists := c.Get("role")
        if !exists {
            c.JSON(http.StatusUnauthorized, ...)
            c.Abort()
            return
        }
        for _, r := range roles {
            if auth.HasPermission(userRole.(string), r) {
                c.Next()
                return
            }
        }
        c.JSON(http.StatusForbidden, ...)
        c.Abort()
    }
}
```

**关键点：** 使用 `HasPermission(userRole, targetRole)` 而非 `userRole == targetRole`。这意味着：
- `RequireAnyRole("viewer", "operator", "admin")` 对所有三个角色级别都放行
- 如果某个路由误写为 `RequireAnyRole("viewer")`，operator 和 admin 也能通过（因为 HasPermission 的层级比较）
- 如果误写为 `RequireAnyRole("superadmin")`，所有人都无法通过（因为 "superadmin" 在 roleHierarchy 中不存在）

### 权限解析的完整代码路径

以下展示从 `RequirePermission` 的 permField 字符串到具体权限字段的完整解析路径：

```mermaid
graph TD
    subgraph 路由注册
        REG["prsApprove.Use(RequirePermission('approve'))"]
    end

    subgraph 运行时检查
        MID["RequirePermission(permField='approve') 执行"]
        MID --> SWITCH["switch(permField)"]
        SWITCH --> C1["case 'approve':<br/>hasPerm = key.Permissions.CanApprove<br/>或 user.Permissions.CanApprove"]
        SWITCH --> C2["case 'merge':<br/>hasPerm = key.Permissions.CanMerge<br/>或 user.Permissions.CanMerge"]
        SWITCH --> C3["case 'close':<br/>hasPerm = key.Permissions.CanClose<br/>或 user.Permissions.CanClose"]
        SWITCH --> C4["case 'reopen':<br/>hasPerm = key.Permissions.CanReopen<br/>或 user.Permissions.CanReopen"]
        SWITCH --> C5["case 'spam':<br/>hasPerm = key.Permissions.CanSpam<br/>或 user.Permissions.CanSpam"]
        SWITCH --> C6["case 'manage_queue':<br/>hasPerm = key.Permissions.CanManageQueue<br/>或 user.Permissions.CanManageQueue"]
        SWITCH --> C7["case 'revert':<br/>hasPerm = key.Permissions.CanRevert<br/>或 user.Permissions.CanRevert"]
    end

    subgraph 模型定义
        MOD["models.User / models.APIKey"]
        MOD --> F1["CanApprove bool `json:'can_approve'`"]
        MOD --> F2["CanMerge bool `json:'can_merge'`"]
        MOD --> F3["CanClose bool `json:'can_close'`"]
        MOD --> F4["CanReopen bool `json:'can_reopen'`"]
        MOD --> F5["CanSpam bool `json:'can_spam'`"]
        MOD --> F6["CanManageQueue bool `json:'can_manage_queue'`"]
        MOD --> F7["CanRevert bool `json:'can_revert'`"]
    end
```

### 完整的权限解析优先级表

以下表格总结了从高到低的所有权限来源及其解析顺序：

| 优先级 | 权限来源 | 检查位置 | 示例值 |
|--------|---------|---------|--------|
| 1（最高） | admin 角色绕过 | `RequireRole`, `RequirePermission`, `RequireRepoGroupAccess` 等 | role=admin → 所有检查通过 |
| 2 | 临时令牌 permissions | `RequirePermission` 中间件 | temp token 中的 `"approve": true` |
| 3 | API Key Permissions | `RequirePermission` 中间件（API Key 路径） | key.Permissions.CanApprove |
| 4 | User Permissions | `RequirePermission` 中间件（DB 路径） | user.Permissions.CanApprove |
| 5 | AllowedRepoGroups | `RequireRepoGroupAccess` | `["team-a", "team-b"]` |
| 6 | AllowedRepos | `RequireRepoAccess` | `["team-a/frontend"]` |
| 7 | Space 成员关系 | `RequireSpaceAccess` | 用户是 `frontend-team` 的成员 |

**当多个权限来源同时存在时的行为：**
- **高优先级覆盖低优先级**：admin 绕过所有检查，临时令牌在 `RequirePermission` 中优先于 DB 权限
- **权限是 AND 关系在不同中间件间**：要到达处理函数，必须通过链上的所有中间件检查
- **权限是 OR 关系在单个中间件内**：RequireAnyRole 只要任一匹配即可，PermKeys 映射多个 scope 到一个字段

**权限检查的短路优化：**
在 `RequirePermission` 中间件中，检查路径按 CPU 开销从小到大排列：
1. admin 角色判断（O(1)，无额外 I/O）
2. API Key 前缀判断 + DB 查询（O(1) + O(log n)）
3. 临时令牌 claims 解析（O(1) + map 查找）
4. 数据库用户加载（O(1) + O(log n) + JSON 反序列化）

这种排序确保常见路径（admin 和 API Key）获得最优性能。

### HasPermission 在系统各处的使用

`HasPermission` 函数不仅被中间件调用，也在以下位置使用：

```mermaid
graph TD
    HAS["auth.HasPermission(role, required)"] --> MIDDLEWARE["中间件层"]
    HAS --> HANDLER["处理函数层"]
    HAS --> UI["前端展示层"]

    MIDDLEWARE --> RR["RequireRole"]
    MIDDLEWARE --> RAR["RequireAnyRole"]

    HANDLER --> HANDLER_CHECK["某些处理函数内部<br/>进行额外角色检查"]

    UI --> FRONTEND["前端根据用户角色<br/>动态显示/隐藏<br/>操作按钮"]
```

---

## 16. 认证中间件链的完整注册示例

以下代码展示了从 routes.go 中提取的实际路由注册模式，展示中间件链的完整配置：

### 路由组中间件继承示例

```mermaid
graph TD
    subgraph 中间件继承链
        API["api := s.engine.Group('/api/v1')"] --> PROTECTED["protected := api.Group('')<br/>protected.Use(RequireAuth())"]
        PROTECTED --> PRS["prs := protected.Group('/repos/:repo_group/prs')<br/>prs.Use(RequireAnyRole('viewer','operator','admin'))<br/>prs.Use(RequireRepoGroupAccess())<br/>prs.Use(RequireSpaceAccess())"]

        PRS --> PR_GET["GET ''<br/>→ ListPRs"]
        PRS --> PR_GET_ID["GET '/:pr_id'<br/>→ GetPR"]
        PRS --> PR_CMT["POST '/:pr_id/comment'<br/>→ CommentPR"]
        PRS --> PR_BATCH_LABEL["POST '/batch/label'<br/>→ BatchLabelPR"]

        PRS --> PRS_APPROVE["prsApprove := prs.Group('')<br/>prsApprove.Use(RequirePermission('approve'))"]
        PRS_APPROVE --> PR_APPROVE["POST '/:pr_id/approve'<br/>→ ApprovePR"]
        PRS_APPROVE --> PR_BATCH_APPROVE["POST '/batch/approve'<br/>→ BatchApprovePR"]
        PRS_APPROVE --> PR_ASSIGN["POST '/:pr_id/assign'<br/>→ AssignReviewers"]
        PRS_APPROVE --> PR_CO["POST '/:pr_id/codeowners-assign'<br/>→ TriggerCodeOwnersAssign"]

        PRS --> PRS_CLOSE["prsClose := prs.Group('')<br/>prsClose.Use(RequirePermission('close'))"]
        PRS_CLOSE --> PR_CLOSE["POST '/:pr_id/close'<br/>→ ClosePR"]
        PRS_CLOSE --> PR_BATCH_CLOSE["POST '/batch/close'<br/>→ BatchClosePR"]
    end
```

**中间件继承的实际效果（以 POST `/api/v1/repos/team-a/prs/42/approve` 为例）：**

| 层 | 中间件 | 来源 |
|---|--------|------|
| 全局 | initCheck + Locale + Logger + Recovery + Metrics + CORS + RateLimit | s.engine 全局 |
| 全局 | AuthMiddleware + FingerprintMiddleware | s.engine 全局 |
| 路由组 | RequireAuth() | `protected` 组 |
| 路由组 | RequireAnyRole("viewer", "operator", "admin") | `prs` 组 |
| 路由组 | RequireRepoGroupAccess() | `prs` 组 |
| 路由组 | RequireSpaceAccess() | `prs` 组 |
| 子路由组 | RequirePermission("approve") | `prsApprove` 组 |

最终生效的中间件链顺序：`initCheck → Locale → Logger → Recovery → Metrics → CORS → RateLimit → AuthMiddleware → FingerprintMiddleware → RequireAuth → RequireAnyRole → RequireRepoGroupAccess → RequireSpaceAccess → RequirePermission("approve") → ApprovePR`

---

## 17. 权限配置示例速查

### 为 operator 用户配置权限

```json
// PUT /api/v1/users/alice
{
  "role": "operator",
  "permissions": {
    "can_approve": true,
    "can_merge": false,
    "can_close": true,
    "can_reopen": true,
    "can_spam": false,
    "can_manage_queue": true,
    "can_revert": false
  },
  "allowed_repo_groups": ["team-a", "team-b"],
  "allowed_repos": ["team-a/frontend"]
}
```

### 创建受限 API Key

```json
// POST /api/v1/apikeys
{
  "name": "ci-bot",
  "role": "operator",
  "permissions": {
    "can_merge": true
  },
  "allowed_repo_groups": ["team-a"],
  "allowed_repos": ["team-a/frontend", "team-a/backend"]
}
```

### 权限验证场景对照

| 场景 | 用户配置 | 请求 | 结果 |
|------|---------|------|------|
| viewer 尝试批准 PR | role=viewer | POST /prs/42/approve | ❌ hasPerm false |
| operator 批准 PR（有权限） | role=operator, can_approve=true | POST /prs/42/approve | ✅ |
| operator 批准 PR（无权限） | role=operator, can_approve=false | POST /prs/42/approve | ❌ hasPerm false |
| API Key 管理队列 | role=operator, can_manage_queue=true | POST /queue/recheck | ✅ |
| 临时令牌关闭 PR | temp token 含 close:true | POST /prs/42/close | ✅ |
| admin 执行任意操作 | role=admin | 任意 | ✅ |

---

## 18. 安全审计清单

以下清单总结 Asika 权限系统的关键安全属性：

| 检查项 | 状态 | 说明 |
|--------|------|------|
| JWT 签名算法固定 | ✅ | 仅 HS256，算法混淆攻击被阻断 |
| 令牌黑名单 | ✅ | 登出后令牌立即失效 |
| 黑名单自动清理 | ✅ | 2x 过期时间后自动删除 |
| API Key 双重哈希 | ✅ | HMAC 预检查 + bcrypt 完整验证 |
| API Key 最后使用追踪 | ✅ | 每次请求更新 LastUsedAt |
| admin 绕过检查 | ✅ | 所有中间件优先检查 admin |
| 空切片 = 全部允许 | ✅ | 向后兼容设计 |
| 临时令牌时效限制 | ✅ | 1m-24h，防止永久授权 |
| 指纹令牌静默失败 | ✅ | 不阻断主认证流程 |
| 指纹内存存储 | ⚠️ | 重启后丢失，非持久化 |
| 角色层级数值硬编码 | ✅ | 不可在运行时修改 |
| 403 vs 401 区分 | ✅ | 未认证=401，无权=403 |
| 敏感字段掩码 | ✅ | 配置 API 中的 token 掩码处理 |

---

*本文档基于 `daemon/server/middleware.go`（619 行）、`common/auth/auth.go`（191 行）、`common/auth/fingerprint.go`（160 行）和 `common/auth/middleware.go`（112 行）的源代码分析。*
