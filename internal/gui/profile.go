package gui

import (
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/account"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const skinProfileURL = "https://www.minecraft.net/zh-hans/msaprofile/mygames/editskin"

func (m *Model) offlineProfile() {
	hovered := ui.NewSignal(false)
	skins := ui.NewSignal(false)
	switching := ui.NewSignal(false)

	// Keep the avatar centered and leave the same space below the name
	// whether or not the pointer is over the tools. Focus alone never
	// reveals them. The dialogs outlive the hover branch.
	m.ownerControls()
	ui.Column().Style(profileBodyStyle, pageMotion).OnHover(func(in bool) {
		if !in {
			hovered.Set(false)
		}
	}).Children(func() {
		var name *ui.TextInputElement
		ui.Column().Style(profileBodyStyle).OnHover(func(in bool) {
			if in {
				hovered.Set(true)
			}
		}).Children(func() {
			ui.Image(iconDefaultAvatar).Label("默认皮肤头像").Style(profileAvatarStyle)
			ui.Row().Style(playerFieldStyle).Children(func() {
				name = ui.TextInput(m.offlineName).Placeholder("输入离线玩家名")
				name.Label("离线玩家名").Style(playerNameStyle).OnFocus(func(bool) { m.rememberPlayer() })
				m.playerChoices(switching)
			})
		})
		ui.Box().Style(s.Height(sp32), s.Align(s.Center)).Children(func() {
			ui.Show(hovered, func() {
				ui.Row().Style(profileToolsStyle).Children(func() {
					profileTool(iconShirt, "皮肤与披风", func() { skins.Set(true) })
					profileTool(iconPencil, "修改信息", func() {
						name.Focus()
						name.SetTextSelection(0, len([]rune(m.offlineName.Peek())))
					})
					profileTool(iconSwap, "切换账号", func() { switching.Set(true) })
				})
			})
		})
	})
	ui.Dialog(skins, func(panel ui.Element) {
		panel.Label("皮肤与披风").Style(profileDialogStyle)
		ui.Text("皮肤与披风").Style(cardTitleStyle)
		ui.Text("离线账号使用默认外观。正版账号可在 Minecraft 官网管理皮肤与披风。").Style(mutedStyle)
		ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
			button("关闭").OnClick(func() { skins.Set(false) })
			primary("前往官网").OnClick(func() {
				skins.Set(false)
				ui.Current().OpenURL(skinProfileURL)
			})
		})
	})
	m.switchOfflineDialog(switching)
}

func profileTool(icon *ui.SVG, label string, click func()) {
	tool := ui.ButtonBase().Label(label).Style(profileToolStyle).OnClick(click).Children(func() {
		ui.Icon(icon).Style(square(iconSmall))
	})
	ui.TooltipBase(tool, label, func(tip ui.Element) {
		tip.Style(profileTipStyle)
		ui.Text(label).Style(s.SingleLine(true))
	})
}

// Keep the names at edit boundaries, never intermediate keystrokes.
func (m *Model) rememberPlayer() {
	m.offlineNames = m.recentPlayers()
}

func (m *Model) recentPlayers() []string {
	name := strings.TrimSpace(m.offlineName.Peek())
	if account.ValidateOfflineName(name) != nil {
		return m.offlineNames
	}
	const historySize = 5
	result := []string{name}
	for _, prior := range m.offlineNames {
		if prior != name {
			result = append(result, prior)
		}
		if len(result) == historySize {
			break
		}
	}
	return result
}

func (m *Model) playerChoices(switching *ui.Signal[bool]) {
	sel := ui.SelectBase(m.offlineName)
	sel.Trigger.Label("选择离线玩家名").Style(profileToolStyle).Children(func() {
		ui.Icon(iconChevronDown).Style(square(iconSmall), s.When(sel.Open, s.Rotate(180)), hoverMotion)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(selectPopupStyle, s.MinWidth(searchMinWidth))
		names := m.recentPlayers()
		for _, a := range m.offlineProfiles.Peek() {
			if !slices.Contains(names, a.Name) {
				names = append(names, a.Name)
			}
		}
		for _, name := range names {
			sel.Item(name).Label(name).Style(selectItemStyle).Children(func() {
				ui.Text(name).Style(s.SingleLine(true))
			})
		}
		ghost("使用其他玩家名").OnClick(func() {
			sel.Close()
			switching.Set(true)
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: sp4})
}

// Switching the selected name never creates or replaces a binding.
func (m *Model) switchOfflineDialog(open *ui.Signal[bool]) {
	ui.Dialog(open, func(panel ui.Element) {
		panel.Label("切换账号").Style(profileDialogStyle)
		ui.Text("切换离线账号").Style(cardTitleStyle)
		draft := ui.NewSignal("")
		disabled := func() bool {
			name := strings.TrimSpace(draft.Get())
			return name == strings.TrimSpace(m.offlineName.Get()) || account.ValidateOfflineName(name) != nil
		}
		confirm := func() {
			if disabled() {
				return
			}
			m.rememberPlayer()
			m.offlineName.Set(strings.TrimSpace(draft.Peek()))
			m.rememberPlayer()
			open.Set(false)
		}
		ui.TextInput(draft).Placeholder("输入另一个玩家名").OnSubmit(confirm).Label("新离线玩家名").Style(inputStyle, s.Width(s.Fill)).AutoFocus()
		ui.Text("使用 3–16 个英文字母、数字或下划线。不同玩家名对应不同的游戏身份。").Style(captionStyle)
		ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
			button("取消").OnClick(func() { open.Set(false) })
			primary("确认切换").Disabled(disabled).OnClick(confirm)
		})
	})
}
