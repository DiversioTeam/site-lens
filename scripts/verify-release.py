#!/usr/bin/env python3
"""Verify local package consistency. Publisher authentication is separate."""

import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import tarfile
from urllib.parse import urlsplit


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def verify_docs(tar, files, stem):
    """Check the local links and illustrations in the two packaged guides."""
    for name in ("README.md", "SECURITY.md"):
        body = tar.extractfile(f"{stem}/{name}").read().decode("utf-8")
        refs = re.findall(r"\]\(([^)\s]+)", body)
        for value in re.findall(r"""\b(?:src|srcset|href)\s*=\s*["']([^"']+)["']""", body, re.I):
            refs.extend(part.split()[0] for part in value.split(",") if part.strip())
        for ref in refs:
            target = urlsplit(ref)
            if not target.scheme and target.path:
                require(f"{stem}/{target.path}" in files, f"Missing {name} target {target.path} in {stem}")
        if name == "README.md":
            require("./site-lens demo" in body, f"Missing standalone demo instructions in {stem}")


def verify(directory):
    hashes = {}
    for line in (directory / "checksums.txt").read_text().splitlines():
        digest, name = line.split("  ", 1)
        require(name and name == Path(name).name and name not in hashes, "Invalid checksum entry")
        path = directory / name
        require(path.is_file() and not path.is_symlink(), f"Missing or linked file {name}")
        require(hashlib.sha256(path.read_bytes()).hexdigest() == digest, f"Checksum mismatch for {name}")
        hashes[name] = digest
    provenance = "provenance.intoto.jsonl"
    require(provenance in hashes, "Missing provenance checksum")
    statement = json.loads((directory / provenance).read_text())
    require(statement["_type"] == "https://in-toto.io/Statement/v1" and
            statement["predicateType"] == "https://slsa.dev/provenance/v1", "Unexpected provenance format")
    params = statement["predicate"]["buildDefinition"]["externalParameters"]
    require(params["CGO_ENABLED"] == "0", "Unexpected CGO setting")
    expected = {}
    for platform in ("darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"):
        stem = f"site-lens_{params['version']}_{platform}"
        archive, sbom = stem + ".tar.gz", stem + ".cdx.json"
        for name in (archive, sbom):
            require(name in hashes, f"Missing checksum for {name}")
            expected[name] = hashes[name]
        bom = json.loads((directory / sbom).read_text())
        require(bom["bomFormat"] == "CycloneDX" and bom["specVersion"] == "1.6", "Invalid SBOM")
        require(any(c["name"] == "modernc.org/sqlite" for c in bom["components"]), "Missing SQLite")
        with tarfile.open(directory / archive, "r:gz") as tar:
            files = set()
            for item in tar:
                path = PurePosixPath(item.name)
                require(item.isfile() and path.parts[0] == stem and ".." not in path.parts
                        and item.name not in files, f"Invalid archive member in {archive}")
                files.add(item.name)
                require(len(path.parts) > 1 and path.parts[1] in {
                    "site-lens", "README.md", "SECURITY.md", "LICENSE", "LICENSE.md", "NOTICE", "notices"
                }, f"Unexpected archive member in {archive}")
            for name in ("site-lens", "README.md", "SECURITY.md", "notices/Go-LICENSE"):
                require(stem + "/" + name in files, f"Missing {name} in {archive}")
            verify_docs(tar, files, stem)
            binary = tar.extractfile(stem + "/site-lens").read()
            app = bom["metadata"]["component"]
            require(app["version"] == params["version"] and app["hashes"] ==
                    [{"alg": "SHA-256", "content": hashlib.sha256(binary).hexdigest()}],
                    f"Wrong executable in {archive}")
    subjects = {s["name"]: s["digest"]["sha256"] for s in statement["subject"]}
    require(len(statement["subject"]) == 8 and subjects == expected and len(hashes) == 9,
            "Provenance does not cover the expected archives and SBOMs")
    print("Verified checksums, four archives, executable digests, SBOMs and unsigned provenance.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, nargs="?", default=Path("dist"))
    verify(parser.parse_args().directory)
