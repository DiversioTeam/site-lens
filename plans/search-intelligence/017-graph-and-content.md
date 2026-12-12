# 017 · Find template causes and content conflicts

## Goal

Find pages that compete for one intent or disagree on a material fact and show reviewers why.

## Dependencies

[007](007-discovery-and-canonicals.md), [010](010-question-benchmark.md), [012](012-international-sites.md), [014](014-entity-validation.md)

## Scope

- Includes link graph, templates, claim history and review exports.
- Excludes automatic deletion or rewriting.

## Checklist

- [x] Preserve repeated anchors, placement and provenance. Calculate shortest internal paths, unique inbound sources, unreachable clusters, navigation bottlenecks and a declared conversion path.
- [x] Partition by language and template. Use shingle candidate indexing and verified similarity after boilerplate removal. Compare exact and near duplicates against approved variants.
- [x] Track dated entities, approved claims, evidence, revision history and internal links across variants. Compare scoped units, methodology, sources and version names.
- [x] Combine overlapping demand, link structure and editorial evidence to suggest keep, clarify, merge or investigate. Require an owner and a post-change retest.

## Tests

- [x] Run `go test -race ./internal/extract ./internal/adapter ./internal/report`.
- [x] Evaluate a sitemap-only page, incomplete crawl, true duplicates, legitimate variants, outdated method and two similar articles serving separate purposes.

## Completion Criteria

- [x] Every cluster explains its basis and counterexamples. Incomplete discovery never establishes a confirmed orphan.

## Progress

[Navigation evidence](../../docs/graph.md) includes repeated anchor
positions, redirect-aware shortest paths, disconnected groups, mandatory
intermediate pages and the minimum number of proposed entry links for
the observed graph. [Simulations](../../docs/graph.md#compare-a-link-proposal)
record an owner and a retest and cannot change a saved crawl.

[Content overlap](../../docs/overlap.md) checks exact and verified near
matches, language, template boilerplate and reasons an apparent duplicate
can be intentional.

## Verification record

[Dated claim reviews](../../docs/claims.md) retain revision dates, passage
hashes, visible terms and selected entity fields. [Search intent reviews](../../docs/intent.md)
combine owner goals, exact-query page measurements, overlap and navigation.
The example and tests cover a changed survey method, distinct audiences,
missing demand, intentional variants and a synthetic duplicate with
observed shared impressions. Recommendations require human review.
