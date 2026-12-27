# Crawler sitemap discovery

A sitemap supplies discovery candidates. Each sitemap request, including
a nested file or redirect, shares the [request policy](crawler-robots.md),
remaining budgets, configured crawler identity and robots checks of the
crawl. An explicit sitemap must fall within the approved scope. Entries
inside it cannot expand scope. Skipped out-of-scope locations are available
in scheduler dispositions.

Each page URL enters ordinary scheduling at depth zero after discovery,
normalization, filtering, scope checks and deduplication. The scheduler
checks robots before the page fetch.

For a sitemap declared in robots.txt on the same host, use the site’s
HTTP or HTTPS address. Default ports are equivalent to omitted ports.
Redirects and child files still go through all request checks. A page
listed once in a page sitemap and once with image entries in another
sitemap is expected. New memberships record `has_images` when the XML
contains image entries. Older runs keep their original duplicate checks.

An old `http://` entry of an HTTPS site is read at its HTTPS address, unless
`crawl.crawl_external` is on. The membership keeps `url` as written and
records the address that was read in `read_url`.

## Flow

```text
Scheduler.AddSitemap("https://example.com/sitemap.xml")
        │
        ├─ fetch XML or UTF-8 text
        │
        ├─ root is <urlset>?
        │      │
        │      └─ each <url><loc>...</loc></url>
        │             │
        │             └─ schedule(loc, 0, false, true)
        │
        └─ root is <sitemapindex>?
               │
               └─ each <sitemap><loc>...</loc></sitemap>
                      │
                      └─ validate scope, then recurse within the same budget
```

## How to use it from Go

Use the run context for cancellable discovery before the orchestrator starts.

```go
scheduler := crawl.NewScheduler(runtimeCfg, compiledFilters)

// Manual seed supplied by the user.
if err := scheduler.AddSeed("https://example.com", 0); err != nil {
    return err
}

// Optional sitemap seed expansion.
if err := scheduler.AddSitemapContext(ctx, "https://example.com/sitemap.xml"); err != nil {
    return err
}
```

The CLI calls `AddSitemapContext` during crawl setup when `--sitemap` is provided, before the run row is created and before `orch.Run(...)` creates fetch attempts.

The CLI warns when a sitemap cannot be read or falls outside the crawl.
It saves the reason in discovery and continues with queued addresses.
If none remain, check the sitemap and the filters before trying again.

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

## Sitemap indexes and loops

Sitemap indexes can point to other sitemaps:

```xml
<sitemapindex>
  <sitemap><loc>https://example.com/sitemap-pages.xml</loc></sitemap>
  <sitemap><loc>https://example.com/sitemap-blog.xml</loc></sitemap>
</sitemapindex>
```

The crawler keeps a per-scheduler visited set so this loop is safe:

```text
/sitemap.xml -> /sitemap.xml -> /sitemap.xml
```

The sitemap fetch key preserves distinct hosts such as `www.example.com` and `example.com`. It ignores fragments.

The crawler limits nested indexes to ten levels. Each decoded XML document
can contain up to 50,000 members and 50 MiB. These match the size limits in
the [sitemaps protocol](https://www.sitemaps.org/protocol.html). The shared
byte budget can stop a request earlier. A raw gzip file spends both compressed
input and expanded XML against the shared byte budget. An HTTP response
already decompressed by the transport spends decoded bytes once.

The scheduler retains up to 2,048 manifest records and 250,000 page memberships
across the run, including repeated entries. URLs are bounded to 8,192 bytes
and alternate links to 1,024 per entry. Sitemap pages enter the ordinary FIFO
queue. The XML reader processes one entry at a time and follows child manifests
after closing the parent response.

## Failure behavior

`AddSitemap` returns an error for sitemap-level failures:

| Failure | Behavior |
|---|---|
| network error | returns error |
| non-2xx HTTP status | returns error |
| XML parse error | returns error |
| unsupported root element | returns error |
| missing, repeated or invalid member location | marks the document partial and skips that member |
| disallowed explicit sitemap, denied redirect or unavailable robots policy | returns error before fetching the protected destination |
| out-of-scope nested file or page | records a scope skip and continues with other entries |
| exhausted network budget | returns an error before starting the crawl run |

A 404 or 410 for robots.txt permits crawling. A missing explicit sitemap
fails discovery. This distinction keeps requested coverage visible.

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

## Declared sitemaps, feeds and replay

```bash
site-lens crawl run https://example.org/ --discover-sitemaps --inventory ./routes.json
site-lens query --run 1 --inventory --format json --limit 500 --read-only
```

The discovery flag is opt-in. It reads the actual origin's robots declarations,
deduplicating files already supplied via `--sitemap`. It does not guess an
undeclared endpoint. A failed declared source leaves a reason in
`discovery.manifests` and marks the audit partial. Working sources can still
contribute observations. Missing entries in partial manifests remain unknown
and health scores are unavailable. An explicit unreadable `--sitemap` remains
a preflight error.

Supply an XML URL set, index, RSS 2.0 or Atom 1.0 feed with `--sitemap`.
RSS items use the link text and pubDate. Atom entries use an alternate URL
and updated. Feed membership alone cannot establish that a page is missing
from a full sitemap. Site Lens accepts date-only or RFC 3339 sitemap
modification times and flags malformed dates. Timestamps are publisher
claims. An entry's freshness requires independent evidence. Sitemap
`changefreq` and `priority` never alter the crawl order. See
[Google's sitemap guidance](https://developers.google.com/search/docs/crawling-indexing/sitemaps/build-sitemap).

The saved evidence retains the requested and effective source URLs, parent
file, status, count, modification dates, incomplete-source reasons, entry
position and alternate language references. A membership points to the
zero-based manifest index and uses a one-based position within that file.
Duplicate occurrences are retained even when they produce one HTTP request.
See [route inventory and migration checks](route-inventory.md).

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
| `internal/crawl/sitemap.go` | Fetches/parses sitemap XML and feeds scoped page URLs into the scheduler. |
| `internal/crawl/sitemap_test.go` | Tests URL sets, sitemap indexes, dedupe, filters, bad XML, HTTP errors, and loops. |
| `internal/crawl/scheduler.go` | Owns seed scheduling, filters, dedupe, robots checks, metrics, and resume state. |
| `docs/crawler-scheduler.md` | Explains scheduler counts, locks, and resume state. |
| `docs/crawler-filtering.md` | Explains filter behavior used by sitemap page URLs. |

Text sitemaps use one full HTTP or HTTPS URL per line. They have the same limits and checks as XML. Reports show kind urlset and format text.

Check location_errors on entries and child sitemaps. For relative_location,
include the scheme and host. For location_too_long, shorten the address to
fewer than 2,048 characters. The crawler still resolves usable relative
locations and applies its separate 8,192-byte limit. Older captures have
no location checks.
