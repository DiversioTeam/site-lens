# Recorded answer data

Use a frozen [question panel](retrieval.md) and a separate recording of
answer trials. A trial is one attempt at one exact wording. Keep the
original order of citations. Preserve failed attempts and explicit
abstentions so that a provider outage cannot look like a correct refusal.

Only use recordings collected with permission. The parser works offline
and never visits a citation or runs text supplied in the answer. Treat
recordings, prompts, detailed reviews and model logs as private. Remove
secrets and personal data before capture. Recognized URL credentials are
rejected, but a validator cannot identify all sensitive free text.

## Files and binding

The [synthetic recording](../testdata/review/answers.json) pairs with the
[retrieval example](../testdata/retrieval/panel.json) and the five local
pages on port 8787. It names run 1. The sample uses invented providers,
models, costs, human labels and answers. Even the rows marked `observed`
are synthetic fixtures. They demonstrate the import path without making
claims about any real provider.

An envelope contains `version` 1, a positive `run_id` matching the selected
crawl, the lowercase `panel_sha256` of the exact panel file bytes, an
optional `worker` receipt and a `trials` array. Formatting and line endings
are part of the panel digest. Use a fresh recording when the panel changes.
Do not update a digest merely to make an old trial fit new labels.

```sh
shasum -a 256 testdata/retrieval/panel.json
```

Use UTF-8 JSON with unique, known lowercase field names. Omit optional
fields that are unavailable. Nulls, trailing documents and differently
cased aliases fail validation. The panel and recording are each capped at
16 MiB. The recording can contain 1–5,000 trials. Use the panel’s
development questions to tune a process and reserve the holdout for
evaluation.

### Example trial

```json
{
  "id": "price",
  "query": "How much does Pulse cost per employee?",
  "locale": "en",
  "intent": "price",
  "kind": "observed",
  "source": "synthetic-recording",
  "provider": "example",
  "surface": "web-answer",
  "model": "fixture-1",
  "mode": "web",
  "recorded_at": "2026-12-11T10:00:00Z",
  "repeat": 1,
  "status": "answered",
  "cost_usd_micros": 430,
  "answer": "The standard Pulse plan starts at CAD 8 per employee per month.",
  "mention": "present",
  "citations": [
    {
      "url": "http://127.0.0.1:8787/pricing/",
      "claim": "CAD 8 per employee per month",
      "span": "Pulse pricing starts at CAD 8 per employee per month for the standard subscription."
    }
  ],
  "adjudication": {
    "reviewer": "reviewer-1",
    "reviewed_at": "2026-12-11T15:00:00Z",
    "correctness": "correct",
    "support": "supported",
    "reason": "The cited passage confirms the amount, currency and monthly billing unit."
  }
}
```

## Identity and grouping

- `id`, `locale` and `query` must match an exact primary wording or
  paraphrase on the frozen panel. Casing and whitespace matter. Split and
  approved sources come from the panel.
- `intent` identifies the underlying question being studied. Use one
  stable intent per question ID across all repeats, variants and sources.
  Questions can share an intent when they measure the same task. One
  intent cannot cross the development and holdout splits. The grouping
  depends on the operator’s study design.
- `kind` is `observed` for a permitted real observation and `simulated` for
  an experiment. Preserve the precise capture `source`, `provider`,
  product `surface`, `model` and retrieval `mode`. Keep unknown model
  versions visibly distinct from known ones. Local worker receipts and
  the reserved labels `baml-local` and `local-answer` require simulation.
- `recorded_at` uses RFC 3339 with an explicit UTC offset. The repeat number
  is an integer from 1 to 100. Within one UTC day, wording, ID and capture
  context, each repeat must be unique. An observation cannot overwrite
  an unsuccessful attempt by reusing its number.
- IDs, intents, worker versions and reviewer IDs use 1–128 ASCII letters,
  digits, dots, underscores and hyphens. Start with a letter or digit.
  Source, provider, surface, model and mode labels additionally allow
  colons, slashes and plus signs but exclude URL schemes and double dots.

## Successful, abstained and failed attempts

| Status | Required evidence |
|---|---|
| `answered` | A nonblank answer of at most 16 KiB and a mention classification. Include 0–24 citations. An uncited answer is valid data with no citation evidence. |
| `abstained` | An explicit mention classification, with an optional nonblank explanation of at most 16 KiB. No citations. The expected behavior comes from the panel. |
| `failed` | A failure code of `outage`, `timeout`, `budget_exhausted`, `cancelled`, `unavailable` or `invalid_response`. Omit the answer, citations and assessment. Omit mention or set it to `unknown`. |

A successful trial’s `mention` is `present`, `absent` or `unknown` according
to the recording. A mention alone says nothing about source selection or
accuracy. Any trial can include an externally measured `cost_usd_micros`
integer between 0 and 1,000,000,000,000. One dollar equals one million
microdollars. A recorded zero remains zero. An omitted cost prevents a
complete group total. Never estimate costs from answer length.

### Citation and human evidence

Each citation requires an absolute credential-free HTTP(S) document
`url` with no fragment, a `claim` copied contiguously from the answer,
and a `span` copied from the cited source. The three fields are each
limited to 4,096 bytes. Duplicate source, claim and span tuples are
rejected after URL normalization. Distinct claims from the same source
can have separate entries. Claim membership in the answer is checked
at import. Whether the source passage exists and supports the answer
needs separate review. A real quote can support the wrong unit, date,
qualifier, subject or negation.

When a person has reviewed a trial, include the reviewer ID,
`reviewed_at` at or after capture, the reason in at most 1,024 bytes,
`correctness` of `correct`, `incorrect` or `uncertain`, and `support` of
`supported`, `unsupported` or `uncertain`. Use `not_applicable` for
support exactly when there are no citations. Omit adjudication when
unreviewed. Human labels describe the supplied review and remain
independent of automated span verification.

For a simulation-only envelope the optional `worker` object has
`version`, `prompt_sha256` and `log_sha256`. The hashes are lowercase
64-character hexadecimal digests. Preserve the corresponding artifacts
independently. A digest identifies content and cannot establish who
generated it or whether a provider returned a particular answer.

## Reproduction checks

```sh
go test -race ./internal/analytics -run AnswerRecording
```

The sample records eleven trials, including repeated monthly and yearly
claims, an approved alternative at citation rank two, an outage, a
budget stop, a stale survey source, abstentions and untrusted markup.
Inspect the counts for each surface and split independently. The sample
is too small to infer broad provider performance.
