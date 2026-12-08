"""Writes overlay.json, which compiles the *_test.go files of this directory
into package mcl of the evaluated clone without touching the clone on disk.

Usage:
    python make_overlay.py
    cd ../../upstream/minecraft-lib-golang
    go test -overlay ../../verify/_whitebox/overlay.json -run TestVerify -v ./mcl
"""
import json
import os

here = os.path.dirname(os.path.abspath(__file__))
package = os.path.normpath(os.path.join(here, "..", "..", "upstream", "minecraft-lib-golang", "mcl"))
replace = {
    os.path.join(package, name): os.path.join(here, name)
    for name in sorted(os.listdir(here))
    if name.endswith("_test.go")
}
with open(os.path.join(here, "overlay.json"), "w", encoding="utf-8") as f:
    json.dump({"Replace": replace}, f, indent=2)
print(json.dumps(replace, indent=2))
