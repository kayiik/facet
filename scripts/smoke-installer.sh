#!/bin/sh
# Smoke test for install.sh against releases built by scripts/build-release.py:
# install core, add the App, verify, refuse to remove a changed file, install
# Facet's pinned FFmpeg, Node and browser, prove offline skinned media with
# decoded sound, and uninstall without a trace while keeping project data and
# ~/.facet state. With NEXT_DIR, a newer release, it also refuses a plain
# install of that release, upgrades to it, and rolls back to RELEASE_DIR. Runs
# with HOME set to a fresh temporary folder and records the host architecture
# and executable target separately.
#
#   sh scripts/smoke-installer.sh [--installer FILE] RELEASE_DIR [NEXT_DIR]
set -eu
here=$(CDPATH= cd -P "$(dirname "$0")" && pwd -P)
installer=$here/../install.sh
if [ "${1:-}" = --installer ]; then
    installer=$2
    shift 2
fi
release=$1
next=${2:-}
version=$(awk -F '\t' '$1=="version" {print $2}' "$release/manifest.tsv")
# The installer refuses linked paths, and macOS's temporary folder is under
# the /var link: use the physical path.
HOME=$(CDPATH= cd -P "$(mktemp -d "${TMPDIR:-/tmp}/facet-smoke-home.XXXXXXXX")" && pwd -P)
export HOME
unset FACET_HOME FACET_APP_HOME COMPA_HOME FACET_RECIPES_REGISTRY_URL
root=$HOME/.local/lib/facet
facet=$root/bin/facet
host_system=$(uname -s)
host_machine=$(uname -m)
case "$(uname -s)" in
    Darwin) start=$HOME/Applications/Facet.app/Contents/MacOS/Facet ;;
    *) start=$HOME/.local/share/applications/facet.desktop ;;
esac

fail() { printf 'smoke-installer: %s\n' "$*" >&2; exit 1; }
install_facet() { sh "$installer" --components none --no-launch "$@"; }
expect_failure() {
    want=$1; shift
    if output=$(sh "$installer" --components none --no-launch "$@" 2>&1); then
        fail "install.sh $* should have failed with '$want'"
    fi
    case "$output" in *"$want"*) ;; *) fail "install.sh $* failed differently: $output" ;; esac
}
python=${PYTHON:-}
if [ -z "$python" ]; then
    if command -v python3 >/dev/null 2>&1; then
        python=python3
    elif command -v python >/dev/null 2>&1; then
        python=python
    else
        fail "python3 or python is required for the media proof"
    fi
fi

project=$HOME/smoke-project
mkdir -p "$project"
printf 'facet smoke project data\n' > "$project/project-marker.txt"

install_facet --mode core --distribution-dir "$release"
[ "$("$HOME/.local/bin/facet" version)" = "facet v$version" ] || fail "facet version through ~/.local/bin"
[ ! -e "$start" ] || fail "core mode made a Start entry"

install_facet --mode app --distribution-dir "$release"
[ "$("$HOME/.local/bin/facet-app" version)" = "facet-app $version" ] || fail "facet-app version"
[ -x "$root/kernel/compa-kernel" ] || fail "no kernel"
[ -e "$start" ] || fail "app mode made no Start entry"
install_facet --verify
receipt=$root/install-receipt.tsv
target=$(awk -F '\t' '$1=="target" {print $2}' "$receipt")
commit=$(awk -F '\t' '$1=="commit" {print $2}' "$receipt")
[ -n "$target" ] || fail "install receipt records no target"
[ -n "$commit" ] || fail "install receipt records no commit"
printf 'smoke-installer: host architecture %s/%s, executable target %s, revision %s, version %s\n' \
    "$host_system" "$host_machine" "$target" "$commit" "$version"
upgraded=

if [ -n "$next" ]; then
    next_version=$(awk -F '\t' '$1=="version" {print $2}' "$next/manifest.tsv")
    plan=$(sh "$installer" --upgrade --distribution-dir "$next" --dry-run)
    case "$plan" in *"Dry-run: upgrade Facet $next_version (core, app)"*) ;; *) fail "dry run: $plan" ;; esac

    expect_failure "Run with --upgrade" --distribution-dir "$next"
    install_facet --upgrade --distribution-dir "$next"
    [ "$("$HOME/.local/bin/facet" version)" = "facet v$next_version" ] || fail "upgraded facet version"
    install_facet --verify

    # Rollback: explicitly downgrade to the tested release with --upgrade.
    rollback_plan=$(sh "$installer" --upgrade --distribution-dir "$release" --dry-run)
    case "$rollback_plan" in *"Dry-run: upgrade Facet $version (core, app)"*) ;; *) fail "rollback dry run: $rollback_plan" ;; esac
    install_facet --upgrade --distribution-dir "$release"
    [ "$("$HOME/.local/bin/facet" version)" = "facet v$version" ] || fail "rolled-back facet version"
    [ "$("$HOME/.local/bin/facet-app" version)" = "facet-app $version" ] || fail "rolled-back facet-app version"
    install_facet --verify
    upgraded=", upgrade $version -> $next_version, rollback $next_version -> $version"
fi

# Install Facet's pinned copies of the tools the native media proof runs on.
printf 'smoke-installer: installing pinned ffmpeg, node and browser components\n'
"$facet" install --force ffmpeg node browser

"$python" "$here/smoke-media.py" \
    --facet "$facet" \
    --home "$HOME" \
    --root "$root" \
    --fixture "$here/../fixtures/portable-replay" \
    --project "$project" \
    --summary "$project/smoke-media-summary.json"

skinned=$project/renders/skinned.mp4
recipe_pack=$HOME/.facet/recipes/scene-player@0.2.0
recipe_manifest=$recipe_pack/scene-player/recipe.json
[ -f "$skinned" ] || fail "media proof left no skinned render at $skinned"
[ -f "$recipe_manifest" ] || fail "pinned recipe manifest missing at $recipe_manifest"
cp "$skinned" "$HOME/skinned.saved"
cp "$recipe_manifest" "$HOME/recipe.saved"

cp "$root/LICENSE" "$HOME/license.saved"
printf 'changed\n' >> "$root/LICENSE"
expect_failure "Preserving a modified or missing owned file" --uninstall
cp "$HOME/license.saved" "$root/LICENSE"
rm "$HOME/license.saved"

install_facet --uninstall
[ ! -e "$root" ] || fail "uninstall left $root"
[ ! -e "$HOME/.local/bin/facet" ] && [ ! -L "$HOME/.local/bin/facet" ] || fail "uninstall left the facet link"
[ ! -e "$start" ] || fail "uninstall left the Start entry"
[ -f "$project/project-marker.txt" ] || fail "uninstall removed project data"
[ "$(cat "$project/project-marker.txt")" = "facet smoke project data" ] || fail "uninstall changed project data"
[ -f "$skinned" ] || fail "uninstall removed the rendered project media"
cmp "$skinned" "$HOME/skinned.saved" || fail "uninstall changed the rendered project media"
[ -f "$project/smoke-media-summary.json" ] || fail "uninstall removed the project summary"
[ -d "$HOME/.facet" ] || fail "uninstall removed ~/.facet state"
[ -f "$recipe_manifest" ] || fail "uninstall removed the installed ~/.facet recipe"
cmp "$recipe_manifest" "$HOME/recipe.saved" || fail "uninstall changed the installed ~/.facet recipe"
[ -f "$recipe_pack/.facet-recipe.json" ] || fail "uninstall removed the recipe receipt"
rm -rf "$HOME"
printf 'install.sh: core, App, verify%s, pinned recipe, offline skinned media with decoded sound and uninstall preservation passed (host %s/%s, target %s, revision %s)\n' \
    "$upgraded" "$host_system" "$host_machine" "$target" "$commit"
