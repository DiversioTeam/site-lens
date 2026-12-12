# 009 · Import generative search and citation observations

## Goal

Make search appearances, citations and visits queryable as separate dated observations.

## Dependencies

None

## Scope

- Includes `internal/analytics`, `internal/storage`, `cmd/site-lens`.
- Excludes automatic credential discovery and provider writes.

## Checklist

- [x] Define a versioned, nullable observation schema including source, property, scope, type, grain, filters, period, timezone, completeness, revision and retrieval timestamp.
- [x] Implement file-first adapters for Google total and generativeAi performance, URL Inspection, Bing citation exports and aggregated web analytics. Reject impossible combinations and preserve provider-specific measures.
- [x] Deduplicate snapshots and reconcile replacements. Never add AI subsets to totals or backfill unavailable positions and queries. Store redacted canonical mapping inputs.
- [x] Offer optional, bounded read-only API clients behind interfaces after import parity. Document quota, lag, retention, redaction and retry semantics.

## Tests

- [x] Run `go test -race ./internal/analytics ./internal/storage ./cmd/site-lens`.
- [x] Import overlapping periods, revised rows, an unknown property, absent queries, zero impressions and suppressed data twice, using synthetic files and mocked clients.

## Completion Criteria

- [x] Totals survive round trips without duplication. Missing fields stay missing and comparisons reject incompatible scopes.
