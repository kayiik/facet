import importlib.util
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
spec = importlib.util.spec_from_file_location(
    "fetch_compa_kernel", Path(__file__).with_name("fetch-compa-kernel.py"))
fetch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fetch)


class HostTargetTest(unittest.TestCase):
    def test_known_machines(self):
        self.assertEqual(fetch.host_target("Linux", "x86_64"), "linux/amd64")
        self.assertEqual(fetch.host_target("Darwin", "arm64"), "darwin/arm64")
        self.assertEqual(fetch.host_target("Windows", "AMD64"), "windows/amd64")

    def test_unknown_machine_is_none_not_a_guess(self):
        self.assertIsNone(fetch.host_target("FreeBSD", "x86_64"))
        self.assertIsNone(fetch.host_target("Linux", "riscv64"))


class PlaceTest(unittest.TestCase):
    def test_places_kernel_layout_and_modes(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "extracted"
            src.mkdir()
            kernel = src / "compa-kernel"
            kernel.write_bytes(b"kernel-bytes")
            license_file = src / "LICENSE"
            license_file.write_bytes(b"license")
            out = Path(tmp) / "dev"
            placed = fetch.place(
                [(kernel, "kernel/compa-kernel"), (license_file, "kernel/LICENSE")], out)
            self.assertEqual((out / "kernel/compa-kernel").read_bytes(), b"kernel-bytes")
            self.assertEqual((out / "kernel/LICENSE").read_bytes(), b"license")
            self.assertEqual(len(placed), 2)
            self.assertTrue((out / "kernel/compa-kernel").stat().st_mode & 0o111)

    def test_already_fetched_requires_pin_match(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp)
            self.assertFalse(fetch.already_fetched(out, "linux/amd64"))
            name, _digest = fetch.kernel_pin("linux/amd64")
            path = out / name
            path.parent.mkdir(parents=True)
            path.write_bytes(b"not the pinned kernel")
            self.assertFalse(fetch.already_fetched(out, "linux/amd64"))


if __name__ == "__main__":
    unittest.main()
