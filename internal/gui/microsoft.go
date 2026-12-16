package gui

import (
	"slices"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/task"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const ownershipHint = "需先登录一个拥有 Minecraft: Java 版的微软账户，才能使用离线账户"

func (m *Model) profile() account.Account {
	id := m.selectedProfile.Get()
	for _, a := range m.profiles.Get() {
		if a.ID == id {
			return a
		}
	}
	return account.Account{}
}

func (m *Model) canLaunchProfile() bool {
	if m.accountMode.Get() == 1 {
		return account.OfflineAllowed(m.profiles.Get())
	}
	return m.profile().Verified
}

func (m *Model) applyAccounts(list []account.Account, err error) {
	if err != nil {
		m.launchNotice.Set("读取账户失败：" + err.Error())
		list = nil
	}
	first := m.profiles.Peek() == nil
	profiles := make([]account.Account, 0, len(list))
	for _, a := range list {
		if a.Kind == account.Microsoft {
			profiles = append(profiles, a)
		}
	}
	m.profiles.Set(profiles)
	selected := m.selectedProfile.Peek()
	if !slices.ContainsFunc(profiles, func(a account.Account) bool { return a.ID == selected }) {
		selected = ""
		for _, a := range profiles {
			if selected == "" || a.Verified {
				selected = a.ID
			}
		}
		m.selectedProfile.Set(selected)
	}
	if !account.OfflineAllowed(profiles) {
		m.accountMode.Set(0)
	} else if first && m.baseSettings.MicrosoftID == "" {
		m.accountMode.Set(1)
	}
}

func (m *Model) reloadAccounts(post func(func())) {
	if m.api == nil || post == nil {
		return
	}
	m.accountSeq++
	seq := m.accountSeq
	ctx := m.baseContext()
	go func() {
		list, err := m.api.Accounts(ctx)
		post(func() {
			if seq == m.accountSeq && ctx.Err() == nil {
				m.applyAccounts(list, err)
			}
		})
	}()
}

func (m *Model) removeProfile() {
	id := m.selectedProfile.Peek()
	ctx := m.baseContext()
	m.removing.Set(true)
	m.launchNotice.Set("")
	m.accountSeq++
	go func() {
		err := m.api.RemoveAccount(ctx, id)
		m.Post(func() {
			m.removing.Set(false)
			if err != nil {
				m.launchNotice.Set("移除账户失败：" + err.Error())
			}
			m.reloadAccounts(m.getPost())
		})
	}()
}

func (m *Model) microsoftProfile() {
	ui.Column().Style(profileBodyStyle, pageMotion, s.Gap(sp12)).Children(func() {
		ui.Show(func() bool { return len(m.profiles.Get()) > 0 }, func() {
			ui.Image(iconDefaultAvatar).Label("微软账户头像").Style(profileAvatarStyle)
			sel := ui.SelectBase(m.selectedProfile)
			sel.Trigger.Label("切换微软账户").Style(buttonStyle).Children(func() { ui.Text(func() string { return m.profile().Name }) })
			sel.Popup(func(panel ui.Element) {
				panel.Style(selectPopupStyle)
				for _, a := range m.profiles.Peek() {
					sel.Item(a.ID).Label(a.Name).Style(selectItemStyle).Children(func() { ui.Text(a.Name) })
				}
			})
			ui.Show(func() bool { return !m.profile().Verified }, func() { ui.Text("登录已失效，请重新登录").Style(captionStyle) })
			button("移除账户").Disabled(m.removing).OnClick(m.removeProfile)
		}, func() { ui.Icon(iconShield).Style(emptyIconStyle) })
		ui.Show(func() bool { return !account.OfflineAllowed(m.profiles.Get()) }, func() {
			ui.Text(ownershipHint).Style(captionStyle, s.TextAlign(s.Center), s.Width(s.Fill))
		})
		primary("微软登录").Disabled(func() bool { return m.api == nil || m.removing.Get() }).OnClick(m.beginLogin)
	})
}

func (m *Model) beginLogin() {
	if m.loginTask != "" || m.api == nil {
		return
	}
	m.launchNotice.Set("")
	m.device.Set(account.DeviceCode{})
	m.loginOpen.Set(true)
	var id task.ID
	id = m.api.LoginMicrosoft(func(code account.DeviceCode) {
		m.Post(func() {
			if m.loginTask == id && m.loginOpen.Peek() {
				m.device.Set(code)
			}
		})
	})
	m.loginTask = id
}

func (m *Model) cancelLogin() {
	if m.loginTask != "" {
		m.api.Cancel(m.loginTask)
		m.loginTask = ""
	}
	m.device.Set(account.DeviceCode{})
}

func (m *Model) loginDialog() {
	ui.Watch(m.loginOpen.Get, func(open, _ bool) {
		if !open {
			m.cancelLogin()
		}
	})
	ui.Dialog(m.loginOpen, func(panel ui.Element) {
		panel.Label("登录微软账户").Style(profileDialogStyle)
		ui.Text("登录微软账户").Style(cardTitleStyle)
		ui.Text("在微软官方页面登录，MineGo 不会看到或保存你的密码").Style(captionStyle)
		ui.Show(func() bool { return m.device.Get().Code != "" }, func() {
			copied := ui.NewSignal(false)
			ui.Row().Style(lineStyle).Children(func() {
				ui.Text(func() string { return m.device.Get().Code }).Style(cardTitleStyle)
				ui.Spacer()
				button(func() string {
					if copied.Get() {
						return "已复制"
					}
					return "复制代码"
				}).OnClick(func() {
					ui.Current().WriteClipboard(m.device.Peek().Code)
					copied.Set(true)
				})
			})
			ui.Text(func() string { return m.device.Get().URL }).Style(captionStyle)
			ui.Text("正在等待微软授权…").Style(mutedStyle)
		}, func() { ui.Text("正在获取设备代码…").Style(captionStyle) })
		ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
			button("取消").OnClick(func() { m.loginOpen.Set(false) })
			primary("打开微软登录页").Disabled(func() bool { return m.device.Get().URL == "" }).OnClick(func() { ui.Current().OpenURL(m.device.Peek().URL) })
		})
	})
}

func (m *Model) loginEvent(ev event.Event) {
	if m.loginTask == "" || ev.TaskID != string(m.loginTask) {
		return
	}
	switch ev.Kind {
	case event.TaskFailed:
		if ev.Err != nil {
			m.launchNotice.Set(ev.Err.Message)
		}
	case event.TaskFinished:
		m.accountMode.Set(0)
		m.selectedProfile.Set("")
		m.reloadAccounts(m.getPost())
	case event.TaskCancelled:
	default:
		return
	}
	m.loginTask = ""
	m.device.Set(account.DeviceCode{})
	m.loginOpen.Set(false)
}
