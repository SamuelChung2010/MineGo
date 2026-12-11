package core

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/modloader"
)

// TestIntegrationInstallModpack installs a Fabric .mrpack from a local file
// against the fake world: client-only filtering, downloads under the pack's
// own version, overrides with client-overrides winning, an isolated
// instance named after the pack; then a pack with a wrong hash fails without
// an instance and resumes in the same directory once fixed.
func TestIntegrationInstallModpack(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	const loaderVersion = "0.10.1"
	lib := e.w.add(t, "libraries/test/loader/1/loader-1.jar", "https://maven.fabricmc.net/test/loader/1/loader-1.jar", zipBytes(t, map[string]string{"test/Loader.class": "fake"}))
	profile, err := json.Marshal(map[string]any{
		"id": "fabric-loader-" + loaderVersion + "-" + game, "inheritsFrom": game, "mainClass": "test.Loader",
		"libraries": []any{map[string]any{"name": "test:loader:1", "url": "https://maven.fabricmc.net/", "size": lib.Size, "sha1": lib.SHA1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	profileURL, _ := url.Parse("https://meta.fabricmc.net/v2/versions/loader/" + game + "/" + loaderVersion + "/profile/json")
	e.w.write(t, profileURL.Host, profileURL.Path, profile)

	mod := []byte("fake mod jar")
	e.w.write(t, "cdn.modrinth.com", "/data/abc/versions/1/mod.jar", mod)
	sum := sha512.Sum512(mod)
	index := func(sha512 string) string {
		data, _ := json.Marshal(map[string]any{
			"formatVersion": 1, "game": "minecraft", "versionId": "1.0", "name": "测试 整合包",
			"dependencies": map[string]string{"minecraft": game, "fabric-loader": loaderVersion},
			"files": []any{
				map[string]any{"path": "mods/mod.jar", "hashes": map[string]string{"sha1": sha1Hex(mod), "sha512": sha512},
					"env": map[string]string{"client": "required", "server": "required"}, "downloads": []string{"https://cdn.modrinth.com/data/abc/versions/1/mod.jar"}, "fileSize": len(mod)},
				map[string]any{"path": "mods/server-only.jar", "hashes": map[string]string{"sha1": sha1Hex([]byte("x"))},
					"env": map[string]string{"client": "unsupported", "server": "required"}, "downloads": []string{"https://cdn.modrinth.com/data/abc/versions/1/server-only.jar"}, "fileSize": 1},
			},
		})
		return string(data)
	}
	pack := filepath.Join(t.TempDir(), "pack.mrpack")
	write := func(sha512 string) {
		if err := os.WriteFile(pack, zipBytes(t, map[string]string{
			"modrinth.index.json":           index(sha512),
			"overrides/config/a.txt":        "common",
			"overrides/options.txt":         "lang:zh_cn",
			"client-overrides/config/a.txt": "client",
		}), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A wrong SHA-512 fails the install and saves no instance.
	write(hex.EncodeToString(make([]byte, 64)))
	if err := e.s.tasks.Wait(t.Context(), e.s.InstallModpack(ModpackRequest{Path: pack})); err == nil {
		t.Fatal("install with a wrong hash succeeded")
	}
	if list, _ := e.s.Instances(t.Context()); len(list) != 0 {
		t.Fatalf("failed install saved instances %v", list)
	}
	dir := filepath.Join(e.root, "versions", "测试 整合包")
	if _, err := os.Stat(filepath.Join(dir, ".incomplete")); err != nil {
		t.Fatalf("failed install left no incomplete marker: %v", err)
	}

	// A different file under the same name takes a new directory; the
	// same file resumes. Fix the hash: now it is a different file.
	write(hex.EncodeToString(sum[:]))
	if err := e.s.tasks.Wait(t.Context(), e.s.InstallModpack(ModpackRequest{Path: pack})); err != nil {
		t.Fatal(err)
	}
	id := "测试 整合包-2"
	dir = filepath.Join(e.root, "versions", id)
	for name, want := range map[string]string{"mods/mod.jar": string(mod), "config/a.txt": "client", "options.txt": "lang:zh_cn"} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "mods", "server-only.jar")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("server-only file installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".incomplete")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("incomplete marker left: %v", err)
	}
	var v struct{ ID, InheritsFrom string }
	readJSON(t, filepath.Join(dir, id+".json"), &v)
	if v.ID != id || v.InheritsFrom != game {
		t.Errorf("version JSON %+v", v)
	}
	in, err := e.s.instances.Get(t.Context(), id)
	if err != nil || !in.Isolated || in.VersionID != id || in.Name != "测试 整合包" {
		t.Fatalf("instance %+v, %v", in, err)
	}
	if loaderID := modloader.VersionID(game, modloader.Version{Loader: modloader.Fabric, Version: loaderVersion}); loaderID == id {
		t.Fatal("pack took the loader's version ID")
	}

	// Installing the same file again resumes nothing (it finished): a new
	// instance with a new name.
	if err := e.s.tasks.Wait(t.Context(), e.s.InstallModpack(ModpackRequest{Path: pack, InstanceName: "第二个"})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.instances.Get(t.Context(), "第二个"); err != nil {
		t.Fatalf("second instance: %v", err)
	}
}

// TestInstallModpackResume: a pack that failed resumes in its directory when
// the same file is installed again.
func TestInstallModpackResume(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	mod := []byte("late mod")
	sum := sha512.Sum512(mod)
	data, _ := json.Marshal(map[string]any{
		"formatVersion": 1, "game": "minecraft", "versionId": "1", "name": "Vanilla Pack",
		"dependencies": map[string]string{"minecraft": game},
		"files": []any{map[string]any{"path": "resourcepacks/r.zip", "hashes": map[string]string{"sha512": hex.EncodeToString(sum[:])},
			"downloads": []string{"https://cdn.modrinth.com/data/r/r.zip"}, "fileSize": len(mod)}},
	})
	pack := filepath.Join(t.TempDir(), "v.mrpack")
	if err := os.WriteFile(pack, zipBytes(t, map[string]string{"modrinth.index.json": string(data)}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.s.tasks.Wait(t.Context(), e.s.InstallModpack(ModpackRequest{Path: pack})); err == nil {
		t.Fatal("install with a missing file succeeded")
	}
	e.w.write(t, "cdn.modrinth.com", "/data/r/r.zip", mod)
	if err := e.s.tasks.Wait(t.Context(), e.s.InstallModpack(ModpackRequest{Path: pack})); err != nil {
		t.Fatal(err)
	}
	in, err := e.s.instances.Get(t.Context(), "Vanilla Pack")
	if err != nil || in.VersionID != "Vanilla Pack" {
		t.Fatalf("resumed instance %+v, %v", in, err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "versions", "Vanilla Pack", "resourcepacks", "r.zip")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "versions", "Vanilla Pack-2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resume took a new directory: %v", err)
	}
}
