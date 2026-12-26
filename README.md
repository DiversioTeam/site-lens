<p align="center">
  <img src="./docs/assets/site-lens-logo.png" alt="Site Lens logo" width="180" />
</p>

# Site Lens

**Audit websites for technical SEO, static accessibility checks, and AI/GEO search readiness — from a single static Go binary, completely local-first.**

The accessibility score covers only the static checks that ran. It cannot prove WCAG conformance. Test with a keyboard and a screen reader.

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26.12%2B-00ADD8.svg)](./go.mod)
[![Static Binary](https://img.shields.io/badge/CGO-0%20%7C%20Pure--Go%20SQLite-0d9488.svg)](./docs/architecture/overview.md)

[What You Get](#what-you-get) · [Why Site Lens](#why-site-lens) · [AI/GEO Readiness](#ai--geo-search-readiness) · [CI Release Gates](#coverage-aware-diffs--ci-release-gates) · [Quick Start](#10-second-quick-start) · [Install](#install) · [Workflows](#progressive-workflows) · [Reports](#offline-report-bundles) · [Architecture](#architecture) · [CLI Reference](#command-reference)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/pipeline-dark.svg" />
    <img src="./docs/assets/pipeline-light.svg" alt="Site Lens end-to-end pipeline: Target Site, Preview, or Sitemap flows through the Crawler and HTML5 Extractor, into the rule-based SEO, WCAG, and AI/GEO Analysis Engine, into a Pure-Go Local SQLite Evidence DB, producing Offline HTML Reports, Run Diffs and Queries, and CI Release Gates." width="960" />
  </picture>
</p>

> For agent-oriented repository commands, package boundaries, and task routes, see [AGENTS.md](./AGENTS.md).

---

<a id="quick-start"></a>
## 10-Second Quick Start

If the program is in this folder and is not on your PATH, use
`./site-lens` in place of `site-lens` in these commands.

Try the tool offline. It starts its own temporary site, checks two repairs
and stops the server. It keeps the reports, comparison and demo.db in a new
`site-lens-demo-*` folder in the system temporary directory. Open the printed `stakeholder.html` path.

```sh
site-lens demo
```

Replace the sample address with a site you own or one whose owner has given you permission to run automated checks.

```sh
site-lens audit example.org --max-urls 15
```

This reads up to 15 addresses. Without `--max-urls`, an audit tries up to 100.

The audit keeps its history in `~/.site-lens/site-lens.db`. To keep it in this
folder instead, start each command with the same `--db` path. Choose this
before your first audit. The two databases do not share their history.

```sh
site-lens --db ./site-lens.db audit example.org --max-urls 15
```

By default, an audit waits one second between pages. Site rules and retries can make it slower. It
reads the sitemaps first, then follows links before it uses addresses from the
sitemaps. Use `--no-sitemaps` to skip sitemaps.

Open the printed `stakeholder.html` for findings and `technical.html` in the
same folder for repair steps.
A sample score uses the same checks and weights as a full score, but covers
only the pages read. Unchecked pages could change the result.

Press Ctrl+C once to pause. If a page was saved, open the unfinished report
now. Later, run the printed `crawl resume` command from the same folder.
It updates the same report. If you stopped during the first address lookup,
run the original command again.

To keep the demo in a new folder and compare its two runs, use

```sh
site-lens demo --out ./demo-run
site-lens --db ./demo-run/demo.db compare --base 1 --target 2 --format markdown --read-only
```

---

## What You Get

A successful `site-lens audit` writes **self-contained offline HTML reports** (zero external CDNs, zero telemetry) backed by a local SQLite database you can query, diff, and gate in CI.

### Executive Stakeholder Report (`stakeholder.html`)

See what went wrong, who may be affected and what to ask the site team. Each page finding shows up to three addresses and one short example when available.
The badges say **Fix first**, **Plan a fix** or **Review**. If only the picture
is missing from a shared link, the request is “Add a picture for shared links.” Trends and detailed checks are in the technical report.

### Engineering Action Plan (`technical.html`)

Filterable by rule code, URL, category, and severity — every finding includes step-by-step remediation guidance, exact database evidence columns, and sample affected URLs alongside broken-link referrers, indexing directives, and internal graph diagnostics.

<p align="center">
  <img src="./docs/assets/report-technical.png" alt="Real Site Lens technical.html report showing the filterable Deterministic Issue Controls table across SEO, Accessibility, Content, and AI/GEO with severity badges, rule codes, remediation checklists, database evidence columns, and expandable affected URL lists." width="900" />
</p>

---

## Why Site Lens?

Modern website audits usually fracture across slow desktop crawlers, paid SaaS dashboards, brittle one-off scripts, and CI checks that disagree on what actually changed between two builds. **Site Lens** solves four core problems in one self-contained tool:

1. **Deterministic single static binary, zero SaaS lock-in.**
   Compiles with `CGO_ENABLED=0` and pure-Go SQLite (`modernc.org/sqlite`). Core audits need no account, API key, Node runtime, or browser binary — every fact stays on your machine or CI runner.
2. **Technical SEO, static accessibility checks, and AI/GEO in one pass.**
   More than 50 deterministic, versioned rules (`site-lens crawl rules`) and 8 customizable site profiles inspect redirects, broken links, canonicals, `noindex`/`X-Robots-Tag`, landmarks, heading hierarchy, missing `alt`, typed JSON-LD, `/llms.txt`, and AI crawler policies in a single crawl.
3. **Honest, coverage-aware diffs and CI release gates.**
   Run-over-run comparisons distinguish confirmed repairs from skipped or unobserved URLs so missing pages never look like "fixed issues." `site-lens check` enforces versioned release contracts with explicit CI exit codes (`0`, `1`, `2`, `3`).
4. **Local-first privacy with safe redacted sharing.**
   Full report bundles and exports are written with private permissions (`0700` directories / `0600` files), and queries and reports support `--read-only` (`mode=ro`) and `--re-eval` without mutating crawl history. When you need to share status outside engineering, `site-lens report export` emits a minimized, aggregate-only bundle containing zero URLs or secrets.

---

## AI / GEO Search Readiness

Search is no longer just traditional web indexing. Teams increasingly need to allow AI search and user-triggered retrieval (`OAI-SearchBot`, `Claude-SearchBot`, `PerplexityBot`, `ChatGPT-User`) while keeping deliberate control over model-training crawlers (`GPTBot`, `ClaudeBot`, `Google-Extended`, `CCBot`).

Check the local site’s crawler rules and optional `/llms.txt` file. The sample output below shows how the decisions can vary on another site.

```sh
site-lens crawl ai-readiness http://127.0.0.1:8000/
```

```text
Site AI/GEO Readiness: https://example.org
  robots.txt:  HTTP 200 (https://example.org/robots.txt)
  llms.txt:    HTTP 200 (411 bytes, https://example.org/llms.txt)
  AI Crawler Policies:
    OAI-SearchBot        [search]       ALLOW   / (allow)
    ChatGPT-User         [user_request] ALLOW   / (allow)
    Claude-User          [user_request] ALLOW   / (allow)
    Perplexity-User      [user_request] ALLOW   / (allow)
    PerplexityBot        [search]       ALLOW   / (allow)
    Claude-SearchBot     [search]       ALLOW   / (allow)
    GPTBot               [training]     BLOCK   / (disallow)
    ClaudeBot            [training]     ALLOW   / (allow)
    Google-Extended      [training]     ALLOW   / (allow)
    Applebot-Extended    [training]     ALLOW   / (allow)
    CCBot                [training]     BLOCK   / (disallow)
  Deterministic Findings:
    [info] ai_training_crawler_blocked — robots_url=https://example.org/robots.txt blocked=GPTBot (/), CCBot (/)
```

Beyond crawler policy matrices, Site Lens checks **typed JSON-LD coverage** against visible page facts, benchmarks **local passage retrieval** (FTS5 / BM25) without external API calls, and verifies **recorded AI answers and factual claims** (such as pricing or dated metrics) directly against captured page passages. See [Provider Policy](docs/provider-policy.md), [Retrieval](docs/retrieval.md), [Answers](docs/answers.md), and [Claims](docs/claims.md).

---

## Coverage-Aware Diffs & CI Release Gates

Catch broken links, accidental `noindex` directives, missing canonicals, or unintended crawler blocks **before** a preview build reaches production — without flaky thresholds or silent coverage gaps.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/release-gate-dark.svg" />
    <img src="./docs/assets/release-gate-light.svg" alt="Site Lens release gate flow: Baseline Crawl, Candidate Crawl, and Release Contract feed into site-lens check (coverage-aware diffs on read-only SQLite), exiting with 0 for Pass, 2 for Regression, 3 for Incomplete Evidence, or 1 for Execution Error." width="880" />
  </picture>
</p>

| Exit Code | JSON `verdict` | Meaning |
| ---: | --- | --- |
| `0` | `pass` | All required route expectations passed and met minimum coverage |
| `2` | `regression` | One or more unwaived release violations observed (takes precedence over incomplete) |
| `3` | `incomplete` | Missing evidence, wrong revision, or insufficient crawl coverage |
| `1` | `execution_error` | Invalid flags, malformed contract, database error, or output failure |

### Fail CI when a page loses its title

Use a fresh working folder so the run numbers start at 1. Put
`site-lens` on your path. In one terminal, serve a small local site.
Keep the database and contract outside the served folder.

```sh
mkdir site
printf '%s\n' '<title>Shop</title><h1>Shop</h1>' > site/index.html
python3 -m http.server 18761 --bind 127.0.0.1 --directory site
```

In a second terminal in the same folder, run this script. It checks an
unchanged page first, then removes only its title.

```sh
set -e
cat > title.json <<'JSON'
{
  "version": 1,
  "environment": "production",
  "base_origin": "http://127.0.0.1:18761",
  "target_origin": "http://127.0.0.1:18761",
  "minimum_coverage_percent": 100,
  "routes": [
    {"path": "/", "family": "page", "owner": "web", "visibility": "public"}
  ]
}
JSON

site-lens --db title.db crawl run http://127.0.0.1:18761/ --max-urls 1 --revision local
site-lens --db title.db crawl run http://127.0.0.1:18761/ --max-urls 1 --revision local
site-lens --db title.db check --base 1 --target 2 --contract title.json --format markdown

printf '%s\n' '<h1>Shop</h1>' > site/index.html
site-lens --db title.db crawl run http://127.0.0.1:18761/ --max-urls 1 --revision local
site-lens --db title.db check --base 1 --target 3 --contract title.json --format markdown
```

With `--revision`, even a redirect counts as a page response. If the crawl saves no HTML, it prints the reason and exits 0 so `check` can decide. Without a page response or without `--revision`, an empty crawl exits 1. A robots response alone does not count.

Each crawl exits 0. The first check exits 0. The last check prints
`missing_title` for `/` and exits 2, which fails the job. Exit 1 means
the command could not run. Exit 3 means there was too little evidence.
Stop the server with Ctrl+C.

In CI, serve your baseline and candidate in turn at the same address.
Use one crawl per build and the check with `--target 2`. Here
`production` means both builds use the same origin. Other release
checks also run. See [release checks](docs/release-checks.md).

### GitHub Actions Release Gate Example

Before using this template, save a [route inventory](docs/route-inventory.md#a-first-inventory) as `routes.json` and copy the [preview contract](testdata/release/preview.json) to `release-contract.json`. Set both origins and the expected paths. Replace the baseline address below, set `PREVIEW_URL` and remove the expired sample waiver. Use a build of this branch to try the changes listed under Unreleased.

```yaml
name: Site Lens Release Gate
on:
  pull_request:

jobs:
  verify-preview:
    runs-on: ubuntu-latest
    env:
      PREVIEW_URL: ${{ vars.PREVIEW_URL }}
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version: "1.26.12"

      - name: Install Site Lens
        run: go install github.com/DiversioTeam/site-lens/cmd/site-lens@v0.3.0

      - name: Crawl baseline and preview builds
        run: |
          site-lens --db release.db crawl run https://example.org/ \
            --revision baseline --inventory ./routes.json --max-urls 100
          site-lens --db release.db crawl run "${PREVIEW_URL}" \
            --revision "pr-${{ github.event.pull_request.number }}" --inventory ./routes.json --max-urls 100

      - name: Enforce release contract
        run: |
          site-lens --db release.db check \
            --base 1 --target 2 \
            --contract ./release-contract.json \
            --format markdown
```

See [Release Checks](docs/release-checks.md) for the full contract schema, preview-to-production origin mapping, and expiring waivers.

---

## Install

Site Lens distributes as a single static binary for macOS and Linux (`arm64` and `amd64`), or compiles from source with Go `1.26.12+`.

### Homebrew (macOS & Linux)

```sh
brew tap DiversioTeam/tap
brew install site-lens
site-lens version
```

### Go install

```sh
go install github.com/DiversioTeam/site-lens/cmd/site-lens@latest
site-lens version
```

### Prebuilt GitHub Release binary + SHA-256 verification

Install a pinned release archive into `~/.local/bin` with checksum verification (inspect [`scripts/install.sh`](./scripts/install.sh) or [`docs/runbooks/release.md#installation`](./docs/runbooks/release.md#installation) for SBOM, provenance, and rollback details):

```sh
# Public release (requires explicit repository and pinned version; optional SITE_LENS_SHA256 pin)
SITE_LENS_INSTALL_MODE=public \
  SITE_LENS_REPO=DiversioTeam/site-lens \
  SITE_LENS_VERSION=0.3.0 \
  sh scripts/install.sh

# Authenticated download via GitHub CLI (`gh`)
sh scripts/install.sh
```

### Build from source

From the root of a checkout, run the following commands.

```sh
go build -o ./site-lens ./cmd/site-lens
./site-lens version
```

---

## Progressive Workflows

Run these examples from the checkout with a local site on port 8000. Use the run IDs printed by your commands. Choose a new folder for each export.

### 1. First site audit & offline HTML reports

Links such as `/article.php?id=13` have no query limit by default.
[Calendar and session limits](docs/crawl-growth.md) allow twelve pages per calendar
and five session IDs per path. If a limit leaves addresses out, look for
`budget` and the count beside each setting.

```sh
site-lens audit http://127.0.0.1:8000/ --max-urls 50 --out ./first-report
```

### 2. AI/GEO crawler policies & recorded answer citation checks

```sh
# Live robots.txt matrix across 11 AI crawlers + /llms.txt inspection
site-lens crawl ai-readiness http://127.0.0.1:8000/ --format json

# Query stored AI/GEO findings and per-URL provider policies offline
site-lens query --run 1 --category AI/GEO --format json --read-only
site-lens query --run 1 --policy --limit 250 --format json --read-only
```

To verify recorded answers, use a [question panel and matching observations](docs/answers.md) for the same run. To try the sample recording, start this server from the checkout in a separate terminal.

```sh
python3 -m http.server 8787 --bind 127.0.0.1 --directory testdata/retrieval/site
```

Use a new `answers.db` so the sample’s run ID is 1. Stop the server with Ctrl+C after the crawl.

```sh
site-lens --db answers.db crawl run http://127.0.0.1:8787/ --delay 0
site-lens --db answers.db review answers --run 1 --questions testdata/retrieval/panel.json --file testdata/review/answers.json --out ./answer-review --read-only
```

### 3. Accessibility & technical SEO triage

```sh
# Inspect the built-in rules and remediation details
site-lens crawl rules
site-lens crawl rules --rule missing_image_alt

# Filter stored issues by category or HTTP failure class
site-lens query --run 1 --category Accessibility --format markdown --read-only
site-lens query --run 1 --status broken --format json --read-only
site-lens query --run 1 --status 3xx --format json --read-only
```

### 4. Compare builds and check a release

Follow [the local title-loss example](#fail-ci-when-a-page-loses-its-title) in a fresh folder. After the last check exits 2, inspect what changed.

```sh
site-lens --db title.db compare --base 1 --target 3 --format markdown --read-only
```

For your own site, copy the [production contract](testdata/release/production.json). Set both origins, the candidate revision and every expected path. To check pages that links might miss, save the [inventory example](docs/route-inventory.md#a-first-inventory) as `routes.json`, edit its paths and add `--inventory ./routes.json` to both crawls.

### 5. Site profiles, link graph & safe team export

Use a site with a `/docs/` page and a new `profile.db`. The graph, overlap and export commands use the first audit in your default database.

```sh
# Validate and evaluate one of the 8 built-in site profiles
site-lens profile validate --file profiles/documentation.json
site-lens --db profile.db crawl run http://127.0.0.1:8000/docs/ --profile profiles/documentation.json --max-urls 50
site-lens --db profile.db review profile --run 1 --file profiles/documentation.json --format markdown

# Inspect shortest link paths, navigation bottlenecks, and near-duplicate content offline
site-lens query --run 1 --graph --format markdown --read-only
site-lens query --run 1 --overlap --format json --read-only

# Export a minimized, aggregate-only bundle safe to share outside engineering
site-lens report export --run 1 --out ./shareable-summary
```

---

## Offline Report Bundles

Use a new or empty folder with `report generate --out`. An existing report
can be updated only for the same run in the same database file.

Keep detailed reports and databases private. Use `report export` for a summary with counts only. Choose an output path separate from the database and its `-wal` and `-shm` files. Review a summary before sharing it.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/report-bundle-dark.svg" />
    <img src="./docs/assets/report-bundle-light.svg" alt="Site Lens report outputs from Local SQLite DB: report generate creates a private chmod 0700 bundle (stakeholder.html, technical.html, report.json, summary.md, manifest.json), while report export creates a shareable aggregate-only bundle (index.html, summary.json, summary.md) with zero URLs." width="820" />
  </picture>
</p>

All HTML reports inline their CSS and SVG trend charts cleanly with **zero external CDN requests** and open directly from disk.

---

## Architecture

Site Lens enforces strict package isolation checked mechanically on every commit by [`scripts/check-constraints.sh`](./scripts/check-constraints.sh). Crawling never touches storage or reporting; storage never imports crawler or HTML extraction logic; `internal/adapter` bridges everything cleanly through explicit interfaces.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/architecture-dark.svg" />
    <img src="./docs/assets/architecture-light.svg" alt="Site Lens Go package dependency graph: cmd/site-lens composition root wires internal/adapter and internal/review, which bridge isolated domain packages internal/crawl, internal/extract, internal/analytics, internal/storage (pure-Go SQLite), and internal/report on top of shared pkg/seo, pkg/filter, and internal/normalize." width="920" />
  </picture>
</p>

- **`cmd/site-lens/`** — sole composition root wiring CLI commands, flags, and adapters.
- **`internal/adapter/` & `internal/review/`** — dependency-inversion bridges (`CrawlStore`, `IssueRunner`, `ReportLoader`) plus shared release-desk, profile, and review workflows.
- **`internal/crawl/`** — scheduler, HTTP fetcher, `robots.txt` & sitemap parsers, backoff, and live AI readiness (strictly isolated from storage, extraction, and reporting).
- **`internal/extract/`** — deterministic HTML5 extractor, content signals, and versioned issue rules.
- **`internal/storage/`** — pure-Go SQLite persistence (`modernc.org/sqlite`), additive schema migrations, and typed JSON payload validation (strictly isolated from crawler, extraction, and reporting).
- **`internal/report/` & `internal/analytics/`** — deterministic health scoring, run-over-run diffs, offline HTML/Markdown/JSON rendering, and provider-agnostic GSC/GA4/AI referral loaders.
- **`pkg/seo/`, `pkg/filter/`, `internal/normalize/`** — dependency-light public domain types, include/exclude filter DSL, and canonical URL identity.

Read the full architecture, data flows, and locked design decisions in [docs/architecture/overview.md](docs/architecture/overview.md).

---

## Capabilities

| Area | What Site Lens Checks & Produces | Guide |
| --- | --- | --- |
| **Technical SEO** | Redirect chains, broken internal/external links, canonical conflicts, `noindex`/`nosnippet` meta and `X-Robots-Tag` headers, titles, descriptions, social tags, template leaks, stale years | [Issue rules](docs/extraction-issue-rules.md) |
| **Accessibility & Speed** | Missing `<html lang>`, missing `<main>`, heading skips, missing/multiple `<h1>`, missing image `alt`, empty links, unnamed buttons, unlabelled fields, plus imported axe, Lighthouse, and PageSpeed Insights field data | [Experience & a11y](docs/experience.md) |
| **AI/GEO & Citations** | Provider crawler policy matrix (search vs. user-request vs. training), `/llms.txt`, typed JSON-LD coverage, local passage BM25/exact retrieval benchmarks, recorded answer citation verification | [Answers](docs/answers.md) · [Provider policy](docs/provider-policy.md) · [Retrieval](docs/retrieval.md) |
| **Site Architecture** | Shortest paths to key pages, navigation bottlenecks, disconnected clusters, link-addition simulations, and near-duplicate content overlap | [Graph](docs/graph.md) · [Overlap](docs/overlap.md) |
| **Structured Data & Claims** | Compare JSON-LD entities/offers with visible page text and verify prices, dates, and research figures against dated approvals | [Entities](docs/entities.md) · [Claims](docs/claims.md) |
| **International & Local SEO** | Regional language profiles, reciprocal `hreflang` audits, word counts where spaces reliably separate words, and owner-supplied business listing parity | [Locales](docs/locales.md) · [Listings](docs/listings.md) |
| **Release Desk & Outcomes** | Control ownership, expiring waivers, evidence-based retests, and matched outcome analysis with imported GSC, GA4, Bing citations, and AI referrals | [Release desk](docs/release-desk.md) · [Outcomes](docs/outcomes.md) · [Analytics](docs/analytics-and-agent-integration.md) |
| **Scale & Optional Workers** | Pause/resume checkpoints, URL family caps, conditional GET revalidation, bounded local schedules, plus optional isolated Playwright, Lighthouse/axe, and BAML workers | [Resume](docs/crawl-resume.md) · [Rendering](docs/rendering.md) · [Scheduling](docs/scheduling.md) |

---

## Command Reference

Global flags `--db <path>` (default `~/.site-lens/site-lens.db`) and `--config <path>` work before or after any subcommand. See the full [Command Guide](docs/cli.md) for end-to-end recipes.

<details>
<summary><strong>Expand full CLI command summary</strong></summary>

```text
# Built-in offline walkthrough
site-lens demo [--out <new-dir>]

# Projects & Crawling
site-lens audit <url> [--no-sitemaps] [--user-agent <name>] [--max-urls <n>] [--delay <seconds>] [--out <new-folder>]
site-lens project init --slug <slug> [--name <name>] [--url <url>]
site-lens project list
site-lens crawl run <url> [--user-agent <name>] [--max-urls <n>] [--depth <n>] [--delay <s>] [--workers <n>] \
  [--profile <profile.json>] [--discover-sitemaps] [--sitemap <url>] [--inventory <file.json>] \
  [--revision <id>] [--pause-after <n>] [--revalidate <run-id>]
site-lens crawl resume --run <id>
site-lens crawl ai-readiness <url> [--format text|json]
site-lens crawl rules [--rule <code>]
site-lens crawl issues --run <id> [--rule <code>] [--url <page-url>]
site-lens crawl status --run <id>
site-lens crawl list

# Reports, Diffs, Queries & Release Checks
site-lens report generate --run <id> [--compare <base-id>] [--out <dir>] [--format all|json|markdown|stakeholder|technical] [--read-only] [--re-eval]
site-lens report export --run <id> --out <new-dir> [--re-eval]
site-lens report export-links --run <id> --out <new-file.jsonl> [--read-only]
site-lens compare --base <id> --target <id> [--locales] [--format markdown|json] [--read-only] [--re-eval]
site-lens query --run <id> [--indexing|--policy|--inventory|--locales|--entities|--render|--overlap|--graph] \
  [--issue <code>] [--category <cat>] [--severity <sev>] [--status <all|code|2xx|3xx|4xx|5xx|broken|blocked|network|error>] \
  [--format text|markdown|json] [--read-only] [--re-eval]
site-lens check --base <id> --target <id> --contract <file.json> [--format json|markdown] [--out <new-file.json>] [--re-eval]

# Profiles, Reviews, Benchmarks, Analytics & Scheduling
site-lens profile validate --file <profile.json>
site-lens review claims|intent|outcomes|profile|listings|parity|desk --run <id> --file <plan.json> [--out <new-dir>] [--read-only]
site-lens review answers --run <id> --questions <panel.json> --file <answers.json> [--format markdown|json|html|all] [--out <new-dir>] [--read-only]
site-lens desk init|explain|assign|waive|retest|contract|share ...
site-lens benchmark --run <id> --questions <panel.json> [--recorded <file.json>] [--split holdout|development|all]
site-lens experience import|summary --run <id> ...
site-lens analytics import|summary|import-observations|observations|compare --site <domain-or-id> ...
site-lens schedule --file <plan.json> --dir <root> (--once | --foreground) [--dry-run]
site-lens version
```

</details>

---

## Documentation & Governance

- **Guides:** [Command Guide](docs/cli.md) · [Reports & Diffs](docs/reporting-and-longitudinal-tracking.md) · [Release Checks](docs/release-checks.md) · [Site Profiles](docs/profiles.md) · [Rule Authoring](docs/rule-authoring.md)
- **Engineering:** [Architecture](docs/architecture/overview.md) · [Quality Gates](docs/quality/gates.md) · [Release Runbook](docs/runbooks/release.md) · [Agent Guide](AGENTS.md)
- **Community & Policy:** [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Changelog](CHANGELOG.md) · [Preview Readiness](docs/public-preview.md)

## License

[MIT](./LICENSE)
