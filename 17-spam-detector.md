# 垃圾 PR 检测

## 概述

`SpamDetector` 负责自动检测和处理垃圾 PR。通过周期性扫描数据库中的 PR 记录，基于作者频率和标题关键词进行检测。

## 1. 检测逻辑

### 作者频率检测

当 `Spam.TriggerOnAuthor` 启用时，统计时间窗口内同一作者的 PR 数量：

```go
authorCount := make(map[string][]*models.PRRecord)
for _, pr := range prs {
    authorCount[pr.Author] = append(authorCount[pr.Author], pr)
}
for _, prList := range authorCount {
    if len(prList) >= d.cfg.Spam.Threshold {
        for _, pr := range prList {
            spamMap[pr.ID] = pr
        }
    }
}
```

- **阈值**: `Spam.Threshold` — 同一作者 PR 数量达到此值即标记
- **时间窗口**过滤：仅在 `TimeWindow` 内的 PR 参与统计

### 标题关键词检测

对所有 PR 的标题进行不区分大小写的关键词匹配：

```go
for _, keyword := range d.cfg.Spam.TriggerOnTitleKw {
    if strings.Contains(strings.ToLower(pr.Title), strings.ToLower(keyword)) {
        spamMap[pr.ID] = pr
        break
    }
}
```

- 遍历 `TriggerOnTitleKw` 字符串数组
- 任一关键词命中即标记为垃圾 PR

### 检测流

```mermaid
flowchart TD
    A[Scan 触发] --> B{Spam.Enabled?}
    B -- 否 --> Z[跳过]
    B -- 是 --> C[计算 TimeWindow 截止时间]
    C --> D[getPRsAfter 从 bbolt 读取 PR]
    D --> E[过滤条件: CreatedAt > cutoff && !SpamFlag]
    E --> F[detectSpam]
    F --> G{TriggerOnAuthor?}
    G -- 是 --> H[统计各作者 PR 数]
    H --> I[超过 Threshold?]
    I -- 是 --> J[加入 SpamMap]
    I -- 否 --> K[继续]
    G -- 否 --> K
    K --> L[遍历标题关键词]
    L --> M[标题包含关键词?]
    M -- 是 --> N[加入 SpamMap]
    M -- 否 --> L
    N --> O[返回 Spam 列表]
    J --> O
```

## 2. 扫描周期

```go
window := utils.ParseDuration(d.cfg.Spam.TimeWindow, 10*time.Minute)
cutoff := time.Now().Add(-window)
prs := d.getPRsAfter(cutoff)
```

- **`TimeWindow`**: 扫描的时间范围，默认 10 分钟
- **`SpamFlag` 跳过**: `getPRsAfter` 中 `!pr.SpamFlag` 确保已标记的 PR 不会被重复处理
- **调用方**: 周期性定时器触发 `Scan()`

## 3. 处理流程

```mermaid
flowchart TD
    A[Spam PR 检测到] --> B[HandleSpamWithContext]
    B --> C[设置 SpamFlag = true]
    C --> D[设置 State = "spam"]
    D --> E[更新 UpdatedAt]
    E --> F[序列化并写入 bbolt]
    F --> G[通过平台 API ClosePR]
    G --> H[评论: 告知已标记为 Spam]
    H --> I[发送通知]
    I --> J[发布 SpamDetected 事件]
    J --> K[结束]

    subgraph 通知渠道
        I --> N1[SMTP]
        I --> N2[WeCom]
        I --> N3[GitHub/GitLab/Gitea @]
        I --> N4[DingTalk]
    end
```

**具体步骤**:

| 步骤 | 函数 | 说明 |
|------|------|------|
| 标记 | `pr.SpamFlag = true` | 内存标记 |
| 持久化 | `db.PutPRWithIndex` | 写入 bbolt 数据库 |
| 关闭 PR | `client.ClosePR` | 调用平台 API 关闭 |
| 评论 | `client.CommentPR` | 添加注释："This PR has been marked as **spam** by Asika. Author: {author}. If this is a mistake, contact an admin." |
| 通知 | `sendSpamNotificationWithContext` | 遍历所有 Notify 渠道发送 [Spam Alert] |
| 事件 | `events.PublishPR(EventSpamDetected)` | 发布垃圾检测事件 |

**超时控制**:
- PR 处理: context 超时 30 秒
- 通知发送: context 超时 15 秒

## 4. 自动清理

通过 `AutoCleanInterval` 配置自动清理已标记为 Spam 的记录（清理逻辑位于外部调度器中）。`SpamDetector` 自身不包含清理逻辑，仅负责检测、标记和关闭。

## 5. 配置

```go
type SpamConfig struct {
    Enabled          bool     // 是否启用
    TimeWindow       string   // 时间窗口 (e.g. "10m")
    Threshold        int      // 作者频率阈值
    TriggerOnAuthor  bool     // 启用作者频率检测
    TriggerOnTitleKw []string // 标题关键词列表
}
```

| 字段 | 类型 | 说明 |
|------|------|------|
| `enabled` | bool | 开关 |
| `time_window` | string | 扫描时间窗口（默认 10m） |
| `threshold` | int | 同一作者在窗口内触发阈值 |
| `trigger_on_author` | bool | 是否启用作者频率检测 |
| `trigger_on_title_kw` | []string | 标题关键词列表，任一命中即标记 |
