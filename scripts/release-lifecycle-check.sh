#!/usr/bin/env bash
# release-lifecycle-check.sh -- gate: every accepted release-harness contract
# must have a confirmed review covering the current source tree.
#
# Usage: bash scripts/release-lifecycle-check.sh
#   Run from anywhere in the checkout; the script finds the repository root
#   from its own location. Requires the release-harness CLI: run `npm ci`
#   first (it installs the pinned @xibodev/release-harness from package.json),
#   or have `release-harness` on PATH.
#
# Exit 0 only when `lifecycle check --contract <digest>` exits 0 for every
# accepted contract in .release-harness/accepted/. Any other exit -- missing,
# stale, unconfirmed or blocking review -- fails this script.
#
# This is the local form of the gate the release workflow runs before it
# builds anything (see .github/workflows/release.yml, job `lifecycle`).
# It exists because of #82: v0.0.4 was tagged at 2ae8915 with no review
# covering that tree, so all four checks exited 2 with REVIEW_STALE and the
# confirmed baseline reviews only landed afterwards (cb94579). The tag could
# not be rewritten. Do not tag while this script fails; run the review-change
# flow in docs/releases/release-checklist.md instead.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if command -v release-harness >/dev/null 2>&1; then
  RH=(release-harness)
elif [ -x "$ROOT/node_modules/.bin/release-harness" ]; then
  RH=("$ROOT/node_modules/.bin/release-harness")
elif [ -f "$ROOT/node_modules/@xibodev/release-harness/bin/release-harness.js" ]; then
  # Installed without bin links (e.g. `npm ci --no-bin-links`): run the
  # entry point directly instead of through node_modules/.bin.
  RH=(node "$ROOT/node_modules/@xibodev/release-harness/bin/release-harness.js")
else
  RH=(npx --no-install release-harness)
fi

shopt -s nullglob
contracts=(.release-harness/accepted/*.contract.json)
shopt -u nullglob
if [ "${#contracts[@]}" -eq 0 ]; then
  echo "release-lifecycle-check: no accepted contracts in .release-harness/accepted/" >&2
  exit 1
fi

fail=0
for file in "${contracts[@]}"; do
  digest="$(basename "$file" .contract.json)"
  echo "--- lifecycle check --contract $digest"
  if "${RH[@]}" lifecycle check --contract "$digest"; then
    echo "ok: $digest"
  else
    code=$?
    echo "FAIL: $digest exited $code" >&2
    fail=1
  fi
done

if [ "$fail" -ne 0 ]; then
  echo "release-lifecycle-check: FAILED -- a confirmed review does not cover the current tree." >&2
  echo "Do not tag. Follow docs/releases/release-checklist.md (review-change flow) and re-run." >&2
  exit 1
fi
echo "release-lifecycle-check: all ${#contracts[@]} accepted contracts covered (exit 0)."
