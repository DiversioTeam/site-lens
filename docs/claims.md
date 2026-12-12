# Review dated claims across pages

Use this review to check a price, statistic or versioned statement against a
documented approval. A reviewer supplies the subject, valid dates, exact
phrases, responsible person or team and a retest. Site Lens checks captured
evidence offline. It never edits the website, contacts a linked source,
certifies a claim as true or changes a crawl score.

## Try the local example

Use the [retrieval fixture](retrieval.md#try-the-synthetic-site) to create a
fresh sample database. The following example uses its first run and the
[example claim plan](../testdata/review/claims.json).

```sh
"$work/site-lens" --db "$work/crawl.db" review claims --run 1 \
  --file testdata/review/claims.json --format markdown --read-only
"$work/site-lens" --db "$work/crawl.db" review claims --run 1 \
  --file testdata/review/claims.json --out "$work/claim-report"
```

On a crawl dated 2026 or later, the two Pulse pages contain the approved
starting price and unit in a single passage on each URL. The survey page
still describes the older spring pilot. Check whether the article is an
intentional historical account before proposing a revision. Open
`review.html` for details or inspect the full `review.json`. The bundle is
private and also includes `summary.md` and a checksum manifest. Use a new
directory for each export.

## A plan with history and structured evidence

The following example assumes a completed crawl of `https://example.org/`
with run ID 3. The earlier run IDs are in the same database.

```json
{
  "version": 1,
  "history": [1, 2],
  "claims": [
    {
      "id": "basic-price",
      "subject": "Basic",
      "locale": "en",
      "owner": "Pricing editor",
      "retest": "Re-crawl both routes and check the monthly price, lower bound, source and structured offer.",
      "urls": ["/plans/", "/about/plans/"],
      "revisions": [
        {
          "from": "2025-01-01",
          "value": "CAD 8",
          "unit": "per month",
          "qualifier": "starts at",
          "method": "annual survey",
          "version": "Edition 1",
          "source": "/method/2025/",
          "entity": {"type": "Offer", "id": "#basic", "fields": {"price": "8", "priceCurrency": "CAD"}}
        },
        {
          "from": "2026-01-01",
          "value": "CAD 18",
          "unit": "per month",
          "qualifier": "starts at",
          "method": "quarterly survey",
          "version": "Edition 2",
          "source": "/method/2026/",
          "entity": {"type": "Offer", "id": "#basic", "fields": {"price": "18", "priceCurrency": "CAD"}}
        }
      ]
    }
  ]
}
```

- The file requires version 1 and one or more claims. Each claim requires
  a unique ID, subject, locale, owner, retest, URLs and revisions. URLs
  are root-relative or absolute on the run origin, without credentials
  or fragments. They identify the saved page, so use its final URL.
- Each revision requires an inclusive `from` date and a nonempty string
  `value`. An optional `until` date is exclusive. An omitted end date
  defaults to the next revision's start, or stays open for the last
  revision. Enter revisions in chronological order without overlap.
  Dates use `YYYY-MM-DD`. Approval selection uses the UTC crawl start date,
  falling back to its creation date. The passage source date is a separate
  publisher signal. It cannot establish when an approval changed.
- Optional `history` IDs must be distinct, earlier and chronological,
  with the same site, origin and URL identity version. The review keeps
  each run's source revision, completion reason and requested language.
  Consider differences in scope and language before attributing a change.
  The current counts cover one observation per claim and URL in the
  target run. Historical assessments are excluded from those totals.

## Read the evidence

A passage must declare the requested locale, ignoring case. Use `und` for
an unspecified language. The HTML language and the request preference
remain visible separately. The subject may occur in a passage or its
section heading. The value and every supplied unit, qualifier, method and
version must occur together in one passage. Checks fold case and whitespace
and use word and numeric boundaries. For example, 8 cannot match 18 or
8.5. Enter a currency and unit where relevant. There is no conversion of
currencies, units, methods, synonyms or translations. Inspect the wording
for negations, comparisons, unrelated tiers or historical quotations.

| State | Interpretation |
|---|---|
| `matched` | A single passage contains all required phrases and any requested source link and entity checks passed. |
| `stale` | The observed passage matches distinctive wording of an earlier revision. Verify whether that wording still belongs on this page. |
| `mixed` | Current and older wording were both observed. Check change logs, plan differences and explanations of previous methods. |
| `review` | A relevant passage lacks a required dimension or a source or entity check needs attention. Inspect the reason codes and both witnesses when present. |
| `unknown` | The page, eligible passage, requested language or subject is unobserved, or capture is too limited. No failure is inferred from absence. |
| `outside_window` | No approval was effective on this run date. |

A requested source can be an absolute external URL or a root-relative path.
The audit records an exact destination in the chosen passage or elsewhere
on the same page, and shows when only an earlier source was linked. It
also shows internal links to other declared variants and one observed
placement per destination. Anchor text over 256 bytes is omitted. A
page-level link can occur in general navigation. Check the passage before
inferring a citation.

An optional entity selector requires a type and one to twelve scalar
fields. Use an absolute ID or a page-local fragment to disambiguate
multiple offers. A missing ID requires exactly one eligible node of that
type. Field names and values are exact and case-sensitive, including
numbers supplied as strings. The local [entity vocabulary](entities.md)
limits the available fields. Ambiguous nodes, unsupported contexts,
missing properties and stale values remain explicit. A matching entity
alone cannot prove the visible wording.

## Limits

A plan may use up to 1 MiB of UTF-8 JSON, 64 claims, 16 URLs and 12
revisions per claim, eight prior runs, 512 total page observations and
2,048 observation-by-revision checks. Repeated keys, nulls and unknown
fields are rejected. Each passage set is limited to 4 MiB and must pass
the original [text hash and order checks](storage-json-payloads.md).
Restricted or unknown indexing and preview controls prevent passage use.
Excluded blocks and passages over the snippet limit never qualify.
Incomplete samples can still supply page-level witnesses. A missing
passage cannot establish that a claim was fixed. Repeat the same plan
after deployment with the previous run added to the history.
