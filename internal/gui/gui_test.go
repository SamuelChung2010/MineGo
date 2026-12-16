package gui

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

// dismissToasts lets the task toasts (notifyTaskEnded) time out, so they
// cover nothing a test clicks.
func dismissToasts(tt *ui.Tester) {
	tt.Advance(15 * time.Second)
	tt.Frame()
}

func assertCleanTester(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings (Untracked): %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("signals written in owned scope (OwnedWrites): %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("effects reading no signals (StaticEffects): %v", se)
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("store mutated outside Update (StoreWrites): %v", sw)
	}
}

func waitUntil(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		tt.Frame()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
		}
		runtime.Gosched()
	}
}

func clearAndType(t *testing.T, tt *ui.Tester, label, value string) {
	t.Helper()
	if err := tt.Focus(label); err != nil {
		t.Fatalf("focus %q: %v", label, err)
	}
	tt.Command("selectAll")
	tt.Key(0, ui.KeyBackspace)
	if value != "" {
		tt.Type(value)
	}
}

func newWiredTestHarness(t *testing.T, opts fakecore.Options) (*fakecore.FakeCore, *Model, *ui.Tester) {
	t.Helper()
	opts.ManualStep = true
	fc := fakecore.New(opts)
	m := NewModel(fc)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	ctx, cancel := context.WithCancel(context.Background())
	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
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
	return fc, m, tt
}

// The sidebar switches pages; events from Core show on the downloads page.
func TestNavigationAndDownloads(t *testing.T) {
	m := NewModel(nil)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(tt.Close)

	if !tt.HasText("启动游戏") {
		t.Fatalf("home page not shown: %q", tt.Texts())
	}
	m.SetPage(PageDownloads)
	tt.Frame()
	if !tt.HasText("没有任务") {
		t.Fatalf("downloads page not shown: %q", tt.Texts())
	}

	m.Apply([]event.Event{
		{Kind: event.TaskStarted, TaskID: "t1", Name: "安装 1.20.1"},
		{Kind: event.TaskProgress, TaskID: "t1", Stage: "assets", Progress: event.Progress{Bytes: 50, BytesTotal: 200, BytesPerSec: 2 * 1024 * 1024}},
		{Kind: event.TaskStarted, TaskID: "t1.1", ParentID: "t1", Name: "child, not listed"},
	})
	tt.Frame()
	if !tt.HasText("安装 1.20.1") || !tt.HasText("assets") || !tt.HasText("25%") {
		t.Errorf("progress not shown: %q", tt.Texts())
	}
	if !tt.HasText("2.0 MB/s") {
		t.Errorf("speed not shown: %q", tt.Texts())
	}
	if tt.HasText("没有任务") || tt.HasText("child, not listed") {
		t.Errorf("unexpected texts: %q", tt.Texts())
	}

	m.Apply([]event.Event{{Kind: event.TaskFailed, TaskID: "t1", Err: &event.ErrorInfo{Code: "download.checksum", Message: "checksum mismatch"}}})
	tt.Frame()
	if !tt.HasText("✗") || !tt.HasText("失败原因：checksum mismatch") {
		t.Errorf("failure not shown: %q", tt.Texts())
	}

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("游戏目录") {
		t.Errorf("settings page not shown: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestHomePage(t *testing.T) {
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{})

	if !tt.HasText("启动游戏") || tt.HasText("尚未启动") || !tt.HasExactText("1.21.4") || tt.HasText("原版 1.21.4") {
		t.Fatalf("unexpected initial home page: %q", tt.Texts())
	}

	// Empty player name should show validation message instead of launching.
	clearAndType(t, tt, "离线玩家名", "")
	if err := tt.Click("绑定"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("请输入离线玩家名") {
		t.Errorf("expected empty player name validation, got %q", tt.Texts())
	}

	// Select second instance and enter a new offline player name.
	if err := tt.Click("切换版本"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("1.20.1"); err != nil {
		t.Fatal(err)
	}
	clearAndType(t, tt, "离线玩家名", "Alex")

	if err := tt.Click("绑定"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "bound Alex", func() bool { return !launchDisabled(t, tt) })
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launch task started", func() bool {
		return len(fc.Tasks()) > 0 && tt.HasText("启动中")
	})

	// Step 1: verify/download game files.
	fc.StepAll()
	waitUntil(t, tt, "download stage", func() bool {
		return tt.HasText("下载游戏文件")
	})

	// Step 2: game started + log line.
	fc.StepAll()
	waitUntil(t, tt, "game running", func() bool {
		return tt.HasText("游戏已启动（模拟）") && tt.HasText("Setting user: Alex")
	})

	// Step 3: game exited cleanly.
	fc.StepAll()
	waitUntil(t, tt, "game exited", func() bool {
		return tt.HasText("正常退出 (exit 0)") && tt.HasText("已完成")
	})

	// Verify quick-launch settings persisted to FakeCore.
	st, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if st.OfflineName != "Alex" || st.SelectedInstance != "inst-1.20.1" {
		t.Errorf("persisted settings = %+v, want Alex / inst-1.20.1", st)
	}

	assertCleanTester(t, tt)
}

func TestVersionsPage(t *testing.T) {
	_, _, tt := newWiredTestHarness(t, fakecore.Options{})

	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("最新正式版：1.21.4") || !tt.HasText("已安装") || !tt.HasText("1.12.2") || !tt.HasText("25w14a") {
		t.Fatalf("unexpected versions page: %q", tt.Texts())
	}

	// Filter: releases only.
	if err := tt.Click("正式版"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("1.12.2") || tt.HasExactText("25w14a") {
		t.Errorf("release filter mismatch: %q", tt.Texts())
	}

	// Filter: snapshots only.
	if err := tt.Click("快照"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasExactText("25w14a") || tt.HasExactText("1.12.2") {
		t.Errorf("snapshot filter mismatch: %q", tt.Texts())
	}

	// Filter: all + search.
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	clearAndType(t, tt, "搜索版本", "1.12")
	// The sidebar still shows the current version independently of the search.
	if !tt.HasExactText("共 1 个版本") || !tt.HasExactText("1.12.2") || tt.HasText("已安装") {
		t.Errorf("search filter mismatch: %q", tt.Texts())
	}

	assertCleanTester(t, tt)
}

func TestInstallOutcomes(t *testing.T) {
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{
		FailVersions: map[string]*event.ErrorInfo{
			"25w13a": {
				Code:      "download.checksum",
				Message:   "SHA-1 校验失败",
				Retryable: true,
			},
		},
	})

	// 1. Install success: 1.12.2 -> Install page -> 开始安装 -> open progress -> Complete -> Versions shows 已安装.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("安装 1.12.2"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始安装"); err != nil {
		t.Fatal(err)
	}
	openActivity(t, tt)
	waitUntil(t, tt, "install 1.12.2 started", func() bool {
		return tt.HasText("安装 Minecraft 1.12.2")
	})

	fc.StepAll()
	fc.StepAll()
	waitUntil(t, tt, "install 1.12.2 progress and speed", func() bool {
		return tt.HasText("下载游戏文件") && tt.HasText("MB/s")
	})

	for fc.StepAll() > 0 {
	}
	waitUntil(t, tt, "install 1.12.2 completed", func() bool {
		return tt.HasText("安装 Minecraft 1.12.2") && tt.HasText("整理游戏文件") && tt.HasText("✓") && tt.HasText("完成")
	})

	// Switching back to Versions should show 1.12.2 as installed (async refresh).
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "1.12.2 marked installed", func() bool {
		_, ok := tt.Find("启动 1.12.2")
		return ok
	})

	// 2. Install failure: filter to snapshots so 25w13a is in view, install -> Downloads shows failure reason.
	if err := tt.Click("快照"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("安装 25w13a"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始安装"); err != nil {
		t.Fatal(err)
	}
	openActivity(t, tt)
	waitUntil(t, tt, "install 25w13a started", func() bool {
		return tt.HasText("安装 Minecraft 25w13a")
	})
	for fc.StepAll() > 0 {
	}
	waitUntil(t, tt, "install 25w13a failed", func() bool {
		return tt.HasText("失败原因：SHA-1 校验失败")
	})

	// 3. Install cancel: 25w14a -> Downloads click cancel -> shows 已取消.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("安装 25w14a"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始安装"); err != nil {
		t.Fatal(err)
	}
	openActivity(t, tt)
	waitUntil(t, tt, "install 25w14a started", func() bool {
		return tt.HasText("安装 Minecraft 25w14a")
	})
	fc.StepAll()
	fc.StepAll()
	waitUntil(t, tt, "install 25w14a running", func() bool {
		return tt.HasText("安装 Minecraft 25w14a") && tt.HasText("下载游戏文件") && tt.HasText("25%")
	})

	// Find the cancel button label for the 25w14a task.
	var cancelTaskID string
	for _, info := range fc.Tasks() {
		if strings.Contains(info.Name, "25w14a") {
			cancelTaskID = string(info.ID)
			break
		}
	}
	if cancelTaskID == "" {
		t.Fatal("could not find task ID for 25w14a")
	}
	if err := tt.Click("取消 " + cancelTaskID); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	waitUntil(t, tt, "install 25w14a cancelled", func() bool {
		return tt.HasText("安装 Minecraft 25w14a") && tt.HasText("已取消")
	})

	assertCleanTester(t, tt)
}

func TestSettingsPage(t *testing.T) {
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{})

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("游戏目录") || !tt.HasText("Java 运行时") || !tt.HasText("内存分配") || !tt.HasText("网络与代理") {
		t.Fatalf("settings sections missing: %q", tt.Texts())
	}

	// Edit game root.
	clearAndType(t, tt, "游戏目录路径", "E:/Minecraft")

	// Pick discovered Java 21 runtime (switches Java mode to manual and sets path).
	if err := tt.Click("使用 Java 21"); err != nil {
		t.Fatal(err)
	}

	// Scroll down so the memory and proxy cards are in view.
	tt.Scroll(ui.Point{X: 520, Y: 340}, 0, 450)

	// Set memory preset to 8 GB.
	if err := tt.Click("8 GB"); err != nil {
		t.Fatal(err)
	}

	// Switch proxy mode to manual and try saving with empty URL -> validation error.
	if err := tt.Click("手动代理"); err != nil {
		t.Fatal(err)
	}
	tt.Scroll(ui.Point{X: 520, Y: 340}, 0, -500)
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "manual proxy validation error", func() bool {
		return tt.HasText("手动代理需要填写代理地址")
	})

	// Fill proxy URL and save again -> succeeds.
	tt.Scroll(ui.Point{X: 520, Y: 340}, 0, 600)
	clearAndType(t, tt, "代理地址", "http://127.0.0.1:7897")
	tt.Scroll(ui.Point{X: 520, Y: 340}, 0, -600)
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings saved notice", func() bool {
		return tt.HasText("设置已保存")
	})

	got, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.GameRoot != "E:/Minecraft" {
		t.Errorf("GameRoot = %q, want E:/Minecraft", got.GameRoot)
	}
	if got.JavaPath != "C:/Program Files/Java/jdk-21/bin/javaw.exe" {
		t.Errorf("JavaPath = %q", got.JavaPath)
	}
	if got.MaxMemoryMB != 8192 {
		t.Errorf("MaxMemoryMB = %d, want 8192", got.MaxMemoryMB)
	}
	if got.Network.ProxyMode != netx.ProxyManual || got.Network.ProxyURL != "http://127.0.0.1:7897" {
		t.Errorf("Network = %+v", got.Network)
	}

	assertCleanTester(t, tt)
}

func TestFraction(t *testing.T) {
	cases := []struct {
		r    TaskRow
		want float64
	}{
		{TaskRow{Bytes: 1, BytesTotal: 4, Items: 9, ItemsTotal: 10}, 0.25},
		{TaskRow{Items: 1, ItemsTotal: 2}, 0.5},
		{TaskRow{}, -1},
	}
	for _, c := range cases {
		if got := c.r.Fraction(); got != c.want {
			t.Errorf("%+v: Fraction() = %v, want %v", c.r, got, c.want)
		}
	}
}

func TestFormatBytesAndSpeed(t *testing.T) {
	if got := formatBytes(512); got != "512 B" {
		t.Errorf("formatBytes(512) = %q", got)
	}
	if got := formatBytes(2048); got != "2.0 KB" {
		t.Errorf("formatBytes(2048) = %q", got)
	}
	if got := formatBytes(15 * 1024 * 1024); got != "15.0 MB" {
		t.Errorf("formatBytes(15MB) = %q", got)
	}
	if got := formatSpeed(10 * 1024 * 1024); got != "10.0 MB/s" {
		t.Errorf("formatSpeed(10MB/s) = %q", got)
	}
	if got := formatSpeed(0); got != "" {
		t.Errorf("formatSpeed(0) = %q, want empty", got)
	}
}

type fakeSub struct {
	c    chan []event.Event
	once sync.Once
	done chan struct{}
}

func (f *fakeSub) C() <-chan []event.Event { return f.c }
func (f *fakeSub) Close()                  { f.once.Do(func() { close(f.done) }) }

// Pump posts once per batch, in order, and closes the subscription when its
// context ends.
func TestPump(t *testing.T) {
	sub := &fakeSub{c: make(chan []event.Event), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	var applied [][]event.Event
	posts := 0
	post := func(fn func()) { posts++; fn() } // runs inline, as the main thread would
	apply := func(b []event.Event) { applied = append(applied, b) }

	stopped := make(chan struct{})
	go func() { Pump(ctx, sub, post, apply); close(stopped) }()
	sub.c <- []event.Event{{Seq: 1}, {Seq: 2}}
	sub.c <- []event.Event{{Seq: 3}}
	cancel()
	<-stopped
	<-sub.done

	if posts != 2 || len(applied) != 2 || applied[0][1].Seq != 2 || applied[1][0].Seq != 3 {
		t.Errorf("posts %d, applied %v", posts, applied)
	}
}

// --- Regression tests for PR #20 review findings ---

type gatedLaunchAPI struct {
	core.API
	saveStarted chan struct{}
	releaseSave chan struct{}
	saveErr     error
	launched    atomic.Int32
	lastInstID  sync.Mutex
	launchedID  string
}

func (g *gatedLaunchAPI) SaveSettings(s settings.Settings) error {
	if g.saveStarted != nil {
		select {
		case g.saveStarted <- struct{}{}:
		default:
		}
	}
	if g.releaseSave != nil {
		<-g.releaseSave
	}
	if g.saveErr != nil {
		return g.saveErr
	}
	return g.API.SaveSettings(s)
}

func (g *gatedLaunchAPI) Launch(instanceID string) task.ID {
	g.launched.Add(1)
	g.lastInstID.Lock()
	g.launchedID = instanceID
	g.lastInstID.Unlock()
	return g.API.Launch(instanceID)
}

// Review #1: Launch must wait for SaveSettings to succeed (so Launch sees the
// updated offline name) and must abort with a visible error if SaveSettings fails.
func TestLaunchWaitsForSettingsSaveAndHandlesError(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	wrapped := &gatedLaunchAPI{
		API:         fc,
		saveStarted: make(chan struct{}, 1),
		releaseSave: make(chan struct{}),
	}
	m := NewModel(wrapped)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	ctx, cancel := context.WithCancel(context.Background())
	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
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

	clearAndType(t, tt, "离线玩家名", "Notch")
	if err := tt.Click("绑定"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "bound Notch", func() bool { return !launchDisabled(t, tt) })
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}

	// Wait until SaveSettings is in flight; Launch must NOT have been called yet.
	select {
	case <-wrapped.saveStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SaveSettings to start")
	}
	if got := wrapped.launched.Load(); got != 0 {
		t.Fatalf("Launch called %d times before SaveSettings finished", got)
	}

	// Release SaveSettings -> Launch now runs with "Notch".
	close(wrapped.releaseSave)
	waitUntil(t, tt, "launch started after save", func() bool {
		return wrapped.launched.Load() == 1 && m.lastLaunchTaskID.Peek() != ""
	})
	fc.StepAll()
	fc.StepAll()
	waitUntil(t, tt, "game log with updated player name", func() bool {
		return tt.HasText("Setting user: Notch")
	})
	fc.StepAll()
	waitUntil(t, tt, "launch finished", func() bool {
		return tt.HasText("已完成")
	})

	// Now fail SaveSettings -> Launch must NOT be called and error must be shown.
	wrapped.releaseSave = nil
	wrapped.saveErr = errors.New("disk full")
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "save error surfaced", func() bool {
		return tt.HasText("保存配置失败：disk full") && tt.HasText("启动失败")
	})
	if got := wrapped.launched.Load(); got != 1 {
		t.Errorf("Launch called %d times, want still 1 after SaveSettings error", got)
	}

	assertCleanTester(t, tt)
}

func TestShortVersionLabels(t *testing.T) {
	_, labels := instanceOptionLabels([]instance.Instance{
		{ID: "a", Name: "原版 26.4", VersionID: "26.4"},
		{ID: "b", Name: "26.4", VersionID: "26.4"},
		{ID: "c", Name: "原版 26.4 生存", VersionID: "26.4"},
		{ID: "d", Name: "26.4-Forge_67.0.4", VersionID: "26.4"},
	})
	for id, want := range map[string]string{
		"a": "26.4 [a]", "b": "26.4 [b]", "c": "原版 26.4 生存", "d": "26.4-Forge_67.0.4",
	} {
		if got := labels[id]; got != want {
			t.Errorf("label for %s = %q, want %q", id, got, want)
		}
	}
}

// Review #2: Duplicate instance names/versions must be selected and launched by
// instance ID, with distinguishable dropdown labels.
func TestDuplicateInstanceSelectionByID(t *testing.T) {
	fc := fakecore.New(fakecore.Options{
		ManualStep: true,
		InitialInstances: []instance.Instance{
			{ID: "inst-a", Name: "原版 1.21.4", VersionID: "1.21.4", Isolated: true, MaxMemoryMB: 2048},
			{ID: "inst-b", Name: "原版 1.21.4", VersionID: "1.21.4", Isolated: true, MaxMemoryMB: 6144},
		},
		InitialSettings: &settings.Settings{
			Schema:           settings.SchemaVersion,
			GameRoot:         "D:/MineGo/.minecraft",
			Network:          netx.Config{ProxyMode: netx.ProxySystem},
			SelectedInstance: "inst-b",
			OfflineName:      "Steve",
		},
	})
	wrapped := &gatedLaunchAPI{API: fc}
	m := NewModel(wrapped)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	// The launch button shows the disambiguated name of the selected instance.
	if in, ok := m.selectedInstancePeek(); !ok || in.MaxMemoryMB != 6144 || !tt.HasExactText("1.21.4 [inst-b]") {
		t.Fatalf("expected inst-b selected initially, got %q", tt.Texts())
	}

	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "inst-b launched", func() bool {
		return wrapped.launched.Load() == 1
	})
	wrapped.lastInstID.Lock()
	gotID := wrapped.launchedID
	wrapped.lastInstID.Unlock()
	if gotID != "inst-b" {
		t.Fatalf("launched instance = %q, want inst-b", gotID)
	}

	// Finish launch, switch dropdown to inst-a, and verify inst-a launches.
	for fc.StepAll() > 0 {
	}
	m.Apply([]event.Event{{Kind: event.TaskFinished, TaskID: m.lastLaunchTaskID.Peek()}})
	tt.Frame()

	if err := tt.Click("切换版本"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("1.21.4 [inst-a]"); err != nil {
		t.Fatal(err)
	}
	if in, ok := m.selectedInstancePeek(); !ok || in.MaxMemoryMB != 2048 || !tt.HasExactText("1.21.4 [inst-a]") {
		t.Fatalf("expected inst-a metadata (2048 MB), got %q", tt.Texts())
	}
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "inst-a launched", func() bool {
		return wrapped.launched.Load() == 2
	})
	wrapped.lastInstID.Lock()
	gotID = wrapped.launchedID
	wrapped.lastInstID.Unlock()
	if gotID != "inst-a" {
		t.Fatalf("launched instance = %q, want inst-a", gotID)
	}

	assertCleanTester(t, tt)
}

// Review #3: Installing "1.20.1" must not mark "1.20" as installing, and
// launching an instance containing a version ID must not mark that version as
// installing either.
func TestVersionInstallMatchingByTaskID(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{
		InitialVersions: &core.VersionList{
			LatestRelease: "1.20.1",
			Available: []meta.ManifestVersion{
				{ID: "1.20.1", Type: "release", ReleaseTime: "2023-06-12T00:00:00Z"},
				{ID: "1.20", Type: "release", ReleaseTime: "2023-06-07T00:00:00Z"},
			},
		},
		InitialInstances: []instance.Instance{
			{ID: "inst-1.20", Name: "原版 1.20", VersionID: "1.20", Isolated: true},
		},
	})

	// Launch inst-1.20 first (task name contains "1.20"), then inspect Versions page.
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launch task running", func() bool {
		return len(fc.Tasks()) > 0
	})

	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("安装 1.20"); !ok {
		t.Fatalf("launch task falsely hid install button for 1.20: %q", tt.Texts())
	}

	// Install 1.20.1: only 1.20.1 becomes "安装中"; 1.20 must still have its "安装 1.20" button.
	if err := tt.Click("安装 1.20.1"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始安装"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("进度 1.20.1"); !ok {
		t.Fatalf("expected 1.20.1 to show progress button: %q", tt.Texts())
	}
	if _, ok := tt.Find("安装 1.20"); !ok {
		t.Fatalf("installing 1.20.1 falsely marked 1.20 as installing: %q", tt.Texts())
	}

	// Cancel the 1.20.1 install task -> installing mark must clear.
	tid := m.installingByVersion.Peek()["1.20.1"]
	if tid == "" {
		t.Fatal("expected installingByVersion to record 1.20.1 task ID")
	}
	fc.Cancel(task.ID(tid))
	waitUntil(t, tt, "1.20.1 install button restored after cancel", func() bool {
		_, ok := tt.Find("安装 1.20.1")
		return ok
	})

	assertCleanTester(t, tt)
}

type staleRefreshAPI struct {
	core.API
	mu            sync.Mutex
	calls         int
	firstStarted  chan struct{}
	releaseFirst  chan struct{}
	staleVersions *core.VersionList
	freshVersions *core.VersionList
}

func (s *staleRefreshAPI) Versions(ctx context.Context) (*core.VersionList, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()

	if call == 2 {
		// First manual refresh (call 1 was LoadSync): block until released, then
		// return stale data even if ctx was cancelled (simulating an uninterruptible call).
		select {
		case s.firstStarted <- struct{}{}:
		default:
		}
		<-s.releaseFirst
		return s.staleVersions, nil
	}
	if call >= 3 {
		return s.freshVersions, nil
	}
	return s.staleVersions, nil
}

// Review #4: A slower manual refresh returning stale versions must not
// overwrite a newer refresh that already applied installed versions.
func TestStaleRefreshDiscarded(t *testing.T) {
	stale := &core.VersionList{
		LatestRelease: "1.21.4",
		Available: []meta.ManifestVersion{
			{ID: "1.21.4", Type: "release"},
			{ID: "1.12.2", Type: "release"},
		},
		Installed: []meta.InstalledVersion{
			{ID: "1.21.4", Type: "release", Complete: true},
		},
	}
	fresh := &core.VersionList{
		LatestRelease: "1.21.4",
		Available: []meta.ManifestVersion{
			{ID: "1.21.4", Type: "release"},
			{ID: "1.12.2", Type: "release"},
		},
		Installed: []meta.InstalledVersion{
			{ID: "1.21.4", Type: "release", Complete: true},
			{ID: "1.12.2", Type: "release", Complete: true},
		},
	}

	fc := fakecore.New(fakecore.Options{ManualStep: true})
	api := &staleRefreshAPI{
		API:           fc,
		firstStarted:  make(chan struct{}, 1),
		releaseFirst:  make(chan struct{}),
		staleVersions: stale,
		freshVersions: fresh,
	}
	m := NewModel(api)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("安装 1.12.2"); !ok {
		t.Fatalf("expected 1.12.2 uninstalled initially: %q", tt.Texts())
	}

	// Trigger slow manual refresh (call #2).
	if err := tt.Click("刷新列表"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first refresh to start")
	}

	// Trigger newer refresh (call #3) which completes immediately with 1.12.2 installed.
	if err := tt.Click("刷新列表"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "fresh refresh applied", func() bool {
		_, ok := tt.Find("启动 1.12.2")
		return ok
	})

	// Now unblock the older stale refresh; it must be discarded.
	close(api.releaseFirst)
	for range 20 {
		tt.Frame()
		runtime.Gosched()
	}
	if _, ok := tt.Find("启动 1.12.2"); !ok {
		t.Fatalf("stale refresh overwrote installed 1.12.2: %q", tt.Texts())
	}

	assertCleanTester(t, tt)
}

// Review #5 & #6: Saving settings must preserve unedited fields (UserAgent,
// DialTimeout, ResponseHeaderTimeout, Language, DownloadSource, DownloadConcurrency)
// and reject invalid non-empty manual proxy URLs.
func TestSettingsPreservesUneditedFieldsAndRejectsInvalidProxy(t *testing.T) {
	initial := &settings.Settings{
		Schema:              settings.SchemaVersion,
		GameRoot:            "D:/MineGo/.minecraft",
		DownloadSource:      "bmclapi",
		DownloadConcurrency: 12,
		Language:            "zh-CN",
		Network: netx.Config{
			UserAgent:             "Custom-MineGo/1.0",
			ProxyMode:             netx.ProxySystem,
			DialTimeout:           20 * time.Second,
			ResponseHeaderTimeout: 45 * time.Second,
		},
		MaxMemoryMB:      4096,
		SelectedInstance: "inst-1.21.4",
		OfflineName:      "Steve",
	}
	fc, _, tt := newWiredTestHarness(t, fakecore.Options{InitialSettings: initial})

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	clearAndType(t, tt, "游戏目录路径", "F:/NewMinecraft")
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings saved", func() bool {
		return tt.HasText("设置已保存")
	})

	got, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.GameRoot != "F:/NewMinecraft" {
		t.Errorf("GameRoot = %q, want F:/NewMinecraft", got.GameRoot)
	}
	if got.Network.UserAgent != "Custom-MineGo/1.0" ||
		got.Network.DialTimeout != 20*time.Second ||
		got.Network.ResponseHeaderTimeout != 45*time.Second ||
		got.Language != "zh-CN" ||
		got.DownloadSource != "bmclapi" ||
		got.DownloadConcurrency != 12 {
		t.Errorf("unedited settings fields were lost: %+v", got)
	}

	// Entering an invalid non-empty manual proxy URL must fail validation.
	tt.Scroll(ui.Point{X: 520, Y: 340}, 0, 500)
	if err := tt.Click("手动代理"); err != nil {
		t.Fatal(err)
	}
	clearAndType(t, tt, "代理地址", "not-a-url")
	tt.Scroll(ui.Point{X: 520, Y: 340}, 0, -500)
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "invalid proxy URL rejected", func() bool {
		return tt.HasText("保存失败")
	})

	afterBad, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if afterBad.Network.ProxyMode == netx.ProxyManual {
		t.Errorf("invalid proxy URL should not have been saved: %+v", afterBad.Network)
	}

	assertCleanTester(t, tt)
}

// --- Regression tests for PR #20 re-review findings ---

type slowInitialVersionsAPI struct {
	core.API
	mu           sync.Mutex
	versionCalls int
	firstStarted chan struct{}
	releaseFirst chan struct{}
}

func (s *slowInitialVersionsAPI) Versions(ctx context.Context) (*core.VersionList, error) {
	s.mu.Lock()
	s.versionCalls++
	call := s.versionCalls
	s.mu.Unlock()

	if call == 1 {
		select {
		case s.firstStarted <- struct{}{}:
		default:
		}
		select {
		case <-s.releaseFirst:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.API.Versions(ctx)
}

// Re-review #1: A partial catalog refresh ("刷新列表") while initial RefreshAsync
// is still waiting on Versions must not cancel or drop the initial Settings load.
func TestPartialRefreshDoesNotCancelInitialSettingsLoad(t *testing.T) {
	initial := &settings.Settings{
		Schema:              settings.SchemaVersion,
		GameRoot:            "G:/SavedMinecraft",
		DownloadSource:      "official",
		DownloadConcurrency: 10,
		Language:            "zh-CN",
		Network: netx.Config{
			UserAgent:             "MyAgent/2.0",
			ProxyMode:             netx.ProxySystem,
			DialTimeout:           25 * time.Second,
			ResponseHeaderTimeout: 50 * time.Second,
		},
		MaxMemoryMB:      6144,
		SelectedInstance: "inst-1.20.1",
		OfflineName:      "Sammy",
	}
	fc := fakecore.New(fakecore.Options{
		ManualStep:      true,
		InitialSettings: initial,
	})
	api := &slowInitialVersionsAPI{
		API:          fc,
		firstStarted: make(chan struct{}, 1),
		releaseFirst: make(chan struct{}),
	}
	m := NewModel(api)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	// Start full initial RefreshAsync; its Versions call blocks on releaseFirst.
	m.RefreshAsync(context.Background(), m.Post)
	select {
	case <-api.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial Versions call")
	}

	// Switch to Versions and trigger manual partial refresh while initial Versions is still blocked.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("刷新列表"); err != nil {
		t.Fatal(err)
	}
	close(api.releaseFirst)

	// Wait for both catalog and settings to settle, then save settings on Settings page.
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "initial settings loaded into Settings page", func() bool {
		return m.gameRoot.Peek() == "G:/SavedMinecraft"
	})

	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "settings saved", func() bool {
		return tt.HasText("设置已保存")
	})

	got, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.GameRoot != "G:/SavedMinecraft" ||
		got.Language != "zh-CN" ||
		got.Network.UserAgent != "MyAgent/2.0" ||
		got.OfflineName != "Sammy" ||
		got.MaxMemoryMB != 6144 {
		t.Errorf("initial settings were overwritten after partial refresh: %+v", got)
	}

	assertCleanTester(t, tt)
}

// Re-review #2: Clicking "取消启动" while SaveSettings is still running must
// abort the pending launch so api.Launch is never called.
func TestCancelLaunchWhileSavingSettingsAbortsLaunch(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	wrapped := &gatedLaunchAPI{
		API:         fc,
		saveStarted: make(chan struct{}, 1),
		releaseSave: make(chan struct{}),
	}
	m := NewModel(wrapped)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wrapped.saveStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SaveSettings to start")
	}

	// Cancel before SaveSettings finishes.
	if err := tt.Click("取消启动"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("启动已取消") || !tt.HasText("已取消") {
		t.Fatalf("expected cancelled state immediately, got %q", tt.Texts())
	}

	// Unblock SaveSettings and pump frames; Launch must NEVER be called.
	close(wrapped.releaseSave)
	for range 30 {
		tt.Frame()
		runtime.Gosched()
	}
	if got := wrapped.launched.Load(); got != 0 {
		t.Fatalf("Launch was called %d times after cancelling during SaveSettings", got)
	}

	assertCleanTester(t, tt)
}

// Re-review #3: Selecting instances via ui.SelectBase binds directly to
// instance.ID and generates globally collision-free labels even when a third
// instance is literally named "Vanilla 1.20.1 [inst-a]".
func TestDuplicateInstanceNameCollidingWithFormattedID(t *testing.T) {
	fc := fakecore.New(fakecore.Options{
		ManualStep: true,
		InitialInstances: []instance.Instance{
			{ID: "inst-a", Name: "Vanilla 1.20.1", VersionID: "1.20.1", Isolated: true, MaxMemoryMB: 2048},
			{ID: "inst-b", Name: "Vanilla 1.20.1", VersionID: "1.20.1", Isolated: true, MaxMemoryMB: 4096},
			{ID: "inst-c", Name: "Vanilla 1.20.1 [inst-a]", VersionID: "1.20.1", Isolated: true, MaxMemoryMB: 8192},
		},
		InitialSettings: &settings.Settings{
			Schema:           settings.SchemaVersion,
			GameRoot:         "D:/MineGo/.minecraft",
			Network:          netx.Config{ProxyMode: netx.ProxySystem},
			SelectedInstance: "inst-a",
			OfflineName:      "Steve",
		},
	})
	wrapped := &gatedLaunchAPI{API: fc}
	m := NewModel(wrapped)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	// Initial selection must be inst-a (2048 MB), with a label distinct from inst-c.
	if in, ok := m.selectedInstancePeek(); !ok || in.MaxMemoryMB != 2048 || !tt.HasExactText("Vanilla 1.20.1 [inst-a #2]") {
		t.Fatalf("expected inst-a (2048 MB) selected initially, got %q", tt.Texts())
	}

	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "inst-a launched", func() bool {
		return wrapped.launched.Load() == 1
	})
	wrapped.lastInstID.Lock()
	gotID := wrapped.launchedID
	wrapped.lastInstID.Unlock()
	if gotID != "inst-a" {
		t.Fatalf("launched = %q, want inst-a", gotID)
	}
	for fc.StepAll() > 0 {
	}
	m.Apply([]event.Event{{Kind: event.TaskFinished, TaskID: m.lastLaunchTaskID.Peek()}})
	tt.Frame()

	// Pick inst-c (whose literal name is "Vanilla 1.20.1 [inst-a]") -> must select and launch inst-c.
	if err := tt.Click("切换版本"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Vanilla 1.20.1 [inst-a]"); err != nil {
		t.Fatal(err)
	}
	if in, ok := m.selectedInstancePeek(); !ok || in.MaxMemoryMB != 8192 || !tt.HasExactText("Vanilla 1.20.1 [inst-a]") {
		t.Fatalf("expected inst-c (8192 MB) selected, got %q", tt.Texts())
	}
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "inst-c launched", func() bool {
		return wrapped.launched.Load() == 2
	})
	wrapped.lastInstID.Lock()
	gotID = wrapped.launchedID
	wrapped.lastInstID.Unlock()
	if gotID != "inst-c" {
		t.Fatalf("launched = %q, want inst-c", gotID)
	}

	assertCleanTester(t, tt)
}

// --- Regression tests for Claude's third-round review findings ---

type gatedBootstrapAPI struct {
	core.API
	releaseSettings chan struct{}
	releaseJavas    chan struct{}
	saveCalls       atomic.Int32
	launchCalls     atomic.Int32
}

func (g *gatedBootstrapAPI) Settings() (settings.Settings, error) {
	if g.releaseSettings != nil {
		<-g.releaseSettings
	}
	return g.API.Settings()
}

func (g *gatedBootstrapAPI) JavaRuntimes(ctx context.Context) ([]java.Runtime, error) {
	if g.releaseJavas != nil {
		select {
		case <-g.releaseJavas:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.API.JavaRuntimes(ctx)
}

func (g *gatedBootstrapAPI) SaveSettings(s settings.Settings) error {
	g.saveCalls.Add(1)
	return g.API.SaveSettings(s)
}

func (g *gatedBootstrapAPI) Launch(instanceID string) task.ID {
	g.launchCalls.Add(1)
	return g.API.Launch(instanceID)
}

// Claude P1 blocker:
//  1. Before initial Settings finishes loading, Launch and Save Settings are disabled
//     and cannot overwrite persisted settings with default values.
//  2. Settings applies independently of slow JavaRuntimes disk scans; launching while
//     JavaRuntimes is still scanning preserves real settings AND does not cancel the
//     in-flight JavaRuntimes load.
func TestSlowJavaRuntimesDoesNotOverwriteSettingsOnLaunchOrSave(t *testing.T) {
	initial := &settings.Settings{
		Schema:           settings.SchemaVersion,
		GameRoot:         "G:/Saved",
		DownloadSource:   "official",
		Language:         "zh-CN",
		Network:          netx.Config{ProxyMode: netx.ProxySystem, UserAgent: "MineGo-Test/1.0"},
		MaxMemoryMB:      6144,
		SelectedInstance: "inst-1.21.4",
		OfflineName:      "PlayerOne",
	}
	fc := fakecore.New(fakecore.Options{
		ManualStep:      true,
		InitialSettings: initial,
	})
	api := &gatedBootstrapAPI{
		API:             fc,
		releaseSettings: make(chan struct{}),
		releaseJavas:    make(chan struct{}),
	}
	m := NewModel(api)
	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	m.RefreshAsync(ctx, m.Post)

	// Wait until Instances loaded while Settings and JavaRuntimes are still blocked.
	waitUntil(t, tt, "instances loaded before settings", func() bool {
		return tt.HasExactText("1.21.4")
	})

	// Launch button must be disabled before Settings loads (clicking must not save or launch).
	if a, ok := tt.AccessByRole(ui.RoleButton, "启动游戏"); !ok || !a.Disabled {
		t.Fatalf("expected Launch button disabled before settings load, got ok=%v info=%+v", ok, a)
	}
	_ = tt.Click("启动游戏")
	if api.saveCalls.Load() != 0 || api.launchCalls.Load() != 0 {
		t.Fatalf("SaveSettings/Launch ran before settings loaded: saves=%d launches=%d", api.saveCalls.Load(), api.launchCalls.Load())
	}

	// Settings page Save button must also be disabled before Settings loads.
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if a, ok := tt.AccessByRole(ui.RoleButton, "保存设置"); !ok || !a.Disabled {
		t.Fatalf("expected Save Settings button disabled before settings load, got ok=%v info=%+v", ok, a)
	}

	// Release Settings while JavaRuntimes is STILL blocked.
	close(api.releaseSettings)
	waitUntil(t, tt, "settings applied independently of slow JavaRuntimes", func() bool {
		return m.settingsLoaded.Peek() && m.gameRoot.Peek() == "G:/Saved"
	})

	// Launch from Home while JavaRuntimes is STILL blocked: real settings must be preserved.
	if err := tt.Click("启动"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launch succeeded with preserved settings", func() bool {
		return api.launchCalls.Load() == 1
	})

	got, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.GameRoot != "G:/Saved" || got.OfflineName != "PlayerOne" || got.MaxMemoryMB != 6144 || got.Network.UserAgent != "MineGo-Test/1.0" {
		t.Fatalf("saved settings overwritten with defaults: %+v", got)
	}

	// Now unblock JavaRuntimes: launching/saving must NOT have cancelled it, so Java 21 appears.
	close(api.releaseJavas)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "JavaRuntimes still delivered after launch save", func() bool {
		return tt.HasText("Java 21")
	})

	assertCleanTester(t, tt)
}

type orderedSaveAPI struct {
	core.API
	mu           sync.Mutex
	calls        int
	firstStarted chan struct{}
	releaseFirst chan struct{}
}

func (o *orderedSaveAPI) SaveSettings(s settings.Settings) error {
	o.mu.Lock()
	o.calls++
	call := o.calls
	o.mu.Unlock()
	if call == 1 {
		select {
		case o.firstStarted <- struct{}{}:
		default:
		}
		<-o.releaseFirst
	}
	return o.API.SaveSettings(s)
}

// Claude suggestion #4: An earlier slow SaveSettings returning after a newer
// SaveSettings must not overwrite baseSettings with older values.
func TestStaleAsyncSaveDoesNotOverwriteNewerBaseSettings(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	api := &orderedSaveAPI{
		API:          fc,
		firstStarted: make(chan struct{}, 1),
		releaseFirst: make(chan struct{}),
	}
	m := NewModel(api)
	m.LoadSync(context.Background())

	tt := ui.NewTester(m.View, 1040, 680)
	t.Cleanup(func() {
		tt.Close()
		fc.Close()
	})

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}

	// Trigger save #1 (slow) with E:/First.
	clearAndType(t, tt, "游戏目录路径", "E:/First")
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-api.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first SaveSettings")
	}

	// Trigger save #2 (fast) with F:/Second. Saves are written in order
	// (PR #37 review): #2 waits for #1, then wins.
	clearAndType(t, tt, "游戏目录路径", "F:/Second")
	if err := tt.Click("保存设置"); err != nil {
		t.Fatal(err)
	}

	// Unblock save #1; its stale completion must NOT overwrite baseSettings,
	// nor its write the settings saved after it.
	close(api.releaseFirst)
	waitUntil(t, tt, "second save applied", func() bool {
		return m.baseSettings.GameRoot == "F:/Second"
	})
	for range 25 {
		tt.Frame()
		runtime.Gosched()
	}
	if m.baseSettings.GameRoot != "F:/Second" {
		t.Fatalf("stale save overwrote baseSettings.GameRoot = %q, want F:/Second", m.baseSettings.GameRoot)
	}
	if st, _ := fc.Settings(); st.GameRoot != "F:/Second" {
		t.Fatalf("saved GameRoot = %q, want F:/Second", st.GameRoot)
	}

	assertCleanTester(t, tt)
}

// Claude suggestion #2: Install tasks must not accumulate in launchRecords.
func TestLaunchRecordsBoundedAcrossInstalls(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{})

	for _, ver := range []string{"1.12.2", "1.19.4", "1.21.1"} {
		if err := tt.Click("下载"); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("安装 " + ver); err != nil {
			t.Fatalf("click install %s: %v", ver, err)
		}
		if err := tt.Click("开始安装"); err != nil {
			t.Fatalf("click start install %s: %v", ver, err)
		}
		for fc.StepAll() > 0 {
		}
		if err := tt.Click("下载"); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, tt, ver+" installed", func() bool {
			_, ok := tt.Find("启动 " + ver)
			return ok
		})
	}
	if got := len(m.launchRecords); got != 0 {
		t.Errorf("launchRecords leaked %d entries for install tasks: %+v", got, m.launchRecords)
	}

	assertCleanTester(t, tt)
}

func TestSettingsShowsBMCLAPIAttribution(t *testing.T) {
	_, _, tt := newWiredTestHarness(t, fakecore.Options{})

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	const want = "游戏文件下载源：BMCLAPI（bangbang93，bmclapidoc.bangbang93.com），失败时自动使用官方源"
	if !tt.HasText(want) {
		t.Errorf("settings page missing BMCLAPI attribution %q; texts=%q", want, tt.Texts())
	}

	assertCleanTester(t, tt)
}
