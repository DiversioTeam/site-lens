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

## How this doc fits with the other extraction docs

Think of the three docs in this area as one mini-guide:

```text
1. docs/extraction-pipeline.md
   -> end-to-end flow: fetch -> extract -> store -> issue rules

2. docs/extraction-issue-rules.md
   -> which deterministic findings exist and why

3. docs/storage-json-payloads.md
   -> how rich extracted payloads cross the SQLite boundary safely
```

If you are new to this code, read them in that order.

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
| Basic metadata | title, meta description, first H1, H1 count, h2, h3 | `saved_pages` |
| URL metadata | all HTML canonical declarations, generic and named meta directives, passage exclusions | `saved_pages` including `indexing_json` and `meta_tags_json` |
| Document metadata | lang, charset, viewport | `saved_pages` |
| Social metadata | Open Graph and Twitter tags | JSON fields on `saved_pages` |
| Structured data | JSON-LD script payloads and validity | `json_ld_json` |
| Analytics markers | GA4, Universal Analytics, GTM IDs | `analytics_json` |
| Images | resolved image URL, alt, title | `images_json` |
| Hreflang | language + resolved alternate URL | `hreflang_json` |
| Text signals | word count, SHA-256 text hash, main text | `saved_pages` |
| Content-signal payloads | normalized token hash, top terms, top bigrams | `content_signals_json` |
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
content-signal payloads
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
content_signals_json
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

There is one extra practical detail behind the scenes:

```text
new payload column added to code
        ≠
old local SQLite table automatically gains that column
```

So `internal/storage/db.go` now backfills small additive saved-page columns
such as `h1_count` and `content_signals_json` when opening an older local
database. See `docs/storage-json-payloads.md` for the first-principles
explanation.

## H1 count and H2/H3 arrays

H1 is stored in two complementary forms:

```text
h1          -> first non-empty H1 text, for simple page-topic display
h1_count    -> count of all non-empty H1 elements, for multiple_h1 rules
```

Why not infer `h1_count` later from `h1`?

```text
stored h1 = "Pricing"

could mean:
  one <h1>Pricing</h1>
  or
  <h1>Pricing</h1><h1>FAQ</h1>
```

So extraction preserves the count while the HTML is still available. Issue rules
can later run from stored facts only and still detect `multiple_h1`.

Storage flow:

```text
HTML parser sees H1 elements
      │
      ├─ first non-empty text ─▶ PageExtraction.H1 ─▶ saved_pages.h1
      └─ non-empty count      ─▶ PageExtraction.H1Count ─▶ saved_pages.h1_count
                                                        │
                                                        ▼
                                             multiple_h1 issue rule
```

For H2/H3, arrays preserve repeated section headings:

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
full first-principles guide, add-a-rule checklist, rule catalog, remediation
metadata, and storage workflow.

Mental model:

```text
seo.IssueRuleDefinition
  -> control catalog entry: meaning, evidence fields, remediation

seo.DetectedIssue
  -> evidence row: this page failed this control in this run

adapter.IssueRunner
  -> rerun all controls, one control, one page, or one control for one page
```

Eligibility is explicit:

```text
successful 2xx saved page + HTML content type + stored extraction facts
```

That means failed attempts, robots-denied URLs, and non-HTML attempts are not
fed through metadata/content rules.

The main rules (`site-lens crawl rules` lists every one):

| Code | When it fires |
|---|---|
| `missing_title` | HTML page has no extracted title. |
| `title_too_short` | title is present but below the default normalized-length threshold. |
| `title_too_long` | title is present but above the default normalized-length threshold. |
| `missing_meta_description` | HTML page has no meta description. |
| `meta_description_too_short` | meta description is present but below the default normalized-length threshold. |
| `meta_description_too_long` | meta description is present but above the default normalized-length threshold. |
| `missing_h1` | HTML page has no extracted H1. |
| `multiple_h1` | HTML page has more than one non-empty H1 element. |
| `html_lang_missing` | HTML page has no extracted document language. |
| `viewport_missing` | HTML page has no extracted viewport meta tag. |
| `charset_missing` | HTML page has no extracted character encoding fact. |
| `og_title_missing` | stored Open Graph tags do not contain a meaningful `og:title`. |
| `og_description_missing` | stored Open Graph tags do not contain a meaningful `og:description`. |
| `og_image_missing` | stored Open Graph tags do not contain a meaningful `og:image`. |
| `twitter_card_missing` | stored Twitter tags do not contain a meaningful `twitter:card`. |
| `broken_internal_link` | one or more internal links point to a target URL with a known broken exact-target outcome in this run. 401 and 403 are not broken. |
| `internal_link_to_redirect` | one or more internal links point to a target URL that returned 3xx in this run. |
| `empty_anchor_text` | only when the page lacks name checks, one or more non-image internal links have no meaningful stored anchor text. |
| `internal_link_to_noncanonical_url` | one or more internal links point to a saved target URL whose own canonical points elsewhere. |
| `missing_image_alt` | one or more stored image references are known to be missing an alt attribute. |
| `noindex_robots_meta` | robots meta contains `noindex` or `none`. |
| `canonical_missing` | no canonical declaration was found in available evidence. |
| `canonical_invalid` | at least one declaration has an invalid target, syntax or placement. |
| `canonical_conflict` | valid HTML and HTTP declarations collectively identify multiple destinations. |
| `canonical_points_to_different_url` | canonical URL is valid, stays on the same host, and normalizes to a different URL than the saved page URL. |
| `canonical_host_differs` | canonical URL is valid but normalizes to a different host than the saved page URL. |
| `thin_content` | text extraction produced a signal and word count is below the configured threshold. |
| `duplicate_title` | normalized non-empty title appears on multiple eligible pages in the run. |
| `duplicate_meta_description` | normalized non-empty meta description appears on multiple eligible pages in the run. |
| `duplicate_content_normalized` | valid SHA-256 `content_signals_json.normalized_token_hash` appears on multiple eligible pages that have a text signal and meet the duplicate-content word-count floor. |

Thin-content rules deliberately require a text signal (`word_count > 0` or a
text hash). If main-text extraction returns no usable text, downstream logic does
not assume the page is thin; future rules can distinguish "empty page" from
"text extraction unavailable" once richer extraction status is stored.

`issues.rule_version` records the rule set version (see the
[current catalog](extraction-issue-rules.md)) so future report comparisons can explain why a finding
changed.

The deterministic extraction issue refresh now follows this model:

```text
same exact rule_version rerun
  -> replace that exact stored version

new extraction-issues-v* version
  -> replace the whole extraction issue family for that run
```

Why the stronger family behavior exists:

- current CLI/admin/report surfaces want one current deterministic extraction
  issue set per run
- mixing old and current extraction issue versions in the same run would create
  noisy duplicate rows
- the family replace is atomic, so a failed update does not leave the run empty

The CLI refreshes these rules after a successful crawl and exposes reruns with
`site-lens crawl issues --run <id>`.

Useful verification commands:

```bash
site-lens crawl issues --run 1

sqlite3 ~/.site-lens/site-lens.db \
  "select rule_version, count(*) from issues where run_id = 1 group by rule_version order by rule_version;"
```

Those commands make the new model visible:

```text
one current extraction-issues-v* family per run
not a stack of old and new deterministic extraction versions mixed together
```

## Main text and truncation

Main text is meant to be useful but bounded:

```text
visible body text ─▶ cleaned whitespace ─▶ word_count when available
                                      ├─▶ text_hash
                                      └─▶ main_text, capped at 200 KB
```

Important details:

- Site Lens counts words only where spaces reliably separate them.
  For Chinese, Japanese, Thai and other [unsupported languages](locales.md),
  the report says “not counted”. Character tokens can still help compare text.
- When available, `word_count`, `text_hash`, and `content_signals_json.normalized_token_hash`
  use the full extracted text.
- `main_text` may be truncated for storage safety.
- `main_text_truncated=true` tells downstream code not to assume the text is
  complete.
- Script, style, SVG, template, head, and noscript text are ignored.

## Deterministic content signals

Site Lens now stores a small typed payload for deterministic duplicate-content
heuristics, reports, and AI/GEO prompts without re-extracting HTML:

```text
visible text ──▶ lowercase/tokenize ──▶ remove basic stop words ──▶ count terms/bigrams
                                                             └────▶ normalized_token_hash
```

Stored shape:

```text
content_signals_json
  ├─ normalized_token_hash   # SHA-256 of the normalized token stream
  ├─ top_terms               # sorted by count desc, term asc
  └─ top_bigrams             # sorted by count desc, phrase asc
```

The same stored extraction payload boundary also powers metadata/social rules
and image-alt rules:

```text
saved_pages.lang / charset / viewport
  └─▶ IssueRunner maps scalar stored facts into IssuePage
        └─▶ html_lang_missing / charset_missing / viewport_missing

og_tags_json / twitter_tags_json
  └─▶ storage validates typed map payloads
        └─▶ IssueRunner maps typed social facts into IssuePage
              └─▶ og_*_missing / twitter_card_missing

links + url_attempts + target saved_pages.canonical_url
  └─▶ IssueRunner hydrates exact target-state facts into IssuePage.OutboundLinks
        └─▶ broken_internal_link / internal_link_to_redirect / empty_anchor_text / internal_link_to_noncanonical_url

The social presence rules intentionally treat key matching as case-insensitive:

```text
og:title
OG:TITLE
Og:Title
  -> same semantic social key
```

Why this matters:

- current extractor output is normalized to lowercase
- older local DB rows or imported payloads may not be
- deterministic rules should judge meaning, not casing accidents

The Wave-2A link rules also fail closed by design:

- unknown/unattempted internal targets are not called broken
- redirect checks use the first redirect of the final try, retaining the terminal status for broken-link detection
- image-placement links are excluded from `empty_anchor_text`
- noncanonical-link checks compare normalized URLs before deciding the target points elsewhere

images_json
  └─▶ IssueRunner maps []seo.ImageReference into IssuePage.Images
        └─▶ missing_image_alt checks known-missing alt attributes from stored image facts
```

The important first-principles detail is that image rules need two different
facts:

```text
alt text value     -> "Hero", "", ...
alt attribute seen -> yes / no / unknown(legacy payload)
```

Why that extra fact exists:

```text
<img alt="">   -> explicit empty alt, often decorative and valid
<img>          -> alt attribute missing
```

If Site Lens stored only the alt string, both cases would look like `""` on a
rerun. So extraction stores alt-presence at crawl time and rule evaluation uses
that stored fact later without reparsing HTML.

Where it flows next:

```text
HTML body text
  └─▶ extractor builds seo.ContentSignals
        └─▶ adapter writes content_signals_json
              └─▶ storage validates typed JSON on read
                    └─▶ IssueRunner maps ContentSignals into IssuePage
                          └─▶ duplicate_content_normalized groups by hash
```

Why this is separate from `text_hash`:

- `text_hash` is an exact hash of cleaned visible text.
- `normalized_token_hash` is more stable across case, punctuation, and stop-word
  differences.
- top terms / bigrams give future reports and AI prompts reusable topic inputs
  without having to scan `main_text` every time.

In other words:

```text
text_hash               -> exact cleaned text identity
normalized_token_hash   -> normalized topic-token identity
top_terms/top_bigrams   -> quick human/prompt summary
```

The `duplicate_content_normalized` rule groups pages by a valid SHA-256
`normalized_token_hash` in O(n) time. It deliberately skips pages without a text
signal, pages below `DefaultDuplicateContentMinWordCount`, and malformed stored
fingerprints so tiny shared boilerplate or bad payloads do not get reported as
duplicate page content.

The important idea is that duplicate-content analysis is now a stored-facts
operation:

```text
rerun issue rules
  -> read saved_pages
  -> decode content_signals_json
  -> group matching normalized_token_hash values
  -> write issues

no refetch
no HTML parse
no pairwise string similarity sweep
```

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

An old `http://` link to the same host of an `https://` page is stored as
external and as written. The crawl still reads it, at its `https://` address,
unless `crawl_external` is on.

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
<link rel="canonical" href="javascript:alert(1)"> <!-- invalid -->
```

All declarations remain visible as redacted text. Only valid destinations
participate in preferred URL comparisons. HTTP Link fields are evaluated
from the final successful response for HTML and other resources.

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

Use this quick flow when you change extraction, storage wiring, or issue-rule
trigger conditions:

```text
go test                     -> behavior still works
sqlite3 inspection          -> stored facts/rule versions look right
crawl issues rerun          -> deterministic refresh still behaves predictably
```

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

## Evidence in extraction-issues-v13

Repeated generic robots meta tags are combined with generic
`X-Robots-Tag` lines from the terminal successful response. The rule engine
keeps page and site findings separate when a page shares the origin URL.
Named controls and passage exclusions also appear in the separate indexing
view. See [indexing and snippet checks](extraction-issue-rules.md#index-and-preview-restrictions)
for interpretation and replay semantics.

A JSON-LD block's recorded `valid` flag describes JSON syntax. Coverage and
the structure heuristic additionally require a nonempty string type, or
an array containing one, in an explicit document or graph node. Empty objects,
scalars and context-only blocks cannot establish coverage. This check never
fetches remote contexts or validates individual rich-result properties.

## Evidence in extraction-issues-v14

The locale observation records script, text language confidence, direction,
word-count availability and the method used for segmentation. Word-based
reviews skip unsupported segmentation. A named profile controls the request
language and template-specific thresholds are saved with the run. See
[regional audits](locales.md).

HTML extraction also records alternate markup presence. The separate
[entity review](entities.md) can inspect typed claims in the saved JSON-LD
alongside permitted passages. An [optional browser comparison](rendering.md)
runs the extractor again on a bounded DOM snapshot without replacing source
metadata, links or issue evidence.

HTML decoding uses a byte order mark first, then a valid HTTP charset,
then HTML detection. Saved indexing facts include the encoding and its
source. An inferred encoding alone does not count as a declaration.
Crawl again to decode older captures. Link queries keep their order and
repeated keys. Spaces in a query travel as %20.

Template contents stay out of page metadata, links, headings and text.

The crawler follows image map areas. It resolves fragment links against the base URL before skipping jumps within the same page.

Hidden HTML does not count toward visible text, headings or accessibility checks. aria-hidden affects accessibility only. An explicitly referenced label can still supply a name. Use a browser to check visibility set by styles.

When a successful response omits its type, the crawler checks the first
bytes for HTML. A parse error or binary zero after character decoding records
`extraction_failed` on the attempt. The HTTP status stays visible.

Version 24 saves examples for up to 200 distinct internal destinations.
It marks nearby text and leaves out examples of single main headings
and landmarks. An image without alt can use its title for its name.
A label ignores control text. Crawl again to refresh these observations.

Version 25 reads the first HTML title even after the head ends. The
visible outline includes heading roles and levels. Focusable headings and
headings with global ARIA properties keep their meaning when marked
presentational. Open a closed dialog to check its contents separately.
The first recognized role wins. For example, a heading used as a button
leaves the outline. Unknown roles are skipped. Passages and page text both
leave out closed dialogs and titles placed in the body.
Width estimates compose Korean syllables and group joined emoji.
