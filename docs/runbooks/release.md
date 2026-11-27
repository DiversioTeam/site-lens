# Release Runbook

Site Lens releases are built from `main` using `scripts/release.sh`, gated by `local-ci run`, and published as GitHub Releases with SHA-256 checksums.

## Prerequisites

- Go 1.26+ installed locally (`go version`).
- `local-ci` installed and configured (`local-ci --version`).
- GitHub CLI (`gh`) installed and authenticated (`gh auth status`) with write access to the target repository.
- Clean `main` branch synced with `origin/main`.

## Release Version

The release SemVer lives in the root `VERSION` file (without a leading `v`, for example `0.1.0`). At build time, `scripts/release.sh` injects `main.version` via `-ldflags "-s -w -X main.version=<VERSION>"`, so `site-lens version` outputs `site-lens <VERSION>`.

## Test a Build Locally (No Tag or Upload)

Run from any branch (dirty worktree allowed) to cross-compile all release archives into `dist/` and verify the host binary:

```bash
scripts/release.sh --build-only
```

Clean up `dist/` afterwards if you do not need the local archives (`dist/` is gitignored).

## Cut and Publish a Release

1. Update `VERSION` to the new SemVer (for example, `0.2.0`), commit, and push `main`.
2. Verify the working tree is clean and `HEAD` matches `origin/main`:

   ```bash
   git switch main && git pull
   git status
   ```

3. Run the release script:

   ```bash
   scripts/release.sh
   ```

   Set `SITE_LENS_REPO=<owner>/<repo>` if publishing to a fork or alternate repository (default: `DiversioTeam/site-lens`).

### What `scripts/release.sh` Does

1. Verifies preconditions: on `main`, clean working tree, `HEAD == origin/main`, and tag `v<VERSION>` does not exist locally or on GitHub.
2. Runs `local-ci run` as a mandatory verification gate (publishing `local/verify` and per-step statuses to GitHub).
3. Cross-compiles static `CGO_ENABLED=0` binaries (pure-Go SQLite via `modernc.org/sqlite`) for four targets:
   - `site-lens_<VERSION>_darwin_arm64.tar.gz`
   - `site-lens_<VERSION>_darwin_amd64.tar.gz`
   - `site-lens_<VERSION>_linux_arm64.tar.gz`
   - `site-lens_<VERSION>_linux_amd64.tar.gz`
4. Executes the host platform binary and asserts `site-lens version` matches `site-lens <VERSION>`.
5. Writes `dist/checksums.txt` containing SHA-256 digests for all archives.
6. Creates annotated tag `v<VERSION>`, pushes it to `origin`, and publishes the GitHub Release via `gh release create --verify-tag --generate-notes`.

## Installing and Verifying a Release

`scripts/install.sh` downloads the matching platform archive and `checksums.txt` via `gh release download` (supporting private repositories), verifies the SHA-256 checksum, validates the staged binary's `site-lens version` output, and installs it atomically into `$HOME/.local/bin/site-lens` (override with `SITE_LENS_INSTALL_DIR`).

```sh
# Install directly from the repository
sh scripts/install.sh

# Or via gh api from any machine with repo access
gh api -H "Accept: application/vnd.github.raw" \
  "repos/DiversioTeam/site-lens/contents/scripts/install.sh?ref=main" | sh

# Verify installed binary
site-lens version
```
