package gui

import (
	"fmt"
	"testing"

	"github.com/SamuelChung2010/MineGo/core"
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
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	foundProgress := false
	for i := 0; i < 60 && !foundProgress; i++ {
		tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 2000)
		_, foundProgress = tt.Find("进度 v0999")
	}
	if !foundProgress {
		t.Fatal("the last version's row did not show its install progress after scrolling")
	}
	assertCleanTester(t, tt)
}
