#!/usr/bin/env bash
# Exercise archive checks without reading this checkout's index or history.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd -P)"
work="$(mktemp -d)"
trap 'find "$work" -depth -delete' EXIT
trap 'exit 1' HUP INT TERM

# The one unrelated parent is a new, empty local repository. No commits,
# credentials, remotes, global hooks or project Git state are needed.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
mkdir -p "$work/mock" "$work/outside"
git init --quiet --template= "$work/parent"

# Any invocation from an archive would be a bug, even if Git happened
# to return success when traversing up to a parent checkout.
export ARCHIVE_GIT_CALLED="$work/git-called"
cat > "$work/mock/git" <<'MOCK'
#!/bin/sh
: > "$ARCHIVE_GIT_CALLED"
exit 2
MOCK
chmod +x "$work/mock/git"

archive_checks() {
  local tree="$1" expected="$2" status=0
  PATH="$work/mock:$PATH" bash "$tree/scripts/check-constraints.sh" >"$work/log" 2>&1 || status=$?
  if [ -e "$ARCHIVE_GIT_CALLED" ] || ! grep -Fq 'Git history unavailable' "$work/log"; then
    echo 'Archive unexpectedly entered a Git checkout' >&2
    exit 1
  fi
  if [ -z "$expected" ]; then
    if [ "$status" -ne 0 ]; then cat "$work/log" >&2; exit 1; fi
  elif [ "$status" -eq 0 ] || ! grep -Fq "$expected" "$work/log"; then
    echo "Expected archive rejection for $expected" >&2
    exit 1
  fi
}

for tree in "$work/outside/clean copy" "$work/parent/nested copy"; do
  mkdir -p "$tree/scripts" "$tree/cmd/site-lens" "$tree/pkg/seo" \
    "$tree/internal/crawl" "$tree/internal/storage" "$tree/.hidden"
  cp "$root/scripts/check-constraints.sh" "$tree/scripts/"
  printf '%s\n' 'package crawl' >"$tree/internal/crawl/sample.go"
  archive_checks "$tree" ''
  for suffix in db db-shm db-wal; do
    : > "$tree/.hidden/left over.$suffix"
    archive_checks "$tree" 'local SQLite database'
    rm "$tree/.hidden/left over.$suffix"
  done
  printf 'Co-%s-by: %s\n' authored Codex >"$tree/.hidden/check-constraints.sh"
  archive_checks "$tree" 'an extracted file carries AI attribution'
  rm "$tree/.hidden/check-constraints.sh"
  printf '%s/%s/work\n' '/Users' 'alice' >"$tree/leak.txt"
  archive_checks "$tree" 'hardcoded home path, private tap, or webhook-shaped URL'
  printf '%s-%s\n' 'homebrew' 'private' >"$tree/leak.txt"
  archive_checks "$tree" 'hardcoded home path, private tap, or webhook-shaped URL'
  rm "$tree/leak.txt"
  printf '%s\n' 'package crawl' 'import "sample.test/internal/storage"' > "$tree/internal/crawl/sample.go"
  archive_checks "$tree" 'internal/crawl violates dependency boundaries'
done

echo 'Verified extracted source checks inside and outside another Git checkout.'
