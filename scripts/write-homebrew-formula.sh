#!/usr/bin/env bash
# Generate Formula/site-lens.rb for DiversioTeam/homebrew-tap from a built dist/ directory.
# Usage: scripts/write-homebrew-formula.sh <version> <dist-dir> <output-formula.rb> [owner/repo]
set -euo pipefail

if [ "$#" -lt 3 ] || [ "$#" -gt 4 ]; then
  echo "Usage: $0 <version> <dist-dir> <output-formula.rb> [owner/repo]" >&2
  exit 2
fi

VERSION="${1#v}"
DIST_DIR="$2"
OUT_RB="$3"
REPO="${4:-DiversioTeam/site-lens}"
CHECKSUM_FILE="${DIST_DIR}/checksums.txt"

case "$VERSION" in
  ''|*[!0-9A-Za-z.+-]*)
    echo "Invalid version: $VERSION" >&2
    exit 1
    ;;
esac

case "$REPO" in
  *[!a-zA-Z0-9._/-]*|*/*/*|/*|*/|.*|*/.*)
    echo "Invalid repository: $REPO" >&2
    exit 1
    ;;
  */*) ;;
  *)
    echo "Invalid repository: $REPO" >&2
    exit 1
    ;;
esac

[ -f "$CHECKSUM_FILE" ] || { echo "Missing ${CHECKSUM_FILE}" >&2; exit 1; }

sha_for() {
  local archive="site-lens_${VERSION}_${1}.tar.gz"
  local sha
  sha="$(awk -v name="$archive" '$2 == name || $2 == "*" name {print $1}' "$CHECKSUM_FILE")"
  [ -n "$sha" ] || { echo "Missing checksum for ${archive} in ${CHECKSUM_FILE}" >&2; exit 1; }
  printf '%s' "$sha"
}

SHA_DARWIN_ARM64="$(sha_for darwin_arm64)"
SHA_DARWIN_AMD64="$(sha_for darwin_amd64)"
SHA_LINUX_ARM64="$(sha_for linux_arm64)"
SHA_LINUX_AMD64="$(sha_for linux_amd64)"

mkdir -p "$(dirname "$OUT_RB")"
cat > "$OUT_RB" <<RUBY
class SiteLens < Formula
  desc "Local-first SEO, accessibility, technical hygiene, and AI/GEO site intelligence CLI"
  homepage "https://github.com/${REPO}"
  version "${VERSION}"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/${REPO}/releases/download/v${VERSION}/site-lens_${VERSION}_darwin_arm64.tar.gz"
      sha256 "${SHA_DARWIN_ARM64}"
    else
      url "https://github.com/${REPO}/releases/download/v${VERSION}/site-lens_${VERSION}_darwin_amd64.tar.gz"
      sha256 "${SHA_DARWIN_AMD64}"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/${REPO}/releases/download/v${VERSION}/site-lens_${VERSION}_linux_arm64.tar.gz"
      sha256 "${SHA_LINUX_ARM64}"
    else
      url "https://github.com/${REPO}/releases/download/v${VERSION}/site-lens_${VERSION}_linux_amd64.tar.gz"
      sha256 "${SHA_LINUX_AMD64}"
    end
  end

  def install
    bin.install "site-lens"
  end

  test do
    assert_equal "site-lens #{version}", shell_output("#{bin}/site-lens version").strip
  end
end
RUBY
