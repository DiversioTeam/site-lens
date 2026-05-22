# Site Lens — Agent Harness

## Repo

Site Lens: Go-based website/search visibility intelligence tool. CLI-first with web admin UI, SQLite-backed persistence, BAML-backed AI/GEO analysis, dated project-local report packages, and modular local SEO layer.

## Layout

```
cmd/site-lens/        # CLI binary entry point
internal/crawl/       # Crawler core: scheduler, fetcher, robots, backoff, resume
internal/extract/     # Extraction pipeline: metadata, content signals, issue rules
internal/storage/     # SQLite persistence, migrations, query layer
internal/analysis/    # AI/GEO async job orchestration
internal/ai/          # BAML client wrappers, prompt execution
internal/report/      # Report generation, packaging, publishing
internal/cli/         # CLI commands (cobra)
internal/admin/       # Admin web server, handlers, templates
internal/local/       # Local SEO module (deferred)
internal/config/      # Configuration loading, profiles
internal/scheduler/   # Recurring run scheduler
internal/normalize/   # URL normalization (shared across crawl/storage)
pkg/seo/              # Public types: URL, page, run, project
pkg/filter/           # Filter DSL: include/exclude patterns, glob, regex
web/                  # Admin UI static assets and templates
baml/                 # BAML prompt function definitions (.baml files)
migrations/           # SQL migration files (numbered)
testdata/             # Test fixtures
docs/                 # Generated documentation
plans/                # Planning documents (canonical source of truth)
```

## Boundaries

- `cmd/site-lens` wires everything; nothing imports from it.
- `internal/` packages are private; `pkg/` is the public API surface.
- `internal/cli` does not import `internal/admin` and vice versa.
- `internal/analysis` calls `internal/ai` but not the reverse.
- `internal/crawl` depends on `internal/normalize`, `pkg/filter`, and `pkg/seo`; it does NOT import extract/analysis/ai/report/storage.
- `internal/storage` imports `pkg/seo`; it does NOT import crawl/extract/analysis/ai/report.
- `internal/adapter` is the only package that imports both `internal/crawl` and `internal/storage`.
- `baml/` definitions are source of truth; generated Go code lives in `internal/ai/gen/`.

## Local coding standards

- Run `gofmt` on all touched Go files.
- Keep imports package-based; never use relative/local Go imports such as `./foo` or `../foo`.
- Preserve the crawl/storage dependency inversion: add methods to `crawl.Store` and implement them in `internal/adapter` instead of importing storage from crawl.
- Prefer named constants for tuning values, timeouts, limits, and repeated sentinel strings.
- Keep tests deterministic: avoid assertions that depend on random jitter or wall-clock timing unless bounded carefully.
- Treat scheduler metadata as shared state: protect maps/counters that can be touched by queue producers, consumers, metrics, or resume snapshots.
- Verify with `go test ./...`, `go test -race ./...`, `go vet ./...`, and `go build ./...` before handoff.

## Local docs

- `docs/crawler-scheduler.md` explains scheduler counts, locks, resume state, and verification commands.
- `docs/crawler-sitemaps.md` explains sitemap discovery, sitemap indexes, loop bounds, and how sitemap URLs feed `AddSeed`.
- `docs/crawler-filtering.md` explains why filters are a scheduling gate and how path/query/domain/ext matching works.
- `docs/crawler-robots.md` explains robots.txt fetching, cache scope, fail-open behavior, and crawl-delay.
- `docs/extraction-pipeline.md` explains deterministic HTML extraction, typed payloads, typed JSON storage validation, link discovery, storage mapping, issue-rule entry points, and verification commands.
- `docs/storage-json-payloads.md` explains saved-page JSON columns, typed decode/validation, and how to add new JSON payload fields.
- `docs/extraction-issue-rules.md` explains versioned deterministic issue rules, eligibility gates, storage semantics, and how to add new rules.
- `testdata/html/README.md` explains HTML extraction/issue fixtures and when to add new fixture pages.

## Build

```bash
go build ./cmd/site-lens          # CLI binary
go test ./...                     # All tests
go run ./cmd/site-lens serve      # Admin UI dev server
```

## Key decisions (locked)

- Go implementation language
- SQLite-first (Postgres later)
- BAML for AI/GEO prompt functions (async, traceable, provider-agnostic)
- Dated project-local report packages with `current` pointer
- Separate URL attempts / saved pages / error-only attempts
- Explicit run states (queued, running, paused, stopping, stopped, failed, completed)
- JS rendering optional in v1, sidecar model
- Local SEO is a modular subsystem, not in crawler core
