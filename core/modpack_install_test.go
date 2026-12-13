package core

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/modpack"
)

func sha512Hex(data []byte) string {
	sum := sha512.Sum512(data)
	return hex.EncodeToString(sum[:])
}

func mrpack(t *testing.T, name, game string, deps map[string]string, files []any, extra map[string]string) []byte {
	t.Helper()
	d := map[string]string{"minecraft": game}
	for k, v := range deps {
		d[k] = v
	}
	data, err := json.Marshal(map[string]any{"formatVersion": 1, "game": "minecraft", "versionId": "1", "name": name, "dependencies": d, "files": files})
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{"modrinth.index.json": string(data)}
	for k, v := range extra {
		entries[k] = v
	}
	return zipBytes(t, entries)
}

func mrEntry(path, rawURL string, data []byte, client string) map[string]any {
	return map[string]any{"path": path, "hashes": map[string]string{"sha1": sha1Hex(data), "sha512": sha512Hex(data)},
		"env": map[string]string{"client": client, "server": "required"}, "downloads": []string{rawURL}, "fileSize": len(data)}
}

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(name, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return name
}

func waitTask(t *testing.T, e *e2e, s *service, req ModpackRequest) error {
	t.Helper()
	id := s.InstallModpack(req)
	if s != e.s { // e records only the events of its own service.
		return s.tasks.Wait(t.Context(), id)
	}
	evs := e.rec.waitEnd(t, id)
	err := s.tasks.Wait(t.Context(), id)
	if err == nil {
		checkFileCounts(t, evs)
	}
	return err
}

// checkFileCounts checks the file counters of a finished top-level task
// that runs several download batches (issue #82): no event shows more
// files done than planned, and every planned file is done at the end.
func checkFileCounts(t *testing.T, evs []event.Event) {
	t.Helper()
	var last event.Progress
	for _, ev := range evs {
		if ev.ParentID != "" || ev.Kind == event.TaskLog {
			continue
		}
		if p := ev.Progress; p.Items > p.ItemsTotal {
			t.Errorf("%s at stage %s: %d of %d files done", ev.Kind, ev.Stage, p.Items, p.ItemsTotal)
		}
		last = ev.Progress
	}
	if last.Items != last.ItemsTotal || last.ItemsTotal == 0 {
		t.Errorf("finished with %d of %d files done", last.Items, last.ItemsTotal)
	}
}

// TestIntegrationInstallModpack installs a Fabric .mrpack from a local file
// against the fake world: client-only filtering, downloads under the pack's
// own ASCII version ID, overrides with client-overrides winning, an isolated
// instance keeping the pack's name. A pack with a wrong hash fails without
// an instance.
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
	const modURL = "https://cdn.modrinth.com/data/abc/versions/1/mod.jar"
	e.w.write(t, "cdn.modrinth.com", "/data/abc/versions/1/mod.jar", mod)
	pack := filepath.Join(t.TempDir(), "pack.mrpack")
	build := func(modHash []byte) []byte {
		entry := mrEntry("mods/mod.jar", modURL, modHash, "required")
		entry["fileSize"] = len(mod)
		return mrpack(t, "测试 整合包", game, map[string]string{"fabric-loader": loaderVersion}, []any{
			entry,
			mrEntry("mods/server-only.jar", "https://cdn.modrinth.com/data/abc/versions/1/server-only.jar", []byte("x"), "unsupported"),
		}, map[string]string{
			"overrides/config/a.txt":        "common",
			"overrides/options.txt":         "lang:zh_cn",
			"client-overrides/config/a.txt": "client",
		})
	}

	// A wrong hash fails the install and saves no instance.
	writeFile(t, pack, build([]byte("other content")))
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err == nil {
		t.Fatal("install with a wrong hash succeeded")
	}
	if list, _ := e.s.Instances(t.Context()); len(list) != 0 {
		t.Fatalf("failed install saved instances %v", list)
	}

	// Fixed, it is a different file: it takes the next ID.
	writeFile(t, pack, build(mod))
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err != nil {
		t.Fatal(err)
	}
	const id = "modpack-2"
	dir := filepath.Join(e.root, "versions", id)
	for name, want := range map[string]string{"mods/mod.jar": string(mod), "config/a.txt": "client", "options.txt": "lang:zh_cn"} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"mods/server-only.jar", ".incomplete", modpackMarker} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v, want it absent", name, err)
		}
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

	// The same file again is a new instance, under the name asked for.
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack, InstanceName: "第二个"}); err != nil {
		t.Fatal(err)
	}
	if in, err := e.s.instances.Get(t.Context(), "modpack-3"); err != nil || in.Name != "第二个" {
		t.Fatalf("second instance %+v: %v", in, err)
	}
}

// A pack that failed resumes in its directory when the same file is
// installed again, even after the loader install finished but before the
// instance was saved.
func TestInstallModpackResume(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	res := []byte("late resource pack")
	pack := writeFile(t, filepath.Join(t.TempDir(), "v.mrpack"), mrpack(t, "Vanilla Pack", game, nil,
		[]any{mrEntry("resourcepacks/r.zip", "https://cdn.modrinth.com/data/r/r.zip", res, "required")}, nil))
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err == nil {
		t.Fatal("install with a missing file succeeded")
	}
	e.w.write(t, "cdn.modrinth.com", "/data/r/r.zip", res)
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err != nil {
		t.Fatal(err)
	}
	in, err := e.s.instances.Get(t.Context(), "Vanilla-Pack")
	if err != nil || in.VersionID != "Vanilla-Pack" || in.Name != "Vanilla Pack" {
		t.Fatalf("resumed instance %+v, %v", in, err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "versions", "Vanilla-Pack", "resourcepacks", "r.zip")); err != nil {
		t.Fatal(err)
	}

	// Lose the instance record after the version completed: the marker
	// still names the file, so the install resumes there.
	if err := e.s.instances.Delete(t.Context(), "Vanilla-Pack"); err != nil {
		t.Fatal(err)
	}
	digest := sha1Hex(mustRead(t, pack))
	writeFile(t, filepath.Join(e.root, "versions", "Vanilla-Pack", modpackMarker), []byte(digest))
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.instances.Get(t.Context(), "Vanilla-Pack"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "versions", "Vanilla-Pack-2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resume took a new directory: %v", err)
	}
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The pack's files and overrides may not replace the installer's markers,
// and a link at versions/<ID> stops the install before anything is written
// through it.
func TestInstallModpackUnsafe(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	pack := writeFile(t, filepath.Join(t.TempDir(), "m.mrpack"), mrpack(t, "Marker", game, nil, nil,
		map[string]string{"overrides/.minego-modpack": "x"}))
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err == nil || !strings.Contains(err.Error(), "installer's own file") {
		t.Fatalf("override of the marker: %v", err)
	}

	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(e.root, "versions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.root, "versions", "Linked")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	pack = writeFile(t, filepath.Join(t.TempDir(), "l.mrpack"), mrpack(t, "Linked", game, nil, nil,
		map[string]string{"overrides/a.txt": "x"}))
	if err := waitTask(t, e, e.s, ModpackRequest{Path: pack}); err == nil {
		t.Fatal("installed through a linked version directory")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote outside the game root: %v", entries)
	}
}

// cfForgeTransport answers MCIM's CurseForge API and Forge's installer, and
// sends everything else to the fake world.
type cfForgeTransport struct {
	next      http.RoundTripper
	installer []byte
	mod       []byte
	mu        sync.Mutex
	posts     []string
}

func (c *cfForgeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	switch {
	case req.Method == http.MethodPost && req.URL.Host == "mod.mcimirror.top":
		c.mu.Lock()
		c.posts = append(c.posts, req.URL.Path)
		c.mu.Unlock()
		switch req.URL.Path {
		case "/curseforge/v1/mods/files":
			body = []byte(fmt.Sprintf(`{"data":[{"id":4567890,"modId":238222,"fileName":"jei.jar","fileLength":%d,"downloadUrl":"https://edge.forgecdn.net/files/4567/890/jei.jar","hashes":[{"value":"%s","algo":1}]}]}`, len(c.mod), sha1Hex(c.mod)))
		case "/curseforge/v1/mods":
			body = []byte(`{"data":[{"id":238222,"classId":6}]}`)
		default:
			return nil, fmt.Errorf("unexpected POST %s", req.URL)
		}
	case strings.HasSuffix(req.URL.Path, "-installer.jar.sha1"):
		body = []byte(fmt.Sprintf("%x", sha1.Sum(c.installer)))
	case strings.HasSuffix(req.URL.Path, "-installer.jar"):
		body = c.installer
	default:
		return c.next.RoundTrip(req)
	}
	res := &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: int64(len(body)), Body: http.NoBody, Request: req}
	if req.Method != http.MethodHead {
		res.Body = io.NopCloser(bytes.NewReader(body))
	}
	return res, nil
}

// TestIntegrationInstallCurseForgeForge installs a CurseForge pack with a
// Forge loader and a name loaders would refuse as a version ID: files come
// from MCIM's API, Forge installs under the pack's ASCII ID.
func TestIntegrationInstallCurseForgeForge(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	mod := []byte("jei jar")
	e.w.write(t, "edge.forgecdn.net", "/files/4567/890/jei.jar", mod)
	tr := &cfForgeTransport{next: e.w.client.Transport, mod: mod, installer: zipBytes(t, map[string]string{
		"install_profile.json": `{}`, "version.json": `{"mainClass":"test.Loader"}`,
	})}
	deps := e.deps
	deps.HTTP = &http.Client{Transport: tr}
	s, err := newService(deps)
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifestType":"minecraftModpack","manifestVersion":1,"name":"Sky Factory 测试","version":"1","overrides":"overrides",
		"minecraft":{"version":%q,"modLoaders":[{"id":"forge-1.0.0","primary":true}]},
		"files":[{"projectID":238222,"fileID":4567890,"required":true}]}`, game)
	pack := writeFile(t, filepath.Join(t.TempDir(), "cf.zip"), zipBytes(t, map[string]string{"manifest.json": manifest, "overrides/config/jei.toml": "x"}))
	if err := waitTask(t, e, s, ModpackRequest{Path: pack}); err != nil {
		t.Fatal(err)
	}
	const id = "Sky-Factory"
	dir := filepath.Join(e.root, "versions", id)
	if got, err := os.ReadFile(filepath.Join(dir, "mods", "jei.jar")); err != nil || !bytes.Equal(got, mod) {
		t.Fatalf("mod %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config", "jei.toml")); err != nil {
		t.Fatal(err)
	}
	var v struct{ ID, InheritsFrom, MainClass string }
	readJSON(t, filepath.Join(dir, id+".json"), &v)
	if v.ID != id || v.InheritsFrom != game || v.MainClass != "test.Loader" {
		t.Fatalf("version JSON %+v", v)
	}
	if in, err := s.instances.Get(t.Context(), id); err != nil || in.Name != "Sky Factory 测试" || !in.Isolated {
		t.Fatalf("instance %+v %v", in, err)
	}
	if strings.Join(tr.posts, ",") != "/curseforge/v1/mods/files,/curseforge/v1/mods" {
		t.Fatalf("MCIM requests %v", tr.posts)
	}
}

// TestIntegrationInstallModpackFromSource downloads a Modrinth pack by
// project and file ID through MCIM, then installs it.
func TestIntegrationInstallModpackFromSource(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	data := mrpack(t, "Online", game, nil, nil, map[string]string{"overrides/options.txt": "x"})
	e.w.write(t, "cdn.modrinth.com", "/data/PACK0001/versions/VER00001/online.mrpack", data)
	versions, err := json.Marshal([]any{map[string]any{
		"id": "VER00001", "project_id": "PACK0001", "name": "Online 1", "version_number": "1", "game_versions": []string{game},
		"version_type": "release", "loaders": []string{"minecraft"}, "date_published": "2026-12-01T00:00:00Z",
		"files": []any{map[string]any{"hashes": map[string]string{"sha1": sha1Hex(data), "sha512": sha512Hex(data)},
			"url": "https://cdn.modrinth.com/data/PACK0001/versions/VER00001/online.mrpack", "filename": "online.mrpack", "primary": true, "size": len(data)}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	api, _ := url.Parse(content.ModrinthMCIMAPI + "/project/PACK0001/version")
	e.w.write(t, api.Host, api.Path, versions)
	if err := waitTask(t, e, e.s, ModpackRequest{Source: content.Modrinth, ProjectID: "PACK0001", FileID: "VER00001"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "versions", "Online", "options.txt")); err != nil {
		t.Fatal(err)
	}
	if in, err := e.s.instances.Get(t.Context(), "Online"); err != nil || in.Name != "Online" {
		t.Fatalf("instance %+v %v", in, err)
	}
	if err := waitTask(t, e, e.s, ModpackRequest{Source: content.Modrinth, ProjectID: "PACK0001", FileID: "missing"}); err == nil {
		t.Fatal("installed a file the project does not have")
	}
}

// One install at a time holds a pack's directory, whichever Core service
// asks and however the name is spelled; a marker that is a link is refused.
func TestReserveModpackExclusive(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	pack := &modpack.Pack{Name: "Sky", GameVersion: e.w.release.ID}
	const digest = "0123456789abcdef0123456789abcdef01234567"
	id, dir, release, err := e.s.reserveModpack(t.Context(), e.root, "Sky", pack, digest)
	if err != nil || id != "Sky" {
		t.Fatalf("reserve = %q, %v", id, err)
	}
	other, err := newService(e.deps)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*service{e.s, other} {
		if _, _, _, err := s.reserveModpack(t.Context(), e.root, "Sky", pack, digest); err == nil || !strings.Contains(err.Error(), "already being installed") {
			t.Fatalf("second reservation: %v", err)
		}
	}
	// "sky" is the same directory where names ignore case, else another.
	if id2, dir2, release2, err := e.s.reserveModpack(t.Context(), e.root, "sky", pack, digest); err == nil {
		if a, b := statOf(t, dir), statOf(t, dir2); os.SameFile(a, b) {
			t.Fatalf("%q and %q share a directory", id, id2)
		}
		release2()
	} else if !strings.Contains(err.Error(), "already being installed") {
		t.Fatal(err)
	}
	release()
	if _, _, release, err := other.reserveModpack(t.Context(), e.root, "Sky", pack, digest); err != nil {
		t.Fatalf("resume after release: %v", err)
	} else {
		release()
	}

	linked := filepath.Join(e.root, "versions", "Linked")
	if err := os.MkdirAll(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := writeFile(t, filepath.Join(t.TempDir(), "secret"), []byte(digest))
	if err := os.Symlink(secret, filepath.Join(linked, modpackMarker)); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if _, _, _, err := e.s.reserveModpack(t.Context(), e.root, "Linked", pack, digest); !errors.Is(err, modpack.ErrUnsafePath) {
		t.Fatalf("linked marker: %v", err)
	}
}

func statOf(t *testing.T, name string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// Names taken by something else are skipped without touching it, and a
// directory another install is still setting up is not skipped past.
func TestReserveModpackSkipsOthers(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	pack := &modpack.Pack{Name: "Sky", GameVersion: e.w.release.ID}
	const digest = "0123456789abcdef0123456789abcdef01234567"
	versions := filepath.Join(e.root, "versions")
	if err := os.MkdirAll(filepath.Join(versions, "Sky"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(versions, "Sky", "Sky.json"), []byte(`{"id":"Sky"}`))
	writeFile(t, filepath.Join(versions, "Sky-2"), []byte("a file"))
	id, _, release, err := e.s.reserveModpack(t.Context(), e.root, "Sky", pack, digest)
	if err != nil || id != "Sky-3" {
		t.Fatalf("reserve = %q, %v", id, err)
	}
	release()
	if entries, _ := os.ReadDir(filepath.Join(versions, "Sky")); len(entries) != 1 {
		t.Fatalf("an existing version was changed: %v", entries)
	}

	// Another install has created and locked "Busy" but written nothing yet.
	busy := filepath.Join(versions, "Busy")
	if err := os.Mkdir(busy, 0o755); err != nil {
		t.Fatal(err)
	}
	held, ok, err := modpack.LockDir(busy)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if id, _, _, err := e.s.reserveModpack(t.Context(), e.root, "Busy", pack, digest); err == nil || !strings.Contains(err.Error(), "being set up") {
		t.Fatalf("reserve while another sets up = %q, %v", id, err)
	}
	held()
	if id, _, release, err := e.s.reserveModpack(t.Context(), e.root, "Busy", pack, digest); err != nil || id != "Busy" {
		t.Fatalf("reserve after = %q, %v", id, err)
	} else {
		release()
	}
}
