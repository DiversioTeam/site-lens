# 010 · Evaluate preferred answers without a model

## Goal

Test whether a priority question retrieves an acceptable page and verifiable passage.

## Dependencies

[007](007-discovery-and-canonicals.md)

## Scope

- Includes `internal/extract`, `internal/adapter`, `internal/report`.
- Excludes external model calls and live search engine scraping.

## Checklist

- [x] Extract ordered passage records with page, section, text hash, visible text, table context, locale, source date, links and exclusions.
- [x] Define a local question set with approved pages, evidence, unacceptable claims, paraphrases, locale and abstention cases. Import recorded endpoint responses separately from local retrieval.
- [x] Measure exact-keyword and FTS5 BM25 retrieval on held-out fixtures. Compute preferred hits at 1 and 3, reciprocal rank, availability and evidence completeness.
- [x] Generate a review queue for stale values, fallback snippets, unsupported answers and competing destinations. Separate primary search URL from any acceptable source.

## Tests

- [x] Run `go test -race ./internal/extract ./internal/adapter ./internal/report`.
- [x] Use synthetic unit prices, a calculator distractor, equivalent answers at different ranks, a missing passage and an unanswerable intent. Verify known metric values by hand.

## Completion Criteria

- [x] The report distinguishes a wrong first source from a correct answer in second place, with exact evidence for both.
