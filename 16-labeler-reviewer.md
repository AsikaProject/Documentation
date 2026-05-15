# 自动标签与审查者分配

## Labeler — 自动标签系统

### 1. 规则来源

标签规则来自两个层级：

- **全局规则**: `config.LabelRules` — 适用于所有仓库组
- **仓库组规则**: `group.LabelRules` — 仅适用于特定仓库组

### 2. 规则合并

```go
func mergeRules(global, group []models.LabelRule) []models.LabelRule {
    merged := append(group, global...)
    return merged
}
```

合并逻辑：
- 仓库组规则排在全局规则之前（优先遍历）
- 合并后按 `Priority` 字段**降序排序**（高优先级在前）
- 遍历规则列表时，第一个匹配即生效；若 `Exclusive == true` 则停止后续匹配

### 3. 模式匹配 — 作用域前缀

`MatchRule` 函数支持三种作用域前缀，通过 `pattern:value` 格式识别：

| 前缀 | 作用域 | 匹配目标 |
|------|--------|----------|
| `file:`（默认） | 变更文件列表 | PR 的 diff 文件路径 |
| `title:` | PR 标题 | `pr.Title` |
| `author:` | PR 作者 | `pr.Author` |

前缀识别逻辑：查找第一个 `:`，若左侧为 `file`/`title`/`author` 则提取为作用域。

### 4. 匹配方式 — Glob + 正则

`matchSinglePattern` 函数采用两级匹配策略：

```mermaid
flowchart TD
    A[匹配模式串] --> B{含 * ? [ ?}
    B -- 是 --> C[path.Match Glob 匹配]
    C --> D{匹配成功?}
    D -- 是 --> E[返回 true]
    D -- 否 --> F[尝试正则匹配]
    B -- 否 --> F
    F --> G[编译缓存中查找]
    G --> H{缓存命中?}
    H -- 否 --> I[regexp.Compile 编译]
    I --> J[存入 compiledPatterns 缓存]
    H -- 是 --> K[使用缓存的正则]
    J --> K
    K --> L[re.MatchString 匹配]
    L --> E
```

- **Glob 匹配**: 使用 `path.Match(pattern, file)`，仅当模式包含 `*`、`?`、`[` 时尝试
- **正则匹配**: 使用 `regexp.Compile` 编译，编译结果缓存在全局 `map[string]*regexp.Regexp` 中，带 `sync.RWMutex` 保护

### 5. 复合规则 — Conditions + AND/OR + Exclusive

支持简单规则（单 `Pattern` 字段）和复合规则（`Conditions` 数组）：

```go
type LabelRule struct {
    Pattern    string            // 简单规则模式
    Label      string            // 标签名
    Color      string            // 标签颜色（默认 ededed）
    Priority   int               // 优先级
    Exclusive  bool              // 排他：匹配后停止后续规则
    Conditions []LabelCondition  // 复合规则条件数组
    Logic      string            // 条件逻辑："and"（默认）| "or"
}

type LabelCondition struct {
    Pattern string
}
```

复合规则匹配流程：

```mermaid
flowchart TD
    A[LabelRule] --> B{Conditions 非空?}
    B -- 否 --> C[使用 Pattern 简单匹配]
    C --> D[MatchRule 返回结果]
    B -- 是 --> E[遍历 Conditions]
    E --> F[每个条件调用 MatchRule]
    F --> G{Logic 类型?}
    G -- OR --> H[任一条件匹配 → true]
    G -- AND 默认 --> I[全部条件匹配 → true]
    H --> J[返回匹配结果]
    I --> J
    J --> K{匹配 && Exclusive?}
    K -- 是 --> L[添加标签后 break 停止]
    K -- 否 --> M[继续遍历下一条规则]
```

## Reviewer — 审查者分配

### 1. 审查规则分配

流程：

```mermaid
flowchart LR
    A[全局 ReviewRules] --> C[mergeReviewRules]
    B[仓库组 ReviewRules] --> C
    C --> D[按 Priority 降序]
    D --> E[获取 Diff 文件]
    E --> F[遍历规则]
    F --> G[matchReviewRule]
    G --> H[匹配成功?]
    H -- 是 --> I[添加审查者到 Set]
    H -- 否 --> F
    I --> J[RequestReview]
```

`matchReviewRule` 复用 labeler 包的 `MatchRule` 引擎：

```go
func matchReviewRule(rule models.ReviewRule, files []string, title, author string) bool {
    return labeler.MatchRule(rule.Pattern, files, title, author)
}
```

审查者去重：使用 `map[string]bool` 收集所有匹配规则的审查者，最终调用 `client.RequestReview`。

### 2. CODEOWNERS 回退

当审查规则未匹配时，系统尝试从仓库获取 CODEOWNERS 文件：

```mermaid
flowchart TD
    A[规则匹配结果] --> B{ReviewerSet 为空?}
    B -- 否 --> Z[直接使用规则审查者]
    B -- 是 --> C[GetCodeOwnersForRepo]
    C --> D[检查缓存]
    D --> E{缓存命中且未过期?}
    E -- 是 --> F[使用缓存结果]
    E -- 否 --> G[按顺序尝试查找]
    G --> H1[CODEOWNERS]
    G --> H2[.github/CODEOWNERS]
    G --> H3[.gitlab/CODEOWNERS]
    G --> H4[docs/CODEOWNERS]
    H1 --> I{找到?}
    H2 --> I
    H3 --> I
    H4 --> I
    I -- 是 --> J[ParseCodeOwners]
    J --> K[存入缓存 TTL=5min]
    K --> L[MatchFiles]
    I -- 否 --> M[返回 nil]
    L --> N[匹配审查者]
    N --> O[添加到 ReviewSet]
```

**CODEOWNERS 解析** (`ParseCodeOwners`):
- 按行解析，跳过空行和 `#` 注释行
- 每行格式: `<pattern> <owner1> <owner2> ...`
- 优先级按路径深度排序：移除 `/` 后字符串越短优先级越低（浅匹配优先遍历）
- **last-match-wins 语义**: 遍历时后匹配的 entry 覆盖前一个，最终保留最后匹配的 owner

**通配匹配** (`matchCodeOwnersPattern`):
- 以 `/` 开头：绝对路径匹配，从根开始
- 非 `/` 开头：先尝试完整匹配，再逐段截取前缀尝试后缀匹配（支持目录层次）

**缓存**:
- 内存缓存 `map[string]*CodeOwners`，key = `owner/repo`
- TTL = 5 分钟，通过 `codeOwnersCacheTime` 记录时间戳

### 3. 触发流程

```mermaid
sequenceDiagram
    participant W as Webhook
    participant P as Poller
    participant EB as Event Bus
    participant C as Consumer
    participant R as Reviewer
    participant API as Platform API

    W ->> EB: PR 事件
    P ->> EB: PR 状态变更
    EB ->> C: 分发事件
    C ->> R: HandlePROpenedWithCodeOwners
    R ->> R: 合并审查规则
    R ->> API: GetDiffFiles
    R ->> R: 规则匹配
    alt 规则匹配成功
        R ->> API: RequestReview(rules)
    else 无规则匹配
        R ->> API: GetFileContent(CODEOWNERS)
        R ->> R: 解析 + 匹配
        R ->> API: RequestReview(owners)
    end
```

### 4. 手动分配端点

| 端点 | 方法 | 说明 | 权限 |
|------|------|------|------|
| `POST /api/v1/repos/:repo_group/prs/:pr_id/assign` | POST | 手动指定审查者 | `approve` |
| `POST /api/v1/repos/:repo_group/prs/:pr_id/codeowners-assign` | POST | 重新评估 CODEOWNERS 并分配 | `approve` |
