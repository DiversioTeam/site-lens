# Optional local answer simulation

The core CLI audits [recorded answers](answers.md) offline. A separate
TypeScript worker can produce **simulated** trials from a frozen question
panel and an existing BM25 benchmark export. The worker is independent of
the crawler and the Go build. Start it as a separate job after crawling.
It cannot change stored evidence or issue scores. No model weights are
bundled. The local simulation cannot measure a public answer provider.

## Install and test

From the repository root, use Node 24 with npm. Installation can download
the pinned BAML native runtime and development tools. Generated clients
are ignored by Git and rebuilt from the reviewed BAML function.

```sh
npm ci --prefix tools/answers --ignore-scripts --no-audit --no-fund
BAML_LOG=off npm --prefix tools/answers run generate
npm --prefix tools/answers run check
npm --prefix tools/answers test
```

The test starts a temporary HTTP server on loopback. It runs a static
Go build, saves a synthetic crawl and BM25 export, exercises the actual
BAML request builder and parser with scripted server responses, and sends
the output back through the Go evaluator. It tests redaction, rejected
redirects, invalid citations, timeouts, cancellation, retry caps, prompt
label isolation, panel binding and no overwrite. No live model is needed.

## Simulate on reviewed input

Use only an authorized, locally hosted model with a compatible
[chat completions endpoint](https://docs.boundaryml.com/ref/llm-client-providers/ollama).
The operator controls the local server. Check that it has no external
forwarding, tools, credentials or unnecessary retention. Even a loopback
proxy can be configured to forward data. Review the panel and text for
private content before use. The worker does not load the database.

```sh
# Run from the checkout after building the CLI. Substitute your own run,
# panel, local model label and port. Use a fresh, private directory.
work="$(mktemp -d)"
panel="$PWD/questions.json"
./site-lens --db audit.db benchmark --run 1 --questions "$panel" \
  --split holdout --format json --read-only > "$work/benchmark.json"

npm --prefix tools/answers run simulate -- \
  --questions "$panel" --benchmark "$work/benchmark.json" \
  --port 11434 --model local-model --split holdout --repeat 2 \
  --max-calls 24 --retries 1 --timeout-ms 15000 --duration-ms 120000 \
  --max-bytes 524288 --out "$work/simulated"

./site-lens --db audit.db review answers --run 1 --questions "$panel" \
  --file "$work/simulated/answers.json" --out "$work/review"
```

Use absolute input and output paths with npm because the package runs
from its own directory. Use the development split for tuning and hold out
a separate set of questions. The question ID is the default independent
intent. Keep related paraphrases under one question. There is no external
retrieval, tool use, provider login or automated publication.

## Evidence and limits

- The worker checks the exact SHA-256 of the panel and each excerpt.
  It selects up to three eligible passages in the saved BM25 order.
  A source with query parameters, a fragment or embedded credentials is
  skipped. Only the question, locale and numbered excerpt texts go into
  the function. The model receives no approved URLs, reference answers,
  evaluation labels, site credentials or filename. The submitted span
  must occur verbatim in its numbered excerpt. Go independently checks
  the original evidence again at review time.
- [BAML logging](https://docs.boundaryml.com/guide/development/terminal-logs)
  is disabled. The generated TypeScript client builds the request and
  parses a typed answer. A separate bounded transport sends only a
  non-streaming POST to `127.0.0.1` on the selected port, at
  `/v1/chat/completions`. No redirect following or tool definitions.
  The local service is part of the trust boundary. URL, email, phone
  and common credential redaction is a limited safeguard, and can also
  remove benign text. Operator review is essential.
- Each input is limited to 16 MiB. The selection has at most 500 trials
  and 1–10 repetitions. Default limits are 30 calls, 512 KiB of request
  bodies, 15 seconds per request and two minutes of request time overall.
  The hard maxima are 500 calls, 4 MiB, 60 seconds and 15 minutes.
  The model gets a 480-token output request and the transport caps the
  response at 64 KiB. An explicit model mismatch or non-stop finish
  reason is rejected. When a server omits its model identifier, the label
  reflects the requested model. These limits cannot cap the model server's total
  resource use. Monetary cost remains unknown.
- The default is zero retries. Up to two retries are allowed for a
  timeout or outage. Each consumes the original call and byte budgets.
  An interrupt cancels in-flight HTTP, records cancelled trials and
  exits with code 130. Budget and availability failures are distinct
  from a model's explicit abstention.
- The private output directory contains `attempts.json` with versions,
  timing, counts, failure codes and hashes, plus `answers.json` with
  trials, prompt and log digests. No raw prompts or provider errors are
  copied to the log. The files are not signed. Keep the inputs for
  reproducibility. All worker responses carry the simulated label.
  Mention classification and correctness stay unknown without independent
  review. See [recording requirements](answers-data.md).
