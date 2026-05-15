# RSS Feed & Reports

## RSS Feed (`daemon/feed/`)

**Feed struct**: In-memory ring buffer with `maxItems` (default 50). Thread-safe via `sync.RWMutex`.

**Event consumption**: `StartFeedSubscriber()` runs a goroutine that subscribes to the event bus and feeds events ( `pr_opened`, `pr_merged`, `pr_closed`, `pr_approved`, `pr_reopened`) into the global feed.

**RSS generation**: `GenerateRSS()` produces RSS 2.0 XML (`<rss version="2.0">`) from feed items, sorted by date descending.

**Endpoints** (`/api/v1/`):
- `GET /feed.xml` — Global RSS feed. `?repo_group=<name>` to filter.
- `GET /feed/config` — View config (admin).
- `PUT /feed/config` — Update config (admin).

**TOML config** (`[feed]`):
```toml
[feed]
enabled     = true
title       = "Asika PR Feed"
max_items   = 50
public_feed = false
```

**Global access**: `InitGlobalFeed(cfg)` / `GlobalFeed()` singleton.

---

## Reports (`daemon/reports/`)

**Scheduler**: Uses `robfig/cron/v3`. Named schedules map to standard cron shortcuts:
- `hourly` → `@hourly`, `daily` → `@daily`, `weekly` → `@weekly`, `monthly` → `@monthly`
- Custom cron expressions (e.g. `0 9 * * 1`) supported. Invalid → fallback to `weekly` with warning.

**Report content**: DORA metrics (deployments/day, lead time hours, change failure rate %, MTTR hours), PR overview (total/open/merged), per-repo-group/platform breakdown, top contributors.

**Storage**: Reports stored in `report_history` bucket via `db.PutReportHistory`.

**Delivery**: `sendReport()` sends via configured notifiers (smtp, telegram, discord, slack, slack_bot, feishu, webhook, msteams, dingtalk, wecom). 30s context timeout per notifier.
