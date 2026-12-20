#!/bin/sh
# Smoke test for install.sh against releases built by scripts/build-release.py:
# install core, add the App, verify, refuse to remove a changed file, install
# Facet's pinned FFmpeg, Node and browser, prove offline skinned media with
# decoded sound, and uninstall without a trace while keeping selected project
# and ~/.facet files (marker, rendered media, summary, recipe manifest and
# recipe receipt) identical by SHA-256. The Linux offline UAT separately
# compares the whole project and recipe trees. With NEXT_DIR, a newer release,
# it also refuses a plain install of that release, upgrades to it, and rolls
# back to RELEASE_DIR. Runs with HOME set to a fresh temporary folder and
# records the host architecture and executable target separately.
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
file_hash() {
    "$python" -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$1"
}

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

marker=$project/project-marker.txt
skinned=$project/renders/skinned.mp4
summary=$project/smoke-media-summary.json
recipe_pack=$HOME/.facet/recipes/scene-player@0.2.0
recipe_manifest=$recipe_pack/scene-player/recipe.json
recipe_receipt=$recipe_pack/.facet-recipe.json
[ -f "$marker" ] || fail "project marker missing at $marker"
[ -f "$skinned" ] || fail "media proof left no skinned render at $skinned"
[ -f "$summary" ] || fail "media proof left no summary at $summary"
[ -f "$recipe_manifest" ] || fail "pinned recipe manifest missing at $recipe_manifest"
[ -f "$recipe_receipt" ] || fail "pinned recipe receipt missing at $recipe_receipt"
marker_hash=$(file_hash "$marker")
skinned_hash=$(file_hash "$skinned")
summary_hash=$(file_hash "$summary")
recipe_manifest_hash=$(file_hash "$recipe_manifest")
recipe_receipt_hash=$(file_hash "$recipe_receipt")

cp "$root/LICENSE" "$HOME/license.saved"
printf 'changed\n' >> "$root/LICENSE"
expect_failure "Preserving a modified or missing owned file" --uninstall
cp "$HOME/license.saved" "$root/LICENSE"
rm "$HOME/license.saved"

install_facet --uninstall
[ ! -e "$root" ] || fail "uninstall left $root"
[ ! -e "$HOME/.local/bin/facet" ] && [ ! -L "$HOME/.local/bin/facet" ] || fail "uninstall left the facet link"
[ ! -e "$start" ] || fail "uninstall left the Start entry"
[ -f "$marker" ] || fail "uninstall removed project data"
[ "$(cat "$marker")" = "facet smoke project data" ] || fail "uninstall changed project data"
[ "$(file_hash "$marker")" = "$marker_hash" ] || fail "uninstall changed the project marker"
[ -f "$skinned" ] || fail "uninstall removed the rendered project media"
[ "$(file_hash "$skinned")" = "$skinned_hash" ] || fail "uninstall changed the rendered project media"
[ -f "$summary" ] || fail "uninstall removed the project summary"
[ "$(file_hash "$summary")" = "$summary_hash" ] || fail "uninstall changed the project summary"
[ -d "$HOME/.facet" ] || fail "uninstall removed ~/.facet state"
[ -f "$recipe_manifest" ] || fail "uninstall removed the installed ~/.facet recipe"
[ "$(file_hash "$recipe_manifest")" = "$recipe_manifest_hash" ] || fail "uninstall changed the installed ~/.facet recipe manifest"
[ -f "$recipe_receipt" ] || fail "uninstall removed the recipe receipt"
[ "$(file_hash "$recipe_receipt")" = "$recipe_receipt_hash" ] || fail "uninstall changed the recipe receipt"
rm -rf "$HOME"
printf 'install.sh: core, App, verify%s, pinned recipe, offline skinned media with decoded sound and selected-file SHA-256 uninstall preservation passed (host %s/%s, target %s, revision %s)\n' \
    "$upgraded" "$host_system" "$host_machine" "$target" "$commit"
