# Crawler scheduler

The scheduler is the crawl frontier: it decides which URL is eligible to be fetched next.

It does **not** fetch pages and it does **not** write to storage.

## Forwarding and feeds

A short HTML refresh puts the destination next at the same depth. Each
request uses the usual limits, filters and robots.txt checks. A page
already read is skipped. When the starting page forwards, an audit prefers
the new starting path and keeps that choice through a pause.

Audits keep links to feeds but skip discovered paths ending in `/feed`,
`/feed/`, `.rss`, `.atom`, `/rss.xml` or `/atom.xml`. Links marked as
RSS or Atom feeds also stay out of the queue.

## First principle

A crawler has many candidate URLs, but only some should become fetch attempts.

The scheduler answers three questions in order:

```text
1. Have we seen this URL before?
2. Is this URL allowed by crawl filters and depth rules?
3. If robots.txt is enabled, may we fetch it now?
```

Standalone `Next` callers receive an authorization decision. In a crawl,
the orchestrator asks for the next scoped candidate and its policy transport
checks robots at dispatch. This avoids duplicate revalidation when an origin
returns `max-age=0`. Every retry and redirect is checked independently.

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
depth gate (MaxDepth=0 skips ordinary links)       ├─ policy unavailable? defer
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
normalized: https://www.example.com/page?b=2&a=1
```

We use raw URLs for user-facing filter behavior and HTTP fetching.
We use normalized URLs for deduplication and saved-page uniqueness.

New runs use `url-v6`. The key lowercases the scheme, uses IDNA lookup
for DNS names, decodes unreserved escapes in paths and queries, drops default ports
and fragments, and maps the empty origin path to `/`. It preserves `www.`,
repeated slashes, encoded separators, repeated parameters and query order.
Older runs keep their existing keys. Start a fresh baseline for comparisons
across identity versions. See [regional audits](locales.md).

## Response history

A logical request has one `url_attempts` summary. Its raw URL is the
absolute input supplied to the fetcher. Its normalized URL is the comparison
key used by the scheduler and by inbound links. Schema 4 stores an optional
`attempt_history` row keyed by that attempt's ID in the same transaction.
It contains the last responding URL and ordered hop evidence.

- Each hop has a sequence number, previous sequence as parent, try number,
  request URL, status when available, elapsed milliseconds and terminal reason.
  `location` retains the header value and `resolved_url` its absolute target.
  The trace includes policy stops and failed requests without a response.
- `content_type`, repeated `link` and `x_robots_tag` values support inspection
  without retaining a complete header dump. Cookies and authorization headers
  stay out of the trace. URL credentials are refused. Common credential query
  names use stable hashed replacements in recorded identities and examples.
  This is a limited safeguard. Free text, arbitrary custom parameters and
  extracted page payloads can still contain sensitive information. Keep
  databases and exported reports private until reviewed.
- Successful HTML and its outbound edges use the final document URL.
  Relative links resolve there or against an explicit HTML base. Inbound links
  keep the requested alias. Redirect counts and source-link findings follow
  the recorded chain even when the destination returns HTTP 200.
- Set `crawl.follow_redirects` to `false` to stop at the first redirect.
  The default follows up to ten redirects. Loops, malformed destinations,
  blocked targets and deliberate stops carry separate reasons. A 204, 205,
  partial response or truncated body never creates a saved HTML page.
- Historical attempts without a trace have unknown hop and header evidence.
  Replaying them makes no new requests. The optional `crawl_coverage` row
  records completion and URL dispositions separately from the attempt log.

```sh
site-lens query --run 1 --status 3xx --format json --read-only
site-lens query --run 1 --status all --url-contains /guide --format json --read-only
```

See [request policy](crawler-robots.md) and [coverage and diffs](reporting-and-longitudinal-tracking.md).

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

The in-memory `ResumeState` utility preserves scheduler membership and pending
items. [CLI checkpoints](crawl-resume.md) also retain active budgets,
priority, parents, first-party policy timing, discovery inputs and
[URL family allowances](crawl-growth.md). Pause only at a completed
attempt or batch boundary. The following illustration omits optional
fields and the surrounding persistence envelope.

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

For [bounded multi-origin work](crawl-workers.md), one coordinator owns
admission and commit order. When setup is complete and no external
producers remain, the CLI ends immediately on an empty queue. Independent
scheduler users can retain the idle timeout. [Conditional crawls](conditional-crawls.md)
can reuse typed extractions on a matching strong ETag.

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

A saved redirect destination skips another attempt for a discovered link or sitemap entry. Explicit seeds still get their own checks.

Version 5 matches whole credential names such as `key`, `sid` and
`access_token`. Ordinary fields such as `country_code`, `policy` and
`sort_key` keep their values. Check URLs for private fields before sharing.
Use a fresh baseline for comparisons. Existing saved keys stay as recorded.

A damaged gzip stream records `decoding_error` and the HTTP status.
The crawler skips retries for this response. Check the server’s compression settings.

## Audit samples

An audit starts at the supplied address. It follows links by depth before
using sitemap entries to fill gaps. When a section has half the allowance,
other sections go first. A section is the first part of the path.
A single section can fill the remaining places if no others are waiting.
The audit stops after 1,000 sitemap page entries or 20 times the page
limit, whichever is greater. After 20 sitemap files, five entries for each
page of the limit are enough. Other request and file limits still apply.
Addresses with campaign parameters such as `utm_source` are read last.
Use `audit --no-sitemaps` to follow links alone. This still respects
robots.txt. The order for `crawl run` has not changed.

A request limit can remove an address before a page attempt. The saved
reason is `request_limit`. The address contributes to `run.left_out`,
not `run.waiting`. A page limit can leave addresses queued. Addresses
denied by robots.txt appear in `run.not_allowed`. An address read may
be a file or a redirect to a page already saved.

After a redirect the crawler slows down requests to the host that
answered. The same wait applies when another redirect reaches that host.

Audits leave obvious media, font, archive and program links in the link
list without queuing them. The extension comes from the path alone.
The audit checks the starting path before other sections. Within each
section a preferred address goes first. Ordinary crawls also prioritize
preferred addresses. Both use normal depth, access and request limits.
