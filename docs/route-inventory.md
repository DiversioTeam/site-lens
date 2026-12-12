# Route inventory and migration checks

An inventory records the owner's expectations. Combine it with a crawl and
[sitemap discovery](crawler-sitemaps.md) to identify contradictions. For
example, a working alias may be intentional but should still be reviewed if
it appears in the list of preferred pages.

## A first inventory

Save the following document as `routes.json`. Replace the example paths with
the intended pages of an authorized site.

```json
{
  "version": 1,
  "routes": [
    {
      "url": "/guide/",
      "family": "Documentation",
      "priority": 10,
      "visibility": "public",
      "preferred": "/guide/",
      "locale": "en",
      "aliases": ["/old-guide/"]
    },
    {"url": "/manual-v1.pdf", "migration_target": "/manual.pdf"},
    {"url": "/confirmation/", "visibility": "excluded"}
  ]
}
```

```sh
site-lens crawl run https://example.org/ --inventory routes.json --discover-sitemaps
site-lens query --run 1 --inventory --url-contains guide --read-only --format json
site-lens query --run 1 --indexing --read-only --format markdown
site-lens query --run 1 --policy --read-only --format json
site-lens report generate --run 1 --out ./review --read-only
```

Use the printed run ID. The input must be one JSON document up to 8 MiB.
Unknown fields, duplicate routes or aliases, fragments, credentials, negative
priorities and unsupported schemes are rejected before submission. Supply
absolute HTTP(S) URLs or paths beginning with a single slash. Inventory
entries expand the queue but cannot broaden the [network scope](crawler-robots.md).

| Field | Meaning |
|---|---|
| `url` | Required source URL. A bare host and its home slash share an HTTP identity. Other trailing slashes and query order remain significant. |
| `family` | Optional publisher label used for review. |
| `priority` | Nonnegative integer. The seed goes first, followed by explicit routes in decreasing priority and file order for ties. Derived targets and aliases precede manifest entries. Positive values also include that route in the [provider review](provider-policy.md). |
| `visibility` | `public` expects no indexing restriction. `excluded` expects an indexing exclusion. `unspecified` is the default. A robots denial alone cannot establish noindex. |
| `locale` | Expected HTML language, compared case-insensitively on the effective page. Missing evidence stays unknown. |
| `preferred` | Expected canonical declaration for a directly served page, or expected final URL if moved. Cross-site declarations remain visible even when that destination is outside scope. |
| `aliases` | Additional URLs expected to redirect or declare this route as canonical. A listed alias is reviewed separately. |
| `migration_target` | Expected final destination after a redirect, including files and PDFs. Use a separate inventory row to specify additional destination obligations. |

## Interpret the report

Start with `discovery.inventory_counts` for declared routes, then
`discovery.counts` for all routes. Every inventory row has a disposition
and reason codes. Derived aliases, manifest entries and pages with conflicting
or non-self canonical evidence can add rows. Queries return up to 50 matches
by default. `--limit` and `--url-contains` apply to the selected rows.
Counts in the nested audit describe the full run. The JSON report contains all
rows and the technical HTML provides a filterable sample of 100.

- **Conflict** identifies a contradiction such as `sitemap_noncanonical`,
  `duplicate_sitemap_entry`, `migration_redirect_missing`, `locale_mismatch`
  or `product_noindex`. Product-specific restrictions retain their own
  agent names. Verify whether a deliberate exception should change the
  inventory before editing a site.
- **Unknown** means some required observation is missing. A restricted
  origin, unavailable sitemap or untested destination cannot prove a pass.
  A confirmed conflict takes precedence on the source row while
  `canonical_target_state` records the separate target result.
- **Consistent** means no contradiction was observed for the checks that
  applied. This does not establish actual indexing, ranking or citation.

The audit checks distinct inbound source pages, generic and named
restrictions, sitemap and feed membership, and direct canonical edges
including cycles and chains. An ambiguous canonical cannot choose its
own winner. A public preferred route missing from a complete XML URL set
triggers review. A partial source makes absence uncertain. A feed alone
does not define the whole site. See
[canonical signals](https://developers.google.com/search/docs/crawling-indexing/consolidate-duplicate-urls)
and [migration guidance](https://developers.google.com/search/docs/crawling-indexing/site-move-with-url-changes).

Rule scores, discovery conflicts and provider controls appear separately.
Incomplete discovery or incomplete page coverage withholds the health score.
Changing the inventory changes the comparison profile. Reuse the same
expectations to compare deployments. Store inventories and crawl databases
privately. Keep credentials, personal information and confidential labels
out of input files.
