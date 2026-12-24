import importlib.util
from pathlib import Path
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parent.parent


def load_builder():
    spec = importlib.util.spec_from_file_location("build_release", ROOT / "scripts" / "build-release.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class ArchiveReproducibilityTest(unittest.TestCase):
    def test_tar_gz_archive_is_byte_identical_across_builds(self):
        builder = load_builder()
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            source = work / "facet"
            source.write_bytes(b"the same bytes")
            first = work / "first.tar.gz"
            second = work / "second.tar.gz"
            files = [(source, "bin/facet")]
            builder.write_archive(first, files)
            # Cross a second boundary: an unpinned gzip header changes here.
            time.sleep(1.1)
            builder.write_archive(second, files)
            self.assertEqual(first.read_bytes(), second.read_bytes())


if __name__ == "__main__":
    unittest.main()
