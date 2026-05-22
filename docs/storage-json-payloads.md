# Stored extraction JSON payloads

Site Lens extracts rich page facts, but SQLite stores them as text.

This doc explains the boundary between those two worlds:

```text
HTML extraction facts ──typed Go payloads──▶ JSON text in SQLite ──typed Go payloads──▶ reports/admin/API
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
  └─ hreflang_json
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
    MetaTags    []seo.MetaTag
    OGTags      map[string][]string
    TwitterTags map[string][]string
    JSONLD      []seo.JSONLDRecord
    SchemaOrg   []json.RawMessage
    Analytics   []seo.AnalyticsMarker
    Images      []seo.ImageReference
    Hreflang    []seo.HreflangReference
}
```

Most fields have first-class `seo` types. `SchemaOrg` is intentionally raw JSON
for now because schema.org microdata/RDFa extraction is not implemented yet.
Even then, storage still requires an **array of JSON values** so the column does
not become completely unstructured.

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

## Error shape

Errors include the field name first:

```text
meta_tags_json: decode JSON: json: unknown field "unexpected"
images_json: decode JSON: unexpected EOF
analytics_json: trailing JSON value
```

That is intentional. Reports and CLI workflows should tell engineers which
stored column drifted, not just say "invalid JSON".

## Empty values

Empty SQL strings mean "no payload":

```text
"" ──▶ nil slice/map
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
sqlite3 ./site-lens-diversio.db \
  "select meta_tags_json, images_json from saved_pages where meta_tags_json is not null limit 1;"
```
