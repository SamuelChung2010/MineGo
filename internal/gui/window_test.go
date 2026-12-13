package gui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestWindowControlsAndTaskEmptyAction(t *testing.T) {
	m := NewModel(nil)
	var minimized, closed int
	tt := ui.NewTester(func() { m.WindowView(func() { minimized++ }, func() { closed++ }) }, 960, 620)
	t.Cleanup(tt.Close)
	if _, ok := tt.AccessByRole(ui.RoleButton, "MineGo"); !ok {
		t.Fatal("sidebar lettering lost its accessible name")
	}
	for _, size := range [][2]float32{{960, 620}, {780, 520}, {1280, 720}} {
		tt.Resize(size[0], size[1])
		left, ok := tt.Find("最小化")
		right, ok2 := tt.Find("关闭窗口")
		if !ok || !ok2 || left.X+left.W > right.X || right.X+right.W > size[0] || right.Y != left.Y || right.H <= 0 {
			t.Fatalf("window controls at %v: %+v %+v", size, left, right)
		}
	}
	for range 2 {
		if err := tt.Click("MineGo"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(pageDuration / 4)
		if !tt.Animating() {
			t.Fatal("the dot did not animate on click")
		}
	}
	for _, label := range []string{"最小化", "任务", "前往版本列表", "设置", "任务", "启动", "关闭窗口"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		if label == "前往版本列表" && !tt.HasText("可安装版本") {
			t.Fatal("empty task action did not open the version list")
		}
	}
	if minimized != 1 || closed != 1 || !tt.HasText("还没有游戏版本") || tt.HasText("任务管理") {
		t.Fatalf("minimize=%d close=%d texts=%q", minimized, closed, tt.Texts())
	}
	tt.Advance(pageDuration + staggerCount*rowDelay)
	if tt.Animating() {
		t.Error("idle launcher still animating after navigation")
	}
	assertCleanTester(t, tt)
}
