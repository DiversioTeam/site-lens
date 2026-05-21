# Crawler sitemap discovery

Sitemaps are a low-noise way to give the crawler more starting URLs.

They do not bypass normal crawl policy. They are just another producer of scheduler seeds.

## First principle

A sitemap says:

```text
"Here are URLs this site knows about. Consider crawling them."
```

It does **not** say:

```text
"Fetch these no matter what."
```

Every page URL from a sitemap still goes through:

1. raw discovery counting,
2. URL normalization,
3. normalized dedupe,
4. filter rules,
5. queue insertion,
6. later depth and robots checks in `Next`.

## Flow

```text
Scheduler.AddSitemap("https://example.com/sitemap.xml")
        │
        ├─ fetch sitemap XML
        │
        ├─ root is <urlset>?
        │      │
        │      └─ each <url><loc>...</loc></url>
        │             │
        │             └─ AddSeed(loc, 0)
        │
        └─ root is <sitemapindex>?
               │
               └─ each <sitemap><loc>...</loc></sitemap>
                      │
                      └─ recursively AddSitemap(nested loc)
```

## How to use it from Go

`AddSitemap` is called on the scheduler before the orchestrator starts:

```go
scheduler := crawl.NewScheduler(runtimeCfg, compiledFilters)

// Manual seed supplied by the user.
if err := scheduler.AddSeed("https://example.com", 0); err != nil {
    return err
}

// Optional sitemap seed expansion.
if err := scheduler.AddSitemap("https://example.com/sitemap.xml"); err != nil {
    return err
}
```

The CLI calls `AddSitemap` during crawl setup when `--sitemap` is provided, before the run row is created and before `orch.Run(...)` creates fetch attempts.

Why that order matters:

```text
load sitemap first
    ├─ success -> create run row, snapshot config, start crawl
    └─ failure -> return a clear CLI error with no orphan queued run
```

Sitemap URLs are also snapshotted into `RuntimeConfig.SitemapURLs` so a stored run can explain which sitemap inputs expanded the queue.

```bash
site-lens crawl run --sitemap https://example.com/sitemap.xml https://example.com

# Multiple sitemaps can be comma-separated:
site-lens crawl run \
  --sitemap https://example.com/sitemap.xml,https://example.com/blog-sitemap.xml \
  https://example.com

# Repeated --sitemap flags are also accepted and merged:
site-lens crawl run \
  --sitemap https://example.com/sitemap.xml \
  --sitemap https://example.com/blog-sitemap.xml \
  https://example.com

# Friendly URL input is normalized by the CLI:
site-lens crawl run --sitemap example.com/sitemap.xml example.com
# becomes sitemap=https://example.com/sitemap.xml and site=https://example.com
```

## Why page URLs call `AddSeed`

`AddSeed` already owns the scheduling invariants:

```text
raw URL seen?      -> discovered metric
normalize URL      -> stable dedupe key
filter allowed?    -> only target URLs enter queue
seen normalized?   -> avoid duplicate scheduled pages
queue push         -> pending work
```

So sitemap discovery stays small. It fetches and parses XML, then hands page URLs to the existing scheduler gate.

## Sitemap indexes and loops

Sitemap indexes can point to other sitemaps:

```xml
<sitemapindex>
  <sitemap><loc>https://example.com/sitemap-pages.xml</loc></sitemap>
  <sitemap><loc>https://example.com/sitemap-blog.xml</loc></sitemap>
</sitemapindex>
```

The crawler keeps a per-call visited set so this loop is safe:

```text
/sitemap.xml -> /sitemap.xml -> /sitemap.xml
```

The visited key is intentionally a **sitemap fetch key**, not the saved-page normalization key. Page normalization may collapse hosts like `www.example.com` and `example.com`; sitemap fetching does not, because those may be different XML resources.

It also has a defensive nesting cap. Real sitemap indexes are usually shallow; the cap prevents hostile or broken chains from recursing forever.

## Failure behavior

`AddSitemap` returns an error for sitemap-level failures:

| Failure | Behavior |
|---|---|
| network error | returns error |
| non-2xx HTTP status | returns error |
| XML parse error | returns error |
| unsupported root element | returns error |
| invalid `<loc>` URL | returns error with context |

This differs from robots.txt fail-open behavior. Robots.txt is a politeness policy file; a missing robots file should not block crawling. A sitemap is an explicit input source; if it cannot be read, the caller should know.

Visual rule of thumb:

```text
robots.txt missing  -> keep crawling politely with "allow all"
sitemap.xml missing -> tell the caller the seed expansion failed
```

## Relative `<loc>` values

The sitemap protocol expects absolute URLs, but some real sites are imperfect. The crawler resolves relative locs against the containing sitemap URL:

```text
sitemap URL: https://example.com/sitemaps/main.xml
loc:         ../page
resolved:    https://example.com/page
```

Downstream scheduler validation still applies.

## CLI flag behavior

The CLI uses a small manual flag parser. Most scalar flags are last-write-wins:

```text
--max-urls 10 --max-urls 20  -> max_urls=20
```

`--sitemap` is intentionally different because multiple sitemap inputs are useful. Repeated flags are merged, then normalized and deduped:

```text
--sitemap a.xml --sitemap b.xml -> [a.xml, b.xml]
--sitemap a.xml,a.xml           -> [a.xml]
```

A bare `--sitemap` without a value is rejected with a clear error.

## Current limitations

- `.xml.gz` files served as raw gzip files are not explicitly decompressed yet.
- `lastmod`, `changefreq`, and `priority` are intentionally ignored until they become useful scheduling signals.
- CLI support accepts comma-separated sitemap URLs and repeated `--sitemap` flags. The simple flag parser merges repeated sitemap values before validation.

## Verify

Run sitemap and scheduler tests:

```bash
go test ./internal/crawl -count=1
```

Run the race detector because sitemap discovery calls scheduler methods that update shared metadata:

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
| `internal/crawl/sitemap.go` | Fetches/parses sitemap XML and feeds page URLs into `AddSeed`. |
| `internal/crawl/sitemap_test.go` | Tests URL sets, sitemap indexes, dedupe, filters, bad XML, HTTP errors, and loops. |
| `internal/crawl/scheduler.go` | Owns seed scheduling, filters, dedupe, robots checks, metrics, and resume state. |
| `docs/crawler-scheduler.md` | Explains scheduler counts, locks, and resume state. |
| `docs/crawler-filtering.md` | Explains filter behavior used by sitemap page URLs. |
