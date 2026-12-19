# Site Lens

**Audit websites for technical SEO, WCAG accessibility, and AI/GEO search readiness — from a single static Go binary, completely local-first.**

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26.12%2B-00ADD8.svg)](./go.mod)
[![Static Binary](https://img.shields.io/badge/CGO-0%20%7C%20Pure--Go%20SQLite-0d9488.svg)](./docs/architecture/overview.md)

[Why Site Lens](#why-site-lens) · [Install](#install) · [Quick Start](#quick-start) · [Progressive Examples](#progressive-examples) · [Capabilities](#capabilities) · [CLI Reference](#command-reference) · [Reports](#offline-report-bundles) · [Architecture](#architecture) · [Contributing](./CONTRIBUTING.md)

> For agent-oriented repository commands, package boundaries, and task routes, see [AGENTS.md](./AGENTS.md).

<p align="center">
  <img src="./docs/assets/site-lens-architecture.svg" alt="Site Lens crawls websites and previews with a single static Go binary, runs 45 deterministic SEO, WCAG accessibility, technical, and AI/GEO checks, stores evidence in pure-Go SQLite, and produces offline HTML reports, redacted exports, JSON/Markdown outputs, and deterministic CI release gates." width="960" />
</p>

## Why Site Lens?

Modern website audits usually split across slow desktop crawlers, paid SaaS dashboards, brittle scripts, and hand-rolled CI checks that cannot agree on what changed between two releases.

**Site Lens** brings deterministic technical SEO, accessibility hygiene, AI/GEO search readiness, and release verification into **one self-contained Go CLI**:

- **Zero runtime dependencies & zero SaaS lock-in:** Compiles with `CGO_ENABLED=0` and pure-Go SQLite (`modernc.org/sqlite`). The core audit needs no account, API key, Node runtime, or browser binary.
- **45 deterministic built-in rules + 8 customizable site profiles:** Every finding carries structured evidence fields, severity, category, and step-by-step remediation guidance (`site-lens crawl rules`).
- **AI/GEO readiness & citation verification:** Simulate `robots.txt` policies across AI search, user-request, grounding, and training crawlers (`OAI-SearchBot`, `ClaudeBot`, `PerplexityBot`, `GPTBot`, `Google-Extended`, and more), inspect `/llms.txt`, benchmark local passage retrieval, and verify quoted claims against captured source passages.
- **Honest, coverage-aware diffs & CI release gates:** Run-over-run comparisons distinguish confirmed repairs from skipped or unobserved URLs. `site-lens check` enforces versioned release contracts with explicit CI exit codes (`0` pass, `1` execution error, `2` regression, `3` incomplete evidence).
- **Self-contained offline HTML reports & redacted exports:** Generate dark-mode engineering (`technical.html`) and executive (`stakeholder.html`) report bundles with inline CSS and SVG trend charts — zero external CDN calls — plus aggregate-only exports (`report export`) safe for broader sharing.
- **Safe automation contract:** Every query, comparison, and report supports `--read-only` (SQLite `mode=ro`) and `--re-eval` (in-memory rule re-evaluation) without mutating stored crawl history.

<picture>
  <source media="(max-width: 600px)" srcset="docs/assets/site-lens-small.svg">
  <img src="docs/assets/site-lens.svg" alt="Three synthetic examples: a broken guide link repaired from 404 to 200, an AI answer quoting a monthly price as yearly, and a release missing a required noindex directive.">
</picture>

---

## Install

Site Lens distributes as a single static binary for macOS and Linux (`arm64` and `amd64`), or builds directly from source with Go `1.26.12+`.

### 1. Build from source (works today)

```sh
git clone https://github.com/DiversioTeam/site-lens.git
cd site-lens
go build -o ./site-lens ./cmd/site-lens
./site-lens version
```

### 2. Go install (once public)

```sh
go install github.com/DiversioTeam/site-lens/cmd/site-lens@latest
site-lens version
```

### 3. Homebrew (macOS & Linux, once published to tap)

```sh
brew tap DiversioTeam/tap
brew install site-lens
site-lens version
```

### 4. Prebuilt GitHub Release binary + checksum verification

Install a pinned release archive with SHA-256 verification into `~/.local/bin` (inspect [`scripts/install.sh`](./scripts/install.sh) or see [`docs/runbooks/release.md#installation`](./docs/runbooks/release.md#installation) for SBOM, provenance, and rollback instructions):

```sh
# Public release (requires explicit repository and pinned version; optional SITE_LENS_SHA256 pin)
SITE_LENS_INSTALL_MODE=public \
  SITE_LENS_REPO=DiversioTeam/site-lens \
  SITE_LENS_VERSION=0.2.0 \
  sh scripts/install.sh

# Authenticated download via GitHub CLI (`gh`)
sh scripts/install.sh
```

---

## Quick Start

Try Site Lens offline in **under 10 seconds** — no network access or target website required:

```sh
site-lens demo
```

The built-in demo spins up a temporary loopback fixture, crawls it twice, confirms two verified repairs (a restored homepage `<title>` and a `/guide/` link recovered from HTTP `404` to `200`), shuts down the server, and prints the paths to:

- `private/technical.html` — filterable engineering action plan
- `private/stakeholder.html` — executive summary and health scores
- `summary/index.html` — redacted aggregate-only report
- `diff.json` — machine-readable run comparison

Pass `--out ./demo-run` to write into a chosen new directory, then inspect the saved SQLite database offline:

```sh
site-lens demo --out ./demo-run
site-lens --db ./demo-run/demo.db compare --base 1 --target 2 --format markdown --read-only
```

---

## Progressive Examples

Replace `https://example.org/` with an authorized site or local preview URL, and substitute the printed run IDs.

### 1. First site audit & offline HTML reports

```sh
# Crawl up to 50 URLs (depth 2) and run all 45 deterministic rules automatically
site-lens crawl run https://example.org/ --max-urls 50 --depth 2 --discover-sitemaps

# Generate a self-contained offline report bundle without mutating the database
site-lens report generate --run 1 --out ./first-report --read-only
```

Open `./first-report/technical.html` for page-level fixes or `./first-report/stakeholder.html` for coverage and score trends.

### 2. AI/GEO readiness & crawler policy audit

```sh
# Inspect live robots.txt policies for 11 AI crawlers (search, user-request, training) + /llms.txt
site-lens crawl ai-readiness https://example.org/
site-lens crawl ai-readiness https://example.org/ --format json

# Query stored AI/GEO findings and provider policies from a saved crawl
site-lens query --run 1 --category AI/GEO --format json --read-only
site-lens query --run 1 --policy --limit 250 --format json --read-only
```

### 3. Accessibility & technical SEO triage

```sh
# Browse all 45 built-in rules and detailed remediation guidance
site-lens crawl rules
site-lens crawl rules --rule missing_image_alt

# Filter saved issues by category, severity, or HTTP failure class
site-lens query --run 1 --category Accessibility --format markdown --read-only
site-lens query --run 1 --status broken --format json --read-only
site-lens query --run 1 --status 3xx --format json --read-only
```

### 4. Longitudinal diff & CI/CD release gate

Compare a baseline build against a candidate build and fail CI deterministically on regressions or incomplete evidence:

```sh
# Capture baseline and candidate builds with explicit revision labels
site-lens --db release.db crawl run https://example.org/ --revision release-26 --inventory ./routes.json
site-lens --db release.db crawl run https://example.org/ --revision release-27 --inventory ./routes.json

# Compare runs longitudinally
site-lens --db release.db compare --base 1 --target 2 --format markdown --read-only

# Enforce a versioned release contract (production or preview-to-production)
site-lens --db release.db check --base 1 --target 2 --contract ./testdata/release/production.json --format markdown
```

`site-lens check` exit codes:

| Exit Code | JSON `verdict` | Meaning |
| ---: | --- | --- |
| `0` | `pass` | All required route expectations passed and met minimum coverage |
| `1` | `execution_error` | Invalid flags, malformed contract, database error, or output failure |
| `2` | `regression` | One or more unwaived release violations observed (takes precedence over incomplete) |
| `3` | `incomplete` | Missing evidence, wrong revision, or insufficient coverage |

See [`docs/release-checks.md`](./docs/release-checks.md) for the full contract schema, preview origin mapping, and expiring waivers.

### 5. Site profiles, internal link graph & redacted exports

```sh
# Validate and run one of the 8 built-in site profiles
site-lens profile validate --file profiles/documentation.json
site-lens crawl run https://example.org/docs/ --profile profiles/documentation.json --max-urls 50
site-lens review profile --run 1 --file profiles/documentation.json --format markdown

# Explore internal link paths, bottlenecks, and content overlap offline
site-lens query --run 1 --graph --format markdown --read-only
site-lens query --run 1 --overlap --format json --read-only
site-lens report export-links --run 1 --out ./links.jsonl --read-only

# Export a minimized, aggregate-only summary safe to share outside the team
site-lens report export --run 1 --out ./shareable-summary
```

---

## Capabilities

| Area | What Site Lens Checks & Produces | Guide |
| --- | --- | --- |
| **Technical SEO** | Redirect chains, broken internal/external links, canonical conflicts, `noindex`/`nosnippet` meta and `X-Robots-Tag` headers, titles, descriptions, social tags, template leaks, stale years | [Issue rules](docs/extraction-issue-rules.md) |
| **Accessibility & Speed** | Missing `<html lang>`, missing `<main>`, heading skips, missing/multiple `<h1>`, missing image `alt`, empty links, plus imported axe, Lighthouse, and PageSpeed Insights field data | [Experience & a11y](docs/experience.md) |
| **AI/GEO & Citations** | Provider crawler policy matrix (search vs. user-request vs. training), `/llms.txt`, typed JSON-LD coverage, local passage BM25/exact retrieval benchmarks, recorded answer citation verification | [Answers](docs/answers.md) · [Provider policy](docs/provider-policy.md) · [Retrieval](docs/retrieval.md) |
| **Site Architecture** | Shortest paths to key pages, navigation bottlenecks, disconnected clusters, link-addition simulations, and near-duplicate content overlap | [Graph](docs/graph.md) · [Overlap](docs/overlap.md) |
| **Structured Data & Claims** | Compare JSON-LD entities/offers with visible page text and verify prices, dates, and research figures against dated approvals | [Entities](docs/entities.md) · [Claims](docs/claims.md) |
| **International & Local SEO** | Regional language profiles, reciprocal `hreflang` audits, script-aware word counts, and owner-supplied business listing parity | [Locales](docs/locales.md) · [Listings](docs/listings.md) |
| **Release Desk & Outcomes** | Control ownership, expiring waivers, evidence-based retests, and matched outcome analysis with imported GSC, GA4, Bing citations, and AI referrals | [Release desk](docs/release-desk.md) · [Outcomes](docs/outcomes.md) · [Analytics](docs/analytics-and-agent-integration.md) |
| **Scale & Optional Workers** | Pause/resume checkpoints, URL family caps, conditional GET revalidation, bounded local schedules, plus optional isolated Playwright, Lighthouse/axe, and BAML workers | [Resume](docs/crawl-resume.md) · [Rendering](docs/rendering.md) · [Scheduling](docs/scheduling.md) |

---

## Command Reference

Global flags `--db <path>` (default `~/.site-lens/site-lens.db`) and `--config <path>` work before or after any command. Run `site-lens --help` or `site-lens <command> --help` for full flag details.

```sh
# Built-in offline walkthrough
site-lens demo [--out <new-dir>]

# Projects & Crawling
site-lens project init --slug <slug> [--name <name>] [--url <url>]
site-lens project list
site-lens crawl run <url> [--max-urls <n>] [--depth <n>] [--delay <s>] [--workers <n>] \
  [--profile <profile.json>] [--discover-sitemaps] [--sitemap <url>] [--inventory <file.json>] \
  [--revision <id>] [--pause-after <n>] [--revalidate <run-id>]
site-lens crawl resume --run <id>
site-lens crawl ai-readiness <url> [--format text|json]
site-lens crawl rules [--rule <code>]
site-lens crawl issues --run <id> [--rule <code>] [--url <page-url>]
site-lens crawl status --run <id>
site-lens crawl list --project <slug>

# Reports, Diffs, Queries & Release Checks
site-lens report generate --run <id> [--compare <base-id>] [--out <dir>] [--format all|json|markdown|stakeholder|technical] [--read-only] [--re-eval]
site-lens report export --run <id> --out <new-dir> [--re-eval]
site-lens report export-links --run <id> --out <new-file.jsonl> [--read-only]
site-lens compare --base <id> --target <id> [--locales] [--format markdown|json] [--read-only] [--re-eval]
site-lens query --run <id> [--indexing|--policy|--inventory|--locales|--entities|--render|--overlap|--graph] \
  [--issue <code>] [--category <cat>] [--severity <sev>] [--status <all|code|3xx|4xx|5xx|broken|blocked>] \
  [--format text|markdown|json] [--read-only] [--re-eval]
site-lens check --base <id> --target <id> --contract <file.json> [--format json|markdown] [--out <new-file.json>] [--re-eval]

# Profiles, Reviews, Benchmarks, Analytics & Scheduling
site-lens profile validate --file <profile.json>
site-lens review claims|intent|outcomes|profile|listings|parity|desk|answers --run <id> --file <plan.json> [--out <new-dir>]
site-lens desk init|explain|assign|waive|retest|contract|share ...
site-lens benchmark --run <id> --questions <panel.json> [--recorded <file.json>] [--split holdout|development|all]
site-lens experience import|summary --run <id> ...
site-lens analytics import|summary|import-observations|observations|compare --site <domain-or-id> ...
site-lens schedule --file <plan.json> --dir <root> (--once | --foreground) [--dry-run]
site-lens version
```

See the full [Command Guide](docs/cli.md) for end-to-end recipes.

---

## Offline Report Bundles

`site-lens report generate --run <id> --out ./report` writes a self-contained directory:

```text
report/
├── manifest.json     # Provenance metadata (run ID, rule version, schema version, file list)
├── report.json       # Complete machine-readable payload (site-lens-report-v2)
├── summary.md        # Concise Markdown digest for PRs, chat, and automation
├── stakeholder.html  # Executive report with inline SVG longitudinal charts (zero CDN calls)
└── technical.html    # Filterable engineering action plan with evidence and fix steps
```

Detailed reports and SQLite databases are written with private permissions (`0700` / `0600`) and should be kept local. Use `site-lens report export --run <id> --out ./summary` whenever you need a redacted, aggregate-only bundle (`index.html`, `summary.json`, `summary.md`).

---

## Architecture

Site Lens enforces strict package boundaries checked mechanically on every commit by [`scripts/check-constraints.sh`](./scripts/check-constraints.sh):

- **`cmd/site-lens/`** — sole composition root wiring CLI commands and adapters.
- **`internal/crawl/`** — scheduler, fetcher, robots/sitemap parsers, backoff, AI readiness (never imports storage, extraction, or reporting).
- **`internal/extract/`** — deterministic HTML5 extractor, content signals, and versioned issue rules.
- **`internal/storage/`** — pure-Go SQLite persistence, additive schema migrations, and typed JSON validation (never imports crawler or reporting).
- **`internal/adapter/`** — dependency-inversion bridges (`CrawlStore`, `IssueRunner`, `ReportLoader`).
- **`internal/report/`**, **`internal/review/`**, **`internal/analytics/`** — deterministic scoring, run diffs, offline HTML/Markdown/JSON rendering, and review workflows.
- **`pkg/seo/`** & **`pkg/filter/`** — shared public domain types and include/exclude filter DSL.

Read the full architecture and locked design decisions in [docs/architecture/overview.md](docs/architecture/overview.md).

---

## Documentation & Governance

- **Guides:** [Command Guide](docs/cli.md) · [Reports & Diffs](docs/reporting-and-longitudinal-tracking.md) · [Release Checks](docs/release-checks.md) · [Site Profiles](docs/profiles.md) · [Rule Authoring](docs/rule-authoring.md)
- **Engineering:** [Architecture](docs/architecture/overview.md) · [Quality Gates](docs/quality/gates.md) · [Release Runbook](docs/runbooks/release.md) · [Agent Guide](AGENTS.md)
- **Community & Policy:** [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Changelog](CHANGELOG.md) · [Preview Readiness](docs/public-preview.md)

## License

[MIT](./LICENSE)
