# 002 · Make comparisons honest about missing coverage

## Goal

Distinguish a fixed issue from an untested URL and withhold scores without sufficient evidence.

## Dependencies

[001](001-evaluation-parity.md)

## Scope

- Includes `internal/report`, `internal/adapter`, `cmd/site-lens`.
- Excludes search ranking estimates.

## Checklist

- [x] Persist effective config, normalization version, completion reason, extraction failures and per-URL disposition, including budget, scope, blocked, failed and evaluated.
- [x] Compare only compatible profiles, rule versions and subjects. Allow explicit re-evaluation of both snapshots. Compute finding deltas by stable subject, rule and target, even at equal counts.
- [x] Require an observed passing retest before marking a fix. Separate withdrawn, moved, still failing and unobserved. Preserve totals before limiting examples.
- [x] Use eligible denominators by check and scope. Remove informational policy choices from scores. Return null with a reason when coverage is insufficient. Version JSON and maintain a v1 reader.

## Tests

- [x] Run `go test -race ./internal/report ./internal/adapter ./cmd/site-lens`.
- [x] Compare the baseline with caps 3 and 1, then a successful full retest. Repeat with an empty run and swapped failing pages.

## Completion Criteria

- [x] The unvisited 404 is unobserved, a retested 200 resolves it and a no-HTML run never earns a perfect score.
