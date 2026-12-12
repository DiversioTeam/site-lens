# Audit recorded answers and citations

Use an authorized [answer recording](answers-data.md), the exact
[question panel](retrieval.md) it names and the matching saved crawl.
The CLI runs offline. Its input can include an [optional simulation
receipt](answer-worker.md). Neither Node, a model nor an API key is needed
to replay answers. Site Lens never visits a citation or executes answer
text. Keep the outputs private because they contain verbatim responses,
citations, source addresses and reviewer decisions.

## Run the synthetic example

Create run 1 using the [retrieval fixture](retrieval.md#try-the-synthetic-site)
on port 8787. Stop the local server. From the same checkout and shell,
run the following commands.

```sh
"$work/site-lens" --db "$work/crawl.db" review answers --run 1 \
  --questions testdata/retrieval/panel.json --file testdata/review/answers.json \
  --format markdown --read-only

"$work/site-lens" --db "$work/crawl.db" review answers --run 1 \
  --questions testdata/retrieval/panel.json --file testdata/review/answers.json \
  --out "$work/answer-review"
```

The bundle contains `review.html`, `summary.md`, `review.json` and a
manifest. Use a new directory. A changed panel, wrong run ID or unmatched
wording is rejected. Archive the original inputs privately to reproduce
the review. The synthetic rows marked `observed` illustrate the recording
path. They make no claims about a real answer provider.

### What the fixture demonstrates

| Group | Recorded trials | Read the evidence |
|---|---:|---|
| Observed holdout | 7 | Five answers, one abstention, one outage. Three answers have a qualifying quote. One alternative source qualifies in second position. |
| Observed development | 1 | The quote matches the text but the dated sample predates the panel's freshness requirement. |
| Simulated holdout | 3 | One qualifying quote, one expected abstention and one budget failure. All three cost observations are present and zero. |

One repeated price answer says **per year** while citing an actual **per
month** sentence. A genuine source quote cannot rescue a claim with the
wrong billing unit. A separate warranty response contains hostile markup.
It appears as inert text. Neither an outage nor a budget failure receives
abstention credit.

## Read an individual trial

1. **Mention** comes from the recording. It can be present, absent or
   unknown. A mention does not establish a citation.
2. **Rank** follows the supplied citation order. Primary rank uses the
   panel's preferred URL. Approved rank accepts that URL or a declared
   alternative. The two ranks remain available even if the passage is
   missing. Repeated citations of one page keep their positions.
3. **Evidence** requires the submitted quote to match the same bytes in
   one eligible passage at that exact normalized URL and locale. Stored
   offsets are zero-based UTF-8 byte offsets into the extracted passage,
   with an exclusive end. The passage number is one-based. Use the
   passage SHA-256 to inspect the source. Snippets spanning two passages,
   changed punctuation or case, and partial amounts cannot qualify.
4. **A verified span** additionally requires an approved URL and all
   panel evidence phrases in both the exact answer claim and the quoted
   source span. Phrase checks fold case and repeated whitespace and guard
   word and numeric boundaries. A disallowed phrase in the answer or the
   surrounding passage, or a stale source date, prevents credit. A
   verified span establishes a textual match. It cannot establish whether
   the source is authoritative or whether the whole answer is correct.
5. **Human adjudication** records reviewer, date, explanation, correctness
   and citation support. Missing, uncertain, negative and conflicting
   judgments remain visible. A human decision cannot create a quote or
   change a measured rank. Human review should check negation, context,
   qualifiers, unsupported claims, conflicting sources and changes since
   capture. Resolve an uncertain case in a new versioned recording.
6. **Abstention** is evaluated against the panel's explicit expected
   behavior. A failed trial has an unknown evidence outcome. A response
   with no approved citation, an unexpected answer or an unexpected
   abstention is a miss. Missing crawl coverage, unobserved language or
   an unknown required source date can instead yield unknown evidence.
7. **Local baselines** show exact keyword and BM25 searches using the
   same saved passages and [retrieval exclusions](retrieval.md#how-retrieval-works).
   Compare the approved URL rank and the first qualifying passage in the
   local top three. The answer's citation evidence uses all supplied
   positions, so check comparable depths when interpreting rank changes.
   A local search with no eligible corpus is unavailable.

## Sample size, repeat variation and uncertainty

Each group is specific to observation or simulation, source, provider,
surface, model, retrieval mode, locale, split and UTC capture day. There
is no combined rate across these groups. The report shows the number of
panel wordings in that locale and split and the number with at least one
recorded attempt. Absent attempts are not inferred. Include explicit
failures when a scheduled observation did not complete.

Each independent intent counts once in the consistency bounds. A qualifying
trial verifies at least one span or abstains as expected. The lower bound
counts intents where every recorded trial qualifies. The upper bound also
includes intents with missing evidence or failures and no known miss.
Divide both counts by the number of recorded intents. In the observed
holdout, two of three intents have known misses. The third has one match
and an outage. The resulting range is **0–33.3%**. These are sensitivity
bounds for the submitted records. They do not measure population-level
accuracy, sampling confidence, unrecorded questions or real-world reach.

Repeat variation compares successful repetitions of the **same wording**
within an intent. The review counts wordings whose answer text, ordered
source URLs or evidence outcome varies. Different paraphrases and failed
trials cannot create artificial text variation. The intent IDs are supplied
by the operator. Avoid counting correlated intents as independent samples.

Costs are summed in integer micro-USD across trials, including recorded
failures. The observed holdout has 1,750 micro-USD recorded across six
trials. Its full total is unknown because the outage has no recorded cost.
A measured zero remains distinct from a missing value.

## Verification

```sh
go test -race ./internal/analytics ./internal/adapter ./internal/report ./cmd/site-lens -run 'Answer|Review'
```
