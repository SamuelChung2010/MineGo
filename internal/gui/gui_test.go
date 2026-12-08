package gui

import (
	"context"
	"sync"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/egoist/mygo/ui"
)

// The sidebar switches pages; events from Core show on the downloads page.
func TestNavigationAndDownloads(t *testing.T) {
	m := NewModel()
	tt := ui.NewTester(m.View, 960, 600)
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
		{Kind: event.TaskProgress, TaskID: "t1", Stage: "assets", Progress: event.Progress{Bytes: 50, BytesTotal: 200}},
		{Kind: event.TaskStarted, TaskID: "t1.1", ParentID: "t1", Name: "child, not listed"},
	})
	tt.Frame()
	if !tt.HasText("安装 1.20.1 · assets · 25%") {
		t.Errorf("progress not shown: %q", tt.Texts())
	}
	if tt.HasText("没有任务") || tt.HasText("child, not listed") {
		t.Errorf("unexpected texts: %q", tt.Texts())
	}

	m.Apply([]event.Event{{Kind: event.TaskFailed, TaskID: "t1", Err: &event.ErrorInfo{Code: "download.checksum", Message: "checksum mismatch"}}})
	tt.Frame()
	if !tt.HasText("失败：checksum mismatch") {
		t.Errorf("failure not shown: %q", tt.Texts())
	}

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("游戏目录") {
		t.Errorf("settings page not shown: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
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
