package gui

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/meta"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *Model) versionsPage() {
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
						})
					case "incomplete":
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Badge("未完成").Style(badgeWarningStyle)
							ui.PrimaryButton("继续安装").Label("安装 " + versionID).OnClick(func() {
								m.openInstallPage(versionID, versionType)
							})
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
