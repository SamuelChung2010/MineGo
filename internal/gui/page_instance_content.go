package gui

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *Model) instanceContentPage() {
	in, ok := m.selectedInstancePeek()
	ui.Row().Style(pageHeaderRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
			ui.Text("管理内容").Style(pageTitleStyle)
			if ok {
				ui.Text(instanceBaseLabel(in)).Style(mutedStyle, s.SingleLine(true))
			}
		})
		ui.Button("返回启动页").OnClick(func() { m.SetPage(PageHome) })
	})
	if !ok || m.api == nil {
		ui.Text("请先选择游戏实例").Style(mutedStyle)
		return
	}
	tab := ui.NewSignal(0)
	ui.Segmented(tab, "模组", "光影", "资源包", "数据包").Label("内容类型")
	ui.DynamicOn(tab.Get, func(index int) {
		typ := [...]content.ProjectType{content.Mod, content.Shader, content.ResourcePack, content.Datapack}[index]
		m.instanceContentTab(in, typ)
	})
}

type installedRow struct {
	content.LocalFile
	icon ui.ImageSource
}

func installedRows(ctx context.Context, files []content.LocalFile, t content.ProjectType) []installedRow {
	rows := make([]installedRow, 0, len(files))
	for _, file := range files {
		if ctx.Err() != nil {
			return nil
		}
		var icon ui.ImageSource = projectTypeIcon(t)
		if len(file.Icon) > 0 {
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(file.Icon)); err == nil && cfg.Width <= 4096 && cfg.Height <= 4096 {
				if bmp, err := ui.DecodeBitmapScaled(file.Icon, 80); err == nil {
					icon = bmp
				}
			}
			file.Icon = nil
		}
		rows = append(rows, installedRow{file, icon})
	}
	return rows
}

func (m *Model) instanceContentTab(in instance.Instance, t content.ProjectType) {
	c := ui.Current()
	ctx, cancel := context.WithCancel(m.baseContext())
	ui.OnCleanup(cancel)
	world := ui.NewSignal("")
	worlds := ui.NewSignalFunc([]string(nil), slices.Equal)
	query := ui.NewSignal("")
	busy := ui.NewSignal(false)
	notice := ui.NewSignal("")
	rows := ui.NewSignalFunc([]installedRow(nil), nil)
	needsWorld := t == content.Datapack
	// One operation at a time per tab. Reload after failures too, so a
	// failed rename always restores the switch to the actual on-disk state.
	refresh := func(change func(string) error) {
		if busy.Peek() {
			return
		}
		save := world.Peek()
		busy.Set(true)
		notice.Set("")
		go func() {
			var saves []string
			var files []content.LocalFile
			var err, changeErr error
			if change != nil {
				changeErr = change(save)
			}
			if needsWorld {
				saves, err = m.api.Worlds(ctx, in.ID)
			}
			missing := needsWorld && !slices.Contains(saves, save)
			if err == nil && !missing {
				files, err = m.api.InstalledContent(ctx, in.ID, t, save)
			}
			loaded := installedRows(ctx, files, t)
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				busy.Set(false)
				if needsWorld {
					worlds.Set(saves)
					if missing && save != "" {
						world.Set("")
					}
				}
				rows.Set(loaded)
				switch {
				case errors.Is(changeErr, fs.ErrExist):
					notice.Set("目标名称已存在，未覆盖。请先处理同名文件。")
				case changeErr != nil:
					notice.Set("操作失败：" + changeErr.Error())
				case err != nil:
					notice.Set("读取失败：" + err.Error())
				}
			})
		}()
	}
	ui.Watch(world.Get, func(_, _ string) { refresh(nil) })
	openFolder := func() {
		save := world.Peek()
		busy.Set(true)
		notice.Set("")
		go func() {
			cfg, err := m.api.Settings()
			var dir string
			if err == nil {
				dir, err = instance.GameDir(cfg.GameRoot, in)
			}
			if err == nil {
				dir, err = content.LocalDirectory(cfg.GameRoot, dir, t, save)
			}
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				busy.Set(false)
				if err == nil {
					err = mygo.Shell.OpenPath(dir)
				}
				if err != nil {
					notice.Set("无法打开文件夹：" + err.Error())
				}
			})
		}()
	}
	filtered := ui.NewMemoFunc(func() []installedRow {
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		all := rows.Get()
		if q == "" {
			return all
		}
		var result []installedRow
		for _, r := range all {
			if strings.Contains(strings.ToLower(strings.Join([]string{r.Name, r.FileName, r.Author, r.Version}, " ")), q) {
				result = append(result, r)
			}
		}
		return result
	}, nil)

	ui.Column().Style(cardStyle).Children(func() {
		ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.SearchField(query).Placeholder("搜索名称、文件名或作者").Label("搜索已安装内容").Style(s.Grow(1), s.MinWidth(180))
			ui.Button("打开文件夹").Disabled(func() bool { return busy.Get() || needsWorld && world.Get() == "" }).OnClick(openFolder)
			ui.Button("刷新").Disabled(busy).OnClick(func() { refresh(nil) })
		})
		if !in.Isolated {
			ui.Text("此目录为所有未隔离版本共用").Style(mutedStyle)
		}
		if needsWorld {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text("世界").Style(strongStyle)
				ui.Select(world, worlds).Label("选择世界").Disabled(func() bool { return busy.Get() || len(worlds.Get()) == 0 })
			})
		}
		ui.Show(func() bool { return notice.Get() != "" }, func() { ui.Text(notice).Style(errorTextStyle) })
		ui.Text(func() string {
			switch {
			case busy.Get():
				return "处理中…"
			case needsWorld && world.Get() == "":
				if len(worlds.Get()) == 0 {
					return "没有可用的世界"
				}
				return "请先选择世界"
			case len(rows.Get()) == 0:
				return "此目录中暂无内容"
			case len(filtered.Get()) == 0:
				return "没有匹配的内容"
			default:
				return fmt.Sprintf("共 %d 项", len(filtered.Get()))
			}
		}).Style(captionStyle)
		ui.Show(func() bool { return !busy.Get() && len(filtered.Get()) > 0 }, func() {
			ui.List(filtered, func(row installedRow) string { return row.FileName }, func(row installedRow, _ ui.ListRow) {
				installedContentRow(row, func(enabled bool) {
					refresh(func(save string) error { return m.api.SetContentEnabled(ctx, in.ID, t, save, row.FileName, enabled) })
				}, func() {
					refresh(func(save string) error { return m.api.DeleteContent(ctx, in.ID, t, save, row.FileName) })
				})
			}).MadeWhileShown(func(installedRow) bool { return true }).EstimatedRowHeight(68).Style(s.Gap(8)).Label("已安装内容")
		})
	})
}

func installedContentRow(row installedRow, toggle func(bool), remove func()) {
	enabled := ui.NewSignal(row.Enabled)
	asking := ui.NewSignal(false)
	ui.Row().Style(listItemRowStyle).Children(func() {
		icon := ui.Image(func() ui.ImageSource { return row.icon }).Style(s.Width(36), s.Height(36), s.NoShrink(true))
		if !row.Enabled {
			icon.Style(s.Opacity(0.45))
		}
		ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				name := ui.Text(cmp.Or(row.Name, row.FileName)).Style(strongStyle, s.SingleLine(true))
				if !row.Enabled {
					name.Style(mutedStyle)
				}
				if row.Version != "" {
					ui.Text(row.Version).Style(captionStyle, s.SingleLine(true))
				}
				if row.Author != "" {
					ui.Text(row.Author).Style(captionStyle, s.SingleLine(true))
				}
			})
			if row.Name != "" {
				ui.Text(row.FileName).Style(captionStyle, s.SingleLine(true))
			}
		})
		label := "已启用"
		if !row.Enabled {
			label = "已禁用"
		}
		ui.Switch(enabled, label).Label("切换 " + row.FileName).Style(s.NoShrink(true))
		ui.Button("删除").Label("删除 " + row.FileName).Style(s.NoShrink(true)).OnClick(func() { asking.Set(true) })
	})
	ui.Watch(enabled.Get, func(value, _ bool) {
		if value != row.Enabled {
			toggle(value)
		}
	})
	message := "将永久删除「" + row.FileName + "」。此操作无法撤销。"
	if row.IsDir {
		message = "将永久删除文件夹「" + row.FileName + "」及其中的所有内容。此操作无法撤销。"
	}
	ui.AlertDialog(asking, "确认删除？", message, ui.AlertButton{Label: "取消"}, ui.AlertButton{Label: "确认删除", Destructive: true, OnClick: remove})
}
