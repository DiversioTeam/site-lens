#!/bin/sh
# Install site-lens from GitHub Releases using the GitHub CLI (`gh`) and its
# authentication (works for both private and public repositories):
#
#   gh api -H "Accept: application/vnd.github.raw" \
#     "repos/DiversioTeam/site-lens/contents/scripts/install.sh?ref=main" | sh
#
# Environment:
#   SITE_LENS_REPO         GitHub owner/repo (default: DiversioTeam/site-lens)
#   SITE_LENS_VERSION      version to install, with or without leading "v" (default: latest release)
#   SITE_LENS_INSTALL_DIR  directory to install into (default: ${INSTALL_DIR:-$HOME/.local/bin})
set -eu

REPO="${SITE_LENS_REPO:-DiversioTeam/site-lens}"
INSTALL_DIR="${SITE_LENS_INSTALL_DIR:-${INSTALL_DIR:-${HOME}/.local/bin}}"
VERSION="${SITE_LENS_VERSION:-}"

fail() {
  echo "site-lens install: $1" >&2
  exit 1
}

say() {
  echo "site-lens install: $1"
}

command -v gh >/dev/null 2>&1 || fail "the GitHub CLI (gh) is required: https://cli.github.com, then run 'gh auth login'"
gh auth status >/dev/null 2>&1 || fail "gh is not signed in; run 'gh auth login' first"
command -v tar >/dev/null 2>&1 || fail "'tar' is required"

sha256_of() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    fail "either 'shasum' or 'sha256sum' is required to verify the download"
  fi
}

case "$(uname -s)" in
  Darwin) OS="darwin" ;;
  Linux) OS="linux" ;;
  *) fail "unsupported OS: $(uname -s); build from source (see README.md)" ;;
esac

case "$(uname -m)" in
  arm64 | aarch64) ARCH="arm64" ;;
  x86_64 | amd64) ARCH="amd64" ;;
  *) fail "unsupported architecture: $(uname -m); build from source (see README.md)" ;;
esac

if [ -z "$VERSION" ]; then
  VERSION="$(gh release view --repo "$REPO" --json tagName --jq .tagName)" \
    || fail "could not find the latest release of $REPO (do you have access?)"
fi
VERSION="${VERSION#v}"
case "$VERSION" in
  ''|*[!a-zA-Z0-9.+-]*) fail "invalid release version: $VERSION" ;;
esac

NAME="site-lens_${VERSION}_${OS}_${ARCH}"
ARCHIVE="${NAME}.tar.gz"

WORK_DIR="$(mktemp -d)"
STAGE_DIR=""
cleanup() {
  rm -rf "$WORK_DIR"
  if [ -n "$STAGE_DIR" ]; then rm -rf "$STAGE_DIR"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

say "downloading v${VERSION} for ${OS}/${ARCH} from ${REPO}"
gh release download "v${VERSION}" --repo "$REPO" \
  --pattern "$ARCHIVE" --pattern checksums.txt --dir "$WORK_DIR" \
  || fail "could not download v${VERSION} (${ARCHIVE}) from ${REPO}"

EXPECTED="$(awk -v name="$ARCHIVE" '$2 == name || $2 == "*" name {print $1}' "$WORK_DIR/checksums.txt")"
[ -n "$EXPECTED" ] || fail "checksums.txt does not list $ARCHIVE"
ACTUAL="$(sha256_of "$WORK_DIR/$ARCHIVE")"
[ "$ACTUAL" = "$EXPECTED" ] || fail "checksum mismatch for $ARCHIVE ($ACTUAL, expected $EXPECTED); nothing was installed"

tar -xzf "$WORK_DIR/$ARCHIVE" -C "$WORK_DIR"
BINARY="$WORK_DIR/$NAME/site-lens"
[ -f "$BINARY" ] && [ ! -L "$BINARY" ] || fail "the archive has no regular site-lens binary"

mkdir -p "$INSTALL_DIR"
STAGE_DIR="$(mktemp -d "$INSTALL_DIR/.site-lens-install.XXXXXXXX")"
STAGED="$STAGE_DIR/site-lens"
cp "$BINARY" "$STAGED"
chmod 755 "$STAGED"
if [ "$OS" = "darwin" ]; then
  xattr -d com.apple.quarantine "$STAGED" 2>/dev/null || true
fi

if ! INSTALLED="$("$STAGED" version 2>/dev/null)"; then
  fail "the downloaded site-lens binary failed to run on this machine; nothing was replaced"
fi
if [ "$INSTALLED" != "site-lens $VERSION" ]; then
  fail "the downloaded binary reported '$INSTALLED', expected 'site-lens $VERSION'; nothing was replaced"
fi

mv -f "$STAGED" "$INSTALL_DIR/site-lens"
say "installed $INSTALLED at $INSTALL_DIR/site-lens"

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) say "add ${INSTALL_DIR} to your PATH, e.g. echo 'export PATH=\"${INSTALL_DIR}:\$PATH\"' >> ~/.zshrc" ;;
esac
