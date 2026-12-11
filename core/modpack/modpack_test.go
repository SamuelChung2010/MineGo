package modpack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/modloader"
)

var (
	goodSHA1   = strings.Repeat("a", 40)
	goodSHA512 = strings.Repeat("b", 128)
)

// zipFile writes an archive of files to a temporary directory.
func zipFile(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "/") {
			continue
		}
		if _, err := io.WriteString(f, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "pack.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mrIndexJSON(t *testing.T, files []map[string]any, deps map[string]string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"formatVersion": 1, "game": "minecraft", "versionId": "1", "name": " Pack ", "files": files, "dependencies": deps})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mrFile(path, client string) map[string]any {
	return map[string]any{"path": path, "hashes": map[string]string{"sha1": goodSHA1, "sha512": goodSHA512},
		"env": map[string]string{"client": client, "server": "required"}, "downloads": []string{"https://cdn.modrinth.com/x"}, "fileSize": 3}
}

// with returns f with key set to v, or removed when v is nil.
func with(f map[string]any, key string, v any) map[string]any {
	if v == nil {
		delete(f, key)
	} else {
		f[key] = v
	}
	return f
}

func TestOpenModrinth(t *testing.T) {
	p := zipFile(t, map[string]string{"modrinth.index.json": mrIndexJSON(t, []map[string]any{
		mrFile("mods/a.jar", "required"), mrFile("mods/b.jar", "optional"), mrFile("mods/server.jar", "unsupported"),
	}, map[string]string{"minecraft": "1.20.1", "fabric-loader": "0.16.10"})})
	pack, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Format != Modrinth || pack.Name != "Pack" || pack.GameVersion != "1.20.1" || pack.Loader != modloader.Fabric || pack.LoaderVersion != "0.16.10" {
		t.Fatalf("pack %+v", pack)
	}
	if len(pack.Files) != 2 || pack.Files[0].Path != "mods/a.jar" || pack.Files[1].Path != "mods/b.jar" {
		t.Fatalf("files %+v (client-unsupported must be left out)", pack.Files)
	}
	if strings.Join(pack.Overrides, ",") != "overrides,client-overrides" {
		t.Fatalf("overrides %v", pack.Overrides)
	}
}

func TestOpenModrinthRejects(t *testing.T) {
	for name, files := range map[string][]map[string]any{
		"traversal":     {mrFile("../evil.jar", "required")},
		"nested":        {mrFile("mods/../../evil.jar", "required")},
		"absolute":      {mrFile("/etc/evil", "required")},
		"drive":         {mrFile("C:/evil.jar", "required")},
		"backslash":     {mrFile(`mods\..\..\evil.jar`, "required")},
		"trailing dot":  {mrFile("mods/a.jar.", "required")},
		"no hash":       {with(mrFile("mods/a.jar", "required"), "hashes", map[string]string{})},
		"sha1 only":     {with(mrFile("mods/a.jar", "required"), "hashes", map[string]string{"sha1": goodSHA1})},
		"sha512 only":   {with(mrFile("mods/a.jar", "required"), "hashes", map[string]string{"sha512": goodSHA512})},
		"bad hash":      {with(mrFile("mods/a.jar", "required"), "hashes", map[string]string{"sha1": goodSHA1, "sha512": "zz"})},
		"no size":       {with(mrFile("mods/a.jar", "required"), "fileSize", nil)},
		"zero size":     {with(mrFile("mods/a.jar", "required"), "fileSize", 0)},
		"no download":   {with(mrFile("mods/a.jar", "required"), "downloads", []string{})},
		"http download": {with(mrFile("mods/a.jar", "required"), "downloads", []string{"http://cdn.modrinth.com/x"})},
		"file download": {with(mrFile("mods/a.jar", "required"), "downloads", []string{"file:///etc/passwd"})},
	} {
		t.Run(name, func(t *testing.T) {
			p := zipFile(t, map[string]string{"modrinth.index.json": mrIndexJSON(t, files, map[string]string{"minecraft": "1.20.1"})})
			if _, err := Open(p); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	empty := mrFile("config/empty.txt", "required")
	empty["fileSize"] = 0
	empty["hashes"] = map[string]string{"sha1": emptySHA1, "sha512": emptySHA512}
	if pack, err := Open(zipFile(t, map[string]string{"modrinth.index.json": mrIndexJSON(t, []map[string]any{empty}, map[string]string{"minecraft": "1.20.1"})})); err != nil || pack.Files[0].Size != 0 {
		t.Fatalf("empty file: %v", err)
	}
	p := zipFile(t, map[string]string{"modrinth.index.json": mrIndexJSON(t, nil, map[string]string{"minecraft": "1.20.1", "forge": "1", "fabric-loader": "2"})})
	if _, err := Open(p); err == nil {
		t.Fatal("two loaders accepted")
	}
}

func TestOpenCurseForge(t *testing.T) {
	manifest := `{"manifestType":"minecraftModpack","name":"CF Pack","version":"2","overrides":"overrides",
		"minecraft":{"version":"1.20.1","modLoaders":[{"id":"fabric-0.1","primary":false},{"id":"forge-47.3.0","primary":true}]},
		"files":[{"projectID":1,"fileID":10,"required":true},{"projectID":2,"fileID":20,"required":false},{"projectID":3,"fileID":30}]}`
	pack, err := Open(zipFile(t, map[string]string{"manifest.json": manifest}))
	if err != nil {
		t.Fatal(err)
	}
	if pack.Format != CurseForge || pack.Loader != modloader.Forge || pack.LoaderVersion != "47.3.0" || pack.GameVersion != "1.20.1" {
		t.Fatalf("pack %+v", pack)
	}
	if len(pack.CurseForgeFiles) != 2 || pack.CurseForgeFiles[1] != (CurseForgeRef{3, 30}) {
		t.Fatalf("files %+v", pack.CurseForgeFiles)
	}
	bad := strings.Replace(manifest, `"overrides":"overrides"`, `"overrides":"../x"`, 1)
	if _, err := Open(zipFile(t, map[string]string{"manifest.json": bad})); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("unsafe overrides: %v", err)
	}
	for _, raw := range []string{`"/"`, `"//"`, `"/overrides"`, `"C:/x"`, `"a\\\\b"`} {
		bad := strings.Replace(manifest, `"overrides":"overrides"`, `"overrides":`+raw, 1)
		if _, err := Open(zipFile(t, map[string]string{"manifest.json": bad})); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("overrides %s: %v", raw, err)
		}
	}
	v2 := strings.Replace(manifest, `"name"`, `"manifestVersion":2,"name"`, 1)
	if _, err := Open(zipFile(t, map[string]string{"manifest.json": v2})); err == nil {
		t.Error("manifestVersion 2 accepted")
	}
	neo := strings.Replace(manifest, "forge-47.3.0", "neoforge-21.1.77", 1)
	if pack, err := Open(zipFile(t, map[string]string{"manifest.json": neo})); err != nil || pack.Loader != modloader.NeoForge || pack.LoaderVersion != "21.1.77" {
		t.Fatalf("neoforge %+v %v", pack, err)
	}
	if _, err := Open(zipFile(t, map[string]string{"readme.txt": "x"})); err == nil {
		t.Fatal("accepted an archive with no index")
	}
}

func TestExtractOverrides(t *testing.T) {
	p := zipFile(t, map[string]string{
		"overrides/config/a.txt":        "common",
		"overrides/config/b.txt":        "b",
		"overrides\\config\\win.txt":    "win",
		"client-overrides/config/a.txt": "client",
		"overrides/":                    "",
		"other/ignored.txt":             "x",
	})
	dir := filepath.Join(t.TempDir(), "game")
	n, err := ExtractOverrides(t.Context(), p, dir, []string{"overrides", "client-overrides"}, nil)
	if err != nil || n != 4 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for name, want := range map[string]string{"config/a.txt": "client", "config/b.txt": "b", "config/win.txt": "win"} {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ignored.txt")); err == nil {
		t.Error("extracted outside the overrides")
	}

	for _, entry := range []string{"overrides/../evil.txt", "overrides/a/../../evil.txt", "overrides/C:/evil.txt", "overrides\\..\\evil.txt"} {
		p := zipFile(t, map[string]string{entry: "evil"})
		dir := filepath.Join(t.TempDir(), "game")
		if _, err := ExtractOverrides(t.Context(), p, dir, []string{"overrides"}, nil); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%s: %v", entry, err)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.txt")); err == nil {
			t.Errorf("%s escaped", entry)
		}
	}
}

func TestExtractOverridesSymlinkEntry(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "overrides/link"}
	h.SetMode(os.ModeSymlink | 0o777)
	f, err := w.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(f, "/etc")
	w.Close()
	p := filepath.Join(t.TempDir(), "l.zip")
	os.WriteFile(p, buf.Bytes(), 0o644)
	if _, err := ExtractOverrides(t.Context(), p, t.TempDir(), []string{"overrides"}, nil); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("symlink entry: %v", err)
	}
	p = zipFile(t, map[string]string{"overrides/.Minego-Modpack": "x"})
	if _, err := ExtractOverrides(t.Context(), p, t.TempDir(), []string{"overrides"}, []string{".minego-modpack"}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("reserved name: %v", err)
	}
}

// A link already in the game directory must not let a file land outside.
func TestSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	dir := filepath.Join(base, "game")
	for _, d := range []string{outside, dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "mods")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	if _, err := Target(dir, "mods/a.jar"); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("Target through a link: %v", err)
	}
	if got, err := Target(dir, "config/a.txt"); err != nil || got != filepath.Join(dir, "config", "a.txt") {
		t.Errorf("Target = %q, %v", got, err)
	}
	p := zipFile(t, map[string]string{"overrides/mods/evil.jar": "evil"})
	if _, err := ExtractOverrides(t.Context(), p, dir, []string{"overrides"}, nil); err == nil {
		t.Error("extracted through a link leading outside")
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.jar")); err == nil {
		t.Error("file written outside the game directory")
	}

	// Links that stay inside the directory are refused too, as directories
	// on the way and as the file itself; a hard link to a file is replaced,
	// never written through.
	if err := os.MkdirAll(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "config")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "target.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real", "target.txt"), filepath.Join(dir, "options.txt")); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"overrides/config/a.txt", "overrides/options.txt", "overrides/config/"} {
		p := zipFile(t, map[string]string{entry: "new"})
		if _, err := ExtractOverrides(t.Context(), p, dir, []string{"overrides"}, nil); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("%s through an inside link: %v", entry, err)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "real", "target.txt")); string(got) != "keep" {
		t.Errorf("link target changed to %q", got)
	}
	if err := os.Link(filepath.Join(dir, "real", "target.txt"), filepath.Join(dir, "hard.txt")); err == nil {
		p := zipFile(t, map[string]string{"overrides/hard.txt": "new"})
		if _, err := ExtractOverrides(t.Context(), p, dir, []string{"overrides"}, nil); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "real", "target.txt")); string(got) != "keep" {
			t.Errorf("hard-linked file changed to %q", got)
		}
	}
}

func TestVersionName(t *testing.T) {
	for in, want := range map[string]string{
		"  My Pack  ":           "My-Pack",
		"Sky Factory 4":         "Sky-Factory-4",
		"a/b\\c:d*e?":           "a-b-c-d-e",
		"...":                   "modpack",
		"测试整合包":                 "modpack",
		"RLCraft 2.9.3":         "RLCraft-2.9.3",
		"CON":                   "CON_",
		"nul.txt":               "nul_.txt",
		strings.Repeat("x", 80): strings.Repeat("x", 48),
	} {
		if got := VersionName(in); got != want {
			t.Errorf("VersionName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCurseForgeResolve(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		var body map[string][]int64
		json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/v1/mods/files":
			io.WriteString(w, `{"data":[
				{"id":1234567,"modId":1,"fileName":"a.jar","fileLength":5,"downloadUrl":"https://edge.forgecdn.net/files/1234/567/a.jar","hashes":[{"value":"`+strings.ToUpper(goodSHA1)+`","algo":1},{"value":"x","algo":2}]},
				{"id":2000001,"modId":2,"fileName":"Faithful 32x.zip","fileLength":7,"downloadUrl":null,"hashes":[{"value":"`+goodSHA1+`","algo":1}]},
				{"id":3000003,"modId":3,"fileName":"pack.zip","fileLength":7,"downloadUrl":"https://edge.forgecdn.net/files/3000/3/pack.zip","hashes":[{"value":"`+goodSHA1+`","algo":1}]}]}`)
		case "/v1/mods":
			io.WriteString(w, `{"data":[{"id":1,"classId":6},{"id":2,"classId":12},{"id":3,"classId":12}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	api := CurseForgeAPI{HTTP: srv.Client(), Base: srv.URL + "/v1"}
	files, err := api.Resolve(t.Context(), []CurseForgeRef{{1, 1234567}, {3, 3000003}})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Path != "mods/a.jar" || files[0].SHA1 != goodSHA1 || files[0].Size != 5 ||
		files[1].Path != "resourcepacks/pack.zip" {
		t.Fatalf("files %+v", files)
	}
	if strings.Join(paths, ";") != "POST /v1/mods/files;POST /v1/mods" {
		t.Fatalf("requests %v", paths)
	}
	// No download address, unknown to the API, and given for another
	// project: all listed, nothing made up.
	_, err = api.Resolve(t.Context(), []CurseForgeRef{{1, 1234567}, {2, 2000001}, {9, 99}, {4, 3000003}})
	var missing *MissingFilesError
	if !errors.As(err, &missing) || strings.Join(missing.Files, ";") != "2/2000001 (Faithful 32x.zip);9/99;4/3000003 (pack.zip)" {
		t.Fatalf("missing: %v", err)
	}
}

func TestLockDir(t *testing.T) {
	dir := t.TempDir()
	release, ok, err := LockDir(dir)
	if err != nil || !ok {
		t.Fatalf("first lock: %v %v", ok, err)
	}
	if _, ok, err := LockDir(dir); err != nil || ok {
		t.Fatalf("second lock while held: %v %v", ok, err)
	}
	release()
	release, ok, err = LockDir(dir)
	if err != nil || !ok {
		t.Fatalf("lock after release: %v %v", ok, err)
	}
	release()
}
