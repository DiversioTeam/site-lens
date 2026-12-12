# Reproduce the December 2026 baseline

This diagnostic uses the public CLI, synthetic responses and a fresh temporary database. It records observed behavior at `fda8690`. The [product review](../../docs/search-intelligence-review.md) explains which results should change. Do not turn the old scores into expected product behavior.

From the repository root with Go and Python 3, run the following block. After the normal Go dependencies are installed, all fixture traffic stays on loopback. The temporary binary and database are discarded.

```bash
python3 - <<'PY'
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import json
import subprocess
import tempfile
import threading

class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        status = 200
        headers = {"Content-Type": "text/html; charset=utf-8"}
        body = (
            '<!doctype html><html lang="en"><head><meta charset="utf-8">'
            '<title>Testing useful content</title>'
            f'<link rel="canonical" href="{origin}{self.path}">'
            '<script type="application/ld+json">{}</script></head>'
            '<body><main><h1>Intro</h1><p>' + 'word ' * 310 + '</p></main></body></html>'
        )
        if self.path == "/robots.txt":
            headers = {"Content-Type": "text/plain"}
            status = self.server.policy_status
            body = ("User-agent: OAI-SearchBot\nDisallow: /guide\n"
                    "User-agent: GPTBot\nDisallow: /\n") if status == 200 else ""
        elif self.path == "/llms.txt" or self.path == "/bad":
            status, body = 404, ""
        elif self.path == "/old":
            status, body = 301, ""
            headers["Location"] = "/new"
        elif self.path == "/guide":
            headers["X-Robots-Tag"] = "noindex, nosnippet"
            body = body.replace("</main>", '<a href="/old">Guide</a>'
                                '<a href="/bad">Unavailable</a></main>')
        elif self.path == "/none":
            status, body, headers = 204, "", {}
        self.send_response(status)
        for key, value in headers.items():
            self.send_header(key, value)
        self.end_headers()
        self.wfile.write(body.encode())

with tempfile.TemporaryDirectory() as temp, HTTPServer(("127.0.0.1", 0), Fixture) as server:
    root = Path(temp)
    binary = root / "lens"
    subprocess.run(["go", "build", "-o", binary, "./cmd/site-lens"], check=True)
    origin = f"http://127.0.0.1:{server.server_port}"
    threading.Thread(target=server.serve_forever, daemon=True).start()

    (root / "unused.json").write_text("{}")

    def run(*args):
        return subprocess.check_output([binary, "--db", root / "test.db",
            "--config", root / "unused.json", *args], text=True)

    try:
        for server.policy_status in (503, 200):
            data = json.loads(run("crawl", "ai-readiness", origin + "/guide", "--format", "json"))
            print(server.policy_status, data["check"]["crawlers"][0])
        for rid, path, cap in [("1", "/guide", "3"), ("2", "/guide", "1"), ("3", "/none", "1")]:
            run("crawl", "run", origin + path, "--delay", "0", "--max-urls", cap)
            for flags in [[], ["--re-eval"]]:
                report = json.loads(run("report", "generate", "--run", rid,
                    "--read-only", "--format", "json", *flags))
                coverage = report["coverage"]
                print(rid, flags, report["health"], {k: coverage[k] for k in
                    ("saved_html_pages", "redirect_url_count", "noindex_pages")},
                    report["ai_geo"]["structured_data_coverage_pct"])
        diff = json.loads(run("compare", "--base", "1", "--target", "2",
                              "--format", "json", "--read-only"))
        print(diff.get("fixed_broken_urls"), diff.get("overall_score_delta"))
    finally:
        server.shutdown()
PY
```

| Run | Inputs | Stored overall / AI | Re-evaluated overall / AI | Evidence to check |
|---|---|---|---|---|
| 1 | Guide, redirect and 404 | 51 / 100 | 49 / 93 | Two saved pages. Zero redirects and zero noindex pages counted. Both JSON objects treated as coverage. |
| 2 | Same guide, cap one | 79 / 100 | 77 / 86 | Only the guide fetched. Comparison lists `/bad` as fixed and increases overall by 28. |
| 3 | Empty 204 response | 100 / 100 | 97 / 86 | Zero saved HTML pages. |

Both readiness requests report `allowed=true` for OAI-SearchBot. The 503 cannot establish permission. The valid policy allows the root and specifically excludes the supplied guide. Once the proposed fixes land, run against the new schema with its documented fields, check the intended outcomes in [001](001-evaluation-parity.md)–[005](005-effective-indexing.md), and keep these results as historical evidence.

## Retest with the first implementation

The same block now distinguishes unavailable policy on 503 from the
specific denial on `/guide`. Run 1 counts one redirect, one noindex page
and zero typed JSON-LD coverage. Its stored and replay scores agree.
Run 2 has a budget stop and run 3 has no eligible HTML. Both report null
scores with reasons. Comparing 1 and 2 returns no fixed broken URLs and
no numeric score delta.

The automated [CLI regression test](../../cmd/site-lens/crawl_evidence_test.go)
also performs a full retest after the fixture returns 200 for the failed URL.
The [directive tests](../../internal/adapter/robots_directives_test.go) cover
the two header restrictions, repeated tags, PDF and blocked responses.
