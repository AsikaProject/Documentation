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

---

## 七、标签规则合并完整流程图

### 7.1 合并流程总览

标签规则合并分为三个步骤：合并 → 排序 → 匹配。以下流程图展示了从全局规则 + 仓库组规则到最终标签应用的完整链路：

```mermaid
flowchart TD
    A["Labeler.HandlePROpened<br/>(pr, repoGroup)"] --> B["获取全局 LabelRules"]
    A --> C["获取仓库组 LabelRules"]

    B --> D["mergeRules(global, group)"]
    C --> D

    D --> E["合并规则列表<br/>group 规则在前, global 在后"]
    E --> F["sort.Slice<br/>按 Priority 降序排列"]

    F --> G["遍历排序后的规则"]
    G --> H{matchCompoundRule<br/>匹配?}
    H -->|否| I["下一条规则"]
    H -->|是| J["client.AddLabel<br/>添加标签"]

    J --> K{rule.Exclusive?}
    K -->|是| L["break<br/>停止后续匹配"]
    K -->|否| I

    I --> M{还有规则?}
    M -->|是| G
    M -->|否| N["流程结束"]

    style D fill:#3498db,color:#fff
    style F fill:#e67e22,color:#fff
    style L fill:#e74c3c,color:#fff
```

### 7.2 mergeRules 实现

```go
func mergeRules(global, group []models.LabelRule) []models.LabelRule {
    merged := make([]models.LabelRule, 0, len(global)+len(group))
    merged = append(merged, group...)   // 组规则优先
    merged = append(merged, global...)  // 全局规则在后
    return merged
}
```

合并策略是：**组规则优先于全局规则**。当相同优先级的规则冲突时，组规则胜出。这允许全局定义通用的兜底规则，而特定仓库组通过组规则覆盖。

### 7.3 Priority 降序排序

```go
sort.Slice(rules, func(i, j int) bool {
    return rules[i].Priority > rules[j].Priority
})
```

排序使用降序（高优先级在前）。优先级为整数值，建议的规划：

| 优先级范围 | 用途 | 示例 |
|-----------|------|------|
| 100+ | 特定仓库覆盖规则 | 前端团队的 react 标签 (50) |
| 50-99 | 类别规则（语言、框架） | go (10), python (10) |
| 10-49 | 跨领域规则（CI、安全） | ci (15), security |
| 0-9 | 兜底 / 默认标签 | other (1) |

### 7.4 Exclusive 短路机制

当匹配到的规则标记为 `Exclusive: true` 时，后续所有规则都会被跳过：

```go
if rule.Exclusive {
    slog.Info("exclusive rule matched, stopping further labeling",
        "label", rule.Label, "pr", pr.PRNumber)
    break
}
```

典型用例：如果 PR 标题包含 "ci"，标记为 ci 标签后不再添加其他标签。这避免了 CI 相关 PR 被错误打上 feature 或 bug 标签。

### 7.5 规则匹配示例

| PR 变更 | 匹配规则 | 优先级 | Exclusive | 结果 |
|---------|---------|--------|-----------|------|
| 修改 *.go | pattern: *.go, label: go | 10 | false | 添加 go 标签 |
| 标题含 "ci" | pattern: title:ci, label: ci | 15 | true | 添加 ci 标签，停止 |
| 修改 *.tsx | pattern: *.tsx, label: react | 50 | false | 添加 react 标签 |
| 修改 *.md | 无匹配 | - | - | 不添加标签 |

---

## 八、MatchRule glob/regex 双路径匹配流程图

### 8.1 双路径匹配策略

matchSinglePattern 函数采用双路径匹配策略：先尝试 glob 匹配，如果不匹配则回退到正则匹配：

```mermaid
flowchart TD
    A["matchSinglePattern<br/>(pattern, target)"] --> B{pattern 含有<br/>* ? [ ?}
    B -->|是| C["path.Match(pattern, target)<br/>Glob 匹配"]
    B -->|否| D["跳过 Glob<br/>直接进入正则"]

    C --> E{匹配成功?}
    E -->|是| F["return true ✓"]
    E -->|否| G["进入正则匹配<br/>作为回退"]

    D --> G
    G --> H["compiledPatterns<br/>正则缓存查找"]
    H --> I{缓存命中?}
    I -->|是| J["使用缓存的 regexp.Regexp"]
    I -->|否| K["regexp.Compile(pattern)<br/>编译正则"]
    K --> L["存入 compiledPatterns<br/>sync.RWMutex 保护"]
    L --> J

    J --> M["re.MatchString(target)"]
    M --> N{匹配成功?}
    N -->|是| O["return true ✓"]
    N -->|否| P["return false ✗"]

    style C fill:#3498db,color:#fff
    style K fill:#e67e22,color:#fff
```

### 8.2 Glob 匹配

Glob 匹配使用 Go 标准库的 `path.Match`，支持三种通配符：

```go
func matchSinglePattern(pattern, file string) bool {
    if strings.ContainsAny(pattern, "*?[") {
        matched, _ := path.Match(pattern, file)
        if matched {
            return true
        }
    }
    // fall through to regex...
}
```

| 通配符 | 含义 | 示例 | 匹配 | 不匹配 |
|--------|------|------|------|--------|
| `*` | 任意非 `/` 字符序列 | `*.go` | main.go, foo.go | main.rs |
| `?` | 单个任意非 `/` 字符 | `file?.go` | file1.go, fileA.go | file10.go |
| `[...]` | 字符类 | `file[0-9].go` | file1.go, file5.go | fileA.go |

### 8.3 正则匹配

正则匹配作为 glob 失败后的回退方案。正则模式可以表达 glob 无法处理的复杂匹配逻辑：

```go
compiledPatternsMu.Lock()
re, ok := compiledPatterns[pattern]
if !ok {
    re, err = regexp.Compile(pattern)
    if err != nil {
        compiledPatternsMu.Unlock()
        return false
    }
    compiledPatterns[pattern] = re
}
compiledPatternsMu.Unlock()
return re.MatchString(file)
```

### 8.4 正则缓存

compiledPatterns 缓存是一个受 sync.RWMutex 保护的全局 map：

```mermaid
flowchart LR
    subgraph "缓存结构"
        MAP["compiledPatterns<br/>map[string]*regexp.Regexp"]
        MU["sync.RWMutex"]
    end

    subgraph "读写操作"
        READ["编译前: RLock + 读 map"]
        WRITE["未命中: Lock + 编译 + 写入"]
    end

    READ --> HIT{命中?}
    HIT -->|是| USE["使用缓存的 Regexp"]
    HIT -->|否| WRITE
    WRITE --> USE

    style MAP fill:#3498db,color:#fff
    style MU fill:#e67e22,color:#fff
```

缓存的生命周期与进程一致。配置变更后可以通过重启进程刷新缓存。由于配置在运行时很少变更，这相当于每个模式只编译一次。

---

## 九、复合规则的 AND/OR 逻辑匹配流程图

### 9.1 复合规则结构

复合规则包含多个 Conditions 和一个 Logic 字段。每个 Condition 有自己的 Pattern（支持 file:/title:/author: 前缀）：

```toml
[[label_rules]]
label = "frontend"
logic = "and"    # 或 "or"
  [[label_rules.conditions]]
  pattern = "*.tsx"
  [[label_rules.conditions]]
  pattern = "title:ui|frontend"
```

### 9.2 AND/OR 逻辑匹配

```mermaid
flowchart TD
    A["matchCompoundRule<br/>(rule, files, title, author)"] --> B{len(rule.Conditions) > 0?}
    B -->|否| C{rule.Pattern != ""?}
    C -->|是| D["MatchRule(单模式)"] --> E["返回结果"]

    B -->|是| F["初始化结果数组<br/>results = []bool"]
    F --> G["遍历每个 Condition"]

    G --> H["MatchRule(cond.Pattern)<br/>匹配当前条件"]
    H --> I["存储结果到 results[i]"]
    I --> J{还有条件?}
    J -->|是| G
    J -->|否| K["检查 Logic 字段"]

    K --> L{logic == "or"?}
    L -->|是| M[结果数组]
    L -->|否| N[默认为 and]

    M --> O{任一为 true?}
    O -->|是| P["return true ✓"]
    O -->|否| Q["return false ✗"]

    N --> R{全部为 true?}
    R -->|是| P
    R -->|否| Q

    style P fill:#2ecc71,color:#fff
    style Q fill:#e74c3c,color:#fff
```

### 9.3 实现代码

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
        for _, r := range results {
            if !r { return false }
        }
        return true
    }
    if rule.Pattern != "" {
        return MatchRule(rule.Pattern, files, title, author)
    }
    return false
}
```

### 9.4 AND 逻辑示例

```toml
[[label_rules]]
label = "fullstack"
logic = "and"
  [[label_rules.conditions]]
  pattern = "*.go"
  [[label_rules.conditions]]
  pattern = "*.tsx"
```
仅当 PR 同时修改了 Go 文件和 TypeScript 文件时才打上 fullstack 标签。

### 9.5 OR 逻辑示例

```toml
[[label_rules]]
label = "documentation"
logic = "or"
  [[label_rules.conditions]]
  pattern = "*.md"
  [[label_rules.conditions]]
  pattern = "docs/*"
  [[label_rules.conditions]]
  pattern = "title:docs|documentation"
```
PR 修改了 .md 文件、或修改了 docs/ 目录下的文件、或标题包含 "docs"/"documentation"，只要满足任意一个条件就打上 documentation 标签。

### 9.6 逻辑对比

| 逻辑 | 行为 | 适用场景 |
|------|------|---------|
| AND | 所有条件必须同时满足 | 多维度分类（需要 changes + title 同时匹配） |
| OR | 至少一个条件满足 | 宽泛分类（任意匹配即打标签） |
| 无 Conditions | 单个 Pattern 直接匹配 | 简单标签规则 |

---

## 十、Reviewer 审查规则分配 Sequence 图

### 10.1 审查规则分配完整流程

以下 sequence 图展示了从 PR 打开事件到 reviewer 成功分配的完整链路：

```mermaid
sequenceDiagram
    participant EB as Event Bus
    participant C as Consumer
    participant R as Reviewer
    participant L as Labeler.MatchRule
    participant API as Platform API

    EB->>C: EventPROpened
    C->>R: HandlePROpened(pr, repoGroup)
    activate R

    R->>R: 获取 config + client + group
    R->>R: mergeReviewRules(global, group)
    Note over R: 组规则优先, 按 priority 降序

    R->>API: GetDiffFiles(owner, repo, prNumber)
    API-->>R: []string{files}

    loop 每条审查规则
        R->>R: matchReviewRule(rule, files, title, author)
        R->>L: MatchRule(rule.Pattern, files, title, author)
        L-->>R: true/false

        alt 匹配成功
            R->>R: 收集 reviewers 到 set
            Note over R: map[string]bool 去重
        else 不匹配
            R->>R: 跳过该规则
        end
    end

    R->>R: 检查 reviewerSet 是否为空
    alt reviewerSet 非空
        R->>R: 转换为 []string 列表
        R->>API: RequestReview(owner, repo, prNumber, reviewers)
        API-->>R: 成功/失败
        alt 请求成功
            R->>R: slog.Info "reviewers assigned"
        else 请求失败
            R->>R: slog.Error "request failed"
        end
    else 无匹配规则
        R->>R: 不分配 reviewer
    end

    deactivate R
```

### 10.2 mergeReviewRules 实现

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

与标签规则的 mergeRules 完全相同：组规则优先，全局规则兜底，按 Priority 降序排列。

### 10.3 matchReviewRule 实现

```go
func matchReviewRule(rule models.ReviewRule, files []string, title, author string) bool {
    if rule.Pattern == "" {
        return false
    }
    return labeler.MatchRule(rule.Pattern, files, title, author)
}

type ReviewRule struct {
    Pattern  string
    Reviewers []string
    Priority  int
}
```

审查规则复用了 Labeler 的 MatchRule 引擎，支持同样的 file:/title:/author: 前缀。但 ReviewRule 包含的是审查者列表而非标签名。

### 10.4 与标签规则的关键区别

| 特性 | 标签规则 | 审查规则 |
|------|---------|---------|
| 输出 | 标签名 | 审查者用户名列表 |
| Exclusive | 支持（短路） | 不支持（全部收集） |
| 去重 | 不需要 | map[string]bool 去重 |
| 优先级用途 | 决定匹配顺序 | 决定匹配顺序 |

审查规则不支持 Exclusive 的原因是：通常一个 PR 需要多个领域的审查者，而非唯一标签那样互斥。

---

## 十一、CODEOWNERS 查找位置优先级和解析流程

### 11.1 四个查找位置

GetCodeOwnersForRepo 按顺序在四个路径中查找 CODEOWNERS 文件：

```mermaid
flowchart TD
    A["GetCodeOwnersForRepo<br/>(ctx, client, owner, repo)"] --> B["构建 cacheKey = owner/repo"]

    B --> C{"缓存命中且<br/>未过期?"}
    C -->|是| D["返回缓存的 CodeOwners"]
    C -->|否| E["遍历查找位置列表"]

    E --> F1["1. CODEOWNERS<br/>仓库根目录"]
    F1 --> G1{找到?}
    G1 -->|是| H["解析内容"]
    G1 -->|否| F2

    F2["2. .github/CODEOWNERS"]
    F2 --> G2{找到?}
    G2 -->|是| H
    G2 -->|否| F3

    F3["3. .gitlab/CODEOWNERS"]
    F3 --> G3{找到?}
    G3 -->|是| H
    G3 -->|否| F4

    F4["4. docs/CODEOWNERS"]
    F4 --> G4{找到?}
    G4 -->|是| H
    G4 -->|否| I

    H --> J["ParseCodeOwners(content)"]
    J --> K["存入缓存<br/>设置时间戳"]
    K --> L["返回 CodeOwners ✓"]

    I --> M["所有位置都未找到"]
    M --> N["返回 nil"]

    style H fill:#2ecc71,color:#fff
    style M fill:#e74c3c,color:#fff
```

### 11.2 查找顺序代码

```go
locations := []string{
    "CODEOWNERS",
    ".github/CODEOWNERS",
    ".gitlab/CODEOWNERS",
    "docs/CODEOWNERS",
}
for _, loc := range locations {
    content, err := client.GetFileContent(ctx, owner, repo, loc)
    if err == nil && content != "" {
        co := ParseCodeOwners(content)
        // 缓存 + 返回
        return co, nil
    }
}
```

查找顺序是固定的：根目录优先，其次 .github/，再次 .gitlab/，最后 docs/。找到第一个就返回，不会继续查找。

### 11.3 Last-Match-Wins 解析

ParseCodeOwners 实现 GitHub 风格的 last-match-wins 语义：

```mermaid
flowchart TD
    A["ParseCodeOwners(content)"] --> B["按换行分割 lines"]

    B --> C["遍历每行"]
    C --> D{"空行 或 # 注释?"}
    D -->|是| E["跳过"]
    D -->|否| F["strings.Fields 分割"]

    F --> G{至少 2 个字段?}
    G -->|否| E
    G -->|是| H["parts[0] = pattern<br/>parts[1:] = owners"]

    H --> I["计算 priority =<br/>len(去掉/后的pattern)"]
    I --> J["添加 entry 到列表"]

    J --> K{还有行?}
    K -->|是| C
    K -->|否| L["按 priority 升序排序"]

    L --> M["返回 CodeOwners"]

    style L fill:#3498db,color:#fff
```

```go
func (co *CodeOwners) Match(filePath string) []string {
    var owners []string
    for _, entry := range co.entries {
        if matchCodeOwnersPattern(entry.pattern, filePath) {
            owners = entry.owners  // 后匹配覆盖前匹配
        }
    }
    return owners
}
```

### 11.4 规则示例

```
# 全局默认所有者
* @global-team

# Go 文件
*.go @go-maintainer

# 文档
/docs/* @docs-team

# 关键目录（优先匹配）
/src/core/ @core-maintainer
```

对于文件 `src/core/server.go`：
1. `*` 匹配 → owners = [@global-team]
2. `*.go` 匹配 → owners = [@go-maintainer] （覆盖）
3. `/docs/*` 不匹配 → 跳过
4. `/src/core/` 不匹配 → 跳过

最终结果：[@go-maintainer]。更具体的 `*.go` 覆盖了通用的 `*`。

---

## 十二、5 分钟 TTL 缓存的 Cache-Aside 模式图

### 12.1 Cache-Aside 模式

CODEOWNERS 缓存使用 Cache-Aside（延迟加载）模式，TTL 为 5 分钟：

```mermaid
sequenceDiagram
    participant R as Reviewer
    participant Cache as codeOwnersCache
    participant API as Platform API

    Note over R: 第一次请求
    R->>Cache: GetCodeOwnersForRepo(owner/repo)
    Cache->>Cache: RLock + 检查 map
    Cache-->>R: 未命中 (cache miss)

    R->>API: GetFileContent(CODEOWNERS ...)
    API-->>R: CODEOWNERS 内容

    R->>R: ParseCodeOwners 解析
    R->>Cache: Lock + 存入缓存
    R->>Cache: 记录时间戳

    Note over R: 后续请求 (5 分钟内)
    R->>Cache: GetCodeOwnersForRepo(owner/repo)
    Cache->>Cache: RLock + 检查 map
    Cache->>Cache: 检查 TTL (time.Since < 5min)
    Cache-->>R: 返回缓存的 CodeOwners

    Note over R: 超过 5 分钟后
    R->>Cache: GetCodeOwnersForRepo(owner/repo)
    Cache->>Cache: RLock + 检查 map
    Cache->>Cache: TTL 过期 (time.Since >= 5min)
    Cache-->>R: 未命中 (重新 fetch)

    R->>API: GetFileContent(CODEOWNERS ...)
    API-->>R: CODEOWNERS 最新内容
    R->>Cache: 更新缓存和时间戳
```

### 12.2 缓存实现

```go
var (
    codeOwnersCache     = make(map[string]*CodeOwners)
    codeOwnersCacheMu   sync.RWMutex
    codeOwnersCacheTTL  = 5 * time.Minute
    codeOwnersCacheTime = make(map[string]time.Time)
)

func GetCodeOwnersForRepo(ctx context.Context, client platforms.PlatformClient,
    owner, repo string) (*CodeOwners, error) {

    cacheKey := fmt.Sprintf("%s/%s", owner, repo)

    codeOwnersCacheMu.RLock()
    if co, ok := codeOwnersCache[cacheKey]; ok {
        if ts, ok := codeOwnersCacheTime[cacheKey]; ok && time.Since(ts) < codeOwnersCacheTTL {
            codeOwnersCacheMu.RUnlock()
            return co, nil
        }
    }
    codeOwnersCacheMu.RUnlock()

    // Cache miss or expired: fetch from API
    // ...

    codeOwnersCacheMu.Lock()
    codeOwnersCache[cacheKey] = co
    codeOwnersCacheTime[cacheKey] = time.Now()
    codeOwnersCacheMu.Unlock()
    return co, nil
}
```

### 12.3 缓存属性

| 属性 | 值 |
|------|-----|
| 模式 | Cache-Aside（延迟加载） |
| 数据结构 | map[string]*CodeOwners |
| Key | {owner}/{repo} |
| TTL | 5 分钟 |
| 并发控制 | sync.RWMutex（读多写少优化） |
| 驱逐策略 | 基于时间，访问时惰性检查 |
| 手动清空 | ClearCodeOwnersCache() 用于测试 |

### 12.4 TTL 选择理由

5 分钟 TTL 的权衡考量：

| 因素 | 影响 | 选择理由 |
|------|------|---------|
| CODEOWNERS 变更频率 | 低 | 很少修改，5 分钟足够新鲜 |
| API 调用成本 | 高 | 避免每次 PR 事件都请求 API |
| 响应时间 | 敏感 | 缓存命中时零 API 延迟 |
| 一致性要求 | 低 | 5 分钟内使用旧数据可接受 |

---

## 十三、完整触发流程 Sequence 图

### 13.1 Webhook 触发链路

完整的触发流程从 webhook/poller 通过事件总线到达 Consumer，再分发到 Labeler 和 Reviewer：

```mermaid
sequenceDiagram
    participant W as Webhook/Poller
    participant EB as Event Bus
    participant C as Consumer
    participant L as Labeler
    participant R as Reviewer
    participant CO as CodeOwners
    participant API as Platform API

    W->>EB: Publish EventPROpened
    activate EB
    EB->>C: 事件分发
    deactivate EB
    activate C

    C->>C: 获取 PR + RepoGroup

    par 并行处理
        C->>L: HandlePROpened(pr, repoGroup)
        activate L
        L->>API: GetDiffFiles(owner, repo, prNumber)
        API-->>L: []string{files}
        L->>L: mergeRules + sort by priority
        loop 每条标签规则
            L->>L: matchCompoundRule
            alt 匹配成功
                L->>API: AddLabel
                alt Exclusive
                    L->>L: break
                end
            end
        end
        deactivate L

        C->>R: HandlePROpenedWithCodeOwners(pr, repoGroup)
        activate R
        R->>API: GetDiffFiles(owner, repo, prNumber)
        API-->>R: []string{files}
        R->>R: mergeReviewRules + sort

        loop 每条审查规则
            R->>R: matchReviewRule
            alt 匹配成功
                R->>R: 收集 reviewer
            end
        end

        alt 有匹配的审查规则
            R->>API: RequestReview(reviewers)
        else 无匹配
            R->>CO: GetCodeOwnersForRepo
            activate CO
            CO->>API: GetFileContent(CODEOWNERS)
            API-->>CO: content
            CO->>CO: ParseCodeOwners + MatchFiles
            CO-->>R: []string{owners}
            deactivate CO
            alt 有匹配的 owners
                R->>API: RequestReview(owners)
            end
        end
        deactivate R
    end

    deactivate C
```

### 13.2 Poller 触发场景

当 webhook 不可用或配置为 polling 模式时，Poller 负责定期检测 PR 状态变更：

```mermaid
flowchart TD
    A["Poller.Start()"] --> B["定时器 interval"]
    B --> C["pollOnce()"]

    C --> D["遍历 RepoGroups"]
    D --> E["遍历平台的 ListPRs"]

    E --> F["比较本地和远程状态"]
    F --> G{状态变化?}
    G -->|open -> merged| H["Publish EventPRMerged"]
    G -->|open -> closed| I["Publish EventPRClosed"]
    G -->|新 PR| J["Publish EventPROpened"]

    H --> K["consumer -> syncer.SyncOnMerge"]
    I --> L["consumer -> labeler.Cleanup"]
    J --> M["consumer -> labeler.HandlePROpened + reviewer.HandlePROpenedWithCodeOwners"]

    K --> N["写入数据库"]
    L --> N
    M --> N

    style H fill:#2ecc71,color:#fff
    style J fill:#3498db,color:#fff
```

Poller 使用 30 秒（默认）的轮询间隔。当检测到 PR 状态变更时，通过与 webhook 相同的事件总线分发事件，Consumer 使用相同的 Handler 处理。

### 13.3 事件总线角色

```mermaid
flowchart LR
    subgraph "事件生产者"
        W["Webhook Server"]
        P["Poller"]
    end

    subgraph "事件总线"
        CH["Channel / Queue"]
    end

    subgraph "事件消费者"
        C["Consumer"]
    end

    subgraph "事件处理器"
        L1["Labeler<br/>HandlePROpened"]
        R1["Reviewer<br/>HandlePROpenedWithCodeOwners"]
        S1["Syncer<br/>SyncOnMerge"]
        ST1["Stale<br/>HandleActivity"]
    end

    W --> CH
    P --> CH
    CH --> C
    C --> L1
    C --> R1
    C --> S1
    C --> ST1
```

事件总线的设计使得生产者（Webhook / Poller）和消费者（Consumer）解耦。新的消费者可以订阅任意事件类型而不影响现有逻辑。

---

## 十四、配置详解和优先级调优

### 14.1 完整配置模板

```toml
# 全局标签规则
[[label_rules]]
pattern = "*.go"
label = "go"
color = "00ADD8"
priority = 10

[[label_rules]]
pattern = "title:ci|pipeline|workflow"
label = "ci"
priority = 15
exclusive = true

[[label_rules]]
pattern = "author:dependabot"
label = "dependencies"
priority = 20
exclusive = true

# 复合规则示例
[[label_rules]]
label = "frontend"
logic = "and"
priority = 50
  [[label_rules.conditions]]
  pattern = "*.tsx"
  [[label_rules.conditions]]
  pattern = "*.css"

# 全局审查规则
[[review_rules]]
pattern = "*.go"
priority = 10
reviewers = ["go-team"]

# 仓库组配置
[[repo_groups]]
name = "frontend-team"
github = "org/frontend"

  # 组级标签规则（覆盖全局）
  [[repo_groups.label_rules]]
  pattern = "*.tsx"
  label = "react"
  color = "61DAFB"
  priority = 100

  # 组级审查规则
  [[repo_groups.review_rules]]
  pattern = "src/components/*"
  priority = 50
  reviewers = ["ui-team", "ux-team"]
```

### 14.2 优先级策略建议

| 场景 | 策略 | 优先级值 |
|------|------|---------|
| 特定仓库覆盖 | 仓库组规则使用高优先级 | 100+ |
| 语言/框架检测 | 根据变更文件类型打标签 | 10-50 |
| 跨领域规则 | CI、安全、依赖相关 | 10-20 |
| 作者规则 | 机器人 PR 自动标记 | 15-25 |
| Exclusive 规则 | 互斥标签（ci、docs） | 15-20 |
| 兜底规则 | 其他所有未匹配 | 0-5 |

注意事项：
- Exclusive 规则应放在高优先级，确保在匹配时及时短路
- 复合规则（AND/OR）的优先级应高于其包含的简单规则
- 作者规则的 Exclusive 可防止机器人 PR 被错误标记为其他类别

---

## 十五、多平台支持详解

### 15.1 平台抽象

Labeler 和 Reviewer 通过 PlatformClient 接口与不同平台交互：

```mermaid
flowchart TD
    A["PlatformClient 接口"] --> B["GetDiffFiles"]
    A --> C["AddLabel / RemoveLabel"]
    A --> D["RequestReview"]
    A --> E["GetFileContent"]
    A --> F["ListPRs"]
    A --> G["MergePR / ClosePR"]

    B --> H["GitHub 实现"]
    B --> I["GitLab 实现"]
    B --> J["Gitea 实现"]

    C --> H
    C --> I
    C --> J

    D --> H
    D --> I
    D --> J

    E --> H
    E --> I
    E --> J
```

每个平台实现同样的接口，Labeler 和 Reviewer 不需要关心底层平台差异。

### 15.2 跨平台差异

| 特性 | GitHub | GitLab | Gitea |
|------|--------|--------|-------|
| Diff API | /pulls/{number}/files | /merge_requests/{number}/changes | /pulls/{number}/files |
| 标签颜色 | 十六进制颜色码 | 十六进制颜色码 | 十六进制颜色码 |
| 审查者 API | /pulls/{number}/requested_reviewers | /merge_requests/{number}/reviewers | /pulls/{number}/requested_reviewers |
| CODEOWNERS | 原生支持 | 需要自定义 | 需要自定义 |

---

## 十六、错误处理与边缘场景

### 16.1 错误处理矩阵

| 场景 | 错误类型 | 系统行为 | 用户感知 |
|------|---------|---------|---------|
| API 调用超时 | 网络错误 | 日志记录，跳过该 PR | 标签/审查未应用 |
| 标签已存在 | 重复错误 | 静默忽略 | 无影响 |
| 审查者不存在 | 400 错误 | 日志记录 | 部分审查者缺失 |
| Diff 文件为空 | 正常情况 | 跳过 | 无标签/审查 |
| 正则编译失败 | 配置错误 | 日志记录，跳过该规则 | 规则未生效 |
| CODEOWNERS 未找到 | 正常情况 | 返回 nil | 使用审查规则结果 |

### 16.2 保护机制

并发保护：

```go
compiledPatternsMu sync.RWMutex  // 正则缓存并发保护
codeOwnersCacheMu sync.RWMutex   // CODEOWNERS 缓存并发保护
```

Consumer 调用 Labeler 和 Reviewer 是异步的，但每个 handler 内部可能被多个 goroutine 同时调用。sync.RWMutex 确保并发安全。

### 16.3 测试建议

| 测试类型 | 测试内容 | 工具 |
|---------|---------|------|
| 单元测试 | MatchRule 模式匹配 | 标准 Go 测试 |
| 单元测试 | mergeRules 排序和合并 | 标准 Go 测试 |
| 单元测试 | ParseCodeOwners 解析 | 标准 Go 测试 |
| 单元测试 | matchCompoundRule AND/OR | 标准 Go 测试 |
| 集成测试 | HandlePROpened 全流程 | mock PlatformClient |
| 集成测试 | GetCodeOwnersForRepo 缓存 | mock API + 计时 |
| 缓存测试 | TTL 过期和刷新 | 时间操纵 |

单元测试覆盖了 core logic：模式匹配、规则合并、CODEOWNERS 解析。集成测试使用 mock PlatformClient 模拟平台 API。
