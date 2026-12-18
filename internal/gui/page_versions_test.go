package gui

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

// The version list makes rows only near what the page shows, and makes more
// as the page scrolls. With a row made for every version of the manifest,
// each switch to and from the page held the main thread for about 0.3 s on
// Windows.
func TestVersionListMakesRowsNearView(t *testing.T) {
	avail := make([]meta.ManifestVersion, 1000)
	for i := range avail {
		avail[i] = meta.ManifestVersion{ID: fmt.Sprintf("v%04d", i), Type: "release", ReleaseTime: "2024-01-01T00:00:00Z"}
	}
	_, _, tt := newWiredTestHarness(t, fakecore.Options{
		InitialVersions: &core.VersionList{LatestRelease: avail[0].ID, Available: avail},
	})

	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("共 1000 个版本") {
		t.Fatalf("version count missing: %q", tt.Texts())
	}
	if _, ok := tt.Find("安装 v0000"); !ok {
		t.Fatalf("first version's row not made: %q", tt.Texts())
	}
	if _, ok := tt.Find("安装 v0999"); ok {
		t.Fatal("last of 1000 versions' row made while the page shows its top")
	}

	// About 70 DIPs a row: the end of 1000 rows is within 40 scrolls of
	// 2000 DIPs. Click fails, sending nothing, until the row shows.
	clicked := false
	for i := 0; i < 60 && !clicked; i++ {
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 2000)
		clicked = tt.Click("安装 v0999") == nil
	}
	if !clicked {
		t.Fatal("last version's row not shown after scrolling to the end of the page")
	}
	if err := tt.Click("开始安装"); err != nil {
		t.Fatal(err)
	}
	// Opening the task and returning should retain the list position.
	openActivity(t, tt)
	if err := tt.Click("返回上一页"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(pageDuration)
	if _, ok := tt.Find("进度 v0999"); !ok {
		t.Fatalf("lost the installation row on return: %q", tt.Texts())
	}
	if _, ok := tt.Find("安装 v0000"); ok {
		t.Fatal("the version list reset to the top")
	}
	assertCleanTester(t, tt)
}

func TestDeleteVersionConfirmationAndRefresh(t *testing.T) {
	for _, from := range []string{"下载", "切换版本"} {
		t.Run(from, func(t *testing.T) {
			fc, m, tt := newWiredTestHarness(t, fakecore.Options{})
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatalf("%s: %v, texts=%v", label, err, tt.Texts())
				}
			}
			click(from)
			click("删除 1.21.4")
			path := filepath.Join(m.baseSettings.GameRoot, "versions", "1.21.4")
			if !tt.HasText(path) || !tt.HasText("该版本的存档、模组、设置会一起删除") {
				t.Fatalf("missing warning for %q: %v", path, tt.Texts())
			}
			click("取消")
			if len(fc.Tasks()) != 0 {
				t.Fatal("cancel started deletion")
			}
			if from == "切换版本" {
				click(from)
			}
			click("删除 1.21.4")
			click("确认删除")
			waitUntil(t, tt, "delete task", func() bool { return m.page.Peek() == PageDownloads && tt.HasText("删除版本 1.21.4") })
			fc.StepAll()
			waitUntil(t, tt, "delete progress", func() bool { return tt.HasText("检查版本") })
			fc.StepAll()
			waitUntil(t, tt, "updated catalog", func() bool {
				return len(m.instances.Peek()) == 1 && len(m.installedVersions.Peek()) == 1 && m.selectedInstanceID.Peek() == "inst-1.20.1"
			})
			click("下载")
			if _, ok := tt.Find("删除 1.21.4"); ok {
				t.Fatal("deleted row still installed")
			}
			if _, ok := tt.Find("删除 1.20.1"); !ok {
				t.Fatal("unrelated row missing")
			}
			assertCleanTester(t, tt)
		})
	}
}

func TestDeleteInheritedAndLocalVersion(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{
		InitialVersions: &core.VersionList{
			Available: []meta.ManifestVersion{{ID: "base", Type: "release"}},
			Installed: []meta.InstalledVersion{
				{ID: "base", Complete: true},
				{ID: "pack", InheritsFrom: "base", Complete: true},
				{ID: "loader", InheritsFrom: "base", Complete: true},
			},
		},
		InitialInstances: []instance.Instance{{ID: "custom", Name: "Shared", VersionID: "base"}},
	})
	for _, from := range []string{"切换版本", "下载"} {
		if err := tt.Click(from); err != nil {
			t.Fatal(err)
		}
		a, ok := tt.AccessByRole(ui.RoleButton, "删除 base")
		if !ok || !a.Disabled || !tt.HasText("pack、loader") {
			t.Fatalf("missing disabled reason: %+v %q", a, tt.Texts())
		}
		if from == "切换版本" {
			tt.Key(0, ui.KeyEscape)
		}
	}
	if err := tt.Click("删除 pack"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("该版本的存档、模组、设置会一起删除") {
		t.Fatal("unexpected isolation warning")
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "local delete", func() bool { return m.page.Peek() == PageDownloads })
	fc.StepAll()
	fc.StepAll()
	waitUntil(t, tt, "pack removed", func() bool { return len(m.installedVersions.Peek()) == 2 })
	dismissToasts(tt) // "删除版本 pack 已完成"
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("以下版本继承了它：loader") || tt.HasText("pack") {
		t.Fatal(tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestDeleteVersionStaleRootAndTaskFailure(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{})
	for _, label := range []string{"下载", "删除 1.21.4"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.GameRoot += "-changed"
	if err := fc.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "root changed", func() bool { return tt.HasText("无法确认游戏目录") })
	if len(fc.Tasks()) != 0 {
		t.Fatal("deleted in another root")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if err := fc.SaveSettings(m.baseSettings); err != nil {
		t.Fatal(err)
	}
	// Simulate an obsolete row from a previous catalog refresh.
	m.installedVersions.Set([]meta.InstalledVersion{{ID: "1.12.2", Complete: true}})
	tt.Frame()
	for _, label := range []string{"删除 1.12.2", "确认删除"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, tt, "task page", func() bool { return m.page.Peek() == PageDownloads })
	fc.StepAll()
	waitUntil(t, tt, "failure reason", func() bool { return tt.HasText("未找到已安装版本 1.12.2") })
	waitUntil(t, tt, "catalog reconciled after failure", func() bool {
		return len(m.installedVersions.Peek()) == 2 && m.installedVersions.Peek()[0].ID == "1.21.4"
	})
	assertCleanTester(t, tt)
}

func largeVersionCatalog() *core.VersionList {
	available := make([]meta.ManifestVersion, 1000)
	for i := range available {
		available[i] = meta.ManifestVersion{ID: fmt.Sprintf("v%04d", i), Type: "release", ReleaseTime: "2024-01-01T00:00:00Z"}
	}
	local := make([]meta.InstalledVersion, 300)
	for i := range local {
		local[i] = meta.InstalledVersion{ID: fmt.Sprintf("local%04d", i), Type: "release", Complete: true}
	}
	return &core.VersionList{LatestRelease: available[0].ID, Available: available, Installed: local}
}

// Match the #108 evaluation. Report medians without a machine-dependent deadline.
func TestVersionPageEntry(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true, InitialVersions: largeVersionCatalog()})
	defer fc.Close()
	m := NewModel(fc)
	m.LoadSync(context.Background())
	tt := ui.NewTester(m.View, 960, 620)
	defer tt.Close()
	var times, allocs []float64
	for i := -1; i < 11; i++ {
		tt.Advance(time.Second)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		if err := tt.Click("下载"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		if !tt.HasText("共 1000 个版本") || len(m.installedVersions.Peek()) != 300 || !tt.HasText("local0000") {
			t.Fatal("incomplete catalog")
		}
		if i >= 0 {
			times = append(times, elapsed.Seconds()*1000)
			allocs = append(allocs, float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
		}
		tt.Advance(2 * time.Second)
		if err := tt.Click("启动"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	slices.Sort(times)
	slices.Sort(allocs)
	t.Logf("1000 online + 300 local: %.2f ms [%.2f–%.2f], %.3f MiB [%.3f–%.3f]", times[5], times[0], times[10], allocs[5], allocs[0], allocs[10])
	assertCleanTester(t, tt)
}

func TestLocalVersionLists(t *testing.T) {
	catalog := largeVersionCatalog()
	for i := 1; i <= 16; i++ {
		catalog.Installed[i].InheritsFrom = "LOCAL0000"
	}
	_, m, tt := newWiredTestHarness(t, fakecore.Options{InitialVersions: catalog})
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Advance(pageDuration)
	}
	click("下载")
	made := 0
	for _, label := range tt.Texts() {
		if strings.HasPrefix(label, "删除 local") {
			made++
		}
	}
	if made == 0 || made > 40 || tt.HasExactText("local0299") || tt.HasExactText("v0000") {
		t.Fatalf("unexpected initial rows: %d %q", made, tt.Texts())
	}
	a, ok := tt.AccessByRole(ui.RoleButton, "删除 local0000")
	if !ok || !a.Disabled {
		t.Fatalf("parent delete: %+v", a)
	}
	var reason string
	for _, label := range tt.Texts() {
		if strings.HasPrefix(label, "无法删除，以下版本继承了它：local0001、") {
			reason = label
		}
	}
	r, found := tt.Find(reason)
	next, shown := tt.Find("local0001")
	if reason == "" || !found || !shown || r.Y+r.H > next.Y || r.H < next.H {
		t.Fatalf("reason %q %+v next %+v", reason, r, next)
	}
	m.versionSearch.Set(" LOCAL0299 ")
	tt.Frame()
	if !tt.HasExactText("local0299") || tt.HasExactText("local0000") {
		t.Fatal(tt.Texts())
	}
	m.versionFilter.Set(1)
	tt.Frame()
	if tt.HasExactText("local0299") {
		t.Fatal("local row survived filter")
	}
	m.versionSearch.Set("")
	m.versionFilter.Set(0)
	tt.Frame()
	tt.Advance(pageDuration)
	scroll := func(dy float32) { tt.Scroll(ui.Point{X: 700, Y: 400}, 0, dy); tt.Frame() }
	for i := 0; i < 100; i++ {
		last, ok := tt.Find("删除 local0299")
		first, online := tt.Find("安装 v0000")
		if ok && online && last.Y > 60 && first.Y+first.H < 620 {
			if last.Y+last.H > first.Y || tt.HasExactText("local0000") || tt.HasExactText("v0999") {
				t.Fatalf("local %+v online %+v", last, first)
			}
			break
		}
		if i == 99 {
			t.Fatalf("missed boundary: %q", tt.Texts())
		}
		scroll(240)
	}
	click("启动")
	click("下载")
	if !tt.HasExactText("local0299") {
		t.Fatal("lost position on return")
	}
	for i := 0; i < 60 && !tt.HasExactText("v0999"); i++ {
		scroll(2000)
	}
	if !tt.HasExactText("v0999") || tt.HasExactText("local0299") || tt.HasExactText("v0000") {
		t.Fatal(tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestLocalVersionTabAndDialog(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true, InitialVersions: largeVersionCatalog()})
	defer fc.Close()
	m := NewModel(fc)
	m.LoadSync(context.Background())
	position := ui.NewScrollState()
	tt := ui.NewTester(func() { pageScroll(position, m.versionsPage) }, 960, 620)
	defer tt.Close()
	tt.Advance(pageDuration)
	if err := tt.Focus("搜索版本"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10 && !tt.Focused("删除 local0000"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	for i := 0; i <= 20; i++ {
		label := fmt.Sprintf("删除 local%04d", i)
		tt.Advance(pageDuration)
		r, ok := tt.Find(label)
		if !ok || !tt.Focused(label) || r.Y < 0 || r.Y+r.H > 620 {
			t.Fatalf("Tab missed %s: %+v focused=%v", label, r, tt.Focused(label))
		}
		if i < 20 {
			tt.Key(0, ui.KeyTab)
		}
	}
	if err := tt.Click("删除 local0020"); err != nil {
		t.Fatal(err)
	}
	// A modal consumes wheel events. Move the underlying page explicitly.
	position.ScrollTo(0, 10000)
	tt.Frame()
	tt.Advance(pageDuration)
	if tt.HasExactText("local0020") || !tt.HasExactText("确定删除版本 local0020？") {
		t.Fatal(tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestVersionInheritanceMemo(t *testing.T) {
	m := NewModel(nil)
	m.installedVersions.Set([]meta.InstalledVersion{{ID: "k", InheritsFrom: "K"}, {ID: "one", InheritsFrom: "K"}, {ID: "two", InheritsFrom: "K"}})
	tt := ui.NewTester(func() {
		deletion := m.versionDeletion()
		deletion.versionDeleteReason("k")
	}, 400, 200)
	defer tt.Close()
	if !tt.HasExactText("无法删除，以下版本继承了它：one、two") {
		t.Fatal(tt.Texts())
	}
	m.installedVersions.Set([]meta.InstalledVersion{{ID: "two", InheritsFrom: "K"}})
	tt.Frame()
	if !tt.HasExactText("无法删除，以下版本继承了它：two") {
		t.Fatal(tt.Texts())
	}
	m.installedVersions.Set([]meta.InstalledVersion{{ID: "k", InheritsFrom: "K"}})
	tt.Frame()
	if tt.HasText("无法删除") {
		t.Fatal(tt.Texts())
	}
	assertCleanTester(t, tt)
}
