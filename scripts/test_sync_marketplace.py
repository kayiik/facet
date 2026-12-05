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


def write_tree(root, version, marketplace_version="0.0.1", ref="v0.0.1"):
    (root / "package.json").write_text(json.dumps({"version": version}), encoding="utf-8")
    marketplace = {
        "name": "facet",
        "owner": {"name": "kayiik", "url": "https://github.com/kayiik"},
        "metadata": {"description": "Facet's video production skills.", "version": marketplace_version},
        "plugins": [{
            "name": "facet",
            "source": {"source": "git-subdir", "url": "https://github.com/kayiik/facet.git",
                       "path": "plugins/claude", "ref": ref},
            "description": "Create, edit, render, and review video with Facet.",
            "version": marketplace_version,
        }],
    }
    path = root / ".claude-plugin"
    path.mkdir()
    (path / "marketplace.json").write_text(json.dumps(marketplace, indent=2) + "\n", encoding="utf-8")


def read_marketplace(root):
    return json.loads((root / ".claude-plugin" / "marketplace.json").read_text(encoding="utf-8"))


class SyncMarketplaceTest(unittest.TestCase):
    def test_syncs_stale_pin_from_package_json(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_tree(root, "0.0.2")
            version, changed = SYNC.sync_marketplace(root)
            self.assertEqual(version, "0.0.2")
            self.assertTrue(changed)
            marketplace = read_marketplace(root)
            self.assertEqual(marketplace["metadata"]["version"], "0.0.2")
            self.assertEqual(marketplace["plugins"][0]["version"], "0.0.2")
            self.assertEqual(marketplace["plugins"][0]["source"]["ref"], "v0.0.2")
            # Nothing else in the entry is rewritten.
            self.assertEqual(marketplace["plugins"][0]["source"]["path"], "plugins/claude")
            self.assertEqual(marketplace["name"], "facet")

    def test_in_sync_is_a_no_op(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_tree(root, "0.0.2", marketplace_version="0.0.2", ref="v0.0.2")
            before = (root / ".claude-plugin" / "marketplace.json").read_text(encoding="utf-8")
            version, changed = SYNC.sync_marketplace(root)
            self.assertEqual(version, "0.0.2")
            self.assertFalse(changed)
            self.assertEqual((root / ".claude-plugin" / "marketplace.json").read_text(encoding="utf-8"), before)

    def test_rejects_a_non_release_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            write_tree(root, "v0.0.2")
            with self.assertRaises(ValueError):
                SYNC.sync_marketplace(root)


if __name__ == "__main__":
    unittest.main()
