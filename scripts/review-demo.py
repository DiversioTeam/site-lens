#!/usr/bin/env python3
"""Verify three offline reviews on an isolated, synthetic loopback site."""

import argparse
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading


SAMPLES = Path(__file__).resolve().parents[1] / "testdata" / "review"
INSTALL = (
    "Install the application",
    "<p>Sign in as an administrator and open the workspace settings. "
    "Choose the installation package for your operating system, confirm the destination, "
    "then launch the application and verify the welcome screen.</p>",
)
PAGES = {
    "/": (
        "Sample guide library",
        "<p>Explore the plans, compare delivery channels, estimate the subscription cost "
        "and check which survey method informed the guide. Administrators can also find "
        "installation instructions here.</p>"
        '<a href="/pricing/">Plans</a> <a href="/product/">Overview</a> '
        '<a href="/calculator/">Calculator</a> <a href="/evidence/">Survey</a> '
        '<a href="/setup/">Setup guide</a> <a href="/install/">Install guide</a>',
    ),
    "/pricing/": (
        "Team subscriptions",
        "<p>Pulse pricing starts at CAD 8 per employee per month for the standard plan.</p>"
        "<p>Check the price and unit together when comparing fees across plans. "
        "The final quote depends on the number of employees included.</p>"
        '<a href="/product/">Explore team check-ins</a>',
    ),
    "/product/": (
        "Team check-ins",
        "<p>Choose text messages or email for the weekly team check-in. "
        "Managers receive a summary of recurring themes after the survey closes.</p>"
        "<p>Pulse starts at CAD 8 per employee per month.</p>"
        '<a href="/pricing/">Compare subscription plans</a>',
    ),
    "/calculator/": (
        "Subscription calculator",
        "<p>Enter the expected headcount and number of months. "
        "Multiply by the unit price to estimate the cost of providing access "
        "for the entire group.</p>",
    ),
    "/evidence/": (
        "Research methods",
        "<p>The survey sample included 250 participants in the spring pilot.</p>"
        "<p>The first research team documented the pilot design for readers "
        "who want to understand how the study began.</p>",
    ),
    "/setup/": INSTALL,
    "/install/": INSTALL,
}


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path in PAGES:
            title, content = PAGES[self.path]
            media = "text/html"
            body = (
                f'<!doctype html><html lang="en"><head><title>{title}</title>'
                f'<link rel="canonical" href="{self.path}"></head>'
                f"<body><main><h1>{title}</h1>{content}</main></body></html>"
            )
            self.server.visited.add(self.path)
        elif self.path == "/robots.txt":
            media, body = "text/plain", "User-agent: *\nAllow: /\n"
        elif self.path == "/llms.txt":
            media, body = "text/plain", "# Synthetic guide library"
        else:
            self.send_error(404)
            return
        data = body.encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", media + "; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def bundle(directory, plan, kind):
    manifest = json.loads((directory / "manifest.json").read_bytes())
    require(manifest["kind"] == kind and manifest["run_id"] == 1, "Wrong review manifest")
    require(manifest["plan_sha256"] == digest(plan), "Review plan changed")
    expected = {name: digest(directory / name) for name in ("review.json", "review.html", "summary.md")}
    require(manifest["files_sha256"] == expected, "Review bundle checksum mismatch")
    return json.loads((directory / "review.json").read_bytes())


def verify(reviews):
    claims = {row["id"]: row["observations"] for row in reviews["claims"]["claims"]}
    prices = claims["pulse-pricing"]
    require(len(prices) == 2 and all(
        row["state"] == "matched" and "CAD 8" in row["witness"]["text"]
        and row["variant_links"] for row in prices
    ), "Expected the approved price and links on both pages")
    survey = claims["survey-sample"][0]
    require(survey["state"] == "stale" and "spring pilot" in survey["older_witness"]["text"],
            "Expected the earlier survey method to remain visible")
    intent = reviews["intent"]["reviews"][0]
    demand = intent["demand"]
    require(demand["state"] == "shared_impressions" and demand["left"]["impressions"] == 240
            and demand["right"]["impressions"] == 180 and intent["shared_referrers"] == 1
            and intent["content"] == "exact", "Expected shared measured demand and duplicate text")
    data = reviews["outcomes"]
    require(data["windows_comparable"] and data["row_counts"]["unmatched"] == 1,
            "Expected comparable windows and one unmatched page")
    for metric, expected in (("click_through_rate", 4), ("qualified_share", 15)):
        values = [e for e in data["estimates"] if e["metric"] == metric and e["matched_pairs"]]
        require(len(values) == 1 and values[0]["adjusted_mean_change"] == expected
                and values[0]["confidence_interval_95"] is None,
                f"Unexpected estimate or confidence interval for {metric}")
    reasons = {reason for row in data["observations"] for reason in row.get("reasons", [])}
    require({"unknown_source_or_scope", "bot_unverified", "coverage_suppressed"} <= reasons,
            "Missing attribution, delivery or suppression warnings")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="Path to a trusted local site-lens binary")
    parser.add_argument("--out", type=Path, help="New directory, default is a fresh temporary directory")
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    os.umask(0o077)
    if args.out:
        try:
            args.out.mkdir(parents=True, exist_ok=False)
        except FileExistsError:
            parser.error("--out must name a new directory")
        out = args.out.resolve()
    else:
        out = Path(tempfile.mkdtemp(prefix="site-lens-review-")).resolve()
    db = out / "demo.db"
    config = out / "config.json"
    config.write_text('{"crawl":{"respect_robots":true,"crawl_external":false,"retries":0,"max_requests":16}}\n',
                      encoding="utf-8")

    def run(*arguments):
        proc = subprocess.run(
            [binary, "--db", db, "--config", config, *arguments],
            cwd=out, env={"HOME": str(out), "PATH": os.defpath},
            text=True, capture_output=True, timeout=40,
        )
        require(proc.returncode == 0, proc.stderr or proc.stdout)
        return proc.stdout

    with HTTPServer(("127.0.0.1", 0), Fixture) as server:
        origin = f"http://127.0.0.1:{server.server_port}"
        server.visited = set()
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            run("crawl", "run", origin + "/", "--depth", "2", "--delay", "0",
                "--max-urls", "12", "--revision", "guide-v2")
        finally:
            server.shutdown()
            thread.join()
        require(server.visited == set(PAGES), "Incomplete fixture crawl")

    # Import synthetic receipts only after the fixture has stopped.
    def sample(name):
        text = (SAMPLES / (name + ".json")).read_text(encoding="utf-8")
        return json.loads(text.replace("https://example.org/", origin + "/"))

    def save(name, data):
        path = out / (name + ".json")
        path.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
        return path

    for index, name in enumerate(("intent-observations", "outcome-search-before", "outcome-search-after"), 1):
        path = save(name, sample(name))
        receipt = json.loads(run("analytics", "import-observations", "--site", "1", "--file", path))
        require(receipt["id"] == index and receipt["site_id"] == 1, "Unexpected observation ID")

    outcomes = sample("outcome-search")
    outcomes["aggregates"] = sample("outcome-local")["aggregates"]
    reviews = {}
    before = digest(db)
    for kind, data in (("claims", sample("claims")), ("intent", sample("intent")), ("outcomes", outcomes)):
        plan = save(kind + "-plan", data)
        run("review", kind, "--run", "1", "--file", plan, "--read-only", "--out", out / kind)
        reviews[kind] = bundle(out / kind, plan, kind)
    require(digest(db) == before, "Review commands changed the database")
    verify(reviews)
    print("Verified the current price on two pages, an earlier survey method and shared query demand.")
    print("Synthetic matched changes were +4 percentage points for CTR and +15 for qualified sessions.")
    print("The loopback server has stopped. Open the three private reviews below.")
    for kind in reviews:
        print(out / kind / "review.html")


if __name__ == "__main__":
    main()
