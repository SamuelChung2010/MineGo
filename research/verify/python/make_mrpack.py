"""Builds two small .mrpack files for the modpack tests.

good.mrpack   Fabric modpack for one Minecraft version. Its files are real
              downloads from the Modrinth CDN, looked up via the public
              Modrinth API (read only, no account): one required mod, one
              optional mod, plus overrides and client-overrides.
evil.mrpack   A modpack whose file list and overrides try to escape the
              target directory ("../"), to check the path guard.

Standard library only. Usage:
    python -I make_mrpack.py <out dir> <minecraft version> <fabric loader version>
"""
import io
import json
import sys
import urllib.parse
import urllib.request
import zipfile

UA = {"User-Agent": "minego-verify/0.1 (launcher library evaluation)"}


def api(path, **params):
    query = "&".join(f"{k}={urllib.parse.quote(json.dumps(v))}" for k, v in params.items())
    url = f"https://api.modrinth.com/v2/{path}" + (f"?{query}" if query else "")
    with urllib.request.urlopen(urllib.request.Request(url, headers=UA), timeout=60) as r:
        return json.load(r)


def primary_file(project, mc, loader):
    versions = api(f"project/{project}/version", game_versions=[mc], loaders=[loader])
    if not versions:
        return None
    v = versions[0]
    f = next((f for f in v["files"] if f.get("primary")), v["files"][0])
    return {"project": project, "version": v["version_number"], "filename": f["filename"], "url": f["url"],
            "sha1": f["hashes"]["sha1"], "sha512": f["hashes"]["sha512"], "size": f["size"]}


def write_pack(path, index, extra):
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("modrinth.index.json", json.dumps(index, indent=2))
        for name, data in extra.items():
            z.writestr(name, data)


def main(out_dir, mc, loader_version):
    required = primary_file("fabric-api", mc, "fabric")
    optional = primary_file("modmenu", mc, "fabric") or primary_file("lithium", mc, "fabric")
    if required is None:
        sys.exit(f"fabric-api has no build for {mc}")
    files = [{
        "path": f"mods/{required['filename']}",
        "hashes": {"sha1": required["sha1"], "sha512": required["sha512"]},
        "env": {"client": "required", "server": "required"},
        "downloads": [required["url"]],
        "fileSize": required["size"],
    }]
    if optional:
        files.append({
            "path": f"mods/{optional['filename']}",
            "hashes": {"sha1": optional["sha1"], "sha512": optional["sha512"]},
            "env": {"client": "optional", "server": "optional"},
            "downloads": [optional["url"]],
            "fileSize": optional["size"],
        })
    index = {
        "formatVersion": 1, "game": "minecraft", "versionId": "0.1.0", "name": "MineGo Verify Pack",
        "summary": "Evaluation modpack", "files": files,
        "dependencies": {"minecraft": mc, "fabric-loader": loader_version},
    }
    write_pack(f"{out_dir}/good.mrpack", index, {
        "overrides/config/minego-verify.txt": "from overrides\n",
        "client-overrides/config/minego-client.txt": "from client-overrides\n",
        "overrides/empty.txt": "",
    })
    print("good.mrpack:", json.dumps({"required": required, "optional": optional}, indent=2))

    evil_files = [{
        "path": "../escaped-by-files.txt",
        "hashes": {"sha1": required["sha1"], "sha512": required["sha512"]},
        "env": {"client": "required", "server": "required"},
        "downloads": [required["url"]], "fileSize": required["size"],
    }]
    write_pack(f"{out_dir}/evil-files.mrpack", dict(index, files=evil_files), {})
    write_pack(f"{out_dir}/evil-overrides.mrpack", dict(index, files=[]), {"overrides/../../escaped-by-overrides.txt": "x"})
    print("wrote evil-files.mrpack and evil-overrides.mrpack")


if __name__ == "__main__":
    main(*sys.argv[1:4])
