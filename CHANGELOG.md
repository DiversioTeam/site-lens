# Changelog

## Unreleased

### Crawl and report corrections

- Crawls can share a database. List and status commands open it read-only.
- Interrupting a crawl saves progress. Long waits defer one site at a time.
- Check sitemap warnings and page errors in the crawl results.
- Project and analytics commands check flags, dates and counts before writing.

- Rule version 18 warns about indexable pages with no visible source text.
- Version 19 checks JSON-LD context and shape. It adds warnings for canonical loops, broken preferred addresses and invalid alternate language tags.
- Version 20 separates failed redirects from working ones and counts links to other ports as external.
- Version 21 uses `url-v6` to compare paths. Only the document head sets the base for links.

- With `--revision`, an HTTP response counts as evidence for `check`, even
  if the crawl saved no HTML. Other empty crawls still exit 1.
- Seed redirects share crawl limits. Check absolute addresses before moving
  to www. A refused robots file leaves other crawlers’ access unknown.
- Audits respect configured limits, name the run and explain missing scores.
  Reports separate broken key pages from other failed requests.

### The first run

- `site-lens audit example.org` is one command for a first audit: it crawls,
  writes the reports and prints the three findings to look at first.
- `example.org` that forwards to `www.example.org` is crawled there. A seed
  that forwards to any other host stops with the command to use.
- A `robots.txt` that redirects to another public host is followed, and a
  4xx answer means that there are no rules, as RFC 9309 asks. Files over
  512 KiB or with letters in another encoding are read as far as possible.
- By default a crawl that saved no page exits with code 1 and says why and what to do.
  It used to exit with 0 and "No deterministic issues found". Reports of
  such a run are refused.
- Progress and `crawl status` show one set of numbers: read of limit, saved,
  waiting.

### Findings and reports

- Rule version 17 checks referenced names and compares unnamed links by destination.

- A link with an accessible name is not reported for its missing text, and
  a link without one is reported once (rules version 15).
- P0 is for errors and broken key pages alone, and reports say what P0, P1
  and P2 mean.
- `compare` begins with pages and issues before and after.
- Unknown values of `--severity`, `--category`, `--issue` and `--rule` are
  errors that name the valid ones.
- The README has a complete CI check for a page that loses its title.

### Reading pages as a browser does

Crawl again to use these. Saved crawls keep their findings (rules version
16, URL comparison `url-v4`).

- Text in `windows-1252`, `Shift_JIS` and other encodings is read right, from
  the HTTP header, the byte order mark or the page.
- Links with spaces, image maps, links that depend on `<base>` and hidden or
  template content are read as the HTML standard says. `/~me` and `/%7Eme`
  are one address.
- A page that answers 429 is asked again and reported as deferred. It is no
  broken link. A `Crawl-delay` no longer uses up the time for the request.
- A page reached by a redirect is not read twice, and one busy host no
  longer ends the crawl of the others.
- Text sitemaps are accepted. Wrong locations in a sitemap are reported.
- New checks: buttons without a name, form fields without a label, pictures
  that only have `srcset`. The accessibility score says that it covers
  static checks and proves no conformance.
- Queries on large crawls load only what they show.

## 0.3.0 · 2026-12-19

First public open-source release under the MIT license.

### Highlights

- Added root MIT `LICENSE`, GitHub issue/PR templates, pinned workflow security checks (`pinact` and `zizmor`), and a multi-platform Homebrew tap formula generator (`scripts/write-homebrew-formula.sh`).
- Fixed per-command `--help` / `-h` rendering across all 16 CLI commands so every command prints clean usage text with exit code `0`.
- Prevented mid-word wrapping on severity pills, column headers, and compact metadata columns in offline HTML reports (`stakeholder.html` and `technical.html`).
- Overhauled `README.md` and `docs/architecture/overview.md` with light/dark vector diagrams and real high-DPI offline report screenshots, and removed unused design mockup assets from the repository.

## 0.2.0 · 2026-12-12

Site Lens now connects a crawl to the evidence behind a release decision.
Trace how a reader reaches a page, check what an AI answer cites and verify
a repair against a saved baseline. The core CLI works without an account or
an external runtime.

### Audit and retest

- Run `site-lens demo` to crawl a two-page example and verify two repairs
  offline. Extracted binary packages include their own quickstart.
- The rule catalogue now includes checks for unexpanded template variables
  and outdated years in titles.
- Database paths now preserve literal question marks, percent signs and
  fragments on both writes and read-only replays.
- Accessibility reviews sum all initial scan findings deterministically.
- Preview reviews can check a declared public canonical origin and
  project absolute links onto saved local pages without fetching public
  URLs. Observed and projected paths are reported separately.
- Robots and guide checks flag HTML fallback documents. Comparisons
  require positive text evidence to confirm a missing guide was repaired.
- Field data imports accept archived PageSpeed Insights responses with
  explicit devices and collection dates.
- Crawl attempts preserve redirect hops, retries and final destinations.
  Request budgets and robots policy also cover sitemap and auxiliary files.
- Stored and replayed findings share evaluation logic. Coverage-aware
  comparisons distinguish confirmed repairs from missing observations.
- Reports expose indexing and snippet controls, owner intent and provider
  simulations separately. Optional training exclusions and missing guides
  no longer reduce health. Incomplete evidence can produce null scores.
- Route inventories, sitemap and feed evidence, and dated analytics
  observations support offline audits. Aggregate exports keep detailed
  evidence local.

### Release decisions and search evidence

- Release contracts provide owner-grouped verdicts with expiring waivers.
  A local passage benchmark tests exact search, BM25 and recorded results.
- Release checks use the same URL identity as the crawler. Missing baselines
  stay incomplete for change-only checks. Direct violations on the new
  build still block a release.
- Numeric evidence checks distinguish a price of 8 from 88 or 8.8, even
  when a phrase repeats within the same passage.
- New crawls store passage evidence. Earlier snapshots can
  supply ranking observations but cannot certify absent passages.
- Regional profiles support paired language comparisons, alternate link
  audits, script-aware text analysis and per-template thresholds.
- Structured data reviews resolve local JSON-LD references and compare
  selected claims to recorded page evidence.
- Saved runs include optional source-to-browser comparisons and versioned
  field, lab and accessibility measurements. The Go binary remains
  independent of Node and browser installations.

### Large sites and ongoing review

- Schema 8 supports deliberate pause and resume, URL family limits,
  conditional HTTP retrieval and opt-in multi-origin workers.
- Link occurrence exports, shortest paths, bottlenecks, proposed-link
  simulations and text overlap reviews operate on saved evidence offline.
  Previously deduplicated link anchors have unknown original positions.

- Four read-only reviews now cover dated claims, search intent, matched
  release outcomes and answer citations. Each supports private HTML,
  Markdown and JSON bundles with SHA-256 receipts.
- The optional local BAML worker produces simulated trials from stored
  retrieval results. A separate offline evaluator checks quoted text
  against captured passages and keeps human judgments independent.

- Versioned profiles check captured routes against owner expectations.
  Repeated runs support a keyboard-accessible release review with
  assignments, expiring exceptions and per-subject retest evidence.
- Local schedules support no-write previews, locking, missed slots and
  retention of verified report packages. Listing exports, experimental
  channel comparisons and quarterly rule reviews are separate inputs.
- Historical conformance checks exercise seven database shapes,
  archived reports, backup restore and a bounded graph calculation.

### Packages and upgrades

The macOS and Linux archives cover arm64 and amd64. Each target includes
dependency notices and has a separate software bill of materials. Verify
the archive against the checksums before installation. Build provenance is
unsigned.

Back up the database before opening it for writes. New URL identities retain
host variants, path separators and query order. Version `url-v3` also
unifies IDNA names and escape casing. A fresh crawl records facts
absent from older snapshots. Automation should handle missing metrics and
incompatible comparisons explicitly. See the
[report contract](docs/reporting-and-longitudinal-tracking.md) and
[rollback procedure](docs/runbooks/release.md#rollback).
