# Reporting & Longitudinal Tracking

Site Lens generates reproducible, offline-readable report packages and
machine-readable outputs from any SQLite crawl database without requiring a
running web server.

## Package Layout

Dated project-local packages live under `<data_dir>/projects/<slug>/reports/YYYY-MM-DD/`
(or any directory passed via `--out`), with an optional sibling `current`
symlink pointing to the latest dated directory:

```text
projects/<slug>/reports/
├── current -> 2026-06-01
└── 2026-06-01/
    ├── manifest.json      # Provenance metadata (run ID, rule version, schema, files)
    ├── report.json        # Full machine-readable JSON payload
    ├── summary.md         # Concise chat / issue-tracker / agent Markdown digest
    ├── stakeholder.html   # Self-contained executive HTML report (zero external CDN deps)
    └── technical.html     # Self-contained filterable engineering action plan
```

## CLI Workflows

```bash
# Generate a full dated package for a run (auto-compares against previous completed run)
site-lens report generate --run 2

# Generate into an explicit directory without touching the database (--read-only)
# and evaluate the latest deterministic rule engine in memory (--re-eval)
site-lens --db ./site-lens.db report generate --run 1 --out ./out/2026-06-01 --read-only --re-eval

# Stream Markdown or JSON directly to stdout for CI pipelines or AI agents
site-lens --db ./site-lens.db report generate --run 1 --format markdown --read-only --re-eval
site-lens --db ./site-lens.db report generate --run 1 --format json --read-only --re-eval

# Compare any two runs directly
site-lens --db ./site-lens.db compare --base 1 --target 2 --format markdown --read-only
site-lens --db ./site-lens.db compare --base 1 --target 2 --format json --read-only
```

## Deterministic Health Scores (`deterministic-v1`)

Every report calculates transparent 0–100 scores across five dimensions:

- **SEO** (35% weight): metadata, headings, canonicals, internal link health, social/content controls, and broken URLs.
- **Technical** (25% weight): HTTP 4xx/5xx/network errors, charset, viewport, technical crawl hygiene.
- **Accessibility** (20% weight): `<html lang>`, image `alt` attributes, `<main>` landmarks, heading hierarchy skips, and unlabelled/empty links.
- **AI / GEO Readiness** (20% weight): JSON-LD structured data coverage & validity, raw CMS/encoded-markup pollution, answer-engine structure, and site-level AI crawler / `/llms.txt` checks.
- **Overall**: weighted blend (`0.35*SEO + 0.25*Technical + 0.20*Accessibility + 0.20*AIGEO`).

Penalties are normalized by eligible HTML page count so small and large sites
can be tracked consistently across runs throughout the year.

## Longitudinal Tracking Throughout the Year

When a site accumulates multiple completed runs (for example, weekly or monthly
scheduled crawls):

1. `report generate` automatically loads the previous completed run as the
   baseline diff (unless `--compare <id>` overrides it) and loads all completed
   runs chronologically into `trend[]`.
2. `stakeholder.html` renders an inline SVG multi-series trend chart (Overall,
   Accessibility, AI/GEO) with zero external charting dependencies.
3. `summary.md` and `report.json` include the full run-over-run delta table and
   chronological trend table alongside any imported GSC/GA4/AI-referral
   analytics snapshots.
