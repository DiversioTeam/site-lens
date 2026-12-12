#!/bin/sh
# Install an authenticated GitHub release (default), a pinned public release,
# or a local release rehearsal. See docs/runbooks/release.md for commands.
#   SITE_LENS_INSTALL_MODE   gh | public | offline
#   SITE_LENS_REPO           owner/repo, required in public mode
#   SITE_LENS_VERSION        required for public and offline installs
#   SITE_LENS_ARCHIVE_DIR    local archives and checksums.txt in offline mode
#   SITE_LENS_SHA256         optional independent archive SHA-256 pin
#   SITE_LENS_INSTALL_DIR    defaults to $HOME/.local/bin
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

MODE="${SITE_LENS_INSTALL_MODE:-gh}"
case "$MODE" in
  gh)
    command -v gh >/dev/null 2>&1 || fail "install the GitHub CLI for private downloads, or select public or offline mode"
    gh auth status >/dev/null 2>&1 || fail "gh is not signed in"
    ;;
  public)
    command -v curl >/dev/null 2>&1 || fail "curl is required for public downloads"
    [ -n "${SITE_LENS_REPO:-}" ] || fail "public install requires SITE_LENS_REPO"
    case "$REPO" in
      *[!a-zA-Z0-9._/-]*|*/*/*|/*|*/|.*|*/.*) fail "expected owner/repository" ;;
      */*) ;;
      *) fail "expected owner/repository" ;;
    esac
    [ -n "$VERSION" ] || fail "public install requires SITE_LENS_VERSION"
    ;;
  offline)
    [ -n "${SITE_LENS_ARCHIVE_DIR:-}" ] || fail "offline install requires SITE_LENS_ARCHIVE_DIR"
    [ -n "$VERSION" ] || fail "offline install requires SITE_LENS_VERSION"
    ;;
  *) fail "SITE_LENS_INSTALL_MODE must be gh, public or offline" ;;
esac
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

say "preparing v${VERSION} for ${OS}/${ARCH} ($MODE)"
case "$MODE" in
  gh)
    gh release download "v${VERSION}" --repo "$REPO" \
      --pattern "$ARCHIVE" --pattern checksums.txt --dir "$WORK_DIR" \
      || fail "could not download v${VERSION} (${ARCHIVE}) from ${REPO}"
    ;;
  public)
    for file in "$ARCHIVE" checksums.txt; do
      curl --disable --fail --silent --show-error --location --max-time 120 \
        --proto '=https' --proto-redir '=https' --output "$WORK_DIR/$file" \
        "https://github.com/$REPO/releases/download/v$VERSION/$file" \
        || fail "could not download $file"
    done
    ;;
  offline)
    for file in "$ARCHIVE" checksums.txt; do
      cp "$SITE_LENS_ARCHIVE_DIR/$file" "$WORK_DIR/$file" || fail "cannot read local $file"
    done
    ;;
esac

EXPECTED="$(awk -v name="$ARCHIVE" '$2 == name || $2 == "*" name {print $1}' "$WORK_DIR/checksums.txt")"
[ -n "$EXPECTED" ] || fail "checksums.txt does not list $ARCHIVE"
ACTUAL="$(sha256_of "$WORK_DIR/$ARCHIVE")"
[ "$ACTUAL" = "$EXPECTED" ] || fail "checksum mismatch for $ARCHIVE ($ACTUAL, expected $EXPECTED); nothing was installed"

if [ -n "${SITE_LENS_SHA256:-}" ] && [ "$SITE_LENS_SHA256" != "$ACTUAL" ]; then
  fail "independent SHA-256 pin mismatch for $ARCHIVE"
fi

# Only read the named member. Other archive paths are never materialized.
BINARY="$WORK_DIR/site-lens"
tar -xOzf "$WORK_DIR/$ARCHIVE" "$NAME/site-lens" >"$BINARY" || fail "cannot read expected binary"
[ -s "$BINARY" ] || fail "empty binary"
[ ! -d "$INSTALL_DIR/site-lens" ] || fail "installation target is a directory"

mkdir -p "$INSTALL_DIR"
STAGE_DIR="$(mktemp -d "$INSTALL_DIR/.site-lens-install.XXXXXXXX")"
STAGED="$STAGE_DIR/site-lens"
cp "$BINARY" "$STAGED"
chmod 755 "$STAGED"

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
