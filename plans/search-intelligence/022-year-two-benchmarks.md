# 022 · Prove portability and retire weak checks

## Goal

Publish a reproducible evidence base for supported platforms, sites, rules and experimental channels.

## Dependencies

[016](016-durable-crawl.md), [019](019-answer-experiments.md), [020](020-profile-kits.md), [021](021-review-workflow.md)

## Scope

- Includes benchmark suite, release process, opt-in agent compatibility and evaluation corpus.
- Excludes guaranteeing visibility gains.

## Checklist

- [x] Extend bounded local tests toward a million-URL synthetic graph. Publish configuration, saturation limits, reproducibility, cost and unsupported combinations alongside smaller results.
- [ ] Test the supported release and database upgrade matrix with historical runs, schema migrations, offline report compatibility and a rollback rehearsal.
- [x] Evaluate optional Markdown, search endpoint and agent declaration parity against recorded inputs. Promote only verified provider behavior and keep experimental results opt-in.
- [ ] Review precision, false negatives, user time to fix, adoption and provider changes quarterly. Document retirement and aliases for every replaced rule.

## Tests

- [x] Run `local-ci run --no-github`.
- [ ] Rebuild a dated report from historical data, run conformance and benchmark scripts on clean machines and compare normalized output across platforms.

## Completion Criteria

- [ ] Each supported feature has a passing fixture and a documented boundary. Benchmarks include failures and prior results remain interpretable.

## Current evidence and remaining qualification

The [local matrix](../../docs/portability.md) exercises seven historical
database shapes, 35 normalized report digests, an old-reader restore and
a one-million-vertex topology calculation. The four release targets
cross-build. Native replay has only been exercised on macOS arm64.
The manual hosted workflow is prepared but has not run. Retain the
open checklist until the remaining native and clean-machine checks
are independently recorded.

[Experimental parity](../../docs/agent-parity.md) uses recordings only.
[Rule review](../../docs/rule-lifecycle.md) checks lifecycle coverage
and includes a synthetic quarterly exercise. Collect real, independently
judged quarterly evidence for precision, missed findings, repair time,
adoption and policy changes. No rule was retired or promoted on the basis
of synthetic measurements.
