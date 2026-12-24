"""Tests for the plugin marketplace version sync."""
import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
SCRIPTS = Path(__file__).resolve().parent


def load_sync():
    spec = importlib.util.spec_from_file_location("sync_marketplace", SCRIPTS / "sync-marketplace.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


SYNC = load_sync()

# The three marketplace entries, in the shape each one has in the repo: the
# Claude Code and Copilot entries carry a metadata version and a plugin
# version; the Codex entry carries no version of its own, only the ref.
MARKETPLACES = {
    ".claude-plugin/marketplace.json": {
        "name": "facet",
        "metadata": {"description": "Facet's video production skills.", "version": "0.0.1"},
        "plugins": [{
            "name": "facet",
            "source": {"source": "git-subdir", "url": "https://github.com/kayiik/facet.git",
                       "path": "plugins/claude", "ref": "v0.0.1"},
            "description": "Create, edit, render, and review video with Facet.",
            "version": "0.0.1",
        }],
    },
    ".github/plugin/marketplace.json": {
        "name": "facet",
        "metadata": {"description": "Facet's video production skills.", "version": "0.0.1"},
        "plugins": [{
            "name": "facet",
            "source": {"source": "github", "repo": "kayiik/facet",
                       "path": "plugins/copilot", "ref": "v0.0.1"},
            "description": "Create, edit, render, and review video with Facet.",
            "version": "0.0.1",
        }],
    },
    ".agents/plugins/marketplace.json": {
        "name": "facet",
        "plugins": [{
            "name": "facet",
            "source": {"source": "git-subdir", "url": "https://github.com/kayiik/facet.git",
                       "path": "plugins/codex", "ref": "v0.0.1"},
            "policy": {"installation": "AVAILABLE", "authentication": "ON_INSTALL"},
            "category": "Productivity",
        }],
    },
}


def write_tree(root, version, marketplace_version="0.0.1", ref="v0.0.1"):
    (root / "package.json").write_text(json.dumps({"version": version}), encoding="utf-8")
    for relative, doc in MARKETPLACES.items():
        doc = json.loads(json.dumps(doc))
        if "metadata" in doc:
            doc["metadata"]["version"] = marketplace_version
        for plugin in doc["plugins"]:
            if "version" in plugin:
                plugin["version"] = marketplace_version
            plugin["source"]["ref"] = ref
        path = root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(json.dumps(doc, indent=2) + "\n", encoding="utf-8")


def read_marketplace(root, relative):
    return json.loads((root / relative).read_text(encoding="utf-8"))


class SyncMarketplaceTest(unittest.TestCase):
    def test_syncs_stale_pins_from_package_json(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_tree(root, "0.0.2")
            version, changed = SYNC.sync_marketplace(root)
            self.assertEqual(version, "0.0.2")
            self.assertTrue(changed)
            for relative in MARKETPLACES:
                marketplace = read_marketplace(root, relative)
                if "metadata" in marketplace:
                    self.assertEqual(marketplace["metadata"]["version"], "0.0.2")
                for plugin in marketplace["plugins"]:
                    if "version" in plugin:
                        self.assertEqual(plugin["version"], "0.0.2")
                    self.assertEqual(plugin["source"]["ref"], "v0.0.2")
            # Nothing else in an entry is rewritten.
            claude = read_marketplace(root, ".claude-plugin/marketplace.json")
            self.assertEqual(claude["plugins"][0]["source"]["path"], "plugins/claude")
            self.assertEqual(claude["name"], "facet")
            codex = read_marketplace(root, ".agents/plugins/marketplace.json")
            self.assertNotIn("metadata", codex)
            self.assertNotIn("version", codex["plugins"][0])

    def test_in_sync_is_a_no_op(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_tree(root, "0.0.2", marketplace_version="0.0.2", ref="v0.0.2")
            before = {relative: (root / relative).read_text(encoding="utf-8") for relative in MARKETPLACES}
            version, changed = SYNC.sync_marketplace(root)
            self.assertEqual(version, "0.0.2")
            self.assertFalse(changed)
            for relative in MARKETPLACES:
                self.assertEqual((root / relative).read_text(encoding="utf-8"), before[relative])

    def test_rejects_a_non_release_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_tree(root, "v0.0.2")
            with self.assertRaises(ValueError):
                SYNC.sync_marketplace(root)


if __name__ == "__main__":
    unittest.main()
