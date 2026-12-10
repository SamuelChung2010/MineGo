package gui

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskSummary struct {
	Running        int
	Done           int
	Failed         int
	Cancelled      int
	HasProgress    bool
	Progress       float64
	BytesPerSec    int64
	RemainingFiles int64
}

type stepState int

const (
	stepQueued stepState = iota
	stepActive
	stepDone
	stepFailed
	stepCancelled
)

type stepDisplay struct {
	State  stepState
	Status string
}

func (m *Model) downloadsPage() {
	summary := m.tasks.Select(func(rows *[]TaskRow) taskSummary {
		return summarizeTasks(*rows)
	})

	headerSubtitle := ui.NewMemo(func() string {
		st := summary.Get()
		return fmt.Sprintf("进行中 %d · 已完成 %d · 失败 %d", st.Running, st.Done, st.Failed)
	})

	totalProgressText := ui.NewMemo(func() string {
		return formatTotalProgress(summary.Get())
	})

	totalSpeedText := ui.NewMemo(func() string {
		return formatSummarySpeed(summary.Get().BytesPerSec)
	})

	remainingFilesText := ui.NewMemo(func() string {
		return fmt.Sprintf("%d", summary.Get().RemainingFiles)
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
			ui.Text("任务管理").Style(pageTitleStyle)
			ui.Text(headerSubtitle).Style(mutedStyle)
		})
		ui.Button("清理已完成").
			Disabled(func() bool { return !hasDone.Get() }).
			OnClick(m.clearFinishedTasks)
	})

	// Two-column body: global summary on the left, per-task cards on the right.
	ui.Row().Style(taskManagerBodyStyle).Children(func() {
		// Left summary column.
		ui.Column().Style(taskSummaryColStyle).Children(func() {
			ui.Column().Style(taskMetricBlockStyle).Children(func() {
				ui.Text("总进度").Style(taskMetricTitleStyle)
				ui.Divider()
				ui.Text(totalProgressText).Style(taskMetricValueStyle)
			})
			ui.Column().Style(taskMetricBlockStyle).Children(func() {
				ui.Text("下载速度").Style(taskMetricTitleStyle)
				ui.Divider()
				ui.Text(totalSpeedText).Style(taskMetricValueStyle)
			})
			ui.Column().Style(taskMetricBlockStyle).Children(func() {
				ui.Text("剩余文件").Style(taskMetricTitleStyle)
				ui.Divider()
				ui.Text(remainingFilesText).Style(taskMetricValueStyle)
			})
		})

		// Right task cards column.
		ui.Column().Style(taskCardsColStyle).Children(func() {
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
				rawKind := row.Select(func(r *TaskRow) string { return r.Kind })
				taskKind := ui.NewMemo(func() string {
					if k := rawKind.Get(); k != "" {
						return k
					}
					return m.lookupTaskKind(taskID)
				})
				seenStages := row.SelectFunc(func(r *TaskRow) []string {
					return taskSeenStages(*r)
				}, slices.Equal)
				stepStageIDs := ui.NewMemoFunc(func() []string {
					return mergeExpectedStages(seenStages.Get(), taskKind.Get())
				}, slices.Equal)
				hasSteps := ui.NewMemo(func() bool {
					return len(stepStageIDs.Get()) > 0
				})
				detailText := row.Select(func(r *TaskRow) string {
					return progressDetail(*r)
				})
				speedText := row.Select(func(r *TaskRow) string {
					if r.State == "running" && r.BytesPerSec > 0 {
						return formatSpeed(r.BytesPerSec)
					}
					return ""
				})
				showFooter := ui.NewMemo(func() bool {
					return detailText.Get() != "" || speedText.Get() != ""
				})

				ui.Column().Style(cardStyle).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
						ui.Text(row.Select(func(r *TaskRow) string { return r.Name })).Style(cardTitleStyle, s.Grow(1))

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

					ui.Show(hasSteps, func() {
						ui.Column().Style(taskStepListStyle).Children(func() {
							ui.For(stepStageIDs, func(st string) string { return st }, func(stageID string) {
								stepInfo := ui.NewMemo(func() stepDisplay {
									r := row.Get()
									return computeStepDisplay(r, stepStageIDs.Get(), stageID)
								})
								ui.Row().Style(taskStepRowStyle).Children(func() {
									ui.Text(func() string { return stepInfo.Get().Status }).Style(s.Dynamic(func() s.Attr {
										switch stepInfo.Get().State {
										case stepDone:
											return taskStepDoneStyle
										case stepActive:
											return taskStepActiveStyle
										case stepFailed:
											return taskStepFailedStyle
										default:
											return taskStepQueuedStyle
										}
									}))
									ui.Text(stageLabel(stageID)).Style(s.Dynamic(func() s.Attr {
										switch stepInfo.Get().State {
										case stepQueued, stepCancelled:
											return taskStepLabelMutedStyle
										case stepActive:
											return taskStepLabelActiveStyle
										default:
											return taskStepLabelStyle
										}
									}))
								})
							})
						})
					})

					ui.Show(isRunning, func() {
						ui.ProgressBar(row.Select(func(r *TaskRow) float64 { return r.Fraction() })).
							Style(progressBarStyle).
							Label("任务进度 " + taskID)
					})

					ui.Show(showFooter, func() {
						ui.Row().Style(s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
							ui.Text(detailText).Style(captionStyle)
							ui.Text(speedText).Style(captionStyle)
						})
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
		})
	})
}

func (m *Model) lookupTaskKind(taskID string) string {
	for _, tid := range m.installingByVersion.Get() {
		if tid == taskID {
			return taskKindInstall
		}
	}
	if m.lastLaunchTaskID.Get() == taskID && taskID != "" {
		return taskKindLaunch
	}
	return ""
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

func summarizeTasks(rows []TaskRow) taskSummary {
	var out taskSummary
	out.Progress = -1

	allHaveBytes := true
	var sumBytes, sumBytesTotal int64
	var sumFrac float64
	knownFracCount := 0

	for _, r := range rows {
		switch r.State {
		case "running":
			out.Running++
			if r.BytesPerSec > 0 {
				out.BytesPerSec += r.BytesPerSec
			}
			if r.ItemsTotal > r.Items {
				out.RemainingFiles += r.ItemsTotal - r.Items
			}
			if r.BytesTotal > 0 {
				sumBytes += clampInt64(r.Bytes, 0, r.BytesTotal)
				sumBytesTotal += r.BytesTotal
			} else {
				allHaveBytes = false
			}
			if f := r.Fraction(); f >= 0 {
				sumFrac += clamp01(f)
				knownFracCount++
			}
		case "succeeded":
			out.Done++
		case "failed":
			out.Failed++
		case "cancelled":
			out.Cancelled++
		}
	}

	if out.Running == 0 {
		return out
	}
	if allHaveBytes && sumBytesTotal > 0 {
		out.HasProgress = true
		out.Progress = clamp01(float64(sumBytes) / float64(sumBytesTotal))
		return out
	}
	if knownFracCount > 0 {
		out.HasProgress = true
		out.Progress = clamp01(sumFrac / float64(out.Running))
	}
	return out
}

func formatTotalProgress(st taskSummary) string {
	if !st.HasProgress || st.Progress < 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f %%", clamp01(st.Progress)*100)
}

func formatSummarySpeed(bps int64) string {
	if bps <= 0 {
		return "0 B/s"
	}
	return formatSpeed(bps)
}

func taskSeenStages(r TaskRow) []string {
	if r.Stage == "" || slices.Contains(r.Stages, r.Stage) {
		return r.Stages
	}
	return appendUniqueStage(r.Stages, r.Stage)
}

var canonicalStageOrder = map[string]int{
	"resolve":      0,
	"plan":         1,
	"download":     2,
	"post-process": 3,
	"java":         4,
	"java-runtime": 5,
	"launch":       6,
}

func mergeExpectedStages(seen []string, kind string) []string {
	expected := expectedTaskStages[kind]
	if len(expected) == 0 {
		return seen
	}
	expectedSet := make(map[string]bool, len(expected))
	for _, st := range expected {
		expectedSet[st] = true
	}
	var leading []string
	after := make(map[string][]string)
	lastExpected := ""
	for _, st := range seen {
		if expectedSet[st] {
			lastExpected = st
			continue
		}
		if ord, ok := canonicalStageOrder[st]; ok {
			anchor := ""
			for _, exp := range expected {
				if expOrd, ok := canonicalStageOrder[exp]; ok && expOrd < ord {
					anchor = exp
				}
			}
			if anchor == "" {
				leading = append(leading, st)
			} else {
				after[anchor] = append(after[anchor], st)
			}
			continue
		}
		if lastExpected == "" {
			leading = append(leading, st)
		} else {
			after[lastExpected] = append(after[lastExpected], st)
		}
	}
	out := make([]string, 0, len(expected)+len(seen))
	out = append(out, leading...)
	for _, st := range expected {
		out = append(out, st)
		if extras := after[st]; len(extras) > 0 {
			out = append(out, extras...)
		}
	}
	return out
}

func computeStepDisplay(r TaskRow, stages []string, stageID string) stepDisplay {
	if r.State == "succeeded" {
		return stepDisplay{State: stepDone, Status: "✓"}
	}
	if stageID == r.Stage && r.Stage != "" {
		switch r.State {
		case "failed":
			return stepDisplay{State: stepFailed, Status: "✗"}
		case "cancelled":
			return stepDisplay{State: stepCancelled, Status: "已取消"}
		default:
			if f := r.Fraction(); f >= 0 {
				return stepDisplay{State: stepActive, Status: fmt.Sprintf("%.0f%%", clamp01(f)*100)}
			}
			return stepDisplay{State: stepActive, Status: "…"}
		}
	}
	if slices.Contains(r.Stages, stageID) {
		return stepDisplay{State: stepDone, Status: "✓"}
	}
	if r.Stage != "" {
		curIdx := slices.Index(stages, r.Stage)
		idx := slices.Index(stages, stageID)
		if curIdx >= 0 && idx >= 0 && idx < curIdx {
			return stepDisplay{State: stepDone, Status: "✓"}
		}
	}
	return stepDisplay{State: stepQueued, Status: "…"}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func progressDetail(r TaskRow) string {
	switch {
	case r.BytesTotal > 0 && r.ItemsTotal > 0:
		return fmt.Sprintf("%s / %s（%d / %d 项）", formatBytes(r.Bytes), formatBytes(r.BytesTotal), r.Items, r.ItemsTotal)
	case r.BytesTotal > 0:
		return fmt.Sprintf("%s / %s", formatBytes(r.Bytes), formatBytes(r.BytesTotal))
	case r.ItemsTotal > 0:
		return fmt.Sprintf("%d / %d 项", r.Items, r.ItemsTotal)
	case r.State == "running":
		return "等待进度更新"
	default:
		return ""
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
