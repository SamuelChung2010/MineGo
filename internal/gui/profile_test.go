package gui

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

func TestProfileToolsFollowPointerOnly(t *testing.T) {
	_, m, tt := newWiredTestHarness(t, fakecore.Options{})
	tt.Resize(780, 520)
	tt.Advance(pageDuration)
	avatar, _ := tt.Find("默认皮肤头像")
	play, _ := tt.Find("启动游戏")
	check := func(shown bool) {
		t.Helper()
		tt.Advance(hoverDuration * 2)
		for _, label := range []string{"皮肤与披风", "修改信息", "切换账号"} {
			if _, ok := tt.Find(label); ok != shown {
				t.Fatalf("expected %s visible=%v", label, shown)
			}
		}
		if r, _ := tt.Find("启动游戏"); r != play {
			t.Fatalf("launch button shifted: %+v", r)
		}
	}
	hover := func(label string) {
		t.Helper()
		if err := tt.Hover(label); err != nil {
			t.Fatal(err)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	hover("默认皮肤头像")
	check(true)
	hover("修改信息")
	check(true)
	edit, _ := tt.Find("修改信息")
	click("修改信息")
	hover("启动游戏")
	check(false)
	tt.MoveTo(edit.Center())
	check(false)
	if !tt.Focused("离线玩家名") {
		t.Fatal("edit lost focus on pointer exit")
	}
	tt.Type("Player_1")
	if m.offlineName.Peek() != "Player_1" {
		t.Fatal("edit did not select existing name")
	}
	hover("离线玩家名")
	check(true)
	click("切换账号")
	tt.Advance(pageDuration * 2)
	clearAndType(t, tt, "新离线玩家名", "x")
	tt.Key(0, ui.KeyEnter)
	if m.offlineName.Peek() != "Player_1" {
		t.Fatal("invalid player accepted")
	}
	clearAndType(t, tt, "新离线玩家名", "Alex")
	click("确认切换")
	tt.Advance(pageDuration * 2)
	if m.offlineName.Peek() != "Alex" {
		t.Fatal("offline name did not switch")
	}
	click("选择离线玩家名")
	click("Player_1")
	click("选择离线玩家名")
	if _, ok := tt.Find("Alex"); !ok {
		t.Fatal("newly selected name missing from history")
	}
	tt.Key(0, ui.KeyEscape)
	if m.offlineName.Peek() != "Player_1" {
		t.Fatal("dropdown did not restore the previous name")
	}
	hover("默认皮肤头像")
	check(true)
	click("皮肤与披风")
	tt.Advance(pageDuration * 2)
	click("前往官网")
	tt.Advance(pageDuration * 2)
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != skinProfileURL {
		t.Fatalf("skin link: %q", urls)
	}
	hover("启动游戏")
	check(false)
	if r, _ := tt.Find("默认皮肤头像"); r != avatar {
		t.Fatalf("avatar shifted: %+v -> %+v", avatar, r)
	}
	assertCleanTester(t, tt)
}

func TestDirectOfflineNameEdit(t *testing.T) {
	_, m, tt := newWiredTestHarness(t, fakecore.Options{})
	before := m.offlineName.Peek()
	clearAndType(t, tt, "离线玩家名", "Samuel")
	if m.offlineName.Peek() != "Samuel" {
		t.Fatal("name was not directly editable")
	}
	if _, ok := tt.Find("修改信息"); ok {
		t.Fatal("keyboard focus revealed hover tools")
	}
	if err := tt.Click("选择离线玩家名"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(before); err != nil {
		t.Fatal(err)
	}
	if m.offlineName.Peek() != before {
		t.Fatal("name dropdown did not restore initial name")
	}
	assertCleanTester(t, tt)
}

func TestOfflineRemovalConfirmation(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{})
	hoverProfile(t, tt, "默认皮肤头像")
	profileClick(t, tt, "切换账号")
	clearAndType(t, tt, "新离线玩家名", "Player2")
	profileClick(t, tt, "移除当前离线名")
	checkBound := func(want bool) {
		t.Helper()
		accounts, err := fc.Accounts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		bound := false
		for _, a := range accounts {
			if a.Name == "Steve" && a.Owner == "msa:demo" {
				bound = true
			}
		}
		if bound != want || m.removing.Peek() {
			t.Fatalf("Steve bound=%v, want %v, removing=%v", bound, want, m.removing.Peek())
		}
	}
	if !tt.HasText("确认移除离线名 Steve") || !tt.HasText("微软账户 Alex") {
		t.Fatalf("missing removal target: %v", tt.Texts())
	}
	checkBound(true)
	profileClick(t, tt, "取消")
	checkBound(true)
	if input, ok := tt.AccessByRole(ui.RoleTextField, "新离线玩家名"); !ok || input.Value != "Player2" {
		t.Fatal("cancelling removal discarded the draft name")
	}
	profileClick(t, tt, "移除当前离线名", "确认移除")
	waitUntil(t, tt, "confirmed removal", func() bool { return tt.HasText("启动时将绑定到 Alex") })
	checkBound(false)
	assertCleanTester(t, tt)
}
