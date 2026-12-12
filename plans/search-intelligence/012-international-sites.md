# 012 · Support multilingual and regional variants

## Goal

Audit locale clusters without assuming English text or a single host.

## Dependencies

[007](007-discovery-and-canonicals.md)

## Scope

- Includes `internal/normalize`, `internal/extract`, `internal/adapter`, `internal/report`.
- Excludes automatic translation.

## Checklist

- [x] Retain Unicode and encoded URLs, IDNs, content language, HTML language and direction. Separate requested locale, declared locale and detected text with confidence.
- [x] Join HTML, header and sitemap alternates. Validate BCP 47 syntax separately from engine-specific support. Test self, reciprocal, redirected, canonical and missing variants. Treat x-default as optional.
- [x] Add explicit regional request profiles, cookie-free comparisons and locale-aware tokenization. Use per-template review thresholds and keep unsupported segmentation unknown.

## Tests

- [x] Run `go test -race ./internal/normalize ./internal/extract ./internal/adapter ./internal/report`.
- [x] Test Japanese without spaces, Thai, Arabic RTL, accented paths, mixed scripts, script subtags, two countries sharing a language and a cross-host missing reply.

## Completion Criteria

- [x] Expected alternates survive normalization. No supported non-space-delimited fixture fails solely on whitespace word count.

## Verification record

[Regional audit guide](../../docs/locales.md) · The two-profile CLI fixture checks distinct response languages, noindex headers and cookie isolation. URL keys preserve mixed Unicode and escaped separators.
