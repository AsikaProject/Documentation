# Testing Infrastructure

Asika's test infrastructure spans unit tests, integration tests with mocks, and database-backed tests using temporary bbolt instances. The `testutil` package provides shared testing utilities.

## Test Utilities Package

The `testutil/` package provides three key helpers:

### MockPlatformClient

`testutil/mocks.go` contains a full mock implementation of the `PlatformClient` interface. It is used to test daemon components without real platform API calls:

```go
type MockPlatformClient struct {
    PRs                 map[string]*models.PRRecord
    MergeMethods        []string
    DefaultMethod       string
    Approvals           []string
    CIStatus            string
    DiffFiles           []string
    AppliedLabels       []string
    Err                 error
    MaintainerCanModify bool
    BranchBase          string
    BranchHead          string
    BranchHeadSHA       string
}
```

The mock implements all `PlatformClient` methods:

| Method | Behavior |
|--------|----------|
| `GetPR()` | Returns PR from `PRs` map keyed by `owner/repo#number` |
| `ListPRs()` | Returns all PRs from map, optionally filtered by state |
| `ApprovePR()` | Returns `Err` if set |
| `MergePR()` | Returns `Err` if set |
| `ClosePR()` | Returns `Err` if set |
| `ReopenPR()` | Returns `Err` if set |
| `CommentPR()` | Returns `Err` if set |
| `AddLabel()` | Appends label to `AppliedLabels` slice |
| `RemoveLabel()` | Returns `Err` if set |
| `CreateLabel()` | Returns `Err` if set |
| `GetDiffFiles()` | Returns `DiffFiles` (`["main.go", "README.md"]` by default) |
| `RequestReview()` | Returns `Err` if set |
| `GetFileContent()` | Returns empty string |
| `GetPRBranchInfo()` | Returns mock branch info |

Usage pattern:

```go
func TestLabeler(t *testing.T) {
    mock := testutil.NewMockPlatformClient()
    mock.DiffFiles = []string{"src/foo.go", "docs/README.md"}
    mock.Err = nil

    clients := map[platforms.PlatformType]platforms.PlatformClient{
        platforms.PlatformGitHub: mock,
    }
    labeler := labeler.NewLabeler(clients)
    // ... test
}
```

### Test Database

`testutil/db.go` creates a temporary bbolt database for testing:

```go
func NewTestDB(t *testing.T) db.Storage {
    t.Helper()
    s, err := db.NewBboltStorage(t.TempDir() + "/test.db")
    if err != nil { t.Fatalf("failed to create test db: %v", err) }
    db.InitWithStorage(s)
    t.Cleanup(func() { s.Close() })
    return s
}
```

Features:
- Creates database in `t.TempDir()` (automatically cleaned up by Go)
- Injects as the global `db.Storage` via `db.InitWithStorage()`
- Registers cleanup via `t.Cleanup()` — database is closed when test finishes
- Returns the `db.Storage` interface for direct manipulation

### Test Auth Token

`testutil/auth.go` generates JWT tokens for testing authenticated endpoints:

```go
func GenerateTestToken(username, role string) (string, error) {
    claims := jwt.MapClaims{
        "username": username,
        "role":     role,
        "exp":      9999999999, // far future
    }
    token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
    return token.SignedString([]byte("test-secret"))
}
```

Supports any role: `"admin"`, `"operator"`, `"viewer"`. The token is valid indefinitely (expiration set to year 2286).

### Test Patterns

**Unit tests** use only `MockPlatformClient` and test business logic:

```
daemon/labeler/
├── labeler.go
└── labeler_test.go       # Tests matchRule, mergeRules, matchCompoundRule
```

**Integration tests** use `NewTestDB` + `MockPlatformClient`:

```
daemon/reviewer/
├── reviewer.go
├── codeowners.go
└── reviewer_test.go      # Tests HandlePROpened, CODEOWNERS parsing
```

**Platform-specific tests** test message parsing and command dispatch:

```
daemon/platform/telegram/
├── telegram_test.go       # Test bot start/stop
├── telegram_test_pr.go    # Test PR command handlers
└── telegram_test_helper.go # Shared test helpers

daemon/platform/discord/
├── discord_test.go        # Test message creation/detection
└── discord_pr_test.go     # Test PR command parsing

daemon/platform/slack/
├── slack_test.go          # Test event handling
├── commands_pr_test.go    # Test PR command dispatch

daemon/platform/feishu/
├── feishu_test.go         # Test HTTP handler
├── pr_test.go             # Test PR operations via feishu
```

```mermaid
flowchart TD
    subgraph "Test Components"
        MOCK[MockPlatformClient]
        TDB[NewTestDB - temp bbolt]
        TAUTH[GenerateTestToken]
    end

    subgraph "What They Test"
        UL[Unit: labeler matching logic]
        PL[Integration: reviewer + codeowners]
        PT[Platform: bot command dispatch]
        API[API: HTTP endpoint auth + response]
    end

    MOCK --> UL
    MOCK --> PL
    TDB --> PL
    TAUTH --> API
    MOCK --> PT
```

## Running Tests

```bash
# All tests
go test ./...

# With race detector
go test -race ./...

# Specific package
go test ./daemon/labeler/...

# Specific test
go test -run TestMatchRule ./daemon/labeler/

# Using build.sh
bash build.sh test
bash build.sh test -race
bash build.sh test -run TestLabeler
```

## Test Coverage

| Package | Focus | Mock Used | DB Needed |
|---------|-------|-----------|-----------|
| `daemon/labeler` | Pattern matching, rule merging | Yes | No |
| `daemon/reviewer` | Review rule + CODEOWNERS | Yes | No |
| `daemon/syncer` | Spam detection logic | Yes | Yes |
| `daemon/polling` | State change detection | Yes | Yes |
| `daemon/stale` | Stale lifecycle, dry run | Yes | No |
| `daemon/feed` | Ring buffer, RSS generation | No | No |
| `daemon/reports` | Report formatting | No | Yes |
| `daemon/platform/*` | Command parsing, RBAC | Yes | No |
| `common/auth` | JWT tokens | No | No |
| `common/i18n` | Translation resolution | No | No |
| `common/config` | TOML parsing | No | No |
| `common/notifier` | Notification delivery | Yes | No |

## Template Embed Test

`daemon/templates/embed_test.go` verifies that HTML templates are correctly embedded:

```go
package templates

import (
    "testing"
    "testing/fstest"
)

func TestEmbed(t *testing.T) {
    // Verify FS implements fs.FS correctly
    if err := fstest.TestFS(FS, "index.html", "dashboard.html"); err != nil {
        t.Fatal(err)
    }
}
```

## Mock Testability

The `PlatformClient` interface design makes mocking straightforward:

```go
type PlatformClient interface {
    GetPR(ctx, owner, repo, number) (*PRRecord, error)
    ListPRs(ctx, owner, repo, state) ([]*PRRecord, error)
    ApprovePR(ctx, owner, repo, number) error
    ClosePR(ctx, owner, repo, number) error
    // ... 20+ methods
}
```

Each method returns `Err` when set, allowing tests to verify error handling paths by simply assigning `mock.Err = errors.New("network error")`.

## Adding Tests

When adding new functionality, follow these conventions:

1. **Test file naming**: `<source>_test.go` alongside the source file
2. **Mock setup**: Use `testutil.NewMockPlatformClient()` and configure fields
3. **DB setup**: Use `testutil.NewTestDB(t)` when database access is needed
4. **Auth**: Use `testutil.GenerateTestToken()` for HTTP handler tests
5. **Assertions**: Use standard `testing` package or a lightweight assert helper
6. **Cleanup**: `t.Cleanup()` for resource cleanup; `t.Helper()` for helpers

## NewTestDB 创建临时 bbolt 流程

```mermaid
flowchart TD
    START["测试函数调用 testutil.NewTestDB(t)"] --> HELPER["t.Helper() 标记为测试辅助函数"]
    HELPER --> TMPDIR["t.TempDir() 创建临时目录"]
    TMPDIR --> OPEN_DB["db.NewBboltStorage(tmpDir + \"/test.db\")"]
    OPEN_DB --> CHECK_ERR{"err != nil?"}
    CHECK_ERR -->|Yes| FATAL["t.Fatalf 测试立即失败"]
    CHECK_ERR -->|No| INIT_STORAGE["db.InitWithStorage(s)"]
    INIT_STORAGE --> CLEANUP["t.Cleanup(func() { s.Close() })"]
    CLEANUP --> RETURN["返回 db.Storage 接口"]

    subgraph "bbolt 内部"
        OPEN_DB --> BBOLT_OPEN["bbolt.Open(path, 0600, nil)"]
        BBOLT_OPEN --> BUCKETS["创建默认 Buckets<br/>(BucketPRs, BucketQueueItems 等)"]
    end

    subgraph "测试使用"
        RETURN --> TEST_LOGIC["测试逻辑使用 db.Put / db.Get"]
        TEST_LOGIC --> PASS_FAIL{"测试通过/失败"}
        PASS_FAIL -->|测试结束| CLEANUP_TRIGGER["t.Cleanup 触发"]
        CLEANUP_TRIGGER --> CLOSE_DB["s.Close()"]
        CLOSE_DB --> DELETE_DIR[临时目录被 Go 自动删除]
    end
```

`NewTestDB` 的核心价值在于：
1. **隔离性**：每个测试用例获得独立的临时数据库，互不干扰
2. **自动清理**：通过 `t.Cleanup` 和 `t.TempDir`，无论测试通过还是失败，临时文件都会被清理
3. **全局注入**：通过 `db.InitWithStorage()` 替换全局 `db.Storage`，测试代码无需修改
4. **零配置**：不需要手动创建数据库文件或管理连接生命周期

## MockPlatformClient 方法模拟策略

```mermaid
flowchart TD
    MOCK["MockPlatformClient 结构体"] --> FIELDS["可配置字段"]
    
    subgraph "字段配置"
        PR_MAP["PRs map[string]*PRRecord<br/>GetPR 和 ListPRs 的返回值"]
        ERR["Err error<br/>所有方法的默认错误"]
        CI_STATUS["CIStatus string<br/>GetCIStatus 的返回值"]
        DIFF_FILES["DiffFiles []string<br/>GetDiffFiles 的返回值"]
        APPROVALS["Approvals []string<br/>GetApprovals 的返回值"]
        METHODS["MergeMethods []string<br/>HasMultipleMergeMethods 的返回值"]
        MODIFY["MaintainerCanModify bool<br/>GetPRBranchInfo 的返回值"]
    end

    subgraph "方法行为"
        GET_PR["GetPR()"] -->|PRs 中查找| RETURN_PR[返回 PR 或 nil]
        LIST_PRS["ListPRs()"] -->|遍历 PRs| RETURN_PRS[返回列表]
        APPROVE["ApprovePR()"] -->|返回 Err| RET_ERR_A
        MERGE["MergePR()"] -->|返回 Err| RET_ERR_B
        CLOSE["ClosePR()"] -->|返回 Err| RET_ERR_C
        ADD_LABEL["AddLabel()"] -->|追加到 AppliedLabels| TRACK
        GET_BRANCH["GetPRBranchInfo()"] -->|返回配置的字段| BRANCH_INFO
        REVERT["RevertPR()"] -->|返回 mock PR| RETURN_REVERT["PR #number+1000"]
    end

    subgraph "测试策略"
        T1["正常路径测试"] -->|设置 Err=nil| NORMAL[方法返回正常值]
        T2["错误路径测试"] -->|设置 Err=errors.New(...)| ERROR[方法返回错误]
        T3["边界条件测试"] -->|设置特殊字段值| EDGE[方法返回特殊值]
    end

    ERR -->|默认 nil| NORMAL
    ERR -->|设置错误| ERROR
```

MockPlatformClient 的模拟策略基于"字段驱动"模式：所有方法的行为都通过结构体字段控制。设置 `Err` 字段会让所有方法返回错误，单独设置特定字段（如 `CIStatus`、`DiffFiles`）则会覆盖该方法的默认返回值。这种设计使得测试代码非常简洁：

```go
// 测试正常场景
mock := testutil.NewMockPlatformClient()
mock.CIStatus = "success"
status, err := mock.GetCIStatus(ctx, "owner", "repo", "sha")
// status == "success", err == nil

// 测试错误场景
mock.Err = errors.New("network timeout")
_, err = mock.GetCIStatus(ctx, "owner", "repo", "sha")
// err == "network timeout"

// 测试边界场景
mock.DiffFiles = []string{}  // 空文件列表
mock.MaintainerCanModify = false  // 禁止 maintainer 编辑
```

## GenerateTestToken 的 JWT 生成过程

```mermaid
flowchart TD
    INPUT["GenerateTestToken(username, role)"] --> CLAIMS["创建 jwt.MapClaims"]
    CLAIMS --> SET_USERNAME[设置 username 字段]
    CLAIMS --> SET_ROLE[设置 role 字段]
    CLAIMS --> SET_EXP[设置 exp = 9999999999<br/>≈ 2286 年过期]
    SET_USERNAME --> NEW_TOKEN["jwt.NewWithClaims(SigningMethodHS256, claims)"]
    SET_ROLE --> NEW_TOKEN
    SET_EXP --> NEW_TOKEN

    NEW_TOKEN --> SIGNED["token.SignedString([]byte(\"test-secret\"))"]
    SIGNED --> CHECK_ERR{"error?"}
    CHECK_ERR -->|Yes| RETURN_ERR[返回空字符串和错误]
    CHECK_ERR -->|No| RETURN_TOKEN[返回 JWT 字符串和 nil]

    subgraph "生成的 JWT 结构"
        HEADER[JWT Header: {alg: HS256, typ: JWT}]
        PAYLOAD[JWT Payload: {username, role, exp}]
        SIGNATURE[签名: test-secret 密钥计算]
    end

    subgraph "测试中使用"
        API_TEST["测试需要认证的 HTTP Handler"] --> SET_HEADER["设置 Authorization: Bearer <token>"]
        SET_HEADER --> SEND_REQ[发送请求]
        SEND_REQ --> VERIFY_AUTH[Handler 验证 JWT]
        VERIFY_AUTH --> RETURN_DATA[返回正常数据]
    end
```

GenerateTestToken 生成的 JWT 具有以下特点：
1. **签名算法**：HMAC-SHA256（`SigningMethodHS256`）
2. **密钥**：硬编码的 `"test-secret"`，与测试环境一致
3. **过期时间**：`9999999999`（Unix 时间戳，对应 2286 年），确保测试期间不会过期
4. **支持角色**：`"admin"`、`"operator"`、`"viewer"`
5. **用途**：测试 `RequirePermission` 中间件和需要 JWT 认证的 HTTP 端点

## 测试基础设施总览

```mermaid
flowchart TD
    subgraph "testutil 包"
        MOCK[MockPlatformClient]
        TDB[NewTestDB]
        TAUTH[GenerateTestToken]
    end

    subgraph "测试类型"
        UT[单元测试]
        IT[集成测试]
        PT[平台测试]
        AT[API 测试]
    end

    MOCK --> UT
    MOCK --> IT
    TDB --> IT
    TDB --> PT
    MOCK --> PT
    TAUTH --> AT

    subgraph "覆盖范围"
        UL["daemon/labeler/ - 标签规则匹配"]
        REV["daemon/reviewer/ - Review 规则 + CODEOWNERS"]
        POL["daemon/polling/ - 状态变更检测"]
        SYN["daemon/syncer/ - Spam 检测逻辑"]
        STL["daemon/stale/ - Stale PR 生命周期"]
        FED["daemon/feed/ - RSS 生成"]
        RPT["daemon/reports/ - 报表格式化"]
        PLAT["daemon/platform/* - 命令解析 + RBAC"]
        AUTH["common/auth/ - JWT Token"]
        I18["common/i18n/ - 翻译解析"]
        CFG["common/config/ - TOML 解析"]
    end

    UT --> UL
    UT --> REV
    UT --> STL
    UT --> FED
    UT --> AUTH
    UT --> I18
    UT --> CFG
    IT --> REV
    IT --> SYN
    IT --> POL
    IT --> RPT
    PT --> PLAT
    AT --> AUTH
```

## 平台特定测试详解

### Telegram 测试

Telegram 的测试文件分布在三个文件中：

- `telegram_test.go` — 测试 bot 启动/停止生命周期
- `telegram_test_pr.go` — 测试 PR 命令处理
- `telegram_test_helper.go` — 共享的测试辅助函数

测试内容覆盖：命令解析、内联按钮回调处理、RBAC 权限判断、PR 操作等。

### Discord 测试

Discord 的测试文件：

- `discord_test.go` — 测试消息创建和检测
- `discord_pr_test.go` — 测试 PR 命令解析和调度

### Slack 测试

Slack 的测试文件：

- `slack_test.go` — 测试事件处理
- `commands_pr_test.go` — 测试 PR 命令调度

### Feishu 测试

Feishu 的测试文件：

- `feishu_test.go` — 测试 HTTP 处理器
- `pr_test.go` — 测试通过飞书的 PR 操作

## 测试运行命令

```bash
# 运行所有测试
go test ./...

# 运行特定包的所有测试
go test ./daemon/labeler/...

# 运行特定测试函数
go test -run TestMatchRule ./daemon/labeler/

# 运行测试并显示详细输出
go test -v ./daemon/queue/...

# 运行时竞态检测器
go test -race ./...

# 生成覆盖率报告
go test -coverprofile=coverage.out ./...
go tool cover -html=coverage.out -o coverage.html

# 使用 build.sh 运行测试
bash build.sh test
bash build.sh test -race
bash build.sh test -v ./daemon/queue
```

## 测试最佳实践

1. **表驱动测试**：对于相同逻辑的多个输入/输出组合，使用测试表（table-driven tests）
2. **子测试**：使用 `t.Run(name, fn)` 为每个测试用例创建命名的子测试
3. **并行测试**：对独立的测试使用 `t.Parallel()` 提高执行速度
4. **明确的断言消息**：提供有意义的错误消息，便于定位失败原因
5. **避免外部依赖**：总是使用 Mock 替代真实的 API 调用
6. **测试错误路径**：不仅要测试成功的路径，也要测试网络错误、权限拒绝等异常情况
7. **保持测试独立**：每个测试应该可以独立运行，不依赖其他测试的执行顺序或状态
