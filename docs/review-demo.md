# Try the three private reviews

From a checkout with Python 3.9 or newer, the Go toolchain and cached
modules, run this command. It uses a fresh temporary directory and leaves
the resulting reports available for inspection.

```sh
work="$(mktemp -d)" && GOPROXY=off go build -o "$work/site-lens" ./cmd/site-lens && python3 scripts/review-demo.py "$work/site-lens" --out "$work/review"
```

The script serves a seven-page English site at an ephemeral loopback
address. It supplies a private database, empty credential environment,
bounded crawl settings and the synthetic revision `guide-v2`. It stops
the site before importing any observations or generating reviews. No
browser, provider account, remote crawl or live measurement is involved.

Open the three printed `review.html` paths. Each directory also has
`summary.md`, `review.json` and `manifest.json`. The script verifies
the SHA-256 digests for the plan and outputs and checks that the review
commands leave the SQLite database unchanged.

| Review | What to look for |
|---|---|
| Dated claims | Both pages describe the approved starting rate of CAD 8 per employee per month. The research page has the expected 250 participants but still describes the spring pilot. Inspect the earlier passage before deciding whether its historical context is intentional. |
| Search intent | The installation pages share exact main text, one referring page and the same declared audience and goal. The synthetic desktop query records 240 impressions for one URL and 180 for the other. A suggestion to review a merge requires an owner decision. |
| Release outcomes | Click-through rate rises from 5% to 10% for the treatment and from 5% to 6% for the control, a difference of **+4 percentage points**. The qualified session share rises by 20 and 5 points respectively, a difference of **+15 points**. One matched pair cannot support an interval. |

The demo adapts the [synthetic JSON inputs](../testdata/review/) from
`https://example.org/` to the loopback origin in the temporary directory.
It imports the query observation first, followed by before and after page
measurements. It then combines the two outcome examples into one plan.
The URL move is an explicit example mapping. The crawl captures a single
post-release site, so prior crawler policy stays unknown.

Inspect the unmatched route, user-agent-only bot row, unknown referrer and
suppressed mention count. They are intentional tests of missing evidence.
The sample numbers demonstrate the calculation and cannot establish the
effect of an actual release. See [outcome data](outcome-data.md) and
[comparison methodology](outcomes.md) before using real measurements.

With an existing executable, `python3 scripts/review-demo.py ./site-lens`
creates a fresh temporary destination automatically. An explicit
`--out` must point to a new directory. No existing report is overwritten.
