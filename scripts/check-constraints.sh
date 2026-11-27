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

# 1. No AI attribution in unreleased commits or tracked files.
attribution='co-authored-by:[^\n]*(claude|anthropic|codex|copilot|gpt|gemini|cursor)|generated with[^\n]*(claude|codex|copilot|cursor)|claude\.com/claude-code|noreply@anthropic\.com'
base="$(git rev-parse --verify --quiet origin/main || true)"
if [ -n "$base" ]; then
  if git log --format=%B "$base..HEAD" | grep -qiE "$attribution"; then
    fail "a commit since origin/main carries AI attribution"
  fi
else
  if git log --format=%B | grep -qiE "$attribution"; then
    fail "a commit in history carries AI attribution"
  fi
fi
if git grep -qiE "$attribution" -- . ':!scripts/check-constraints.sh'; then
  fail "a tracked file carries AI attribution"
fi

# 2. Never track local SQLite databases or WAL/SHM sidecar files.
tracked_dbs="$(git ls-files '*.db' '*.db-shm' '*.db-wal')"
if [ -n "$tracked_dbs" ]; then
  printf '%s\n' "$tracked_dbs" >&2
  fail "local SQLite database files must never be tracked"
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
