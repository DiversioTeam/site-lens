# Limit repeated URL families

A single catalog or calendar can generate thousands of distinct links.
Use optional family limits to sample them while reserving space in the
queue for other routes. By default, ordinary query links such as `/article.php?id=13`
have no limit of their own. Each calendar gets twelve pages. A path
that differs only by a session ID after a semicolon (`jsessionid`,
`phpsessid`, `sessionid` or `sid`) gets five addresses.
Set `max_calendar_pages` or `max_session_paths` to zero to turn that limit off.

If any of these limits leave addresses out, completion says `budget`
even when the queue is empty. The command and reports give a count and name
the setting for each limit. Raise it and start a new crawl for more pages.

## Example configuration

Save this file as `sampling.json`. Choose limits that suit the site and
list essential routes in the [owner inventory](route-inventory.md).

```json
{
  "crawl": {
    "growth": {
      "max_query_variants": 12,
      "query_parameters": ["color", "size"],
      "max_calendar_pages": 24,
      "templates": [
        {"path": "/products/*/", "max_urls": 100},
        {"path": "/products/featured/", "max_urls": 10}
      ]
    }
  }
}
```

```sh
site-lens --config sampling.json crawl run https://example.org/ --inventory routes.json --max-urls 300
site-lens report generate --run 1 --format json --read-only > report.json
```

Substitute an authorized site and the run ID printed by the CLI. Inspect
`coverage.disposition_counts` for the number of unique URLs left out by
each rule and `coverage.dispositions` for the individual URL decisions.
A family limit leaves incomplete coverage. The report withholds health
scores when sampling has excluded a URL. Missing URLs cannot prove repairs.

## How the samples are chosen

The scheduler admits the first distinct URLs encountered in each family.
Navigation and sitemap order affect which examples are reached.
Scope, depth, URL filters and deduplication apply first. Each origin has
independent counters. Four types of caps are available.

| Reason in coverage | What shares the allowance |
|---|---|
| `session_limit` | Paths with different session IDs (`max_session_paths`). |
| `calendar_limit` | A path or query family with a valid date in a supported shape, as described below. |
| `query_family_limit` | One escaped path and the same parameter names. When `query_parameters` is present, only the selected values vary freely. Other values stay part of the grouping key. |
| `template_limit` | The matching full path template, including all query variants. A star matches exactly one nonempty segment. More literal segments win. Ties use configuration order. |

A URL that fits several caps must pass all of them. If rejected, it
consumes no slots. The first applicable rejection in the table above
is recorded. A rejected link still contributes to discovery, and a
sitemap entry retains its original manifest membership.

Explicit crawl seeds and inventory URLs, aliases and preferred destinations
are exempt from these family caps. They still obey the configured request
policy, other filters and global budgets. Admit priority routes before large
sitemaps. Family budgets carry across a [paused crawl](crawler-scheduler.md)
using saved admitted identities and the owner seed list. Replaying a crawl
requires the original settings.

### Query examples

With the example above, `/shop?category=boots&color=red` and
`/shop?color=blue&category=boots` share a cap of 12. A different category,
an additional size parameter or a different path uses a separate cap.
A URL with no selected parameter has no query-family cap. Omit
`query_parameters` to group all query variants by their set of parameter
names on each path.

Grouping decodes names case-sensitively and sorts them for comparison.
The original URL and parameter order still determine request identity.
Duplicate values of a selected parameter share its family. Malformed
query strings are excluded from query and calendar grouping, but can
still match a template.

### Calendar examples

The path must end in a valid `YYYY-MM`, `YYYY-MM-DD`, `YYYY/MM` or
`YYYY/MM/DD` suffix, with an optional final slash. The prefix, date
format, final slash and other query values stay distinct. For example,
`/events/2026/11/` and `/events/2026/12/` share a cap. Dated articles
such as `/news/2026/12/story` and numeric IDs do not match that family.

On paths without a date suffix, the check also recognizes a single ISO
month or date in `date` or `month`, or separate `year`, `month` and optional
`day` values. Use zero-padded months and days. A repeated date parameter
is ambiguous and is skipped by that check.

### Choosing safe bounds

Use at most 64 distinct parameter names and 64 path templates. Template
paths are case-sensitive and literal except for complete `*` segments.
The final slash matters. Supply Unicode directly and omit the origin,
percent escapes, query and fragment. Each template requires a positive
`max_urls`. A zero query or calendar limit disables that check.
Naming query parameters requires a positive query limit.

This is deterministic sampling. A short list of selected examples cannot
stand in for the whole family. Run a focused audit with higher bounds
before making decisions about unobserved pages. Keep independent
[network limits](crawler-robots.md) because URL families do not cap
redirects, retries or ancillary resource requests.
