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
