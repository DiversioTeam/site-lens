#!/usr/bin/env bash
# Builds site-lens release archives and publishes them as a GitHub release.
#
#   scripts/release.sh --build-only   build dist/ only (any branch, dirty is fine)
#   scripts/release.sh                run local-ci, build, tag, and publish v<VERSION> from main
#
# Environment:
#   SITE_LENS_REPO   GitHub owner/repo for release publishing (default: DiversioTeam/site-lens)
#
# Pure-Go SQLite (modernc.org/sqlite) lets Go cross-compile static binaries
# cleanly with CGO_ENABLED=0 for macOS and Linux (arm64 and amd64).
set -euo pipefail

REPO="${SITE_LENS_REPO:-DiversioTeam/site-lens}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/dist"
TARGETS="darwin/arm64 darwin/amd64 linux/arm64 linux/amd64"
BUILD_ONLY=0

case "${1:-}" in
  --build-only) BUILD_ONLY=1 ;;
  "") ;;
  *) echo "usage: scripts/release.sh [--build-only]" >&2; exit 2 ;;
esac

step() {
  printf '\n==> %s\n' "$1"
}

fail() {
  echo "release: $1" >&2
  exit 1
}

sha256_all() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 ./*.tar.gz ./*.cdx.json ./provenance.intoto.jsonl | sed 's#  \./#  #'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum ./*.tar.gz ./*.cdx.json ./provenance.intoto.jsonl | sed 's#  \./#  #'
  else
    fail "either 'shasum' or 'sha256sum' is required to write checksums"
  fi
}

host_os() {
  case "$(uname -s)" in
    Darwin) echo "darwin" ;;
    Linux) echo "linux" ;;
    *) echo "unknown" ;;
  esac
}

host_arch() {
  case "$(uname -m)" in
    arm64 | aarch64) echo "arm64" ;;
    x86_64 | amd64) echo "amd64" ;;
    *) echo "unknown" ;;
  esac
}

cd "$ROOT"
[ -f VERSION ] || fail "missing VERSION file"
VERSION="$(tr -d '[:space:]' < VERSION)"
[ -n "$VERSION" ] || fail "VERSION file is empty"
case "$VERSION" in
  *[!0-9A-Za-z.+-]*) fail "invalid version in VERSION: $VERSION" ;;
esac
TAG="v$VERSION"

command -v go >/dev/null 2>&1 || fail "go is required"
command -v python3 >/dev/null 2>&1 || fail "Python 3.9+ is required for packaging"
export GOWORK=off
revision=""

if [ "$BUILD_ONLY" = 0 ]; then
  step "Checking release preconditions for $TAG"
  command -v gh >/dev/null 2>&1 || fail "gh is required to publish"
  command -v local-ci >/dev/null 2>&1 || fail "local-ci is required as the release gate"
  gh auth status >/dev/null 2>&1 || fail "gh is not signed in; run 'gh auth login'"
  [ "$(git rev-parse --abbrev-ref HEAD)" = "main" ] || fail "release from main"
  [ -z "$(git status --porcelain)" ] || fail "the working tree has uncommitted changes"
  git fetch --quiet origin main --tags
  [ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || fail "main is not at origin/main; push or pull first"
  if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null || gh release view "$TAG" --repo "$REPO" >/dev/null 2>&1; then
    fail "$TAG already exists; bump VERSION first"
  fi

  step "Running mandatory local-ci release gate"
  local-ci run
  revision="$(git rev-parse HEAD)"
fi

rm -rf "$DIST"
mkdir -p "$DIST"

HOST_TARGET="$(host_os)/$(host_arch)"
LDFLAGS="-s -w -X main.version=${VERSION}"

for target in $TARGETS; do
  os="${target%/*}"
  arch="${target#*/}"
  name="site-lens_${VERSION}_${os}_${arch}"
  stage="$DIST/$name"

  step "Building $name ($os/$arch)"
  mkdir -p "$stage"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -mod=readonly -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$stage/site-lens" ./cmd/site-lens
  chmod 755 "$stage/site-lens"

  if [ "$target" = "$HOST_TARGET" ]; then
    reported="$("$stage/site-lens" version)"
    [ "$reported" = "site-lens $VERSION" ] || fail "host binary reported '$reported', expected 'site-lens $VERSION'"
  fi

done

step "Packaging archives, dependency notices, SBOMs and unsigned provenance"
python3 scripts/release_metadata.py "$revision"

step "Writing checksums"
(cd "$DIST" && sha256_all > checksums.txt)
cat "$DIST/checksums.txt"
python3 scripts/verify-release.py "$DIST"

if [ "$BUILD_ONLY" = 1 ]; then
  echo "Built $TAG assets in $DIST (not published)."
  exit 0
fi

step "Publishing $TAG to $REPO"
git tag -a "$TAG" -m "site-lens $TAG"
git push origin "$TAG"
gh release create "$TAG" --repo "$REPO" --verify-tag --title "site-lens $TAG" \
  --generate-notes "$DIST"/*.tar.gz "$DIST"/*.cdx.json "$DIST/provenance.intoto.jsonl" "$DIST/checksums.txt"
echo "Released $TAG: https://github.com/$REPO/releases/tag/$TAG"
