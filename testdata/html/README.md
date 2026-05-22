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

## Why canonical-invalid becomes canonical_missing

The extractor refuses to persist unsafe canonical URLs:

```html
<link rel="canonical" href="javascript:alert(1)">
```

So the stored fact becomes:

```text
canonical_url = ""
```

That means issue rules see this fixture as:

```text
canonical_missing
```

not `canonical_invalid`. The `canonical_invalid` rule is reserved for invalid
canonical facts that already exist in the rule input, for example from legacy or
future non-extractor data sources.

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
