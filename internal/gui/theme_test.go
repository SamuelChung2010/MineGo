package gui

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/SamuelChung2010/MineGo/core"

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
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{})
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

	// Light, saved, stays light in a new window under a dark system.
	if err := tt.Click("浅色"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "light saved", func() bool {
		got, _ := fc.Settings()
		return got.Theme == "light"
	})
	m2 := NewModel(fc)
	m2.LoadSync(t.Context())
	tt2 := ui.NewTester(m2.View, 1040, 680)
	defer tt2.Close()
	tt2.SetDark(true)
	if shownDark(tt2) {
		t.Fatal("saved light theme under a dark system: new window is dark")
	}
	assertCleanTester(t, tt)
	assertCleanTester(t, tt2)
}

func newGatedThemeHarness(t *testing.T, saveErr error) (*fakecore.FakeCore, *gatedLaunchAPI, *Model, *ui.Tester) {
	t.Helper()
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	g := &gatedLaunchAPI{API: fc, saveStarted: make(chan struct{}, 1), releaseSave: make(chan struct{}), saveErr: saveErr}
	m := NewModel(g)
	m.LoadSync(t.Context())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})
	return fc, g, m, tt
}

// Launching while the settings page saves a theme keeps that theme (PR #62
// review, round 2).
func TestLaunchDuringThemeSave(t *testing.T) {
	fc, g, m, tt := newGatedThemeHarness(t, nil)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	<-g.saveStarted
	m.SetPage(PageHome)
	tt.Frame()
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	close(g.releaseSave)
	waitUntil(t, tt, "launch", func() bool { return g.launched.Load() > 0 })
	if got, _ := fc.Settings(); got.Theme != "dark" {
		t.Fatalf("saved Theme = %q, want dark", got.Theme)
	}
	assertCleanTester(t, tt)
}

// failingSaveAPI holds each save until released and fails it while fail is
// set.
type failingSaveAPI struct {
	core.API
	started chan struct{}
	release chan struct{}
	fail    atomic.Bool
}

func (f *failingSaveAPI) SaveSettings(st settings.Settings) error {
	select {
	case f.started <- struct{}{}:
	default:
	}
	<-f.release
	if f.fail.Load() {
		return errors.New("disk full")
	}
	return f.API.SaveSettings(st)
}

// Two overlapping saves that both fail leave the saved theme as it was, and
// a launch after them keeps it (PR #62 review, round 3).
func TestThemeDoubleSaveFailureKeepsSavedTheme(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	api := &failingSaveAPI{API: fc, started: make(chan struct{}, 1), release: make(chan struct{})}
	api.fail.Store(true)
	m := NewModel(api)
	m.LoadSync(t.Context())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []string{"深色", "浅色"} {
		if err := tt.Click(choice); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("保存设置"); err != nil {
			t.Fatal(err)
		}
	}
	<-api.started
	close(api.release)
	waitUntil(t, tt, "saves failed", func() bool {
		return tt.HasText("保存失败：disk full")
	})

	api.fail.Store(false)
	m.SetPage(PageHome)
	tt.Frame()
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launch", func() bool { return len(fc.Tasks()) > 0 })
	if got, _ := fc.Settings(); got.Theme != "" {
		t.Fatalf("launch saved Theme = %q, want empty", got.Theme)
	}
	assertCleanTester(t, tt)
}

// Of two overlapping saves, the first written and the second failed: a
// launch after them keeps the first's theme (PR #62 review, round 4).
func TestThemeSaveThenFailureKeepsWrittenTheme(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	api := &failingSaveAPI{API: fc, started: make(chan struct{}, 1), release: make(chan struct{})}
	m := NewModel(api)
	m.LoadSync(t.Context())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	<-api.started
	if err := tt.Click("浅色"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	api.release <- struct{}{} // the first save is written
	<-api.started
	api.fail.Store(true)
	close(api.release) // the second fails
	waitUntil(t, tt, "second save failed", func() bool { return tt.HasText("保存失败：disk full") })
	if got, _ := fc.Settings(); got.Theme != "dark" {
		t.Fatalf("stored Theme = %q, want dark", got.Theme)
	}

	api.fail.Store(false)
	m.SetPage(PageHome)
	tt.Frame()
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launch", func() bool { return len(fc.Tasks()) > 0 })
	if got, _ := fc.Settings(); got.Theme != "dark" {
		t.Fatalf("launch saved Theme = %q, want dark", got.Theme)
	}
	assertCleanTester(t, tt)
}

// A save begun before the settings page's pending one keeps the theme
// written, which the page's may yet fail to replace; one begun after takes
// the pending theme (PR #62 review, round 5).
func TestWriteSettingsThemeOrder(t *testing.T) {
	fc := fakecore.New(fakecore.Options{})
	defer fc.Close()
	m := NewModel(fc)
	m.LoadSync(t.Context())
	st, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	st.Theme = "dark"
	if err := m.writeThemeSettings(1, st); err != nil {
		t.Fatal(err)
	}
	m.pendThemeSave(3, "light")
	for _, c := range []struct {
		seq  uint64
		want string
	}{{2, "dark"}, {4, "light"}} {
		if err := m.writeSettings(c.seq, st); err != nil {
			t.Fatal(err)
		}
		if got, _ := fc.Settings(); got.Theme != c.want {
			t.Errorf("save %d wrote Theme %q, want %q", c.seq, got.Theme, c.want)
		}
	}
}

// Choosing 跟随系统 and saving clears a saved theme: a new window follows
// the system again (PR #62 review).
func TestThemeFollowSystemRoundTrip(t *testing.T) {
	fc, _, tt := newThemedHarness(t, "dark")
	if !shownDark(tt) {
		t.Fatal("saved dark theme not applied")
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings saved", func() bool { return tt.HasText("设置已保存") })
	if got, _ := fc.Settings(); got.Theme != "" {
		t.Fatalf("saved Theme = %q, want empty (follow the system)", got.Theme)
	}

	m2 := NewModel(fc)
	m2.LoadSync(t.Context())
	tt2 := ui.NewTester(m2.View, 1040, 680)
	defer tt2.Close()
	tt2.SetDark(false)
	if shownDark(tt2) {
		t.Fatal("follow the system, light system: window is dark")
	}
	tt2.SetDark(true)
	if !shownDark(tt2) {
		t.Fatal("follow the system, dark system: window is not dark")
	}
	assertCleanTester(t, tt)
	assertCleanTester(t, tt2)
}

// Launching saves the settings, but not a theme being previewed (PR #62
// review): only the settings page saves it.
func TestLaunchKeepsSavedTheme(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{})
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	m.SetPage(PageHome)
	tt.Frame()
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launch task started", func() bool { return len(fc.Tasks()) > 0 })
	if got, _ := fc.Settings(); got.Theme != "" {
		t.Fatalf("launch saved Theme = %q, want the saved one (empty)", got.Theme)
	}
	assertCleanTester(t, tt)
}

// A chosen theme keeps the desktop's text size and contrast (PR #62 review).
func TestThemeKeepsPreferences(t *testing.T) {
	_, m, tt := newWiredTestHarness(t, fakecore.Options{})
	tt.SetPreferences(ui.Preferences{TextScale: 1.5, HighContrast: true})
	// The system's dark theme, as the desktop's preferences have it.
	tt.SetDark(true)
	followed := tt.Image()
	// The same, chosen.
	m.themeMode.Set(2)
	tt.Frame()
	chosen := tt.Image()
	if !chosen.Bounds().Eq(followed.Bounds()) || string(chosen.Pix) != string(followed.Pix) {
		t.Fatal("chosen dark theme differs from the followed one under the same preferences")
	}
	// And preferences changed later reach the chosen theme too.
	tt.SetPreferences(ui.Preferences{})
	if string(tt.Image().Pix) == string(chosen.Pix) {
		t.Fatal("chosen theme did not follow changed preferences")
	}
	assertCleanTester(t, tt)
}

func newThemedHarness(t *testing.T, theme string) (*fakecore.FakeCore, *Model, *ui.Tester) {
	t.Helper()
	fc := fakecore.New(fakecore.Options{})
	t.Cleanup(func() { fc.Close() })
	st, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	st.Theme = theme
	if err := fc.SaveSettings(st); err != nil {
		t.Fatal(err)
	}
	m := NewModel(fc)
	m.LoadSync(t.Context())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)
	tt.Frame()
	return fc, m, tt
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
