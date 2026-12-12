#!/bin/sh
# Exercise all download modes without a GitHub account or network requests.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$work/bin" "$work/mock" "$work/source"
export HOME="$work" SITE_LENS_REPO=example/site-lens SITE_LENS_VERSION=1.2.3
export SITE_LENS_INSTALL_DIR="$work/bin" SITE_LENS_ARCHIVE_DIR="$work/source"
export PATH="$work/mock:$PATH"
unset SITE_LENS_SHA256

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) exit 1 ;;
esac
case "$(uname -m)" in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) exit 1 ;;
esac
name="site-lens_1.2.3_${os}_${arch}"
mkdir "$work/source/$name"
cat >"$work/mock/curl" <<'CURL'
#!/bin/sh
set -eu
while [ "$1" != "--output" ]; do shift; done
case "$3" in
  https://github.com/example/site-lens/releases/download/v1.2.3/*) cp "$SITE_LENS_ARCHIVE_DIR/${3##*/}" "$2" ;;
  *) exit 1 ;;
esac
CURL
cat >"$work/mock/gh" <<'GH'
#!/bin/sh
set -eu
case "$1 $2" in
  "auth status") exit 0 ;;
  "release view") echo v1.2.3 ;;
  "release download")
    while [ "$1" != "--dir" ]; do shift; done
    cp "$SITE_LENS_ARCHIVE_DIR"/*.tar.gz "$SITE_LENS_ARCHIVE_DIR/checksums.txt" "$2"
    ;;
  *) exit 1 ;;
esac
GH
chmod +x "$work/mock/gh" "$work/mock/curl"
cd "$work/source"
build_fixture_archive() {
  printf '#!/bin/sh\necho "site-lens %s"\n' "$1" >"$name/site-lens"
  tar -czf "$name.tar.gz" "$name"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$name.tar.gz" >checksums.txt
  else
    sha256sum "$name.tar.gz" >checksums.txt
  fi
}

expect_rejection() {
  if SITE_LENS_SHA256="${2:-}" SITE_LENS_INSTALL_MODE=offline sh "$ROOT/scripts/install.sh" >"$work/error" 2>&1; then
    echo "unsafe install accepted" >&2
    exit 1
  fi
  grep -Fq "$1" "$work/error"
  cmp "$work/known-good" "$work/bin/site-lens"
}

build_fixture_archive 1.2.3
SITE_LENS_INSTALL_MODE=gh SITE_LENS_VERSION='' sh "$ROOT/scripts/install.sh"
SITE_LENS_INSTALL_MODE=public sh "$ROOT/scripts/install.sh"
SITE_LENS_INSTALL_MODE=offline sh "$ROOT/scripts/install.sh"
cp "$work/bin/site-lens" "$work/known-good"
expect_rejection "pin mismatch" incorrect
printf 'tampered' >>"$name.tar.gz"
expect_rejection "checksum mismatch"
build_fixture_archive 9.9.9
expect_rejection "downloaded binary reported"
echo "Verified installer modes and preserved the previous binary on all rejected inputs."
