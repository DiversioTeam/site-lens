# 005 · Resolve indexing and snippet controls

## Goal

Show effective product-specific indexing and preview restrictions with exact sources.

## Dependencies

[004](004-response-history.md), [001](001-evaluation-parity.md)

## Scope

- Includes `internal/extract`, `internal/adapter`, `internal/storage`, `pkg/seo`.
- Excludes guarantees of search inclusion.

## Checklist

- [x] Evaluate repeated generic robots meta and terminal X-Robots-Tag lines for noindex, none, nosnippet and max-snippet zero. Preserve named directives as separate input and exclude them from generic decisions.
- [x] Expose header evidence for non-HTML attempts and avoid carrying intermediate redirect controls into the final document.
- [x] Capture all HTML and HTTP canonical declarations, invalid values and passage exclusions with redacted evidence.
- [x] Resolve conflicts per product, including named directives, positive preview limits, data-nosnippet, expiry and blocked retrieval.
- [x] Add independent crawl, index directive and preview states to report and query. Keep unknown separate from pass and date all decisions from the run.

## Tests

- [x] Run `go test -race ./internal/extract ./internal/storage ./internal/adapter ./internal/report`.
- [x] Exercise a PDF noindex, a blocked URL, conflicting named controls, a date boundary, a section-only exclusion and an invalid first canonical.

## Completion Criteria

- [x] The guide in the baseline exposes both header restrictions. A blocked fetch does not produce a made-up indexing verdict.
