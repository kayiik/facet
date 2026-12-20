"""Tests for the release contract both installers rely on."""
import importlib.util
import re
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import release_contract as rc  # noqa: E402

COMMIT = "a" * 40


def entries(version="1.2.3", targets=("linux/amd64", "windows/amd64")):
    out = []
    for target in targets:
        for product, members in (("core", rc.core_members(target)), ("app", rc.app_members(target))):
            out.append((product, target, rc.archive_name(product, version, target), {m: "b" * 64 for m in members}))
    return out


class ReleaseContractTest(unittest.TestCase):
    def test_archive_names(self):
        self.assertEqual(rc.archive_name("core", "0.0.2", "windows/arm64"), "facet-core_0.0.2_windows_arm64.zip")
        self.assertEqual(rc.archive_name("app", "0.0.2", "darwin/amd64"), "facet-app_0.0.2_darwin_amd64.tar.gz")
        for product, target in (("bundle", "linux/amd64"), ("core", "plan9/amd64")):
            with self.assertRaises(ValueError):
                rc.archive_name(product, "0.0.2", target)

    def test_versions(self):
        for good in ("0.0.1", "1.20.3", "0.0.2-rc.1"):
            self.assertEqual(rc.release_version(good), good)
        for bad in ("v0.0.1", "0.1", "01.0.0", "0.0.1-01", "0.0.1-"):
            with self.assertRaises(ValueError):
                rc.release_version(bad)

    def test_unsafe_members(self):
        for bad in ("../x", "/abs", "a/./b", "bin/CON.exe", "bin/fac et", "bin/x."):
            with self.assertRaises(ValueError):
                rc.safe_member(bad)
        with self.assertRaises(ValueError):
            rc.validate_member_set(["bin/facet", "BIN/FACET"])
        with self.assertRaises(ValueError):
            rc.validate_member_set(["kernel", "kernel/LICENSE"])

    def test_manifest_round_trip(self):
        text = rc.release_tsv("1.2.3", COMMIT, entries())
        parsed = rc.parse_release_tsv(text)
        self.assertEqual(parsed["version"], "1.2.3")
        self.assertEqual(parsed["archives"][("app", "windows/amd64")], "facet-app_1.2.3_windows_amd64.zip")
        self.assertIn("kernel/compa-kernel.exe", parsed["files"][("app", "windows/amd64")])
        self.assertIn("bin/facet", parsed["files"][("core", "linux/amd64")])

    def test_manifest_refuses_other_files(self):
        extra = entries()
        extra[0][3]["bin/other"] = "c" * 64
        with self.assertRaises(ValueError):
            rc.release_tsv("1.2.3", COMMIT, extra)
        text = rc.release_tsv("1.2.3", COMMIT, entries()).replace("facet-release-v1", "facet-release-v0")
        with self.assertRaises(ValueError):
            rc.parse_release_tsv(text)

    def test_products_do_not_share_files(self):
        for target in rc.TARGETS:
            core, app = set(rc.core_members(target)), set(rc.app_members(target))
            self.assertFalse(core & app, target)
            rc.validate_member_set(core | app)

    def test_compa_pins_cover_every_target(self):
        for target in rc.TARGETS:
            asset, archive_digest, kernel_digest = rc.COMPA_ARCHIVES[target]
            self.assertIn(rc.COMPA_VERSION, asset)
            self.assertRegex(archive_digest, rc.HASH)
            self.assertRegex(kernel_digest, rc.HASH)
            self.assertEqual(rc.compa_members(target)[0][1], "kernel/compa-kernel" + rc.exe(target))

    def test_next_version_for_the_upgrade_tests(self):
        spec = importlib.util.spec_from_file_location("next_version", Path(__file__).resolve().parent / "next-version.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        for version, following in (("0.0.2", "0.0.3"), ("1.9.9", "1.9.10"), ("0.1.0-rc.1", "0.1.1")):
            self.assertEqual(module.next_version(version), following)
        with self.assertRaises(ValueError):
            module.next_version("v0.0.2")


class SmokeMediaOptionalToolsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec = importlib.util.spec_from_file_location("smoke_media", Path(__file__).resolve().parent / "smoke-media.py")
        cls.smoke = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.smoke)

    def test_unsupported_mapping_matches_component_pins(self):
        source = (Path(__file__).resolve().parent.parent / "internal" / "components" / "optional_tools.go").read_text(
            encoding="utf-8"
        )
        pinned = {}
        for tool in self.smoke.OPTIONAL_TOOLS:
            block = re.search(rf"var {tool}Pins = map\[string\]\[\]download\{{(.*?)\n\}}", source, re.S)
            self.assertIsNotNone(block, f"no {tool}Pins map in optional_tools.go")
            pinned[tool] = set(re.findall(r'^\s*"([a-z0-9]+/[a-z0-9]+)":', block.group(1), re.M))
        self.assertEqual(pinned, {
            "bonedry": {"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64"},
            "sculta": {"linux/amd64", "linux/arm64"},
            "hullyeah": {"darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64"},
        })
        self.assertEqual(set(self.smoke.UNSUPPORTED_OPTIONAL_TOOLS), set(self.smoke.OPTIONAL_TOOLS))
        for tool in self.smoke.OPTIONAL_TOOLS:
            self.assertEqual(
                self.smoke.UNSUPPORTED_OPTIONAL_TOOLS[tool],
                set(rc.TARGETS) - pinned[tool],
                tool,
            )

    def test_check_components_requires_usable_optional_tool_explanations(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "installed"
            path.write_text("x", encoding="utf-8")

            def component_report(host):
                report = {name: {"state": "installed", "path": str(path)} for name in ("ffmpeg", "node", "browser")}
                for tool in self.smoke.OPTIONAL_TOOLS:
                    if host in self.smoke.UNSUPPORTED_OPTIONAL_TOOLS[tool]:
                        report[tool] = {
                            "state": "unavailable",
                            "detail": f"Facet has no Tool for {host}; the pinned release ships no build for this host",
                        }
                    else:
                        report[tool] = {
                            "state": "missing",
                            "detail": f"Tool is not installed; facet install {tool}",
                        }
                return report

            for host in rc.TARGETS:
                checked = self.smoke.check_components(component_report(host), host)
                self.assertEqual(set(checked), set(self.smoke.OPTIONAL_TOOLS))

            supported = component_report("linux/amd64")
            supported["sculta"] = {"state": "unavailable", "detail": "Facet has no Sculta for linux/amd64"}
            with self.assertRaises(self.smoke.SmokeError):
                self.smoke.check_components(supported, "linux/amd64")

            unsupported = component_report("windows/arm64")
            unsupported["sculta"] = {"state": "missing", "detail": "facet install sculta"}
            with self.assertRaises(self.smoke.SmokeError):
                self.smoke.check_components(unsupported, "windows/arm64")

            no_hint = component_report("linux/amd64")
            no_hint["hullyeah"] = {"state": "missing", "detail": "not installed"}
            with self.assertRaises(self.smoke.SmokeError):
                self.smoke.check_components(no_hint, "linux/amd64")


if __name__ == "__main__":
    unittest.main()
