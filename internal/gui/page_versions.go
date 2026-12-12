package gui

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/task"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *Model) versionsPage() {
	askDelete := m.versionDeleteDialog()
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
		return out
	}, nil)

	// Header.
	ui.Row().Style(pageHeaderRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
			ui.Text("版本列表").Style(pageTitleStyle)
			ui.Text(func() string {
				rel := m.latestRelease.Get()
				snap := m.latestSnapshot.Get()
				if rel == "" && snap == "" {
					if m.versionsLoading.Get() {
						return "正在获取版本列表…"
					}
					return "浏览并安装 Minecraft 正式版与快照"
				}
				return fmt.Sprintf("最新正式版：%s · 最新快照：%s", rel, snap)
			}).Style(mutedStyle)
			ui.Text(downloadSourceAttribution).Style(captionStyle)
		})
		ui.Button("刷新列表").OnClick(func() {
			m.refreshVersionsAndInstancesAsync()
		})
	})

	// Filter & search card.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.Segmented(m.versionFilter, "全部", "正式版", "快照").Label("版本类型")
			ui.Spacer()
			ui.SearchField(m.versionSearch).
				Placeholder("搜索版本号…").
				Label("搜索版本").
				Style(s.Width(220))
		})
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
			ui.For(local, func(id string) string { return id }, func(id string) {
				ui.Row().Style(listItemRowStyle).Children(func() {
					ui.Column().Style(s.Grow(1)).Children(func() {
						ui.Text(id).Style(strongStyle)
						m.versionDeleteReason(id)
					})
					m.versionDeleteButton(id, askDelete)
				})
			})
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
			ui.Text("没有符合条件的版本").Style(mutedStyle)
		})

		// A List that makes its rows only near what the page's ScrollView
		// shows, not ui.For: the page is made anew on every visit, and making
		// and then tearing down a row for each of the manifest's 930 or so
		// versions held the main thread for about 0.3 s on each switch to
		// and from this page (measured on Windows).
		ui.List(filtered, func(v meta.ManifestVersion) string { return v.ID }, func(v meta.ManifestVersion, _ ui.ListRow) {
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

			ui.Row().Style(listItemRowStyle).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(versionID).Style(strongStyle)
						if versionType == "snapshot" {
							ui.Badge("快照").Style(badgeWarningStyle)
						} else {
							ui.Badge("正式版").Style(badgeMutedStyle)
						}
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
						m.versionDeleteReason(versionID)
					})
				})

				ui.DynamicOn(stateMemo.Get, func(st string) {
					switch st {
					case "installed":
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Badge("已安装").Style(badgeSuccessStyle)
							ui.Button("去启动").Label("启动 " + versionID).OnClick(func() {
								m.selectVersionForLaunch(versionID)
							})
							ui.Button("安装").Label("安装 " + versionID).OnClick(func() {
								m.openInstallPage(versionID, versionType)
							})
							m.versionDeleteButton(versionID, askDelete)
						})
					case "incomplete":
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Badge("未完成").Style(badgeWarningStyle)
							ui.PrimaryButton("继续安装").Label("安装 " + versionID).OnClick(func() {
								m.openInstallPage(versionID, versionType)
							})
							m.versionDeleteButton(versionID, askDelete)
						})
					case "installing":
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Badge("安装中").Style(badgeAccentStyle)
							ui.Button("查看进度").Label("进度 " + versionID).OnClick(func() {
								m.page.Set(PageDownloads)
							})
						})
					default:
						ui.Button("安装").Label("安装 " + versionID).OnClick(func() {
							m.openInstallPage(versionID, versionType)
						})
					}
				})
			})
		}).
			MadeWhileShown(func(meta.ManifestVersion) bool { return true }).
			EstimatedRowHeight(versionRowHeight).
			Style(s.Gap(12)).
			Label("可安装版本")
	})
}

// versionRowHeight is how high a row of the version list shows, in DIPs, as
// measured on Windows: the list's estimate for the rows it has not made.
const versionRowHeight = 59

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

func (m *Model) inheritors(id string) string {
	var names []string
	for _, v := range m.installedVersions.Get() {
		if v.ID != id && strings.EqualFold(v.InheritsFrom, id) {
			names = append(names, v.ID)
		}
	}
	return strings.Join(names, "、")
}

func (m *Model) versionDeleteReason(id string) {
	ui.Show(func() bool { return m.inheritors(id) != "" }, func() {
		ui.Text(func() string { return "无法删除，以下版本继承了它：" + m.inheritors(id) }).Style(captionStyle)
	})
}

func (m *Model) versionDeleteButton(id string, ask func(string)) {
	ui.Button("删除").Label("删除 " + id).Style(s.NoShrink(true)).
		Disabled(func() bool {
			return !m.settingsLoaded.Get() || id == "" || m.inheritors(id) != "" || m.installingByVersion.Get()[id] != ""
		}).
		OnClick(func() { ask(id) })
}

// Own the dialog on the page, outside both the transient instance popup
// and the virtualized rows. A selection change cannot retarget a confirmation.
func (m *Model) versionDeleteDialog() func(string) {
	target := ui.NewSignal("")
	ui.DialogFor(target, func(id string, panel ui.Element) {
		root := m.baseSettings.GameRoot
		panel.Label("删除版本").Style(s.MaxWidth(480), s.Gap(12))
		ui.Text("确定删除版本 " + id + "？").Style(cardTitleStyle)
		ui.Text("将永久删除以下目录和指向该版本的所有实例记录，无法撤销。")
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
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("取消").Disabled(busy).OnClick(func() { target.Set("") })
			ui.Button("确认删除").Style(errorTextStyle).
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
