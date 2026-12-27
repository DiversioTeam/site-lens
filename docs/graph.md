# Internal navigation graph

Use a saved crawl to check whether a reader can get from the chosen seed
to an important destination through observed HTML links. The graph is
computed offline. It does not change issue counts, health or release verdicts.

```sh
site-lens query --run 1 --graph --format json --read-only
site-lens query --run 1 --graph --url-contains /guides/ --limit 20 --format markdown
site-lens query --run 1 --graph --to https://example.org/signup/ --format markdown
site-lens report export-links --run 1 --out ./observed-links.jsonl --read-only
```

Use the actual run ID and a destination from the site. Set `--to` to an
absolute URL to inspect one conversion path. It takes no filter or row
limit. An unobserved URL produces `destination_unobserved`. A document with
no recorded route produces `no_path_observed`, or `seed_unobserved` when
the run lacks an effective seed. The tool never visits the destination,
submits forms or interprets a path as evidence of a conversion.

## Read the evidence

- **Distance.** The requested seed can redirect. Its final HTML document
  is the root at zero clicks. A link to another successful redirect costs
  one click. A breadth-first walk finds the shortest observed path to each
  reachable page. At ties the walk examines destination URLs in lexical
  order. The path preserves the original target, effective destination,
  placement and anchor, with an ordinal where recorded. Unreachable
  pages have a null click count. Sitemap entries and owner inventory
  can start at crawl depth zero without having any inbound navigation.
- **Graph boundaries.** The graph uses saved successful HTML on the seed
  origin, allowing a same-host upgrade from default HTTP to HTTPS. An old
  `http://` link from an HTTPS page to its own host leads to the HTTPS page.
  It is no entry in `redirect_sources`, because nobody saw a redirect. Every
  source and effective destination pair counts once. Self links, external
  pages and non-HTML assets do not create routes. HTML links containing
  images count as links. The extraction placement `image` takes precedence
  over navigation and footer labels. A noindex page can still take readers
  to a destination. Canonical declarations annotate rows without collapsing
  pages. A broken or untested canonical needs follow-up in the
  [discovery audit](route-inventory.md).
- **Link provenance.** New crawls store repeated occurrences transactionally
  beside the unique placement edges. Positions start at one in each
  source's ordered list of accepted HTTP links, including offsite links.
  Each destination shows up to five examples ordered by source URL and
  position. `anchor_coverage` is `occurrences`, `deduplicated`, `mixed` or
  `none`. An old edge with no recorded position cannot prove how many
  times a reader encountered a link. The private JSONL export includes
  offsite links and self links too. It ends with a summary row. Keep all
  URL and anchor exports private.
- **Bottlenecks.** `required_by` counts other reachable pages whose
  every observed route passes through a particular document. The seed is
  excluded. A longer detour is a valid bypass. A link from an unreachable
  page increases the unique referrer count without creating a bypass.
  Test what happens when a mandatory intermediate route changes. Consider
  a direct contextual link if a shorter journey benefits users.
- **Disconnected clusters.** Group pages without a path from the root by
  connections among those pages, ignoring edge direction only for grouping.
  A lone document is a cluster of one. The representative is the lowest
  URL in lexical order. Investigate navigation, intended exclusions,
  language and template ownership before changing pages.
- **Minimum extra links.** A disconnected cluster can have multiple
  entry points that cannot reach each other. Within each cluster,
  collapse every mutually reachable group into a single vertex. Each
  resulting source vertex has no incoming connection from another group.
  It needs one link from an already reachable document to connect it to
  the root. Connecting all these sources is sufficient to reach all
  downstream groups. The `minimum_links` total assumes the observed
  graph is fixed, all pages should be reachable and any direct internal
  link is feasible. `entry_urls` gives the first URL in lexical order
  for each source as an example. The technical summaries show up to
  20 examples. Check editorial suitability and intended exclusions before
  acting. If no root was observed, there are no entry examples and the
  zero counter has no interpretation as a minimum.
- **Coverage.** Pauses, budgets, depth and growth guards, filters, blocked
  or missing internal pages, unknown identity, absent roots and incomplete
  manifests can leave alternate paths unseen. Inspect `incomplete` and
  `limitations` before interpreting any counts. Even an exhausted queue
  describes only the selected origin and captured markup. JavaScript
  interactions and links present only in a rendered snapshot are outside
  the graph.

The `graph.pages_detail` array is ordered by effective URL. The query
filters documents before returning up to 50 by default. Its `total_matched`
counts matches before the limit. Metrics refer to the full sample and a
filtered cluster keeps its original size. The technical HTML and Markdown
summaries prioritize disconnected documents and show up to 40. For the
full dataset use the detailed JSON report. The conversion path is available
as `graph_path` in the dedicated query response.

## Project absolute links onto a preview

An HTML preview can contain links to the public site. The ordinary graph
leaves those links outside the preview. For a separate, hypothetical
comparison, supply the exact public origin on the query command.

```sh
site-lens query --run 1 --graph --project-origin https://example.org --format json
site-lens query --run 1 --graph --project-origin https://example.org \
  --to https://example.org/signup/ --format markdown --read-only
```

The public origin must be a normalized HTTPS origin without a trailing
slash, default port, credentials, path, query or fragment. The preview
origin comes from the saved starting document. The origins must be
distinct. Use a current `url-v6` crawl. This operation always opens the
database read-only. No network requests, redirects, site edits or score
changes are made.

Only an existing HTML link to the declared origin can add a connection.
Its complete normalized request path and query must match a saved final
HTML document on the preview. Encoded slashes, trailing slashes and query
ordering remain significant. An HTTP URL, another subdomain, a different
port, an unsaved redirect source and a missing target cannot stand in for
that document. Recorded ordinary links still follow verified preview
redirects. Canonicals, inventory and sitemap membership never create edges.

Read the `projected_graph` JSON object alongside the ordinary query.

- `observed` and `projected` summarize the same saved documents. Their
  `click_depth` maps count pages at each reachable distance, with the
  root at zero. `without_path` counts the other saved documents.
- A `sitemap` summary compares reachability within one fixed set of
  saved HTML documents appearing in URL-set sitemaps. It counts each
  document once. `listed_by_public_url_only` identifies how many matches
  depended on substituting the declared public origin. Without URL-set
  evidence the entire summary is null. Feed entries and owner inventories
  are separate.
- `mapped_pairs` counts unique non-self source and destination pairs that
  matched. `added_pairs` excludes those already connected in the ordinary
  graph. `unobserved_public_targets` counts distinct public link targets
  without a matching saved document. The first 20 are shown in URL order.
  Redacted targets are excluded separately. An incomplete sample cannot
  establish an orphan or a broken public link.
- `routes` shows all saved pages by default. Filter the displayed rows
  with `--url-contains` and `--limit` without changing the totals. A null
  click count means no path was found in that graph. `projected_via`
  preserves the last recorded anchor target alongside the hypothetical
  destination. A `mapped` step changes the origin. An `observed` step uses
  an ordinary preview link. A projected path can contain both.
- Use `--to` with the absolute public or preview spelling of a saved
  destination to see `projected_steps`. Omit filters and limits in this
  mode. Use a separate query for `--simulate-links`. Verify the actual
  URLs and destinations with a separately authorized crawl after release.

## Compare a link proposal

Start from a reachable source where a link would help readers. Use the
final HTML URLs from the same run for both ends. Save a local `links.json`
file with the proposed anchor, owner and a check for the next crawl.

```json
{
  "version": 1,
  "links": [
    {
      "source": "/guides/",
      "target": "/guides/installation/",
      "anchor": "Install the application",
      "owner": "Documentation",
      "retest": "Verify a direct link from the guides page after publication"
    }
  ]
}
```

```sh
site-lens query --run 1 --graph --simulate-links links.json --format markdown --read-only
```

The simulation accepts 1–64 proposed links in one file up to 256 KiB.
It rejects self links, repeated connections, redirects and unknown pages.
Use an absolute URL or a root-relative path. Results compare observed and
hypothetical reachability and list up to 1,000 shortened or newly reachable
paths. The simulation makes no network requests, edits no pages and
preserves the original evidence. Compare a new crawl after deployment.

## Reproduce the checks

```sh
go test -race ./internal/adapter ./internal/report ./internal/storage -run Graph
GOMAXPROCS=4 go test ./internal/adapter -run '^$' -bench '^BenchmarkGraphSavedDocuments$' -benchtime=1x -benchmem -count=3
```

Tests compare directed bottleneck counts with a separate vertex-removal
walk for all 4,096 four-page directed graphs without self links. An
independent enumeration of entry subsets checks minimum extra links
on the same family of directed graphs. Tests
also exercise missing and malformed occurrence tables, partial discovery,
redirects, inventory-only pages, repeated anchors and escaped output.

The microbenchmark constructs synthetic saved documents with three
outgoing links each, including cycles and detours. It measures the graph
calculation alone. It excludes building the fixture, SQLite reads, network
time, crawl state and report serialization. Three single-iteration local
samples on macOS arm64 produced the following medians. Allocated bytes are
cumulative per operation. Peak resident memory can differ.

| Documents | Directed links | Elapsed | Allocated |
|---:|---:|---:|---:|
| 1,000 | 3,000 | 1.84 ms | 1.18 MB |
| 10,000 | 30,000 | 22.2 ms | 12.1 MB |
| 100,000 | 300,000 | 432 ms | 126 MB |

These are reproducibility observations for the synthetic workload. Measure
a full crawl separately when choosing production limits.
