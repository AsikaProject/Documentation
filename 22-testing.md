# Testing

## Commands

```bash
# All tests
bash build.sh test

# Or directly
go test ./common/... ./lib/... ./daemon/...

# Specific package
go test ./common/config/...

# Specific test
go test ./common/config -run TestLoad

# With verbose
go test -v ./daemon/queue/...

# With race detector
go test -race ./...
```

## testutil Package

### `NewTestDB(t)`
Creates a temporary `bbolt` database for testing. Injects via `db.InitWithStorage()`. Auto-cleaned via `t.Cleanup()`.

### `MockPlatformClient`
Implements `PlatformClient` interface with configurable fields:
- `PRs map[string]*PRRecord` — mock PR storage
- `Err error` — injected error for all methods
- `CIStatus`, `Approvals`, `DiffFiles`, `MergeMethods`, etc.
- Created via `NewMockPlatformClient()`

### `GenerateTestToken(username, role)`
Generates a JWT (`HS256`) with `username`, `role` claims and far-future expiration. Uses `golang-jwt/jwt/v5`.
