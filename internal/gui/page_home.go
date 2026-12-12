package gui

import (
	"fmt"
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

	// Page header.
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Text("启动游戏").Style(pageTitleStyle)
		ui.Text("选择实例与离线账户，一键启动 Minecraft").Style(mutedStyle)
	})

	m.settingsErrorBanner()

	// Hero launch card.
	ui.Column().Style(heroCardStyle).Children(func() {
		ui.Row().Style(s.Gap(20), s.Wrap(true), s.Align(s.Start)).Children(func() {
			// Instance picker bound directly to instance.ID via ui.SelectBase.
			ui.Column().Style(s.Grow(1), s.MinWidth(240), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
					ui.Text("游戏实例").Style(cardTitleStyle)
					ui.Show(hasInstances, func() {
						ui.Button("管理内容").Disabled(m.creatingInstance).OnClick(func() {
							m.SetPage(PageInstanceContent)
						})
					})
				})

				ui.Show(hasInstances, func() {
					sel := ui.SelectBase(m.selectedInstanceID)
					sel.Trigger.Label("选择实例").Disabled(func() bool { return m.creatingInstance.Get() }).Style(selectTriggerStyle).Children(func() {
						ui.Text(func() string {
							if lbl := m.selectedInstanceDisplayLabel(); lbl != "" {
								return lbl
							}
							return "暂无实例"
						}).Style(s.SingleLine(true))
						ui.Text("▾").Style(mutedStyle, s.NoShrink(true))
					})
					sel.Popup(func(panel ui.Element) {
						panel.Style(selectPopupStyle)
						insts := m.instances.Peek()
						labels, _ := instanceOptionLabels(insts)
						for i, in := range insts {
							instID := in.ID
							lbl := labels[i]
							ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
								// Keep delete outside the option: it must not select or launch it.
								sel.Item(instID).Label(lbl).Style(selectItemStyle, s.Grow(1)).OnClick(func() { m.selectInstance(instID) }).Children(func() {
									ui.Text(func() string {
										if m.selectedInstanceID.Get() == instID {
											return "✓"
										}
										return ""
									}).Style(s.Width(14), s.NoShrink(true))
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

				// No instance yet (a first run): offer the latest release.
				// Launching installs whatever the instance is missing.
				ui.Show(func() bool { return !hasInstances.Get() }, func() {
					ui.PrimaryButton(func() string {
						if rel := m.latestRelease.Get(); rel != "" {
							return "创建 " + rel + " 实例"
						}
						if m.versionsError.Get() != "" {
							return "无法获取最新版本"
						}
						return "正在获取最新版本…"
					}).
						Label("创建最新正式版实例").
						Disabled(func() bool { return m.latestRelease.Get() == "" }).
						OnClick(func() {
							m.ensureInstanceAsync(m.latestRelease.Peek(), true)
						})
				})

				ui.Text(func() string {
					inst := selectedInst.Get()
					if inst == nil {
						if m.versionsError.Get() != "" {
							return "获取版本列表失败，请检查网络后在「下载」页面点「刷新列表」"
						}
						return "还没有游戏实例：创建后点「启动游戏」，缺少的游戏文件会自动下载"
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
			})

			// Account section: Microsoft (placeholder) / Offline toggle.
			ui.Column().Style(s.Grow(1), s.MinWidth(240), s.Gap(8)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
					ui.Text("游戏账户").Style(cardTitleStyle)
					ui.Segmented(m.accountMode, "正版", "离线").Label("账户类型")
				})

				ui.Show(func() bool { return m.accountMode.Get() == 0 }, func() {
					ui.Column().Style(microsoftPlaceholderCardStyle).Children(func() {
						ui.Button("微软登录即将推出").
							Label("微软登录即将推出").
							Disabled(true).
							Style(s.Width(s.Fill))
						ui.Text("正版微软登录将在后续版本推出，当前请切换至离线账户启动游戏").Style(captionStyle)
					})
				})

				ui.Show(func() bool { return m.accountMode.Get() == 1 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Row().Style(accountRowStyle).Children(func() {
							ui.Column().Style(avatarFrameStyle).Children(func() {
								ui.Image(iconDefaultAvatar).
									Label("默认皮肤头像").
									Style(s.Width(s.Fill), s.Height(s.Fill))
							})
							ui.TextInput(m.offlineName).
								Placeholder("输入离线玩家名").
								Label("离线玩家名").
								Style(s.Grow(1))
						})
						ui.Text("离线账户仅用于本地与离线测试，不连接正版验证服务器").Style(captionStyle)
					})
				})
			})
		})

		ui.Show(func() bool { return m.launchNotice.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(m.launchNotice).Style(errorTextStyle)
			})
		})

		ui.Divider()

		ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Wrap(true)).Children(func() {
			ui.PrimaryButton(func() string {
				if m.launchState.Get() == "playing" {
					return "游戏运行中…"
				}
				if m.launchState.Get() == "running" {
					return "正在启动…"
				}
				if m.creatingInstance.Get() {
					return "正在创建实例…"
				}
				return "启动游戏"
			}).
				Label("启动游戏").
				Style(primaryLaunchBtnStyle).
				Disabled(func() bool {
					return isLaunching.Get() || len(m.instances.Get()) == 0 || !m.settingsLoaded.Get() || m.creatingInstance.Get() || m.accountMode.Get() == 0
				}).
				OnClick(m.startLaunch)

			// Once the game runs, the launch is over: quitting the game is
			// how to stop it.
			ui.Show(func() bool { return m.launchState.Get() == "running" }, func() {
				ui.Button("取消启动").OnClick(m.cancelLaunch)
			})

			ui.Spacer()

			ui.Button("下载游戏").OnClick(func() {
				m.page.Set(PageVersions)
			})
			ui.Button("查看下载").OnClick(func() {
				m.page.Set(PageDownloads)
			})
		})
	})

	// Recent launch status card.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text("最近一次启动").Style(cardTitleStyle)
			ui.Spacer()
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
		})

		ui.Text(m.launchStatus)

		ui.Show(isLaunching, func() {
			ui.ProgressBar(launchFraction).Style(progressBarStyle).Label("启动进度")
		})

		ui.Show(func() bool { return m.launchDetail.Get() != "" }, func() {
			ui.Text(m.launchDetail).Style(captionStyle)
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
		m.launchNotice.Set("当前没有可启动的实例，请先安装游戏版本")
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
