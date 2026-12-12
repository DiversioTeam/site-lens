#!/usr/bin/env python3
"""Reproduce a regression and its repair using only an isolated loopback site."""

import argparse
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        status, media = 200, "text/html"
        origin = self.server.origin
        if self.path == "/robots.txt":
            media, body = "text/plain", f"User-agent: GPTBot\nDisallow: /\nSitemap: {origin}/map.xml\n"
        elif self.path == "/map.xml":
            media, body = "application/xml", f"<urlset><url><loc>{origin}/guide/</loc></url></urlset>"
        elif self.path == "/llms.txt":
            media, body = "text/plain", "# Synthetic fixture"
        elif self.path == "/":
            title = "<title>Workshop handbook</title>" if self.server.repaired else ""
            body = (f'<!doctype html><html lang="en"><head>{title}</head><body><main>'
                    '<h1>Workshop handbook</h1><a href="/guide/">Read the guide</a>'
                    '<p>synthetic-private-marker</p></main></body></html>')
        elif self.path == "/guide/" and self.server.repaired:
            body = ('<!doctype html><html lang="en"><head><title>Facilitator guide</title></head>'
                    '<body><main><h1>Facilitator guide</h1></main></body></html>')
        else:
            status, body = 404, "No such page"
        self.send_response(status)
        self.send_header("Content-Type", media + "; charset=utf-8")
        self.end_headers()
        self.wfile.write(body.encode())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="Path to the built site-lens executable")
    parser.add_argument("--out", type=Path, help="New directory for demo artifacts. Defaults to a new temp directory.")
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    os.umask(0o077)
    if args.out:
        args.out.mkdir(parents=True, exist_ok=False)
        out = args.out.resolve()
    else:
        out = Path(tempfile.mkdtemp(prefix="site-lens-demo-"))

    def run(*arguments):
        proc = subprocess.run([binary, "--db", out / "demo.db", "--config", out / "config.json", *arguments],
                              env={"HOME": str(out), "PATH": os.defpath}, text=True,
                              capture_output=True, timeout=40)
        if proc.returncode:
            raise SystemExit(proc.stderr or proc.stdout)
        return proc.stdout

    with HTTPServer(("127.0.0.1", 0), Fixture) as server:
        server.origin = f"http://127.0.0.1:{server.server_port}"
        server.repaired = False
        intent = {"prefix": server.origin, "product": "chatgpt", "purpose": "training", "intent": "excluded"}
        (out / "config.json").write_text(json.dumps({"provider_policy": {"intents": [intent]}}))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            for repaired in (False, True):
                server.repaired = repaired
                run("crawl", "run", server.origin + "/", "--depth", "0", "--delay", "0",
                    "--max-urls", "2", "--discover-sitemaps")
        finally:
            server.shutdown()

    diff = json.loads(run("compare", "--base", "1", "--target", "2", "--read-only", "--format", "json"))
    if diff.get("fixed_broken_urls") != [server.origin + "/guide/"] or not any(
            d["issue_code"] == "missing_title" and d["change"] == "fixed"
            for d in diff.get("finding_changes", [])):
        raise SystemExit("Expected a verified repair to the linked guide and the homepage title")
    (out / "diff.json").write_text(json.dumps(diff, indent=2) + "\n")
    run("report", "generate", "--run", "2", "--compare", "1", "--read-only", "--out", out / "private")
    run("report", "export", "--run", "2", "--read-only", "--out", out / "summary")
    for path in (out / "summary").iterdir():
        content = path.read_text()
        if any(marker in content for marker in ("127.0.0.1", "synthetic-private-marker", "Workshop handbook")):
            raise SystemExit("Demo evidence escaped into the summary")
    print("Verified two repairs after a second crawl. The local server has stopped.")
    print("Technical report:", out / "private" / "technical.html")
    print("Aggregate summary:", out / "summary" / "index.html")
    print("Private database and comparison:", out)


if __name__ == "__main__":
    main()
