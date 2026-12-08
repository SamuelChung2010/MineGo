"""Differential installation check.

Runs install_minecraft_version of the Python reference (JakobDev 8.0) on a
directory the Go port has already installed. The Python library skips every
file that exists with the right SHA-1, so every file it still downloads is a
file the Go port left missing or wrong (except the Mojang Java runtime, which
the Go port intentionally replaces with Temurin).

Usage:
    PYTHONPATH=<clone of minecraft-launcher-lib> python install_parity.py <minecraft dir> <version>
"""
import collections
import os
import sys
import time

import minecraft_launcher_lib as mll
from minecraft_launcher_lib import install, runtime

downloads = []
_original = install.download_file


def recording_download_file(url, path, *args, **kwargs):
    result = _original(url, path, *args, **kwargs)
    if result:
        downloads.append((url, str(path)))
    return result


install.download_file = recording_download_file
runtime.download_file = recording_download_file


def main(minecraft_directory, version):
    start = time.time()
    mll.install.install_minecraft_version(version, minecraft_directory, callback={})
    elapsed = time.time() - start
    by_kind = collections.Counter()
    non_runtime = []
    for url, path in downloads:
        rel = os.path.relpath(path, minecraft_directory)
        kind = rel.split(os.sep)[0]
        by_kind[kind] += 1
        if kind != "runtime":
            non_runtime.append(rel)
    print(f"== Python install_minecraft_version({version}) on the Go installation: {elapsed:.1f}s")
    print(f"   files the Python library downloaded again: {sum(by_kind.values())} by top-level directory: {dict(by_kind)}")
    for rel in non_runtime[:40]:
        print(f"     re-downloaded (not runtime): {rel}")
    if not non_runtime:
        print("   RESULT: apart from the Mojang Java runtime, the Go installation was complete and checksum-correct")


if __name__ == "__main__":
    main(*sys.argv[1:3])
