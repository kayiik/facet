#!/bin/sh
# Prepare a fresh-HOME, offline install of a Facet release for an independent
# UAT run. This is the only setup step the Tester runs; the rest is the runbook
# in docs/testing/instabox-uat.md.
#
#   sh scripts/bootstrap-instabox-uat.sh --release DIR --version VERSION \
#     --home DIR [--dry-run]
#
# It refuses a HOME that already has anything in it, verifies the release's
# SHA256SUMS, and installs with the release's own install.sh from a local
# distribution directory. It never downloads, never edits a shell profile, and
# never touches the repository.
set -eu

fail() {
    printf 'bootstrap-instabox-uat: %s\n' "$*" >&2
    exit 1
}

usage() {
    printf '%s\n' \
        'Usage: sh scripts/bootstrap-instabox-uat.sh --release DIR --version VERSION --home DIR [--dry-run]' \
        '' \
        '  --release DIR    The release folder: SHA256SUMS, archives, install.sh.' \
        '  --version        The release version, without the leading v.' \
        '  --home DIR       A HOME that does not exist yet, or is empty.' \
        '  --dry-run        Check the inputs and print the plan; change nothing.' \
        '' \
        'Refuses an occupied HOME, a missing SHA256SUMS, a checksum mismatch, or' \
        'a release that does not name this platform.'
}

release=
version=
home=
dry_run=no

while [ "$#" -gt 0 ]; do
    case "$1" in
        --release) [ "$#" -ge 2 ] && [ -n "$2" ] || fail "missing value for --release"; release=$2; shift 2 ;;
        --version) [ "$#" -ge 2 ] && [ -n "$2" ] || fail "missing value for --version"; version=$2; shift 2 ;;
        --home) [ "$#" -ge 2 ] && [ -n "$2" ] || fail "missing value for --home"; home=$2; shift 2 ;;
        --dry-run) dry_run=yes; shift ;;
        --help|-h) usage; exit 0 ;;
        *) fail "unknown argument: $1" ;;
    esac
done

[ -n "$release" ] || fail "--release is required"
[ -n "$version" ] || fail "--version is required"
[ -n "$home" ] || fail "--home is required"

version=${version#v}
case "$version" in
    *[!0-9A-Za-z.+-]*) fail "version has unexpected characters: $version" ;;
esac

release=$(cd "$release" 2>/dev/null && pwd) || fail "release folder does not exist: $release"
[ -f "$release/SHA256SUMS" ] || fail "$release/SHA256SUMS is missing"
[ -f "$release/install.sh" ] || fail "$release/install.sh is missing"

# The HOME must be new or empty. An occupied HOME is the classic way a
# "fresh" run silently reuses a previous state and stops being fresh.
if [ -e "$home" ]; then
    [ -d "$home" ] || fail "$home exists and is not a directory"
    if [ -n "$(ls -A "$home" 2>/dev/null)" ]; then
        fail "$home is not empty; a UAT run needs a fresh HOME"
    fi
else
    parent=$(dirname "$home")
    [ -d "$parent" ] || fail "$parent does not exist; create it first"
fi

case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "unsupported operating system: $(uname -s)" ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) fail "unsupported architecture: $(uname -m)" ;;
esac
archive="facet-core_${version}_${os}_${arch}.tar.gz"
[ -f "$release/$archive" ] || fail "$release/$archive is not in the release; this platform is $os/$arch"
grep -q " $archive\$" "$release/SHA256SUMS" || fail "SHA256SUMS does not name $archive"

if [ "$dry_run" = yes ]; then
    printf 'release:   %s\n' "$release"
    printf 'version:   %s\n' "$version"
    printf 'home:      %s (fresh)\n' "$home"
    printf 'platform:  %s/%s\n' "$os" "$arch"
    printf 'archive:   %s\n' "$archive"
    printf 'plan:      verify SHA256SUMS, then install.sh --distribution-dir %s --no-path --no-launch --components none\n' "$release"
    exit 0
fi

# Verify every file the release names that is present, and refuse a missing one.
# This mirrors scripts/verify-uat-verdict.mjs so setup fails before the run does.
(
    cd "$release"
    while read -r digest name; do
        [ -n "$digest" ] || continue
        [ -n "$name" ] || fail "malformed SHA256SUMS line"
        [ -f "$name" ] || fail "SHA256SUMS names a missing file: $name"
        if command -v sha256sum >/dev/null 2>&1; then
            actual=$(sha256sum "$name" | awk '{print $1}')
        else
            actual=$(shasum -a 256 "$name" | awk '{print $1}')
        fi
        [ "$actual" = "$digest" ] || fail "$name does not match SHA256SUMS"
    done < SHA256SUMS
)

mkdir -p "$home"
install_dir="$home/.local/lib/facet"
printf 'Installing Facet %s from %s into a fresh HOME at %s\n' "$version" "$release" "$home"
HOME="$home" sh "$release/install.sh" \
    --distribution-dir "$release" \
    --version "$version" \
    --install-dir "$install_dir" \
    --components none \
    --no-path --no-launch --no-open

printf '\nInstalled. Export these for every shell in this run:\n\n'
printf '  export HOME="%s"\n' "$home"
printf '  export PATH="%s/bin:$PATH"\n' "$install_dir"
printf '  export FACET_HOME="%s/.facet"\n\n' "$home"
printf 'Then: facet version, facet doctor, and follow docs/testing/instabox-uat.md.\n'
