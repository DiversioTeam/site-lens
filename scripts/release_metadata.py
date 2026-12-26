"""Package staged binaries and record their actual linked modules. Local only."""

import gzip
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
from urllib.parse import quote


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def go(*args):
    return subprocess.check_output(["go", *args], text=True).strip()


def write(path, data):
    path.write_text(json.dumps(data, sort_keys=True, separators=(",", ":")) + "\n", encoding="utf-8")


def notices(module, version, directory):
    info = json.loads(go("list", "-m", "-json", module))
    if info.get("Version") != version or "Dir" not in info:
        raise SystemExit(f"cannot resolve notices for {module}@{version}")
    root = Path(info["Dir"])
    sources = [p for p in root.iterdir() if p.is_file()
               and re.search(r"(?:^|[-_.])(LICENSE|COPYING|NOTICE)(?:$|[-_.])", p.name, re.I)]
    if not sources:
        raise SystemExit(f"missing license material for {module}@{version}")
    output = directory / (module + "@" + version)
    output.mkdir(parents=True)
    for path in sources:
        shutil.copyfile(path, output / path.name)


def go_license():
    # Homebrew keeps the license one folder above GOROOT.
    root = Path(go("env", "GOROOT"))
    for path in (root / "LICENSE", root.parent / "LICENSE"):
        if path.is_file() and "The Go Authors" in path.read_text(encoding="utf-8"):
            return path
    raise SystemExit(f"missing the Go license in {root} and the folder above it")


def package(stage, version):
    binary = stage / "site-lens"
    info = json.loads(go("version", "-m", "-json", str(binary)))
    settings = {x["Key"]: x["Value"] for x in info["Settings"]}
    platform = settings["GOOS"] + "_" + settings["GOARCH"]
    if settings["CGO_ENABLED"] != "0" or stage.name != f"site-lens_{version}_{platform}":
        raise SystemExit("unexpected target or CGO setting")
    materials = stage / "notices"
    materials.mkdir()
    shutil.copyfile(go_license(), materials / "Go-LICENSE")
    components = [{"type": "library", "name": "Go standard library", "version": info["GoVersion"]}]
    for dep in sorted(info["Deps"], key=lambda row: row["Path"]):
        if "Replace" in dep or not dep.get("Sum"):
            raise SystemExit("release modules must be versioned and have Go sums")
        name, ver = dep["Path"], dep["Version"]
        notices(name, ver, materials)
        components.append({"type": "library", "name": name, "version": ver,
                           "purl": f"pkg:golang/{quote(name)}@{quote(ver)}",
                           "properties": [{"name": "go:module:sum", "value": dep["Sum"]}]})
    app = {"type": "application", "name": "site-lens", "version": version,
           "hashes": [{"alg": "SHA-256", "content": sha(binary)}],
           "properties": [{"name": "go:target", "value": platform}]}
    sbom = stage.parent / (stage.name + ".cdx.json")
    write(sbom, {"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1,
                 "metadata": {"component": app}, "components": components})

    # Use a fixed timestamp, owner and file order. The archive includes only
    # the binary, the named documentation and the collected notices.
    # The repository README references source-only guides and illustrations.
    shutil.copyfile("scripts/archive-readme.md", stage / "README.md")
    for name in ("SECURITY.md", "LICENSE", "LICENSE.md", "NOTICE"):
        if Path(name).is_file():
            shutil.copyfile(name, stage / name)
    archive = stage.parent / (stage.name + ".tar.gz")
    with archive.open("wb") as output, gzip.GzipFile(filename="", mode="wb", fileobj=output, mtime=0) as gz:
        with tarfile.open(mode="w", fileobj=gz) as tar:
            for p in sorted(stage.rglob("*")):
                if p.is_file():
                    item = tarfile.TarInfo(p.relative_to(stage.parent).as_posix())
                    item.size = p.stat().st_size
                    item.mode = 0o755 if p == binary else 0o644
                    with p.open("rb") as fp:
                        tar.addfile(item, fp)
    print(f"{archive} · {len(components)} components")
    return archive, sbom


def main():
    version = Path("VERSION").read_text().strip()
    # Record a source tree digest even in a scratch build without Git data.
    sources = [Path(p) for p in ("VERSION", "scripts/archive-readme.md", "SECURITY.md", "LICENSE", "LICENSE.md",
                                  "NOTICE", "go.mod", "go.sum", "scripts/release.sh",
                                  "scripts/release_metadata.py") if Path(p).is_file()]
    sources += [p for root in ("cmd", "internal", "pkg") for p in Path(root).rglob("*.go")]
    tree = "".join(f"{sha(p)}  {p.as_posix()}\n" for p in sorted(sources))
    digest = {"sha256": hashlib.sha256(tree.encode()).hexdigest()}
    if len(sys.argv) > 1 and sys.argv[1]:
        digest["gitCommit"] = sys.argv[1]
    outputs = []
    for stage in sorted(Path("dist").glob("site-lens_*")):
        if stage.is_dir():
            outputs.extend(package(stage, version))
            shutil.rmtree(stage)
    if len(outputs) != 8:
        raise SystemExit("expected four archive and SBOM pairs")
    params = {"version": version, "toolchain": go("env", "GOVERSION"), "CGO_ENABLED": "0",
              "targets": [f.name.removesuffix(".tar.gz").split("_", 2)[2] for f in outputs[::2]]}
    # This statement is unsigned. Identity verification requires the separately
    # authorized, protected signing step described in the release runbook.
    write(Path("dist/provenance.intoto.jsonl"), {
        "_type": "https://in-toto.io/Statement/v1", "predicateType": "https://slsa.dev/provenance/v1",
        "subject": [{"name": f.name, "digest": {"sha256": sha(f)}} for f in outputs],
        "predicate": {"buildDefinition": {"buildType": "urn:site-lens:build:go-cli:v1",
            "externalParameters": params,
            "resolvedDependencies": [{"uri": "urn:site-lens:source", "digest": digest}]},
            "runDetails": {"builder": {"id": "urn:site-lens:builder:local"}}},
    })


if __name__ == "__main__":
    main()
