"""Collects facts from Mojang's live metadata that matter for ARM64 support and
for planning the installation tests: asset size, required Java, and which
native classifiers / architectures each version ships.

Standard library only. Usage: python -I version_facts.py [version ...]
"""
import json
import re
import sys
import urllib.request

MANIFEST = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
JVM_MANIFEST = "https://launchermeta.mojang.com/v1/products/java-runtime/2ec0cc96c44e5a76b9c8b7c39df7210883d12871/all.json"


def get(url):
    with urllib.request.urlopen(urllib.request.Request(url, headers={"User-Agent": "minego-verify"}), timeout=60) as r:
        return json.load(r)


def main(versions):
    manifest = get(MANIFEST)
    by_id = {v["id"]: v for v in manifest["versions"]}
    missing_java = sum(1 for v in manifest["versions"][:0])
    for vid in versions:
        data = get(by_id[vid]["url"])
        java = data.get("javaVersion", {})
        libs = data["libraries"]
        old_style = {}
        new_style = {}
        for lib in libs:
            name = lib["name"]
            if "natives" in lib:
                for os_name, classifier in lib["natives"].items():
                    old_style.setdefault(os_name, set()).add(classifier)
            m = re.search(r":(natives-[a-z0-9_-]+)$", name)
            if m:
                rules = lib.get("rules", [])
                arch = [r.get("os", {}).get("arch") for r in rules if r.get("os", {}).get("arch")]
                new_style.setdefault(m.group(1), set()).update(arch or ["(no arch rule)"])
        print(f"== {vid}: java={java.get('component')}/{java.get('majorVersion')} assets={data.get('assets')} "
              f"assetTotal={data.get('assetIndex', {}).get('totalSize', 0) / 2**20:.0f}MiB client={data['downloads']['client']['size'] / 2**20:.1f}MiB libs={len(libs)}")
        if old_style:
            print("   old-style natives map:", {k: sorted(v) for k, v in old_style.items()})
        if new_style:
            print("   new-style natives libraries:", {k: sorted(v) for k, v in sorted(new_style.items())})

    # How many manifest versions carry javaVersion at all (sampled: releases only)
    jvm = get(JVM_MANIFEST)
    print("== Mojang java-runtime manifest platforms and components")
    for platform, comps in sorted(jvm.items()):
        avail = {k: v[0]["version"]["name"] for k, v in comps.items() if v}
        empty = sorted(k for k, v in comps.items() if not v)
        print(f"   {platform:16s} available={avail}")
        if empty:
            print(f"   {'':16s} empty={empty}")


if __name__ == "__main__":
    main(sys.argv[1:] or ["26.3", "1.21.11", "1.21.1", "1.20.1", "1.19.4", "1.18.2", "1.16.5", "1.12.2", "1.8.9", "1.7.10", "1.6.4", "1.5.2"])
