#!/usr/bin/env python3
"""Check native offline report replay, additive upgrades and rollback on synthetic databases."""

import argparse
from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import sqlite3
import subprocess
import tempfile


ROOT = Path(__file__).resolve().parents[1]
FIXTURES = ROOT / "testdata" / "portability"
TARGETS = ("darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64")
STAGES = [
    ("v1", "records"), ("v3-early", "add3"), ("v3", "add3-analytics"),
    ("v4", "add4"), ("v5", "add5"), ("v6", "add6"), ("v7", "add7"),
]
STAMP = "2025-06-16T18:00:00Z"


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def save(path, value):
    with path.open("x", encoding="utf-8") as file:
        json.dump(value, file, indent=2, sort_keys=True, allow_nan=False)
        file.write("\n")


def call(argv, cwd, env, timeout=120):
    process = subprocess.run(argv, cwd=cwd, env=env, capture_output=True, text=True, timeout=timeout)
    require(process.returncode == 0, f"{argv[0]} exited {process.returncode}\n{process.stdout}\n{process.stderr}")
    return process.stdout


def build(work, env, host, matrix, version):
    if not matrix:
        binary = work / "site-lens"
        call(["go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath",
              "-ldflags", "-s -w -X main.version=" + version, "-o", binary, "./cmd/site-lens"],
             ROOT, env, 360)
        return binary, {}
    # The packaging script replaces its own dist directory. Run it only in
    # an isolated source copy with no repository metadata or deployment keys.
    stage = work / "source"
    stage.mkdir()
    for folder in ("cmd", "internal", "pkg"):
        for source in (ROOT / folder).rglob("*.go"):
            if source.is_file() and not source.is_symlink():
                destination = stage / source.relative_to(ROOT)
                destination.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(source, destination)
    for name in ("go.mod", "go.sum", "VERSION", "scripts/archive-readme.md", "SECURITY.md", "LICENSE",
                 "LICENSE.md", "NOTICE", "scripts/release.sh", "scripts/install.sh",
                 "scripts/release_metadata.py", "scripts/verify-release.py"):
        if (ROOT / name).is_file():
            (stage / name).parent.mkdir(exist_ok=True)
            shutil.copyfile(ROOT / name, stage / name)
    call(["bash", "scripts/release.sh", "--build-only"], stage, env, 900)
    archive = stage / "dist"
    call(["python3", "scripts/verify-release.py", archive], stage, env)
    bindir = work / "installation"
    install_env = dict(env, SITE_LENS_INSTALL_MODE="offline", SITE_LENS_VERSION=version,
                       SITE_LENS_ARCHIVE_DIR=str(archive), SITE_LENS_INSTALL_DIR=str(bindir))
    call(["sh", "scripts/install.sh"], stage, install_env)
    binary = bindir / "site-lens"
    sbom = json.loads((archive / f"site-lens_{version}_{host}.cdx.json").read_bytes())
    expected = sbom["metadata"]["component"]["hashes"][0]["content"]
    require(digest(binary.read_bytes()) == expected, "Installed binary differs from native package")
    return binary, {target: digest((archive / f"site-lens_{version}_{target}.tar.gz").read_bytes())
                    for target in TARGETS}


def read_db(path):
    return closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True))


def backup(source, destination):
    require(not destination.exists(), "Backup destination already exists")
    with read_db(source) as reader, closing(sqlite3.connect(destination)) as writer:
        reader.backup(writer)


def inspect(path):
    with read_db(path) as db:
        require(db.execute("PRAGMA integrity_check").fetchall() == [("ok",)], "Integrity check failed")
        require(not db.execute("PRAGMA foreign_key_check").fetchall(), "Foreign key check failed")
        tables = db.execute("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name").fetchall()
        columns = db.execute("PRAGMA table_info(saved_pages)").fetchall()
        return {"tables": [name for name, in tables], "page_columns": [col[1] for col in columns]}


def replay(binary, db, out, env, run_key=True):
    prior = digest(db.read_bytes())
    call([binary, "--db", db, "report", "generate", "--run", "1", "--read-only", "--out", out],
         db.parent, env)
    require(prior == digest(db.read_bytes()), "Read-only report changed database bytes")
    report = json.loads((out / "report.json").read_bytes())
    manifest = json.loads((out / "manifest.json").read_bytes())
    require(report["run"]["created_at"] == "2025-06-15 11:00:00" and report["run"]["saved_pages"] == 2,
            "Dated run facts changed")
    require(report["provenance"]["rule_version"] == "extraction-issues-v11"
            and [item["code"] for item in report["issue_groups"]] == ["missing_title"],
            "Original recorded finding changed")
    stamp = report["provenance"]["generated_at"]
    require(manifest["provenance"] == report["provenance"] and manifest["report_date"] == stamp[:10],
            "Inconsistent report manifest")
    require(Path(manifest["package_dir"]) == out, "Wrong output path in manifest")
    if run_key:  # Releases up to 0.3.0 do not write one.
        require(re.fullmatch("[a-f0-9]{64}", manifest.get("run_key", "")), "Wrong run key in manifest")
        require(manifest.pop("sha256", None) == {name: digest((out / name).read_bytes()) for name in manifest["files"] if name != "manifest.json"},
                "Wrong checksums in manifest")
        own = manifest.pop("manifest_sha256", "")
        raw = (out / "manifest.json").read_bytes()
        require(len(own) == 64 and digest(raw.replace(own.encode(), b"0" * 64)) == own, "Wrong checksum of the manifest")
    # Keep every historical observation, denominator, version and sample.
    # Only the output directory and generation clock vary between invocations.
    report["provenance"]["generated_at"] = STAMP
    manifest["provenance"]["generated_at"] = STAMP
    manifest["run_key"] = "fixture"
    manifest["package_dir"], manifest["report_date"] = "fixture", STAMP[:10]
    hashes = {"report.json": digest(canonical(report)), "manifest.json": digest(canonical(manifest))}
    for name in ("summary.md", "technical.html", "stakeholder.html"):
        text = (out / name).read_text(encoding="utf-8")
        require(text and "example.org" in text, f"Empty or unrelated {name}")
        hashes[name] = digest(text.replace(stamp, STAMP).encode())
    return hashes


def exercise(work, binary, previous, env):
    hashes = {}
    sql = (FIXTURES / "schema1.sql").read_text(encoding="utf-8")
    for label, name in STAGES:
        sql += "\n" + (FIXTURES / (name + ".sql")).read_text(encoding="utf-8")
        directory = work / label
        directory.mkdir()
        original, saved, upgraded, restored = [directory / (part + ".db")
                                               for part in ("original", "backup", "upgraded", "restored")]
        with closing(sqlite3.connect(original)) as db:
            db.executescript(sql)
        original_schema = inspect(original)
        backup(original, saved)
        backup(saved, upgraded)
        expected = replay(binary, original, directory / "original-report", env)
        if label == "v3" and previous:
            legacy = replay(previous, original, directory / "prior-report", env, run_key=False)
            recorded = json.loads((FIXTURES / "report-v1.json").read_bytes())
            require(legacy["report.json"] == digest(canonical(recorded)),
                    "Previous binary does not reproduce the archived report-v1 fixture")
        for step in ("upgrade", "reopen"):
            call([binary, "--db", upgraded, "analytics", "summary", "--site", "example.org"], directory, env)
            schema = inspect(upgraded)
            require({"crawl_checkpoints", "link_occurrences", "page_validators"} <= set(schema["tables"])
                    and {"indexing_json", "h1_count", "accessibility_json"} <= set(schema["page_columns"]),
                    f"Missing additive schema for {label}")
            require(replay(binary, upgraded, directory / step, env) == expected,
                    f"Normalized report changed during {step} on {label}")
        # Restore into another path. Never run the prior reader against an
        # upgraded file. Retain the upgraded copy until the comparison passes.
        backup(saved, restored)
        require(inspect(restored) == original_schema == inspect(original), f"Rollback schema drift on {label}")
        require(replay(binary, restored, directory / "restored-report", env) == expected,
                f"Restored report differs for {label}")
        if label == "v3" and previous:
            require(replay(previous, restored, directory / "prior-restored", env, run_key=False) == legacy,
                    "Previous reader produced a different restored report")
        hashes[label] = expected
        print(f"{label} passed read-only replay, upgrade, reopen and restore", flush=True)
    return hashes


def scale(work, env, out):
    test = work / "graph-test"
    call(["go", "test", "-mod=readonly", "-c", "-o", test, "./internal/adapter"], ROOT, env, 360)
    output = call([test, "-test.run=^$", "-test.bench=^BenchmarkPortabilityGraph$",
                   "-test.benchtime=1x", "-test.count=1", "-test.benchmem", "-test.timeout=120s"],
                  work, dict(env, SITE_LENS_PORTABILITY_SCALE="1"), 140)
    hashes = dict(re.findall(r"n=(\d+) sha256=([a-f0-9]{64})", output))
    require(set(hashes) == {"1000", "10000", "100000", "1000000"}, "Expected all four topology sizes")
    # Keep module coordinates and local filesystem paths out of benchmark receipts.
    lines = [line for line in output.splitlines() if line.startswith("BenchmarkPortabilityGraph/")]
    (out / "topology.txt").write_text("\n".join(lines) + "\n", encoding="utf-8")
    print("\n".join(lines))
    return hashes


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, help="New directory for verification receipts")
    parser.add_argument("--matrix", action="store_true", help="Build four isolated packages and install one in scratch")
    parser.add_argument("--scale", action="store_true", help="Exercise the bounded million-vertex topology fixture")
    parser.add_argument("--previous", type=Path, help="Trusted local schema-3 report-v1 binary for rollback")
    parser.add_argument("--compare", type=Path, help="Earlier normalized.json receipt to check")
    args = parser.parse_args()
    os.umask(0o077)
    if args.out:
        try:
            args.out.mkdir(parents=True, exist_ok=False)
        except FileExistsError:
            parser.error("--out must name a new directory")
        out = args.out.resolve()
    else:
        out = Path(tempfile.mkdtemp(prefix="site-lens-portability-")).resolve()
    previous = args.previous.resolve(strict=True) if args.previous else None
    version = (ROOT / "VERSION").read_text().strip()
    with tempfile.TemporaryDirectory(prefix="lens-conformance-") as temp:
        work = Path(temp).resolve()
        cli = {"HOME": str(work), "PATH": os.defpath, "TZ": "UTC"}
        env = {k: os.environ[k] for k in ("PATH", "HOME", "GOPATH", "GOMODCACHE", "GOCACHE") if k in os.environ}
        env.update(GOWORK="off", GOPROXY="off", GOFLAGS="", GOMAXPROCS="2", GOMEMLIMIT="512MiB",
                   CGO_ENABLED="0", TMPDIR=str(work), TZ="UTC", GOENV="off")
        system = json.loads(call(["go", "env", "-json", "GOHOSTOS", "GOHOSTARCH", "GOVERSION"], ROOT, env))
        host = system["GOHOSTOS"] + "_" + system["GOHOSTARCH"]
        require(host in TARGETS, "This runner covers macOS and Linux on amd64 and arm64")
        binary, archives = build(work, env, host, args.matrix, version)
        require(call([binary, "version"], work, cli).strip() == "site-lens " + version, "Host version mismatch")
        results = {"version": 1, "reports": exercise(work, binary, previous, cli)}
        if args.scale:
            results["topology"] = scale(work, env, out)
        if args.compare:
            baseline = json.loads(args.compare.read_bytes())
            for key in results:
                require(results[key] == baseline.get(key), f"Baseline mismatch for {key}")
        save(out / "normalized.json", results)
        evidence = {"host": host, "os_release": platform.release(), "toolchain": system["GOVERSION"],
                    "version": version, "binary_sha256": digest(binary.read_bytes()),
                    "previous_binary_sha256": digest(previous.read_bytes()) if previous else None,
                    "checked_archive_sha256": archives, "native_checks": [host],
                    "unexecuted_targets": sorted(set(TARGETS) - {host}),
                    "normalized_sha256": digest(canonical(results)), "clean_machine_verified": False}
        save(out / "evidence.json", evidence)
    print("Local conformance passed on", host)
    print("Verification receipts written to", out)


if __name__ == "__main__":
    main()
