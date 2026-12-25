# HTML fixtures

These files are small, named HTML pages used by extractor and issue-rule tests.

They exist so tests can read like this:

```text
load known page ──▶ extract deterministic facts ──▶ assert expected fields/rules
```

instead of hiding the behavior inside huge inline HTML strings.

## First principle

A fixture should answer one clear question:

```text
"What should Site Lens learn from this page?"
```

That makes failures easier to debug:

```text
test fails
  │
  ├─ fixture changed?        inspect testdata/html/<name>.html
  ├─ extraction changed?     inspect internal/extract/extractor.go
  └─ rule changed?           inspect internal/extract/issues.go
```

## Fixture map

| Fixture | Main purpose | Used by |
|---|---|---|
| `metadata-complete.html` | Rich happy-path metadata/content/link extraction. | `TestHTMLExtractor_MetadataAndContentSignals` |
| `missing-title.html` | Valid HTML page with no `<title>`. | missing-title issue tests |
| `noindex.html` | Valid HTML page with `robots` noindex. | noindex issue tests |
| `canonical-invalid.html` | Unsafe `javascript:` canonical. | canonical safety extraction + issue tests |
| `links-and-base.html` | `<base href>` relative link/image/canonical resolution. | base/link extraction tests |

## How invalid canonical evidence works

The fixture contains an unsupported scheme.

```html
<link rel="canonical" href="javascript:alert(1)">
```

The extractor leaves `canonical_url` empty and retains the invalid declaration
in `indexing_json`. This produces one `canonical_invalid` finding.
`canonical_missing` applies when there is no declaration.

## When to add a fixture

Add a fixture when the HTML shape is important to understand:

- metadata combinations
- base URL behavior
- structured data
- link placement
- issue-rule examples that depend on extraction behavior

Keep tiny malformed snippets inline in tests when a full fixture would make the
case harder to read.

## How to use from Go tests

Use the shared helper in `internal/extract/test_helpers_test.go`:

```go
html := readHTMLFixture(t, fixtureMetadataComplete)
got, err := extract.NewHTMLExtractor().Extract(ctx, pageURL, html)
```

The helper resolves paths from its source file, not from the process working
directory, so it works with both:

```bash
go test ./internal/extract -count=1
go test ./... -count=1
```

control-names.html pairs unnamed controls with named controls and includes images that use only srcset.
