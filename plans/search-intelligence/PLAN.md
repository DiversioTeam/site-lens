# Site Lens search intelligence plan

## Purpose

- Make crawl findings and release comparisons reliable, measure search and answer visibility and qualify the product for public use.
- Turn the [December 2026 review](../../docs/search-intelligence-review.md) into testable increments through 2028.

## How to use

1. Read the [baseline experiment](baseline.md) and [measurement guide](../../docs/search-and-ai-measurement.md). The [earlier plan](../site-lens/PLAN.md) remains the record of architectural decisions.
2. Work in dependency order. Time bands are planning targets. Start 003 and the file imports in 009 alongside 001. Begin rights and governance review early.
3. Use synthetic fixtures. Each task lists focused tests. Run `local-ci run --no-github` before closing a change. Check completed items here and in the task together.

## Locked decisions

- Preserve the Go CLI, pure-Go SQLite, package boundaries, additive storage and offline reports.
- Keep browser rendering optional. Isolate BAML interpretation in asynchronous work. Distinguish facts, findings, observed outcomes and inferences.
- Keep fixtures and docs company-agnostic. Never publish releases or external statuses as part of local checks.

## Task index

### First month

- [x] 001 · [Unify site and page findings](001-evaluation-parity.md)
- [x] 002 · [Make comparisons honest about missing coverage](002-coverage-and-diffs.md)
- [x] 003 · [Enforce origin and request boundaries](003-scope-and-robots.md)
- [x] 004 · [Preserve URL identity, headers and redirect hops](004-response-history.md)

### Second month

- [x] 005 · [Resolve indexing and snippet controls](005-effective-indexing.md)
- [x] 006 · [Evaluate AI access by path and purpose](006-provider-intent.md)
- [x] 007 · [Audit sitemaps, preferred pages and migrations](007-discovery-and-canonicals.md)
- [x] 009 · [Import generative search and citation observations](009-search-imports.md)

### Third month

- [x] 008 · [Turn regressions into actionable release decisions](008-release-contract.md)
- [x] 010 · [Evaluate preferred answers without a model](010-question-benchmark.md)
- [ ] 011 · [Prepare a public preview safely](011-public-preview.md)

### Months four to six

- [x] 012 · [Support multilingual and regional variants](012-international-sites.md)
- [x] 013 · [Compare raw and rendered pages](013-rendered-parity.md)
- [x] 014 · [Validate entities and offers against visible facts](014-entity-validation.md)
- [x] 015 · [Add experience and accessibility evidence](015-field-and-accessibility.md)

### Months seven to twelve

- [x] 016 · [Scale and resume a bounded crawl](016-durable-crawl.md)
- [x] 017 · [Find template causes and content conflicts](017-graph-and-content.md)
- [x] 018 · [Connect fixes to observed outcomes](018-outcome-analysis.md)
- [x] 019 · [Evaluate observed and simulated AI answers](019-answer-experiments.md)

### Year two

- [x] 020 · [Publish tested site and regional profiles](020-profile-kits.md)
- [x] 021 · [Share evidence across CLI and local review](021-review-workflow.md)
- [ ] 022 · [Prove portability and retire weak checks](022-year-two-benchmarks.md)

## Completion

- [ ] All indexed tasks and their tests are complete.
- [ ] Maintainers can reproduce public examples, compare compatible historical runs and explain limitations across supported page types, languages and search surfaces.
- [ ] Every release gate in the review has evidence, including maintainer approval for distribution.
