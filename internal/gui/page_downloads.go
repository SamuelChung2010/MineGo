package gui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *Model) downloadsPage() {
	summary := m.tasks.Select(func(rows *[]TaskRow) string {
		var running, done, failed int
		for _, r := range *rows {
			switch r.State {
			case "running":
				running++
			case "succeeded":
				done++
			case "failed":
				failed++
			}
		}
		return fmt.Sprintf("进行中 %d · 已完成 %d · 失败 %d", running, done, failed)
	})

	hasDone := m.tasks.Select(func(rows *[]TaskRow) bool {
		for _, r := range *rows {
			if r.State != "running" {
				return true
			}
		}
		return false
	})

	isEmpty := m.tasks.Select(func(rows *[]TaskRow) bool {
		return len(*rows) == 0
	})

	// Page header.
	ui.Row().Style(pageHeaderRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
			ui.Text("下载与任务").Style(pageTitleStyle)
			ui.Text(summary).Style(mutedStyle)
		})
		ui.Button("清理已完成").
			Disabled(func() bool { return !hasDone.Get() }).
			OnClick(m.clearFinishedTasks)
	})

	// Empty state card.
	ui.Show(isEmpty, func() {
		ui.Column().Style(cardStyle, s.Align(s.Start)).Children(func() {
			ui.Text("没有任务").Style(cardTitleStyle)
			ui.Text("前往「版本」页面选择游戏版本开始安装，或在「启动」页面启动实例。").Style(mutedStyle)
			ui.Button("前往版本列表").OnClick(func() {
				m.page.Set(PageVersions)
			})
		})
	})

	// Task cards kept alive across progress updates via ForStore.
	ui.ForStore(m.tasks, taskRowKey, func(row *ui.Store[TaskRow]) {
		taskID := row.Peek().ID
		isRunning := row.Select(func(r *TaskRow) bool { return r.State == "running" })
		isFailed := row.Select(func(r *TaskRow) bool { return r.State == "failed" && r.Err != "" })

		ui.Column().Style(cardStyle).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(row.Select(func(r *TaskRow) string { return r.Name })).Style(cardTitleStyle)
					ui.Text(row.Select(func(r *TaskRow) string { return rowText(*r) })).Style(captionStyle)
				})

				ui.Badge(row.Select(func(r *TaskRow) string {
					switch r.State {
					case "succeeded":
						return "完成"
					case "failed":
						return "失败"
					case "cancelled":
						return "已取消"
					default:
						return "进行中"
					}
				})).Style(s.Dynamic(func() s.Attr {
					switch row.Get().State {
					case "succeeded":
						return badgeSuccessStyle
					case "failed":
						return badgeDangerStyle
					case "cancelled":
						return badgeMutedStyle
					default:
						return badgeAccentStyle
					}
				}))

				ui.Show(isRunning, func() {
					ui.Button("取消").Label("取消 " + taskID).OnClick(func() {
						m.cancelTask(taskID)
					})
				})
			})

			ui.ProgressBar(row.Select(func(r *TaskRow) float64 { return r.Fraction() })).
				Style(progressBarStyle).
				Label("任务进度 " + taskID)

			ui.Row().Style(s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				ui.Text(row.Select(func(r *TaskRow) string { return progressDetail(*r) })).Style(captionStyle)
				ui.Text(row.Select(func(r *TaskRow) string {
					if r.State == "running" && r.BytesPerSec > 0 {
						return formatSpeed(r.BytesPerSec)
					}
					return ""
				})).Style(captionStyle)
			})

			ui.Show(isFailed, func() {
				ui.Column().Style(errorBannerStyle, s.Gap(4)).Children(func() {
					hint := row.Select(func(r *TaskRow) string { return errorHint(r.ErrCode) })
					ui.Show(func() bool { return hint.Get() != "" }, func() {
						ui.Text(hint).Style(errorTextStyle, strongStyle)
					})
					ui.Text(row.Select(func(r *TaskRow) string {
						if r.ErrCode != "" {
							return fmt.Sprintf("失败原因：%s（%s）", r.Err, r.ErrCode)
						}
						return "失败原因：" + r.Err
					})).Style(errorTextStyle)
				})
			})
		})
	})
}

func (m *Model) clearFinishedTasks() {
	m.tasks.Update(func(rows *[]TaskRow) {
		kept := make([]TaskRow, 0, len(*rows))
		for _, r := range *rows {
			if r.State == "running" {
				kept = append(kept, r)
			}
		}
		*rows = kept
	})
}

func rowText(r TaskRow) string {
	text := r.Name
	if r.Stage != "" {
		text += " · " + stageLabel(r.Stage)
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

func progressDetail(r TaskRow) string {
	switch {
	case r.BytesTotal > 0 && r.ItemsTotal > 0:
		return fmt.Sprintf("%s / %s（%d / %d 项）", formatBytes(r.Bytes), formatBytes(r.BytesTotal), r.Items, r.ItemsTotal)
	case r.BytesTotal > 0:
		return fmt.Sprintf("%s / %s", formatBytes(r.Bytes), formatBytes(r.BytesTotal))
	case r.ItemsTotal > 0:
		return fmt.Sprintf("%d / %d 项", r.Items, r.ItemsTotal)
	default:
		return "等待进度更新"
	}
}

func formatBytes(b int64) string {
	const (
		kb = 1024.0
		mb = kb * 1024
		gb = mb * 1024
	)
	v := float64(b)
	switch {
	case v >= gb:
		return fmt.Sprintf("%.2f GB", v/gb)
	case v >= mb:
		return fmt.Sprintf("%.1f MB", v/mb)
	case v >= kb:
		return fmt.Sprintf("%.1f KB", v/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func formatSpeed(bps int64) string {
	if bps <= 0 {
		return ""
	}
	return formatBytes(bps) + "/s"
}
