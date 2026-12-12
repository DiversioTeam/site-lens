#!/usr/bin/env python3
"""Exercise the local release desk and the CLI on the same three saved builds."""
import argparse
from datetime import datetime, timezone, timedelta
from http.server import BaseHTTPRequestHandler, HTTPServer
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading


class Example(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        status, media = 200, "text/html"
        path = self.path
        build = self.server.build
        if path == "/robots.txt":
            media, body = "text/plain", "User-agent: *\nAllow: /\n"
        elif path == "/llms.txt":
            media, body = "text/plain", "# Sample store"
        elif path in {"/", "/plans/team/", "/terms/", "/receipt/"}:
            title = {"/": "Subscriptions", "/plans/team/": "Team plan",
                     "/terms/": "Purchase terms", "/receipt/": "Receipt"}[path]
            if (path == "/plans/team/" and build == 2) or (path == "/receipt/" and build == 1):
                self.send_header_after_status = True
            if path == "/terms/" and build == 2:
                status = 404
            tag = "" if path == "/" and build > 1 else "<title>" + title + "</title>"
            body = (f'<!doctype html><html lang="en-CA"><head>{tag}<link rel="canonical" href="{path}">'
                    '<meta name="description" content="Review the conditions on the team subscription.">'
                    f'</head><body><main><h1>{title}</h1><a href="/terms/">Purchase terms</a></main></body></html>')
        else:
            status, body = 404, "Missing"
        self.send_response(status)
        if getattr(self, "send_header_after_status", False):
            self.send_header("X-Robots-Tag", "noindex")
        self.send_header("Content-Type", media + "; charset=utf-8")
        self.end_headers()
        self.wfile.write(body.encode())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    os.umask(0o077)
    dest = args.out
    if dest:
        dest.mkdir(mode=0o700, exist_ok=False)
    else:
        dest = Path(tempfile.mkdtemp(prefix="lens-desk-"))
    dest = dest.resolve()
    db = dest / "sample.db"

    def run(*args, code=0):
        proc = subprocess.run([binary, "--db", db, *args], cwd=dest, timeout=60, text=True,
                              capture_output=True, env={"HOME": str(dest), "PATH": os.defpath})
        if proc.returncode != code:
            raise SystemExit(proc.stderr or proc.stdout)
        return proc.stdout

    def save(name, value):
        (dest / name).write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")

    def read(name):
        return json.loads((dest / name).read_bytes())

    def require(ok, message):
        if not ok:
            raise SystemExit(message)

    def checksum():
        return hashlib.sha256(db.read_bytes()).hexdigest()

    routes = [{"path": path, "family": family, "owner": owner, "visibility": visibility}
              for path, family, owner, visibility in [
                  ("/", "Home", "Marketing", "public"),
                  ("/plans/team/", "Plans", "Subscriptions", "public"),
                  ("/terms/", "Purchase", "Commerce", "public"),
                  ("/receipt/", "Purchase", "Commerce", "excluded")]]
    save("routes.json", {"version": 1, "routes": [
        {"url": r["path"], "family": r["family"], "visibility": r["visibility"]}
        for r in routes]})
    with HTTPServer(("127.0.0.1", 0), Example) as server:
        origin = f"http://127.0.0.1:{server.server_port}"
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            for build in (1, 2, 3):
                server.build = build
                run("crawl", "run", origin + "/", "--depth", "0", "--delay", "0",
                    "--max-urls", "4", "--revision", f"build-{build}", "--inventory", "routes.json")
        finally:
            server.shutdown()
            thread.join()

    # From here the HTTP origin is gone. All subsequent work is repeatable
    # using the three saved runs and local files.
    original = checksum()
    today = datetime.now(timezone.utc).date()
    save("release.json", {"version": 1, "base_origin": origin, "target_origin": origin,
                          "environment": "production", "source_revision": "build-2",
                          "minimum_coverage_percent": 100, "routes": routes})
    run("desk", "init", "--base", "1", "--contract", "release.json", "--as-of", today.isoformat(), "--out", "initial.json")
    plan = read("initial.json")
    plan["cohorts"] = [{"name": "Purchase journey", "paths": ["/plans/team/", "/terms/", "/receipt/"],
                        "annotation": "Keep offer details public and the receipt excluded from search."}]
    save("review.json", plan)
    raw = json.loads(run("check", "--base", "1", "--target", "2", "--contract", "release.json", code=2))
    run("review", "desk", "--run", "2", "--file", "review.json", "--out", "first")
    first = read("first/review.json")
    require(first["decision"] == raw, "The offline view disagrees with the release check")
    controls = {item["code"]: item["control_id"] for item in first["controls"]}
    issue = controls["public_noindex"]
    run("desk", "assign", "--run", "2", "--file", "review.json", "--id", issue,
        "--owner", "Release engineering", "--note", "The preview header reached the public route.",
        "--retest", "Confirm HTTP 200 and unrestricted indexing on the plan page.", "--out", "assigned.json")
    run("desk", "waive", "--run", "2", "--file", "assigned.json", "--id", controls["missing_title"],
        "--owner", "Marketing", "--reason", "The reviewed headline is due in the next release.",
        "--expires", (today + timedelta(days=7)).isoformat(), "--out", "waived.json")
    run("review", "desk", "--run", "2", "--file", "waived.json", "--out", "triage")
    result = json.loads(run("desk", "retest", "--run", "2", "--target", "3", "--id", issue,
                           "--file", "waived.json", "--revision", "build-3", "--out", "latest.json"))
    require(result["state"] == "verified" and result["control_id"] == issue, "Expected a verified repair")
    run("review", "desk", "--run", "3", "--file", "latest.json", "--out", "latest")
    run("desk", "share", "--run", "3", "--file", "latest.json", "--out", "summary")
    last = read("latest/review.json")
    require(last["control_counts"]["open"] == 1 and last["control_counts"]["waived"] == 1,
            "Expected an open exclusion and the waived title")
    require(checksum() == original, "Reading or assigning changed crawl evidence")
    for f in (dest / "summary").iterdir():
        require(not any(marker in f.read_text() for marker in (origin, "Marketing", "Commerce", "receipt", issue)),
                "Private data in summary")
    print("Recorded three builds on loopback and verified identical CLI and offline decisions.")
    print("Stable ID after retest", issue)
    print("Open", dest / "latest" / "review.html")
    print("Redacted counts", dest / "summary" / "index.html")


if __name__ == "__main__":
    main()
