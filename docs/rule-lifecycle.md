# Quarterly rule review

Run an evidence review when a quarter closes and before changing a rule's
severity, retirement status or release implications. This is a manual
workflow. Site Lens collects no usage telemetry, schedules no job and
changes no production policy through this command.

```sh
site-lens rules review --file testdata/ruleaudit/quarter.json --format markdown
site-lens rules review --file testdata/ruleaudit/unmeasured.json --format json
```

The [quarter example](../testdata/ruleaudit/quarter.json) uses fabricated
measurements solely to demonstrate the calculation. The
[empty example](../testdata/ruleaudit/unmeasured.json) shows how to report
a quarter with no observations. JSON is the default. Store private review
files and results outside the repository.

## Version 27

Three checks look at more of a page, and one leaves something out. No codes
were added or retired.

- `unlabelled_link_element` also covers a link with an empty address
  (`<a href="">`). Like a bare `#`, another link never counts as its name.
- `unnamed_button` also covers an element that only its role makes a button,
  such as `<div role="button">`. A link with an address stays a link.
- `broken_internal_link` and `internal_link_to_redirect` also cover an old
  `http://` link on an `https://` page. The crawl reads such a link at its
  `https://` address. With `crawl_external` the link counts as external.
- `broken_internal_link` leaves out addresses that answer 401 or 403. They need
  a sign-in or turned the crawl away. Reports list them apart (`closed_urls`),
  and they do not lower the score. A report on an older run keeps its verdict.
  A preferred address, a sitemap entry or a language version with such an answer
  counts as not verified.
- A control is left out when `::before` or `::after` in the page's own styles may
  add words, or when a directive of Vue, Alpine, Angular or Knockout may fill in
  the name. Only a browser knows the result, so a comparison says "unobserved"
  and never "fixed". Invisible characters and icon-font characters are no
  name.

A page can get a finding that it did not have before, without any change to
the page. `compare --re-eval` with an older run calls it first seen and leaves
the scores out, because the older run did not save these facts. Raise
`seo.CaptureVersion` together with the rules version. An older program then
refuses the run and does not misread it.

An older program still reads the runs that it made. Its `crawl issues` then puts
the findings of its own rules in place of newer ones. Do not go back to an older
version on a database that you use for release checks.

Review a fresh baseline before using one for a release decision.

## Version 26

The forwarding warning replaces content checks on a short HTML refresh.
Recheck the destination after changing to a server redirect. The examples
cover self links, loops, blocked targets and pauses. Check the address
count before treating a repeated element as a shared template.
Review script bindings in a browser. Heading placeholders are warnings
at most. A missing main area without navigation and occasional search
exclusions are informational. Check the starting address separately.
An HTML fallback or a redirect away from a guide counts as a missing guide.

Short text and a missing preferred address are hints. An observed empty
body still earns a warning. When identical pages have different addresses,
`page_alias` already covers them. An unnamed link is a hint if another
link on the page names the same destination. A section address such as
`#prices` is a destination of its own. A bare `#` never counts as named. All unnamed links on that
page must have a named alternative. Missing target evidence keeps the
warning. Wide characters count twice for title and description limits.
These changes share the `extraction-issues-v26` revision, released in 0.4.0.
Saved findings keep their original severities until re-evaluation.

One revision covers these changes. No codes were retired. The local
fixtures check the examples, not precision on a representative sample.
The new preferred address warnings distinguish a redirect back
(`canonical_target_return`), a redirect elsewhere (`canonical_target_redirect`)
and a second preference (`canonical_target_chain`). Only recommend changing
links after a direct 200 and a saved destination. Recheck with a fresh crawl.

A heading skip caused only by the same template element is information.
The element must appear on at least three affected pages and at least
80% of them. A bare tag alone cannot identify a template. A page with
a separate content skip remains a warning.

Title and description length checks are information in version 26.
Only empty or missing text keeps the warning. Display space varies.

The new field hint uses information instead of an unnamed field warning.
The new address check replaces duplicate metadata and wording findings
for identical text. Default text in a title, description or main heading
now counts as unfinished template text.
These changes affect gates that count warnings or errors. Review a fresh
baseline before using one for a release decision.

## Version 25

The `search_crawler_blocked` check warns when a web search crawler
cannot read a saved page. It becomes an error for the starting address
or a majority of saved pages. Check the destination after a redirect.
A blocked start counts even if no page was saved. A new crawl records
web search policies even in that case. Older checks with only a single
path keep their findings, including training restrictions. New crawls
treat training access as a choice. No codes were retired.

## Version 24

The same codes and severities apply. A label ignores nested controls.
An image title can supply a missing name. Canonical paths include pages
excluded from search. Compare search scores only for the same pages.

## Version 23

One revision covers protected email links, accessible heading names and
search checks on pages excluded from search. No codes or severities changed.
Older captures lack some names and examples. Crawl again to collect them.

## Version 22

One revision covers the structured data and text length corrections.
New pages record Schema.org types in Microdata and RDFa. Older observations
of markup alone do not prove a type. The JSON-LD count still measures
JSON-LD alone. Title and description limits use display width.
The catalog test checks the version, codes, categories, severities and titles.
No rule changed severity or was retired.

## Collect evidence

1. Choose an owner and freeze the quarter, rule version, eligible document
   types, templates and locales. Define the unit, such as one page or one
   referring-page and destination pair. Preserve the sample selection,
   source revision and adjudication method in a private register.
2. Independently label both flagged and unflagged cases. Use representative
   traffic and deliberately difficult counterexamples. Keep each sample
   population explicit. A collection of flagged cases alone cannot reveal
   missed defects in unflagged cases. A second reviewer should adjudicate
   disputed outcomes.
3. Separate unavailable evidence from known negatives. Break out distinct
   populations in separate plans if they use different units or sampling
   methods. Convert confirmed misses and false alarms into safe regression
   examples following the [rule authoring guide](rule-authoring.md).
4. Define a consistent repair clock and eligibility denominator for adoption.
   Record completed durations without user identifiers and retain how many
   eligible cases lack a duration. Track an accepted recommendation separately
   from a verified repair.
5. Check the [provider registry](provider-policy.md) against primary guidance.
   Record changes, uncertainty, applicable dates and retest plans. A provider
   change can invalidate an otherwise strong historical result. Review
   registry dates between quarterly evaluations as well.
6. Archive the input, output, exact tool version, source revision, sample
   selection, receipts and human decisions together. Compare only equivalent
   samples. A rate from one quarter cannot establish what caused its change.

## Input contract

Supply one UTF-8 object of at most 1 MiB with unique lowercase keys. Omit
unobserved optional blocks. Nulls, extra fields and repeated codes are
rejected. Receipt IDs use 1–96 ASCII letters, digits, dots, underscores or
hyphens and begin with a letter or digit. Use opaque receipt IDs without
names, tokens, request payloads or individual records.

- `version` is 1. `quarter` uses `YYYY-Q1` through `YYYY-Q4`. The inclusive
  `as_of` date must fall within that calendar quarter. The report flags a
  partial quarter. Use the cutoff date even when reviewing later.
- `evidence_type` must be `synthetic` or `reviewed`. The latter is an owner
  declaration. The tool cannot independently authenticate a receipt.
- `rule_version` must match the compiled extraction catalog. A historical
  comparison needs the reader and sample definitions appropriate to that
  version. An empty `rules` array is valid. Omitted active rules appear in
  `unmeasured`.
- Each rule sample needs an active `code`, an `evidence` ID, and explicit
  nonnegative integer `tp`, `fp`, `tn`, `fn` and `unjudged` counts. At least
  one case must have a judgement. Each input count is capped at one billion.
  Optional `templates` and `locales` count distinct groups represented among
  judged cases. `misses_reviewed` counts reviewed false negatives.
- Optional `fixes` requires `eligible` and `minutes`, an array of up to
  10,000 nonnegative integer durations, one per completed and timed fix.
  The median averages the two middle durations for an even sample. The
  90th percentile uses the nearest rank rounded up. These statistics cover
  timed fixes only. Missing or unresolved cases can bias them downward.
- Optional `adoption` requires `applied` and `eligible`. Both are independent
  of the labelled sample size. Applied recommendations cannot exceed the
  eligible population.
- With `provider_checks`, supply the compiled `provider_registry` version.
  Each check identifies a unique registered `product`, `purpose` and
  `token`. Include an in-quarter `checked_on` through the cutoff, an
  `evidence` ID, a plain-text `note` of at most 512 bytes and a `state`
  of `changed`, `unchanged` or `uncertain`. The JSON report includes each
  selected registry reference. The command performs no live verification.

| Measurement | Calculation |
|---|---|
| Judged | TP + FP + TN + FN. Unjudged cases stay separate. |
| Precision | True positives / all positive findings labelled by a reviewer, TP / (TP + FP) |
| Recall | True positives / all labelled defects, TP / (TP + FN) |
| Miss rate | False negatives / all labelled defects, FN / (TP + FN) |
| Adoption | Applied recommendations / eligible recommendations |

JSON rates are fractions. Markdown displays percentages. A zero denominator
returns null and displays as unavailable. In the synthetic missing-title
sample, precision is 99/100 and recall is 99/103. Only two of four misses
have been reviewed. The median is three minutes across four timed cases
out of six eligible. Adoption is five of eight.

The [review targets](search-intelligence-review.md) suggest inspecting
samples below 100 flagged cases, precision below 98%, unreviewed misses
and narrow template or language coverage. These are local prompts for
further investigation. The figures do not establish statistical confidence
or approve a release gate. AI access checks also require review of the
publisher's intent. A deliberate training exclusion can be correct.

## Retirement and aliases

The [source registry](../internal/ruleaudit/catalog.go) freezes 42 codes
from `fda8690` at `extraction-issues-v11`. All 42 are still present in
`extraction-issues-v27`. Eighteen additional codes are active, giving 60
total. **No code was removed or renamed in this comparison.** The retirement
and alias lists are empty. This comparison covers identifiers. Eligibility,
scoring or severity can change while an identifier survives.

| Added code | Review focus |
|---|---|
| `canonical_conflict` | Conflicting declared destinations |
| `canonical_cycle` | Preferred pages that point back to each other |
| `canonical_target_chain` | A second preferred page |
| `canonical_target_redirect` | A redirect to another address |
| `canonical_target_return` | A redirect back to the source |
| `canonical_target_broken` | Observed failure at a preferred address |
| `invalid_hreflang` | Invalid alternate language tags |
| `page_alias` | The same text, title, description and images at unrelated addresses |
| `placeholder_only_field` | A text field named only by its hint (information) |
| `script_only_content` | A page that arrives with scripts and no content |
| `meta_refresh_loop` | Pages that forward to each other and never open |
| `meta_refresh_redirect` | A page that forwards within ten seconds |
| `multiple_titles` | Different titles in one page head |
| `nosnippet` | Observed preview restrictions |
| `search_crawler_blocked` | Access to the pages read under robots.txt |
| `unnamed_button` | Button names in visible HTML |
| `unlabelled_form_field` | Form labels and other accessible names |
| `x_robots_noindex` | HTTP indexing restrictions |

When adding a rule, register its code in the source history alongside its
definition. Retain all previous identifiers. A removal requires a reviewed
`Retirement` record with the old code, `retired_in` extraction version,
reason and migration guidance. Use `replacement` only for a direct alias
to an active code. Leave it absent when the semantics differ and document
the replacement procedure. Duplicate retirements, active or unknown retired
codes, missing migrations, cycles, alias chains and unknown replacements
fail validation. Neither user input nor the registry silently rewrites old
findings. Re-evaluate only the facts available in the original capture.

```sh
go test -race ./internal/ruleaudit
go vet ./internal/ruleaudit
```
