# AGENTS.md

Canonical entrypoint and routing map for Site Lens.

## What This Repo Is

Site Lens is a Go-based, company-agnostic SEO, accessibility, technical hygiene, and AI/GEO site intelligence CLI backed by pure-Go SQLite (`modernc.org/sqlite`). It produces deterministic issue findings, longitudinal run diffs, analytics summaries, and self-contained offline report packages.

## Commands

```bash
# Full local verification suite (fmt, vet, test -race, build, scripts, constraints)
local-ci run --no-github          # dirty worktree (local only)
local-ci run                      # clean commit (posts local/* statuses to GitHub)

# Direct Go checks
gofmt -w cmd internal pkg
go vet ./...
go test -race ./...
go build -o /dev/null ./cmd/site-lens
bash scripts/check-constraints.sh

# Release artifacts (local build only, no tag or upload)
scripts/release.sh --build-only
```

For an authorized code or docs change, run `local-ci run --no-github` (or the affected Go test/check commands), fix related failures, and rerun affected checks without asking at each step. All Go tests use temporary in-process SQLite databases and synthetic HTTP fixtures with no external credentials or live network writes. Stop before pushing, publishing GitHub commit statuses (`local-ci run`), tagging, or cutting a release unless explicitly authorized.

## Task Routes

Load only the doc relevant to the task:

- Package layout, dependency inversion, and locked design decisions: [docs/architecture/overview.md](docs/architecture/overview.md)
- Verification steps, `.local-ci.toml`, and mechanical constraints: [docs/quality/gates.md](docs/quality/gates.md)
- Cutting releases, cross-compilation, and installer verification: [docs/runbooks/release.md](docs/runbooks/release.md)
- Crawler internals: [docs/crawler-scheduler.md](docs/crawler-scheduler.md), [docs/crawler-sitemaps.md](docs/crawler-sitemaps.md), [docs/crawler-filtering.md](docs/crawler-filtering.md), [docs/crawler-robots.md](docs/crawler-robots.md)
- Extraction, JSON payloads, and issue rules: [docs/extraction-pipeline.md](docs/extraction-pipeline.md), [docs/storage-json-payloads.md](docs/storage-json-payloads.md), [docs/extraction-issue-rules.md](docs/extraction-issue-rules.md), [testdata/html/README.md](testdata/html/README.md)
- Reporting, longitudinal diffs, analytics ingestion, and CLI automation contract: [docs/reporting-and-longitudinal-tracking.md](docs/reporting-and-longitudinal-tracking.md), [docs/analytics-and-agent-integration.md](docs/analytics-and-agent-integration.md)

## Repo Layout

```text
cmd/site-lens/        CLI entrypoint, flags, version ldflags hook, command handlers
internal/crawl/       Crawler core: scheduler, fetcher, robots, sitemaps, backoff, AI readiness
internal/extract/     Deterministic HTML extraction, content signals, versioned issue rules
internal/storage/     SQLite persistence, additive migrations, typed JSON validation
internal/adapter/     Dependency-inversion bridges (crawl.Store, IssueRunner, ReportLoader)
internal/report/      Health scoring, run diffs, JSON/Markdown/HTML report rendering
internal/analytics/   Provider-agnostic GSC, GA4, and AI/LLM referral snapshot types & loader
internal/config/      Configuration defaults and JSON config loading
internal/normalize/   URL normalization shared across crawl and storage
pkg/seo/              Public domain types (URL, page, run, issue, rule definition)
pkg/filter/           Filter DSL (include/exclude patterns, glob, regex)
scripts/              check-constraints.sh, release.sh, install.sh, write-homebrew-formula.sh
docs/                 Architecture, quality gates, runbooks, and subsystem guides
plans/                Design and roadmap planning documents
```

## Non-Negotiable Boundaries

- Keep 100% of code, tests, scripts, and tool docs company-agnostic (no employer brand names, internal URLs, or private crawl data). The one exception is the logo in the README (`docs/assets/site-lens-logo.png`), which is built around the Diversio symbol.
- Never commit local SQLite databases (`*.db`, `*.db-shm`, `*.db-wal`), hardcoded home paths (`/Users/...`, `/home/...`), private tap references, webhook-shaped URLs, or AI attribution in commits or tracked files.
- `cmd/site-lens` wires packages together; nothing imports from `cmd/site-lens`.
- `internal/crawl` must NOT import `internal/storage`, `internal/extract`, `internal/analysis`, `internal/ai`, `internal/report`, or `internal/adapter`. Add methods to `crawl.Store` and implement them in `internal/adapter`.
- `internal/storage` must NOT import `internal/crawl`, `internal/extract`, `internal/analysis`, `internal/ai`, `internal/report`, or `internal/adapter`.
- `internal/cli` and `internal/admin` must not import each other; `internal/ai` must not import `internal/analysis`.
- Keep imports package-based (no relative `./` or `../` Go imports) and format all touched Go files with `gofmt`.
- Keep tests deterministic and isolated (no wall-clock flakes, no live internet dependencies).
- Mechanical enforcement for these invariants lives in `scripts/check-constraints.sh` and `.local-ci.toml`.
