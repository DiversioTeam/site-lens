# Review branch listing exports

Use a location register and a sanitized listing export to check for
differences in public addresses, visibility and branch links. The local
module joins those facts to the branch pages in one saved crawl. No
account, API token, network request, geocoder or provider write is involved.

## Run an offline review

Adapt the [synthetic branch example](../testdata/listings/branches.json)
to your run ID, capture dates and authorized locations. Keep the resulting
file outside the repository. The example uses invented addresses and
illustrates a storefront, a service-area business and a hybrid location.

```sh
site-lens review listings --run 1 --file branches.json --read-only --format markdown
site-lens review listings --run 1 --file branches.json --read-only --format json
site-lens review listings --run 1 --file branches.json --read-only --out ./branch-review
```

The output directory must be new. It contains private HTML, Markdown,
JSON and a manifest. Reports show branch paths, dates, checks, counts and
names of differing address fields. The module omits supplied street
addresses, postal values, phone numbers and observed website URLs.
It records the export’s SHA-256 digest. Review paths and owner labels for
sensitive information before sharing any artifact.

## Prepare the file

The v1 envelope contains a positive `run_id`, `as_of` date, `owner`,
`providers`, `branches` and `listings`. Use ISO calendar dates
(`YYYY-MM-DD`). The explicit as-of date determines the policy window.
A crawl captured after that date has unknown branch-page coverage.
The review uses the saved evidence date in UTC. It never substitutes
the machine's current time.

| Field | Interpretation |
|---|---|
| `providers` | Choose `google-business`, `apple-business` or both. |
| `branches[].id` | Unique stable code of up to 64 ASCII letters, digits, dots, underscores or hyphens, starting with a letter or digit. |
| `branches[].kind` | Use `storefront` for public premises, `hybrid` for public premises plus customer visits, or `service_area` for service away from the business address. |
| `branches[].path` | Intended root-relative branch page on the crawl origin. The reviewer checks saved HTML and redirect evidence for that page. |
| `branches[].public_address` | Required for storefronts and hybrid locations. Include street, locality and an uppercase two-letter country. Region and postal code are optional. Never supply a service-area street address. |
| `branches[].require_website` | Optional owner rule. Set true to review an explicitly absent link regardless of a listed phone. |
| `listings[].branch`, `provider`, `observed_on` | One row per declared branch and provider, dated no later than the review. Omitted pairs remain unknown. An empty array means no observations. |
| `address_visibility` | `public`, `hidden` or `unknown`. Only include a `public_address` for a public storefront or hybrid row. |
| `website_state` | `present`, `absent` or `unknown`. Supply `website_url` only when present, as an absolute HTTP(S) URL without credentials or fragments. |
| `phone_present` | Optional boolean declaring a reported branch phone. Omit when unknown. Never send the number itself. |

The file is a single UTF-8 JSON object up to 2 MiB with 1–1,000 branches
and at most two providers. Duplicate keys, nulls, unrecognized fields,
unknown providers, overlapping branch-provider rows and hidden address
payloads fail validation. If a service-only address appears publicly,
record visibility as `public` and omit the street information. The
review will flag the exposure without collecting the address.

## What the checks mean

- The address comparison uses the owner-supplied public address as the
  expected value. It normalizes Unicode NFC, case and repeated whitespace.
  It does not infer equivalent street abbreviations, coordinates, postal
  conventions or translations. A missing optional field on one side
  remains unverified. Check the page itself to confirm the displayed
  location. A successful HTML response alone cannot establish its address.
- Website comparisons use the expected branch page and the shared URL
  identity rules. Query order, non-default ports and trailing slashes can
  distinguish destinations. A recorded same-host HTTP upgrade can establish
  the HTTPS origin. Alternative links can be intentional. Review an
  observed difference instead of automatically editing either source.
- The branch page is `observed`, `redirect`, `http_error` or
  `unobserved`. It is evaluated separately from the listed URL.
  A crawl never proves ownership, eligibility, listing verification,
  actual delivery to customers or provider ranking.
- A pair is `match`, `review` or `unknown`. A known difference can coexist
  with incomplete evidence. Inspect `incomplete`, `pack_status` and
  `reasons`. A missing listing row cannot prove a branch is missing from
  an engine. Inactive guidance does not suppress an observed difference
  from the owner’s register.

## Versioned provider guidance

Both v1 packs were reviewed on **11 December 2026**. Their local
interpretation applies from 11 December 2026 inclusive until
11 June 2027 exclusive. These dates are Site Lens review boundaries.
They make no assertion about the dates on which an engine changed its
rules. A result outside the interval or an observation predating
activation has unknown provider guidance. Recheck official sources and
renew the pack version and its boundary tests before extending that period.

| Pack | Scope and reviewed basis |
|---|---|
| `google-business` | Staffed premises can have a public address. Service-only operators should hide their address. A branch-specific phone can be an alternative to a website. Absence of a website with unknown phone presence remains uncertain unless the owner explicitly requires the link. See [Google Business Profile guidelines](https://support.google.com/business/answer/3038177?hl=en) and [address visibility](https://support.google.com/business/answer/2853879?hl=en). |
| `apple-business` | This pack covers physical place cards. Review the public address against the customer-facing website, and prefer the specific branch page where available. The module makes no eligibility judgment about service-only organizations. See [Apple Business location attributes](https://support.apple.com/en-in/guide/business/abcbdc543423/1/web/1). |

## Verification

```sh
go test -race ./internal/listings
```

The fixtures cover both activation boundaries, an earlier observation,
missing rows and optional fields, known and unknown phone alternatives,
private service locations, HTTP upgrades and errors, malformed files,
duplicate declarations, and escaped output. The local HTML markup profile
is separate. See [site profiles](profiles.md).
