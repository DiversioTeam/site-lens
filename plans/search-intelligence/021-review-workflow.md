# 021 · Share evidence across CLI and local review

## Goal

Let a reviewer explain a regression, assign it and confirm a fix without duplicating analysis logic.

## Dependencies

[008](008-release-contract.md), [011](011-public-preview.md), [016](016-durable-crawl.md), [018](018-outcome-analysis.md)

## Scope

- Includes shared service layer, offline reports, optional local admin and scheduling.
- Excludes a mandatory server, public publishing and automatic outbound messages.

## Checklist

- [x] Extract shared use cases for inventory, run, compare, explain, waive and retest. Keep CLI and admin imports independent.
- [x] Prototype a read-first local view with chronological evidence, template owners, expiration dates, annotated cohorts and a redacted offline export. Keep a full keyboard path.
- [x] Add opt-in scheduling with locking, missed-run behavior, retention, cancellation, local notifications and a manual approval boundary for any external delivery.

## Tests

- [x] Run `go test -race ./...`.
- [x] Compare the same fixture through CLI, exported report and review interface. Test a missed schedule, lock contention, cancellation and waiver expiry.

## Completion Criteria

- [x] Reviewers can trace, assign and retest a finding across surfaces using the same stable identity. Local CLI use never starts a required service.

## Local verification

The [release desk](../../docs/release-desk.md) reuses the release engine.
The three-build example and seven-run subject fixture cover assignment,
time boundaries, missing retests, changed policy intent and verified repairs.
The browser test opens the report offline, checks the same control IDs as
JSON and exercises the filters and disclosures by keyboard. [Local scheduling](../../docs/scheduling.md)
supports explicit foreground or single-slot operation with protected
retention. No service or recurring job was installed. Distribution remains
subject to 011.
