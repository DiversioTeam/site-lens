# Reviewing structured entities and visible facts

The entity audit combines stored JSON-LD with [passages](retrieval.md) from the same page and crawl. Use it to investigate a different price in a template, an article without an expected author, or an unresolved reference. Findings in this view are independent of health scores and release decisions. The ordinary extraction rules still report malformed JSON and typed markup coverage separately.

## Inspect a run

```bash
site-lens query --run 1 --entities --url-contains /plans/ --format json --read-only
site-lens query --run 1 --entities --limit 20 --format markdown --read-only
site-lens report generate --run 1 --format technical --read-only
```

The JSON query counts matching pages before applying the limit. It preserves the original page and finding order. A limited query ranks only the returned pages. Use the full report to review the entire crawl.

Markdown and technical HTML show conflicts with a supporting passage first, followed by provider and owner checks, invalid declarations and other review items. Unverified fields come last. Within each tier the original document and finding order is stable. Markdown shows up to 20 findings. Technical HTML selects up to 30 pages with entity evidence and five findings per page. Counts identify additional findings available in JSON and any pages outside the query limit. Treat these outputs as private since they can contain source excerpts.

A discrepancy has two evidence locations. For example, `script[2]/@graph/1/price` can identify a declared amount of 8, while passage 4 of the same page says “Basic costs CAD 18 per month.” Check the subject, currency, unit, dates, conditions and source passage hash before changing either value. A field marked `unverified` had no unambiguous corroboration. It does not establish an incorrect claim.

## Owner profiles

The optional top-level configuration below requires an article and offer on specific route families. The crawl stores the requirements in its configuration snapshot. A later report reads the original settings. Each profile applies to its path and descendants on the crawled site. The prefix `/news` matches `/news/article` and excludes `/newsletter`. One compatible entity must satisfy the entire profile. Fields are case-sensitive and can traverse up to three segments through embedded or linked nodes.

```json
{
  "entity_profiles": [
    {"prefix": "/news/", "type": "article", "required": ["headline", "author.name", "datePublished"]},
    {"prefix": "/plans/", "type": "offer", "required": ["priceSpecification.price", "priceSpecification.priceCurrency"]},
    {"prefix": "/courses/", "type": "course", "required": ["name", "description", "provider.name"]}
  ]
}
```

Supported owner types are `organization`, `article`, `breadcrumbs`, `offer` and `course`. An empty required list means a matching type is expected. Omit profiles to review existing markup without requiring any template to use a particular entity type. Up to 64 profiles and 16 property paths per profile are accepted. Missing required fields remain unknown when alternate formats, incomplete capture or an unsupported context prevent a reliable determination.

## Reading the layers

| Layer | Interpretation |
|---|---|
| Syntax | Each captured script has a one-based number, SHA-256 digest and status. A document with malformed and typed scripts contributes to both coverage counts. Empty objects do not earn typed coverage. Raw scripts stay in the local crawl database. |
| Vocabulary | The pinned `schema-org-subset-2026-12-v1` interpretation handles selected [JSON-LD 1.1](https://www.w3.org/TR/json-ld11/) constructs, including arrays, `@graph`, type lists, local namespace aliases, `@value`, `@language` and references. It checks selected value shapes. The full JSON-LD expansion algorithm and full schema vocabulary remain outside this implementation. |
| Provider | Checks look for selected required and recommended properties. `fields_observed` concerns field presence only. The [general structured data policy](https://developers.google.com/search/docs/appearance/structured-data/sd-policies) also requires representative, visible information. No result guarantees eligibility or search display. |
| Owner | Applies the route profiles captured with the run. A publisher can require fields that a search provider only recommends. |
| Visible | Compares declarations to eligible text in the same document. Matched fields carry the source location, passage number, text hash and redacted text. Conflicts require a same-subject candidate and remain review items. |

### Provider checks

- [Organizations](https://developers.google.com/search/docs/appearance/structured-data/organization) and [articles](https://developers.google.com/search/docs/appearance/structured-data/article) have recommendations for this review. Examples include an organization name and URL or the article headline, byline and publication date. Multiple authors can refer to separate named entities.
- [Breadcrumbs](https://developers.google.com/search/docs/appearance/structured-data/breadcrumb) need at least two list entries, distinct positive positions and labels. The last entry can omit its target.
- [Product snippets](https://developers.google.com/search/docs/appearance/structured-data/product-snippet) can use an offer, review or aggregate rating. An Offer can carry price directly or through a price specification. The aggregate offer profile checks low price and currency. The currency-format review uses a local ISO currency table.
- [Course lists](https://developers.google.com/search/docs/appearance/structured-data/course) have individual name and description checks, plus a provider recommendation. A single course node does not establish list-level requirements across pages.

### Evidence boundaries

- Only the built-in Schema.org context addresses and supported local aliases are interpreted. Missing contexts are labeled `implicit`. Unknown remote contexts are marked for review. The audit never contacts a context URL or fetches an entity ID. Node identity is local to this page and language. Repeated definitions of the same ID can provide complementary fields. References record their target source path when resolved. External targets can remain unresolved.
- The comparison recognizes names, identifiers, ISO dates and selected [offer](https://schema.org/Offer) and [unit price](https://schema.org/UnitPriceSpecification) values. It uses explicit currency codes, a single recognizable amount per passage, English availability and starting-price cues, billing periods and billing units. It avoids comparing incompatible currencies or monthly and yearly amounts. Locale-specific amount formats, translations and ambiguous tiers need manual review. A static scan cannot establish CSS visibility or all interactive prices.
- Availability is matched or contradicted only if everything the page says about the stock of that product is clear and names one state. A table, a label, a question, a count or a related product below the same heading leaves the field unverified, so a person decides.
- A price is compared only if it is the one number on its line and names its currency code. `USD 899 2 in stock`, `$99 USD NOW 79` and `$899` are not compared, because another number or currency could be meant. A percentage such as `19% VAT` does not count as a number here. A crossed-out amount (`<del>`, `<s>`) and a saving ("You save USD 20") are never taken for the price. If a line is left open like this, no other amount on the page then contradicts the price.
- `data-nosnippet` and hidden text are excluded from passage evidence. Legacy runs lacking passages cannot prove a visible mismatch. Microdata and RDFa have separate presence flags. A missing observation is distinct from an observed absence. Future format adapters can map item scopes and RDFa subjects to the same source-linked field model before enabling parity checks for those formats.
- The parser limits each page to 64 scripts and 1 MiB of script data, 96 nodes, 16 graph levels, 1,536 traversal steps, 256 field inspections, 192 profile checks and 96 findings. Passage capture has its own limits. Inspect `truncated` before drawing conclusions about missing evidence.

In the coverage summary, `pages_for_review` counts any finding.
`pages_with_only_unverified_fields` counts pages whose only findings lack
a clear witness. `pages_with_visible_conflicts` requires at least one
disagreement with a recorded passage. The remaining reviews can concern
conditions on an otherwise matching price, missing profile properties,
invalid syntax or other checks. A page with several conflicts counts once.
