# Compare observed outcomes across a release

Use this offline review to ask whether a measured change on selected
pages also appeared on comparable pages. It keeps bot delivery, indexed
copies, search exposure, citations, mentions, visits and qualified events
separate from crawl permissions. The review never changes a crawl score,
a release verdict, the selected observation records or the website.

## Try the local example

```sh
work="$(mktemp -d)"
go build -o "$work/site-lens" ./cmd/site-lens
python3 scripts/review-demo.py "$work/site-lens" --out "$work/demo"
"$work/site-lens" --db "$work/demo/demo.db" review outcomes --run 1 \
  --file "$work/demo/outcomes-plan.json" --format markdown --read-only
```

The [demo](review-demo.md) uses a synthetic URL move and a stable control.
It imports three observation receipts, stops the loopback server before
analysis and verifies the private reports. Read the [plan and input
reference](outcome-data.md) before using your own data.

## Set up a comparison

1. Record the release revision and date. Declare changed pages and pair
   each with one page expected to stay stable. Use similar templates,
   languages, previous demand and seasonality. Freeze this choice before
   reading the later observations. Inspect pre-release trends separately.
2. Choose equal-length, disjoint, inclusive periods in one reporting
   timezone. Prefer full weeks and leave the deployment day out. Specify
   the as-of date so the analysis can flag late observations. Totals need
   collection on or after the next local calendar day. A single-day
   inspection can be collected on that day.
3. Preserve both old and new paths. Give each pair a stable ID and each
   URL a single role across **both** windows. The current mapping version
   is required on both runs and all selected provider sets. If the old
   origin changed, establish a separate baseline. A redirect or canonical
   hint alone does not authorize mapping provider traffic.
4. Pin the local observation IDs. Series must match on source, scope,
   property, filters, type, grain, aggregation and timezone. Inspection
   URLs may differ for a declared move. Never add an overall total to a
   subset it already includes. Page and property totals can describe
   different populations. [Google documents the limits of Search Analytics](https://developers.google.com/webmaster-tools/v1/searchanalytics/query).
5. Supply verified page-level aggregates only when available. A named
   user agent alone cannot prove bot delivery. Keep the verification
   method and local receipt with each eligible row. Unknown referrers
   stay unclassified. Branded and nonbranded slices require evidence.
   No measurement is inferred from a crawler permission or a technical
   finding. This mode does not infer visits from mentions.

Run the following in a private working directory with an appropriate
run ID and a new output directory.

```sh
site-lens --db audit.db review outcomes --run 12 --file release-study.json --out release-study
```

The HTML and Markdown views show at most 80 rows per table. JSON
contains the full selection and the measured values for each matched
pair. The manifest includes the SHA-256 of the input and each output.

## Read the results

Each estimate uses only pairs with four eligible values for that exact
metric and series. A measured zero survives. An absent value, missing
row, unknown attribution, partial or suppressed window, unverified bot,
ambiguous mapping or zero denominator cannot produce a rate. Property
totals, unassigned queries and indexed copies remain contextual. An
inspection with an old last-crawl date cannot establish a post-release
index change. A URL Inspection response describes the [indexed version](https://developers.google.com/webmaster-tools/v1/urlInspection.index/inspect).

| Synthetic measure | Treatment | Control | Difference of changes |
|---|---|---|---|
| Search clicks / impressions | 50/1,000 → 110/1,100 | 75/1,500 → 90/1,500 | +4 percentage points |
| Qualified sessions / eligible sessions | 10/100 → 30/100 | 10/100 → 15/100 | +15 percentage points |

For each pair take the treatment change minus the control change. Average
those results with one vote per matched pair. Counts use the original
window and rates use percentages before subtraction. The adjusted rate
difference is in percentage points. Raw counts and denominator fields
remain in the observation rows. No summing of unique users across pages
or conversion of event counts to qualified sessions occurs.

### Uncertainty and interpretation

For at least five complete pairs with nonzero variation, Site Lens reports
a two-sided 95% Student interval around the mean of the pair differences.
The half-width is the 97.5th percentile of the Student distribution times
the sample standard deviation of those differences divided by the square
root of the matched count. This follows the [NIST mean interval](https://www.itl.nist.gov/div898/handbook/eda/section3/eda352.htm).
The implementation uses [tabulated critical values](https://www.itl.nist.gov/div898/handbook/eda/section3/eda3672.htm),
rounded to three decimals. Above 30 degrees of freedom it uses the largest
supported row at or below the actual degrees of freedom, capped at 100.

Five pairs is a display guard chosen for this tool. It cannot establish
adequate power. Interpretation requires independent pair differences and
an approximately normal sampling distribution. A single release,
shared templates, correlated audience changes or choosing many metrics
can invalidate this reading. Intervals are unadjusted for multiple tests
and describe only complete cases. Inspect omitted pairs. Two windows
cannot verify the [parallel trends assumption](https://blogs.worldbank.org/en/impactevaluations/revisiting-difference-differences-parallel-trends-assumption-part-i-pre-trend).
Treat the result as a descriptive comparison. It cannot prove attribution.

### Bounds

A review accepts up to 5,000 pairs, 64 series, 25,000 local aggregate
rows and 100,000 total observed rows. Each selected receipt is limited
to 16 MiB and receipts together to 64 MiB. Above 4,096 distinct metric
groups, all estimates are withheld and raw rows remain available.
Counts above the exact integer range of a 64-bit float are excluded
from estimates. For a narrower review, pin a smaller set of comparable
series. Longitudinal and cross-URL claims are reviewed separately with
[dated evidence](claims.md) and [search intent](intent.md).
