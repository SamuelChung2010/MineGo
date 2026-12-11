package content

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// serveFile serves data at /files/<name> and describes it as a File.
func serveFile(f *fakeMCIM, project, name string, data []byte) File {
	f.handle("/files/"+name, func(w http.ResponseWriter, _ *http.Request) { w.Write(data) })
	s1, s5 := sha1.Sum(data), sha512.Sum512(data)
	return File{
		Source: Modrinth, ProjectID: project, ID: name, FileName: name, URL: f.srv.URL + "/files/" + name,
		Size: int64(len(data)), SHA1: hex.EncodeToString(s1[:]), SHA512: hex.EncodeToString(s5[:]), Channel: Release,
	}
}

func install(s *Service, req InstallRequest) error {
	return s.Install(task.Nop(context.Background()), req)
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallPlacesFilesByType(t *testing.T) {
	f := newFake(t)
	s := f.service("")
	game := t.TempDir()
	if err := os.MkdirAll(filepath.Join(game, "saves", "World 1"), 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		typ  ProjectType
		name string
		want string
	}{
		{Mod, "a-mod.jar", "mods"},
		{ResourcePack, "pack.zip", "resourcepacks"},
		{Shader, "shader.zip", "shaderpacks"},
		{Datapack, "dp.zip", filepath.Join("saves", "World 1", "datapacks")},
		{Datapack, "dp-mod.jar", "mods"}, // a data pack project's mod build
	}
	for _, tt := range tests {
		file := serveFile(f, "P", tt.name, []byte("content of "+tt.name))
		if err := install(s, InstallRequest{GameDir: game, Type: tt.typ, File: file, World: "World 1"}); err != nil {
			t.Fatalf("%s %s: %v", tt.typ, tt.name, err)
		}
		if got := mustRead(t, filepath.Join(game, tt.want, tt.name)); got != "content of "+tt.name {
			t.Errorf("%s: content %q", tt.name, got)
		}
	}
}

func TestInstallBadHashLeavesNothing(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	file := serveFile(f, "P", "bad.jar", []byte("tampered"))
	file.SHA1 = strings.Repeat("0", 40)
	if err := install(f.service(""), InstallRequest{GameDir: game, Type: Mod, File: file}); err == nil {
		t.Fatal("hash mismatch: no error")
	}
	entries, _ := os.ReadDir(filepath.Join(game, "mods"))
	if len(entries) != 0 {
		t.Errorf("mods/ after a failed install: %v", entries)
	}
}

func TestInstallSkipsExistingName(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	file := serveFile(f, "P", "have.jar", []byte("new"))
	if err := os.MkdirAll(filepath.Join(game, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(game, "mods", "have.jar"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := install(f.service(""), InstallRequest{GameDir: game, Type: Mod, File: file}); err != nil {
		t.Fatal(err)
	}
	if f.count("/files/have.jar") != 0 || mustRead(t, filepath.Join(game, "mods", "have.jar")) != "mine" {
		t.Error("an existing file was downloaded again")
	}
}

func TestInstallRefuses(t *testing.T) {
	f := newFake(t)
	s := f.service("")
	game := t.TempDir()
	if err := os.MkdirAll(filepath.Join(game, "saves", "w"), 0o755); err != nil {
		t.Fatal(err)
	}
	good := serveFile(f, "P", "ok.zip", []byte("ok"))
	noURL, noHash, badName := good, good, good
	noURL.URL = ""
	noHash.SHA1, noHash.SHA512 = "", ""
	badName.FileName = "../escape.zip"
	tests := []struct {
		what string
		req  InstallRequest
	}{
		{"data pack without world", InstallRequest{GameDir: game, Type: Datapack, File: good}},
		{"missing world", InstallRequest{GameDir: game, Type: Datapack, File: good, World: "gone"}},
		{"world outside saves", InstallRequest{GameDir: game, Type: Datapack, File: good, World: ".."}},
		{"modpack", InstallRequest{GameDir: game, Type: Modpack, File: good}},
		{"relative game dir", InstallRequest{GameDir: "rel", Type: Mod, File: good}},
		{"no URL", InstallRequest{GameDir: game, Type: Mod, File: noURL}},
		{"no hash", InstallRequest{GameDir: game, Type: Mod, File: noHash}},
		{"bad file name", InstallRequest{GameDir: game, Type: Mod, File: badName}},
	}
	for _, tt := range tests {
		err := install(s, tt.req)
		if err == nil {
			t.Errorf("%s: no error", tt.what)
		}
		if tt.what == "no URL" && !errors.Is(err, ErrNoDistribution) {
			t.Errorf("no URL: %v, want ErrNoDistribution", err)
		}
	}
	if f.count("/files/ok.zip") != 0 {
		t.Error("a refused install downloaded")
	}
}

// modrinthVersion is a version JSON for the fake API.
func modrinthVersion(file File, versionType, published string, deps ...string) string {
	var ds []string
	for _, d := range deps {
		ds = append(ds, fmt.Sprintf(`{"project_id":%q,"dependency_type":"required"}`, d))
	}
	return fmt.Sprintf(`{"id":%q,"project_id":%q,"name":%q,"version_type":%q,"loaders":["fabric"],"game_versions":["1.21.1"],"date_published":%q,
		"dependencies":[%s],"files":[{"url":%q,"filename":%q,"primary":true,"size":%d,"hashes":{"sha1":%q,"sha512":%q}}]}`,
		file.ID, file.ProjectID, file.FileName, versionType, published, strings.Join(ds, ","), file.URL, file.FileName, file.Size, file.SHA1, file.SHA512)
}

func TestInstallWithDependencies(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	root := serveFile(f, "ROOT", "root.jar", []byte("root"))
	root.Dependencies = []Dependency{{Modrinth, "DEP1", true}, {Modrinth, "OPT1", false}, {CurseForge, "100", true}}

	dep1Old := serveFile(f, "DEP1", "dep1-1.0.jar", []byte("dep1 release"))
	dep1Beta := serveFile(f, "DEP1", "dep1-2.0-beta.jar", []byte("dep1 beta"))
	f.json("/modrinth/v2/project/DEP1", `{"id":"DEP1","project_type":"mod","title":"Dep One"}`)
	f.json("/modrinth/v2/project/DEP1/version", "["+
		modrinthVersion(dep1Beta, "beta", "2026-12-01T00:00:00Z")+","+
		modrinthVersion(dep1Old, "release", "2026-11-01T00:00:00Z", "ROOT", "DEP2")+"]") // ROOT: a loop

	dep2 := serveFile(f, "DEP2", "dep2-1.0.jar", []byte("dep2"))
	f.json("/modrinth/v2/project/DEP2", `{"id":"DEP2","project_type":"mod","title":"Dep Two"}`)
	f.json("/modrinth/v2/project/DEP2/version", "["+modrinthVersion(dep2, "release", "2026-10-01T00:00:00Z")+"]")

	cf := serveFile(f, "100", "cflib.jar", []byte("cf lib"))
	f.json("/curseforge/v1/mods/100", `{"data":{"id":100,"name":"CF Lib","classId":6}}`)
	f.json("/curseforge/v1/mods/100/files", fmt.Sprintf(`{"data":[{"id":7,"modId":100,"isAvailable":true,"fileName":"cflib.jar","releaseType":1,
		"hashes":[{"value":%q,"algo":1}],"fileDate":"2026-09-01T00:00:00Z","fileLength":%d,"downloadUrl":%q,"gameVersions":["1.21.1","Fabric"]}]}`,
		strings.ToUpper(cf.SHA1), cf.Size, cf.URL))

	err := install(f.service(""), InstallRequest{GameDir: game, GameVersion: "1.21.1", Loader: modloader.Fabric, Type: Mod, File: root, WithDependencies: true})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(game, "mods"))
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	// Choose DEP1's release, its transitive dependency DEP2 and CurseForge's
	// file. The optional OPT1 is left out.
	if want := []string{"cflib.jar", "dep1-1.0.jar", "dep2-1.0.jar", "root.jar"}; !slices.Equal(got, want) {
		t.Errorf("mods/ = %q, want %q", got, want)
	}
	if f.count("/modrinth/v2/project/OPT1") != 0 || f.count("/modrinth/v2/project/ROOT") != 0 {
		t.Error("an optional dependency or the file's own project was looked up")
	}
	q := f.queries("/modrinth/v2/project/DEP1/version")[0]
	if q.Get("loaders") != `["fabric"]` || q.Get("game_versions") != `["1.21.1"]` {
		t.Errorf("dependency files query = %v", q)
	}
	if q := f.queries("/curseforge/v1/mods/100/files")[0]; q.Get("gameVersion") != "1.21.1" || q.Get("modLoaderType") != "4" {
		t.Errorf("CurseForge dependency files query = %v", q)
	}
}

func TestInstallMissingDependencyDownloadsNothing(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	root := serveFile(f, "ROOT", "root.jar", []byte("root"))
	root.Dependencies = []Dependency{{Modrinth, "GONE", true}, {Modrinth, "NOFILE", true}}
	f.json("/modrinth/v2/project/NOFILE", `{"id":"NOFILE","project_type":"mod","title":"No File"}`)
	f.json("/modrinth/v2/project/NOFILE/version", `[]`)
	err := install(f.service(""), InstallRequest{GameDir: game, GameVersion: "1.21.1", Loader: modloader.Fabric, Type: Mod, File: root, WithDependencies: true})
	if err == nil || !strings.Contains(err.Error(), "GONE") || !strings.Contains(err.Error(), "No File") {
		t.Fatalf("err = %v, want both missing dependencies named", err)
	}
	if f.count("/files/root.jar") != 0 {
		t.Error("the file was downloaded although a dependency is missing")
	}

	// A mod dependency cannot go into a vanilla instance.
	root.Dependencies = []Dependency{{Modrinth, "NOFILE", true}}
	err = install(f.service(""), InstallRequest{GameDir: game, GameVersion: "1.21.1", Type: ResourcePack, File: root, WithDependencies: true})
	if err == nil || !strings.Contains(err.Error(), "模组加载器") {
		t.Errorf("vanilla instance: err = %v", err)
	}
}

func TestInstallRejectsDirectoryAtFileName(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	file := serveFile(f, "P", "mod.jar", []byte("mod"))
	target := filepath.Join(game, "mods", file.FileName)
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	err := install(f.service(""), InstallRequest{GameDir: game, Type: Mod, File: file})
	if err == nil || !strings.Contains(err.Error(), file.FileName) || f.count("/files/mod.jar") != 0 {
		t.Fatalf("expected destination conflict without a download, got %v", err)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("destination directory was changed: %v", err)
	}
}

func TestInstallRequiresRelease(t *testing.T) {
	f := newFake(t)
	root := serveFile(f, "ROOT", "root.jar", []byte("mod"))
	dep := serveFile(f, "DEP", "dep.jar", []byte("dep"))
	root.Dependencies = []Dependency{{Modrinth, "DEP", true}}
	f.json("/modrinth/v2/project/DEP", `{"title":"Dep","project_type":"mod"}`)
	f.json("/modrinth/v2/project/DEP/version", "["+modrinthVersion(dep, "beta", "2026-01-01T00:00:00Z")+"]")
	err := install(f.service(""), InstallRequest{GameDir: t.TempDir(), Type: Mod, File: root, WithDependencies: true, GameVersion: "1.21.1", Loader: modloader.Fabric})
	if err == nil || !strings.Contains(err.Error(), "Dep") || !strings.Contains(err.Error(), "正式版") {
		t.Fatalf("expected missing release for Dep, got %v", err)
	}
	if f.count("/files/root.jar")+f.count("/files/dep.jar") != 0 {
		t.Fatal("download started before resolving required releases")
	}
}

func TestInstallDatapackDependencyInVanillaWorld(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	if err := os.MkdirAll(filepath.Join(game, "saves", "world"), 0o755); err != nil {
		t.Fatal(err)
	}
	addon := serveFile(f, "ADDON", "addon.zip", []byte("addon"))
	pack := serveFile(f, "TERRALITH", "terralith.zip", []byte("pack"))
	addon.Dependencies = []Dependency{{Modrinth, "TERRALITH", true}}
	f.json("/modrinth/v2/project/TERRALITH", `{"title":"Terralith","project_type":"mod","loaders":["datapack","fabric"]}`)
	version := strings.Replace(modrinthVersion(pack, "release", "2026-01-01T00:00:00Z"), `["fabric"]`, `["datapack"]`, 1)
	f.json("/modrinth/v2/project/TERRALITH/version", "["+version+"]")
	err := install(f.service(""), InstallRequest{GameDir: game, Type: Datapack, World: "world", File: addon, WithDependencies: true, GameVersion: "1.21.1"})
	if err != nil {
		t.Fatal(err)
	}
	q := f.queries("/modrinth/v2/project/TERRALITH/version")
	if len(q) != 1 || q[0].Get("loaders") != `["datapack"]` || q[0].Get("game_versions") != `["1.21.1"]` {
		t.Fatalf("unexpected build query: %v", q)
	}
	dir := filepath.Join(game, "saves", "world", "datapacks")
	if mustRead(t, filepath.Join(dir, "addon.zip")) != "addon" || mustRead(t, filepath.Join(dir, "terralith.zip")) != "pack" {
		t.Fatal("wrong world contents")
	}
}

func TestWorlds(t *testing.T) {
	game := t.TempDir()
	if got, err := Worlds(game); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no saves/: %q, %v", got, err)
	}
	now := time.Now()
	for i, w := range []string{"Old", "New", "Middle"} {
		dir := filepath.Join(game, "saves", w)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		level := filepath.Join(dir, "level.dat")
		if err := os.WriteFile(level, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		played := now.Add(time.Duration([]int{-3, -1, -2}[i]) * time.Hour)
		if err := os.Chtimes(level, played, played); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(game, "saves", "not a world"), 0o755)
	os.WriteFile(filepath.Join(game, "saves", "file.txt"), nil, 0o644)
	got, err := Worlds(game)
	if err != nil || !slices.Equal(got, []string{"New", "Middle", "Old"}) {
		t.Errorf("Worlds = %q, %v", got, err)
	}
	if _, err := Worlds("relative"); err == nil {
		t.Error("relative game dir: no error")
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"sodium-fabric-0.6.0+mc1.21.1.jar": true, "World 1": true, "新的世界": true, "a.b": true,
		"": false, ".": false, "..": false, "a/b": false, `a\b`: false, "c:x": false, "a*": false,
		"trailing.": false, "trailing ": false, "tab\tname": false, strings.Repeat("a", 256): false,
	} {
		if got := validName(name); got != want {
			t.Errorf("validName(%q) = %v, want %v", name, got, want)
		}
	}
}

func linkDir(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
		if err != nil {
			t.Fatalf("mklink /J %q %q: %v (%s)", link, target, err, strings.TrimSpace(string(out)))
		}
		t.Cleanup(func() { _ = os.Remove(link) })
		return
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
}

func TestInstallRejectsSymlinkOrJunctionOutsideInstance(t *testing.T) {
	t.Run("mods directory outside instance", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		outside := t.TempDir()
		linkDir(t, outside, filepath.Join(game, "mods"))

		file := serveFile(f, "P", "escape.jar", []byte("mod"))
		err := install(f.service(""), InstallRequest{GameDir: game, Type: Mod, File: file})
		if !errors.Is(err, fsutil.ErrOutside) {
			t.Fatalf("Install = %v, want fsutil.ErrOutside", err)
		}
		if f.count("/files/escape.jar") != 0 {
			t.Fatal("escaped target started a download")
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatalf("outside dir after rejected install: %v, %v", entries, err)
		}
	})

	t.Run("datapacks directory outside instance", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		outside := t.TempDir()
		worldDir := filepath.Join(game, "saves", "World 1")
		if err := os.MkdirAll(worldDir, 0o755); err != nil {
			t.Fatal(err)
		}
		linkDir(t, outside, filepath.Join(worldDir, "datapacks"))

		file := serveFile(f, "P", "pack.zip", []byte("pack"))
		err := install(f.service(""), InstallRequest{GameDir: game, Type: Datapack, World: "World 1", File: file})
		if !errors.Is(err, fsutil.ErrOutside) {
			t.Fatalf("Install = %v, want fsutil.ErrOutside", err)
		}
		if f.count("/files/pack.zip") != 0 {
			t.Fatal("escaped datapacks target started a download")
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatalf("outside dir after rejected datapack install: %v, %v", entries, err)
		}
	})

	t.Run("world directory outside instance", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		outside := t.TempDir()
		if err := os.MkdirAll(filepath.Join(game, "saves"), 0o755); err != nil {
			t.Fatal(err)
		}
		linkDir(t, outside, filepath.Join(game, "saves", "World 1"))

		file := serveFile(f, "P", "pack.zip", []byte("pack"))
		err := install(f.service(""), InstallRequest{GameDir: game, Type: Datapack, World: "World 1", File: file})
		if !errors.Is(err, fsutil.ErrOutside) {
			t.Fatalf("Install = %v, want fsutil.ErrOutside", err)
		}
		if f.count("/files/pack.zip") != 0 {
			t.Fatal("escaped world target started a download")
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatalf("outside dir after rejected world install: %v, %v", entries, err)
		}
	})

	t.Run("internal link stays allowed", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		realMods := filepath.Join(game, "real-mods")
		if err := os.MkdirAll(realMods, 0o755); err != nil {
			t.Fatal(err)
		}
		linkDir(t, realMods, filepath.Join(game, "mods"))

		file := serveFile(f, "P", "ok.jar", []byte("mod"))
		if err := install(f.service(""), InstallRequest{GameDir: game, Type: Mod, File: file}); err != nil {
			t.Fatalf("internal link rejected: %v", err)
		}
		if got := mustRead(t, filepath.Join(realMods, "ok.jar")); got != "mod" {
			t.Fatalf("real-mods/ok.jar = %q, want %q", got, "mod")
		}
	})
}

func TestInstallRejectsTargetSwapDuringDownload(t *testing.T) {
	t.Run("mods directory swapped mid-download", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		outside := t.TempDir()
		modsDir := filepath.Join(game, "mods")
		if err := os.MkdirAll(modsDir, 0o755); err != nil {
			t.Fatal(err)
		}

		data := []byte("swapped mod payload")
		file := serveFile(f, "P", "swap.jar", data)
		f.handle("/files/swap.jar", func(w http.ResponseWriter, _ *http.Request) {
			if err := os.Remove(modsDir); err != nil {
				t.Errorf("remove mods dir: %v", err)
			}
			linkDir(t, outside, modsDir)
			w.Write(data)
		})

		err := install(f.service(""), InstallRequest{GameDir: game, Type: Mod, File: file})
		if !errors.Is(err, fsutil.ErrOutside) {
			t.Fatalf("Install = %v, want fsutil.ErrOutside", err)
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatalf("outside dir after mid-download swap: %v, %v", entries, err)
		}
	})

	t.Run("datapacks directory swapped mid-download", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		outside := t.TempDir()
		dpDir := filepath.Join(game, "saves", "World 1", "datapacks")
		if err := os.MkdirAll(dpDir, 0o755); err != nil {
			t.Fatal(err)
		}

		data := []byte("swapped datapack payload")
		file := serveFile(f, "P", "swap-pack.zip", data)
		f.handle("/files/swap-pack.zip", func(w http.ResponseWriter, _ *http.Request) {
			if err := os.Remove(dpDir); err != nil {
				t.Errorf("remove datapacks dir: %v", err)
			}
			linkDir(t, outside, dpDir)
			w.Write(data)
		})

		err := install(f.service(""), InstallRequest{GameDir: game, Type: Datapack, World: "World 1", File: file})
		if !errors.Is(err, fsutil.ErrOutside) {
			t.Fatalf("Install = %v, want fsutil.ErrOutside", err)
		}
		entries, err := os.ReadDir(outside)
		if err != nil || len(entries) != 0 {
			t.Fatalf("outside dir after mid-download datapack swap: %v, %v", entries, err)
		}
	})
}

func TestInstallDependencyMatchesInstanceLoader(t *testing.T) {
	t.Run("fabric datapack skips forge jar and picks datapack zip", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		if err := os.MkdirAll(filepath.Join(game, "saves", "world"), 0o755); err != nil {
			t.Fatal(err)
		}
		addon := serveFile(f, "ADDON", "addon.zip", []byte("addon"))
		forgeJar := serveFile(f, "TERRALITH", "terralith-forge.jar", []byte("forge jar"))
		packZip := serveFile(f, "TERRALITH", "terralith-pack.zip", []byte("datapack zip"))
		addon.Dependencies = []Dependency{{Modrinth, "TERRALITH", true}}

		f.json("/modrinth/v2/project/TERRALITH", `{"title":"Terralith","project_type":"mod","loaders":["datapack","forge","fabric"]}`)
		forgeVer := strings.Replace(modrinthVersion(forgeJar, "release", "2026-02-01T00:00:00Z"), `["fabric"]`, `["datapack","forge"]`, 1)
		packVer := strings.Replace(modrinthVersion(packZip, "release", "2026-01-01T00:00:00Z"), `["fabric"]`, `["datapack"]`, 1)
		f.json("/modrinth/v2/project/TERRALITH/version", "["+forgeVer+","+packVer+"]")

		err := install(f.service(""), InstallRequest{
			GameDir: game, GameVersion: "1.21.1", Loader: modloader.Fabric,
			Type: Datapack, World: "world", File: addon, WithDependencies: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if f.count("/files/terralith-forge.jar") != 0 {
			t.Fatal("downloaded Forge JAR for Fabric instance")
		}
		if _, err := os.Stat(filepath.Join(game, "mods", "terralith-forge.jar")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected Forge JAR in mods/: %v", err)
		}
		dpDir := filepath.Join(game, "saves", "world", "datapacks")
		if got := mustRead(t, filepath.Join(dpDir, "terralith-pack.zip")); got != "datapack zip" {
			t.Fatalf("datapack content = %q", got)
		}
	})

	t.Run("fabric mod skips forge jar and picks fabric jar", func(t *testing.T) {
		f := newFake(t)
		game := t.TempDir()
		root := serveFile(f, "ROOT", "root.jar", []byte("root"))
		forgeDep := serveFile(f, "DEP", "dep-forge.jar", []byte("forge"))
		fabricDep := serveFile(f, "DEP", "dep-fabric.jar", []byte("fabric"))
		root.Dependencies = []Dependency{{Modrinth, "DEP", true}}

		f.json("/modrinth/v2/project/DEP", `{"title":"Dep","project_type":"mod"}`)
		forgeVer := strings.Replace(modrinthVersion(forgeDep, "release", "2026-02-01T00:00:00Z"), `["fabric"]`, `["forge"]`, 1)
		fabricVer := modrinthVersion(fabricDep, "release", "2026-01-01T00:00:00Z")
		f.json("/modrinth/v2/project/DEP/version", "["+forgeVer+","+fabricVer+"]")

		err := install(f.service(""), InstallRequest{
			GameDir: game, GameVersion: "1.21.1", Loader: modloader.Fabric,
			Type: Mod, File: root, WithDependencies: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if f.count("/files/dep-forge.jar") != 0 {
			t.Fatal("downloaded Forge dependency for Fabric instance")
		}
		if got := mustRead(t, filepath.Join(game, "mods", "dep-fabric.jar")); got != "fabric" {
			t.Fatalf("mods/dep-fabric.jar = %q", got)
		}
	})
}

func TestInstallDependencyLimitCountsFailedProjects(t *testing.T) {
	f := newFake(t)
	root := serveFile(f, "ROOT", "root.jar", []byte("root"))
	total := maxDependencies + 5
	for i := range total {
		root.Dependencies = append(root.Dependencies, Dependency{
			Source:    Modrinth,
			ProjectID: fmt.Sprintf("DEP%d", i),
			Required:  true,
		})
	}
	err := install(f.service(""), InstallRequest{
		GameDir: t.TempDir(), GameVersion: "1.21.1", Loader: modloader.Fabric,
		Type: Mod, File: root, WithDependencies: true,
	})
	want := fmt.Sprintf("more than %d dependencies", maxDependencies)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Install = %v, want error containing %q", err, want)
	}
	var lookups int
	for i := range total {
		lookups += f.count(fmt.Sprintf("/modrinth/v2/project/DEP%d", i))
	}
	if lookups != maxDependencies {
		t.Fatalf("project lookups = %d, want %d", lookups, maxDependencies)
	}
	if f.count("/files/root.jar") != 0 {
		t.Fatal("downloaded root file after exceeding dependency limit")
	}
}

// Two planned files with the same destination name: identical contents are
// installed once; different contents fail the install before anything is
// published.
func TestInstallSameTargetName(t *testing.T) {
	setup := func(t *testing.T, depData string) (*fakeMCIM, string, File) {
		f := newFake(t)
		game := t.TempDir()
		root := serveFile(f, "ROOT", "same.jar", []byte("root build"))
		root.Dependencies = []Dependency{{Modrinth, "DEP1", true}}
		dep := serveFile(f, "DEP1", "dep-source.jar", []byte(depData))
		dep.FileName = "same.jar"
		f.json("/modrinth/v2/project/DEP1", `{"id":"DEP1","project_type":"mod","title":"Dep One"}`)
		f.json("/modrinth/v2/project/DEP1/version", "["+modrinthVersion(dep, "release", "2026-11-01T00:00:00Z")+"]")
		return f, game, root
	}
	t.Run("different contents", func(t *testing.T) {
		f, game, root := setup(t, "dependency build")
		err := install(f.service(""), InstallRequest{GameDir: game, GameVersion: "1.21.1", Loader: modloader.Fabric, Type: Mod, File: root, WithDependencies: true})
		if err == nil || !strings.Contains(err.Error(), "different contents") {
			t.Fatalf("Install = %v, want a same-name conflict", err)
		}
		if entries, _ := os.ReadDir(filepath.Join(game, "mods")); len(entries) != 0 {
			t.Errorf("mods/ after a conflict: %v", entries)
		}
	})
	t.Run("same contents", func(t *testing.T) {
		f, game, root := setup(t, "root build")
		err := install(f.service(""), InstallRequest{GameDir: game, GameVersion: "1.21.1", Loader: modloader.Fabric, Type: Mod, File: root, WithDependencies: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := mustRead(t, filepath.Join(game, "mods", "same.jar")); got != "root build" {
			t.Errorf("same.jar = %q", got)
		}
		if n := f.count("/files/same.jar") + f.count("/files/dep-source.jar"); n != 1 {
			t.Errorf("downloads of the shared file = %d, want 1", n)
		}
	})
}

// Cancelling while the download runs leaves nothing in the instance.
func TestInstallCancelledPublishesNothing(t *testing.T) {
	f := newFake(t)
	game := t.TempDir()
	data := []byte("payload")
	file := serveFile(f, "P", "late.jar", data)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.handle("/files/late.jar", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(data)
		cancel()
	})
	err := f.service("").Install(task.Nop(ctx), InstallRequest{GameDir: game, Type: Mod, File: file})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Install = %v, want context.Canceled", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(game, "mods")); len(entries) != 0 {
		t.Errorf("mods/ after cancel: %v", entries)
	}
}

func stagedFile(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "staged")
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// Publishing after cancellation (the download finished first) writes nothing
// and leaves no temporary file.
func TestCommitStagedFileCancelled(t *testing.T) {
	game := t.TempDir()
	root, err := os.OpenRoot(game)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := commitStagedFile(ctx, root, stagedFile(t, "new"), filepath.Join(game, "mods"), "mods", "a.jar"); !errors.Is(err, context.Canceled) {
		t.Fatalf("commit = %v, want context.Canceled", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(game, "mods")); len(entries) != 0 {
		t.Errorf("mods/ after a cancelled publish: %v", entries)
	}
}

// A file that another install published under the same name meanwhile is
// kept, not overwritten, and no temporary file is left.
func TestCommitStagedFileKeepsConcurrentFile(t *testing.T) {
	game := t.TempDir()
	mods := filepath.Join(game, "mods")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(game)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := commitStagedFile(context.Background(), root, stagedFile(t, "first"), mods, "mods", "a.jar"); err != nil {
		t.Fatal(err)
	}
	skipped, err := commitStagedFile(context.Background(), root, stagedFile(t, "second"), mods, "mods", "a.jar")
	if err != nil || !skipped {
		t.Fatalf("second publish = %v, %v; want skipped", skipped, err)
	}
	if got := mustRead(t, filepath.Join(mods, "a.jar")); got != "first" {
		t.Errorf("a.jar = %q, want the first install's file", got)
	}
	if entries, _ := os.ReadDir(mods); len(entries) != 1 {
		t.Errorf("mods/ = %v, want only a.jar", entries)
	}
}

func TestMergeSameTarget(t *testing.T) {
	item := func(name string, size int64, sha1, sha512 string) stagedItem {
		return stagedItem{
			plan: planned{file: File{FileName: name}, dir: "mods", relDir: "mods"},
			df:   download.File{Size: size, Hash: download.Hash{SHA1: sha1, SHA512: sha512}},
		}
	}
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	x, y := strings.Repeat("1", 128), strings.Repeat("2", 128)
	tests := []struct {
		name  string
		items []stagedItem
		ok    bool
		want  download.File
	}{
		{"different hashes", []stagedItem{item("m.jar", 5, a, ""), item("m.jar", 5, b, "")}, false, download.File{}},
		{"case differs, contents differ", []stagedItem{item("sample.jar", 5, a, ""), item("SAMPLE.jar", 5, b, "")}, false, download.File{}},
		{"same SHA-1, different size", []stagedItem{item("m.jar", 5, a, ""), item("m.jar", 6, a, "")}, false, download.File{}},
		{"same SHA-1, different SHA-512", []stagedItem{item("m.jar", 5, a, x), item("m.jar", 5, a, y)}, false, download.File{}},
		{"no shared hash", []stagedItem{item("m.jar", 5, a, ""), item("m.jar", 5, "", x)}, false, download.File{}},
		{"same file, expectations combined", []stagedItem{item("m.jar", 0, a, ""), item("M.JAR", 5, a, x)}, true,
			download.File{Size: 5, Hash: download.Hash{SHA1: a, SHA512: x}}},
		{"different names kept", []stagedItem{item("m.jar", 5, a, ""), item("n.jar", 5, b, "")}, true, download.File{Size: 5, Hash: download.Hash{SHA1: a}}},
	}
	for _, tt := range tests {
		got, err := mergeSameTarget(tt.items)
		if (err == nil) != tt.ok {
			t.Errorf("%s: err = %v, want ok=%v", tt.name, err, tt.ok)
			continue
		}
		if tt.ok && (got[0].df.Size != tt.want.Size || got[0].df.Hash != tt.want.Hash) {
			t.Errorf("%s: merged = %+v, want %+v", tt.name, got[0].df, tt.want)
		}
	}
}

// Without hard links, publishing creates the final name exclusively: an
// existing file is kept, and a cancelled copy leaves nothing.
func TestCopyExclusive(t *testing.T) {
	game := t.TempDir()
	root, err := os.OpenRoot(game)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.WriteFile(filepath.Join(game, "a.jar"), []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	skipped, err := copyExclusive(context.Background(), root, stagedFile(t, "second"), game, "a.jar")
	if err != nil || !skipped || mustRead(t, filepath.Join(game, "a.jar")) != "first" {
		t.Fatalf("existing file: skipped=%v err=%v content=%q", skipped, err, mustRead(t, filepath.Join(game, "a.jar")))
	}
	if _, err := copyExclusive(context.Background(), root, stagedFile(t, "new"), game, "b.jar"); err != nil || mustRead(t, filepath.Join(game, "b.jar")) != "new" {
		t.Fatalf("new file: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := copyExclusive(ctx, root, stagedFile(t, "late"), game, "c.jar"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled copy = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(game, "c.jar")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cancelled copy left c.jar: %v", err)
	}
}
