# 011 · Prepare a public preview safely

## Goal

Prepare a distributable, supportable source and binary package for maintainer review.

## Dependencies

[002](002-coverage-and-diffs.md), [003](003-scope-and-robots.md)

## Blockers

The [release review record](../../docs/public-preview.md#release-review-record)
lists evidence and remaining approvers. Maintainers must decide license and
notice terms, asset rights, public namespace, support contacts, history
scope and signing identity. Review the historical scanner match privately.
Verify hosted CI and the remaining native installation targets before
approving a public release. No publication or history change is authorized.

## Scope

- Includes repository governance, docs, scripts and build workflow.
- Excludes publishing, renaming the module, selecting a license unilaterally or rewriting history.

## Checklist

- [x] Inventory assets, scan the candidate and local history, exercise demo outputs and record unresolved publication questions.
- [ ] Record owner decisions on license, notices, attribution rights, intended history and module namespace.
- [x] Add a public install flow, synthetic quickstart, rule author guide, contribution and disclosure policies, code of conduct, changelog and supported-version table.
- [x] Add a safe default export with URL, header, text and analytics redaction, HTML escaping and offline rendering tests. Keep sensitive reports private by default.
- [x] Prepare least-privilege public CI equivalent to local checks, dependency and fuzz checks, an SBOM, provenance, binary verification and rollback instructions.

## Tests

- [x] Run `local-ci run --no-github`.
- [x] Rehearse `scripts/release.sh --build-only` and a fresh offline demo without private credentials. Inspect artifacts, data redaction and a failed verification case.

## Completion Criteria

- [ ] All public release gates in the [product review](../../docs/search-intelligence-review.md) have evidence and every required decision has maintainer approval.
