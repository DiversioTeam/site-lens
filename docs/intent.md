# Review search intent across two pages

Use this private review to ask whether two observed pages serve the same
audience and goal. It combines an owner’s description with the
[navigation graph](graph.md), [content comparison](overlap.md) and an
optional saved Search Console observation. The review reads SQLite offline.
It never contacts a provider, edits a page or changes a health score.

## Prepare the evidence

Start with a crawl of the site. Use final HTML URLs and inspect the stored
data with these commands. Replace run 1 and the site name with local values.

```sh
site-lens query --run 1 --graph --format json --read-only
site-lens query --run 1 --overlap --format json --read-only
site-lens analytics observations --site example.org --source gsc --scope overall --read-only
```

For a demand comparison, prepare **one page breakdown for one exact
search query**. The [example observation](../testdata/review/intent-observations.json)
uses synthetic October 2026 desktop data for two pages on `example.org`.
Use a separate test database for the example. For your own site, import
a real [observation set](analytics-and-agent-integration.md#4-search-visibility-observations)
and copy its returned ID into your review plan.

```sh
site-lens analytics import-observations --site example.org --file ./search.json
```

The set must be for this site and use the current URL mapping version.
Specify `source: gsc`, `scope: overall`, `type: web`, `grain: page`,
`aggregation: byPage` and an exact `filters.query`. Both pages must be
covered by the property. Country and device filters can further narrow
the shared population. Do not filter the set to a single page. A page
total and an independent query total cannot establish that a particular
query led to a particular page. The review rejects other grains, scopes,
ambiguous URL identities and mismatched query filters.

## Describe the owner’s goals

Save a local plan such as [intent.json](../testdata/review/intent.json).

```json
{
  "version": 1,
  "reviews": [
    {
      "id": "installation",
      "query": "install guide",
      "observation_id": 1,
      "owner": "Documentation",
      "retest": "After deployment crawl both routes and compare the same query and device over a new equivalent window.",
      "left": {"url": "/setup/", "audience": "administrators", "intent": "install the application"},
      "right": {"url": "/install/", "audience": "administrators", "intent": "install the application"}
    }
  ]
}
```

- Omit `observation_id` for an editorial review without measured demand.
  Keep the query as the question being investigated. A supplied ID pins
  one observation and its revision, even after a later import.
- Use two distinct absolute in-origin URLs or paths beginning with a slash.
  Fragments, credentials and known sensitive parameters are rejected.
  Use the same concise labels for the same goal or audience. Comparison
  ignores case. It does not infer synonyms.
- For an explicitly approved pair, include `"approved_variant": true`
  and a short `variant_reason` such as “Different regional agreements”.
  The owner and post-change retest are always required.
- One v1 plan can contain 1–128 reviews and up to 16 distinct observation
  IDs within 256 KiB. IDs are unique and use 1–64 letters, digits, dots,
  underscores or hyphens starting with a letter or digit. Labels and the
  query are single-line strings of at most 512 bytes, URLs at most 4,096
  bytes. Omit unused fields. Unknown keys, duplicate keys and nulls fail.

```sh
site-lens review intent --run 1 --file ./intent.json --format markdown --read-only
site-lens review intent --run 1 --file ./intent.json --format json --read-only
site-lens review intent --run 1 --file ./intent.json --format html --read-only > intent.html
site-lens review intent --run 1 --file ./intent.json --out ./intent-review --read-only
```

The last command requires a new directory. Keep the resulting files
private. They can contain queries, URLs, owner labels, headings, measured
counts and intended actions. JSON includes the plan digest, crawl date,
source revision, provider period, filters and separate evidence per pair.

## Interpret the review

**Demand.** `shared_query` means both URLs had positive impressions for
the specified query in that set. It cannot establish that the pages
appeared together, competed, displaced each other or lost traffic.
The data window and crawl can be from different dates. Inspect deployment
history before attributing an outcome to current page content.

A measured zero on either URL produces `no_shared_impressions`, or
`related_without_shared_impressions` when an exact or near text match
exists. Missing observations produce `demand_unknown` or
`related_demand_unknown`. The demand record distinguishes
`not_provided`, `page_missing`, `impressions_unavailable`, `unknown` and
`suppressed`. Missing rows are possible even for a complete import.
No missing number is converted to zero. A partial set can document
two positive observations but cannot support a merge suggestion.

**Navigation and text.** Each side shows its click distance from the seed,
unique referrer and mandatory downstream counts, indexing evidence and
language. Shared referrers count distinct reachable source pages linking
to both destinations, including observed successful redirects. A missing
document has unknown counts. A missing path is unverified. Content evidence
distinguishes exact text, verified near matches and missing evidence. The
underlying graph and similarity limits remain visible.

**Owner review.** The result offers one suggestion per pair.

| Suggestion | How to use it |
|---|---|
| `keep` | Preserve an explicitly approved variant or separate documented goals when there is insufficient evidence of a shared query and overlapping text. |
| `clarify` | Review labels, titles and introductions for similar pages serving different audiences or for related pages where consolidation lacks support. |
| `consider_merge` | Investigate a possible consolidation only with complete positive demand, matching goals and audiences, identical main text, at least one shared reachable referring page and no recorded counterexample. Both pages must have observed paths, known unrestricted indexing and no mandatory downstream dependency. Verify unique tasks, conversion measurements and migration requirements with the owner first. |
| `investigate` | Resolve missing documents, intentional variants, uncertain demand or insufficient content evidence. Unknown or zero demand alone carries no negative implication. |

Expected variants, alternate-language declarations, titles, headings,
owner families, canonical relationships, partial evidence and navigation
dependencies can change the suggestion. Repeat the review after a fresh
crawl and a comparable measurement window. Preserve the original evidence
for comparison.

## Verification

```sh
go test -race ./internal/analytics ./internal/adapter ./internal/report -run Intent
```

The synthetic tests cover the four suggestions, revision pinning, filtered
query scope, measured zero, omitted and suppressed rows, incomplete crawls,
owner approvals, invalid URLs and safe rendering.
