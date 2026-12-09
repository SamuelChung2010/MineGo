package gui

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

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
	sub := fc.Subscribe(event.SubscribeOptions{})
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
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("没有任务") {
		t.Fatalf("downloads page not shown: %q", tt.Texts())
	}

	m.Apply([]event.Event{
		{Kind: event.TaskStarted, TaskID: "t1", Name: "安装 1.20.1"},
		{Kind: event.TaskProgress, TaskID: "t1", Stage: "assets", Progress: event.Progress{Bytes: 50, BytesTotal: 200, BytesPerSec: 2 * 1024 * 1024}},
		{Kind: event.TaskStarted, TaskID: "t1.1", ParentID: "t1", Name: "child, not listed"},
	})
	tt.Frame()
	if !tt.HasText("安装 1.20.1 · assets · 25%") {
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
	if !tt.HasText("失败：checksum mismatch") || !tt.HasText("失败原因：checksum mismatch") {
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

	if !tt.HasText("启动游戏") || !tt.HasText("尚未启动") || !tt.HasText("原版 1.21.4") {
		t.Fatalf("unexpected initial home page: %q", tt.Texts())
	}

	// Empty player name should show validation message instead of launching.
	clearAndType(t, tt, "离线玩家名", "")
	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("请输入离线玩家名") {
		t.Errorf("expected empty player name validation, got %q", tt.Texts())
	}

	// Select second instance and enter a new offline player name.
	if err := tt.Click("选择实例"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("原版 1.20.1"); err != nil {
		t.Fatal(err)
	}
	clearAndType(t, tt, "离线玩家名", "Alex")

	if err := tt.Click("启动游戏"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "launching state", func() bool {
		return tt.HasText("启动中")
	})

	// Step 1: verify files.
	fc.StepAll()
	waitUntil(t, tt, "verify stage", func() bool {
		return tt.HasText("校验游戏文件")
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

	if err := tt.Click("版本"); err != nil {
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
	if !tt.HasExactText("1.12.2") || tt.HasExactText("1.21.4") {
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

	// 1. Install success: 1.12.2 -> Downloads progress & speed -> Complete -> Versions shows 已安装.
	if err := tt.Click("版本"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("安装 1.12.2"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "install 1.12.2 started", func() bool {
		return tt.HasText("安装 Minecraft 1.12.2")
	})

	fc.StepAll()
	waitUntil(t, tt, "install 1.12.2 progress and speed", func() bool {
		return tt.HasText("下载版本文件") && tt.HasText("MB/s")
	})

	for fc.StepAll() > 0 {
	}
	waitUntil(t, tt, "install 1.12.2 completed", func() bool {
		return tt.HasText("安装 Minecraft 1.12.2 · 校验并整理文件 · 完成")
	})

	// Switching back to Versions should show 1.12.2 as installed (async refresh).
	if err := tt.Click("版本"); err != nil {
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
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "install 25w13a started", func() bool {
		return tt.HasText("安装 Minecraft 25w13a")
	})
	for fc.StepAll() > 0 {
	}
	waitUntil(t, tt, "install 25w13a failed", func() bool {
		return tt.HasText("失败原因：SHA-1 校验失败")
	})

	// 3. Install cancel: 25w14a -> Downloads click cancel -> shows 已取消.
	if err := tt.Click("版本"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("安装 25w14a"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "install 25w14a started", func() bool {
		return tt.HasText("安装 Minecraft 25w14a")
	})
	fc.StepAll()
	waitUntil(t, tt, "install 25w14a running", func() bool {
		return tt.HasText("安装 Minecraft 25w14a · 下载版本文件")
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
