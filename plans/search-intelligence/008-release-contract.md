# 008 · Turn regressions into actionable release decisions

## Goal

Give release teams a reproducible verdict, owner and retest for each new regression.

## Dependencies

[002](002-coverage-and-diffs.md), [006](006-provider-intent.md), [007](007-discovery-and-canonicals.md)

## Scope

- Includes `cmd/site-lens`, `internal/config`, `internal/report`.
- Excludes publishing statuses or changing a website.

## Checklist

- [x] Define versioned JSON configuration and schema for page intent, source revision, allowed differences, required coverage and waivers with reason, owner and expiry. Validate unknown fields and invalid CLI flags.
- [x] Wire the existing filter DSL, report effective settings and compare preview against production using explicit host mapping. Keep expected preview noindex distinct from an accidentally excluded public page.
- [x] Provide machine output and documented exit outcomes for pass, regression, incomplete and execution failure. Propagate orchestrator, storage, issue and report errors.
- [x] Group by likely shared template, show unique affected routes, eligible denominator, evidence, owner, suggested action and a bounded retest command. Limit examples without losing a full export.

## Tests

- [x] Run `go test -race ./cmd/site-lens ./internal/config ./internal/report ./pkg/filter`.
- [x] Run black-box cases for clean, excluded critical URL, expected preview, expired waiver, insufficient coverage and failed storage. Validate JSON fixtures and exit codes.

## Completion Criteria

- [x] All verdicts are distinguishable without parsing human text. An unknown critical URL never passes silently.
