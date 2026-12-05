"""Sync the Claude Code plugin marketplace version from package.json.

    python scripts/sync-marketplace.py

The marketplace entry (.claude-plugin/marketplace.json) is versioned from
package.json, never pinned by hand: its metadata version, each plugin's
version and each plugin's git ref (vX.Y.Z) all follow package.json's
version. build-release.py runs this before packaging, and
scripts/release-package-smoke.mjs checks the two agree, so a release can
never ship a stale pin.
"""
import json
import sys
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from release_contract import release_version  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
MARKETPLACE = ROOT / ".claude-plugin" / "marketplace.json"


def sync_marketplace(root=ROOT):
    """Sync the marketplace versions from package.json.

    Returns (version, changed): the version synced to, and whether the
    marketplace file changed.
    """
    package = json.loads((root / "package.json").read_text(encoding="utf-8"))
    version = release_version(package["version"])
    path = root / ".claude-plugin" / "marketplace.json"
    marketplace = json.loads(path.read_text(encoding="utf-8"))
    marketplace.setdefault("metadata", {})["version"] = version
    for plugin in marketplace.get("plugins", []):
        plugin["version"] = version
        plugin.setdefault("source", {})["ref"] = f"v{version}"
    text = json.dumps(marketplace, indent=2) + "\n"
    if path.read_text(encoding="utf-8") == text:
        return version, False
    path.write_text(text, encoding="utf-8", newline="\n")
    return version, True


def main():
    version, changed = sync_marketplace()
    if changed:
        print(f"Synced the plugin marketplace to {version} from package.json")
    else:
        print(f"Plugin marketplace already at {version} from package.json")


if __name__ == "__main__":
    main()
