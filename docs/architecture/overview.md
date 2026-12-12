# Architecture Overview

Site Lens is a single-binary Go CLI designed around strict package isolation, deterministic extraction/scoring, and pure-Go SQLite persistence.

## Package Dependency Graph

```text
                       cmd/site-lens
        +-----------+--------+--------+-----------+
        |           |        |        |           |
        v           v        v        v           v
internal/crawl  internal/  internal/  internal/  internal/
  (fetcher,      adapter    extract    report    analytics
   scheduler,   (bridges)  (HTML +    (scores,   (GSC/GA4/
   robots,         |        rules)     diffs,     AI refs)
   sitemaps,       |          |        HTML/MD)      |
   AI check)       v          |           |          |
        |   internal/storage  |           |          |
        |      (SQLite DB)    |           |          |
        +----------+----------+-----------+----------+
                   |
                   v
      internal/normalize, pkg/filter, pkg/seo
```

## Dependency Inversion Rules

1. `cmd/site-lens` is the sole composition root. Nothing under `internal/` or `pkg/` may import `cmd/site-lens`.
2. `internal/crawl` defines `crawl.Store`, `crawl.PageExtractor` and `crawl.PageRenderer`. The CLI injects an optional `internal/render` worker that obtains a policy-bound resource transport from the scheduler.
3. `internal/storage` persists typed records and validates stored JSON columns (`ExtractionPayloads`), without knowing about crawler orchestration, issue rules, or report templates.
4. `internal/adapter` bridges `internal/crawl`, `internal/extract`, `internal/report`, and `internal/storage`:
   - `adapter.CrawlStore` implements `crawl.Store` over `*storage.DB`.
   - `adapter.IssueRunner` loads `saved_pages`, runs deterministic rules from `internal/extract`, and atomically replaces findings per rule version family.
   - `adapter.ReportLoader` loads runs, pages, attempts, issues, AI readiness checks, and analytics snapshots for reporting, diffing, and read-only queries.
5. `pkg/seo` and `pkg/filter` form the shared, dependency-light public domain layer.

These boundaries are mechanically verified by `scripts/check-constraints.sh`.

## Core Data Flows

### Crawl and Extraction

```text
Seed URL / Optional route inventory / XML sitemaps and feeds
  -> crawl.Scheduler (normalize, filter DSL, dedupe, depth budget)
  -> storage.DB (run_discovery and run created in one transaction by CLI)
  -> crawl.Fetcher (shared request policy, backoff, retries, HTTP fetch)
  -> extract.HTMLExtractor (HTML5 parse -> typed seo.PageExtraction + links)
  -> adapter.CrawlStore -> storage.DB (url_attempts, attempt_history, saved_pages, links, crawl_coverage)
  -> optional render.Runner -> isolated worker -> adapter.CrawlStore (render_observations)
  -> crawl.Scheduler.CheckSiteAIReadiness -> storage.DB (site_ai_checks)
  -> adapter.CaptureProviderPolicy -> storage.DB (provider_policies)
  -> adapter.IssueRunner -> storage.DB (issues and issue_evaluations by rule family)
```

### Reporting, Diffing, and Read-Only Queries

```text
SQLite DB (mode=ro when --read-only is passed)
  -> adapter.ReportLoader (optional --re-eval runs extract rules in memory)
  -> report.Build (deterministic-v2 health scores, run-over-run RunDiff, multi-run trend[])
  -> report outputs: manifest.json, report.json, summary.md, stakeholder.html, technical.html
```

The v5 schema adds `saved_pages.indexing_json`, `run_discovery`,
`provider_policies` and `observation_sets` additively. Old runs do not
acquire fabricated directives, provider decisions or source membership.
Provider observations are independently versioned datasets, separate
from crawl-derived reports and legacy analytics snapshots.

Schema 6 adds per-page passage sets for offline retrieval. The benchmark
uses a separate, disposable SQLite FTS5 index. The release check joins two
saved runs to a versioned local contract. Both commands leave the evidence
database read-only. The separate aggregate export path uses a fixed list
of counters and private file permissions.

Schema 7 adds per-document [browser observations](../rendering.md) and
append-only [experience datasets](../experience.md). Render failures can
retain partial evidence without replacing the source extraction. Ordinary
reports never launch an executable. [Locale](../locales.md) and
[entity](../entities.md) reviews join the recorded settings, HTML evidence,
response headers, discovery data and passages offline. URL identity
`url-v3` accounts for IDNA hostnames and escaped path bytes.

Schema 8 adds [durable pause points](../crawl-resume.md), repeated
[link occurrences](../graph.md) and private [HTTP validators](../conditional-crawls.md).
A single coordinator commits results and owns the queue. Multiple authorized
hosts can fetch in bounded batches. The CLI supplies a finalization hook
for policy and issue collection before a successful terminal transition.
A private [link export](../link-export.md) reads a consistent snapshot
without loading a complete report.

### Private reviews and model isolation

The CLI loads one or more immutable run snapshots, then applies a local
[claim plan](../claims.md), [intent plan](../intent.md), [measurement
plan](../outcome-data.md) or [answer recording](../answers-data.md).
Typed inputs and outcomes have separate versioned contracts. The adapter
binds observations to stored evidence. Report code computes matched
statistics and renders escaped output. The review path has no provider
credentials, external retrieval or write access to the evidence database.

The optional [answer worker](../answer-worker.md) runs as a separate
Node job with a generated TypeScript BAML client. It reads a saved
benchmark artifact, builds a bounded local request and writes a separate
simulation recording. This deliberately keeps the native BAML runtime
out of the static Go build. It cannot call the crawler or score a page.

### Shared review operations

`internal/review` exposes run, inventory, compare, release, explain,
assign, waive and retest operations. A [local desk](../release-desk.md)
and the CLI share the release engine and route-control identities.
The interface uses native HTML controls and requires no service.
History and owner changes live in versioned plans outside the crawl
database. A [local schedule](../scheduling.md) calls the same crawl
executor with restricted inputs and one job lock. It has no delivery API.

A [site profile](../profiles.md) supplied at capture is validated
before scheduling, saved in the run configuration and evaluated against
the captured facts at report time. It cannot modify admission or scores.
Listing, channel and rule reviews remain separate local evidence streams.

## Locked Design Decisions

- **Go + Pure-Go SQLite (`modernc.org/sqlite`)**: Enables `CGO_ENABLED=0` static cross-compilation across macOS and Linux without native toolchain dependencies.
- **Explicit run state machine**: Runs transition strictly through `queued`, `running`, `paused`, `stopping`, `stopped`, `failed`, and `completed`.
- **Separate attempts vs. saved pages**: Each logical request has one `url_attempts` row and a trace of retries and redirects in `attempt_history`. Unique HTML documents use the final URL in `saved_pages`.
- **Additive schema backfills**: New columns on `saved_pages` are added cleanly via `storage.Open` migrations so older local databases upgrade safely; `--read-only` opens SQLite with `mode=ro` and skips migrations.
- **Self-contained offline reports**: Generated HTML reports inline all CSS and SVG trend charts with zero external CDN dependencies.
- **Company-agnostic design**: Core logic, rules, fixtures, and docs contain zero organization-specific URLs, credentials, or assumptions.

## Subsystem Documentation

- Scheduler, sitemaps, filters, robots: [crawler-scheduler.md](../crawler-scheduler.md), [crawler-sitemaps.md](../crawler-sitemaps.md), [crawler-filtering.md](../crawler-filtering.md), [crawler-robots.md](../crawler-robots.md)
- Extraction pipeline and issue rules: [extraction-pipeline.md](../extraction-pipeline.md), [extraction-issue-rules.md](../extraction-issue-rules.md), [storage-json-payloads.md](../storage-json-payloads.md)
- Reports, diffs, and analytics: [reporting-and-longitudinal-tracking.md](../reporting-and-longitudinal-tracking.md), [analytics-and-agent-integration.md](../analytics-and-agent-integration.md)
