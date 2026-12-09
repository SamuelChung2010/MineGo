// Package gui is MineGo's interface, drawn with MyGo's native UI
// (github.com/egoist/mygo/ui, locked at v1.0.0-beta.8; ADR 0001).
//
// The GUI owns no game logic: it shows Core's state and sends Core
// commands (core.API). Core's events reach it through Pump, which moves each
// batch (at most ~10 per second, coalesced by the bus) onto the main thread
// with one post, where Model.Apply folds it into signals.
//
// MyGo rules that apply here (MyGo's mygo-maintenance skill, docs/ui/*):
// views run once; state lives in signals; signals are written on the main
// thread only (handlers, ui.Context.Post, mygo.Window.Update); a signal read
// outside a binding reads once. Tests use ui.NewTester and must keep
// tt.Untracked() empty; `go tool mygo vet ./internal/gui` checks the rest.
//
// Status: Phase 0 skeleton. Navigation, the event pump and the downloads
// list work and are tested; every page's content is a placeholder for the
// GUI tasks in docs/ROADMAP.md.
package gui

import (
	"fmt"

	"github.com/SamuelChung2010/MineGo/core/event"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Page IDs, the sidebar's item IDs.
const (
	PageHome      = "home"
	PageVersions  = "versions"
	PageDownloads = "downloads"
	PageSettings  = "settings"
)

// TaskRow is one task as the downloads page shows it.
type TaskRow struct {
	ID         string
	Name       string
	Stage      string
	State      string // "running", "succeeded", "failed", "cancelled"
	Bytes      int64
	BytesTotal int64
	Items      int64
	ItemsTotal int64
	Err        string
}

// Fraction is the task's progress from 0 to 1, or -1 when unknown.
func (r TaskRow) Fraction() float64 {
	switch {
	case r.BytesTotal > 0:
		return float64(r.Bytes) / float64(r.BytesTotal)
	case r.ItemsTotal > 0:
		return float64(r.Items) / float64(r.ItemsTotal)
	}
	return -1
}

// Model is the GUI's state. Create it on any goroutine; use it on the main
// thread.
type Model struct {
	page  *ui.Signal[string]
	tasks *ui.Signal[[]TaskRow]
}

// NewModel returns the initial state: the home page, no tasks.
func NewModel() *Model {
	return &Model{
		page:  ui.NewSignal(PageHome),
		tasks: ui.NewSignalFunc([]TaskRow(nil), nil),
	}
}

// Apply folds a batch of Core events into the model. It must run on the
// main thread (inside a post), as it writes signals.
func (m *Model) Apply(batch []event.Event) {
	rows := append([]TaskRow(nil), m.tasks.Peek()...)
	index := make(map[string]int, len(rows))
	for i, r := range rows {
		index[r.ID] = i
	}
	for _, e := range batch {
		if e.TaskID == "" || e.ParentID != "" {
			continue // the downloads page lists top-level tasks only
		}
		i, ok := index[e.TaskID]
		if !ok {
			rows = append(rows, TaskRow{ID: e.TaskID, Name: e.TaskID, State: "running"})
			i = len(rows) - 1
			index[e.TaskID] = i
		}
		r := &rows[i]
		if e.Name != "" {
			r.Name = e.Name
		}
		if e.Stage != "" {
			r.Stage = e.Stage
		}
		switch e.Kind {
		case event.TaskProgress:
			p := e.Progress
			r.Bytes, r.BytesTotal, r.Items, r.ItemsTotal = p.Bytes, p.BytesTotal, p.Items, p.ItemsTotal
		case event.TaskFinished:
			r.State = "succeeded"
		case event.TaskFailed:
			r.State = "failed"
			if e.Err != nil {
				r.Err = e.Err.Message
			}
		case event.TaskCancelled:
			r.State = "cancelled"
		}
	}
	m.tasks.Set(rows)
}

var (
	rootStyle    = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	sidebarStyle = s.Of(s.Width(200), s.Height(s.Fill))
	contentStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(12))
	titleStyle   = s.Of(s.FontSize(22), s.FontWeight(s.Bold))
	mutedStyle   = s.TextColor(s.Palette.TextMuted)
)

// View is the main window's interface. It runs once, as the window opens.
func (m *Model) View() {
	ui.Row().Style(rootStyle).Children(func() {
		ui.Sidebar(m.page, func() {
			ui.SidebarSection("MineGo", nil, func() {
				ui.SidebarItem(PageHome, nil, "启动")
				ui.SidebarItem(PageVersions, nil, "版本")
				ui.SidebarItem(PageDownloads, nil, "下载")
				ui.SidebarItem(PageSettings, nil, "设置")
			})
		}).Style(sidebarStyle)
		ui.Column().Style(contentStyle).Children(func() {
			ui.Dynamic(func() {
				switch m.page.Get() {
				case PageVersions:
					placeholder("版本列表", "安装与管理 Minecraft 版本。")
				case PageDownloads:
					m.downloads()
				case PageSettings:
					placeholder("设置", "游戏目录、Java、内存、下载源与代理。")
				default:
					placeholder("启动游戏", "选择实例与账户后启动。")
				}
			})
		})
	})
}

func placeholder(title, what string) {
	ui.Text(title).Style(titleStyle)
	ui.Text(what).Style(mutedStyle)
	ui.Text("Phase 0 骨架：此页面尚未实现。").Style(mutedStyle)
}

func (m *Model) downloads() {
	ui.Text("下载").Style(titleStyle)
	ui.Show(func() bool { return len(m.tasks.Get()) == 0 }, func() {
		ui.Text("没有任务").Style(mutedStyle)
	})
	ui.For(m.tasks, func(r TaskRow) string { return r.ID }, func(r TaskRow) {
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Text(rowText(r))
			ui.ProgressBar(r.Fraction())
		})
	})
}

func rowText(r TaskRow) string {
	text := r.Name
	if r.Stage != "" {
		text += " · " + r.Stage
	}
	switch r.State {
	case "succeeded":
		return text + " · 完成"
	case "failed":
		return text + " · 失败：" + r.Err
	case "cancelled":
		return text + " · 已取消"
	}
	if f := r.Fraction(); f >= 0 {
		return fmt.Sprintf("%s · %.0f%%", text, f*100)
	}
	return text
}
