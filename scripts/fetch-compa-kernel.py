#!/usr/bin/env python3
"""Fetch the pinned compa-kernel for a source (dev) build of the Facet App.

The App needs kernel/compa-kernel beside bin/facet-app, but this repo does
not build Compa: releases ship the kernel unchanged from Compa's own
release, pinned by SHA-256 in release_contract.py. This script is the
documented source-build path for that file (issue #96): it downloads the
pinned Compa archive for this machine (or --target), verifies every file
against its pin, and lays it out as an installed runtime expects:

    <out>/kernel/compa-kernel[.exe]
    <out>/kernel/LICENSE
    <out>/kernel/NOTICE

Usage:
    python3 scripts/fetch-compa-kernel.py [--out build/dev] [--target linux/amd64]

Re-running is a no-op when the kernel already present matches its pin.
"""
import argparse
import platform
import shutil
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import release_contract as rc  # noqa: E402


def host_target(system=None, machine=None):
    """The release target for this machine, or None when unsupported."""
    system = (system or platform.system()).lower()
    machine = (machine or platform.machine()).lower()
    os_name = {"linux": "linux", "darwin": "darwin", "windows": "windows"}.get(system)
    arch = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(machine)
    if os_name is None or arch is None:
        return None
    target = f"{os_name}/{arch}"
    return target if target in rc.TARGETS else None


def kernel_pin(target):
    """(installed relative path, pinned SHA-256) of the kernel for target."""
    _member, name, digest = rc.compa_members(target)[0]
    return name, digest


def already_fetched(out, target):
    name, digest = kernel_pin(target)
    path = Path(out) / name
    return path.is_file() and rc.sha256_file(path) == digest


def place(taken, out):
    """Copy take_compa's [(path, archive name)] into out at their archive names."""
    placed = []
    for path, name in taken:
        destination = Path(out) / name
        destination.parent.mkdir(parents=True, exist_ok=True)
        if Path(path).resolve() != destination.resolve():
            shutil.copyfile(path, destination)
        destination.chmod(0o755 if name.startswith("kernel/compa-kernel") else 0o644)
        placed.append(destination)
    return placed


def fetch(out, target, downloads=None):
    """Fetch (unless already pinned-present) and place the kernel under out."""
    out = Path(out)
    if already_fetched(out, target):
        name, _digest = kernel_pin(target)
        return [out / name]
    downloads = Path(downloads) if downloads else out / ".compa-downloads"
    downloads.mkdir(parents=True, exist_ok=True)
    taken = rc.take_compa(target, downloads, downloads / "extracted")
    placed = place(taken, out)
    if not already_fetched(out, target):
        raise RuntimeError("fetched compa-kernel does not match its pin after placement")
    return placed


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--out", default="build/dev",
                        help="runtime folder to lay kernel/ into (default: build/dev)")
    parser.add_argument("--target", default=None, choices=rc.TARGETS,
                        help="release target (default: this machine)")
    parser.add_argument("--downloads", default=None,
                        help="cache folder for the pinned Compa archive")
    args = parser.parse_args(argv)
    target = args.target or host_target()
    if target is None:
        print(f"fetch-compa-kernel: no pinned compa-kernel for "
              f"{platform.system()}/{platform.machine()}; pass --target or set "
              f"FACET_APP_KERNEL to a compa-kernel you built", file=sys.stderr)
        return 1
    try:
        placed = fetch(args.out, target, args.downloads)
    except Exception as error:  # network, pin mismatch, unwritable out
        print(f"fetch-compa-kernel: {error}", file=sys.stderr)
        return 1
    for path in placed:
        print(f"fetch-compa-kernel: {path} (Compa {rc.COMPA_VERSION}, {target}, pin verified)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
