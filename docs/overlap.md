# Review pages with shared text

Use a saved crawl to find pages with identical or very similar main text.
Review their intended audiences, ownership, language and preferred
destinations before changing navigation or content. This comparison cannot
establish competing search intent, traffic loss or which page should rank.
No page is rewritten and no score is changed.

```sh
site-lens query --run 1 --overlap --format json --read-only
site-lens query --run 1 --overlap --url-contains /guides/ --limit 10 --format markdown
site-lens report generate --run 1 --out ./private-report --read-only
```

Replace the run ID with your own. The filter matches either URL and
`total_matched` counts matching **pairs** before the query limit. The
default query limit is 50. The technical HTML and Markdown views show
up to 25 examples. Read `overlap.pairs` in the full JSON report for the
remaining captured pairs. Keep detailed reports private. They include
URLs, titles, headings and content hashes. The review does not copy main
text into the result.

## What a pair means

The audit uses the original main text from successful HTML documents in
one crawl. It verifies each available text hash. Every pair shows both
URLs, canonical hints, language, title, first heading, family when known,
text digest and token count. Check the source revision and any limitations.

- `exact` means equal SHA-256 digests of the full extracted text in the
  same primary language. A punctuation or case change changes the digest.
  These comparisons precede similarity candidate selection.
- `near` means at least 0.80 Jaccard similarity after boilerplate removal.
  The report shows the number of distinct shared five-token sequences
  divided by the size of their union. For example, changing one interior
  word in a sequence of 100 different words can change five sequences,
  yielding 91 shared out of 101 distinct sequences.
- Different titles, first headings or owner families suggest comparing
  intent. Regional labels, reciprocal language links, owner aliases or
  preferred URLs, related canonical declarations and noindex controls
  are additional reasons to check whether the duplication is intentional.
  Multiple cues can apply. The review makes no automatic merge,
  deletion or redirect decision.

For example, a reader's guide and an author's guide may share most of
their steps while serving separate purposes. Retain both when the goals
are distinct and clarify what is different in the introduction, title
and links. Check the [navigation graph](graph.md) for each audience's
entry path. For similarly worded regional pages confirm the
[alternate declarations](locales.md) and the intended service areas.
Assign an owner, capture the intended outcome and repeat the same checks
after deployment. Search demand and measured outcomes need separate
evidence.

## Calculation and coverage

1. Use valid declared language tags and compare within the primary
   language. Keep regional and script subtags in the evidence. Unknown
   languages, unsupported segmentation, incomplete responses and missing,
   truncated or mismatched text are counted separately. Main text can
   include boilerplate and can differ from browser-visible content.
2. Apply Unicode NFC normalization and lowercase. Use runs of letters,
   numbers and marks as tokens. In the character-based mode, Han,
   hiragana and katakana each form individual tokens. Use documents with
   24–4,096 tokens and complete captured text through 200,000 bytes.
3. Form the distinct set of contiguous five-token sequences for each
   document. Within each primary language and template family, remove
   sequences found in at least three different full-text digests and at
   least 60% of those digests. Exact duplicates each contribute only once
   to this denominator. Inventory families take precedence over locale
   threshold templates. Unassigned pages share one group per language.
   A cohort with fewer than three distinct texts cannot establish common
   boilerplate. A repeated passage can also be substantive, so review the
   number of sequences removed. At least eight surviving sequences are
   required for a near comparison.
4. Use a prefix index over lexically sorted sets to select candidates
   within each language, including comparisons across different families.
   For a set of size N, a match at the threshold requires at least
   ceil(0.80 × N) shared elements. Index the first N − ceil(0.80 × N) + 1
   elements. Reject impossible size ratios and verify every candidate
   using the full sorted sets. No sampled estimate is reported as a match.
5. Process evidence in URL order with fixed work limits. The analysis
   admits up to 5,000 eligible documents, 16 MiB of inspected text and
   500,000 distinct sequences summed over documents. Each index entry
   keeps at most 64 prior documents. Verification stops at 50,000
   candidates or a cumulative 12 million candidate set elements. The
   result contains at most 1,000 pairs with exact matches first.
   Inspect `incomplete`, `limitations`, `skipped_pages`, `eligible` and
   `near_eligible`. Missing pairs can be untested. An empty result
   cannot prove unique content.

## Verification

```sh
go test -race ./internal/adapter ./internal/report -run Overlap
```

Synthetic tests compare the prefix index against exhaustive pairwise set
intersections and cover complete duplicates, different language groups,
approved variants, different audience cues, boilerplate, missing text,
capture limits and escaped report output.
