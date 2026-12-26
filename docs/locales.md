# Multilingual and regional audits

Site Lens separates a requested HTTP language preference, the languages
declared by the publisher, script and text hints, and alternate URLs.
The [HTTP semantics](https://www.rfc-editor.org/rfc/rfc9110.html#name-content-language)
of Content-Language refer to the intended audience. A multilingual audience
can legitimately differ from the main language of the HTML.

## Compare two language profiles

A profile supplies an explicit Accept-Language header for page requests.
Only redirects within one origin can share cookies. The same IP
location and crawler identity are used. A language preference alone cannot
simulate geolocation, a browser session, an account or a regional point
of presence.

When a site offers translated content, [Google recommends distinct
language URLs](https://developers.google.com/search/docs/specialty/international/managing-multi-regional-sites)
and alternate annotations. Its crawler can omit Accept-Language. The
comparison tests how the site responds to those preferences. An unchanged
English page by itself is insufficient evidence of a configuration error.

Save the following in a local JSON file such as `locales.json`.

```json
{
  "locale_profiles": {
    "canada-en": {"accept_language": "en-CA,en;q=0.9"},
    "canada-fr": {"accept_language": "fr-CA,fr;q=0.9"}
  },
  "locale_thresholds": [
    {"template": "guides", "path_prefix": "/guides/", "min_words": 120},
    {"template": "guides-fr", "path_prefix": "/guides/", "language": "fr", "min_words": 100},
    {"template": "contact", "path_prefix": "/contact/", "min_words": 0}
  ]
}
```

Use the same starting URL, source revision, scope and inventory for both
runs. Replace the example domain with an authorized site. Substitute the
actual run IDs printed by the CLI.

```sh
site-lens --config locales.json crawl run https://example.org/ --locale-profile canada-en --max-urls 50
site-lens --config locales.json crawl run https://example.org/ --locale-profile canada-fr --max-urls 50
site-lens query --run 2 --locales --format json --read-only
site-lens compare --base 1 --target 2 --locales --format markdown --read-only
```

Ordinary run comparisons reject incompatible profiles. The explicit
locale comparison pairs requested URLs and checks destination, HTML
language, Content-Language, text hash, direction, canonical and indexing
differences. An untested, failed or blocked URL is `unobserved`. There
is no score delta. Changes can also come from time, routing, a deployment
or other differences between captures. Check the original evidence before
attributing a change to language negotiation.

A profile name contains up to 64 letters, digits, dots, hyphens or
underscores and starts with a letter or digit. Declare up to 64 profiles
with a positive-weight language in each header. Headers are limited to
512 bytes. Thresholds use the longest path prefix on segment boundaries.
At equal depth a more specific matching HTML language takes precedence.
For example, `fr` also applies to `fr-CA`. A zero minimum disables the
short-text review on that family. With no override the existing 300-word
editorial threshold applies to eligible pages. Thresholds are internal
review preferences. They confer no search eligibility.

## Inspect alternate versions

The locale audit joins HTML head links, final HTTP Link headers including
PDF responses, and XML sitemap alternates using normalized URL identities.
It retains the channel, declared tag, resolved target, support status and
reciprocity result. A relative reference remains visible as
`relative_target`. Cross-host alternates do not authorize new requests.
An unseen target stays unverified. Use a permitted multi-host crawl to
collect reciprocal evidence and check the [scope restrictions](crawler-robots.md).

- A general language tag is checked with Go's
  [language parser](https://pkg.go.dev/golang.org/x/text/language) and
  [BCP 47](https://www.rfc-editor.org/rfc/rfc5646.html) conventions.
  Avoid underscores. A language tag may be valid in HTML but unsupported
  as a search alternate.
- The separate [Google hreflang profile](https://developers.google.com/search/docs/specialty/international/localized-versions)
  checks two-letter languages, optional script and country subtags,
  fully qualified destinations, self references and return links.
  `zh-Hant` and `zh-Hans-US` include script subtags. `es-419` is a valid
  language tag outside Google's documented country format. `x-default`
  is an optional unmatched-language fallback. No missing-fallback finding
  is emitted.
- Check conflicting labels, language mismatches, broken or redirected
  destinations, noindex, conflicting canonicals and inconsistent sets of
  variants. Differences in cluster membership are review items. An
  incomplete discovery source cannot prove a missing return link.
- HTML `lang` and `dir`, repeated Content-Language values, observed script,
  likely language, confidence and tokenization method stay independent.
  An Arabic or Hebrew script document without an explicit RTL or auto
  direction receives a review hint. See [W3C language declarations](https://www.w3.org/International/questions/qa-html-language-declarations).

## Unicode and limitations

The `url-v6` comparison key uses [IDNA lookup](https://pkg.go.dev/golang.org/x/net/idna)
to join Unicode and punycode hosts. It decodes unreserved query and path bytes. It normalizes escaped
path bytes, preserves encoded separators and repeated slashes, and keeps
the query's original order. The locale report can display both the DNS
spelling and a Unicode companion. Inspect the DNS spelling when similar
characters are ambiguous. An older identity version should be recrawled
before direct comparison.

Text classification is deterministic and advisory. Script counts over
the whole document provide strong hints for Japanese kana, Thai and
Hangul. A small lexical sample can provide medium-confidence hints for
Arabic, English, French, German or Spanish. Ambiguous text uses `und`
and unknown confidence. These labels are independent of the HTML language.
The classifier does not translate text or infer a country from a script.

[Unicode text segmentation guidance](https://www.unicode.org/reports/tr29/)
describes scripts requiring language-specific treatment. Site Lens skips
word counts for Chinese, Japanese, Korean, Thai, Lao, Khmer, Burmese,
Tibetan and Dzongkha. A page can also be skipped based on its text. For substantial
Han or kana content, Site Lens uses character tokens from a bounded
200,000-byte sample for topic signals. For unsupported dictionary
segmentation, such as Thai, the locale word count stays null. Both cases
skip whitespace-based short-text findings. The compatibility integer in
stored page facts uses zero when words were unavailable. Read the
locale evidence for the distinction. Missing historical headers, direction
or script evidence can require a new crawl.

## Verification

```sh
go test -race ./internal/normalize ./internal/config ./internal/crawl ./internal/extract ./internal/adapter ./internal/report
```

The synthetic fixtures exercise region and script subtags, UTF-8 paths
with escaped separators, profile redirects, cookie isolation, clustered
alternate links, partial discovery, restricted targets and stored versus
read-only rule evaluation.

A valid x-default link to the selector itself counts as a self-reference. Language pairs still need their own return links.
