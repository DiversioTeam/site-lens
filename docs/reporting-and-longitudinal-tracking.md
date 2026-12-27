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
    ├── manifest.json      # Provenance metadata (run ID, rule version, schema, files, checksums)
    ├── report.json        # Full machine-readable JSON payload
    ├── summary.md         # Concise chat / issue-tracker / agent Markdown digest
    ├── stakeholder.html   # Self-contained executive HTML report (zero external CDN deps)
    └── technical.html     # Self-contained filterable engineering action plan
```

Use a new or empty folder for `report generate --out`. To refresh an
existing package, use the same run and database file. The private
manifest has a checksum of each file and, in `manifest_sha256`, of itself. The tool
replaces a report only if every checksum still matches. The
manifest carries a `run_key` derived from the file identity and run
details. If the key is missing or the database was copied, choose a
new folder. Resuming an audit still checks the saved files for edits.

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

## Reading a v2 report

The JSON provenance identifies `site-lens-report-v2`, `deterministic-v3`, the
rule version and URL normalization version. The database schema version is
independent. The Go JSON reader also accepts v1 reports and unversioned v1
diffs. Existing numeric scores, including zero, retain their original meaning.
When v1 discarded examples above a limit, only its saved sample sizes can be
recovered.

Start with `run.completion_reason`, `coverage.disposition_counts` and
`coverage.dispositions`. They distinguish evaluation, failed requests,
extraction failure, access restrictions, excluded scope, redirects, depth
and exhausted budgets. Legacy runs may lack this evidence. An attempt counts
once per requested URL, using its latest outcome. A followed redirect can
contribute to the 2xx bucket and the redirect count at the same time. A loop,
an invalid redirect or an exceeded redirect limit counts as a broken URL even
when the last response was a 3xx. A deliberate no-follow remains a redirect.
An incomplete response body withholds health scores and cannot resolve a
previous failure, even when the response was HTTP 200. Robots
denials, failed policy retrieval, filtered destinations and budget deferrals
are excluded from broken URLs. So are 401 and 403, which `closed_urls` lists.

`noindex_pages` and `nosnippet_pages` count distinct saved HTML pages with
generic restrictions from meta tags or final response headers. Inspect
`html_with_header_evidence` to distinguish missing historical headers from
observed responses. Non-HTML resources with successful terminal responses are
deduplicated by effective URL and counted separately in `noindex_non_html`,
`nosnippet_non_html` and `non_html_with_header_evidence`.

In v2 the existing `ai_geo.pages_with_valid_json_ld` count and
`structured_data_coverage_pct` measure **typed JSON-LD**. A parsed document
or graph must contain an explicit nonempty `@type` value. Empty JSON objects
do not count. Invalid JSON syntax remains a separate control. These checks
cannot establish rich result eligibility or citation likelihood.

## What to fix first

P0 · Fix first. These are errors or broken key pages. Key pages are the starting page and pages given a positive priority in the inventory. P1 · Plan a fix for warnings and other broken pages. P2 · Review these notes when useful.
The owner report shows only the words on the badges. The JSON and
technical report retain priority codes. A search exclusion on the starting
page or most pages moves to “Fix first” in the owner report.

## Deterministic health scores

All five scores are nullable. An empty HTML sample, interrupted crawl,
untested budget remainder, extraction failure, inaccessible robots policy
or partial, unknown or mixed rule evaluation can withhold scores. Read
`health.unavailable_reason` before interpreting them. The chart leaves gaps.
For a completed run with pages and a known full set of checks,
`sample_health` applies the same weights to the observations even when
coverage is incomplete. Only `health` feeds comparisons and trends. A measured zero is still a score.

For version 26 checks, `coverage.distinct_pages` counts each exact body
once and leaves out forwarding pages. If the full text hash is missing,
the address identifies the page. `saved_html_pages` still counts saved
addresses. Only distinct content pages enter the word count median.
A run of forwarding pages alone has no score or median.

A finding counts once per check and body. The highest severity applies.
The examples retain address evidence. An example marked `same_page`
shares its body with an earlier example for that check. The request
shows one example per page. In crawler access counts, one allowed address
makes the page accessible. The starting address is checked separately. A search check uses only addresses
open to search. The report names a field such as titles only when that
field further limits the sample. A forwarding warning shows a count alone.

The current model (`deterministic-v3`) starts each part at 100. For each penalty,
including broken addresses, multiply by (1 − penalty / 100). Round
only the final part. Five warnings on every page give 37. The report
names up to two causes under each score. Errors and warnings come
before hints. Within each group, the largest loss comes first. The overall list
shares out the points each part lost among its findings. The comparison and
trend builders rescore each saved run with this model.

Error, warning and informational control weights are 35, 18 and 7. The
penalty uses the share of distinct content pages that a check affects. One
faulty form on a site with 20 pages takes a twentieth of the weight. The
tables count differently: `issue_groups[].scope` and `eligible_count` name
the pages a check can apply to, such as pages with forms.
A site-level search restriction applies to one site regardless of crawl
size. Training restrictions, snippet preferences and absent optional
`llms.txt` files are informational and score-neutral. Broken URL penalties
use unique observed requests. Overall health combines SEO (35%), technical
(25%), accessibility (20%) and AI/GEO (20%).

## Comparing runs

`report generate` uses the previous completed run for the same site by
default. Specify `--compare <id>` to choose the baseline. To evaluate both
runs using the current rules without changing stored issues, use

```bash
site-lens compare --base 1 --target 2 --format json --read-only --re-eval
```

- You can compare an audit with a crawl of the same site. If only one
  looked for sitemaps in robots.txt, `discovery_note` explains the difference.
  A final slash on the starting address makes no difference to the settings
  check. Page addresses keep their original meaning.
- Check `incompatible_reason` first. Different sites, URL identity versions,
  effective crawl profiles or rule versions preclude a comparison. Sampling
  limits, concurrency, timing and retry settings may vary. Re-evaluating
  cannot reconstruct evidence absent from the original crawl.
- `comparable_pages` counts shared HTML pages. Score changes are null when
  either score is unavailable, no HTML page overlaps or a baseline URL was
  not retested. A skipped extra address for the same tested body can
  still allow a score comparison. A change in the alias warning count
  with incomplete address coverage withholds the search score change.
  Check the original addresses before claiming a repair.
  `score_unavailable_reason` explains the gap. Count deltas
  describe changes in sample size and findings, not verified fixes.
- A formerly broken URL needs a direct, successful 2xx retest to enter
  `fixed_broken_urls`. A successful redirect to a new destination is a move.
  A 410 or explicit withdrawal is reported separately. A URL that was
  skipped, blocked or outside a smaller budget remains unobserved.
  `removed_urls` requires positive removal evidence such as 404 or 410.
  `url_counts` retains totals before each example list is limited to 50.
- `finding_changes` compares scope, subject URL, rule and target. One
  grouped source-link finding can describe several failed destinations.
  The new and fixed targets remain visible even if the rule count stays
  unchanged. `finding_counts` separates introduced, first seen, still
  failing, fixed, moved, withdrawn and unobserved cases.
- `trend[]` keeps chronological snapshots. A new series begins when
  `break_reason` signals an incompatible run. Imported analytics snapshots
  remain separate from these deterministic measurements.

## Reading discovery and provider evidence

Start with `discovery.inventory_counts` for the routes in the owner's
[versioned inventory](route-inventory.md). `discovery.counts` includes
the wider set of manifest and canonical observations. A small crawl can
verify every owner route while leaving hundreds of sitemap entries
unobserved. The technical report filters the displayed route sample by
status, owner inventory, family or URL. Reports share a limit of 200 unread address examples across routes and coverage. `coverage.unread_omitted` counts other unread addresses. Totals include them. Use the original database for the full list.

`indexing` separates actual fetch outcome from known indexing and preview
controls. Each URL has a dated generic view and named product decisions.
`provider_policy` is the [saved policy matrix](provider-policy.md), including
registry version, current decisions, optional previews and owner inputs.
Replay reads the original snapshot. It never substitutes a new registry or
queries provider accounts. Legacy databases without these facts continue to
load. Use a new crawl for missing observations.

The eight evidence views are mutually exclusive. Each accepts `--url-contains`
and `--limit`. A missing provider snapshot or absent discovery input with
no canonical observations is reported explicitly.

```sh
site-lens query --run 1 --inventory --format json --read-only
site-lens query --run 1 --policy --format markdown --read-only
site-lens query --run 1 --indexing --format json --read-only
site-lens query --run 1 --locales --format json --read-only
site-lens query --run 1 --entities --format markdown --read-only
site-lens query --run 1 --graph --format markdown --read-only
site-lens query --run 1 --overlap --format json --read-only
# Requires a run that selected browser pages.
site-lens query --run 1 --render --format json --read-only
```

The [regional comparison](locales.md) pairs HTTP requests with different
language preferences without calculating score changes. Read the
[entity review](entities.md) alongside the original passages. A missing
witness is inconclusive. [Browser differences](rendering.md) use the same
page extractor on a separate DOM snapshot. Keep incomplete observations
apart from unchanged pages. The [experience summary](experience.md)
reports field, lab, automated and manual results independently.

For real search and citation data, use the separate
[observation commands](analytics-and-agent-integration.md#4-search-visibility-observations).
Provider metrics never feed the deterministic crawl score.


## Link and content reviews

The [navigation graph](graph.md) walks real links from the effective
starting document. Secondary seeds do not receive a synthetic path. Use
`--graph --to` for one shortest path and `--graph --simulate-links` for
a separate offline scenario. The [content overlap review](overlap.md)
compares eligible text within relevant cohorts. Neither changes the
health score. The [link stream](link-export.md) avoids materializing
the detailed report. Private outputs may include URLs and page text.

A [paused crawl](crawl-resume.md) reports incomplete coverage and can be
read offline before it resumes. For [conditional crawls](conditional-crawls.md)
the logical status describes the representation. Inspect the hop trace for
the wire response, the source run and any inherited header evidence.
`provenance.schema_version` identifies the schema supported by the
report generator. It does not establish which optional observations were
captured in an older database.

Status queries select the latest attempt for each URL. Stored issue queries
keep the original issue order. SQLite counts all matches before applying
the limit. Neither view needs to load unrelated pages. Use --re-eval to
check saved facts again. A run with no record of evaluation still needs
that check. Reports summarize older runs one at a time.

## Share the findings

Open `stakeholder.html` to see what visitors may experience and what to
ask the site team. Each finding counts only pages that the check applies to.
Each row includes one escaped element example of up to 120 characters
when the saved page has one. The page follows the reader’s color preference
and prints on a light background. The demo counts these grouped rows.
When fewer than half the pages have word counts, `median_word_count`
is null. The report gives the number of uncounted pages instead.

The terminal and first request use the same list. At equal priority,
issues on fewer than one page in five come later, except for search
exclusions. Missing image descriptions rank alongside unnamed links and fields.
For mixed findings, warning pages determine the order and appear first
in examples. A single row names the missing parts of shared links.
A missing title, description or picture counts toward one penalty with
weight 7. The optional card setting alone has no effect.
`coverage.incomplete_preview_pages` counts each affected page once.

In `report.json`, `run.attempted` counts all finished attempts. Subtract
`run.failed_attempts` to get `run.read`. A successful address can serve a file
or lead to a page already saved. `run.saved_pages` counts saved HTML pages.
`run.waiting` counts addresses still queued. `run.left_out` counts
addresses dropped because a request limit was reached.
For a breakdown of `run.failed_attempts`, use `run.not_allowed` for addresses
blocked by robots.txt and `run.failed` for the failures. `run.refused_attempts` counts
attempts that the site asked to repeat later, and `run.read_later` the addresses
still waiting for that. The owner report lists them apart from failures. `run.elsewhere` counts addresses that forward to another site. `run.closed` counts addresses that answered 401 or 403, and `closed_urls` lists them. `run.old_http_links` and `run.old_http_sitemap_entries` count the addresses that an HTTPS site still names with `http://`. The
crawl did not open them, so `run.failed` leaves them out. `run.limited` does the
same for addresses that a limit on bytes, requests or time cut short.

The comparison counts a finding once per page. While one address of a page still
fails, the finding is still open, even if a copy was repaired. An empty title or two
preferred addresses do not repair a missing one, and neither does an address that
redirects, fails or points in a circle. If the address that a page
prefers was not read this time or is closed to search, that finding is
`unobserved`. The same holds for a new image description that is template text.

For audits, `coverage.outside_seed_path` counts saved pages outside the
starting path. When present, `ai_geo.paused_access` describes access
at the pause. It does not replace the final site checks.
`issue_groups[].template_element` and `template_pages` describe a shared
element. `info_pages` counts hints about headings, link names or short text in the group.
`health.causes` and `sample_health.causes` list the main reasons for
each score. Comparisons record `score_model`.

Open an affected address in the technical report to see up to three
short examples under each finding. These also appear in
`issue_groups[].examples[].elements` and `crawl issues`. Older captures
may have counts alone. Examples omit input values and mask known secret
address fields. Each new example shows the name or says “no name”. Review examples before sharing. Site policies and failed requests are separate.
Navigation counts require a followed link and an observed path.
Open `technical.html` for the check names, steps to reproduce, counts
of eligible pages, access rules and trends. Both files contain private
addresses. Review them before sharing.
