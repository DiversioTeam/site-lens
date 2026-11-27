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
2. `internal/crawl` defines interfaces (`crawl.Store`, `crawl.PageExtractor`) rather than importing SQLite or HTML extraction directly.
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
Seed URLs / Sitemaps
  -> crawl.Scheduler (normalize, filter DSL, dedupe, depth budget)
  -> crawl.Fetcher (robots.txt check, backoff, retries, HTTP fetch)
  -> extract.HTMLExtractor (HTML5 parse -> typed seo.PageExtraction + links)
  -> adapter.CrawlStore -> storage.DB (url_attempts, saved_pages, links)
  -> crawl.CheckSiteAIReadiness -> storage.DB (site_ai_readiness)
  -> adapter.IssueRunner -> storage.DB (issues, versioned per rule family)
```

### Reporting, Diffing, and Read-Only Queries

```text
SQLite DB (mode=ro when --read-only is passed)
  -> adapter.ReportLoader (optional --re-eval runs extract rules in memory)
  -> report.Build (deterministic-v1 health scores, run-over-run RunDiff, multi-run trend[])
  -> report outputs: manifest.json, report.json, summary.md, stakeholder.html, technical.html
```

## Locked Design Decisions

- **Go + Pure-Go SQLite (`modernc.org/sqlite`)**: Enables `CGO_ENABLED=0` static cross-compilation across macOS and Linux without native toolchain dependencies.
- **Explicit run state machine**: Runs transition strictly through `queued`, `running`, `paused`, `stopping`, `stopped`, `failed`, and `completed`.
- **Separate attempts vs. saved pages**: Every fetch attempt is recorded (`url_attempts`), while unique normalized HTML pages are stored in `saved_pages`, preserving visibility into 4xx/5xx/network errors and retries.
- **Additive schema backfills**: New columns on `saved_pages` are added cleanly via `storage.Open` migrations so older local databases upgrade safely; `--read-only` opens SQLite with `mode=ro` and skips migrations.
- **Self-contained offline reports**: Generated HTML reports inline all CSS and SVG trend charts with zero external CDN dependencies.
- **Company-agnostic design**: Core logic, rules, fixtures, and docs contain zero organization-specific URLs, credentials, or assumptions.

## Subsystem Documentation

- Scheduler, sitemaps, filters, robots: [crawler-scheduler.md](../crawler-scheduler.md), [crawler-sitemaps.md](../crawler-sitemaps.md), [crawler-filtering.md](../crawler-filtering.md), [crawler-robots.md](../crawler-robots.md)
- Extraction pipeline and issue rules: [extraction-pipeline.md](../extraction-pipeline.md), [extraction-issue-rules.md](../extraction-issue-rules.md), [storage-json-payloads.md](../storage-json-payloads.md)
- Reports, diffs, and analytics: [reporting-and-longitudinal-tracking.md](../reporting-and-longitudinal-tracking.md), [analytics-and-agent-integration.md](../analytics-and-agent-integration.md)
