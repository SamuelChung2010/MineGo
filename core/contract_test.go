package core

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/modloader"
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

// Until their tasks wire them, the methods task #49 added answer
// ErrNotImplemented, and the ones that start work start a task that fails
// with CodeNotImplemented, so front ends can already call them.
func TestContractMethodsNotImplementedYet(t *testing.T) {
	s := newTestService(t)
	rec := record(t, s)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"LoaderVersions": func() error {
			_, err := s.LoaderVersions(ctx, modloader.Fabric, "1.21.1")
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
		{"安装 Minecraft 1.20.1 Fabric 0.16.10", s.InstallGame(InstallRequest{GameVersion: "1.20.1", Loader: modloader.Fabric, LoaderVersion: "0.16.10"})},
		{"安装 Minecraft 1.21.1", s.InstallGame(InstallRequest{GameVersion: "1.21.1"})},
		{"安装整合包 我的包", s.InstallModpack(ModpackRequest{Path: "pack.mrpack", InstanceName: "我的包"})},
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
