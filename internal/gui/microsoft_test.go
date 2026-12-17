package gui

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo/ui"
)

func TestMicrosoftGateAndDeviceDialog(t *testing.T) {
	fc, m, tt := newWiredTestHarness(t, fakecore.Options{InitialAccounts: []account.Account{}})
	tt.Resize(780, 520)
	tt.Advance(pageDuration)
	a, ok := tt.AccessByRole(ui.RoleRadio, "离线")
	if !ok || !a.Disabled || !tt.HasText(ownershipHint) || !launchDisabled(t, tt) {
		t.Fatalf("gate: %+v %v", a, tt.Texts())
	}
	for _, cancel := range []bool{true, false} {
		if err := tt.Click("微软登录"); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, tt, "device code", func() bool { return tt.HasText("TEST-ONLY") })
		tt.Advance(pageDuration * 2)
		if err := tt.Click("复制代码"); err != nil || tt.Clipboard() != "TEST-ONLY" {
			t.Fatalf("copy: %v", err)
		}
		if cancel {
			if err := tt.Click("取消"); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, tt, "cancel", func() bool { return m.loginTask == "" && !m.loginOpen.Peek() })
			tt.Advance(pageDuration * 2)
		} else {
			fc.StepAll()
			waitUntil(t, tt, "registration error", func() bool { return tt.HasText(account.ErrAppNotAuthorized.Error()) })
		}
	}
	assertCleanTester(t, tt)
}

func TestMicrosoftRemoveLastProfile(t *testing.T) {
	_, m, tt := newWiredTestHarness(t, fakecore.Options{})
	if err := tt.Click("正版"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("移除账户"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "remove", func() bool { return len(m.profiles.Peek()) == 0 })
	if !tt.HasText(ownershipHint) {
		t.Fatal("gate not restored")
	}
	assertCleanTester(t, tt)
}

func TestOfflineOwnerLockedWithAnotherProfile(t *testing.T) {
	_, _, tt := newWiredTestHarness(t, fakecore.Options{InitialAccounts: []account.Account{
		{Kind: account.Microsoft, ID: "msa:b", Name: "Other", Verified: true},
		{Kind: account.Offline, ID: "offline:" + account.OfflineUUID("Steve"), Name: "Steve", Owner: "msa:a", OwnerName: "Alex"},
	}})
	if !launchDisabled(t, tt) || !tt.HasText("需重新登录 Alex 的微软账户") {
		t.Fatalf("locked profile: %v", tt.Texts())
	}
	if b, ok := tt.AccessByRole(ui.RoleButton, "移除"); !ok || !b.Disabled {
		t.Fatal("locked name can be removed")
	}
	if _, ok := tt.Find("绑定"); ok {
		t.Fatal("locked profile can be rebound")
	}
	assertCleanTester(t, tt)
}

func TestOfflineOwnerSelection(t *testing.T) {
	_, _, tt := newWiredTestHarness(t, fakecore.Options{InitialAccounts: []account.Account{
		{Kind: account.Microsoft, ID: "msa:a", Name: "Alex", Verified: true},
		{Kind: account.Microsoft, ID: "msa:b", Name: "Other", Verified: true},
	}})
	if !launchDisabled(t, tt) {
		t.Fatal("unbound settings unlocked")
	}
	for _, label := range []string{"所属微软账户", "Other", "绑定"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, tt, "verified owner", func() bool { return tt.HasText("所属微软账户：Other") && !launchDisabled(t, tt) })
	assertCleanTester(t, tt)
}

func TestLoginSelectsSavedProfile(t *testing.T) {
	const uuid = "01234567-89ab-cdef-0123-456789abcdef"
	_, m, tt := newWiredTestHarness(t, fakecore.Options{InitialAccounts: []account.Account{
		{Kind: account.Microsoft, ID: "msa:" + uuid, UUID: uuid, Name: "Alex", Verified: true},
		{Kind: account.Microsoft, ID: "msa:b", Name: "Other", Verified: true},
	}})
	tt.Resize(780, 520)
	tt.Advance(pageDuration)
	for _, label := range []string{"正版", "微软登录"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, tt, "device code", func() bool { return tt.HasText("TEST-ONLY") })
	id := string(m.loginTask)
	m.Apply([]event.Event{
		{Kind: core.MicrosoftSignedIn, TaskID: "old", Message: "msa:b"},
		{Kind: core.MicrosoftSignedIn, TaskID: id, Message: "msa:" + uuid},
		{Kind: event.TaskFinished, TaskID: id},
	})
	waitUntil(t, tt, "saved account", func() bool {
		return !m.loginOpen.Peek() && tt.HasText("Alex") && m.selectedProfile.Peek() == "msa:"+uuid
	})
	tt.Advance(pageDuration * 2)
	if err := tt.Click("查看 UUID"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(uuid) {
		t.Fatal("missing Minecraft UUID")
	}
	assertCleanTester(t, tt)
}

func TestRemoveAndRebindOfflineName(t *testing.T) {
	_, m, tt := newWiredTestHarness(t, fakecore.Options{})
	tt.Resize(780, 520)
	tt.Advance(pageDuration)
	if err := tt.Click("移除"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "unbound", func() bool {
		return len(m.offlineProfiles.Peek()) == 0 && tt.HasText("绑定") && launchDisabled(t, tt)
	})
	if err := tt.Click("绑定"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, "rebound", func() bool { return tt.HasText("所属微软账户：Alex") && !launchDisabled(t, tt) })
	assertCleanTester(t, tt)
}
