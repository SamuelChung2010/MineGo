package gui

import (
	"fmt"

	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/settings"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (m *Model) settingsPage() {
	// Page header with always-reachable Save/Reset actions.
	ui.Row().Style(pageHeaderRowStyle).Children(func() {
		ui.Text("设置").Style(pageTitleStyle)
		ui.Spacer()
		button("重置").OnClick(m.reloadSettings)
		primary("保存设置").
			Disabled(func() bool { return !m.settingsLoaded.Get() }).
			OnClick(m.saveSettings)
	})

	m.settingsErrorBanner()

	// Feedback notice banner.
	ui.Show(func() bool { return m.settingsNotice.Get() != "" }, func() {
		ui.Row().Style(s.Dynamic(func() s.Attr {
			if m.settingsNoticeError.Get() {
				return errorBannerStyle
			}
			return successBannerStyle
		})).Children(func() {
			ui.Text(m.settingsNotice).Style(s.Dynamic(func() s.Attr {
				if m.settingsNoticeError.Get() {
					return errorTextStyle
				}
				return successTextStyle
			}))
		})
	})

	ui.Column().Style(cardStyle).Dividers(separator).Children(func() {
		settingRow("外观", "切换后立即生效，保存后下次沿用。", func() {
			ui.Segmented(m.themeMode, "跟随系统", "浅色", "深色").Label("外观模式")
		})
		settingRow("游戏目录", "版本、资源和存档都保存在这里。", func() {
			ui.TextInput(m.gameRoot).Placeholder("例如 D:/MineGo/.minecraft").Label("游戏目录路径").Style(settingInputStyle)
		})
	})

	ui.Column().Style(cardStyle).Dividers(separator).Children(func() {
		settingRow("Java 运行时", "自动匹配游戏所需的 Java，也可以自己指定。", func() {
			ui.Segmented(m.javaMode, "自动选择", "手动指定").Label("Java 模式")
		})
		ui.Show(func() bool { return m.javaMode.Get() == 1 }, func() {
			ui.Field("Java 可执行文件路径", func() {
				ui.TextInput(m.javaPath).Placeholder("例如 C:/Program Files/Java/jdk-21/bin/javaw.exe").Label("Java 路径").Style(inputStyle, s.Width(s.Fill))
			})
		})
		ui.Show(func() bool { return len(m.javaRuntimes.Get()) > 0 }, func() {
			ui.Column().Style(s.Gap(sp8)).Children(func() {
				ui.Text("已发现的 Java 运行时").Style(captionStyle)
				ui.For(m.javaRuntimes, func(rt java.Runtime) string { return rt.Home + "|" + rt.Java }, func(rt java.Runtime) {
					execPath := rt.Javaw
					if execPath == "" {
						execPath = rt.Java
					}
					major := rt.Major
					ui.Row().Style(listItemRowStyle).Children(func() {
						ui.Column().Style(flexStyle, s.Gap(sp4)).Children(func() {
							ui.Text(fmt.Sprintf("Java %d（%s · %s · %s）", rt.Major, rt.Version, rt.Vendor, rt.Source)).Style(strongStyle)
							ui.Text(execPath).Style(captionStyle, s.SingleLine(true))
						})
						ghost("使用此路径").Label(fmt.Sprintf("使用 Java %d", major)).OnClick(func() {
							m.javaMode.Set(1)
							m.javaPath.Set(execPath)
							m.settingsNotice.Set("")
						})
					})
				})
			})
		})

		settingRow("内存分配", "游戏最多可用的内存", func() {
			ui.Switch(m.memoryAuto, "自动分配内存").Label("自动分配内存")
		})
		ui.Show(func() bool { return !m.memoryAuto.Get() }, func() {
			ui.Row().Style(lineStyle, s.Wrap(true)).Children(func() {
				ui.NumberInput(m.maxMemoryMB, 512, 32768, 512).Label("最大内存").Style(s.Width(memoryFieldWidth))
				ui.Text("MB").Style(mutedStyle)
				ui.Spacer()
				for _, gb := range []int{2, 4, 8} {
					button(fmt.Sprintf("%d GB", gb)).OnClick(func() { m.maxMemoryMB.Set(float64(gb * 1024)) })
				}
			})
		})
	})

	ui.Column().Style(cardStyle).Dividers(separator).Children(func() {
		settingRow("网络与代理", "下载游戏和版本列表时使用的代理", func() {
			ui.Segmented(m.proxyMode, "跟随系统", "不使用代理", "手动代理").Label("代理模式")
		})
		ui.Show(func() bool { return m.proxyMode.Get() == 2 }, func() {
			ui.Field("服务器地址", func() {
				ui.TextInput(m.proxyURL).Placeholder("例如 http://127.0.0.1:7897 或 socks5://127.0.0.1:7897").Label("代理地址").Style(inputStyle, s.Width(s.Fill))
			}).Description("支持 http://、https:// 与 socks5://")
		})
		ui.Text("游戏文件下载源：BMCLAPI（bangbang93，bmclapidoc.bangbang93.com），失败时自动使用官方源").Style(captionStyle)
	})
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("关于 MineGo Launcher").Style(cardTitleStyle)
		ui.Text("MineGo Launcher 不是 Minecraft 官方产品，未经 Mojang 或 Microsoft 批准，也与其无关。NOT AN OFFICIAL MINECRAFT PRODUCT. NOT APPROVED BY OR ASSOCIATED WITH MOJANG OR MICROSOFT.").Style(captionStyle)
	})
}

func settingRow(title, description string, control func()) {
	ui.Row().Style(pageHeaderRowStyle, s.Wrap(true)).Children(func() {
		ui.Column().Style(flexStyle, s.MinWidth(fieldMinWidth), s.Gap(sp4)).Children(func() {
			ui.Text(title).Style(cardTitleStyle)
			ui.Text(description).Style(captionStyle)
		})
		control()
	})
}

// settingsErrorBanner says why the settings could not be read, with a
// retry while none have loaded (launching and saving wait for them).
func (m *Model) settingsErrorBanner() {
	ui.Show(func() bool { return m.settingsError.Get() != "" }, func() {
		ui.Row().Style(errorBannerStyle, s.Align(s.Center), s.Gap(sp12)).Children(func() {
			ui.Text(m.settingsError).Style(errorTextStyle, s.Grow(1))
			ui.Show(func() bool { return !m.settingsLoaded.Get() }, func() {
				button("重试").Label("重新读取设置").OnClick(m.retrySettings)
			})
		})
	})
}

// reloadSettings discards unsaved edits: it reads the settings again.
func (m *Model) reloadSettings() {
	if m.api == nil {
		return
	}
	m.settingsNotice.Set("")
	done := func() {
		m.settingsNotice.Set("已恢复当前设置")
		m.settingsNoticeError.Set(false)
	}
	if post := m.getPost(); post != nil {
		m.loadSettingsAsync(nil, post, done)
		return
	}
	if m.loadSettingsSync() {
		done()
	}
}

func (m *Model) saveSettings() {
	if m.api == nil || !m.settingsLoaded.Peek() {
		return
	}
	st := m.buildSettingsFromSignals()
	// Only this page saves the appearance: elsewhere (launching) a theme
	// being previewed keeps the saved one.
	st.Theme = themeNames[m.themeMode.Peek()]
	saved := "设置已保存"
	if st.Network != m.baseSettings.Network {
		// Core builds its HTTP client once, when the app starts.
		saved = "设置已保存，代理设置将在重新打开 MineGo 后生效"
	}
	seq, _, cancel := m.beginSettingsOp(nil)
	m.pendThemeSave(seq, st.Theme)
	post := m.getPost()
	if post == nil {
		defer cancel()
		err := m.writeThemeSettings(seq, st)
		if err != nil {
			m.settingsNotice.Set("保存失败：" + err.Error())
			m.settingsNoticeError.Set(true)
			return
		}
		if !m.isStaleSettings(seq) {
			m.baseSettings = st
			m.settingsError.Set("")
			m.settingsNotice.Set(saved)
			m.settingsNoticeError.Set(false)
		}
		return
	}
	go func(cfg settings.Settings, opSeq uint64) {
		defer cancel()
		err := m.writeThemeSettings(opSeq, cfg)
		if m.isStaleSettings(opSeq) {
			return
		}
		post(func() {
			if m.isStaleSettings(opSeq) {
				return
			}
			if err != nil {
				m.settingsNotice.Set("保存失败：" + err.Error())
				m.settingsNoticeError.Set(true)
				return
			}
			m.baseSettings = cfg
			m.settingsError.Set("")
			m.settingsNotice.Set(saved)
			m.settingsNoticeError.Set(false)
		})
	}(st, seq)
}
