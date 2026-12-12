# Crawler URL filtering

Filters decide which discovered URLs are allowed into the crawl queue.

They are a **scheduling gate**, not a fetch error.

## First principle

A crawler sees more URLs than it should fetch.

Examples:

- admin paths: `/wp-admin/*`
- checkout/cart paths: `/cart/*`
- preview URLs: `?preview=true`
- non-target domains: `staging.example.com`
- file extensions: `pdf`, `zip`, `jpg`

Filtering answers one question early:

```text
"Should this URL ever be scheduled?"
```

If the answer is no, the URL:

- counts as discovered once per unique raw URL,
- does **not** enter the queue,
- does **not** fetch `/robots.txt`,
- does **not** call the HTTP fetcher,
- does **not** create a `url_attempts` row.

That keeps policy skips separate from real fetch attempts.

## Flow

```text
AddSeed / AddDiscovered / sitemap page URL
        │
        ├─ mark raw URL as discovered if this exact raw URL is new
        │
        ├─ normalize URL for dedupe key
        │
        ├─ filterMatch(rawURL, normalizedURL)
        │      │
        │      ├─ path   = URL path, e.g. /blog/post
        │      ├─ query  = raw query, e.g. preview=true
        │      └─ domain = lowercase hostname without port
        │
        ├─ denied?  stop here
        │
        └─ allowed? push into queue
```

## Component matching

The filter DSL supports four rule types:

| Type | Matched against | Example rule |
|---|---|---|
| `path` | URL path | `/blog/*` |
| `query` | raw query string without `?` | `*preview=true*` |
| `domain` | hostname without port | `example.com` |
| `ext` | path extension without dot | `pdf` |

`filterMatch` prefers the raw discovered URL because filters are user-facing.
If raw parsing is incomplete, it falls back to the normalized URL.

## Include and exclude behavior

The rules are intentionally simple:

```text
1. Exclude rules deny matching URLs.
2. Negated exclude rules are exceptions.
3. If include rules exist, at least one include must match.
4. If no include rules exist, anything not excluded is allowed.
```

Example:

```go
fs := filter.FilterSet{
    Include: []filter.Rule{
        {Type: filter.RulePath, Pattern: "/blog/*"},
    },
    Exclude: []filter.Rule{
        {Type: filter.RuleQuery, Pattern: "*preview=true*"},
    },
}
compiled, err := fs.Compile()
scheduler := crawl.NewScheduler(runtimeCfg, compiled)
```

Result:

```text
/blog/post                 -> allowed
/docs/page                 -> denied, no include matched
/blog/post?preview=true    -> denied, exclude matched
```

## Verify

```bash
go test ./pkg/filter ./internal/crawl -count=1
go test ./... -count=1
go vet ./...
go build ./...
```

Race detector, useful when scheduler behavior changes:

```bash
go test -race ./internal/crawl -count=1
```

## Where to look

| File | Purpose |
|---|---|
| `pkg/filter/dsl.go` | Compiles and evaluates include/exclude rules. |
| `pkg/filter/dsl_test.go` | Unit tests for glob, regex, include, exclude, negate. |
| `internal/crawl/scheduler.go` | Applies filters before queue insertion. |
| `internal/crawl/scheduler_filter_test.go` | Scheduler-level tests proving filtered URLs are not scheduled. |

## Configure the CLI

Save this as a JSON configuration and pass it with `--config`. The filter
set is compiled before scheduling. The source revision is saved per crawl.

```json
{
  "crawl": {
    "filters": {
      "include": [{"type": "path", "pattern": "/guides/*"}],
      "exclude": [
        {"type": "query", "pattern": "*draft=true*"},
        {"type": "path", "pattern": "/guides/archive/*"},
        {"type": "path", "pattern": "/guides/archive/current/", "negate": true}
      ]
    }
  }
}
```

```sh
site-lens --config filters.json crawl run https://example.org/guides/ --revision build-27
```

Only exclude rules can be negated. An unknown type, empty pattern, malformed
regular expression or missing explicit file fails before the crawl. Filters
apply when a page enters the queue. The separate [request policy](crawler-robots.md)
governs connections, redirects and auxiliary resources. Never use a URL
filter as an access control. Run settings include the number of active
rules and a SHA-256 fingerprint of the ordered configuration. Different
fingerprints prevent a clean [release comparison](release-checks.md).
