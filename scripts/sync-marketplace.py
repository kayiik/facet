"""Sync the plugin marketplace versions from package.json.

    python scripts/sync-marketplace.py

The marketplace entries are versioned from package.json, never pinned by
hand: each entry's version fields and git ref (vX.Y.Z) follow package.json's
version. build-release.py runs this before packaging, and
scripts/release-package-smoke.mjs checks them all agree, so a release can
never ship a stale pin. The three entries are the Claude Code, GitHub
Copilot CLI and Codex marketplaces; the Codex entry carries no version of
its own, only the ref.
"""
import json
import sys
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from release_contract import release_version  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
MARKETPLACES = (
    ROOT / ".claude-plugin" / "marketplace.json",
    ROOT / ".github" / "plugin" / "marketplace.json",
    ROOT / ".agents" / "plugins" / "marketplace.json",
)


def sync_marketplace(root=ROOT):
    """Sync the marketplace versions from package.json.

    Returns (version, changed): the version synced to, and whether any
    marketplace file changed.
    """
    package = json.loads((root / "package.json").read_text(encoding="utf-8"))
    version = release_version(package["version"])
    changed = False
    for relative in (".claude-plugin/marketplace.json", ".github/plugin/marketplace.json",
                     ".agents/plugins/marketplace.json"):
        path = root / relative
        marketplace = json.loads(path.read_text(encoding="utf-8"))
        if "metadata" in marketplace:
            marketplace["metadata"]["version"] = version
        for plugin in marketplace.get("plugins", []):
            if "version" in plugin:
                plugin["version"] = version
            plugin.setdefault("source", {})["ref"] = f"v{version}"
        text = json.dumps(marketplace, indent=2) + "\n"
        if path.read_text(encoding="utf-8") != text:
            path.write_text(text, encoding="utf-8", newline="\n")
            changed = True
    return version, changed


def main():
    version, changed = sync_marketplace()
    if changed:
        print(f"Synced the plugin marketplaces to {version} from package.json")
    else:
        print(f"Plugin marketplaces already at {version} from package.json")


if __name__ == "__main__":
    main()
