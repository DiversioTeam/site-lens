# Release and rollback

## Local rehearsal

Use the patched Go toolchain in `go.mod`, Python 3.9+, Bash, tar and
a SHA-256 utility. Release tooling is independent of the installed CLI.
A local rehearsal can use a dirty tree. The build script replaces its
own `dist/` directory. Use this isolated copy to keep existing files.

```bash
scratch="$(mktemp -d)"
mkdir "$scratch/source"
cp -R cmd internal pkg scripts go.mod go.sum VERSION README.md SECURITY.md "$scratch/source/"
for file in LICENSE LICENSE.md NOTICE; do
  if [ -f "$file" ]; then cp "$file" "$scratch/source/"; fi
done
(
  cd "$scratch/source"
  scripts/release.sh --build-only
  SITE_LENS_INSTALL_MODE=offline SITE_LENS_ARCHIVE_DIR="$PWD/dist" \
    SITE_LENS_INSTALL_DIR="$scratch/bin" SITE_LENS_VERSION="$(cat VERSION)" \
    sh scripts/install.sh
  "$scratch/bin/site-lens" demo --out "$scratch/demo"
)
sh scripts/test-install.sh
```

With the selected Go toolchain and modules already cached, set
`GOPROXY=off` to verify the build offline. The demo uses an isolated
loopback server. The installer tests replace the download clients with
local fixtures and reject a bad independent digest, altered archive and
incorrect binary version without replacing a known-good installation.

## Inspect the artifacts

`scripts/release.sh --build-only` builds with CGO disabled, `-trimpath`,
`-buildvcs=false` and the version in `VERSION`. It executes the matching
host binary when available. It builds four archives for macOS and Linux
on arm64 and amd64. Each includes selected documentation, the executable,
the Go license and discovered root license or notice files from linked Go
modules. The archive uses [the binary quickstart](../../scripts/archive-readme.md)
as its README. Its demo runs from the executable alone. The repository
README and its illustrations stay in the source checkout.
Root project license and notice files are included when present.
Review obligations and embedded assets separately before redistribution.

For every platform the build reads the binary's module table and emits a
[CycloneDX 1.6](https://cyclonedx.org/docs/1.6/json/) `.cdx.json` file
with versions, module sums and the executable digest. The adjacent
`provenance.intoto.jsonl` describes all eight archive and SBOM subjects
using the [SLSA provenance predicate](https://slsa.dev/spec/v1.2/build-provenance).
The source digest covers a sorted SHA-256 manifest of the Go files, module
files, version, packaging inputs and selected documentation. The publishing
path also records the clean revision. Packaging fixes archive metadata and
member order. Toolchain and compressor differences may affect output bytes.

```sh
python3 scripts/verify-release.py ./dist
```

The verifier checks the nine SHA-256 entries, expected archive names and
contents, binary and SBOM correlation and provenance subjects. The local
statement is **unsigned**. These checks cannot establish publisher identity.
Before first public distribution, maintainers must choose a protected signing
identity and independently verify a signed artifact from the intended
repository. For [GitHub attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations),
a consumer can use `gh attestation verify "$archive" --repo "$owner_repo"`
with a trusted repository name after signed attestations exist. Neither the
local script nor the read-only verification workflow issues attestations.

## Installation

Operate from a reviewed checkout. Avoid executing installer content from
a moving branch. Install a public release after one is available by setting
the approved owner and repository, pinned version and ideally a SHA-256
digest obtained through an independent trusted source.

```sh
SITE_LENS_INSTALL_MODE=public SITE_LENS_REPO="$owner_repo" \
  SITE_LENS_VERSION="$version" SITE_LENS_SHA256="$archive_sha256" \
  sh scripts/install.sh
```

The public mode uses HTTPS curl downloads without a GitHub login. The
default authenticated path remains `sh scripts/install.sh` with `gh`
signed in. It accepts `SITE_LENS_REPO` or the configured private default
and an optional `SITE_LENS_VERSION`. Both paths verify the release checksum,
an optional independent pin and the staged version before installing
atomically into `SITE_LENS_INSTALL_DIR`, which defaults to `$HOME/.local/bin`.
Run `site-lens version` to confirm the executable on the active PATH.

## Homebrew formula generation

Once a public GitHub release exists, generate a multi-platform Homebrew formula
for `DiversioTeam/homebrew-tap` from the verified `dist/checksums.txt`:

```sh
scripts/write-homebrew-formula.sh "$(cat VERSION)" ./dist /tmp/site-lens.rb DiversioTeam/site-lens
```

This writes `Formula/site-lens.rb` covering `darwin/arm64`, `darwin/amd64`,
`linux/arm64`, and `linux/amd64` using the exact SHA-256 checksums produced by
`scripts/release.sh`.

## Rollback

1. Stop scheduled jobs and close all writers. Before an upgrade, make a
   SQLite backup with the SQLite shell's `.backup` command. Keep the backup,
   old binary, config, version and known-good checksum together in a private
   folder. Copying a database file while WAL writes are active can lose data.
2. Verify the backup's integrity on a separate copy. Test the new version
   against the copy before using the original data.
3. To revert, install the previous verified version in a new directory,
   restoring its database backup to a separate path. Check `version` and
   run a read-only report on that restored copy. Keep the upgraded database
   until the team has reconciled later writes. Avoid using a previous binary
   to write a database migrated by newer code.
4. Switch PATH and job configuration back only after the smoke test passes.
   Document lost changes and any backfill work before resuming jobs.

## Authorized publication only

Review the [public preview checklist](../public-preview.md) before any
visibility change. Local verification requires no push, tag, GitHub status
or upload. The steps below change remote state and require explicit approval.

For the existing authenticated release process, use an approved clean
`main` with a new SemVer in `VERSION`, synced with `origin/main`. Check the
configured remote and release repository separately. `SITE_LENS_REPO`
controls the release destination and does not change the Git push remote.
The unflagged `scripts/release.sh` fetches current refs, checks that the
tag is unused, runs `local-ci run` with GitHub statuses, builds and verifies
the package, creates and pushes an annotated tag and uploads release assets.
A partial publication requires maintainer review before retrying. Never
move or delete a published tag as a routine recovery step.
