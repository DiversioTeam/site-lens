# 001 · Unify site and page findings

## Goal

Make the same facts, scope and rule version produce identical findings across crawl, query, comparison and replay.

## Dependencies

None

## Scope

- Includes `internal/adapter`, `internal/storage`, `internal/extract`.
- Excludes crawl behavior and new severity policy.

## Checklist

- [x] Turn the [baseline](baseline.md) into Go `httptest` cases covering a site-only finding, a page finding, both and neither.
- [x] Create one pure evaluator accepting page inputs and an optional run-bound site snapshot. Use it from IssueRunner and ReportLoader.
- [x] Persist evaluation metadata even with zero matches. Distinguish an evaluated clean run from a legacy run with absent data. Reject missing run evidence instead of pulling another run's site check.
- [x] Scope replacements by subject type and rule family so a page retest cannot erase site facts. Migrate additively and preserve read-only compatibility.

## Tests

- [x] Run `go test -race ./internal/adapter ./internal/storage ./cmd/site-lens`.
- [x] Reproduce the [baseline](baseline.md), then compare sorted findings by scope, subject, rule, version and evidence on the four new Go fixtures.

## Completion Criteria

- [x] Identical evidence yields identical finding sets and scores. Re-evaluation performs zero writes and zero requests.
