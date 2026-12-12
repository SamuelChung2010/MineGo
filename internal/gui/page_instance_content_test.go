package gui

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

func TestInstanceContentPage(t *testing.T) {
	const id = "local"
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{
		InitialInstances: []instance.Instance{{ID: id, Name: "示例", VersionID: "1.21.4"}},
		InitialWorlds:    map[string][]string{id: {"生存", "创造"}},
	})
	install := func(typ content.ProjectType, world, name, title string) {
		task := fc.InstallContent(core.ContentRequest{InstanceID: id, Type: typ, World: world, File: content.File{
			FileName: name, DisplayName: title, VersionNumber: "1.2.3", URL: "demo",
		}})
		for fc.Step(task) {
		}
	}
	install(content.Mod, "", "a.jar", "示例模组")
	install(content.Shader, "", "light.zip", "光影 A")
	install(content.ResourcePack, "", "pack.zip", "")
	install(content.Datapack, "生存", "data.zip", "生存数据")
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v (%q)", label, err, tt.Texts())
		}
	}
	shown := func(text string) {
		t.Helper()
		waitUntil(t, tt, text, func() bool { return tt.HasExactText(text) })
	}
	click("管理内容")
	shown("此目录为所有未隔离版本共用")
	shown("示例模组")
	shown("1.2.3")
	shown("a.jar")
	clearAndType(t, tt, "搜索已安装内容", "missing")
	shown("没有匹配的内容")
	clearAndType(t, tt, "搜索已安装内容", "A.JAR")
	shown("a.jar")
	clearAndType(t, tt, "搜索已安装内容", "")
	click("切换 a.jar")
	shown("a.jar.disabled")
	shown("已禁用")
	click("切换 a.jar.disabled")
	shown("a.jar")
	click("删除 a.jar")
	shown("确认删除？")
	click("取消")
	shown("a.jar")
	click("删除 a.jar")
	click("确认删除")
	shown("此目录中暂无内容")
	if files, err := fc.InstalledContent(t.Context(), id, content.Mod, ""); err != nil || len(files) != 0 {
		t.Fatalf("after delete = %v, %v", files, err)
	}
	click("光影")
	shown("light.zip")
	click("资源包")
	shown("pack.zip")
	click("数据包")
	shown("请先选择世界")
	if tt.HasText("data.zip") {
		t.Fatal("data shown before picking a world")
	}
	click("选择世界")
	click("生存")
	shown("data.zip")
	click("选择世界")
	click("创造")
	shown("此目录中暂无内容")
	install(content.Datapack, "创造", "new.zip", "新数据")
	click("刷新")
	shown("new.zip")
	click("模组")
	shown("此目录中暂无内容")
	click("返回启动页")
	shown("启动游戏")
	assertCleanTester(t, tt)
}

func TestInstanceContentConflict(t *testing.T) {
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{})
	const id = "inst-1.21.4"
	install := func() {
		task := fc.InstallContent(core.ContentRequest{InstanceID: id, Type: content.Mod, File: content.File{
			FileName: "example.jar", URL: "demo",
		}})
		for fc.Step(task) {
		}
	}
	install()
	if err := fc.SetContentEnabled(t.Context(), id, content.Mod, "", "example.jar", false); err != nil {
		t.Fatal(err)
	}
	install()
	if err := tt.Click("管理内容"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "both names", func() bool { return tt.HasExactText("共 2 项") })
	if tt.HasText("此目录为所有未隔离版本共用") {
		t.Fatal("shared warning for an isolated instance")
	}
	if err := tt.Click("切换 example.jar.disabled"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "collision", func() bool { return tt.HasText("目标名称已存在") })
	if !tt.HasExactText("已禁用") || !tt.HasExactText("已启用") {
		t.Fatalf("unexpected switches after conflict: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

type fakeContentDirectoryAPI struct{ *fakecore.FakeCore }

func (f fakeContentDirectoryAPI) ContentDirectory(ctx context.Context, id string, typ content.ProjectType, world string) (string, error) {
	path, err := f.FakeCore.ContentDirectory(ctx, id, typ, world)
	if err != nil {
		return "", err
	}
	// Stop before the native shell, which needs a running MyGo app.
	return "", fmt.Errorf("test shell: %s for %s/%s/%s", path, id, typ, world)
}

func TestInstanceContentOpenFolder(t *testing.T) {
	in := instance.Instance{ID: "profile", Name: "测试实例", VersionID: "1.21.4"}
	const world = "测试存档"
	cfg := settings.Defaults()
	cfg.GameRoot = t.TempDir()
	save := filepath.Join(cfg.GameRoot, "saves", world)
	if err := os.MkdirAll(save, 0o755); err != nil {
		t.Fatal(err)
	}
	fc := fakecore.New(fakecore.Options{
		InitialSettings:  &cfg,
		InitialInstances: []instance.Instance{in},
		InitialWorlds:    map[string][]string{in.ID: {world}},
	})
	t.Cleanup(fc.Close)
	m := NewModel(fakeContentDirectoryAPI{fc})
	m.instances.Set([]instance.Instance{in})
	m.selectedInstanceID.Set(in.ID)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("管理内容")
	click("数据包")
	waitUntil(t, tt, "world list", func() bool { return tt.HasExactText("请先选择世界") })
	click("选择世界")
	click(world)
	waitUntil(t, tt, "content list", func() bool { return tt.HasExactText("此目录中暂无内容") })
	click("打开文件夹")
	waitUntil(t, tt, "folder request", func() bool {
		return tt.HasExactText(fmt.Sprintf("无法打开文件夹：test shell: /fake-content for %s/%s/%s", in.ID, content.Datapack, world))
	})
	if _, err := os.Stat(filepath.Join(save, "datapacks")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fake Core touched the content directory: %v", err)
	}
	assertCleanTester(t, tt)
}

// Exercise the real facade and stores without loading the online manifest.
func TestIntegrationInstanceContent(t *testing.T) {
	api, err := core.New(core.Deps{
		Platform: platform.Current(),
		Paths:    core.Paths{Data: t.TempDir(), Cache: t.TempDir()},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings.Defaults()
	cfg.GameRoot = t.TempDir()
	if err := api.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	in := instance.Instance{ID: "profile", Name: "测试实例", VersionID: "fabric-test", Isolated: true}
	if err := api.SaveInstance(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(cfg.GameRoot, "mods", "sample.jar")
	isolated := filepath.Join(cfg.GameRoot, "versions", in.VersionID, "mods", "sample.jar")
	for _, path := range []string{shared, isolated} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(f)
		entry, err := z.Create("fabric.mod.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(`{"name":"Local sample","version":"2.1"}`)); err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(z.Close(), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	m := NewModel(api)
	m.instances.Set([]instance.Instance{in})
	m.selectedInstanceID.Set(in.ID)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("管理内容")
	waitUntil(t, tt, "metadata", func() bool { return tt.HasExactText("Local sample") && tt.HasExactText("2.1") })
	click("切换 sample.jar")
	waitUntil(t, tt, "disabled", func() bool { return tt.HasExactText("sample.jar.disabled") })
	if _, err := os.Stat(isolated + ".disabled"); err != nil {
		t.Fatal(err)
	}
	click("切换 sample.jar.disabled")
	waitUntil(t, tt, "enabled", func() bool { return tt.HasExactText("sample.jar") })
	click("删除 sample.jar")
	click("确认删除")
	waitUntil(t, tt, "empty folder", func() bool { return tt.HasExactText("此目录中暂无内容") })
	for _, path := range []string{isolated, isolated + ".disabled"} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected path %q: %v", path, err)
		}
	}
	if _, err := os.Stat(shared); err != nil {
		t.Fatal(err)
	}

	save := filepath.Join(cfg.GameRoot, "versions", in.VersionID, "saves", "世界")
	active := filepath.Join(save, "datapacks")
	pack := filepath.Join(active, "example")
	if err := os.MkdirAll(pack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(save, "level.dat"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(pack, "pack.mcmeta")
	if err := os.WriteFile(meta, []byte(`{"pack":{"description":"Local folder","pack_format":61}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	click("数据包")
	waitUntil(t, tt, "world list", func() bool { return tt.HasExactText("请先选择世界") })
	click("选择世界")
	click("世界")
	waitUntil(t, tt, "pack metadata", func() bool { return tt.HasExactText("Local folder") })
	click("切换 example")
	waitUntil(t, tt, "disabled folder", func() bool {
		return tt.HasExactText("example.disabled") && tt.HasExactText("已禁用")
	})
	if entries, err := os.ReadDir(active); err != nil || len(entries) != 0 {
		t.Fatalf("game-visible packs = %v, %v", entries, err)
	}
	click("切换 example.disabled")
	waitUntil(t, tt, "restored folder", func() bool {
		return tt.HasExactText("example") && tt.HasExactText("已启用")
	})
	if _, err := os.Stat(meta); err != nil {
		t.Fatal(err)
	}
	assertCleanTester(t, tt)
}
