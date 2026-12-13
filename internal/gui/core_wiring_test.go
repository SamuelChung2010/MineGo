package gui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

// Tests for wiring the GUI to Core (task #11): what Core does differently
// from Fake Core's defaults, and the PR #20 and PR #27 review follow-ups.

func launchDisabled(t *testing.T, tt *ui.Tester) bool {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleButton, "启动游戏")
	if !ok {
		t.Fatalf("no launch button: %q", tt.Texts())
	}
	return a.Disabled
}

// PR #20 follow-up: when the settings cannot be read, the user sees why
// (launching stays disabled) and can read them again.
func TestSettingsReadErrorShowsReasonAndRetry(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true, SettingsErr: errors.New("permission denied")})
	t.Cleanup(fc.Close)
	m := NewModel(fc)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	m.RefreshAsync(ctx, m.Post)
	waitUntil(t, tt, "the read error", func() bool {
		return tt.HasText("读取设置失败：permission denied")
	})
	if !launchDisabled(t, tt) {
		t.Error("launch enabled without settings")
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("读取设置失败：permission denied") {
		t.Errorf("settings page does not say why: %q", tt.Texts())
	}

	fc.SetSettingsErr(nil)
	if err := tt.Click("重新读取设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings loaded on retry", func() bool {
		return m.settingsLoaded.Peek() && !tt.HasText("读取设置失败")
	})
	if _, ok := tt.Find("重新读取设置"); ok {
		t.Error("retry still offered after the settings loaded")
	}
	if err := tt.Click("启动"); err != nil {
		t.Fatal(err)
	}
	if launchDisabled(t, tt) {
		t.Errorf("launch still disabled after the settings loaded: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// corruptOnceAPI reports, on the first read, that Core replaced a corrupt
// settings file with the settings it returns, as core.API does.
type corruptOnceAPI struct {
	core.API
	reported atomic.Bool
}

func (c *corruptOnceAPI) Settings() (settings.Settings, error) {
	st, err := c.API.Settings()
	if err == nil && c.reported.CompareAndSwap(false, true) {
		return st, fmt.Errorf("settings: backed up the file: %w", settings.ErrCorrupt)
	}
	return st, err
}

// A corrupt settings file loads Core's defaults and says so; saving clears it.
func TestCorruptSettingsLoadWithNotice(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	t.Cleanup(fc.Close)
	m := NewModel(&corruptOnceAPI{API: fc})
	m.LoadSync(context.Background())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)

	if !tt.HasText("设置文件已损坏，已恢复默认设置") || launchDisabled(t, tt) {
		t.Fatalf("want the notice and launch enabled: %q", tt.Texts())
	}
	if _, ok := tt.Find("重新读取设置"); ok {
		t.Error("retry offered although settings loaded")
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "saved, notice cleared", func() bool {
		return tt.HasText("设置已保存") && !tt.HasText("设置文件已损坏")
	})
	assertCleanTester(t, tt)
}

// Core's default settings name no game directory, and Install and Launch
// need one: the GUI fills in the default and saves it, on both load paths.
func TestEmptyGameRootGetsDefault(t *testing.T) {
	const root = "C:/Users/Steve/AppData/Roaming/MineGo/.minecraft"
	noRoot := &settings.Settings{Schema: settings.SchemaVersion, Network: netx.Config{ProxyMode: netx.ProxySystem}}

	t.Run("LoadSync", func(t *testing.T) {
		fc := fakecore.New(fakecore.Options{ManualStep: true, InitialSettings: noRoot})
		t.Cleanup(fc.Close)
		m := NewModel(fc)
		m.SetDefaultGameRoot(root)
		m.LoadSync(context.Background())
		if st, _ := fc.Settings(); st.GameRoot != root || m.gameRoot.Peek() != root {
			t.Errorf("saved %q, shown %q; want %q", st.GameRoot, m.gameRoot.Peek(), root)
		}
	})

	t.Run("RefreshAsync", func(t *testing.T) {
		fc := fakecore.New(fakecore.Options{ManualStep: true, InitialSettings: noRoot})
		t.Cleanup(fc.Close)
		m := NewModel(fc)
		m.SetDefaultGameRoot(root)
		tt := ui.NewTester(m.View, 1040, 680)
		t.Cleanup(tt.Close)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		m.RefreshAsync(ctx, m.Post)
		waitUntil(t, tt, "the default saved", func() bool {
			st, _ := fc.Settings()
			return st.GameRoot == root
		})
		if err := tt.Click("设置"); err != nil {
			t.Fatal(err)
		}
		if m.gameRoot.Peek() != root {
			t.Errorf("settings page shows %q, want %q", m.gameRoot.Peek(), root)
		}
		assertCleanTester(t, tt)
	})
}

// Core reports a game under its own session ID ("g1"), publishes
// game.started before the launch task finishes, and game.exited after. The
// launch card follows the game; no task row appears for it.
func TestGameSessionDrivesLaunchCard(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	t.Cleanup(fc.Close)
	m := NewModel(fc)
	m.LoadSync(context.Background())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)

	launch := func() string {
		t.Helper()
		if err := tt.Click("启动游戏"); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, tt, "the launch task", func() bool { return m.lastLaunchTaskID.Peek() != "" })
		return m.lastLaunchTaskID.Peek()
	}

	id := launch()
	m.Apply([]event.Event{{Kind: event.TaskProgress, TaskID: id, Name: "启动 inst-1.21.4", Stage: "download",
		Progress: event.Progress{Bytes: 10, BytesTotal: 40}}})
	tt.Frame()
	if !tt.HasText("正在启动：下载游戏文件") {
		t.Errorf("stage not shown: %q", tt.Texts())
	}

	m.Apply([]event.Event{
		{Kind: event.GameStarted, TaskID: "g1", Name: "原版 1.21.4"},
		{Kind: event.TaskFinished, TaskID: id, Name: "启动 inst-1.21.4", Stage: "launch"},
		{Kind: event.GameLog, TaskID: "g1", Log: &event.LogLine{Source: "game", Text: "Sound engine started"}},
	})
	tt.Frame()
	if !tt.HasText("游戏运行中") || !tt.HasText("Sound engine started") || !tt.HasText("运行中") {
		t.Errorf("game not shown as running: %q", tt.Texts())
	}
	if !launchDisabled(t, tt) {
		t.Error("launch enabled while the game runs")
	}
	if _, ok := tt.Find("取消启动"); ok {
		t.Error("cancel offered while the game runs: the launch is over")
	}
	for _, r := range m.tasks.Peek() {
		if r.ID == "g1" {
			t.Errorf("game session listed as a task: %+v", r)
		}
	}

	m.Apply([]event.Event{{Kind: event.GameExited, TaskID: "g1", Name: "原版 1.21.4", Message: "exit status 0"}})
	tt.Frame()
	if !tt.HasText("游戏已正常退出") || !tt.HasText("exit status 0") || !tt.HasText("已完成") || launchDisabled(t, tt) {
		t.Errorf("clean exit not shown: %q", tt.Texts())
	}

	// A crash, while another game's exit is ignored.
	launch()
	m.Apply([]event.Event{
		{Kind: event.GameStarted, TaskID: "g2", Name: "原版 1.21.4"},
		{Kind: event.TaskFinished, TaskID: m.lastLaunchTaskID.Peek()},
		{Kind: event.GameExited, TaskID: "g1", Message: "exit status 0"},
	})
	tt.Frame()
	if m.launchState.Peek() != "playing" {
		t.Fatalf("state %q after another game's exit, want playing", m.launchState.Peek())
	}
	m.Apply([]event.Event{{Kind: event.GameExited, TaskID: "g2", Message: "exit status 1",
		Err: &event.ErrorInfo{Code: "launch.exited", Message: "game exited with exit status 1"}}})
	tt.Frame()
	if !tt.HasText("游戏异常退出（exit status 1）") || !tt.HasText("异常退出") || launchDisabled(t, tt) {
		t.Errorf("crash not shown: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// On a first run there is no instance: the home page offers the latest
// release, and creating it makes it the selected one.
func TestFirstRunCreatesLatestReleaseInstance(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true, InitialInstances: []instance.Instance{}})
	t.Cleanup(fc.Close)
	m := NewModel(fc)
	m.LoadSync(context.Background())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)

	if !tt.HasText("添加 1.21.4") || !tt.HasText("还没有游戏版本") || !launchDisabled(t, tt) {
		t.Fatalf("first-run home page: %q", tt.Texts())
	}
	if err := tt.Click("添加最新正式版"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "the instance selected", func() bool {
		return m.selectedInstanceID.Peek() == "1.21.4" && !launchDisabled(t, tt)
	})
	insts, err := fc.Instances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := instance.Instance{ID: "1.21.4", Name: "1.21.4", VersionID: "1.21.4", Isolated: true}
	if len(insts) != 1 || insts[0].ID != want.ID || insts[0].Name != want.Name || insts[0].VersionID != want.VersionID || !insts[0].Isolated {
		t.Errorf("instances = %+v, want [%+v]", insts, want)
	}
	if !tt.HasExactText("1.21.4") || tt.HasText("还没有游戏版本") {
		t.Errorf("selected instance not described: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// Core's Install creates no instance: the GUI adds one for an installed
// version, and "去启动" adds one for a version installed elsewhere.
func TestInstalledVersionsGetInstances(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{
		NoInstanceOnInstall: true,
		InitialInstances:    []instance.Instance{},
	})
	hasVersion := func(ver string) bool {
		insts, _ := fc.Instances(context.Background())
		for _, in := range insts {
			if in.VersionID == ver {
				return true
			}
		}
		return false
	}

	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("安装 1.12.2"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始安装"); err != nil {
		t.Fatal(err)
	}
	for fc.StepAll() > 0 {
	}
	waitUntil(t, tt, "an instance for 1.12.2", func() bool {
		return hasVersion("1.12.2") && len(m.instances.Peek()) == 1
	})

	// 1.20.1 is installed (Fake Core's default list) but has no instance.
	// Until its new instance is selected, launching would start 1.12.2's
	// (PR #37 review): launching waits.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("启动 1.20.1"); err != nil {
		t.Fatal(err)
	}
	if m.selectedInstanceID.Peek() != "1.20.1" && !launchDisabled(t, tt) {
		t.Errorf("launch enabled with %q selected while 1.20.1's instance is created", m.selectedInstanceID.Peek())
	}
	waitUntil(t, tt, "1.20.1 selected on the home page", func() bool {
		return m.page.Peek() == PageHome && m.selectedInstanceID.Peek() == "1.20.1"
	})
	if launchDisabled(t, tt) {
		t.Errorf("launch still disabled after 1.20.1 was selected: %q", tt.Texts())
	}
	if !hasVersion("1.20.1") {
		t.Error("no instance created for 1.20.1")
	}
	assertCleanTester(t, tt)
}

// gatedInstanceAPI holds Core for the PR #37 review tests: SaveInstance
// waits while holdSave is open, Versions while holdVersions is, Settings
// while holdSettings is, and once an instance is saved, failList makes the
// instance list unreadable. It records the instances it is asked to launch.
type gatedInstanceAPI struct {
	core.API
	mu           sync.Mutex
	holdSave     chan struct{}
	holdVersions chan struct{}
	holdSettings chan struct{}
	failList     bool
	saved        bool
	launched     []string
}

func (g *gatedInstanceAPI) gate(ctx context.Context, hold *chan struct{}) error {
	g.mu.Lock()
	ch := *hold
	g.mu.Unlock()
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *gatedInstanceAPI) SaveInstance(ctx context.Context, in instance.Instance) error {
	if err := g.gate(ctx, &g.holdSave); err != nil {
		return err
	}
	err := g.API.SaveInstance(ctx, in)
	g.mu.Lock()
	g.saved = g.saved || err == nil
	g.mu.Unlock()
	return err
}

func (g *gatedInstanceAPI) Versions(ctx context.Context) (*core.VersionList, error) {
	if err := g.gate(ctx, &g.holdVersions); err != nil {
		return nil, err
	}
	return g.API.Versions(ctx)
}

func (g *gatedInstanceAPI) Settings() (settings.Settings, error) {
	if err := g.gate(context.Background(), &g.holdSettings); err != nil {
		return settings.Settings{}, err
	}
	return g.API.Settings()
}

func (g *gatedInstanceAPI) Instances(ctx context.Context) ([]instance.Instance, error) {
	g.mu.Lock()
	fail := g.failList && g.saved
	g.mu.Unlock()
	if fail {
		return nil, errors.New("open instances.json: Access is denied")
	}
	return g.API.Instances(ctx)
}

func (g *gatedInstanceAPI) Launch(instanceID string) task.ID {
	g.mu.Lock()
	g.launched = append(g.launched, instanceID)
	g.mu.Unlock()
	return g.API.Launch(instanceID)
}

func (g *gatedInstanceAPI) launches() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.launched)
}

// only1214 is Fake Core with 1.21.4's instance (selected) only: 1.20.1 is
// installed without one.
func only1214() fakecore.Options {
	return fakecore.Options{InitialInstances: []instance.Instance{
		{ID: "inst-1.21.4", Name: "原版 1.21.4", VersionID: "1.21.4", Isolated: true},
	}}
}

// newGatedHarness is newWiredTestHarness on a gatedInstanceAPI. With
// holdSettings, the app starts as cmd/minego does, its settings read waiting
// for holdSettings to close; without, everything loads first.
func newGatedHarness(t *testing.T, opts fakecore.Options, holdSettings chan struct{}) (*fakecore.FakeCore, *gatedInstanceAPI, *Model, *ui.Tester) {
	t.Helper()
	opts.ManualStep = true
	fc := fakecore.New(opts)
	g := &gatedInstanceAPI{API: fc, holdSettings: holdSettings}
	m := NewModel(g)
	if holdSettings == nil {
		m.LoadSync(context.Background())
	}
	tt := ui.NewTester(m.View, 1040, 680)
	ctx, cancel := context.WithCancel(context.Background())
	if holdSettings != nil {
		m.RefreshAsync(ctx, m.Post)
	}
	sub := g.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	done := make(chan struct{})
	go func() {
		Pump(ctx, sub, m.Post, m.Apply)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		tt.Close()
		fc.Close()
	})
	return fc, g, m, tt
}

// chooseVersion clicks 「启动 <ver>」 on the versions page.
func chooseVersion(t *testing.T, tt *ui.Tester, ver string) {
	t.Helper()
	for _, label := range []string{"下载", "启动 " + ver} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
}

// launchAndWait clicks 「启动游戏」 and returns the instances Core was asked
// to launch.
func launchAndWait(t *testing.T, g *gatedInstanceAPI, tt *ui.Tester) []string {
	t.Helper()
	if launchDisabled(t, tt) {
		t.Fatalf("launch disabled: %q", tt.Texts())
	}
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "a launch", func() bool { return len(g.launches()) > 0 })
	return g.launches()
}

// pickerDisabled reports whether the home page's instance picker is off.
func pickerDisabled(t *testing.T, tt *ui.Tester) bool {
	t.Helper()
	for _, role := range []ui.AccessRole{ui.RoleComboBox, ui.RolePopUpButton, ui.RoleButton} {
		if a, ok := tt.AccessByRole(role, "切换版本"); ok {
			return a.Disabled
		}
	}
	t.Fatalf("no instance picker: %q", tt.Texts())
	return false
}

// PR #37 review: choosing 1.20.1, which has no instance yet, and then
// 1.21.4 launches 1.21.4, whether the new instance or the lists read after
// it come back last.
func TestLaterChoiceWinsOverNewInstance(t *testing.T) {
	for _, held := range []string{"save", "refresh"} {
		t.Run(held, func(t *testing.T) {
			fc, g, m, tt := newGatedHarness(t, only1214(), nil)
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			g.mu.Lock()
			if held == "save" {
				g.holdSave = release
			} else {
				g.holdVersions = release
			}
			g.mu.Unlock()

			chooseVersion(t, tt, "1.20.1")
			if held == "save" {
				// Until the instance exists, no pick can be replaced.
				if !pickerDisabled(t, tt) || !launchDisabled(t, tt) {
					t.Errorf("picker or launch enabled while 1.20.1's instance is created")
				}
			} else {
				waitUntil(t, tt, "the lists read after 1.20.1's instance", func() bool {
					insts, _ := fc.Instances(context.Background())
					return hasInstance(insts, "1.20.1") && m.versionsLoading.Peek()
				})
			}
			chooseVersion(t, tt, "1.21.4")
			close(release)
			waitUntil(t, tt, "1.20.1's instance listed", func() bool {
				return hasInstance(m.instances.Peek(), "1.20.1") && !m.versionsLoading.Peek()
			})
			if got := launchAndWait(t, g, tt); !slices.Equal(got, []string{"inst-1.21.4"}) {
				t.Errorf("launched %q, want the later choice inst-1.21.4", got)
			}
			assertCleanTester(t, tt)
		})
	}
}

// PR #37 review: when the instance list cannot be read after 1.20.1's new
// instance was saved, launching starts that instance, not the one before.
func TestNewInstanceSelectedWhenListUnreadable(t *testing.T) {
	_, g, m, tt := newGatedHarness(t, only1214(), nil)
	g.mu.Lock()
	g.failList = true
	g.mu.Unlock()

	chooseVersion(t, tt, "1.20.1")
	waitUntil(t, tt, "the lists read after 1.20.1's instance", func() bool {
		g.mu.Lock()
		saved := g.saved
		g.mu.Unlock()
		return saved && !m.creatingInstance.Peek() && !m.versionsLoading.Peek()
	})
	if got := launchAndWait(t, g, tt); !slices.Equal(got, []string{"1.20.1"}) {
		t.Errorf("launched %q, want 1.20.1's new instance", got)
	}
	assertCleanTester(t, tt)
}

// PR #37 review: the settings read first, late or again after a failure,
// bring back the last session's instance only if the user has not chosen
// one since the app started.
func TestFirstSettingsKeepChosenInstance(t *testing.T) {
	saved := settings.Settings{
		Schema: settings.SchemaVersion, GameRoot: "D:/MineGo/.minecraft",
		DownloadSource: "official", DownloadConcurrency: 8, MaxMemoryMB: 4096,
		SelectedInstance: "inst-old", OfflineName: "Steve",
	}
	choices := []struct {
		name   string
		choose []string // the labels clicked
		want   string
	}{
		{"none", nil, "inst-old"},
		{"versions page", []string{"下载", "启动 1.20.1"}, "1.20.1"},
		{"picker", []string{"切换版本", "另一个实例 (1.21.4)"}, "inst-c"},
	}
	for _, read := range []string{"late", "retry"} {
		for _, c := range choices {
			t.Run(read+"/"+c.name, func(t *testing.T) {
				opts := fakecore.Options{InitialSettings: &saved, InitialInstances: []instance.Instance{
					{ID: "inst-1.21.4", Name: "原版 1.21.4", VersionID: "1.21.4", Isolated: true},
					{ID: "inst-old", Name: "旧实例", VersionID: "1.21.4", Isolated: true},
					{ID: "inst-c", Name: "另一个实例", VersionID: "1.21.4", Isolated: true},
				}}
				var hold chan struct{}
				if read == "late" {
					hold = make(chan struct{})
					t.Cleanup(func() {
						select {
						case <-hold:
						default:
							close(hold)
						}
					})
				} else {
					opts.SettingsErr = errors.New("permission denied")
				}
				fc, _, m, tt := newGatedHarness(t, opts, hold)
				waitUntil(t, tt, "the instances, not the settings", func() bool {
					return len(m.instances.Peek()) == 3 && !m.settingsLoaded.Peek()
				})
				for _, label := range c.choose {
					if err := tt.Click(label); err != nil {
						t.Fatalf("click %q: %v", label, err)
					}
				}
				if c.choose != nil {
					waitUntil(t, tt, c.want+" chosen", func() bool {
						return m.selectedInstanceID.Peek() == c.want && !m.creatingInstance.Peek()
					})
				}
				if read == "late" {
					close(hold)
				} else {
					fc.SetSettingsErr(nil)
					if err := tt.Click("重新读取设置"); err != nil {
						t.Fatal(err)
					}
				}
				waitUntil(t, tt, "the settings read", func() bool { return m.settingsLoaded.Peek() })
				if got := m.selectedInstanceID.Peek(); got != c.want {
					t.Errorf("%q selected after the settings were read, want %q", got, c.want)
				}
				assertCleanTester(t, tt)
			})
		}
	}
}

// hangingVersionsAPI's Versions never answers before its context ends.
type hangingVersionsAPI struct{ core.API }

func (hangingVersionsAPI) Versions(ctx context.Context) (*core.VersionList, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// PR #27 follow-up: a Versions call that hangs times out with a message.
func TestVersionsTimeout(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true, InitialInstances: []instance.Instance{}})
	t.Cleanup(fc.Close)
	m := NewModel(hangingVersionsAPI{fc})
	m.versionsTimeout = 10 * time.Millisecond
	m.LoadSync(context.Background())
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)

	if !tt.HasText("获取版本列表失败") || !tt.HasText("无法获取最新版本") {
		t.Errorf("home page does not say the list failed: %q", tt.Texts())
	}
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("加载版本列表失败：" + versionsTimeoutText) {
		t.Errorf("no timeout message: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// Core rejects offline names it cannot use; the GUI says so before saving.
func TestOfflineNameValidated(t *testing.T) {
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{})
	for _, name := range []string{"ab", "Steve Jobs", "名字很长的玩家"} {
		clearAndType(t, tt, "离线玩家名", name)
		if err := tt.Click("启动游戏"); err != nil {
			t.Fatal(err)
		}
		if !tt.HasText("离线玩家名需为 3–16 个英文字母、数字或下划线") {
			t.Errorf("%q accepted: %q", name, tt.Texts())
		}
	}
	if n := len(fc.Tasks()); n != 0 {
		t.Errorf("%d tasks started with invalid names", n)
	}
	assertCleanTester(t, tt)
}

// Failures read as what to do, with Core's message and code kept.
func TestFailuresExplained(t *testing.T) {
	m := NewModel(nil)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)

	m.Apply([]event.Event{
		{Kind: event.TaskStarted, TaskID: "t1", Name: "安装 26.4"},
		{Kind: event.TaskFailed, TaskID: "t1", Stage: "download", Err: &event.ErrorInfo{Code: "download.network", Message: "dial tcp: i/o timeout"}},
	})
	tt.Frame()
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("下载记录"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("网络连接失败，请检查网络或代理设置") || !tt.HasText("失败原因：dial tcp: i/o timeout（download.network）") ||
		!tt.HasText("安装 26.4") || !tt.HasText("下载游戏文件") || !tt.HasText("✗") || !tt.HasText("失败") {
		t.Errorf("install failure: %q", tt.Texts())
	}

	if err := tt.Click("启动"); err != nil {
		t.Fatal(err)
	}
	m.launchState.Set("running")
	m.lastLaunchTaskID.Set("t2")
	m.Apply([]event.Event{{Kind: event.TaskFailed, TaskID: "t2", Err: &event.ErrorInfo{Code: "meta.network", Message: "meta: fetch manifest: EOF"}}})
	tt.Frame()
	if !tt.HasText("启动失败：网络连接失败，请检查网络或代理设置") || !tt.HasText("meta: fetch manifest: EOF（错误码：meta.network）") {
		t.Errorf("launch failure: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestExitedCleanly(t *testing.T) {
	for _, c := range []struct {
		e    event.Event
		want bool
	}{
		{event.Event{Message: "exit status 0"}, true},
		{event.Event{Message: "正常退出 (exit 0)"}, true},
		{event.Event{Message: "exit status 1"}, false},
		{event.Event{Message: "exit status -1"}, false},
		{event.Event{Message: "signal: killed"}, false},
		{event.Event{Message: ""}, false},
		{event.Event{Message: "exit status 0", Err: &event.ErrorInfo{Code: "launch.killed"}}, false},
	} {
		if got := exitedCleanly(c.e); got != c.want {
			t.Errorf("exitedCleanly(%q, err %v) = %v, want %v", c.e.Message, c.e.Err, got, c.want)
		}
	}
}

type codedErr struct{ code string }

func (e codedErr) Error() string     { return "meta: fetch manifest: connection refused" }
func (e codedErr) ErrorCode() string { return e.code }

func TestDescribeVersionsError(t *testing.T) {
	if got := describeVersionsError(fmt.Errorf("versions: %w", context.DeadlineExceeded)); got != versionsTimeoutText {
		t.Errorf("timeout: %q", got)
	}
	if got := describeVersionsError(fmt.Errorf("core: %w", codedErr{"meta.network"})); !strings.HasPrefix(got, "网络连接失败") || !strings.Contains(got, "connection refused") {
		t.Errorf("network: %q", got)
	}
	if got := describeVersionsError(errors.New("disk on fire")); got != "disk on fire" {
		t.Errorf("plain: %q", got)
	}
}

// PR #37 review: settings saves run in the background in any order, and the
// latest operation's settings win. The default game directory's save comes
// first and must not overwrite what the user saved after it.
func TestSettingsSavesKeepLatest(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	t.Cleanup(fc.Close)
	m := NewModel(fc)
	m.LoadSync(context.Background())
	older, _, cancelOlder := m.beginSettingsOp(nil)
	defer cancelOlder()
	newer, _, cancelNewer := m.beginSettingsOp(nil)
	defer cancelNewer()

	user := m.baseSettings
	user.MaxMemoryMB = 4096
	stale := m.baseSettings
	stale.GameRoot = "D:/stale"
	if err := m.writeSettings(newer, user); err != nil {
		t.Fatal(err)
	}
	if err := m.writeSettings(older, stale); err != nil {
		t.Fatal(err)
	}
	if st, _ := fc.Settings(); st.MaxMemoryMB != 4096 || st.GameRoot == "D:/stale" {
		t.Errorf("saved memory %d, game directory %q: the earlier save overwrote the later one", st.MaxMemoryMB, st.GameRoot)
	}
}
