# Stored extraction JSON payloads

Site Lens extracts rich page facts, but SQLite stores them as text.

This doc explains the boundary between those two worlds:

```text
HTML extraction facts ──typed Go payloads──▶ JSON text in SQLite ──typed Go payloads──▶ reports/admin/API
```

## How this doc fits with the other extraction docs

Think of the three docs in this area as one mini-guide:

```text
1. docs/extraction-pipeline.md
   -> the full fetch -> extract -> store -> issue flow

2. docs/extraction-issue-rules.md
   -> how deterministic findings are produced from stored facts

3. docs/storage-json-payloads.md
   -> how nested extraction payloads stay typed and safe in SQLite
```

Read this doc when you need to answer one of these questions:

```text
Why is this field JSON instead of a flat column?
Why did an old local DB need a small additive backfill?
How do I safely add one more stored payload shape?
```

## First principle

Storage can be simple without making the rest of the app guess.

SQLite is excellent at local, durable storage. But several extracted facts are
naturally nested:

```text
<meta> tags
Open Graph and Twitter maps
JSON-LD records
schema.org records
analytics markers
images
hreflang alternates
content-signal payloads
```

A flat SQLite table stores those as JSON text columns on `saved_pages`:

```text
saved_pages
  ├─ meta_tags_json
  ├─ og_tags_json
  ├─ twitter_tags_json
  ├─ json_ld_json
  ├─ schema_org_json
  ├─ analytics_json
  ├─ images_json
  ├─ hreflang_json
  └─ content_signals_json
```

But every Go caller should see typed data:

```text
saved_pages JSON text ──▶ storage.ExtractionPayloads ──▶ typed fields
```

## Why this exists

Without a typed boundary, JSON drift is easy:

```text
expected: {"og:title":["Home"]}
actual:   {"og:title":"Home"}
```

Both are valid JSON, but only one matches our report shape.

So storage validates both directions:

```text
InsertPages
  └─ validate JSON before writing new rows

ListPages
  └─ validate JSON when loading existing rows
```

That gives us two safety rails:

- new code cannot write malformed/drifted JSON
- older or manually edited databases fail loudly before reports consume bad data

## Why `encoding/json`, not a separate library?

We are not storing arbitrary JSON documents. We are storing known typed payloads.
The Go standard library already gives us the behavior we need:

```go
var payload []seo.MetaTag
decoder := json.NewDecoder(strings.NewReader(raw))
decoder.DisallowUnknownFields()
err := decoder.Decode(&payload)
```

Reasons to keep it standard-library only for now:

- no extra dependency for a small storage boundary
- decodes directly into `seo` structs and typed maps
- `DisallowUnknownFields()` catches unexpected struct fields
- error wrapping can include the exact SQLite column name
- easy for future engineers to debug with plain Go docs

## Typed shapes

`storage.ExtractionPayloads` is the read-side typed bundle:

```go
type ExtractionPayloads struct {
    MetaTags       []seo.MetaTag
    OGTags         map[string][]string
    TwitterTags    map[string][]string
    JSONLD         []seo.JSONLDRecord
    SchemaOrg      []json.RawMessage
    Analytics      []seo.AnalyticsMarker
    Images         []seo.ImageReference
    Hreflang       []seo.HreflangReference
    ContentSignals seo.ContentSignals
}
```

Most fields have first-class `seo` types. `SchemaOrg` is intentionally raw JSON
for now because schema.org microdata/RDFa extraction is not implemented yet.
Even then, storage still requires an **array of JSON values** so the column does
not become completely unstructured.

`Images` now carry one subtle but important accessibility fact in addition to
URL/alt/title:

```text
has_alt = true   -> the HTML had an alt attribute
has_alt = false  -> the HTML image omitted alt
has_alt omitted  -> older/legacy stored payload did not capture this fact
```

Why this exists:

```text
alt = "" by itself is ambiguous
  -> decorative image with explicit alt=""
  -> or image that never had an alt attribute
```

So Site Lens stores both the alt value and whether the attribute was present.
That lets deterministic issue rules stay correct on reruns without reparsing raw
HTML. Older payloads that do not have `has_alt` are treated as unknown and fail
closed instead of being over-reported.

`ContentSignals` is the lightweight deterministic topic/fingerprint bundle for
duplicate-content rules, future reports, and AI/GEO prompts:

```text
content_signals_json
  ├─ normalized_token_hash
  ├─ top_terms      []{text,count}
  └─ top_bigrams    []{text,count}
```

The exact cleaned-text hash still lives in the scalar `saved_pages.text_hash`
column. `content_signals_json` is the normalized/tokenized companion payload.
The deterministic `duplicate_content_normalized` issue rule consumes valid
SHA-256 `normalized_token_hash` values through this typed boundary instead of
reparsing HTML.

## Why older local databases need a small backfill

One subtle SQLite rule matters here:

```text
CREATE TABLE IF NOT EXISTS does not add new columns to an existing table.
```

That means this sequence can happen during development:

```text
Monday   -> local DB created before content_signals_json existed
Tuesday  -> new code expects content_signals_json
```

If Site Lens only ran `InitSQL()`, the Tuesday code would still be talking to a
Monday-shaped `saved_pages` table.

So `internal/storage/db.go` now does this when opening a DB:

```text
Open(db)
  ├─ run InitSQL()                      # fresh installs and idempotent DDL
  ├─ inspect saved_pages columns        # what shape does this older DB actually have?
  └─ add missing additive columns       # current examples: h1_count, content_signals_json
```

Why keep that logic tiny and explicit instead of pretending we already have a
full migration framework:

- the current need is a tiny additive-column backfill list
- the failure mode is confusing runtime SQL errors
- a small explicit helper is easier to trust and debug right now

When a full migration system arrives later, this explanation should still help
future readers understand why this temporary bridge existed.

Although this doc focuses on JSON payloads, the same SQLite rule also applies to
scalar extraction facts. `h1_count` is backfilled alongside
`content_signals_json` because the `multiple_h1` rule needs that stored scalar
fact and old local databases would otherwise not have the column.

You can verify the bridge with SQLite:

```bash
sqlite3 ./site-lens.db "pragma table_info(saved_pages);"
# look for h1_count and content_signals_json
```

The rule of thumb:

```text
new additive saved_pages fact
  ├─ add it to InitSQL for fresh DBs
  ├─ add it to the tiny backfill list for old local DBs
  └─ document why it is safe to add without transforming old rows
```

## How payloads cross the boundary

Write path:

```text
extractor returns typed seo.PageExtraction
      │
      ▼
crawl.PageRecord keeps typed rich fields
      │
      ▼
adapter.CrawlStore marshals each rich field by name
      │
      ▼
storage.InsertPages validates JSON before INSERT
      │
      ▼
saved_pages.*_json TEXT columns
```

Read path:

```text
saved_pages.*_json TEXT columns
      │
      ▼
storage.ListPages validates JSON while loading
      │
      ▼
page.ExtractionPayloads() decodes typed payloads
      │
      ▼
reports / admin / IssueRunner consume stable Go values
```

Why the adapter marshals field-by-field:

- an encoding failure can name the exact payload, such as
  `content_signals_json`
- storage receives ordinary `SavedPage` strings and keeps one validation gate
- callers do not pass around loose JSON maps

## How to use it

When you already have a `storage.SavedPage`:

```go
payloads, err := page.ExtractionPayloads()
if err != nil {
    return err
}

for _, image := range payloads.Images {
    fmt.Println(image.URL, image.Alt)
}
```

To validate without using the decoded payloads:

```go
if err := page.ValidateExtractionJSON(); err != nil {
    return err
}
```

`ListPages` already calls `ValidateExtractionJSON()` before returning pages, so
most callers can trust listed pages to have valid rich payload shapes.

Example: using deterministic content signals without reparsing HTML

```go
pages, err := db.ListPages(runID)
if err != nil {
    return err
}

for _, page := range pages {
    payloads, err := page.ExtractionPayloads()
    if err != nil {
        return err
    }
    fmt.Println(page.NormalizedURL, payloads.ContentSignals.TopTerms)
}
```

That is the main reason this typed boundary exists: issue rules and future
report/admin/AI code can consume stable payloads directly from storage instead
of rebuilding them from raw HTML or loose JSON strings.

Visual example:

```text
extractor sees <img alt="">
  -> ImagesJSON stores {"alt":"","has_alt":true}
  -> missing_image_alt does NOT fire

extractor sees <img>
  -> ImagesJSON stores {"has_alt":false}
  -> missing_image_alt MAY fire

old DB row has no has_alt field
  -> ImageReference.HasAlt = nil
  -> missing_image_alt skips it
```

For example, the duplicate-content rule uses the same read path:

```text
IssueRunner
  └─▶ db.ListPages(run_id)
        └─▶ page.ExtractionPayloads().ContentSignals
              └─▶ extract.IssuePage.ContentSignals
                    └─▶ duplicate_content_normalized
```

## Error shape

Errors include the field name first:

```text
meta_tags_json: this run was saved by a newer version of Site Lens. Update Site Lens to read it: json: unknown field "unexpected"
images_json: decode JSON: unexpected EOF
analytics_json: trailing JSON value
```

That is intentional. Reports and CLI workflows should tell engineers which
stored column drifted, not just say "invalid JSON".

## Empty values

Empty SQL strings mean "no payload":

```text
"" ──▶ zero-value typed payload
```

This keeps optional fields compact in SQLite. Callers should treat nil and empty
slices/maps as equivalent for report purposes.

## Adding a new JSON payload column

Use this checklist:

1. Add a typed payload to `pkg/seo` if the shape is known.
2. Add a `SavedPage` string field for the SQLite JSON column.
3. Add the column to schema/insert/list SQL.
4. Add a named `extractionJSONField...` constant.
5. Decode it in `SavedPage.ExtractionPayloads()`.
6. Add valid, malformed, and wrong-shape tests.
7. Update this doc and `docs/extraction-pipeline.md`.

The flow should remain:

```text
known Go type ──marshal at adapter/storage boundary──▶ SQLite TEXT
SQLite TEXT ──decode+validate at storage boundary──▶ known Go type
```

## Verification commands

Use this quick flow when you add or debug a stored JSON payload:

```text
go test                     -> typed decode/validation still works
sqlite3 pragma              -> table shape matches code expectations
sqlite3 select              -> stored payload shape looks sane by eye
```

Focused storage checks:

```bash
go test ./internal/storage -count=1
```

Full project checks:

```bash
gofmt -w $(find . -name '*.go' -not -path './.git/*')
go test ./... -count=1
go vet ./...
go build ./...
go test -race ./... -count=1
go mod tidy
git diff --check
```

Manual SQLite inspection:

```bash
sqlite3 ./site-lens.db \
  "select meta_tags_json, content_signals_json from saved_pages where meta_tags_json is not null limit 1;"

sqlite3 ./site-lens.db \
  "pragma table_info(saved_pages);"
```

The second command is especially useful when debugging a local database created
before a new JSON payload column existed.

A practical migration-debug loop looks like this:

```bash
# 1. Inspect the table shape before opening it through Site Lens.
sqlite3 ./site-lens.db "pragma table_info(saved_pages);"

# 2. Open the DB through any normal Site Lens command.
# Commands that only read, such as `crawl status`, leave the shape alone.
# `|| true` is only there so the example still works without this site;
# the point is to force the Open() + migrate() path to run.
go run ./cmd/site-lens --db ./site-lens.db analytics summary --site example.com || true

# 3. Inspect the shape again.
sqlite3 ./site-lens.db "pragma table_info(saved_pages);"
```

The goal is simple:

```text
old local DB file
   -> open through current code
   -> missing additive column now exists
```

## Indexing and discovery evidence in schema 5

The optional `saved_pages.indexing_json` stores `seo.HTMLIndexing`
with declared HTML canonical targets, parse errors and excluded passage
positions. The value can be absent for earlier runs. Header declarations
remain on the relevant response hop in `attempt_history`. The adapter
combines terminal-hop and HTML evidence using the run timestamp.

`run_discovery` records one versioned `seo.Discovery` document in the
same transaction as the run. Memberships point to the manifest list by
zero-based index. `provider_policies` freezes the policy registry and
decisions at the end of a crawl. `observation_sets` stores separate
measurements keyed by site, series, observation window and revision.
Replaying crawl evidence never modifies any of these records.

## Passage storage in schema 6

`page_passages` stores a bounded, ordered `seo.PassageSet` keyed by saved
page ID. The page insert and its passage insert commit together.
Excluded passages omit searchable text and links. `hidden` marks text that
styles hide, and `struck` a passage with a crossed-out number. The benchmark checks
order and SHA-256 hashes before indexing. Earlier runs have unknown
passage coverage. Re-crawl to collect the missing evidence. See the
[retrieval guide](retrieval.md).

## Browser observations and experience evidence in schema 7

`render_observations` stores one immutable versioned measurement for each
selected run and final saved URL. Source and DOM fingerprints, counts,
version pins, limited diagnostics and an optional reduced accessibility
scan are validated on write and read. An unknown outcome can have source
facts alone. The executable path and raw browser output stay out of
SQLite. See [browser comparison](rendering.md).

`experience_evidence` stores versioned local imports by run and SHA-256
digest. Identical imports are idempotent. The [experience guide](experience.md)
documents scope, dates, methods and expected sample fields. Both new tables
are optional on older read-only databases. Language hints and alternate
markup coverage use optional fields in the HTML indexing payload.


## Durable crawl evidence in schema 8

`crawl_checkpoints` stores the [paused frontier](crawl-resume.md) and
a digest that also binds the run counters, configuration and partial
coverage. The comparison on resume uses the original payload bytes.
The obsolete inline run checkpoint field stays unused.
`link_occurrences` records the ordinal and label of each captured HTTP
anchor under its existing link edge. Older edges retain unknown ordinals.
The optional `page_validators` table binds a private strong ETag to a
successful representation and its typed extraction. The HTTP trace keeps
the [revalidation source](conditional-crawls.md) and actual status.

The optional `site_ai_document_checks` row belongs to a single
`site_ai_checks` record. Both are written in one transaction. It stores
an HTML marker for robots and a bounded body classification for the
optional guide. No response body is retained. Historical checks lacking
the companion table or row have unknown document types.

A short HTML refresh saves its resolved destination in
`content_signals_json.refresh_url`. New pages also record
`accessibility_json.has_navigation`, `accessibility_json.hidden_targets` (where
hidden links without a name lead) and `content_signals_json.unfilled` (template
text outside of the parts that a script fills).
An absent flag means the check was unavailable. A fresh crawl collects
these facts. Reading a report leaves the stored rows untouched.

New pages store controls in accessibility_json. Counts cover buttons, unnamed buttons, fields and unlabelled fields. Absence means the page was not checked. No input values are stored by these checks.
