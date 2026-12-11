#!/usr/bin/env bash
# Facet development loop (Linux, macOS).
#
# Builds the facet in this checkout and lays it out like an installed runtime:
#
#   build/dev/bin/facet
#   build/dev/bin/facet-app
#   build/dev/kernel/compa-kernel              (pinned Compa release, fetched+verified)
#   build/dev/dependencies/remotion-composer   (a link to this checkout's composer)
#   build/dev/dependencies/hyperframes         (the pinned HyperFrames, from facet install)
#
# so the dev build finds its composer and HyperFrames the way an installed one
# does, with no environment variables. Then it wires the dev build into your
# agentic CLIs. Run it again after changing Go code; composer changes need no
# rebuild, because the link points at this checkout.
#
#   scripts/dev.sh                 # build, prepare, wire claude and opencode
#   WIRE=all scripts/dev.sh        # wire every CLI found
#   SKIP_COMPOSER=1 scripts/dev.sh # rebuild Go only
#   NO_WIRE=1 scripts/dev.sh
#   SKIP_KERNEL=1 scripts/dev.sh # do not fetch compa-kernel (App will not start)
set -euo pipefail
repo="$(cd "$(dirname "$0")/.." && pwd)"
dev="$repo/build/dev"
deps="$dev/dependencies"
mkdir -p "$dev/bin" "$deps"
exe="$dev/bin/facet"

echo "facet: building $exe"
(cd "$repo" && GOTOOLCHAIN=go1.26.6 go build -trimpath -o "$exe" ./cmd/facet)
echo "facet: building $dev/bin/facet-app"
(cd "$repo" && GOTOOLCHAIN=go1.26.6 go build -trimpath -o "$dev/bin/facet-app" ./cmd/facet-app)
if [ -z "${SKIP_KERNEL:-}" ]; then
  # The repo does not build Compa; fetch the pinned kernel the release ships.
  python3 "$repo/scripts/fetch-compa-kernel.py" --out "$dev"
fi

composer="$repo/remotion-composer"
if [ -z "${SKIP_COMPOSER:-}" ]; then
  echo "facet: installing the composer's packages and browser"
  (cd "$composer" && npm ci --no-audit --no-fund && node node_modules/@remotion/cli/remotion-cli.js browser ensure)
fi
[ -e "$deps/remotion-composer" ] || ln -s "$composer" "$deps/remotion-composer"

hyper_entry="$deps/hyperframes/node_modules/hyperframes/bin/hyperframes.mjs"
if [ -z "${SKIP_HYPERFRAMES:-}" ] && [ ! -f "$hyper_entry" ]; then
  # The dev build installs HyperFrames beside itself, as an installed facet does.
  echo "facet: installing HyperFrames"
  "$exe" install hyperframes
fi

# An explicit override would win over the layout above and hide it.
for name in FACET_REMOTION_COMPOSER FACET_HYPERFRAMES; do
  if [ -n "${!name:-}" ]; then
    echo "facet: note: $name is set and overrides the dev layout; unset it to use build/dev/dependencies"
  fi
done

if [ -z "${NO_WIRE:-}" ]; then
  echo "facet: wiring ${WIRE:-claude,opencode} to the dev build"
  "$exe" wire "${WIRE:-claude,opencode}" --exe "$exe"
fi

"$exe" version
echo "facet: ready. Start a new CLI session so it loads the skill, agents and MCP server."
echo "facet: App: $dev/bin/facet-app --no-browser"
