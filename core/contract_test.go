package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Until their tasks wire them, the methods task #49 added answer
// ErrNotImplemented, and the ones that start work start a task that fails
// with CodeNotImplemented, so front ends can already call them.
func TestContractMethodsNotImplementedYet(t *testing.T) {
	s := newTestService(t)
	rec := record(t, s)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"Worlds": func() error {
			_, err := s.Worlds(ctx, "inst-1.20.1")
			return err
		},
		"SearchContent": func() error {
			_, err := s.SearchContent(ctx, content.Query{Type: content.Mod})
			return err
		},
		"ContentCategories": func() error {
			_, err := s.ContentCategories(ctx, content.Mod)
			return err
		},
		"ContentFiles": func() error {
			_, err := s.ContentFiles(ctx, content.Modrinth, content.Mod, "AANobbMI", "1.21.1", modloader.Fabric)
			return err
		},
		"Image": func() error {
			_, err := s.Image(ctx, "https://cdn.modrinth.com/data/AANobbMI/icon.png")
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s = %v, want ErrNotImplemented", name, err)
		}
	}

	for _, c := range []struct {
		name string
		id   task.ID
	}{
		{"安装 Sodium 0.6.5", s.InstallContent(ContentRequest{InstanceID: "inst-1.20.1", Type: content.Mod, File: content.File{DisplayName: "Sodium 0.6.5"}})},
		{"安装整合包 我的包", s.InstallModpack(ModpackRequest{Source: content.Modrinth, ProjectID: "1KVo5zza", FileID: "f1", InstanceName: "我的包"})},
	} {
		end := rec.waitEnd(t, c.id)
		if last := end[len(end)-1]; last.Kind != event.TaskFailed || last.Err == nil || last.Err.Code != CodeNotImplemented {
			t.Errorf("task %q ended with %+v, want %s", c.name, last, CodeNotImplemented)
		}
		if info := findTask(t, s, c.id); info.Name != c.name {
			t.Errorf("task name %q, want %q", info.Name, c.name)
		}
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
