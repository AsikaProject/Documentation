# Labeler & Reviewer Auto-Assignment

The labeler and reviewer systems provide automatic labeling and code review assignment for pull requests. They share a common pattern-matching engine and operate on the same event-driven architecture.

## Labeler Rules: Sources and Merge

Label rules can be defined at two levels in the TOML configuration:

- **Global rules** (`[label_rules]`): Apply to all repository groups
- **Group-level rules** (`[[repo_groups.label_rules]]`): Apply only to a specific repository group

When a PR is opened, the system merges group rules with global rules via `mergeRules()`. The merge strategy appends global rules after group rules, meaning **group rules take precedence** over global ones when priorities are equal:

```go
func mergeRules(global, group []models.LabelRule) []models.LabelRule {
    merged := make([]models.LabelRule, 0, len(global)+len(group))
    merged = append(merged, group...)
    merged = append(merged, global...)
    return merged
}
```

After merging, rules are sorted by `Priority` in descending order, so the highest-priority rule is evaluated first. This allows fine-grained control: set a high-priority group-level rule for a specific project, and lower-priority global rules as fallbacks for everything else.

### Exclusive Rules

Each rule has an `Exclusive` boolean flag. When an exclusive rule matches, labeling stops immediately — no further rules are evaluated:

```go
if rule.Exclusive {
    slog.Info("exclusive rule matched, stopping further labeling",
        "label", rule.Label, "pr", pr.PRNumber)
    break
}
```

This is useful for mutually exclusive labels. For example, if a PR touches only documentation, an exclusive `docs` label rule prevents also applying `feature`.

```mermaid
flowchart TD
    A[PR Opened] --> B[Fetch diff files from platform API]
    B --> C[Merge group + global rules]
    C --> D[Sort rules by Priority desc]
    D --> E[Iterate rules]
    E --> F{MatchRule?}
    F -->|Yes| G[Add label via platform API]
    G --> H{Exclusive?}
    H -->|Yes| I[Stop]
    H -->|No| J[Next rule]
    F -->|No| J
    J --> E
```

## MatchRule Matching Engine

The core pattern-matching engine lives in `daemon/labeler/matchRule()`. It supports three scope prefixes that determine what data the pattern is tested against:

| Prefix | Scope | Target Data |
|--------|-------|-------------|
| `file:` (default) | Changed files | List of files from `GetDiffFiles()` |
| `title:` | PR title | The PR title string |
| `author:` | PR author | The PR author username |

When no prefix is specified, `file:` is assumed. The scope is detected by scanning the pattern string for a colon within the first 10 characters. If the prefix is one of `title`, `author`, or `file`, it is stripped and the remainder becomes the actual pattern:

```go
if idx := strings.Index(pattern, ":"); idx > 0 && idx < 10 {
    prefix := strings.ToLower(pattern[:idx])
    if prefix == "title" || prefix == "author" || prefix == "file" {
        scope = prefix
        pat = pattern[idx+1:]
    }
}
```

### Pattern Matching Strategy

The `matchSinglePattern()` function employs a two-phase strategy for each pattern:

1. **Glob matching**: If the pattern contains glob characters (`*`, `?`, `[`), Go's `path.Match()` is tried first
2. **Regex fallback**: If glob fails (or wasn't applicable), the pattern is compiled as a regular expression via `regexp.Compile()` and tested with `MatchString()`

```go
func matchSinglePattern(pattern, file string) bool {
    if strings.ContainsAny(pattern, "*?[") {
        matched, _ := path.Match(pattern, file)
        if matched {
            return true
        }
    }
    // Fall through to regex
    re := regexp.MustCompile(pattern)
    return re.MatchString(file)
}
```

### Regex Compilation Cache

Compiled regex patterns are cached in a global map (`compiledPatterns`) protected by a `sync.RWMutex`. This avoids recompiling the same regex for every PR event, which is important since `regexp.Compile()` is relatively expensive:

```go
var (
    compiledPatterns   = make(map[string]*regexp.Regexp)
    compiledPatternsMu sync.RWMutex
)
```

The cache stores up to as many distinct patterns as are defined in the configuration. Since configuration rarely changes at runtime, this is effectively a one-time compilation per pattern.

```mermaid
flowchart LR
    subgraph "matchSinglePattern"
        P[Pattern string] --> G{Has glob chars?}
        G -->|Yes| PM[path.Match]
        PM -->|Match| TRUE[Return true]
        PM -->|No match| RC
        G -->|No| RC[Check regex cache]
        RC -->|Cached| RM[re.MatchString]
        RC -->|Not found| COMP[regexp.Compile]
        COMP -->|Store in cache| RM
        RM -->|Match| TRUE
        RM -->|No match| FALSE[Return false]
    end
```

### Compound Rules (Conditions + AND/OR)

Beyond simple single-pattern rules, the system supports **compound rules** with multiple conditions and configurable logic. A compound rule contains a list of `Conditions`, each with its own pattern, plus a `Logic` field:

- **AND logic** (default): All conditions must match
- **OR logic**: At least one condition must match

```go
func matchCompoundRule(rule models.LabelRule, files []string, title, author string) bool {
    if len(rule.Conditions) > 0 {
        results := make([]bool, len(rule.Conditions))
        for i, cond := range rule.Conditions {
            results[i] = MatchRule(cond.Pattern, files, title, author)
        }
        logic := strings.ToLower(rule.Logic)
        if logic == "or" {
            for _, r := range results {
                if r { return true }
            }
            return false
        }
        // Default: AND
        for _, r := range results {
            if !r { return false }
        }
        return true
    }
    // Simple rule
    if rule.Pattern != "" {
        return MatchRule(rule.Pattern, files, title, author)
    }
    return false
}
```

This enables sophisticated labeling policies such as:

```toml
# Only label as "frontend" if BOTH a .tsx file changed AND title mentions UI
[[label_rules]]
label = "frontend"
logic = "and"
  [[label_rules.conditions]]
  pattern = "*.tsx"
  [[label_rules.conditions]]
  pattern = "title:ui|frontend|component"
```

### Label Rule Configuration Example

Label rules are defined in the TOML configuration with flexible options:

```toml
# Global rules — apply to all repo groups
[[label_rules]]
pattern = "*.go"
label = "go"
color = "00ADD8"
priority = 10

[[label_rules]]
pattern = "title:ci|pipeline"
label = "ci"
priority = 15
exclusive = true

# Per-repo-group rules — override global defaults
[[repo_groups]]
name = "frontend-team"
  [[repo_groups.label_rules]]
  pattern = "*.tsx"
  label = "react"
  color = "61DAFB"
  priority = 50
```

This configuration ensures `react` label has the highest priority (50) for the frontend team's repo group, while `go` and `ci` are global fallbacks. The `ci` label is exclusive, meaning once a CI-related PR is labeled, no other labels are applied.

### Priority Tuning

Priority values are arbitrary integers. The system sorts descending, so higher numbers win. Common strategies include:

| Priority Range | Use Case |
|---------------|----------|
| 100+ | Override rules for specific repos |
| 50-99 | Category rules (language, framework) |
| 10-49 | Cross-cutting concerns (CI, security) |
| 0-9 | Catch-all / default labels |

## Reviewer Rules Assignment

The reviewer system mirrors the labeler's pattern-matching architecture but assigns human reviewers instead of labels. It is implemented in `daemon/reviewer/reviewer.go`.

### Rule Merge

`mergeReviewRules()` follows the same pattern as the labeler: group rules take precedence, and the merged list is sorted by priority descending:

```go
func mergeReviewRules(global, group []models.ReviewRule) []models.ReviewRule {
    merged := make([]models.ReviewRule, 0, len(global)+len(group))
    merged = append(merged, group...)
    merged = append(merged, global...)
    sort.Slice(merged, func(i, j int) bool {
        return merged[i].Priority > merged[j].Priority
    })
    return merged
}
```

### Match and Assign

The `matchReviewRule()` function delegates directly to the labeler's `MatchRule()`:

```go
func matchReviewRule(rule models.ReviewRule, files []string, title, author string) bool {
    if rule.Pattern == "" {
        return false
    }
    return labeler.MatchRule(rule.Pattern, files, title, author)
}
```

When rules match, reviewers are collected into a deduplicated set (using a `map[string]bool`), then passed to `client.RequestReview()`. Unlike label rules, review rules are **not exclusive** — all matching rules contribute their reviewers.

### HandlePROpenedAnd CodeOwners

There are two entry points:

1. **`HandlePROpened()`**: Applies only review rules. If no rules match, no reviewers are assigned.
2. **`HandlePROpenedWithCodeOwners()`**: Applies review rules first. If no rules match, falls back to CODEOWNERS (see next section).

```mermaid
flowchart TD
    A[PR Opened Event] --> B{Which handler?}
    B -->|HandlePROpened| C[Fetch diff files]
    C --> D[Merge review rules]
    D --> E[Iterate rules]
    E --> F{Match?}
    F -->|Yes| G[Collect reviewers]
    F -->|No| H[Next rule]
    G --> H
    H --> E
    E --> I{Any reviewers?}
    I -->|Yes| J[RequestReview API]
    I -->|No| K[No assignment]

    B -->|HandlePROpenedWithCodeOwners| L[Fetch diff files]
    L --> M[Merge review rules]
    M --> N[Iterate rules + collect]
    N --> O{Any matched?}
    O -->|Yes| J
    O -->|No| P[Fetch CODEOWNERS]
    P --> Q[MatchFiles against diff]
    Q --> R{Any owners?}
    R -->|Yes| J
    R -->|No| K
```

## CODEOWNERS Fallback

When review rules are empty or yield no matches, the system falls back to GitHub-style CODEOWNERS. This is implemented in `daemon/reviewer/codeowners.go`.

### File Location Search

`GetCodeOwnersForRepo()` searches for a CODEOWNERS file in four locations, in order:

1. `CODEOWNERS` (repository root)
2. `.github/CODEOWNERS`
3. `.gitlab/CODEOWNERS`
4. `docs/CODEOWNERS`

The first location found is parsed and cached.

### Last-Match-Wins Parsing

`ParseCodeOwners()` implements GitHub's last-match-wins semantics. Each line is parsed as:
- Lines starting with `#` are comments (skipped)
- Empty lines are skipped
- The first token is the pattern, remaining tokens are owner usernames/teams

Pattern priority is computed as the length of the pattern string (excluding `/` characters). Entries are sorted by priority ascending, so the last match in iteration order effectively wins:

```go
func (co *CodeOwners) Match(filePath string) []string {
    var owners []string
    for _, entry := range co.entries {
        if matchCodeOwnersPattern(entry.pattern, filePath) {
            owners = entry.owners  // Later match overwrites earlier
        }
    }
    return owners
}
```

### Pattern Matching

`matchCodeOwnersPattern()` handles two cases:
- **Absolute patterns** (starting with `/`): matched against the full file path from root
- **Relative patterns** (no leading `/`): tried against every suffix of the file path, allowing matches at any directory level

```go
func matchCodeOwnersPattern(pattern, filePath string) bool {
    if strings.HasPrefix(pattern, "/") {
        pattern = pattern[1:]
        match, _ := path.Match(pattern, filePath)
        return match
    }
    // Try all suffixes of filePath
    for i := 0; i <= len(filePath); i++ {
        suffix := filePath[i:]
        match, _ := path.Match(pattern, suffix)
        if match { return true }
        if i < len(filePath) && filePath[i] == '/' {
            rest := filePath[i+1:]
            match, _ := path.Match(pattern, rest)
            if match { return true }
        }
    }
    return false
}
```

### In-Memory Cache with TTL

CODEOWNERS content is cached in-memory with a 5-minute TTL to avoid repeated API calls:

| Component | Detail |
|-----------|--------|
| Cache structure | `map[string]*CodeOwners` keyed by `owner/repo` |
| TTL | 5 minutes (`codeOwnersCacheTTL`) |
| Concurrency | `sync.RWMutex` for safe concurrent access |
| Eviction | Time-based; stale entries are re-fetched on next access |

### MatchFiles

`MatchFiles()` applies CODEOWNERS matching across all changed files in a PR diff, returning a deduplicated list of owners:

```go
func (co *CodeOwners) MatchFiles(files []string) []string {
    seen := make(map[string]bool)
    var owners []string
    for _, f := range files {
        for _, o := range co.Match(f) {
            if !seen[o] {
                seen[o] = true
                owners = append(owners, o)
            }
        }
    }
    return owners
}
```

```mermaid
sequenceDiagram
    participant W as Webhook/Poller
    participant EB as Event Bus
    participant C as Consumer
    participant R as Reviewer
    participant P as Platform API

    W->>EB: Publish EventPROpened
    EB->>C: Deliver event
    C->>R: HandlePROpenedWithCodeOwners(pr, repoGroup)
    R->>P: GetDiffFiles(owner, repo, prNumber)
    P-->>R: []string{files}
    R->>R: mergeReviewRules + iterate
    alt Rules matched
        R->>P: RequestReview(reviewers)
    else No rules matched
        R->>R: GetCodeOwnersForRepo
        R->>P: GetFileContent(CODEOWNERS)
        P-->>R: CODEOWNERS content
        R->>R: ParseCodeOwners + MatchFiles
        R->>P: RequestReview(owners)
    end
```

## Manual Assignment Endpoints

Two REST API endpoints complement the automatic assignment:

| Endpoint | Description | Permission |
|----------|-------------|------------|
| `POST /api/v1/repos/:repo_group/prs/:pr_id/assign` | Manually assign reviewers | `approve` |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/codeowners-assign` | Re-evaluate CODEOWNERS and assign | `approve` |

These allow operators to override or re-trigger automatic assignment for specific PRs without waiting for a new webhook event.

### Diff Files as Matching Input

Both labeler and reviewer rely on `GetDiffFiles()` to obtain the list of changed files in a PR. This is the critical input for `file:` scoped patterns. The diff file list includes:

- Newly added files
- Modified files
- Renamed files (old path)
- Deleted files

The complete list is iterated during matching. If any file in the diff matches the pattern, the rule triggers. This means a PR that touches both Go files and documentation will match both `*.go` and `*.md` rules unless exclusive flags prevent it.

The diff files are fetched fresh on every event (not cached), ensuring the label and reviewer assignment always reflects the current state of the PR — including after force-pushes that change the diff.

### Event-Driven Trigger Flow

The complete flow from PR event to reviewer assignment involves multiple components:

```mermaid
sequenceDiagram
    participant PR as PR created
    participant WH as Webhook/Poller
    participant EB as Event Bus
    participant C as Consumer
    participant L as Labeler
    participant R as Reviewer
    participant API as Platform API

    PR->>WH: Webhook arrives / Poller detects
    WH->>EB: Publish EventPROpened
    EB->>C: Deliver EventPROpened
    C->>L: HandlePROpened(pr, repoGroup)
    C->>R: HandlePROpenedWithCodeOwners(pr, repoGroup)
    L->>API: GetDiffFiles
    API-->>L: files
    L->>L: mergeRules + match + add labels
    R->>API: GetDiffFiles
    API-->>R: files
    R->>R: mergeReviewRules + match
    alt Rules matched
        R->>API: RequestReview(reviewers)
    else Fallback to CODEOWNERS
        R->>API: GetFileContent(CODEOWNERS)
        API-->>R: content
        R->>R: Parse + MatchFiles
        R->>API: RequestReview(owners)
    end
```

### Edge Cases and Error Handling

| Scenario | Behavior |
|----------|----------|
| Platform API unreachable during diff fetch | Error logged, PR skipped for this cycle |
| No diff files returned (empty PR) | No files to match, no labels/reviewers assigned |
| All patterns malformed | Patterns fail to compile (regex error), silently skipped |
| CODEOWNERS file not found in any location | Returns nil, no fallback reviewers assigned |
| Cache stale (CODEOWNERS modified) | TTL ensures fresh fetch within 5 minutes |
| Multiple platforms per repo group | Each platform handled independently with its own client |
