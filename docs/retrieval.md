# Testing which page answers a question

Use `site-lens benchmark` to check whether a search returns an approved URL and a passage with the expected wording. Two local searches share the same crawl. An optional recording preserves results that a publisher collected separately. The benchmark always opens the crawl database read-only. It builds a disposable index in a separate in-memory SQLite database, with no credentials, model calls or remote searches.

## Try the synthetic site

From the repository root, serve the [five-page example](../testdata/retrieval/site/) on loopback in one terminal.

```bash
python3 -m http.server --bind 127.0.0.1 --directory testdata/retrieval/site 8787
```

In another terminal, create a temporary directory for the binary and the example run. The new database starts at run 1.

```bash
work=$(mktemp -d)
go build -o "$work/site-lens" ./cmd/site-lens
"$work/site-lens" --db "$work/crawl.db" crawl run http://127.0.0.1:8787/ --max-urls 5 --depth 1 --delay 0
```

The server can now be stopped. Keep the second terminal open for the next commands.

```bash
"$work/site-lens" --db "$work/crawl.db" benchmark --run 1 \
  --questions testdata/retrieval/panel.json \
  --recorded testdata/retrieval/recorded.json

"$work/site-lens" --db "$work/crawl.db" benchmark --run 1 \
  --questions testdata/retrieval/panel.json \
  --recorded testdata/retrieval/recorded.json \
  --split all --format json > "$work/benchmark.json"
```

Inspect **primary rank**, **accepted rank** and **supported rank** separately. In the recorded example a calculator comes first and the product page supplies the correct billing unit at rank two. The next wording returns the approved page first but gives an annual price instead of the monthly rate. In the held-out recording, all three answerable searches find an approved URL in the top three, while two supply supported text. The development example also raises `stale_source` because the dated survey predates the panel's freshness threshold.

## Prepare a panel

The [sample panel](../testdata/retrieval/panel.json) is a JSON object with `version` 1 and an array named `questions`. Freeze it before changing any ranking behavior. Keep private questions and recordings out of the repository.

| Field | Meaning |
|---|---|
| `id` | Unique question ID. |
| `split` | `development` for tuning, `holdout` for evaluation. Every paraphrase follows its question's split. |
| `locale` | Exact case-insensitive passage language, such as `en` or `en-CA`. Use `und` for missing language metadata. |
| `query`, `paraphrases` | One question and optionally an array of alternate wordings. Wording within a locale must be unique, including across splits. |
| `primary` | Preferred absolute HTTP(S) URL. An accepted result can also come from the optional `acceptable` array. All URLs use shared normalization. |
| `evidence` | Required array of nonempty phrases. A single returned passage must contain them all. Preserve units, qualifiers, dates and topic in the phrases. |
| `unacceptable` | Optional phrases that disqualify a result, such as an outdated price or unsupported guarantee. |
| `fresh_after` | Optional earliest acceptable source date in `YYYY-MM-DD` format, inclusive. Review a missing date separately. |
| `abstain` | Set true when there should be no result. Omit `primary`, `acceptable`, `evidence` and `fresh_after` for these questions. |

The default split is `holdout`. Use `--split development` during iteration and `--split all` for separate summaries of both groups. Keep related intents together to prevent contamination even when the wording differs. The command checks exact wording duplication, not semantic overlap. Limits are 5,000 wordings per panel, 1,024 bytes and 64 unique search terms per wording, and 32 phrases per evidence or exclusion list. Input files must be single JSON objects no larger than 16 MiB each.

## Evaluate a recording

The [recorded example](../testdata/retrieval/recorded.json) uses a source label, RFC 3339 timestamp and one response per observed question wording. Each response joins to the exact `id` and `query`. Preserve the endpoint order. Do not silently substitute a later result for a missing observation.

```json
{
  "version": 1,
  "source": "example search export",
  "recorded_at": "2026-12-11T00:00:00Z",
  "responses": [
    {
      "id": "price",
      "query": "Employee price",
      "results": [
        {"url": "https://example.org/pricing", "snippet": "From CAD 8 per employee per month."}
      ]
    },
    {"id": "support", "query": "Unsupported feature", "results": []},
    {"id": "delivery", "query": "Delivery dates", "unavailable": true}
  ]
}
```

An empty `results` list represents a successful search with no hits. An omitted wording or `unavailable: true` means the observation is missing. Set `fallback: true` on a result if the endpoint substituted a title or generic snippet. Empty snippets also count as fallbacks. A recorded snippet must match a contiguous span of one eligible passage in the same locale before it can support an answer. Matching ignores case and repeated whitespace. Divergent copy, missing coverage or a recording collected at a different time can all explain a mismatch. Inspect the saved source and collection dates.

### Reviewing synthesized snippets

Only recorded results have a phrase-overlap diagnostic. When the full snippet fails the quote check, Site Lens looks for **every** required phrase in both the snippet and a single eligible passage at the same approved URL and locale. Phrases can appear in a different order. Excluded passages, fallback snippets, unacceptable wording and failures of the freshness requirement do not qualify.

`phrase_only_rank` points to the first such result in the top three. Its `phrase_only_passage` contains the source text, position and hash for human review alongside the recorded snippet. These matches receive zero credit toward strict quote metrics. Check negation, conditions, units and omitted context before drawing conclusions.

The review queue distinguishes `phrase_only_review`, `missing_quote` (no shared passage), `missing_required_phrase` (the snippet lacks required wording) and `unacceptable_claim` (text matches a reviewer-defined exclusion). Missing text alone does not establish a false claim.

## How retrieval works

- **Passage capture.** Schema 6 attaches ordered passages to the saved page in the same transaction. Each record carries its position, block kind, section, language, SHA-256 text hash, visible text, qualifying links and table header context where present. The extractor uses modification metadata before publication metadata. Missing source dates stay unknown. The static HTML scan skips scripts, navigation, top-level headers, footers and hidden attributes. It cannot determine computed CSS visibility.
- **Exclusions.** A `data-nosnippet` passage retains its hash and position without indexable text or outbound links in the passage set. Existing extraction fields such as main text can still contain the source content. The local benchmark skips generic indexing and snippet restrictions, unknown controls, and passages longer than a positive snippet limit. It does not simulate a specific provider. Limits are 512 passages per page, 4,096 bytes per block and the extractor's text budget. Oversized blocks are skipped whole and reported as truncation.
- **Local retrieval.** Both methods use SQLite [FTS5](https://www.sqlite.org/fts5.html) and its `unicode61` tokenizer over title, section with table headings and body text. The exact baseline requires all distinct letter or number terms, in any order. BM25 accepts any term and ranks with weights 5, 3 and 1 for those fields. Local ties follow URL then passage order. Keep the highest-ranked passage per URL. Recorded lists retain their actual ordering, including repeated URLs. Question labels never change ranking.
- **Legacy evidence.** Runs without captured passage records remain unknown. Local trials without an eligible corpus for their locale are unavailable. A recording can still measure URL positions. A missing supporting passage cannot certify an answer. Re-crawl when you need passage-level evidence.
- **Scope.** The metrics describe this snapshot and the supplied labels. A limited crawl, missing locales, stale content or correlated paraphrases can distort comparisons. An exact quote verifies textual overlap only. Review negation, context, conflicting claims and source authority manually. No metric predicts external search traffic or model citations.

## Read the metrics

Each wording is one trial. Group by method and split. JSON includes the run timestamp, input SHA-256 hashes, coverage, per-trial source and evidence ranks, up to three results with available passages, and a review queue. Markdown shows the first result and the successful passage where available. The output may contain page text and recorded snippets. Keep it private by default.

| Metric | Calculation |
|---|---|
| `availability` | Successful trials divided by scheduled trials, including abstention cases. |
| `primary_at_1` and `primary_at_3` | Primary URL in the first one or three results divided by available answerable trials. |
| `hit_at_1` and `hit_at_3` | Any approved URL in that prefix divided by available answerable trials. |
| `mrr` | Average reciprocal of the first acceptable rank over available answerable trials, including zero for misses. |
| `evidence_completeness` | Trials with supported wording on an approved result in the first three divided by answerable trials with evaluable evidence. Missing source observations are reported separately. |
| `correct_abstention` | Successful empty results divided by available abstention cases. |

A zero denominator yields `null` in JSON and `N/A` in Markdown. For example, accepted ranks 2, 1 and miss yield a hit rate at three of 2/3 and MRR of 0.5. If only rank two has current supporting text and all sources are evaluable, evidence completeness is 1/3. A missing fourth observation reduces availability without changing the three measured ranks.

Review reasons distinguish competing destinations, stale or undated sources, missing preferred pages, forbidden phrases, fallback snippets and unavailable evidence. Check the underlying source before changing routes or content.
