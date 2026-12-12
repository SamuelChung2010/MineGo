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
		ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
			ui.Text("设置").Style(pageTitleStyle)
			ui.Text("配置外观、游戏目录、Java 运行时、内存分配与网络代理").Style(mutedStyle)
		})
		ui.Button("重置").OnClick(m.reloadSettings)
		ui.PrimaryButton("保存设置").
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

	// Appearance: applies at once; "保存设置" keeps it, "重置" reverts it.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("外观").Style(cardTitleStyle)
		ui.Text("选择后立即生效，保存设置后重新打开 MineGo 仍保持").Style(captionStyle)
		ui.Segmented(m.themeMode, "跟随系统", "浅色", "深色").Label("外观模式")
	})

	// Card 1: Game directory.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("游戏目录").Style(cardTitleStyle)
		ui.Text("Minecraft 版本、资源与存档的根目录（.minecraft）").Style(captionStyle)
		ui.Field("目录路径", func() {
			ui.TextInput(m.gameRoot).
				Placeholder("例如 D:/MineGo/.minecraft").
				Label("游戏目录路径").
				Style(s.Width(s.Fill))
		})
	})

	// Card 2: Java runtime.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("Java 运行时").Style(cardTitleStyle)
		ui.Text("默认按版本要求自动选择或准备合适的 Java，也可手动指定路径").Style(captionStyle)

		ui.Segmented(m.javaMode, "自动选择", "手动指定").Label("Java 模式")

		ui.Show(func() bool { return m.javaMode.Get() == 1 }, func() {
			ui.Field("Java 可执行文件路径", func() {
				ui.TextInput(m.javaPath).
					Placeholder("例如 C:/Program Files/Java/jdk-21/bin/javaw.exe").
					Label("Java 路径").
					Style(s.Width(s.Fill))
			})
		})

		ui.Show(func() bool { return len(m.javaRuntimes.Get()) > 0 }, func() {
			ui.Column().Style(s.Gap(6)).Children(func() {
				ui.Text("已发现的 Java 运行时").Style(captionStyle)
				ui.For(m.javaRuntimes, func(rt java.Runtime) string { return rt.Home + "|" + rt.Java }, func(rt java.Runtime) {
					execPath := rt.Javaw
					if execPath == "" {
						execPath = rt.Java
					}
					major := rt.Major
					ui.Row().Style(listItemRowStyle).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Text(fmt.Sprintf("Java %d（%s · %s · %s）", rt.Major, rt.Version, rt.Vendor, rt.Source)).Style(strongStyle)
							ui.Text(execPath).Style(captionStyle)
						})
						ui.Button("使用此路径").Label(fmt.Sprintf("使用 Java %d", major)).OnClick(func() {
							m.javaMode.Set(1)
							m.javaPath.Set(execPath)
							m.settingsNotice.Set("")
						})
					})
				})
			})
		})
	})

	// Card 3: Memory allocation.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("内存分配").Style(cardTitleStyle)
		ui.Text("控制游戏 JVM 的最大堆内存（MB）").Style(captionStyle)

		ui.Switch(m.memoryAuto, "自动分配内存").Label("自动分配内存")

		ui.Show(func() bool { return !m.memoryAuto.Get() }, func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.NumberInput(m.maxMemoryMB, 512, 32768, 512).
					Label("最大内存").
					Style(s.Width(180))
				ui.Text("MB").Style(mutedStyle)
				ui.Spacer()
				ui.Button("2 GB").OnClick(func() { m.maxMemoryMB.Set(2048) })
				ui.Button("4 GB").OnClick(func() { m.maxMemoryMB.Set(4096) })
				ui.Button("8 GB").OnClick(func() { m.maxMemoryMB.Set(8192) })
			})
		})
	})

	// Card 4: Network & Proxy.
	ui.Column().Style(cardStyle).Children(func() {
		ui.Text("网络与代理").Style(cardTitleStyle)
		ui.Text("控制版本清单与游戏文件下载时的网络代理").Style(captionStyle)
		ui.Text("游戏文件下载源：BMCLAPI（bangbang93，bmclapidoc.bangbang93.com），失败时自动使用官方源").Style(captionStyle)

		ui.Segmented(m.proxyMode, "跟随系统", "不使用代理", "手动代理").Label("代理模式")

		ui.Show(func() bool { return m.proxyMode.Get() == 2 }, func() {
			ui.Field("服务器地址", func() {
				ui.TextInput(m.proxyURL).
					Placeholder("例如 http://127.0.0.1:7897 或 socks5://127.0.0.1:7897").
					Label("代理地址").
					Style(s.Width(s.Fill))
			}).Description("支持 http://、https:// 与 socks5://")
		})
	})
}

// settingsErrorBanner says why the settings could not be read, with a
// retry while none have loaded (launching and saving wait for them).
func (m *Model) settingsErrorBanner() {
	ui.Show(func() bool { return m.settingsError.Get() != "" }, func() {
		ui.Row().Style(errorBannerStyle, s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(m.settingsError).Style(errorTextStyle, s.Grow(1))
			ui.Show(func() bool { return !m.settingsLoaded.Get() }, func() {
				ui.Button("重试").Label("重新读取设置").OnClick(m.retrySettings)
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

// beginThemeSave records the theme a save of this page (settings
// operation seq) is writing: launching meanwhile writes it too, rather than
// the last saved one, which would overwrite it (PR #62 review). Main thread.
func (m *Model) beginThemeSave(seq uint64, theme string) {
	m.themeSaveSeq = seq
	m.themeSaving = theme
}

// endThemeSave ends the theme save of seq, if no later one replaced it:
// launching writes the last saved theme again, which a failed save left as
// it was. Main thread.
func (m *Model) endThemeSave(seq uint64) {
	if m.themeSaveSeq == seq {
		m.themeSaveSeq = 0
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
	m.beginThemeSave(seq, st.Theme)
	post := m.getPost()
	if post == nil {
		defer cancel()
		err := m.writeSettings(seq, st)
		m.endThemeSave(seq)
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
		err := m.writeSettings(opSeq, cfg)
		post(func() {
			m.endThemeSave(opSeq)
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
