"""The release contract: what a Facet release holds, and how its manifest reads.

A release has two products for each target: core (the facet command) and app
(the Facet App with Compa's kernel). Both installers read manifest.tsv to know
every archive and the SHA-256 of every file in it.
"""
import hashlib
from pathlib import Path, PurePosixPath
import re
import subprocess
import tarfile
import urllib.request
import zipfile


TARGETS = ("windows/amd64", "windows/arm64", "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64")
PRODUCTS = ("core", "app")
INSTALLERS = ("install.ps1", "install.sh")
MANIFEST_FORMAT = "facet-release-v1"
HASH = re.compile(r"[0-9a-f]{64}")
COMMIT = re.compile(r"[0-9a-f]{40}(?:[0-9a-f]{24})?")

# The App ships compa-kernel unchanged from Compa's own release, checked
# against these digests: each archive's, as Compa's SHA256SUMS lists it, and
# the kernel's inside it.
COMPA_VERSION = "0.0.3"
COMPA_RELEASE = f"https://github.com/kayiik/compa/releases/download/v{COMPA_VERSION}/"
COMPA_ARCHIVES = {
    "windows/amd64": ("compa_0.0.3_windows_amd64.zip", "411cd7a79b08e49c02035af3540ab64199af403c346c7600d49a7431f1bef5cb",
                      "11bb57b35d29559917046b803e838a3f9c95586a1baf8c659b1db57f8ce03baa"),
    "windows/arm64": ("compa_0.0.3_windows_arm64.zip", "ecbfb24c3a2020d3dafff31644c517601051df46aa59f76070caacfffd607797",
                      "4f00dd6e901636681a33937eb884194c7b28f26ec5af6f4c92cbac5d997ab401"),
    "linux/amd64": ("compa_0.0.3_linux_amd64.tar.gz", "10906f41c195fe55ae370eec2b7f12b5e18b4febfa5e677a4c9461b5ec34187b",
                    "4741cdee544d17288738fbe64f654bc3afdecd2fa1f126dfbe2e4b24d8bba75c"),
    "linux/arm64": ("compa_0.0.3_linux_arm64.tar.gz", "f133aba986fd2836e2f1eace189d0311cbbde35f1befeceb103c33f51c77879b",
                    "3081fcd038159f9e658a1dad6245e1ba4b9a1612707bea839d945e727155c727"),
    "darwin/amd64": ("compa_0.0.3_darwin_amd64.tar.gz", "ec04f5fdf314f05415a2b04c2c22cbc977f95e5614ede5b7853b579ad16ff27c",
                     "42ee9fbeb1c079a912b1327a9f3a992c86d948ff7d978509d4de2189366b741e"),
    "darwin/arm64": ("compa_0.0.3_darwin_arm64.tar.gz", "3b1164b139703ce514a9d23a544df644358b48e9d3565d72f05a63af5802b04e",
                     "7ac8b6d0f326fa1c55bb68bdc1fdc17775174bcb0e457a1116cf8a0d9d0335d5"),
}
COMPA_TEXTS = (("LICENSE", "kernel/LICENSE", "4373e3ecad19c9f494f5faee7e02c4595e64344714e40eb21e34dbfba231a02f"),
               ("NOTICE", "kernel/NOTICE", "65d2feac59096d8a88c46bc3e5417c42a3ff1664578926994ca4543ed09ca56f"))
COMPA_NOTICE = (
    "\n## Compa's kernel\n\n"
    "Shipped unchanged from Compa's own release, with its LICENSE and NOTICE in kernel/:\n"
    f"Compa {COMPA_VERSION} \u2014 https://github.com/kayiik/compa. kernel/compa-kernel records these modules:\n\n"
)


def exe(target):
    return ".exe" if target.startswith("windows/") else ""


def core_members(target):
    """The files a core archive holds, named as they are installed."""
    return (f"bin/facet{exe(target)}", "LICENSE", "THIRD_PARTY_NOTICES.md")


def app_members(target):
    """The files an app archive holds, named as they are installed."""
    return (f"bin/facet-app{exe(target)}", f"kernel/compa-kernel{exe(target)}", "kernel/LICENSE", "kernel/NOTICE",
            "app/LICENSE", "app/THIRD_PARTY_NOTICES.md")


def compa_members(target):
    """(member, destination, SHA-256) of each file the app takes from Compa's release for target."""
    kernel = (f"compa-kernel{exe(target)}", f"kernel/compa-kernel{exe(target)}", COMPA_ARCHIVES[target][2])
    return (kernel, *COMPA_TEXTS)


def compa_archive(target, downloads):
    """Compa's release archive for target, fetched once into downloads and checked against its pin."""
    asset, expected, _ = COMPA_ARCHIVES[target]
    path = Path(downloads) / asset
    if not path.is_file():
        partial = Path(downloads) / (asset + ".part")
        with urllib.request.urlopen(COMPA_RELEASE + asset, timeout=120) as response, partial.open("wb") as out:
            for block in iter(lambda: response.read(1024 * 1024), b""):
                out.write(block)
        partial.replace(path)
    if sha256_file(path) != expected:
        raise RuntimeError(f"{asset} differs from the pinned Compa release")
    return path


def take_compa(target, downloads, destination):
    """[(path, archive name)] of the files the app takes from Compa's release for target, each checked against its pin."""
    archive_path = compa_archive(target, downloads)
    destination = Path(destination)
    destination.mkdir(parents=True, exist_ok=True)
    taken = []
    with (zipfile.ZipFile(archive_path) if archive_path.suffix == ".zip" else tarfile.open(archive_path)) as archive:
        for member, name, expected in compa_members(target):
            if isinstance(archive, zipfile.ZipFile):
                data = archive.read(member)
            else:
                with archive.extractfile(member) as stream:
                    data = stream.read()
            if hashlib.sha256(data).hexdigest() != expected:
                raise RuntimeError(f"{member} in {archive_path.name} differs from its pin")
            path = destination / name.rsplit("/", 1)[-1]
            path.write_bytes(data)
            path.chmod(0o755 if name.startswith("kernel/compa-kernel") else 0o644)
            taken.append((path, name))
    return taken


def sha256_file(path):
    result = hashlib.sha256()
    with Path(path).open("rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            result.update(block)
    return result.hexdigest()


def release_version(value):
    if not isinstance(value, str) or len(value) > 64 or not re.fullmatch(
        r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-[0-9A-Za-z.-]+)?", value
    ):
        raise ValueError("Version must be a plain semantic version without a v prefix")
    if "-" in value:
        for identifier in value.split("-", 1)[1].split("."):
            if not identifier or (identifier.isdigit() and len(identifier) > 1 and identifier.startswith("0")):
                raise ValueError("Invalid prerelease identifier")
    return value


def safe_member(name):
    if not isinstance(name, str) or not re.fullmatch(r"[A-Za-z0-9._/-]+", name):
        raise ValueError("Archive paths must use portable ASCII names")
    path = PurePosixPath(name)
    if path.is_absolute() or str(path) != name or not path.parts:
        raise ValueError("Archive path is not canonical and relative")
    reserved = {"con", "prn", "aux", "nul"} | {f"{prefix}{i}" for prefix in ("com", "lpt") for i in range(1, 10)}
    for part in path.parts:
        if part in (".", "..") or part.endswith(".") or part.split(".", 1)[0].casefold() in reserved:
            raise ValueError("Unsafe portable archive path")
    return name


def archive_name(product, version, target):
    release_version(version)
    if product not in PRODUCTS or target not in TARGETS:
        raise ValueError("Unsupported release product or target")
    suffix = ".zip" if target.startswith("windows/") else ".tar.gz"
    return f"facet-{product}_{version}_{target.replace('/', '_')}{suffix}"


def validate_member_set(names):
    names = list(names)
    folded = {safe_member(name).casefold() for name in names}
    if len(folded) != len(names):
        raise ValueError("Duplicate or case-colliding archive members")
    for name in names:
        for parent in PurePosixPath(name).parents:
            if str(parent) != "." and str(parent).casefold() in folded:
                raise ValueError("An archive file conflicts with a parent directory")


def release_tsv(version, commit, entries):
    release_version(version)
    if not COMMIT.fullmatch(commit):
        raise ValueError("Invalid release source commit")
    lines = [f"format\t{MANIFEST_FORMAT}", f"version\t{version}", f"commit\t{commit}"]
    for product, target, archive, files in entries:
        lines.append("\t".join(("archive", product, target, archive)))
        for name, digest in sorted(files.items()):
            lines.append("\t".join(("file", product, target, name, digest)))
    text = "\n".join(lines) + "\n"
    parse_release_tsv(text)
    return text


def parse_release_tsv(text):
    result = {"archives": {}, "files": {}}
    seen_archives = set()
    folded_files = {}
    for line in text.splitlines():
        parts = line.split("\t")
        if len(parts) == 2 and parts[0] in ("format", "version", "commit"):
            key, value = parts
            if key in result:
                raise ValueError("Duplicate manifest metadata")
            result[key] = value
        elif len(parts) == 4 and parts[0] == "archive":
            _, product, target, name = parts
            key = (product, target)
            if key in result["archives"] or name.casefold() in seen_archives:
                raise ValueError("Duplicate release archive")
            safe_member(name)
            if PurePosixPath(name).name != name:
                raise ValueError("Release archive must be a filename")
            result["archives"][key] = name
            result["files"][key] = {}
            folded_files[key] = set()
            seen_archives.add(name.casefold())
        elif len(parts) == 5 and parts[0] == "file":
            _, product, target, name, digest = parts
            key = (product, target)
            safe_member(name)
            if key not in result["archives"] or name.casefold() in folded_files[key] or not HASH.fullmatch(digest):
                raise ValueError("Unknown archive, duplicate member or invalid digest")
            result["files"][key][name] = digest
            folded_files[key].add(name.casefold())
        else:
            raise ValueError("Invalid release manifest record")
    if result.get("format") != MANIFEST_FORMAT or not COMMIT.fullmatch(result.get("commit", "")):
        raise ValueError("Invalid manifest format or source commit")
    release_version(result.get("version"))
    if not result["archives"]:
        raise ValueError("No release archives")
    installed = {}
    for key, name in result["archives"].items():
        if name != archive_name(key[0], result["version"], key[1]) or not result["files"][key]:
            raise ValueError("Archive identity or file inventory is invalid")
        expected = core_members(key[1]) if key[0] == "core" else app_members(key[1])
        if sorted(result["files"][key]) != sorted(expected):
            raise ValueError(f"{name} does not hold exactly the files of its product")
        validate_member_set(result["files"][key])
        # Both products install into one folder, so no file may be in both.
        for member in result["files"][key]:
            owner = installed.setdefault((key[1], member.casefold()), key[0])
            if owner != key[0]:
                raise ValueError(f"{member} is in more than one product for {key[1]}")
    return result


def git_blob(root, revision, source):
    root = Path(root).absolute()
    relative = Path(source).absolute().relative_to(root).as_posix()
    safe_member(relative)
    entry = subprocess.check_output(["git", "-C", str(root), "ls-tree", revision, "--", relative]).rstrip(b"\n")
    if b"\t" not in entry:
        raise ValueError("Source file is absent from the claimed commit: " + relative)
    header, recorded = entry.split(b"\t", 1)
    mode, kind, oid = header.decode("ascii").split()
    if recorded.decode("utf-8") != relative or kind != "blob" or mode not in ("100644", "100755"):
        raise ValueError("Release source must be a regular tracked blob: " + relative)
    return subprocess.check_output(["git", "-C", str(root), "cat-file", "blob", oid]), mode == "100755"


def git_blob_bytes(root, revision, source):
    return git_blob(root, revision, source)[0]


def binary_modules(binary, env):
    """(module path, version) for each module a Go binary records in its build information."""
    env = {key: value for key, value in env.items() if key != "GOFLAGS"}
    info = subprocess.check_output(["go", "version", "-m", str(binary)], env=env, text=True)
    deps = []
    for line in info.splitlines()[1:]:
        fields = line.strip().split("\t")
        if fields[0] == "dep" and len(fields) >= 3:
            deps.append((fields[1], fields[2]))
        elif fields[0] == "=>" and len(fields) >= 3 and deps:
            deps[-1] = (fields[1], fields[2])
    if not deps:
        raise RuntimeError(f"{Path(binary).name} records no compiled modules")
    return sorted(set(deps))
