# Site Lens command guide

[Back to Site Lens](../README.md) · [First crawl](#crawl-and-inspect-a-site) · [Internal links](#resume-a-crawl-and-investigate-internal-links) · [Release checks](#check-a-release-benchmark-answers-and-prepare-a-summary) · [Configuration](#configuration)

Run these examples from the repository root. Use `./site-lens` for a local
build or `site-lens` if the binary is on your path. Replace example origins
with a site you have permission to audit. Use run IDs from your database.
Optional inputs are described in the guide linked below each example.

## First audit

```sh
site-lens demo
site-lens audit example.org --max-urls 150 --out first-report
```

The demo starts its own site. Open the printed report. For the second
command, replace the sample address with a site you may check.
Open `first-report/stakeholder.html`. Choose a new folder each time.
Without `--out`, the command creates `./site-lens-report-<host>-<date>`
using the UTC date and adds a number if needed.

The default wait between pages is one second. Use `--delay 2` to wait two seconds between pages. The default limit is
100 attempts unless you set `crawl.max_urls`. Failed requests count too.
The audit follows links first. Use `--no-sitemaps` to leave out sitemaps.
The sample score covers only the pages read. The strict score stays empty
when coverage is incomplete. Press Ctrl+C once to pause. Use the printed
command to resume. After a page is saved, even a paused audit writes an
unfinished report. See [pause and resume](crawl-resume.md).

Use `--user-agent "SiteReview/1.0"` only on your own sites. Both `audit`
and `crawl run` send this name and follow the site rules for it.

## Capabilities

- **Deterministic crawler**: URL normalization, sitemap and sitemap-index expansion, shared request budgets, robots.txt handling with crawl-delay, redirect and retry traces, backoff and per-URL coverage.
- **Versioned issue rule engine**: Deterministic SEO, Technical, Accessibility, Content, Mobile, Social, and AI/GEO checks with severity, evidence fields, and remediation guidance (`site-lens crawl rules`).
- **AI/GEO readiness checks**: Live `robots.txt` simulation for the supplied path and optional `/llms.txt` inspection (`site-lens crawl ai-readiness`).
- **Offline report packages**: Dated report bundles containing `manifest.json`, `report.json`, `summary.md`, `stakeholder.html` (plain findings and examples), and `technical.html` (filterable action plan).
- **Longitudinal tracking**: Run-over-run comparisons (`site-lens compare`) and multi-run health scoring across SEO, Technical, Accessibility, and AI/GEO dimensions.
- **Provider-agnostic analytics ingestion**: Import normalized GSC, GA4, and AI/LLM referral snapshots (`site-lens analytics import`) and correlate them with crawl health.
- **Read-only automation contract**: `--read-only` (SQLite `mode=ro`) and `--re-eval` (in-memory rule re-evaluation) support for CI pipelines, scheduled jobs, and AI assistants (`site-lens query`).

## Build and try it offline

Use a patched Go release. The module lists Go 1.26.12 as the minimum
and selects Go 1.27.5 for development. Go may download its toolchain and
modules on the first build. The executable includes the synthetic demo.

```sh
go build -o ./site-lens ./cmd/site-lens
./site-lens version
./site-lens demo --out ./demo-run
```

The demo serves a temporary loopback site, performs two crawls and confirms
two repairs. It prints the location of a detailed private report and a
separate redacted summary. Omit `--out` for a temporary directory.
An explicit destination must be new and its parent must exist.
The demo accepts neither `--db` nor `--config`. It always uses a private
database and isolated settings. Replay its observations without a server.

```sh
./site-lens --db ./demo-run/demo.db compare --base 1 --target 2 --format markdown --read-only
```

<picture>
  <source media="(max-width: 600px)" srcset="assets/verified-repairs-small.svg">
  <img src="assets/verified-repairs.svg" alt="The homepage gained a title and the guide link went from HTTP 404 to 200.">
</picture>

## Installation

Build from source or follow the [installer and verification guide](runbooks/release.md#installation)
for existing authenticated packages. The local preview rehearsal also supports
installation from verified offline archives. The public download mode requires
an approved release, an explicit repository and a pinned version. See the
[public preview readiness record](public-preview.md) for outstanding
decisions and verification work.

## Crawl and inspect a site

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
site-lens query --run 1 --status 3xx --format json --read-only

# Import and summarize search/web/AI-referral analytics snapshots
site-lens analytics import --site example.com --source combined --file ./snapshot.json
site-lens analytics summary --site example.com --format json --read-only
```

## Audit a release or migration

First save the [inventory example](route-inventory.md#a-first-inventory) as `routes.json`. Edit the paths and origins to match your site.

```bash
# Follow sitemap declarations and check the routes the owner expects.
site-lens crawl run https://example.org/ --discover-sitemaps --inventory ./routes.json

# Query the saved run without issuing any new HTTP requests.
site-lens query --run 1 --inventory --format json --read-only
site-lens query --run 1 --indexing --url-contains /guide --format markdown --read-only
site-lens query --run 1 --policy --limit 250 --format json --read-only
```

Use the run ID printed by the crawl. The [inventory guide](route-inventory.md)
includes a sample file. The [provider matrix](provider-policy.md) checks
the seed, positive-priority routes and configured URLs against dated evidence.
The [observation import guide](analytics-and-agent-integration.md#4-search-visibility-observations)
covers Search Console, URL Inspection, Bing citations and aggregated visits.
These measurements stay separate from simulated access and the crawl score.

## Resume a crawl and investigate internal links

```sh
# Replace the origin and use the printed run ID. Resume only a paused job.
site-lens --db audit.db crawl run https://example.org/ --max-urls 500 --pause-after 50
site-lens --db audit.db crawl status --run 1
site-lens --db audit.db crawl resume --run 1

# After collection, these commands work offline.
site-lens --db audit.db query --run 1 --graph --format markdown
# Project absolute public links on an already crawled local preview.
site-lens --db preview.db query --run 1 --graph --project-origin https://example.org --read-only
site-lens --db audit.db query --run 1 --graph --to https://example.org/signup/
site-lens --db audit.db query --run 1 --overlap --format json
site-lens --db audit.db report export-links --run 1 --out links.jsonl --read-only
```

- [Pause and resume](crawl-resume.md) preserves the queue, previously
  collected pages, policy timing and remaining budgets. For long runs,
  consider [URL family limits](crawl-growth.md), [multi-origin
  workers](crawl-workers.md) and [conditional GETs](conditional-crawls.md).
- [Internal navigation](graph.md) reports observed paths, repeated
  anchors, bottlenecks and disconnected groups. [Simulate proposed links](graph.md#compare-a-link-proposal)
  on the saved sample before editing a site.
- [Content overlap](overlap.md) separates identical text, similar
  pages and signals of intentional variation. Use a [private streaming
  export](link-export.md) to inspect every captured link occurrence.
- Local benchmarks cover [storage](crawl-scale.md), [checkpoints](checkpoint-scale.md)
  and [graph calculations](graph.md#reproduce-the-checks) through
  100,000 synthetic documents. End-to-end speed depends on the site and its limits.

## Inspect language, structured data and JavaScript

Use these views on a saved crawl. The first two use the regular Go binary.
Run IDs below are examples.

```sh
site-lens query --run 1 --locales --format json --read-only
site-lens query --run 1 --entities --format markdown --read-only

# For two runs made with different named language profiles
site-lens compare --base 1 --target 2 --locales --read-only

# For a run collected with an optional browser plan
site-lens query --run 3 --render --format json --read-only

# For an owner-supplied file of measured results
site-lens experience import --run 3 --file ./experience.json
site-lens experience summary --run 3 --format markdown --read-only
```

- [Regional profiles](locales.md) request different languages, audit
  alternate links and keep unsupported word counts unknown.
- [Entity checks](entities.md) match JSON-LD claims to stored passages
  and inspect missing provider and owner fields.
- [Browser comparison](rendering.md) runs a pinned Playwright worker
  only when explicitly requested. It compares seven groups of source and
  rendered facts. The core binary never downloads a browser.
- [Experience evidence](experience.md) separates field percentiles,
  repeated Lighthouse measurements, axe findings and manual reviews.

The technical report includes the detailed evidence. The health score
does not establish indexation, AI citations or accessibility conformance.

## Check a release, benchmark answers and prepare a summary

For a complete local check, try the [title-loss example](../README.md#fail-ci-when-a-page-loses-its-title). To use your site, copy [the production contract](../testdata/release/production.json) to `production.json`. Update both origins, expected routes and the target revision before checking your saved runs.

```bash
# Check the intended routes using two existing run IDs.
site-lens check --base 1 --target 2 --contract production.json

# Evaluate a saved crawl against reviewed questions.
site-lens benchmark --run 2 --questions panel.json --split holdout

# Write a minimized, aggregate-only summary to a new directory.
site-lens report export --run 2 --out ./review-copy
```

- The [release contract](release-checks.md) has distinct CI exit codes for a pass, regression, incomplete evidence and execution error. It checks the declared cohort even when the full site is larger than the crawl budget.
- The [retrieval example](retrieval.md) tests a five-page synthetic site with exact-term search, SQLite BM25 and a recording. It measures destination rank and passage evidence separately.
- [Redacted reports](shareable-reports.md) use a fixed list of aggregate counts. Review before sharing. Detailed reports, contracts, URL lists, benchmark results and SQLite databases remain private.

## Review claims, competing pages and outcomes

```sh
# Run a complete local example using a temporary loopback site.
python3 scripts/review-demo.py ./site-lens

# For your own saved run, supply versioned local evidence.
site-lens review claims --run 2 --file claims.json --out claim-review
site-lens review intent --run 2 --file intent.json --format markdown
site-lens review outcomes --run 2 --file outcomes.json --format json
site-lens review answers --run 2 --questions panel.json --file answers.json --out answer-review
```

These four reviews always open the database read-only. Use a new
directory for each `--out`. A private bundle contains `review.html`,
`summary.md`, `review.json` and a checksum manifest. Choose one of
`markdown`, `json` or `html` for standard output. Reviews leave the
original findings and health scores unchanged.

| Review | Decision it supports |
|---|---|
| [Dated claims](claims.md) | Check prices, units, methodology and source links against the approval effective at each capture. |
| [Search intent](intent.md) | Compare page goals, shared impressions for an exact query, navigation and content similarities before changing pages. |
| [Release outcomes](outcomes.md) | Compare complete matched pairs for each measure and keep unknown outcomes visible. |
| [Answer evidence](answers.md) | Verify source spans, question coverage, repeat variation and human judgments separately for recorded and simulated trials. |

Start with the [review demo](review-demo.md) and the
[synthetic recordings](answers-data.md). An optional
[local BAML worker](answer-worker.md) produces simulated trials in
a separate process. Neither a model nor a browser is needed for reviews.

## Site profiles and local release review

A preview can declare canonical URLs on the public domain. Set
[`canonical_origin`](profiles.md#check-public-canonical-declarations-in-a-local-preview)
to compare those declarations without making a public request.

```sh
site-lens profile validate --file profiles/documentation.json
site-lens crawl run https://example.org/docs/ --profile profiles/documentation.json --max-urls 20
site-lens review profile --run 1 --file profiles/documentation.json --format markdown
site-lens desk init --base 1 --contract release.json --out plan.json
site-lens review desk --run 2 --file plan.json --out review-2
```

- [Eight site profiles](profiles.md) cover commerce, publishing,
  documentation, local branches, marketplaces, public services, moves
  and subscriptions. They use local JSON and fixtures. They cannot run
  downloaded code or widen the crawl.
- [The release desk](release-desk.md) traces route controls across
  builds, assignments, expiring waivers and retests. Try
  `python3 scripts/desk-demo.py ./site-lens` for a local example.
- [Scheduling](scheduling.md) runs only when explicitly invoked.
  Preview a plan with `--once --dry-run`. No daemon is installed.
- [Listing reviews](listings.md) compare owner-supplied branch data.
  [Agent channel parity](agent-parity.md) checks recorded Markdown,
  search and declaration samples against saved passages. These commands
  never contact a provider.
- [Portability checks](portability.md) rehearse upgrades, rollback and
  the compact graph benchmark. [Quarterly rule reviews](rule-lifecycle.md)
  use adjudicated examples and keep unknown measurements explicit.

## Reading results

For saved PageSpeed Insights responses, the [field data importer](experience.md#import-archived-pagespeed-insights-v5-data) keeps page and origin measurements separate. It accepts a known observation period and device. A lab run alone cannot supply field measurements.

Start with the run's completion reason and coverage. In [report v2](reporting-and-longitudinal-tracking.md), incomplete samples and runs with no eligible HTML return null health scores and an explanation. A previous failure counts as fixed only after a successful retest. Older databases remain readable. Comparisons across URL identity versions require a fresh baseline.

Read `attempted`, `saved_pages`, `waiting` and `completion_reason` in the report’s `run` object. Waiting includes addresses that passed the filters but never got a turn. If the reason is `budget`, check the page, request, time and byte limits. For `rate_limited`, retry later.

Use `query --run 1 --status all --format json --read-only` to inspect the [response history](crawler-scheduler.md#response-history). Each address appears once. A redirect keeps its history and its successful destination has its own result. Use `--limit` to change the number of results.

Use an HTTP code from 100 to 599 or `2xx`, `3xx`, `4xx`, `5xx`, `all`, `broken`, `blocked`, `error`, `network` or `0`. Specific reasons include `robots_denied`, `robots_unavailable`, `out_of_scope`, `filtered_out`, `file_too_large` and `budget_exceeded`. Use `--status 429` for page rate limits, `rate_limited` for pages that still answered 429 at the last try or were not asked because their host wanted a longer wait, and `--status robots_unavailable` if the crawler could not read the site rules. `blocked` lists every address that a limit or a rule kept from the crawl, or that the site put off with 429. A code or `2xx` means the answer that arrived, also when its text could not be read. `broken` leaves out addresses that need a sign-in or refused the crawl. Find them with `--status 401` and `--status 403`. This also holds for runs of an older version, although a report on such a run still lists them as broken.

## Configuration

Global flags `--db <path>` and `--config <path>` can be placed before or after any command. The default database is `~/.site-lens/site-lens.db`. Supply an explicit JSON file with `--config` to override built-in defaults or configure [crawl filters](crawler-filtering.md#configure-the-cli).

The [request policy](crawler-robots.md) applies to every request. A public starting address may switch to HTTPS or move between a registered name and its `www` address. Other destinations are shown without contacting them. An explicit sitemap on the starting site follows an allowed move. For an unrelated redirect, the crawler keeps the original site for that sitemap. Enabling external crawling also keeps the starting address.

The crawler uses one worker by default. It waits up to 30 seconds for `Crawl-delay` and reports larger values. If `robots.txt` returns 429 with a wait of at most a minute, the crawler tries once more within the remaining limits. If the rules cannot be decoded, it leaves the pages for a later crawl.

## Documentation

- [Contributing](../CONTRIBUTING.md) · [Rule authoring](rule-authoring.md) · [Security](../SECURITY.md) · [Conduct](../CODE_OF_CONDUCT.md) · [Changes](../CHANGELOG.md)

- Agent entrypoint and routing map: [AGENTS.md](../AGENTS.md)
- Architecture overview and package boundaries: [architecture/overview.md](architecture/overview.md)
- Quality gates and `local-ci` verification: [quality/gates.md](quality/gates.md)
- Release and distribution runbook: [runbooks/release.md](runbooks/release.md)
- Reporting and longitudinal tracking: [reporting-and-longitudinal-tracking.md](reporting-and-longitudinal-tracking.md)
- Analytics ingestion and agent CLI contract: [analytics-and-agent-integration.md](analytics-and-agent-integration.md)
- Extraction pipeline and issue rules: [extraction-pipeline.md](extraction-pipeline.md), [extraction-issue-rules.md](extraction-issue-rules.md)

## Capture evidence for check

With `--revision`, a recorded page response, even a redirect, lets an empty crawl exit 0. Read the reason on stderr and use `check` for the verdict. Without a page response or without `--revision`, an empty crawl exits 1. A robots response alone does not count.

## Input checks

Give each flag its own value. Use a single folder name for a project slug.
If a database file has the same name as a command, use an explicit path
such as `--db ./crawl`. Unknown flags, repeated values for a single option
and missing values stop the command before it opens a database.

Analytics imports require real dates in YYYY-MM-DD format. The end date
can equal the start date. Counts must be zero or more, including counts
for each page and referral source.

## Database and recovery

Choose a new path or an existing Site Lens database. Keep output paths separate from the database and its `-wal` and `-shm` files. This applies even with `--read-only` or a symbolic link. The CLI checks
the file before it writes. Two crawls can share a local database.
If a writer stays busy, wait for it to finish and try again.
Project lists, crawl lists and status checks open the file read-only.

Press Ctrl-C once and wait for the resume command. SIGTERM also asks
for a pause. Resume with the original settings, even after a move to `www`. If the URL comparison version changed, start a new crawl. After a power failure, check `crawl status` and follow
the [recovery steps](crawl-resume.md).

New databases and their SQLite side files use mode 0600. New database
folders use 0700. Existing permissions stay as they are. If other users
may read the files, the command lists them once on standard error.
Review who needs access before using the printed chmod command.
