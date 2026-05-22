# Crawler scheduler

The scheduler is the crawl frontier: it decides which URL is eligible to be fetched next.

It does **not** fetch pages and it does **not** write to storage.

## First principle

A crawler has many candidate URLs, but only some should become fetch attempts.

The scheduler answers three questions in order:

```text
1. Have we seen this URL before?
2. Is this URL allowed by crawl filters and depth rules?
3. If robots.txt is enabled, may we fetch it now?
```

Only after those checks does the orchestrator call the HTTP fetcher.

## Mental model

```text
AddSeed / AddDiscovered / AddSitemap          Next(ctx)
        │                                           │
        ▼                                           ▼
mark raw URL as discovered                  pop pending URL
        │                                           │
normalize URL for dedupe key                       ├─ defensive depth check
        │                                           │
filter path/query/domain                           ├─ robots denied? return policy error
        │                                           │
depth gate (MaxDepth=0 means seed URLs only)       ├─ crawl-delay? wait
        │                                           │
mark normalized URL as scheduled                   └─ return URL to orchestrator
        │                                           │
push into queue
```

## The three counts

The scheduler keeps these separate because they mean different things:

| Count | Meaning | Example |
|---|---|---|
| `Discovered` | Unique raw URLs submitted before filtering | `https://example.com/a#x` and `https://example.com/a#y` are two raw discoveries. |
| `Scheduled` | Unique normalized URLs accepted after filters and depth gates | Those fragment variants normalize to one scheduled URL. |
| `Pending` | Scheduled URLs still waiting in the queue | Decreases as `Next` pops URLs. |

This separation prevents confusing reports like “we discovered 100 URLs” when only 40 were eligible to crawl.

## Why raw and normalized URLs both exist

```text
raw URL        = what the site/user gave us
normalized URL = stable dedupe/storage key
```

Example:

```text
raw:        https://www.Example.com/page?b=2&a=1#section
normalized: https://example.com/page?a=1&b=2
```

We use raw URLs for user-facing filter behavior and HTTP fetching.
We use normalized URLs for deduplication and saved-page uniqueness.

`MaxDepth=0` means only depth-0 seeds are fetched. Deeper discovered links still
count as discovered, but they are not scheduled.

Visual example:

```text
site-lens crawl run --depth 0 https://example.com

https://example.com        depth 0  fetched
  └─ /about                depth 1  discovered only, not scheduled
```

## Concurrency and locks

Today the orchestrator is mostly serial, but the scheduler is designed as a producer/consumer component.
HTML extraction can add discovered links while future worker pools may call scheduler methods concurrently.

There are two locks:

```text
Scheduler.mu
  protects metadata:
    - discovered raw URL set
    - scheduled normalized URL set
    - discovered counter
    - idle timeout

urlQueue.mu
  protects queue internals:
    - pending queue items
    - queue dedupe index
```

Important rule:

```text
Do not hold Scheduler.mu while waiting on network, storage, or long-running work.
Do not hold Scheduler.mu and urlQueue.mu together unless there is a documented reason.
```

Current code copies scheduler metadata, releases `Scheduler.mu`, then snapshots the queue. That keeps resume snapshots simple and avoids deadlocks.

## Resume state

`ResumeState` stores enough information to restart scheduling without inflating counters:

```json
{
  "discovered": ["raw URLs already submitted"],
  "seen": ["normalized URLs already scheduled"],
  "total_discovered": 10,
  "queue": ["pending queue items"]
}
```

Why both `discovered` and `seen`?

- `discovered` prevents duplicate raw URLs after resume from inflating metrics.
- `seen` prevents duplicate normalized URLs from being scheduled again.

## Verify

Run scheduler/crawl tests:

```bash
go test ./internal/crawl -count=1
```

Run race detection after touching scheduler maps, counters, queue behavior, or resume state:

```bash
go test -race ./internal/crawl -count=1
```

Full project checks:

```bash
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
```

## Where to look

| File | Purpose |
|---|---|
| `internal/crawl/scheduler.go` | Scheduling, filtering, robots checks, metrics, resume snapshots. |
| `internal/crawl/queue.go` | Thread-safe pending URL queue. |
| `internal/crawl/sitemap.go` | Fetches sitemap XML and feeds page URLs into `AddSeed`. |
| `internal/crawl/scheduler_filter_test.go` | Filter, discovered/scheduled metrics, resume, and concurrency tests. |
| `docs/crawler-sitemaps.md` | Sitemap-specific explanation. |
| `docs/crawler-filtering.md` | Filter-specific explanation. |
| `docs/crawler-robots.md` | Robots-specific explanation. |
