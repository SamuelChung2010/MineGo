package core

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// The content methods (task #51) reach package content: categories come from
// its tables, worlds from the instance's game directory, and an install
// downloads into that directory, reading the game version and loader from
// the version JSONs on disk.
func TestIntegrationContentAPI(t *testing.T) {
	jar := []byte("not really a jar")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(jar) }))
	t.Cleanup(srv.Close)
	deps := testDeps(t)
	deps.HTTP = srv.Client()
	s, err := newService(deps)
	if err != nil {
		t.Fatal(err)
	}
	rec := record(t, s)
	ctx := context.Background()

	if cats, err := s.ContentCategories(ctx, content.Shader); err != nil || len(cats) == 0 {
		t.Errorf("ContentCategories(shader) = %d, %v", len(cats), err)
	}
	if _, err := s.ContentCategories(ctx, "plugin"); err == nil {
		t.Error("ContentCategories(plugin): no error")
	}

	cfg, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.GameRoot = filepath.Join(t.TempDir(), ".minecraft")
	if err := s.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"versions/1.21.1/1.21.1.json":               `{"id":"1.21.1","libraries":[{"name":"org.ow2.asm:asm:9.6"}]}`,
		"versions/fabric-1.21.1/fabric-1.21.1.json": `{"id":"fabric-1.21.1","inheritsFrom":"1.21.1","libraries":[{"name":"net.fabricmc:fabric-loader:0.16.10"}]}`,
		"saves/新世界/level.dat":                       "level",
	} {
		path := filepath.Join(cfg.GameRoot, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if worlds, err := s.Worlds(ctx, "fabric-1.21.1"); err != nil || !slices.Equal(worlds, []string{"新世界"}) {
		t.Errorf("Worlds = %q, %v", worlds, err)
	}

	sum := sha1.Sum(jar)
	id := s.InstallContent(ContentRequest{InstanceID: "fabric-1.21.1", Type: content.Mod, File: content.File{
		Source: content.Modrinth, DisplayName: "Sodium 0.6.5", FileName: "sodium.jar",
		URL: srv.URL + "/sodium.jar", Size: int64(len(jar)), SHA1: hex.EncodeToString(sum[:]),
	}})
	end := rec.waitEnd(t, id)
	if last := end[len(end)-1]; last.Kind != event.TaskFinished {
		t.Fatalf("install ended with %+v", last)
	}
	if got, err := os.ReadFile(filepath.Join(cfg.GameRoot, "mods", "sodium.jar")); err != nil || string(got) != string(jar) {
		t.Errorf("mods/sodium.jar = %q, %v", got, err)
	}
	if info := findTask(t, s, id); info.Name != "安装 Sodium 0.6.5" {
		t.Errorf("task name %q", info.Name)
	}
}

func TestWorldsExcludesRemovedInstance(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()

	cfg, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.GameRoot = filepath.Join(t.TempDir(), ".minecraft")
	if err := s.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"versions/fabric-1.21.1/fabric-1.21.1.json": `{"id":"fabric-1.21.1"}`,
		"saves/Shared/level.dat":                    "level",
	} {
		path := filepath.Join(cfg.GameRoot, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// An installed version without a saved profile still lists shared worlds.
	if worlds, err := s.Worlds(ctx, "fabric-1.21.1"); err != nil || !slices.Equal(worlds, []string{"Shared"}) {
		t.Fatalf("Worlds(fabric-1.21.1) = %q, %v; want [Shared]", worlds, err)
	}

	// A deleted or nonexistent instance must not list shared worlds.
	if err := s.SaveInstance(ctx, instance.Instance{ID: "deleted-inst", Name: "Deleted", VersionID: "deleted-inst"}); err != nil {
		t.Fatal(err)
	}
	if err := s.instances.Delete(ctx, "deleted-inst"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"removed-instance", "deleted-inst"} {
		if worlds, err := s.Worlds(ctx, id); !errors.Is(err, instance.ErrNotFound) {
			t.Errorf("Worlds(%q) = %q, %v; want instance.ErrNotFound", id, worlds, err)
		}
	}
}

// InstallModpack still reports the task that will implement it.
func TestInstallModpackNotImplementedYet(t *testing.T) {
	s := newTestService(t)
	rec := record(t, s)
	id := s.InstallModpack(ModpackRequest{Path: "pack.mrpack", InstanceName: "我的包"})
	end := rec.waitEnd(t, id)
	if last := end[len(end)-1]; last.Kind != event.TaskFailed || last.Err == nil || last.Err.Code != CodeNotImplemented {
		t.Errorf("InstallModpack ended with %+v, want %s", last, CodeNotImplemented)
	}
	if info := findTask(t, s, id); info.Name != "安装整合包 我的包" {
		t.Errorf("task name %q", info.Name)
	}
}

func TestIntegrationInstallGame(t *testing.T) {
	for _, tc := range []struct {
		kind modloader.Kind
		api  string
	}{
		{modloader.Fabric, "https://meta.fabricmc.net/v2/versions/loader/"},
		{modloader.Quilt, "https://meta.quiltmc.org/v3/versions/loader/"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			e := newE2E(t)
			e.root = filepath.Join(t.TempDir(), "我的世界")
			e.settings(t)
			game := e.w.release.ID
			req := InstallRequest{GameVersion: game, Loader: tc.kind, LoaderVersion: "0.10.1", InstanceName: "测试实例"}
			id := modloader.VersionID(game, modloader.Version{Loader: tc.kind, Version: req.LoaderVersion})
			// The mirror has the list and the origin has the profile. Exercise
			// fallback through the public Core entry points.
			listURL, err := url.Parse(netx.BMCLAPI.Candidates(tc.api + game)[0])
			if err != nil {
				t.Fatal(err)
			}
			e.w.write(t, listURL.Host, listURL.Path, []byte(`[{"loader":{"version":"0.9.1","stable":true}},{"loader":{"version":"0.10.1","stable":true}}]`))
			versions, err := e.s.LoaderVersions(t.Context(), tc.kind, game)
			if err != nil || len(versions) != 2 || versions[0].Version != req.LoaderVersion || versions[0].Loader != tc.kind {
				t.Fatalf("versions=%v err=%v", versions, err)
			}
			payload := zipBytes(t, map[string]string{"test/Loader.class": "fake class"})
			lib := e.w.add(t, "libraries/test/loader/1/loader-1.jar", "https://maven.fabricmc.net/test/loader/1/loader-1.jar", payload)
			profile, err := json.Marshal(map[string]any{
				"id":           string(tc.kind) + "-loader-" + req.LoaderVersion + "-" + game,
				"inheritsFrom": game, "mainClass": "test.Loader", "extraField": "keep",
				"arguments": map[string]any{"game": []string{"--loader"}},
				"libraries": []any{map[string]any{"name": "test:loader:1", "url": "https://maven.fabricmc.net/", "size": lib.Size, "sha1": lib.SHA1}},
			})
			if err != nil {
				t.Fatal(err)
			}
			profileURL, err := url.Parse(tc.api + game + "/" + req.LoaderVersion + "/profile/json")
			if err != nil {
				t.Fatal(err)
			}
			e.w.write(t, profileURL.Host, profileURL.Path, profile)
			if err := e.s.SaveInstance(t.Context(), instance.Instance{ID: id, Name: "existing", VersionID: "another-version"}); err != nil {
				t.Fatal(err)
			}
			wait := func(taskID task.ID) {
				t.Helper()
				if err := e.s.tasks.Wait(t.Context(), taskID); err != nil {
					t.Fatal(err)
				}
			}
			wait(e.s.InstallGame(req))
			dir := filepath.Join(e.root, "versions", id)
			raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
			if err != nil || !bytes.Contains(raw, []byte("extraField")) {
				t.Fatalf("installed profile %s: %v", raw, err)
			}
			if _, err := os.Stat(filepath.Join(dir, ".incomplete")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("completed layer marker: %v", err)
			}
			if n := e.w.requestsFor(t, e.w.release.Client); n != 1 {
				t.Fatalf("downloaded vanilla client %d times", n)
			}
			in, err := e.s.instances.Get(t.Context(), id+"-2")
			if err != nil || !in.Isolated || in.Name != req.InstanceName || in.VersionID != id {
				t.Fatalf("instance %+v, %v", in, err)
			}
			req.InstanceName = "reinstall"
			wait(e.s.InstallGame(req))
			list, err := e.s.Instances(t.Context())
			if err != nil || len(list) != 2 {
				t.Fatalf("reinstall duplicated instance: %v, %v", list, err)
			}
			if err := os.Remove(filepath.Join(e.root, filepath.FromSlash(lib.Path))); err != nil {
				t.Fatal(err)
			}
			wait(e.s.Launch(in.ID))
			exits := e.rec.waitFor(t, "loader game exit", func(ev event.Event) bool { return ev.Kind == event.GameExited })
			if !cleanExit(exits[len(exits)-1]) {
				t.Fatalf("loader launch: %+v", exits[len(exits)-1])
			}
			var run gameRun
			readJSON(t, filepath.Join(dir, "fakejava-run.json"), &run)
			if run.MainClass != "test.Loader" {
				t.Fatalf("launched %s", run.MainClass)
			}
			checkFiles(t, e.root, []fakeFile{lib})
			after, err := os.ReadFile(filepath.Join(dir, id+".json"))
			if err != nil || !bytes.Equal(raw, after) {
				t.Fatalf("repair changed raw child profile: %v", err)
			}
			wait(e.s.InstallGame(InstallRequest{GameVersion: game}))
			vanilla, err := e.s.instances.Get(t.Context(), game)
			if err != nil || !vanilla.Isolated || vanilla.Name != game {
				t.Fatalf("vanilla instance %+v err=%v", vanilla, err)
			}
		})
	}
}

type testProcessorProvider struct {
	modloader.Provider
	plan func(modloader.PlanRequest) (*modloader.Result, error)
}

func (p testProcessorProvider) Plan(_ context.Context, r modloader.PlanRequest) (*modloader.Result, error) {
	return p.plan(r)
}

func TestIntegrationInstallGameProcessors(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	game := e.w.release.ID
	req := InstallRequest{GameVersion: game, Loader: modloader.Forge, LoaderVersion: "test"}
	id := modloader.VersionID(game, modloader.Version{Loader: req.Loader, Version: req.LoaderVersion})
	dir := filepath.Join(e.root, "versions", id)
	var temp string
	badOutput := true
	e.s.providers[req.Loader] = testProcessorProvider{plan: func(r modloader.PlanRequest) (*modloader.Result, error) {
		temp = r.TempDir
		jar := filepath.Join(temp, "处理器.jar")
		err := os.WriteFile(jar, zipBytes(t, map[string]string{"META-INF/MANIFEST.MF": "Manifest-Version: 1.0\r\nMain-Class: test.Pro\r\n cessor\r\n\r\n", "test/Processor.class": "fake class"}), 0644)
		if err != nil {
			return nil, err
		}
		already := filepath.Join(temp, "verified")
		data := []byte("ready")
		if err := os.WriteFile(already, data, 0644); err != nil {
			return nil, err
		}
		steps := []modloader.Processor{
			{Jar: filepath.Join(temp, "skipped.jar"), Outputs: map[string]string{already: sha1Hex(data)}},
			{Jar: jar, Args: []string{"--input", filepath.Join(temp, "data", "client.lzma")}},
		}
		if badOutput {
			steps[1].Outputs = map[string]string{filepath.Join(temp, "missing"): sha1Hex(data)}
		}
		raw, err := json.Marshal(map[string]string{"id": r.VersionID, "inheritsFrom": r.GameVersion, "mainClass": "test.Loader"})
		return &modloader.Result{VersionID: r.VersionID, VersionJSON: raw, Processors: steps}, err
	}}
	if err := e.s.tasks.Wait(t.Context(), e.s.InstallGame(req)); err == nil {
		t.Fatal("accepted missing processor output")
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed task retained temp dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".incomplete")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.instances.Get(t.Context(), id); !errors.Is(err, instance.ErrNotFound) {
		t.Fatalf("instance after failure: %v", err)
	}
	badOutput = false
	tid := e.s.InstallGame(req)
	if err := e.s.tasks.Wait(t.Context(), tid); err != nil {
		t.Fatal(err)
	}
	e.rec.waitFor(t, "processor task log", func(ev event.Event) bool {
		return ev.TaskID == string(tid) && ev.Kind == event.TaskLog && ev.Log != nil && ev.Log.Source == "loader-processor"
	})
	if _, err := os.Stat(filepath.Join(dir, ".incomplete")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marker after retry: %v", err)
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("successful task retained temp dir: %v", err)
	}
}
