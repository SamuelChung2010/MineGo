package gui

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
)

func TestOfflineLaunchReasonWithActivityBar(t *testing.T) {
	_, m, tt := newWiredTestHarness(t, fakecore.Options{InitialAccounts: []account.Account{
		{Kind: account.Microsoft, ID: "msa:a", Name: "Alex", Verified: true},
		{Kind: account.Microsoft, ID: "msa:b", Name: "PlayerTwo", Verified: true},
		{Kind: account.Offline, ID: "offline:" + account.OfflineUUID("Locked"), Name: "Locked", Owner: "msa:c", OwnerName: "Other"},
	}})
	tt.Resize(780, 520)
	m.Apply([]event.Event{{Kind: event.TaskStarted, TaskID: "install", Name: "安装 1.21.4"}})
	tt.Advance(2 * pageDuration)
	check := func(owner, reason string) {
		t.Helper()
		previous := float32(0)
		for _, label := range []string{"离线玩家名", owner, reason, "启动游戏", "管理内容", "查看任务详情"} {
			r, ok := tt.Find(label)
			if !ok || r.H <= 0 || r.Y < previous || r.Y+r.H > 520 {
				t.Fatalf("%s outside layout after y=%v: %+v, texts=%v", label, previous, r, tt.Texts())
			}
			previous = r.Y + r.H
		}
	}
	check("所属微软账户", "请选择要绑定的微软账户")
	profileClick(t, tt, "所属微软账户", "PlayerTwo")
	if launchDisabled(t, tt) || tt.HasText("请选择要绑定的微软账户") {
		t.Fatal("owner choice did not clear the launch gate")
	}
	clearAndType(t, tt, "离线玩家名", "Locked")
	check("需重新登录 Other 的微软账户", "所属账户已失效，请重新登录")
	assertCleanTester(t, tt)
}
