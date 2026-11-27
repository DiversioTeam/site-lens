# Site Lens

Fast, lightweight SEO, accessibility, technical hygiene, and AI/GEO site intelligence CLI written in Go.

Site Lens runs as a single static binary backed by SQLite (pure Go, zero CGO). It crawls any website, extracts deterministic HTML/metadata/structured-data signals, evaluates versioned issue rules, checks AI crawler and `/llms.txt` readiness, tracks longitudinal crawl trends alongside imported analytics snapshots (GSC, GA4, AI/LLM referrals), and produces offline-readable report packages.

## Features

- **Deterministic crawler**: URL normalization, sitemap and sitemap-index expansion, robots.txt handling with crawl-delay, filter DSL, backoff, and checkpointed run state.
- **Versioned issue rule engine**: Deterministic SEO, Technical, Accessibility, Content, Mobile, Social, and AI/GEO checks with severity, evidence fields, and remediation guidance (`site-lens crawl rules`).
- **AI/GEO readiness checks**: Live `robots.txt` AI crawler policy and `/llms.txt` inspection (`site-lens crawl ai-readiness`).
- **Offline report packages**: Dated report bundles containing `manifest.json`, `report.json`, `summary.md`, `stakeholder.html` (with inline SVG longitudinal trend charts), and `technical.html` (filterable action plan).
- **Longitudinal tracking**: Run-over-run comparisons (`site-lens compare`) and multi-run health scoring across SEO, Technical, Accessibility, and AI/GEO dimensions.
- **Provider-agnostic analytics ingestion**: Import normalized GSC, GA4, and AI/LLM referral snapshots (`site-lens analytics import`) and correlate them with crawl health.
- **Read-only automation contract**: `--read-only` (SQLite `mode=ro`) and `--re-eval` (in-memory rule re-evaluation) support for CI pipelines, scheduled jobs, and AI assistants (`site-lens query`).

## Installation

### Prebuilt Binary (macOS & Linux)

Install the latest release binary via the GitHub CLI (`gh`), which handles authentication for private repositories and verifies SHA-256 checksums:

```sh
gh api -H "Accept: application/vnd.github.raw" \
  "repos/DiversioTeam/site-lens/contents/scripts/install.sh?ref=main" | sh
```

Optional environment variables:

- `SITE_LENS_REPO`: GitHub `owner/repo` to download from (default: `DiversioTeam/site-lens`).
- `SITE_LENS_VERSION`: specific SemVer to install, e.g. `0.1.0` (default: latest release).
- `SITE_LENS_INSTALL_DIR`: install directory (default: `$HOME/.local/bin`).

### Build from Source

Requires Go 1.26+:

```bash
go build -o site-lens ./cmd/site-lens
./site-lens version
```

## Quick Start

```bash
# Crawl a site (auto-creates a project and runs deterministic issue analysis)
site-lens crawl run https://example.com --max-urls 200 --depth 3

# Inspect live robots.txt AI crawler access and /llms.txt readiness
site-lens crawl ai-readiness https://example.com

# Browse deterministic rules and remediation steps
site-lens crawl rules
site-lens crawl rules --rule missing_h1

# Generate a dated report package (JSON, Markdown, stakeholder HTML, technical HTML)
site-lens report generate --run 1 --out ./reports/2026-06-01

# Stream a Markdown digest without modifying the database
site-lens report generate --run 1 --format markdown --read-only --re-eval

# Compare two runs longitudinally
site-lens compare --base 1 --target 2 --format markdown --read-only

# Query stored issues or broken URLs in JSON/Markdown
site-lens query --run 1 --category AI/GEO --format json --read-only
site-lens query --run 1 --status broken --format markdown --read-only

# Import and summarize search/web/AI-referral analytics snapshots
site-lens analytics import --site example.com --source combined --file ./snapshot.json
site-lens analytics summary --site example.com --format json --read-only
```

## Configuration

Global flags `--db <path>` and `--config <path>` can be placed before or after any command. Defaults come from `internal/config.Default()` (`~/.site-lens/site-lens.db` and `~/.site-lens/config.json`).

## Documentation

- Agent entrypoint and routing map: [AGENTS.md](AGENTS.md)
- Architecture overview and package boundaries: [docs/architecture/overview.md](docs/architecture/overview.md)
- Quality gates and `local-ci` verification: [docs/quality/gates.md](docs/quality/gates.md)
- Release and distribution runbook: [docs/runbooks/release.md](docs/runbooks/release.md)
- Reporting and longitudinal tracking: [docs/reporting-and-longitudinal-tracking.md](docs/reporting-and-longitudinal-tracking.md)
- Analytics ingestion and agent CLI contract: [docs/analytics-and-agent-integration.md](docs/analytics-and-agent-integration.md)
- Extraction pipeline and issue rules: [docs/extraction-pipeline.md](docs/extraction-pipeline.md), [docs/extraction-issue-rules.md](docs/extraction-issue-rules.md)
