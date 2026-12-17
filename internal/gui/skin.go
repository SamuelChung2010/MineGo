package gui

import (
	"context"
	"errors"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// One view of the active account feeds the sidebar, profile and dialog.
type skinState struct {
	open, busy   *ui.Signal[bool]
	notice, cape *ui.Signal[string]
	profile      *ui.Signal[account.SkinProfile]
	avatar       *ui.Signal[ui.ImageSource]
	ctx          context.Context
	id           string
}

func newSkinState() *skinState {
	return &skinState{
		open: ui.NewSignal(false), busy: ui.NewSignal(false),
		notice: ui.NewSignal(""), cape: ui.NewSignal(""),
		profile: ui.NewSignalFunc(account.SkinProfile{}, nil),
		avatar:  ui.NewSignal[ui.ImageSource](iconDefaultAvatar),
	}
}

func (m *Model) watchSkin() {
	st := m.skin
	ui.Watch(func() string {
		if m.accountMode.Get() == 0 {
			if a := m.profile(); a.Verified {
				return a.ID
			}
		}
		return ""
	}, func(id, _ string) {
		st.id = id
		st.open.Set(false)
		st.busy.Set(false)
		st.avatar.Set(iconDefaultAvatar)
		st.profile.Set(account.SkinProfile{})
		st.cape.Set("")
		st.notice.Set("")
		if id == "" || m.api == nil {
			return
		}
		ctx, cancel := context.WithCancel(m.baseContext())
		ui.OnCleanup(cancel)
		st.ctx = ctx
		m.changeSkin(nil)
	})
	ui.Dialog(st.open, m.skinDialog)
}

type skinChange func(context.Context, string) error

// A nil change is a read. A failed edit keeps the last known appearance.
func (m *Model) changeSkin(change skinChange) {
	st := m.skin
	if st.busy.Peek() || st.id == "" {
		return
	}
	ctx, id, api, post := st.ctx, st.id, m.api, ui.Current().Post
	st.busy.Set(true)
	st.notice.Set("")
	go func() {
		if change != nil {
			if err := change(ctx, id); err != nil {
				post(func() {
					if ctx.Err() != nil {
						return
					}
					st.busy.Set(false)
					if !errors.Is(err, context.Canceled) {
						st.notice.Set(err.Error())
					}
				})
				return
			}
		}
		p, err := api.SkinProfile(ctx, id)
		var avatar ui.ImageSource = iconDefaultAvatar
		if err == nil && p.URL != "" {
			img, loadErr := api.SkinAvatar(ctx, p.URL)
			if loadErr != nil {
				err = loadErr
			} else {
				avatar = ui.NewBitmap(img).Pixelated()
			}
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			st.profile.Set(p)
			st.avatar.Set(avatar)
			st.cape.Set(activeCape(p))
			st.busy.Set(false)
			if err != nil {
				prefix := "读取外观失败："
				if change != nil {
					prefix = "修改成功，但刷新失败："
				}
				st.notice.Set(prefix + err.Error())
			} else if change != nil {
				st.notice.Set("外观已更新")
			}
		})
	}()
}

func activeCape(p account.SkinProfile) string {
	for _, c := range p.Capes {
		if c.Active {
			return c.ID
		}
	}
	return ""
}

// The dialogs belong to the profile, while the menu button only lives
// for the duration of a hover. Never carry an edit into another session.
func (m *Model) skinControls(open *ui.Signal[bool]) func() {
	st := m.skin
	disabled := func() bool {
		return !m.profile().Verified || m.removing.Get() || st.busy.Get() || m.api == nil
	}
	path := ui.NewSignal("")
	reset, capes := ui.NewSignal(false), ui.NewSignal(false)
	ui.Watch(func() string {
		if a := m.profile(); a.Verified {
			return a.ID
		}
		return ""
	}, func(_, _ string) {
		path.Set("")
		reset.Set(false)
		capes.Set(false)
		open.Set(false)
	})
	ui.Watch(st.notice.Get, func(message, _ string) {
		if message != "" {
			ui.Current().Toast(message)
		}
	})
	pick := func() {
		ctx, post, files := st.ctx, ui.Current().Post, m.openFiles
		st.busy.Set(true)
		go func() {
			paths, err := files(mygo.OpenDialogOptions{Title: "选择皮肤 PNG", Filters: []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}}})
			post(func() {
				if ctx.Err() != nil {
					return
				}
				st.busy.Set(false)
				if err != nil {
					ui.Current().Toast("无法打开文件选择窗口")
				} else if len(paths) > 0 {
					path.Set(paths[0])
				}
			})
		}()
	}
	ui.DialogFor(path, func(file string, panel ui.Element) {
		panel.Label("修改皮肤").Style(profileDialogStyle)
		ui.Text("选择皮肤模型").Style(cardTitleStyle)
		ui.Text("上传 PNG · 64×64 或 64×32 · 最大 1 MiB").Style(captionStyle)
		ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
			button("取消").OnClick(func() { path.Set("") })
			for _, option := range []struct{ label, variant string }{{"上传经典", "classic"}, {"上传纤细", "slim"}} {
				primary(option.label).Disabled(disabled).OnClick(func() {
					path.Set("")
					m.changeSkin(func(ctx context.Context, id string) error { return m.api.UploadSkin(ctx, id, file, option.variant) })
				})
			}
		})
	})
	ui.Dialog(reset, func(panel ui.Element) {
		panel.Label("恢复默认皮肤").Style(profileDialogStyle)
		ui.Text("确认恢复默认皮肤？").Style(cardTitleStyle)
		ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
			button("取消").OnClick(func() { reset.Set(false) })
			button("确认恢复").Style(errorTextStyle).Disabled(disabled).OnClick(func() {
				reset.Set(false)
				m.changeSkin(m.api.ResetSkin)
			})
		})
	})
	ui.Dialog(capes, func(panel ui.Element) {
		panel.Label("修改披风").Style(profileDialogStyle)
		ui.Text("选择披风").Style(cardTitleStyle)
		profile := st.profile.Peek()
		cape := ui.NewSignal(activeCape(profile))
		ui.ScrollView().Style(s.MaxHeight(rowHeight*5), s.Width(s.Fill)).Children(func() {
			ui.RadioGroup(func() {
				ui.Radio(cape, "", "不显示披风")
				for _, c := range profile.Capes {
					ui.Radio(cape, c.ID, c.Alias)
				}
			}).Style(s.Gap(sp8), s.Direction(s.Vertical))
		})
		ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
			button("取消").OnClick(func() { capes.Set(false) })
			primary("应用披风").Disabled(func() bool { return disabled() || cape.Get() == activeCape(profile) }).OnClick(func() {
				v := cape.Peek()
				capes.Set(false)
				m.changeSkin(func(ctx context.Context, id string) error { return m.api.SetCape(ctx, id, v) })
			})
		})
	})
	return func() {
		profileMenu(open, iconShirt, "皮肤与披风", func(menu *ui.MenuParts) {
			item := func(label string, action func()) ui.Element {
				// Leave room for all six actions below the anchor at 780 × 520.
				return menu.Item().Label(label).Style(selectItemStyle, s.Padding(sp4, sp12), s.MinHeight(stepHeight)).
					Disabled(disabled).OnClick(action).Children(func() { ui.Text(label) })
			}
			refresh := func() { m.changeSkin(nil) }
			item("修改皮肤", pick)
			item("刷新皮肤", refresh)
			item("保存皮肤文件", func() {
				if link := officialSkinURL(st.profile.Peek().URL); link != "" {
					ui.Current().OpenURL(link)
				}
			}).Disabled(func() bool { return disabled() || officialSkinURL(st.profile.Get().URL) == "" })
			item("恢复默认皮肤", func() { reset.Set(true) })
			profileMenuSeparator(menu)
			item("修改披风", func() { capes.Set(true) })
			item("刷新披风列表", refresh)
		})
	}
}

func (m *Model) skinDialog(panel ui.Element) {
	st := m.skin
	panel.Label("正版皮肤与披风").Style(profileDialogStyle)
	ui.Row().Style(lineStyle).Children(func() {
		ui.Image(st.avatar.Get).Label("当前皮肤预览").Style(profileAvatarStyle)
		ui.Column().Style(flexStyle, s.Gap(sp4)).Children(func() {
			ui.Text(func() string { return m.profile().Name }).Style(cardTitleStyle)
			ui.Text(func() string {
				switch st.profile.Get().Variant {
				case "CLASSIC":
					return "经典模型"
				case "SLIM":
					return "纤细模型"
				default:
					return "当前外观"
				}
			}).Style(captionStyle)
		})
		button("刷新").Disabled(st.busy).OnClick(func() { m.changeSkin(nil) })
	})
	ui.Text("上传 PNG · 64×64 或 64×32 · 最大 1 MiB").Style(captionStyle)
	ui.Row().Style(lineStyle).Children(func() {
		for _, option := range []struct{ label, variant string }{{"上传经典", "classic"}, {"上传纤细", "slim"}} {
			primary(option.label).Disabled(st.busy).OnClick(func() { m.pickSkin(option.variant) })
		}
		button("恢复默认").Disabled(st.busy).OnClick(func() { m.changeSkin(m.api.ResetSkin) })
	})
	ui.Show(func() bool { return len(st.profile.Get().Capes) > 0 }, func() {
		ui.Row().Style(lineStyle).Children(func() {
			sel := ui.SelectBase(st.cape)
			sel.Trigger.Label("选择披风").Style(buttonStyle, flexStyle).Disabled(st.busy).Children(func() {
				ui.Text(func() string {
					id := st.cape.Get()
					for _, c := range st.profile.Get().Capes {
						if c.ID == id {
							return c.Alias
						}
					}
					return "不显示披风"
				}).Style(s.SingleLine(true))
				ui.Icon(iconChevronDown).Style(square(iconSmall))
			})
			sel.Popup(func(panel ui.Element) {
				panel.Style(selectPopupStyle)
				sel.Item("").Label("不显示披风").Style(selectItemStyle).Children(func() { ui.Text("不显示披风") })
				for _, c := range st.profile.Peek().Capes {
					sel.Item(c.ID).Label(c.Alias).Style(selectItemStyle).Children(func() { ui.Text(c.Alias) })
				}
			})
			button("应用披风").Disabled(func() bool { return st.busy.Get() || st.cape.Get() == activeCape(st.profile.Get()) }).OnClick(func() {
				cape := st.cape.Peek()
				m.changeSkin(func(ctx context.Context, id string) error { return m.api.SetCape(ctx, id, cape) })
			})
		})
	})
	ui.Text(func() string {
		if st.busy.Get() {
			return "正在处理…"
		}
		return st.notice.Get()
	}).Style(captionStyle)
	ui.Row().Style(lineStyle, s.Justify(s.End)).Children(func() {
		ghost("前往官网").Disabled(st.busy).OnClick(func() { ui.Current().OpenURL(skinProfileURL) })
		button("关闭").OnClick(func() { st.open.Set(false) })
	})
}

func (m *Model) pickSkin(variant string) {
	open := m.openFiles
	m.changeSkin(func(ctx context.Context, id string) error {
		paths, err := open(mygo.OpenDialogOptions{Title: "选择皮肤 PNG", Filters: []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}}})
		if err != nil {
			return errors.New("无法打开文件选择窗口")
		}
		if len(paths) == 0 || ctx.Err() != nil {
			return context.Canceled
		}
		return m.api.UploadSkin(ctx, id, paths[0], variant)
	})
}
