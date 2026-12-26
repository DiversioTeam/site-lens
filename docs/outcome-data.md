# Outcome review data reference

Prepare one local JSON plan for each release question. The review reads
that plan and the specified SQLite records. It never requests a page,
calls an analytics provider or imports raw traffic logs. See
[the outcome review guide](outcomes.md) for the demonstration, calculation
and interpretation.

## Choose the release and comparison URLs

Start from [the local example](../testdata/review/outcome-local.json).
The command below assumes a matching local run. All counts, dates and
provider exports in these examples are synthetic.

```sh
site-lens review outcomes --run 1 --file testdata/review/outcome-local.json --format markdown --read-only
```

The following minimal plan declares a move and a stable comparison page.
Omitting both measurement arrays records an unmeasured release. This still
allows a reviewer to inspect the crawl evidence.

```json
{
  "version": 1,
  "run_id": 1,
  "revision": "guide-v2",
  "release_date": "2026-10-29",
  "url_mapping_version": "url-v6",
  "timezone": "America/Los_Angeles",
  "as_of": "2026-12-01",
  "before": {"start": "2026-10-01", "end": "2026-10-28"},
  "after": {"start": "2026-10-30", "end": "2026-11-26"},
  "pairs": [
    {
      "id": "pricing",
      "treatment": {"before": "/calculator/", "after": "/pricing/"},
      "control": {"before": "/product/", "after": "/product/"}
    }
  ]
}
```

- `run_id` is the positive post-release run ID supplied to `--run`.
  Add `before_run_id` for a distinct, earlier crawl of the same site. A
  missing earlier crawl leaves the earlier policy unobserved. Both runs
  must use the current URL mapping version.
- `revision` is the release identifier. Use the value from `crawl run
  --revision` if recorded. Otherwise the comparison flags it as unconfirmed.
  A revision starts with an ASCII letter or digit, is at most 128 characters
  and can also contain dots, underscores, slashes and hyphens.
- `release_date`, `before`, `after` and optional `as_of` use
  `YYYY-MM-DD` dates. Each window includes both endpoints. Choose a named
  reporting timezone. `as_of` must be at least the last day of the after
  window. Omit it if the review cutoff is unknown. An individual window
  cannot run backwards. Overlap, reversed window order, different durations
  and a misplaced release date remain visible and block estimates.
- Supply both `before` and `after` URLs even for a stable route. A path
  starting with one slash resolves at the run origin. Absolute HTTP(S)
  URLs must share that origin. Use at most 8,192 bytes per URL before and after
  normalization. Credentials, fragment identifiers, dot segments, network
  paths beginning with two slashes, raw whitespace and known secret query
  names are rejected. Escaped separators remain distinct.
- Match comparable pages using a stable rule such as topic, locale,
  template and prior demand. Freeze the mapping before reviewing results.
  Repeated URL assignments stay visible as ambiguous. Rows outside the
  declared cohort remain unmatched. Neither is silently pooled.

## Select existing provider observations

Use [observation imports](analytics-and-agent-integration.md#4-search-visibility-observations)
first. Choose receipts from the same site by exact ID. Each pair gets
a unique label. One receipt can be selected only once in a plan. A new
import revision has its own ID and does not change an earlier selection.

```json
{
  "series": [
    {"id": "web-search", "before_id": 2, "after_id": 3}
  ]
}
```

Copy this `series` array into the plan. Replace both IDs with the
appropriate receipts. The [example plan](../testdata/review/outcome-search.json)
assumes the [before](../testdata/review/outcome-search-before.json) and
[after](../testdata/review/outcome-search-after.json) files were imported
for `https://example.org/` with IDs 2 and 3. They produce an adjusted
click-through change of four percentage points. The extra page
`/other/` has no cohort assignment.

Match the reporting timezone, property, filters, source, scope, grain,
type and aggregation within a series. Keep property totals independent of
page rows. Use separate series for a total and an included subset.
[Google Search Analytics](https://developers.google.com/webmaster-tools/v1/searchanalytics/query)
can omit rows. A missing URL cannot establish a measured zero.
[URL Inspection](https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect)
reports the indexed copy. Choose one snapshot date within each period.
The two inspected URLs may follow a move. A recorded crawl predating the
release cannot establish post-release adoption. A
[session source](https://developers.google.com/analytics/devguides/reporting/data/v1/api-schema)
describes the measured visit. Preserve direct and unattributed sessions
separately.

## Provide optional local aggregates

Use `aggregates` for page-level measurements not already selected as
stored observations. Each row applies to one entire plan period. Aggregate
and remove personal records before preparing the file. Keep event-level
data, raw IPs, full request headers, account identifiers and query logs
outside the review. `evidence` is an opaque local receipt ID the owner
can resolve in a private evidence register. It never invokes a file or URL.

```json
{
  "period": "after",
  "page": "/pricing/",
  "kind": "delivery",
  "source": "examplebot",
  "scope": "search",
  "verification": "verified",
  "method": "published_ip_ranges",
  "evidence": "edge-verified-nov",
  "retrieved_at": "2026-11-28T12:00:00Z",
  "completeness": "complete",
  "count": 16,
  "denominator": 20
}
```

Use `before` or `after` for `period` and an RFC 3339 timestamp with an
explicit offset for `retrieved_at`. Identify the same provider or channel
in `source` and the same action, purpose or audience in `scope` across
all matched cells. Use `unknown` when attribution is unavailable. Keep
the same method across comparable rows.

| Kind | Count and denominator | Classification and method |
|---|---|---|
| `delivery` | Content deliveries to the identified bot / requests in that verification group. Exclude challenge responses from successful deliveries. | `verification` is required. See below. |
| `mentions` | Completed answers mentioning the subject / reviewed answers. Keep actual citations in their own series. | Optional `method` is `manual_review` or `recorded_answers`. |
| `qualified` | Sessions with at least one qualifying action / comparable sessions. Count a session once even if it has multiple events. | Optional `method` is `first_party` or `crm`. Use a consistent qualification definition. |
| `branding` | Impressions in the named class / all eligible impressions in the source and scope. | `brand` is required. See below. |

**Delivery.** A verified row requires `verification: "verified"`, an
evidence ID and one of `published_ip_ranges`, `forward_confirmed_dns` or
`verified_bot_feed`. Verify identity upstream with the applicable
provider's documented process. Examples include
[Google's crawler checks](https://developers.google.com/crawling/docs/crawlers-fetchers/verify-google-requests)
and [Cloudflare's verified bot classifications](https://developers.cloudflare.com/bots/concepts/bot/verified-bots/).
For `user_agent_only` or `unknown`, omit the method or repeat that exact
label. These observations remain unverified. The parser validates the
declaration and cannot independently authenticate the source.

**Branding.** A `brand` of `branded` or `nonbranded` requires evidence
and one of `brand_dictionary`, `provider_filter` or `manual_review`.
Preserve `unknown` for unclassified impressions and omit the method or
set it to `unknown`. Avoid deriving a nonbranded result by subtraction
when part of the source is unavailable.

| Completeness | Accepted measurements |
|---|---|
| `complete` | Both counts and an evidence ID. A zero denominator makes the rate unavailable. |
| `partial` | At least one count and an evidence ID. |
| `suppressed` | Omit `count` or set it to null. A known denominator may be supplied. |
| `unknown` | Both counts absent or null. |

Incomplete rows remain available for review but cannot establish a change.
A measured zero stays zero. Counts must be integers from zero through
2^53. When both are present `count` cannot exceed `denominator`.

## Input limits

One UTF-8 object, at most 16 MiB, with unique lowercase field names.
Only `count` and `denominator` accept JSON null. Plans accept 1–5,000
pairs, up to 64 series and up to 25,000 local rows. The joined review
accepts at most 100,000 total rows. Pair and series IDs must be unique
within their lists. IDs, source, scope and evidence labels use 1–80 ASCII
characters, start with a letter or digit and may also include dots,
underscores and hyphens. Evidence IDs cannot be `none`, `unknown` or
`unverified`. A review may contain private URLs and operational counts.
Keep the plan and complete output local.
