package gui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *Model) homePage() {
	askDelete := m.versionDeleteDialog()
	selectedInst := ui.NewMemoFunc(func() *instance.Instance {
		insts := m.instances.Get()
		if len(insts) == 0 {
			return nil
		}
		id := m.selectedInstanceID.Get()
		for i := range insts {
			if insts[i].ID == id {
				cp := insts[i]
				return &cp
			}
		}
		cp := insts[0]
		return &cp
	}, nil)

	isLaunching := ui.NewMemo(func() bool {
		st := m.launchState.Get()
		return st == "running" || st == "playing"
	})

	launchFraction := ui.NewMemo(func() float64 {
		id := m.lastLaunchTaskID.Get()
		if id == "" {
			return -1
		}
		for _, r := range m.tasks.Get() {
			if r.ID == id {
				return r.Fraction()
			}
		}
		return -1
	})

	hasInstances := ui.NewMemo(func() bool { return len(m.instances.Get()) > 0 })

	type environment struct{ loader, versionType string }
	env := ui.NewMemo(func() environment {
		in := selectedInst.Get()
		if in == nil {
			return environment{}
		}
		version, loader := inferInstanceEnv(*in, m.installedVersions.Get())
		result := environment{loader: loader.Name()}
		for _, v := range m.availableVersions.Get() {
			if v.ID == version {
				result.versionType = v.Type
				break
			}
		}
		return result
	})

	m.settingsErrorBanner()
	ui.Column().Style(heroCardStyle).Children(func() {
		ui.Row().Style(lineStyle, s.Gap(sp16), s.Wrap(true)).Children(func() {
			ui.Show(hasInstances, func() {
				ui.Box().Style(listIconStyle, square(iconLarge), s.Radius(radiusCard)).Children(func() {
					ui.Image(func() ui.ImageSource {
						if env.Get().versionType == "snapshot" {
							return iconBlockSnapshot
						}
						return iconBlockRelease
					}).Style(square(iconMedium))
				})
			})
			ui.Column().Style(flexStyle, s.MinWidth(recentMinWidth), s.Gap(sp4)).Children(func() {
				ui.Show(hasInstances, func() {
					sel := ui.SelectBase(m.selectedInstanceID)
					sel.Trigger.Label("切换版本").Disabled(func() bool { return m.creatingInstance.Get() }).Style(instancePickerStyle).Children(func() {
						ui.Text(func() string {
							if lbl := m.selectedInstanceDisplayLabel(); lbl != "" {
								return lbl
							}
							return "还没有版本"
						}).Style(pageTitleStyle, s.SingleLine(true), s.MinWidth(0))
						ui.Icon(iconChevronDown).Style(square(iconSmall), mutedStyle)
					})
					sel.Popup(func(panel ui.Element) {
						panel.Style(selectPopupStyle)
						insts := m.instances.Peek()
						labels, _ := instanceOptionLabels(insts)
						for i, in := range insts {
							instID := in.ID
							lbl := labels[i]
							ui.Row().Style(s.Align(s.Center), s.Gap(sp8)).Children(func() {
								// Keep delete outside the option: it must not select or launch it.
								sel.Item(instID).Label(lbl).Style(selectItemStyle, s.Grow(1)).OnClick(func() { m.selectInstance(instID) }).Children(func() {
									ui.Text(func() string {
										if m.selectedInstanceID.Get() == instID {
											return "✓"
										}
										return ""
									}).Style(s.Width(optionMarkWidth), s.NoShrink(true))
									ui.Text(lbl)
								})
								m.versionDeleteButton(in.VersionID, func(id string) {
									sel.Close()
									askDelete(id)
								})
							})
							m.versionDeleteReason(in.VersionID)
						}
					})
				})

				ui.Show(hasInstances, func() {
					ui.Row().Style(contentMetaRowStyle).Children(func() {
						ui.DynamicOn(env.Get, func(e environment) {
							if e.versionType != "" {
								versionBadge(versionGroup(e.versionType))
							}
							ui.Badge(e.loader).Style(loaderBadge(e.loader))
						})
						ui.Text(func() string {
							in := selectedInst.Get()
							if in == nil {
								return ""
							}
							path := in.JavaPath
							if path == "" && m.javaMode.Get() == 1 {
								path = m.javaPath.Get()
							}
							if path == "" {
								return "自动选择 Java"
							}
							for _, rt := range m.javaRuntimes.Get() {
								if path == rt.Java || path == rt.Javaw {
									return fmt.Sprintf("Java %d · %s", rt.Major, rt.Vendor)
								}
							}
							return "Java · " + path
						}).Style(captionStyle, flexStyle, s.SingleLine(true))
					})
				})
				ui.Show(func() bool { return !hasInstances.Get() }, func() {
					ui.Row().Style(lineStyle).Children(func() {
						ui.Icon(iconCube).Style(emptyIconStyle)
						ui.Text("还没有游戏版本").Style(cardTitleStyle)
					})
				})
				ui.Text(func() string {
					inst := selectedInst.Get()
					if inst == nil {
						if m.versionsError.Get() != "" {
							return "获取版本列表失败。请在「下载」里刷新列表。"
						}
						return "第一次启动时会自动下载游戏文件。"
					}
					iso := "共享目录"
					if inst.Isolated {
						iso = "版本隔离"
					}
					if inst.MaxMemoryMB > 0 {
						return fmt.Sprintf("版本 %s · %s · 内存 %d MB", inst.VersionID, iso, inst.MaxMemoryMB)
					}
					return fmt.Sprintf("版本 %s · %s · 默认内存", inst.VersionID, iso)
				}).Style(captionStyle)
				// No instance yet (a first run): offer the latest release.
				// Launching installs whatever the instance is missing.
				ui.Show(func() bool { return !hasInstances.Get() }, func() {
					primary(func() string {
						if rel := m.latestRelease.Get(); rel != "" {
							return "添加 " + rel
						}
						if m.versionsError.Get() != "" {
							return "无法获取最新版本"
						}
						return "正在获取最新版本…"
					}).
						Label("添加最新正式版").
						Disabled(func() bool { return m.latestRelease.Get() == "" }).
						OnClick(func() {
							m.ensureInstanceAsync(m.latestRelease.Peek(), true)
						})
				})
			})
			ui.Column().Style(s.Gap(sp8), s.Align(s.Center)).Children(func() {
				label := func() string {
					if m.launchState.Get() == "playing" {
						return "游戏运行中…"
					}
					if m.launchState.Get() == "running" {
						return "正在启动…"
					}
					if m.creatingInstance.Get() {
						return "正在添加版本…"
					}
					return "启动游戏"
				}
				ui.ButtonBase().Label("启动游戏").
					Style(primaryLaunchBtnStyle).
					Disabled(func() bool {
						return isLaunching.Get() || len(m.instances.Get()) == 0 || !m.settingsLoaded.Get() || m.creatingInstance.Get() || m.accountMode.Get() == 0
					}).
					OnClick(m.startLaunch).Children(func() {
					ui.Icon(iconPlay).Style(square(iconSmall))
					ui.Text(label).Style(s.SingleLine(true))
				})

				// Once the game runs, the launch is over: quitting the game is
				// how to stop it.
				ui.Show(func() bool { return m.launchState.Get() == "running" }, func() {
					button("取消启动").OnClick(m.cancelLaunch)
				})

			})
		})
		ui.Show(func() bool { return m.launchNotice.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() { ui.Text(m.launchNotice).Style(errorTextStyle) })
		})
		ui.Show(isLaunching, func() { animatedProgress(launchFraction.Get, "启动进度") })
		ui.Divider()
		ui.Row().Style(lineStyle, s.Wrap(true)).Children(func() {
			ui.Show(hasInstances, func() {
				ghost("管理内容").Disabled(m.creatingInstance).OnClick(func() { m.SetPage(PageInstanceContent) })
			})
			ui.Spacer()
			ghost("下载游戏").OnClick(func() { m.page.Set(PageVersions) })
			ghost("查看下载").OnClick(func() { m.page.Set(PageDownloads) })
		})
	})

	ui.Show(hasInstances, m.recentInstances)
	// Account section: Microsoft (placeholder) / Offline toggle.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(sp8)).Children(func() {
			ui.Text("游戏账户").Style(cardTitleStyle)
			ui.Segmented(m.accountMode, "正版", "离线").Label("账户类型")
		})

		ui.Show(func() bool { return m.accountMode.Get() == 0 }, func() {
			ui.Column().Style(microsoftPlaceholderCardStyle).Children(func() {
				button("微软登录即将推出").
					Label("微软登录即将推出").
					Disabled(true).
					Style(s.Width(s.Fill))
				ui.Text("先切换到离线模式就能启动游戏。").Style(captionStyle)
			})
		})

		ui.Show(func() bool { return m.accountMode.Get() == 1 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(sp8)).Children(func() {
				ui.Row().Style(accountRowStyle).Children(func() {
					ui.Column().Style(avatarFrameStyle).Children(func() {
						ui.Image(iconDefaultAvatar).
							Label("默认皮肤头像").
							Style(s.Width(s.Fill), s.Height(s.Fill))
					})
					ui.TextInput(m.offlineName).
						Placeholder("输入离线玩家名").
						Label("离线玩家名").
						Style(inputStyle, flexStyle)
				})
				ui.Text("离线模式不验证微软账户。").Style(captionStyle)
			})
		})
	})
	// Recent launch status card.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(sp12)).Children(func() {
			ui.Text("启动记录").Style(cardTitleStyle)
			ui.Spacer()
			ui.Show(func() bool { return m.launchState.Get() != "idle" }, func() {
				ui.Badge(func() string {
					switch m.launchState.Get() {
					case "running":
						return "启动中"
					case "playing":
						return "运行中"
					case "succeeded":
						return "已完成"
					case "failed":
						return "启动失败"
					case "crashed":
						return "异常退出"
					case "cancelled":
						return "已取消"
					default:
						return "未启动"
					}
				}).Style(s.Dynamic(func() s.Attr {
					switch m.launchState.Get() {
					case "running", "playing":
						return badgeAccentStyle
					case "succeeded":
						return badgeSuccessStyle
					case "failed", "crashed":
						return badgeDangerStyle
					default:
						return badgeMutedStyle
					}
				}))
			}, func() { ui.Text(m.launchStatus).Style(captionStyle) })
		})

		ui.Show(func() bool { return m.launchState.Get() != "idle" }, func() { ui.Text(m.launchStatus) })

		ui.Show(func() bool { return m.launchDetail.Get() != "" }, func() {
			ui.Text(m.launchDetail).Style(captionStyle)
		})
	})
}

// Keep the full selector for installations with many instances. The quick
// picks use the same ID-based selection and do not implicitly launch.
func (m *Model) recentInstances() {
	type recent struct{ id, name, detail, loader string }
	items := ui.NewMemoFunc(func() []recent {
		insts := slices.Clone(m.instances.Get())
		slices.SortStableFunc(insts, func(a, b instance.Instance) int { return b.LastPlayed.Compare(a.LastPlayed) })
		labels, _ := instanceOptionLabels(insts)
		var picks []recent
		for i, in := range insts[:min(4, len(insts))] {
			version, loader := inferInstanceEnv(in, m.installedVersions.Get())
			detail := "Minecraft " + version
			if !in.LastPlayed.IsZero() {
				detail = in.LastPlayed.Local().Format("1 月 2 日  15:04")
			}
			if in.LastPlayed.IsZero() && strings.Contains(labels[i], version) {
				detail = "共享游戏目录"
				if in.Isolated {
					detail = "独立游戏目录"
				}
			}
			picks = append(picks, recent{in.ID, labels[i], detail, loader.Name()})
		}
		return picks
	}, slices.Equal)
	ui.Text(func() string {
		for _, in := range m.instances.Get() {
			if !in.LastPlayed.IsZero() {
				return "最近玩过"
			}
		}
		return "我的版本"
	}).Style(cardTitleStyle)
	ui.Box().Style(s.Width(s.Fill), s.Columns(s.RepeatAutoFit(s.Fr(1).Min(recentMinWidth))), s.Gap(sp12)).Children(func() {
		ui.For(items, func(item recent) recent { return item }, func(item recent) {
			chosen := func() bool { return m.selectedInstanceID.Get() == item.id }
			ui.ButtonBase().Style(recentCardStyle, s.When(chosen, s.BorderColor(accent))).Label("切换版本 " + item.name).
				Disabled(m.creatingInstance).OnClick(func() { m.selectInstance(item.id) }).Children(func() {
				listIcon(iconCube)
				ui.Column().Style(flexStyle, s.Gap(sp4)).Children(func() {
					ui.Text(item.name).Style(strongStyle, s.SingleLine(true))
					ui.Text(item.detail).Style(captionStyle, s.SingleLine(true))
				})
				ui.Badge(item.loader).Style(loaderBadge(item.loader))
				ui.Box().Style(square(iconSmall), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Show(chosen, func() { ui.Text("✓").Style(versionCheckStyle) })
				})
			})
		})
	})
}

func (m *Model) startLaunch() {
	if m.accountMode.Peek() == 0 {
		m.launchNotice.Set("微软登录即将推出，请切换至离线账户")
		return
	}
	if m.api != nil && !m.settingsLoaded.Peek() {
		m.launchNotice.Set("正在加载配置，请稍候再启动")
		return
	}
	name := strings.TrimSpace(m.offlineName.Peek())
	if name == "" {
		m.launchNotice.Set("请输入离线玩家名后再启动")
		return
	}
	if account.ValidateOfflineName(name) != nil {
		m.launchNotice.Set("离线玩家名需为 3–16 个英文字母、数字或下划线")
		return
	}
	inst, ok := m.selectedInstancePeek()
	if !ok {
		m.launchNotice.Set("请先安装一个游戏版本。")
		return
	}
	seq := m.beginLaunchAttempt()
	if prev := m.lastLaunchTaskID.Peek(); prev != "" {
		delete(m.launchRecords, prev)
	}
	m.launchPending = true
	m.launchGameID = ""
	m.launchNotice.Set("")
	m.launchDetail.Set("")
	m.lastLaunchTaskID.Set("")
	m.launchState.Set("running")
	m.launchStatus.Set("正在保存配置并启动：" + inst.Name)

	if m.api == nil {
		m.launchPending = false
		return
	}
	st := m.buildSettingsFromSignals()
	setSeq, _, setCancel := m.beginSettingsOp(nil)
	post := m.getPost()
	if post == nil {
		defer setCancel()
		if err := m.writeSettings(setSeq, st); err != nil {
			m.launchPending = false
			m.launchState.Set("failed")
			m.launchStatus.Set("启动失败：保存配置失败")
			m.launchNotice.Set("保存配置失败：" + err.Error())
			m.launchDetail.Set(err.Error())
			return
		}
		if !m.isStaleSettings(setSeq) {
			m.baseSettings = st
		}
		id := m.api.Launch(inst.ID)
		m.launchPending = false
		m.lastLaunchTaskID.Set(string(id))
		m.syncLaunchFromRecord(string(id))
		return
	}

	go func(api core.API, cfg settings.Settings, instID string, attempt, sSeq uint64) {
		defer setCancel()
		err := m.writeSettings(sSeq, cfg)
		if !m.isLaunchActive(attempt) {
			return
		}
		if err != nil {
			post(func() {
				if !m.isLaunchActive(attempt) {
					return
				}
				m.launchPending = false
				m.launchState.Set("failed")
				m.launchStatus.Set("启动失败：保存配置失败")
				m.launchNotice.Set("保存配置失败：" + err.Error())
				m.launchDetail.Set(err.Error())
			})
			return
		}
		id := api.Launch(instID)
		if !m.isLaunchActive(attempt) {
			api.Cancel(id)
			return
		}
		post(func() {
			if !m.isLaunchActive(attempt) {
				api.Cancel(id)
				return
			}
			if !m.isStaleSettings(sSeq) {
				m.baseSettings = cfg
			}
			m.launchPending = false
			m.lastLaunchTaskID.Set(string(id))
			m.syncLaunchFromRecord(string(id))
		})
	}(m.api, st, inst.ID, seq, setSeq)
}

func (m *Model) cancelLaunch() {
	m.markLaunchCancelled()
	m.launchPending = false
	if id := m.lastLaunchTaskID.Peek(); id != "" {
		m.cancelTask(id)
		return
	}
	clear(m.launchRecords)
	m.launchState.Set("cancelled")
	m.launchStatus.Set("启动已取消")
	m.launchDetail.Set("")
}

func (m *Model) cancelTask(id string) {
	if m.api == nil || id == "" {
		return
	}
	m.api.Cancel(task.ID(id))
}
