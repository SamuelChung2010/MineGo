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
		ui.Column().Style(s.Grow(1), s.Gap(sp4)).Children(func() {
			ui.Text("管理内容").Style(pageTitleStyle)
			if ok {
				ui.Text(instanceBaseLabel(in)).Style(mutedStyle, s.SingleLine(true))
			}
		})
		button("返回启动页").OnClick(func() { m.SetPage(PageHome) })
	})
	if !ok || m.api == nil {
		emptyState(iconCube, "先选一个版本", "选择版本后就能管理它的模组、资源包和存档。", "切换版本", func() { m.SetPage(PageHome) })
		return
	}
	tab := ui.NewSignal(0)
	ui.Segmented(tab, "模组", "光影", "资源包", "数据包").Label("内容类型")
	ui.DynamicOn(tab.Get, func(index int) {
		typ := [...]content.ProjectType{content.Mod, content.Shader, content.ResourcePack, content.Datapack}[index]
		ui.Column().Style(sectionStyle, pageMotion).Children(func() { m.instanceContentTab(in, typ) })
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
			dir, err := m.api.ContentDirectory(ctx, in.ID, t, save)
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
		ui.Row().Style(s.Gap(sp12), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.SearchField(query).Placeholder("搜索名称、文件名或作者").Label("搜索已安装内容").Style(searchStyle, flexStyle, s.MinWidth(searchMinWidth))
			button("打开文件夹").Disabled(func() bool { return busy.Get() || needsWorld && world.Get() == "" }).OnClick(openFolder)
			button("刷新").Disabled(busy).OnClick(func() { refresh(nil) })
		})
		if !in.Isolated {
			ui.Text("此目录为所有未隔离版本共用").Style(mutedStyle)
		}
		if needsWorld {
			ui.Row().Style(s.Gap(sp8), s.Align(s.Center)).Children(func() {
				ui.Text("世界").Style(strongStyle)
				ui.Select(world, worlds).Label("选择世界").Disabled(func() bool { return busy.Get() || len(worlds.Get()) == 0 })
			})
		}
		ui.Show(func() bool { return notice.Get() != "" }, func() { ui.Text(notice).Style(errorTextStyle) })
		ui.DynamicOn(func() string {
			switch {
			case busy.Get():
				return "loading"
			case needsWorld && world.Get() == "":
				return "world"
			case len(rows.Get()) == 0:
				return "empty"
			case len(filtered.Get()) == 0:
				return "filtered"
			default:
				return "list"
			}
		}, func(state string) {
			switch state {
			case "loading":
				loadingSkeleton("处理中…")
			case "world":
				ui.Show(func() bool { return len(worlds.Get()) == 0 }, func() {
					emptyState(iconGrid, "没有可用的世界", "进入游戏创建世界后再刷新。", "刷新世界", func() { refresh(nil) })
				}, func() {
					ui.Text("请先选择世界").Style(captionStyle)
				})
			case "empty":
				emptyState(projectTypeIcon(t), "此目录中暂无内容", "放入文件后，刷新就能看到。", "重新读取目录", func() { refresh(nil) })
			case "filtered":
				emptyState(projectTypeIcon(t), "没有匹配的内容", "尝试其他名称、文件名或作者。", "清空搜索", func() { query.Set("") })
			case "list":
				ui.Text(func() string { return fmt.Sprintf("共 %d 项", len(filtered.Get())) }).Style(captionStyle)
			}
		})
		ui.Show(func() bool { return !busy.Get() && len(filtered.Get()) > 0 }, func() {
			next := staggerRows()
			ui.List(filtered, func(row installedRow) string { return row.FileName }, func(row installedRow, _ ui.ListRow) {
				installedContentRow(row, next(), func(enabled bool) {
					refresh(func(save string) error { return m.api.SetContentEnabled(ctx, in.ID, t, save, row.FileName, enabled) })
				}, func() {
					refresh(func(save string) error { return m.api.DeleteContent(ctx, in.ID, t, save, row.FileName) })
				})
			}).MadeWhileShown(func(installedRow) bool { return true }).EstimatedRowHeight(rowHeight).Style(s.Gap(0)).Label("已安装内容")
		})
	})
}

func installedContentRow(row installedRow, entrance s.Attr, toggle func(bool), remove func()) {
	enabled := ui.NewSignal(row.Enabled)
	asking := ui.NewSignal(false)
	ui.Box().Style(s.Width(s.Fill), entrance).Children(func() {
		ui.Row().Style(listItemRowStyle, s.When(!row.Enabled, s.Opacity(.6))).Children(func() {
			ui.Image(func() ui.ImageSource { return row.icon }).Style(listIconStyle)
			ui.Column().Style(flexStyle, s.Gap(sp4)).Children(func() {
				ui.Text(cmp.Or(row.Name, row.FileName)).Style(strongStyle, s.SingleLine(true))
				ui.Row().Style(lineStyle).Children(func() {
					if row.Version != "" {
						ui.Text(row.Version).Style(captionStyle, s.SingleLine(true))
					}
					if row.Author != "" {
						ui.Text(row.Author).Style(captionStyle, s.SingleLine(true))
					}
					if row.Name != "" {
						ui.Text(row.FileName).Style(captionStyle, s.SingleLine(true), flexStyle)
					}
				})
			})
			label := "已启用"
			if !row.Enabled {
				label = "已禁用"
			}
			ui.Switch(enabled, label).Label("切换 " + row.FileName).Style(s.NoShrink(true))
			ghost("删除").Label("删除 "+row.FileName).Style(s.NoShrink(true), errorTextStyle).OnClick(func() { asking.Set(true) })
		})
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
