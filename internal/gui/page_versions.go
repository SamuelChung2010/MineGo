package gui

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/task"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func versionGroup(kind string) int {
	switch kind {
	case "release":
		return 0
	case "snapshot":
		return 1
	default:
		return 2
	}
}

func versionBadge(group int) {
	switch group {
	case 0:
		ui.Badge("正式版").Style(badgeSuccessStyle)
	case 1:
		ui.Badge("快照").Style(badgeAccentStyle)
	default:
		ui.Badge("远古版").Style(badgeMutedStyle)
	}
}

func (m *Model) versionsPage() {
	deletion := m.versionDeletion()
	askDelete := deletion.versionDeleteDialog()
	filtered := ui.NewMemoFunc(func() []meta.ManifestVersion {
		avail := m.availableVersions.Get()
		filter := m.versionFilter.Get()
		query := strings.ToLower(strings.TrimSpace(m.versionSearch.Get()))
		out := make([]meta.ManifestVersion, 0, len(avail))
		for _, v := range avail {
			switch filter {
			case 1:
				if v.Type != "release" {
					continue
				}
			case 2:
				if v.Type != "snapshot" {
					continue
				}
			}
			if query != "" && !strings.Contains(strings.ToLower(v.ID), query) {
				continue
			}
			out = append(out, v)
		}
		slices.SortStableFunc(out, func(a, b meta.ManifestVersion) int { return versionGroup(a.Type) - versionGroup(b.Type) })
		return out
	}, nil)

	// Header.
	ui.Row().Style(pageHeaderRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(sp4)).Children(func() {
			ui.Text("版本列表").Style(pageTitleStyle)
			ui.Text(func() string {
				rel := m.latestRelease.Get()
				snap := m.latestSnapshot.Get()
				if rel == "" && snap == "" {
					if m.versionsLoading.Get() {
						return "正在获取版本列表…"
					}
					return "正式版与快照"
				}
				return fmt.Sprintf("最新正式版：%s · 最新快照：%s", rel, snap)
			}).Style(mutedStyle)
		})
		button("刷新列表").OnClick(func() {
			m.refreshVersionsAndInstancesAsync()
		})
	})

	ui.Text(downloadSourceAttribution).Style(captionStyle)

	ui.Row().Style(pageHeaderRowStyle, s.Wrap(true)).Children(func() {
		ui.SearchField(m.versionSearch).Placeholder("搜索版本号…").Label("搜索版本").Style(flexStyle, searchStyle, s.MinWidth(fieldMinWidth))
		ui.Segmented(m.versionFilter, "全部", "正式版", "快照").Label("版本类型").Style(s.Radius(radiusPill))
	})

	// Error banner if version listing failed.
	ui.Show(func() bool { return m.versionsError.Get() != "" }, func() {
		ui.Row().Style(errorBannerStyle).Children(func() {
			ui.Text(func() string { return "加载版本列表失败：" + m.versionsError.Get() }).Style(errorTextStyle)
		})
	})

	// Loader versions and modpacks have no row in Mojang's manifest.
	local := ui.NewMemoFunc(func() []string {
		known := make(map[string]bool)
		for _, v := range m.availableVersions.Get() {
			known[v.ID] = true
		}
		query := strings.ToLower(strings.TrimSpace(m.versionSearch.Get()))
		var ids []string
		for _, v := range m.installedVersions.Get() {
			if !known[v.ID] && strings.Contains(strings.ToLower(v.ID), query) {
				ids = append(ids, v.ID)
			}
		}
		return ids
	}, nil)
	ui.Show(func() bool { return m.versionFilter.Get() == 0 && len(local.Get()) > 0 }, func() {
		ui.Column().Style(cardStyle).Children(func() {
			ui.Text("本地版本和整合包").Style(cardTitleStyle)
			ui.List(local, func(id string) string { return id }, func(id string, _ ui.ListRow) {
				ui.Row().Style(listItemRowStyle).Children(func() {
					listIcon(iconCube)
					ui.Column().Style(s.Grow(1)).Children(func() {
						ui.Text(id).Style(strongStyle)
						deletion.versionDeleteReason(id)
					})
					button := deletion.versionDeleteButton(id, askDelete)
					// Tab can focus an overscan row below the outer page's viewport.
					button.OnFocus(func(focused bool) {
						if focused && button.FocusVisible() {
							button.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
				})
			}).
				MadeWhileShown(func(string) bool { return true }).
				EstimatedRowHeight(rowHeight).
				Style(s.Gap(sp12)).
				Label("本地版本和整合包")
		})
	})

	// Version list card.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Row().Style(s.Align(s.Center)).Children(func() {
			ui.Text("可安装版本").Style(cardTitleStyle)
			ui.Spacer()
			ui.Text(func() string {
				return fmt.Sprintf("共 %d 个版本", len(filtered.Get()))
			}).Style(captionStyle)
		})

		ui.Show(func() bool { return len(filtered.Get()) == 0 }, func() {
			ui.Show(m.versionsLoading, func() { loadingSkeleton("正在获取版本列表") }, func() {
				emptyState(iconCube, "没找到匹配的版本", "试试其他版本号，或清空筛选条件。", "查看全部版本", func() {
					m.versionSearch.Set("")
					m.versionFilter.Set(0)
					if len(m.availableVersions.Peek()) == 0 {
						m.refreshVersionsAndInstancesAsync()
					}
				})
			})
		})

		// A List that makes its rows only near what the page's ScrollView
		// shows, not ui.For: the page is made anew on every visit, and making
		// and then tearing down a row for each of the manifest's 930 or so
		// versions held the main thread for about 0.3 s on each switch to
		// and from this page (measured on Windows).
		next := staggerRows()
		ui.List(filtered, func(v meta.ManifestVersion) string { return v.ID }, func(v meta.ManifestVersion, row ui.ListRow) {
			group := versionGroup(v.Type)
			ui.Show(func() bool {
				idx := row.Index()
				items := filtered.Get()
				return idx == 0 || idx > 0 && idx < len(items) && versionGroup(items[idx-1].Type) != group
			}, func() {
				ui.Text([...]string{"正式版", "快照", "远古版"}[group]).Style(captionStyle, strongStyle, s.Padding(sp8, sp12))
			})
			versionID := v.ID
			versionType := v.Type
			releaseDate := formatReleaseDate(v.ReleaseTime)

			stateMemo := ui.NewMemo(func() string {
				if m.installingByVersion.Get()[versionID] != "" {
					return "installing"
				}
				for _, iv := range m.installedVersions.Get() {
					if iv.ID == versionID {
						if iv.Complete {
							return "installed"
						}
						return "incomplete"
					}
				}
				return "available"
			})

			ui.Row().Style(listItemRowStyle, next(), s.Gap(sp8), s.Padding(sp4), s.Wrap(true)).Children(func() {
				ui.Box().Style(listIconStyle).Children(func() {
					if group == 1 {
						ui.Image(iconBlockSnapshot).Style(square(sp24))
					} else {
						ui.Image(iconBlockRelease).Style(square(sp24))
					}
				})
				ui.Column().Style(flexStyle, s.MinWidth(versionLabelMinWidth), s.Gap(sp4)).Children(func() {
					ui.Row().Style(s.Gap(sp4), s.Align(s.Center)).Children(func() {
						ui.Text(versionID).Style(strongStyle, s.SingleLine(true), s.MinWidth(0))
						versionBadge(group)
						ui.Show(func() bool {
							return versionID == m.latestRelease.Get() || versionID == m.latestSnapshot.Get()
						}, func() {
							ui.Badge("最新").Style(badgeAccentStyle)
						})
					})
					if releaseDate != "" {
						ui.Text("发布日期：" + releaseDate).Style(captionStyle)
					}
					ui.Show(func() bool { return stateMemo.Get() == "installed" || stateMemo.Get() == "incomplete" }, func() {
						deletion.versionDeleteReason(versionID)
					})
				})

				ui.DynamicOn(stateMemo.Get, func(st string) {
					switch st {
					case "installed":
						ui.Row().Style(s.Gap(sp4), s.Align(s.Center)).Children(func() {
							ui.Badge("已安装").Style(badgeSuccessStyle)
							ghost("去启动").Style(s.Padding(sp4)).Label("启动 " + versionID).OnClick(func() {
								m.selectVersionForLaunch(versionID)
							})
							ghost("安装").Style(s.Padding(sp4)).Label("安装 " + versionID).OnClick(func() {
								m.openInstallPage(versionID, versionType)
							})
							deletion.versionDeleteButton(versionID, askDelete)
						})
					case "incomplete":
						ui.Row().Style(s.Gap(sp4), s.Align(s.Center)).Children(func() {
							ui.Badge("未完成").Style(badgeWarningStyle)
							primary("继续安装").Label("安装 " + versionID).OnClick(func() {
								m.openInstallPage(versionID, versionType)
							})
							deletion.versionDeleteButton(versionID, askDelete)
						})
					case "installing":
						ui.Row().Style(s.Gap(sp4), s.Align(s.Center)).Children(func() {
							ui.Badge("安装中").Style(badgeAccentStyle)
							ghost("查看进度").Label("进度 " + versionID).OnClick(func() {
								m.page.Set(PageDownloads)
							})
						})
					default:
						ghost("安装").Style(s.Padding(sp4)).Label("安装 " + versionID).OnClick(func() {
							m.openInstallPage(versionID, versionType)
						})
					}
				})
			})
		}).
			MadeWhileShown(func(meta.ManifestVersion) bool { return true }).
			EstimatedRowHeight(rowHeight).
			Style(s.Gap(0)).
			Label("可安装版本")
	})
}

func (m *Model) startInstall(versionID string) {
	if m.api == nil {
		return
	}
	id := m.api.Install(versionID)
	next := maps.Clone(m.installingByVersion.Peek())
	if next == nil {
		next = make(map[string]string)
	}
	next[versionID] = string(id)
	m.installingByVersion.Set(next)
}

// selectVersionForLaunch selects an instance of versionID on the home page,
// creating one when the version has none (installed by another launcher).
func (m *Model) selectVersionForLaunch(versionID string) {
	found := false
	for _, in := range m.instances.Peek() {
		if in.VersionID == versionID {
			m.selectInstance(in.ID)
			found = true
			break
		}
	}
	if !found {
		m.ensureInstanceAsync(versionID, true)
	}
	m.page.Set(PageHome)
}

func formatReleaseDate(iso string) string {
	if len(iso) >= 10 {
		return iso[:10]
	}
	return iso
}

// RefreshVersionsSync reloads versions and instances synchronously (for tests).
func (m *Model) RefreshVersionsSync(ctx context.Context) {
	if m.api == nil {
		return
	}
	seq, reqCtx, cancel := m.beginCatalogRefresh(ctx)
	defer cancel()
	snap := m.fetchCatalogSnapshot(reqCtx)
	if m.isStaleCatalog(seq) {
		return
	}
	m.applyCatalogSnapshot(snap)
}

// Use the smallest rune in each SimpleFold cycle so keys agree with
// strings.EqualFold even for e.g. Greek final sigma and the long s.
func versionFoldKey(id string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, id)
}

type versionDeletion struct {
	*Model
	inheritors func(string) string
}

func (m *Model) versionDeletion() versionDeletion {
	// Keep entries for missing parents too: a refresh can remove the row
	// while its confirmation is still open. Only exact IDs count as self.
	type index struct {
		byParent    map[string]string
		withoutSelf map[string]string
	}
	names := ui.NewMemoFunc(func() index {
		children := make(map[string][]string)
		var self []string
		for _, v := range m.installedVersions.Get() {
			if v.InheritsFrom == "" {
				continue
			}
			key := versionFoldKey(v.InheritsFrom)
			children[key] = append(children[key], v.ID)
			if strings.EqualFold(v.InheritsFrom, v.ID) {
				self = append(self, v.ID)
			}
		}
		result := index{make(map[string]string, len(children)), make(map[string]string, len(self))}
		for key, ids := range children {
			result.byParent[key] = strings.Join(ids, "、")
		}
		for _, id := range self {
			ids := slices.Clone(children[versionFoldKey(id)])
			ids = slices.DeleteFunc(ids, func(child string) bool { return child == id })
			result.withoutSelf[id] = strings.Join(ids, "、")
		}
		return result
	}, nil)
	return versionDeletion{m, func(id string) string {
		idx := names.Get()
		if names, ok := idx.withoutSelf[id]; ok {
			return names
		}
		return idx.byParent[versionFoldKey(id)]
	}}
}

// The home picker constructs its controls separately. Keep its single-ID
// lookup so it doesn't build a whole index for each instance.
func (m *Model) pickerDeletion() versionDeletion {
	return versionDeletion{m, func(id string) string {
		var names []string
		for _, v := range m.installedVersions.Get() {
			if v.ID != id && strings.EqualFold(v.InheritsFrom, id) {
				names = append(names, v.ID)
			}
		}
		return strings.Join(names, "、")
	}}
}

func (m *Model) versionDeleteReason(id string) { m.pickerDeletion().versionDeleteReason(id) }
func (m *Model) versionDeleteButton(id string, ask func(string)) {
	m.pickerDeletion().versionDeleteButton(id, ask)
}
func (m *Model) versionDeleteDialog() func(string) { return m.pickerDeletion().versionDeleteDialog() }

func (m versionDeletion) versionDeleteReason(id string) {
	ui.Show(func() bool { return m.inheritors(id) != "" }, func() {
		ui.Text(func() string { return "无法删除，以下版本继承了它：" + m.inheritors(id) }).Style(captionStyle)
	})
}

func (m versionDeletion) versionDeleteButton(id string, ask func(string)) ui.Element {
	return ghost("删除").Label("删除 "+id).Style(s.NoShrink(true), s.Padding(sp4), errorTextStyle).
		Disabled(func() bool {
			return !m.settingsLoaded.Get() || id == "" || m.inheritors(id) != "" || m.installingByVersion.Get()[id] != ""
		}).
		OnClick(func() { ask(id) })
}

// Own the dialog on the page, outside both the transient instance popup
// and the virtualized rows. A selection change cannot retarget a confirmation.
func (m versionDeletion) versionDeleteDialog() func(string) {
	target := ui.NewSignal("")
	ui.DialogFor(target, func(id string, panel ui.Element) {
		root := m.baseSettings.GameRoot
		panel.Label("删除版本").Style(s.MaxWidth(dialogMaxWidth), s.Radius(radiusLarge), s.Gap(sp12))
		ui.Text("确定删除版本 " + id + "？").Style(cardTitleStyle)
		ui.Text("以下目录和使用它的所有游戏配置都会永久删除，无法撤销。")
		ui.Text(filepath.Join(root, "versions", id)).Style(strongStyle)
		ui.Show(func() bool {
			for _, in := range m.instances.Get() {
				if in.VersionID == id && in.Isolated {
					return true
				}
			}
			return false
		}, func() {
			ui.Text("该版本的存档、模组、设置会一起删除").Style(errorTextStyle)
		})
		m.versionDeleteReason(id)
		notice := ui.NewSignal("")
		busy := ui.NewSignal(false)
		ui.Show(func() bool { return notice.Get() != "" }, func() {
			ui.Text(notice).Style(errorTextStyle)
		})
		ctx, cancel := context.WithCancel(m.baseContext())
		ui.OnCleanup(cancel)
		ui.Row().Style(s.Gap(sp8), s.Justify(s.End)).Children(func() {
			button("取消").Disabled(busy).OnClick(func() { target.Set("") })
			button("确认删除").Style(errorTextStyle).
				Disabled(func() bool { return busy.Get() || m.inheritors(id) != "" || notice.Get() != "" }).
				OnClick(func() {
					busy.Set(true)
					post := ui.Current().Post
					go func() {
						ok := m.submitVersionDelete(ctx, root, id)
						post(func() {
							if ctx.Err() != nil {
								return
							}
							busy.Set(false)
							if !ok {
								notice.Set("无法确认游戏目录，请重新读取设置并刷新版本列表。")
								return
							}
							target.Set("")
							m.page.Set(PageDownloads)
						})
					}()
				})
		})
	})
	return func(id string) { target.Set(id) }
}

// A settings save can finish while the dialog is open. Check the displayed
// root and submit under the same save lock, off the main thread.
func (m *Model) submitVersionDelete(ctx context.Context, root, id string) bool {
	m.settingsWriteMu.Lock()
	defer m.settingsWriteMu.Unlock()
	cfg, err := m.api.Settings()
	if err != nil || root == "" || cfg.GameRoot != root || ctx.Err() != nil {
		return false
	}
	// Subscribe before submission: even a very short task can fail after
	// the rename. Apply refreshes the catalog on success only.
	sub := m.api.Subscribe(event.SubscribeOptions{Filter: func(e event.Event) bool {
		return e.ParentID == "" && (e.Kind == event.TaskFinished || e.Kind == event.TaskFailed || e.Kind == event.TaskCancelled)
	}})
	tid := m.api.DeleteVersion(id)
	go m.refreshOnDeleteFailure(m.baseContext(), sub, tid)
	return true
}

func (m *Model) refreshOnDeleteFailure(ctx context.Context, sub event.Subscription, id task.ID) {
	defer sub.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case batch, ok := <-sub.C():
			if !ok {
				return
			}
			for _, e := range batch {
				if e.TaskID == string(id) {
					if e.Kind == event.TaskFailed {
						m.Post(m.refreshVersionsAndInstancesAsync)
					}
					return
				}
			}
		}
	}
}
