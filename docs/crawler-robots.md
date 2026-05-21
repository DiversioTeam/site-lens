# Crawler robots.txt policy

This document explains how the crawler decides whether it may fetch a URL.
It is intentionally simple: future changes should preserve these invariants unless the plan is updated first.

## The first principle

A crawler has two jobs that can conflict:

1. **Collect useful SEO facts.**
2. **Be polite to the site being crawled.**

`robots.txt` is the site owner's public politeness file. It tells crawlers:

- which paths should not be fetched, and
- whether requests should be spaced out with `Crawl-delay`.

It is **not security**. A disallowed page may still exist, and the crawler should record that it was skipped by policy rather than pretending it never existed.

## Request flow

```text
seed/discovered URL
      │
      ▼
Scheduler.Next()
      │
      ├─ skip if depth > MaxDepth
      │
      ├─ robotsCache.IsAllowed(url, userAgent)
      │      │
      │      ├─ cache hit and fresh? use parsed rules
      │      │
      │      └─ cache miss/expired? GET {origin}/robots.txt
      │
      ├─ denied?
      │      │
      │      └─ return errRobotsDenied
      │             │
      │             └─ Orchestrator records url_attempts row:
      │                    error_type = "robots_denied"
      │                    robots_allowed = false
      │
      └─ allowed?
             │
             ├─ robotsCache.WaitUntil(url) applies Crawl-delay
             │
             └─ Fetcher.Fetch(url)
```

Why this shape:

- The **scheduler** decides what may be fetched.
- The **fetcher** only performs HTTP requests for pages.
- The **orchestrator** records every outcome, including policy denials.
- The **storage adapter** persists those records. `internal/crawl` does not import storage.

## Cache scope

A robots file belongs to an **origin**:

```text
origin = scheme + host + optional port
```

Examples:

| Page URL | robots.txt URL |
|---|---|
| `https://example.com/a` | `https://example.com/robots.txt` |
| `http://example.com/a` | `http://example.com/robots.txt` |
| `https://example.com:8443/a` | `https://example.com:8443/robots.txt` |

Those are three different origins and can have different policies.

Default cache TTL is 24 hours. That prevents re-fetching `/robots.txt` for every page while still allowing sites to update crawl policy.

## Fail-open behavior

If `/robots.txt` is missing or unavailable, the crawler allows the URL.

```text
404 /robots.txt      -> allow all
DNS/timeout/error    -> allow all
malformed URL check  -> allow all from robots perspective
```

Why: a missing politeness file should not make a crawl impossible. Fetcher and URL normalization still handle malformed URLs and network failures in their own layers.

## Rule matching

Given this file:

```text
User-agent: *
Disallow: /private
Allow: /private/help
Disallow: /*.pdf$

User-agent: SiteLens
Allow: /private
Disallow: /private/beta
Crawl-delay: 0.5
```

For `SiteLens/1.0`, the crawler chooses the `SiteLens` group because it is more specific than `*`.

For another bot, it chooses `*`.

Within a selected group:

1. Paths are prefix matches by default.
2. `*` means any characters.
3. A trailing `$` means end of target.
4. The longest matching rule wins.
5. If `Allow` and `Disallow` tie, `Allow` wins.

Visual example for `User-agent: *`:

```text
URL path                 matching rules                         result
/private/page            Disallow: /private                     denied
/private/help/start      Disallow: /private + Allow: /private/help allowed
/files/report.pdf        Disallow: /*.pdf$                      denied
/files/report.pdf?x=1    /*.pdf$ does not end-match target      allowed
```

The target matched by robots rules is the escaped path plus query string, for example `/files/report.pdf?x=1`.

## Crawl-delay

`Crawl-delay` is seconds between allowed requests to the same origin.

```text
Crawl-delay: 1    -> wait about 1 second between allowed requests
Crawl-delay: 0.5  -> wait about 500ms between allowed requests
```

Denied URLs do **not** reserve delay slots because they are not fetched.

If several goroutines ask for the same origin later, `WaitUntil` reserves the next slot under a mutex so they do not all wake up and hit the site at once.

## How to run and verify

Run package tests:

```bash
go test ./internal/crawl -count=1
```

Run the race detector for cache safety:

```bash
go test -race ./internal/crawl -count=1
```

Run all project checks:

```bash
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
```

Smoke crawl with robots enabled (default config enables it):

```bash
rm -f /tmp/site-lens-robots-smoke.db
go run ./cmd/site-lens --db /tmp/site-lens-robots-smoke.db \
  crawl run --max-urls 3 --depth 0 https://example.com

go run ./cmd/site-lens --db /tmp/site-lens-robots-smoke.db \
  crawl status --run 1
```

## Where to look in code

| File | Purpose |
|---|---|
| `internal/crawl/robots.go` | Fetch, parse, cache, match, and pace by robots.txt. |
| `internal/crawl/scheduler.go` | Calls robots checks before returning the next allowed URL. |
| `internal/crawl/orchestrator.go` | Records denied URLs as attempts with `robots_denied`. |
| `internal/crawl/robots_test.go` | Documents expected behavior with local `httptest` servers. |
| `internal/crawl/backoff.go` | Separate adaptive backoff for server/network errors after real fetches. |

## Maintenance checklist

When changing robots behavior, add or update tests for:

- allowed path
- disallowed path
- `Allow` overriding broader `Disallow`
- missing robots file fail-open
- fetch error fail-open
- TTL expiry/refetch
- specific user-agent vs wildcard user-agent
- crawl-delay pacing
- denied URLs being recorded in run metrics

Also re-check import boundaries:

```bash
rg --glob '*.go' '"\.\.?/' || true
rg --glob '*.go' '^\s*"github.com/DiversioTeam/site-lens/internal/storage"' internal/crawl || true
go list ./... >/dev/null
```
