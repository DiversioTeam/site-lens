# 018 · Connect fixes to observed outcomes

## Goal

Measure changes in search exposure, citations and qualified visits without inventing attribution.

## Dependencies

[008](008-release-contract.md), [009](009-search-imports.md)

## Scope

- Includes `internal/analytics`, `internal/report`, `internal/adapter`.
- Excludes guarantees of causality.

## Checklist

- [x] Join dated release annotations, route cohorts, verified bot log aggregates, search observations and qualified outcomes using versioned URL mapping. Preserve unmatched and ambiguous rows.
- [x] Separate crawl permission, delivered status, indexed copy, impressions, mentions, citations, visits and events in reports. Support branded and nonbranded slices only with evidence.
- [x] Implement matched pre/post comparisons with raw counts, rates, confidence intervals, overlap and freshness warnings. Keep total and subset scopes separate.

## Tests

- [x] Run `go test -race ./internal/analytics ./internal/report ./internal/adapter`.
- [x] Test a moved landing page, unknown referrer, user-agent-only log, delayed index observation, suppressed metric and matched cohort with a known effect.

## Completion Criteria

- [x] Every displayed metric has provenance, grain, denominator and period. Missing data cannot appear as a traffic loss.

## Verification record

[Matched outcome review](../../docs/outcomes.md) and the
[local demonstration](../../docs/review-demo.md) preserve raw observations,
provider dimensions and URL moves. A synthetic treatment/control pair
reproduces +4 percentage points of click-through change and +15 points
of qualified session share. One pair produces no confidence interval.
Additional tests verify a five-pair interval, out-of-scope and ambiguous
URLs, suppressed counts, unknown referrers, inspection lag and reporting
day boundaries. These examples establish arithmetic and coverage handling.
They cannot establish attribution.
