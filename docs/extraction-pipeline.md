# Extraction pipeline

The extraction pipeline turns a successful HTML fetch into deterministic facts,
then lets explicit issue rules evaluate those stored facts.

It does **not** call an LLM, write directly to SQLite, or fetch additional URLs.
The extractor answers:

```text
"What did this HTML document say?"
```

The issue-rule engine answers:

```text
"Which versioned deterministic rules matched these saved page facts?"
```

Those facts and issues become the input for reports, duplicate detection, and
future AI/GEO analysis.

## First principle

A crawler fetches bytes. A report needs facts.

So Site Lens keeps these steps separate:

```text
HTTP fetch              HTML extraction           Persistence / scheduling       Issue rules
──────────              ───────────────           ────────────────────────       ───────────
GET page bytes  ───▶    parse HTML        ───▶    save page metadata      ───▶   evaluate facts
classify attempt        collect metadata          save link edges                 produce issues
record attempt row      collect text signals      schedule internal links         store by version
                        collect links
```

Why separate them:

- Fetching can fail for network/HTTP reasons.
- Extraction can fail or produce partial facts for malformed HTML.
- Storage should persist facts, not parse HTML.
- Issue rules should read stored facts, not re-fetch pages.

## Package boundaries

The dependency shape is intentional:

```text
cmd/site-lens
   │
   ├── internal/crawl       defines PageExtractor interface
   ├── internal/extract     implements HTMLExtractor
   ├── internal/storage     owns SQLite tables
   └── internal/adapter     maps crawl records to storage records

internal/crawl  ─X─▶ internal/extract
internal/crawl  ─X─▶ internal/storage
```

`internal/crawl` must stay reusable and storage-agnostic. The CLI wires the real
extractor into the orchestrator:

```go
extractor := extract.NewHTMLExtractor()
orch := crawl.NewOrchestrator(crawl.OrchestratorConfig{
    Scheduler: sched,
    Fetcher:   fetcher,
    Extractor: extractor,
    Store:     adapter.NewCrawlStore(db),
})
```

Tests can pass a fake extractor without importing `internal/extract` into crawl
tests.

## Flow after a successful HTML fetch

```text
orchestrator receives FetchResult
        │
        ├─ record url_attempts row
        │
        ├─ result.IsHTML()?
        │      │
        │      └─ no  → attempt only
        │
        └─ yes
              │
              ▼
        PageExtractor.Extract(pageURL, body)
              │
              ▼
        seo.PageExtraction
              │
              ├─ SavePage(PageRecord)
              │      └─ saved_pages row, unique by (run_id, normalized_url)
              │
              ├─ SaveLinks([]LinkRecord)
              │      └─ links rows, deduped by source + target + placement
              │
              └─ Scheduler.AddDiscovered(...)
                     └─ internal links may enter the frontier
```

The attempt is recorded before extraction. That keeps the crawl history truthful
even if extraction returns partial facts.

## What is extracted now

| Fact group | Examples | Stored on |
|---|---|---|
| Basic metadata | title, meta description, h1, h2, h3 | `saved_pages` |
| URL metadata | canonical URL, robots meta | `saved_pages` |
| Document metadata | lang, charset, viewport | `saved_pages` |
| Social metadata | Open Graph and Twitter tags | JSON fields on `saved_pages` |
| Structured data | JSON-LD script payloads and validity | `json_ld_json` |
| Analytics markers | GA4, Universal Analytics, GTM IDs | `analytics_json` |
| Images | resolved image URL, alt, title | `images_json` |
| Hreflang | language + resolved alternate URL | `hreflang_json` |
| Text signals | word count, SHA-256 text hash, main text | `saved_pages` |
| Links | URL, anchor text, target domain, placement | `links` |

## Typed JSON storage validation

See `docs/storage-json-payloads.md` for the full first-principles guide,
add-a-column checklist, and verification commands.

Some extraction facts are naturally nested:

```text
meta tags
Open Graph / Twitter tags
JSON-LD records
analytics markers
images
hreflang alternates
```

SQLite stores those fields as JSON text on `saved_pages`, but Go code should not
have to guess JSON shapes. The storage layer now validates those columns when
pages are loaded:

```text
saved_pages JSON text ──▶ storage.ExtractionPayloads() ──▶ typed Go payloads
```

The checked columns are:

```text
meta_tags_json
og_tags_json
twitter_tags_json
json_ld_json
schema_org_json   # validated as an array of raw JSON until microdata/RDFa gets a first-class type
analytics_json
images_json
hreflang_json
```

Why use the Go standard library here:

- `encoding/json` already decodes directly into our typed structs and maps.
- `Decoder.DisallowUnknownFields()` catches unexpected struct fields before they
  drift into reports.
- SQLite keeps the storage format simple as `TEXT`; Go owns the type boundary.
- Avoiding a JSON abstraction dependency keeps this early storage layer easier
  to debug.

`InsertPages` validates these fields before writing new rows, and `ListPages`
validates them again when reading existing databases. If a stored page contains
malformed JSON or the wrong shape, callers get a field-specific error instead of
an ambiguous string downstream.

## H2/H3 are arrays

Pages commonly have many section headings:

```html
<h2>Pricing</h2>
<h2>Features</h2>
<h2>FAQ</h2>
```

Storing only one `h2` loses useful duplicate/content signals. Site Lens now
stores `h2` and `h3` as JSON arrays while keeping the existing column names:

```json
["Pricing", "Features", "FAQ"]
```

The storage read path also accepts old single-text values and returns them as a
one-item array. That lets early development databases keep loading cleanly.

## Issue rules

Deterministic issue rules run over saved page facts, not raw HTML. The first
rule engine lives in `internal/extract` and produces versioned
`seo.DetectedIssue` records. See `docs/extraction-issue-rules.md` for the
full first-principles guide, add-a-rule checklist, and storage workflow.

Eligibility is explicit:

```text
successful 2xx saved page + HTML content type + stored extraction facts
```

That means failed attempts, robots-denied URLs, and non-HTML attempts are not
fed through metadata/content rules.

Initial rules:

| Code | When it fires |
|---|---|
| `missing_title` | HTML page has no extracted title. |
| `missing_meta_description` | HTML page has no meta description. |
| `missing_h1` | HTML page has no extracted H1. |
| `noindex_robots_meta` | robots meta contains `noindex` or `none`. |
| `canonical_missing` | canonical URL is empty. |
| `canonical_invalid` | canonical URL is present but not an absolute HTTP(S) URL. |
| `thin_content` | text extraction produced a signal and word count is below the configured threshold. |
| `duplicate_title` | normalized non-empty title appears on multiple eligible pages in the run. |
| `duplicate_meta_description` | normalized non-empty meta description appears on multiple eligible pages in the run. |

Thin-content rules deliberately require a text signal (`word_count > 0` or a
text hash). If main-text extraction returns no usable text, downstream logic does
not assume the page is thin; future rules can distinguish "empty page" from
"text extraction unavailable" once richer extraction status is stored.

`issues.rule_version` records the rule set version (currently
`extraction-issues-v1`) so future report comparisons can explain why a finding
changed. `adapter.IssueRunner` replaces all issues for a run/rule-version when
the same deterministic rule set is re-run. The CLI refreshes these rules after a
successful crawl and exposes reruns with `site-lens crawl issues --run <id>`.

## Main text and truncation

Main text is meant to be useful but bounded:

```text
visible body text ─▶ cleaned whitespace ─▶ word_count
                                      ├─▶ text_hash
                                      └─▶ main_text, capped at 200 KB
```

Important details:

- `word_count` and `text_hash` use the full extracted text.
- `main_text` may be truncated for storage safety.
- `main_text_truncated=true` tells downstream code not to assume the text is
  complete.
- Script, style, SVG, template, head, and noscript text are ignored.

## Link extraction and scheduling

Links are first extracted as page-local facts, then the orchestrator decides how
to store and schedule them.

```text
<a href="/about">About</a>
        │
        ▼
resolve against page/base URL
        │
        ▼
https://example.com/about
        │
        ├─ save edge in links
        └─ if internal and within depth cap, schedule for crawling
```

Only `http` and `https` links are crawl candidates. These are ignored for crawl
frontier purposes:

```text
mailto:hello@example.com
javascript:void(0)
#section
```

### Internal vs external

The extractor classifies links against the source page domain. The orchestrator
then recomputes internal/external from normalized URLs before storage,
scheduling, and saved-page link-count persistence. That second check is
deliberate defense-in-depth: storage and scheduling should not blindly trust an
extractor payload.

### Placement

Placement is intentionally coarse:

| Placement | How it is detected |
|---|---|
| `navigation` | link is inside `<nav>` |
| `footer` | link is inside `<footer>` |
| `image` | link wraps an `<img>` |
| `body` | default |

The `links` table dedupes by:

```text
(run_id, source_url, target_url, placement)
```

So repeated body links to the same target collapse to one edge. If we later need
all occurrences and positions, we should add a separate `link_occurrences`
table instead of weakening this invariant.

## Depth semantics

`MaxDepth` is a crawl-tree distance from seed URLs:

```text
depth 0 = initial/manual/sitemap seed
depth 1 = link found on a depth-0 page
depth 2 = link found on a depth-1 page
```

`MaxDepth=0` means **seed URLs only**.

A too-deep link still counts as discovered because the page emitted it, but it is
not scheduled, robots-checked, fetched, or recorded as a URL attempt.

## Base URL handling

HTML can change the resolution point for relative URLs:

```html
<base href="https://cdn.example.com/base/">
<a href="next">Next</a>
```

The extracted URL is:

```text
https://cdn.example.com/base/next
```

But internal/external classification still compares against the actual source
page domain, not the `<base>` domain.

## Canonical safety

Canonical URLs are only accepted when they resolve to HTTP(S):

```html
<link rel="canonical" href="/page">              <!-- accepted -->
<link rel="canonical" href="javascript:alert(1)"> <!-- ignored -->
```

This prevents invalid or unsafe schemes from becoming report facts.

## HTML fixtures

Representative HTML fixtures live under `testdata/html/` so extractor and
issue-rule tests stay readable. See `testdata/html/README.md` for the fixture
map and add-a-fixture guidance:

```text
testdata/html/metadata-complete.html   # rich metadata, social tags, JSON-LD, links
testdata/html/missing-title.html       # missing-title issue case
testdata/html/noindex.html             # robots noindex issue case
testdata/html/canonical-invalid.html   # unsafe canonical input case
testdata/html/links-and-base.html      # <base href> URL resolution case
```

Fixture-backed test flow:

```text
named fixture ──▶ HTMLExtractor ──▶ seo.PageExtraction ──▶ issue rules/assertions
```

Why fixtures instead of large inline strings:

- fixture names explain the behavior under test
- test code focuses on assertions, not giant HTML blobs
- future report/admin tests can reuse the same known pages
- malformed/dynamic edge cases can still stay inline when they are tiny

## Verify after changes

Run the focused extraction and crawl checks:

```bash
go test ./internal/extract ./internal/crawl ./internal/storage -count=1
```

Run the full project checks before handoff:

```bash
gofmt -w $(find . -name '*.go' -not -path './.git/*')
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
go mod tidy
git diff --check
```

Check package boundaries:

```bash
rg --glob '*.go' '^\s*(import\s+)?["`]\.\.?' . || true
rg --glob '*.go' '"github.com/DiversioTeam/site-lens/internal/storage"' internal/crawl || true
rg --glob '*.go' '"github.com/DiversioTeam/site-lens/internal/extract"' internal/crawl || true
go list ./... >/dev/null && echo "import graph ok"
```

Smoke-test persisted extraction/link data:

```bash
rm -f /tmp/site-lens-extraction-smoke.db
go run ./cmd/site-lens --db /tmp/site-lens-extraction-smoke.db \
  crawl run --max-urls 1 --depth 1 https://example.com

sqlite3 /tmp/site-lens-extraction-smoke.db \
  "select title, word_count, text_hash != '', length(main_text), internal_links_count, external_links_count from saved_pages limit 1;"

sqlite3 /tmp/site-lens-extraction-smoke.db \
  "select target_url, anchor_text, is_internal, placement from links limit 3;"

sqlite3 /tmp/site-lens-extraction-smoke.db \
  "select issue_code, severity, category, rule_version from issues order by id limit 5;"
```

Refresh deterministic issues for an existing run:

```bash
site-lens --db /tmp/site-lens-extraction-smoke.db crawl issues --run 1
```

## Where to look

| File | Purpose |
|---|---|
| `internal/extract/extractor.go` | HTML parsing and deterministic extraction. |
| `internal/extract/issues.go` | Versioned deterministic issue rules over saved page facts. |
| `testdata/html/` | Reusable HTML fixtures for extractor and issue-rule tests. |
| `docs/extraction-issue-rules.md` | Visual guide to issue-rule eligibility, storage, and extension steps. |
| `pkg/seo/types.go` | Shared typed extraction and issue payloads. |
| `internal/crawl/orchestrator.go` | Calls extractor, saves pages/links, schedules discovered URLs. |
| `internal/storage/page.go` | Persists saved-page metadata and content signals. |
| `internal/storage/extraction_json.go` | Decodes and validates rich saved-page JSON fields into typed payloads. |
| `docs/storage-json-payloads.md` | Visual guide to stored JSON payload validation and extension steps. |
| `internal/storage/link.go` | Persists deduped source→target link edges. |
| `internal/adapter/crawl_store.go` | Maps crawl records to storage records while preserving package boundaries. |
| `internal/adapter/issue_runner.go` | Maps stored pages into issue-rule inputs and refreshes persisted findings. |
| `docs/crawler-scheduler.md` | Explains discovered/scheduled/pending metrics and depth gates. |
