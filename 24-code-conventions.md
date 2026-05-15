# Code Conventions

This document describes the coding conventions, patterns, and idioms used throughout the Asika codebase. Contributors should follow these conventions to maintain consistency.

## Go Conventions

### Module Name

The Go module is named `asika` (not a path-style like `github.com/user/repo`):

```
module asika
```

Internal packages are referenced as `asika/common/...`, `asika/daemon/...`, etc. This short module name reduces import verbosity:

```go
import (
    "asika/common/config"
    "asika/common/models"
    "asika/daemon/labeler"
)
```

### Package Organization

```
asika/
├── cmd/             # CLI entry points
│   ├── asika/       # CLI tool (management commands)
│   └── asikad/      # Daemon binary
├── common/          # Shared code used by both CLI and daemon
│   ├── auth/        # Authentication and RBAC
│   ├── config/      # Configuration loading and management
│   ├── db/          # Database abstraction (bbolt + MongoDB drivers)
│   ├── events/      # In-process event bus
│   ├── i18n/        # Internationalization
│   ├── models/      # Data models and structs
│   ├── notifier/    # Notification abstractions
│   ├── platforms/   # Platform client interfaces
│   ├── utils/       # Utility functions
│   └── version/     # Build version injection
├── daemon/          # Daemon-only code
│   ├── feed/        # RSS feed
│   ├── labeler/     # Automatic labeling
│   ├── polling/     # Poll-based synchronization
│   ├── platform/    # Chat bot implementations
│   │   ├── discord/
│   │   ├── feishu/
│   │   ├── slack/
│   │   └── telegram/
│   ├── queue/       # Merge queue
│   ├── reports/     # Scheduled reports
│   ├── reviewer/    # Reviewer assignment
│   ├── server/      # HTTP server and API
│   ├── stale/       # Stale PR management
│   ├── syncer/      # Cross-platform synchronization
│   ├── templates/   # Embedded HTML templates
│   └── webhook/     # Webhook processing
├── testutil/        # Test helpers
└── doc/             # Documentation
```

### Naming Conventions

- **Packages**: lowercase, single word where possible (`config`, `models`, `syncer`, `stale`)
- **Exported types**: PascalCase (`SpamDetector`, `PollOptions`, `FeedItem`)
- **Exported functions**: PascalCase (`NewLabeler`, `MatchRule`, `ParseCodeOwners`)
- **Unexported functions**: camelCase (`mergeRules`, `matchPattern`, `pollOnce`)
- **Interfaces**: named for behavior, suffix `-er` where idiomatic (`Notifier`, `PlatformClient`)
- **Constants**: PascalCase for exported, camelCase for unexported

```go
// Good
type SpamDetector struct { ... }
func NewLabeler(...) *Labeler { ... }
func (l *Labeler) HandlePROpened(pr *PRRecord, repoGroup string) { ... }
func mergeRules(global, group []LabelRule) []LabelRule { ... }

// Avoid
type spam_detector struct { ... }
func handle_pr_opened(...) { ... }
```

### Error Handling

Errors are logged with structured slog:

```go
if err != nil {
    slog.Error("failed to process PR", "error", err, "pr", pr.PRNumber)
}
```

**No `panic`/`recover`** in production code. Fatal errors use `slog.Error` + graceful degradation or `os.Exit(1)` at the highest level (main function).

Errors are returned, not swallowed:

```go
// Good
if err := client.ClosePR(ctx, owner, repo, pr.PRNumber); err != nil {
    return fmt.Errorf("close PR: %w", err)
}

// Avoid (in core logic)
if err != nil {
    slog.Error("close PR failed", "error", err)
    // Continue silently
}
```

### Configuration Pattern

Configuration is loaded from TOML files into Go structs via `BurntSushi/toml`. The `config.Current()` function returns a global singleton:

```go
cfg := config.Current()
if cfg == nil {
    return
}
```

Accessing config fields directly:

```go
interval := utils.ParseDuration(cfg.Events.PollingInterval, 30*time.Second)
```

### Platform Client Interface

All platform interactions go through the `PlatformClient` interface in `common/platforms/`. This enables:

1. Mocking in tests
2. Multi-platform support (GitHub, GitLab, Gitea, Bitbucket, Gerrit)
3. Consistent error handling

```go
type PlatformClient interface {
    GetPR(ctx, owner, repo, number) (*PRRecord, error)
    ListPRs(ctx, owner, repo, state) ([]*PRRecord, error)
    ApprovePR(ctx, owner, repo, number) error
    MergePR(ctx, owner, repo, number, method) error
    ClosePR(ctx, owner, repo, number) error
    ReopenPR(ctx, owner, repo, number) error
    CommentPR(ctx, owner, repo, number, body) error
    AddLabel(ctx, owner, repo, number, label, color) error
    RemoveLabel(ctx, owner, repo, number, label) error
    CreateLabel(ctx, owner, repo, name, color, desc) error
    GetDiffFiles(ctx, owner, repo, number) ([]string, error)
    RequestReview(ctx, owner, repo, number, reviewers) error
    // ... and more
}
```

### Event Bus Pattern

Components communicate via an in-process event bus (`common/events/`). The pattern is publish-subscribe:

```go
// Publisher
events.PublishPR(events.EventPROpened, repoGroup, platform, pr, nil)

// Subscriber
ch := events.Subscribe()
for event := range ch {
    switch event.Type {
    case events.EventPROpened:
        handler.HandlePROpened(event.PR, event.RepoGroup)
    }
}
```

Events are delivered synchronously within the same goroutine. For async processing, subscribers run their own goroutines.

### Storage Abstraction

Database access is abstracted through the `db.Storage` interface:

```go
type Storage interface {
    Get(bucket, key) ([]byte, error)
    Put(bucket, key, value) error
    Delete(bucket, key) error
    ForEach(bucket, fn) error
    Close() error
}
```

Currently implemented by bbolt (embedded key-value store). MongoDB support is in development via the v2 driver.

### Notifier Pattern

Notifications follow a strategy pattern with a common interface:

```go
type Notifier interface {
    Send(ctx, title, body) error
    Type() string
}
```

Concrete implementations are selected by type string at runtime:

```go
func createNotifier(nc NotifyConfig) Notifier {
    switch nc.Type {
    case "smtp":     return NewSMTPNotifier(nc.Config)
    case "telegram": return NewTelegramNotifier(nc.Config)
    case "discord":  return NewDiscordNotifier(nc.Config)
    // ...
    }
}
```

## File Structure Conventions

### Per-Component Layout

Each daemon component follows a consistent layout:

```
daemon/<component>/
├── <component>.go           # Core logic, exported API
├── <component>_test.go      # Unit tests
└── (optional sub-files)
```

Examples:

```
daemon/labeler/
├── labeler.go       # Labeler + MatchRule + mergeRules

daemon/reviewer/
├── reviewer.go      # Reviewer + HandlePROpened
├── codeowners.go    # CODEOWNERS parsing + matching

daemon/stale/
├── stale.go         # Manager + CheckAllGroups + processPR
├── template.go      # Comment template rendering

daemon/syncer/
├── syncer.go        # Cross-platform sync
├── spam.go          # SpamDetector

daemon/feed/
├── feed.go          # Feed + RSS generation + subscriber

daemon/reports/
├── reports.go       # Scheduler + cron + formatting

daemon/polling/
├── poller.go        # Poller + state detection
```

### Platform Bot Layout

Chat bots follow a consistent file structure:

```
daemon/platform/<name>/
├── bot.go            # Bot struct, Start/Stop, RBAC
├── commands.go       # Command handlers (help, config, stats)
├── commands_pr.go    # PR command handlers
├── commands_admin.go # Admin command handlers
├── users.go          # User management
├── (*_test.go)       # Tests
```

### Configuration Structure

The main configuration struct hierarchy mirrors the TOML layout:

```go
type Config struct {
    Server     ServerConfig
    Events     EventConfig
    Feed       FeedConfig
    Spam       SpamConfig
    Stale      StaleConfig
    Report     ScheduleConfig
    LabelRules []LabelRule
    ReviewRules []ReviewRule
    Notify     []NotifyConfig
    RepoGroups []RepoGroupConfig
}
```

## Naming Conventions

### Event Types

Event types use PascalCase with the `Event` prefix:

```go
const (
    EventPROpened  EventType = "pr_opened"
    EventPRClosed  EventType = "pr_closed"
    EventPRMerged  EventType = "pr_merged"
    EventPRApproved EventType = "pr_approved"
    EventPRReopened EventType = "pr_reopened"
    EventSpamDetected EventType = "spam_detected"
    EventPRLabeled EventType = "pr_labeled"
)
```

### Cache Variables

Cache maps use `sync.RWMutex` with the naming pattern `{name}Cache`, `{name}CacheMu`, and optionally `{name}CacheTTL`:

```go
var (
    codeOwnersCache     = make(map[string]*CodeOwners)
    codeOwnersCacheMu   sync.RWMutex
    codeOwnersCacheTTL  = 5 * time.Minute
    codeOwnersCacheTime = make(map[string]time.Time)
)
```

### Bot RBAC

Bots use three ID maps for role-based access:

```go
type Bot struct {
    adminIDs    map[string]bool   // Full access
    operatorIDs map[string]bool   // PR operations + queue
    viewerIDs   map[string]bool   // Read-only
}
```

The `isAdmin()` method checks if **any** map has entries; if all are empty, the bot is "open" (no auth):

```go
func (b *Bot) isAdmin(userID string) bool {
    if len(b.adminIDs) == 0 && len(b.operatorIDs) == 0 && len(b.viewerIDs) == 0 {
        return true  // Open mode
    }
    return b.adminIDs[userID]
}
```

### Godoc Style

Exported symbols have doc comments. Comments are complete sentences:

```go
// SpamDetector detects and handles spam PRs based on configured rules.
// It checks for excessive PR frequency by author and keywords in PR titles.
type SpamDetector struct { ... }

// NewSpamDetector creates a new spam detector with the given configuration.
// Platform clients should be set later via SetClients().
func NewSpamDetector(cfg *models.Config) *SpamDetector { ... }
```

## Testing Conventions

- Test files follow `_test.go` naming alongside source
- Mock clients from `testutil` package
- `NewTestDB(t)` for database-backed tests
- `GenerateTestToken()` for authenticated HTTP tests
- `t.Helper()` on test utility functions
- `t.Cleanup()` for resource cleanup

## Commit Conventions

From `CONTRIBUTING.md`:

- Concise title, capitalized, ≤ 50 characters
- Body explains "what," "why," and "how" (≤ 200 chars)
- Example: `- Add feishu bot support by PR #xxx`
- Version suffixes indicate commit type: HF, CVE, DEV, DEP, REL
