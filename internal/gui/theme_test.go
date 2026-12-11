package gui

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

// shownDark reports whether the window paints a dark background, read at a
// point of the content area outside any card.
func shownDark(tt *ui.Tester) bool {
	img := tt.Image()
	b := img.Bounds()
	r, g, bl, _ := img.At(b.Max.X-3, b.Max.Y-3).RGBA()
	return (r+g+bl)/3 < 0x8000
}

func TestThemeToggle(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{})
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("外观") {
		t.Fatalf("appearance card missing: %q", tt.Texts())
	}

	// Dark applies at once and is saved with the other settings.
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !shownDark(tt) {
		t.Fatal("dark mode: window is not dark")
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings saved", func() bool { return tt.HasText("设置已保存") })
	if got, _ := fc.Settings(); got.Theme != "dark" {
		t.Fatalf("saved Theme = %q, want dark", got.Theme)
	}

	// Light wins over a dark system appearance.
	if err := tt.Click("浅色"); err != nil {
		t.Fatal(err)
	}
	tt.SetDark(true)
	if shownDark(tt) {
		t.Fatal("light mode under a dark system: window is dark")
	}

	// Reset brings back the saved choice.
	if err := tt.Click("重置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings reset", func() bool { return tt.HasText("已恢复当前设置") })
	tt.Frame()
	if !shownDark(tt) {
		t.Fatal("after reset: window is not dark")
	}

	// Following the system tracks its appearance again.
	m.themeMode.Set(0)
	tt.SetDark(false)
	if shownDark(tt) {
		t.Fatal("system mode, light system: window is dark")
	}
	tt.SetDark(true)
	if !shownDark(tt) {
		t.Fatal("system mode, dark system: window is not dark")
	}
	m.themeMode.Set(1)
	tt.Frame()
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings saved", func() bool {
		got, _ := fc.Settings()
		return got.Theme == "light"
	})
	assertCleanTester(t, tt)
}

func TestThemeAppliedAtStart(t *testing.T) {
	fc := fakecore.New(fakecore.Options{})
	defer fc.Close()
	st, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	st.Theme = "dark"
	if err := fc.SaveSettings(st); err != nil {
		t.Fatal(err)
	}
	m := NewModel(fc)
	m.LoadSync(t.Context())
	tt := ui.NewTester(m.View, 1040, 680)
	defer tt.Close()
	tt.Frame()
	if !shownDark(tt) {
		t.Fatal("saved dark theme not applied at start")
	}
	assertCleanTester(t, tt)
}

func TestThemeModeOf(t *testing.T) {
	for name, want := range map[string]int{"": 0, "light": 1, "dark": 2, "sepia": 0} {
		if got := themeModeOf(name); got != want {
			t.Errorf("themeModeOf(%q) = %d, want %d", name, got, want)
		}
	}
	var st settings.Settings
	for mode, name := range themeNames {
		st.Theme = name
		if themeModeOf(st.Theme) != mode {
			t.Errorf("round trip of mode %d failed", mode)
		}
	}
}
