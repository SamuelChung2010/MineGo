package gui

import (
	"github.com/SamuelChung2010/MineGo/internal/version"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	repositoryName = "SamuelChung2010/MineGo"
	repositoryURL  = "https://github.com/" + repositoryName
)

func morePage() {
	ui.Text("更多").Style(pageTitleStyle)
	ui.Column().Style(cardStyle, s.Gap(sp24)).Dividers(separator).Children(func() {
		ui.Row().Style(pageHeaderRowStyle).Children(func() {
			listIcon(iconPackage)
			ui.Column().Style(flexStyle, s.Gap(sp4)).Children(func() {
				ui.Row().Style(contentMetaRowStyle).Children(func() {
					ui.Text("MineGo Launcher").Style(cardTitleStyle)
					ui.Badge(version.Launcher).Style(badgeSuccessStyle)
				})
				ui.Text("在 GitHub 发布页查看更新说明，手动下载新版本。").Style(captionStyle)
			})
			// Include prereleases, which GitHub's /latest link skips.
			primary("查看更新").OnClick(func() { ui.Current().OpenURL(repositoryURL + "/releases") })
		})
		ui.Row().Style(pageHeaderRowStyle).Children(func() {
			listIcon(iconBranch)
			ui.Column().Style(flexStyle, s.Gap(sp4)).Children(func() {
				ui.Text("GitHub 仓库").Style(cardTitleStyle)
				ui.Text(repositoryName).Style(captionStyle)
			})
			button("打开仓库").OnClick(func() { ui.Current().OpenURL(repositoryURL) })
		})
	})
}
