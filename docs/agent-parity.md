# Compare recorded agent-facing content with saved HTML

This optional review checks a Markdown sample, a search result snippet or
a declared page description against the same URL in an existing crawl.
It is useful when a publisher offers multiple representations of a price,
feature description or other fact. The recording comes from the operator.
Site Lens makes no endpoint requests, invokes no tools listed by an agent
and sends no content to a model.

A match concerns the submitted words and links. It cannot establish full
document equivalence, enforce a provider's cache behavior, certify an
agent protocol or predict AI citations. Unrecorded channels have no
assessment. Results never affect the core crawl score.

## Run the synthetic fixture

First follow the [five-page retrieval example](retrieval.md#try-the-synthetic-site)
to make run 1. Stop the local server. In the same shell, run the following.

```sh
"$work/site-lens" --db "$work/crawl.db" review parity --run 1 \
  --file testdata/parity/recording.json --format markdown --read-only

"$work/site-lens" --db "$work/crawl.db" review parity --run 1 \
  --file testdata/parity/recording.json --out "$work/channel-review"
```

The [example recording](../testdata/parity/recording.json) is entirely
synthetic. Open `review.html` or inspect `review.json` and `summary.md`.
A checksum manifest completes the private bundle. Choose a new directory
each time. Example observations include the following.

| Sample | Expected result |
|---|---|
| Markdown product description | Three blocks and one ordinary link match stored product evidence. |
| Search result for monthly pricing | The submitted annual unit is absent from the eligible page, so the wording differs. |
| Calculator description | A declared description matches a captured passage. |
| Markdown price page unavailable | Unknown. A missing observation cannot establish a mismatch. |
| Snippet with excluded material | Unknown. The audit cannot use excluded text to confirm or deny a quote. |
| Unrecognized declaration relation | Unsupported. No interpretation is invented. |

## Capture and input contract

Record only permitted public responses. Keep credentials, raw request
headers, personal data and unrelated free text out of the file. The
following sample describes one result for a crawl of `https://example.org/`.

```json
{
  "version": 1,
  "run_id": 1,
  "records": [
    {
      "channel": "search",
      "source": "/search/",
      "url": "/pricing/",
      "recorded_at": "2026-12-11T12:00:00Z",
      "locale": "en",
      "status": 200,
      "content_type": "application/json",
      "query": "Monthly rate",
      "rank": 1,
      "text": "CAD 8 per employee per month"
    }
  ]
}
```

- Bind the file to the exact completed crawl ID. Use one UTF-8 JSON
  document of up to 4 MiB, 1–256 records, unique lowercase keys and no
  nulls. Records with the same channel, time, source, locale, destination
  and relation must be unique. For search, query and rank replace
  destination and relation in this key.
- `source` identifies the channel response. `url` identifies the saved
  HTML page being described. Use root-relative or absolute URLs on the
  exact run origin. Refer to the final saved URL. Each URL is limited
  to 4,096 bytes. Fragments and credential-bearing URLs are rejected.
  An optional `canonical` is compared with the saved preferred target.
- `recorded_at` is an RFC 3339 timestamp with zone. The review displays
  UTC. Check the gap between collection times and any source dates.
  A difference may reflect a deployment between the two observations.
  `locale` must match the passage's declared language, ignoring case.
  The HTML language remains separate. Use `und` for unspecified text.
- Supply HTTP `status`. A 200 requires `content_type` and `text`. Omit
  `text` for other statuses. Use `unavailable: true` without response
  fields or rank when no response was observed. The review distinguishes
  404 or 410 from an outage. A few familiar English error and challenge
  headings return unknown even on HTTP 200. Review unusual responses
  manually.

### Markdown

Use `channel: markdown` and `text/markdown`. When the Markdown and HTML
share one URL, include the actual `vary` header value. Without an explicit
`Accept` token the review flags cache separation as unverified. A Vary
header alone cannot confirm that a cache served the right representation
to every client.

Provide at most 32 KiB of Markdown. Plain paragraphs, heading lines,
simple list items and inline links with root-relative or same-origin
absolute destinations are supported. Separate paragraphs with blank lines.
Soft wraps are joined. Up to 128 blocks of 4,096 bytes and 64 inline links
are compared. A link match requires the destination in both the stored
page's internal edges and an eligible passage. It cannot establish that
the destination itself works.

This is a limited Markdown subset. HTML, front matter, bare URLs,
metadata lines, code, complex formatting, relative-link bases and
unsupported syntax can make the sample unsupported. A URL written in
prose or metadata never creates an inferred link or declaration.

### Search and declarations

For `channel: search`, supply a nonempty `query` and a one-based `rank`
from 1–1,000 for HTTP 200. Capture the JSON response's exact snippet
as `text`. Do not combine highlights from separate results.

For `channel: declaration`, provide a single explicit structured mapping
from `source` to `url`, a `relation` and the corresponding description as
`text`. The local labels `describes`, `documentation` and `alternate` are
supported for recorded JSON, plain text and Markdown declarations.
Other relation names remain unsupported. These labels describe this local
test format. No provider recognition or protocol support is implied.
Search and declaration text is limited to 4,096 bytes and compared as a
single block.

## Interpretation and limits

The review preserves capture timestamps, source and target URLs, body
hashes, status and reason codes, matched block counts and up to eight
eligible witnesses with passage numbers and text hashes. Missing or
restricted HTML, old databases without passages, unmatched language,
preview restrictions and incomplete coverage can yield unknown results.
Inspect `unmatched_blocks` in the original private recording. Unverified
body text and excluded passages are omitted from report excerpts.

Each submitted block must occur contiguously within one eligible stored
passage after whitespace folding. Case and punctuation matter. Word and
amount boundaries prevent a partial numeric match such as 8 in 18 or 8.50.
The comparison does not check all HTML content in reverse. Wording
differences can arise from paraphrasing or an incorrect value. Check
negation, units and qualifications in the [dated claim review](claims.md)
before changing a page or agent-facing representation.

```sh
go test -race ./internal/parity
```
