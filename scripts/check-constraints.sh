#!/usr/bin/env bash
# Mechanical checks for repository invariants documented in AGENTS.md and
# docs/quality/gates.md. Run by `local-ci run` (step "constraints"); exits 1 on
# any breach.
set -euo pipefail
cd "$(dirname "$0")/.."

failed=0
fail() {
  printf 'constraint broken: %s\n' "$1" >&2
  failed=1
}

# 1–2. A source archive may be extracted under another checkout. Only the
# project root's own .git directory or worktree pointer grants Git context.
attribution='co-authored-by:.*(claude|anthropic|codex|copilot|gpt|gemini|cursor)|generated with.*(claude|codex|copilot|cursor)|claude\.com/claude-code|noreply@anthropic\.com'
portability_leaks='(/Users/[A-Za-z0-9._-]+/|/home/[A-Za-z0-9._-]+/|homebrew-private|hooks\.slack\.com/services/T[A-Za-z0-9]+/B[A-Za-z0-9]+/)'
if [ -e .git ] || [ -L .git ]; then
  if ! top="$(git rev-parse --show-toplevel)" || [ "$(cd "$top" && pwd -P)" != "$(pwd -P)" ]; then
    printf '%s\n' 'constraint broken: cannot verify the project Git root' >&2
    exit 1
  fi
  base="$(git rev-parse --verify --quiet origin/main || true)"
  if [ -n "$base" ]; then
    history="$(git log --format=%B "$base..HEAD")"
  else
    history="$(git log --format=%B)"
  fi
  if grep -qiE "$attribution" <<< "$history"; then
    fail "a commit in history carries AI attribution"
  fi
  if git grep -qiE "$attribution" -- . ':!scripts/check-constraints.sh'; then
    fail "a tracked file carries AI attribution"
  elif [ "$?" -ne 1 ]; then
    fail "could not inspect tracked files"
  fi
  if git grep -nE "$portability_leaks" -- . ':!scripts/check-constraints.sh' ':!scripts/test-constraints.sh'; then
    fail "a tracked file carries a hardcoded home path, private tap, or webhook-shaped URL"
  elif [ "$?" -ne 1 ]; then
    fail "could not inspect tracked files for portability leaks"
  fi
  databases="$(git ls-files '*.db' '*.db-shm' '*.db-wal')"
else
  printf '%s\n' 'Source archive: Git history unavailable. Checking files in the extracted tree.' >&2
  # Pass paths as distinct arguments, including names with spaces. grep
  # status 1 means no match. Propagate actual read errors through find.
  marked="$(find . -type f ! -path './scripts/check-constraints.sh' -exec sh -c '
    pattern=$1
    shift
    LC_ALL=C grep -ailE "$pattern" "$@" || [ "$?" -eq 1 ]
  ' sh "$attribution" {} +)"
  if [ -n "$marked" ]; then
    fail "an extracted file carries AI attribution"
  fi
  leaked="$(find . -type f ! -path './scripts/check-constraints.sh' ! -path './scripts/test-constraints.sh' -exec sh -c '
    pattern=$1
    shift
    LC_ALL=C grep -alE "$pattern" "$@" || [ "$?" -eq 1 ]
  ' sh "$portability_leaks" {} +)"
  if [ -n "$leaked" ]; then
    printf '%s\n' "$leaked" >&2
    fail "an extracted file carries a hardcoded home path, private tap, or webhook-shaped URL"
  fi
  databases="$(find . \( -type f -o -type l \) \( -name '*.db' -o -name '*.db-shm' -o -name '*.db-wal' \) -print)"
fi
if [ -n "$databases" ]; then
  printf '%s\n' "$databases" >&2
  fail "local SQLite database files must never be distributed"
fi

# 3. No relative/local Go imports in cmd, internal, or pkg.
if grep -rnE '^\s*"\.\.?/' cmd internal pkg --include='*.go'; then
  fail "relative Go imports are forbidden"
fi

# 4. Nothing outside cmd/site-lens imports cmd/site-lens.
if grep -rnE '"[^"]*/cmd/site-lens"' internal pkg --include='*.go'; then
  fail "packages under internal/ or pkg/ must not import cmd/site-lens"
fi

# 5. internal/crawl must not import storage, extract, analysis, ai, report, or adapter.
if grep -rnE '"[^"]*/internal/(storage|extract|analysis|ai|report|adapter)"' internal/crawl --include='*.go'; then
  fail "internal/crawl violates dependency boundaries (must not import storage/extract/analysis/ai/report/adapter)"
fi

# 6. internal/storage must not import crawl, extract, analysis, ai, report, or adapter.
if grep -rnE '"[^"]*/internal/(crawl|extract|analysis|ai|report|adapter)"' internal/storage --include='*.go'; then
  fail "internal/storage violates dependency boundaries (must not import crawl/extract/analysis/ai/report/adapter)"
fi

# 7. internal/cli and internal/admin must not import each other.
if [ -d internal/cli ] && grep -rnE '"[^"]*/internal/admin"' internal/cli --include='*.go'; then
  fail "internal/cli must not import internal/admin"
fi
if [ -d internal/admin ] && grep -rnE '"[^"]*/internal/cli"' internal/admin --include='*.go'; then
  fail "internal/admin must not import internal/cli"
fi

# 8. internal/ai must not import internal/analysis.
if [ -d internal/ai ] && grep -rnE '"[^"]*/internal/analysis"' internal/ai --include='*.go'; then
  fail "internal/ai must not import internal/analysis"
fi

exit "$failed"
