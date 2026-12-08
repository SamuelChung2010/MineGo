"""Compares the launch command of the Go port (written by
`mcverify command -json`) with the one the Python reference (JakobDev 8.0)
builds for the same installed version and the same options.

Usage:
    PYTHONPATH=<clone of minecraft-launcher-lib> python command_parity.py <minecraft dir> <version> <go command json>
"""
import difflib
import json
import os
import sys

import minecraft_launcher_lib as mll


def main(minecraft_directory, version, go_json):
    with open(go_json, encoding="utf-8") as f:
        go_cmd = json.load(f)
    options = {
        "username": "MineGoTest",
        "uuid": "a2e3c3c3-4a3b-4d2a-9e1b-2c3d4e5f6a7b",
        "token": "offline-token",
        "executablePath": go_cmd[0],
        "launcherName": "MineGoVerify",
        "launcherVersion": "0.1",
        "customResolution": True,
        "resolutionWidth": "854",
        "resolutionHeight": "480",
    }
    py_cmd = mll.command.get_minecraft_command(version, minecraft_directory, options)

    sep = ";" if os.name == "nt" else ":"

    def split(cmd):
        out, lists = [], []
        for i, part in enumerate(cmd):
            is_list = (i > 0 and cmd[i - 1] in ("-cp", "-p", "--module-path")) or (part.count(sep) > 3 and os.sep in part)
            if is_list:
                lists.append([os.path.normpath(e) for e in part.split(sep)])
                out.append(f"<path list #{len(lists)}>")
            else:
                out.append(part)
        return out, lists

    go_args, go_lists = split(go_cmd)
    py_args, py_lists = split(py_cmd)
    print(f"== {version}: go {len(go_cmd)} parts, python {len(py_cmd)} parts")
    if go_args == py_args:
        print("   arguments (path lists masked): identical")
    else:
        print("   arguments differ (- python, + go):")
        for line in difflib.unified_diff(py_args, go_args, lineterm="", n=1):
            if line.startswith(("---", "+++")):
                continue
            print("     " + line)
    for n, (g, p) in enumerate(zip(go_lists, py_lists), 1):
        if g == p:
            print(f"   path list #{n}: identical after normalizing separators ({len(g)} entries, same order)")
        else:
            print(f"   path list #{n}: go {len(g)} vs python {len(p)} entries")
            for e in [e for e in p if e not in g]:
                print("     only python: " + e)
            for e in [e for e in g if e not in p]:
                print("     only go:     " + e)
    if len(go_lists) != len(py_lists):
        print(f"   number of path lists differs: go {len(go_lists)} python {len(py_lists)}")


if __name__ == "__main__":
    main(*sys.argv[1:4])
