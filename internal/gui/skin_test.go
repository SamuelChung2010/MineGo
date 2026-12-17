package gui

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type skinFake struct {
	*fakecore.FakeCore
	started       chan string
	resume        chan struct{}
	uploaded      bool
	hidden        bool
	reads, resets atomic.Int32
}

func (f *skinFake) SkinProfile(context.Context, string) (account.SkinProfile, error) {
	f.reads.Add(1)
	return account.SkinProfile{URL: "https://textures.minecraft.net/texture/demo", Variant: "SLIM", Capes: []account.Cape{{ID: "a", Alias: "MineCon", Active: !f.hidden}}}, nil
}
func (f *skinFake) SkinAvatar(context.Context, string) (*image.RGBA, error) {
	if !f.uploaded {
		return nil, errors.New("贴图不可用")
	}
	return image.NewRGBA(image.Rect(0, 0, 128, 128)), nil
}
func (f *skinFake) UploadSkin(ctx context.Context, id, path, variant string) error {
	f.started <- path + " " + variant
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.resume:
		f.uploaded = true
		return nil
	}
}
func (f *skinFake) SetCape(_ context.Context, id, cape string) error {
	f.hidden = cape == ""
	return nil
}

var skinMenuItems = []string{"修改皮肤", "刷新皮肤", "保存皮肤文件", "恢复默认皮肤", "修改披风", "刷新披风列表"}

func (f *skinFake) ResetSkin(context.Context, string) error {
	f.resets.Add(1)
	return nil
}

func TestSkinMenu(t *testing.T) {
	f := &skinFake{FakeCore: fakecore.New(fakecore.Options{ManualStep: true}), started: make(chan string, 1), resume: make(chan struct{})}
	defer f.Close()
	m := NewModel(f)
	m.LoadSync(t.Context())
	m.openFiles = func(mygo.OpenDialogOptions) ([]string, error) { return []string{"local.png"}, nil }
	tt := ui.NewTester(m.View, 780, 520)
	defer tt.Close()
	menu := func() {
		t.Helper()
		hoverProfile(t, tt, "微软账户头像")
		profileClick(t, tt, "皮肤与披风")
	}
	profileClick(t, tt, "正版")
	waitUntil(t, tt, "avatar fallback", func() bool { return tt.HasText("读取外观失败：贴图不可用") })
	if m.skin.avatar.Peek() != iconDefaultAvatar {
		t.Fatal("missing fallback")
	}
	menu()
	for _, label := range skinMenuItems {
		if a, ok := tt.AccessByRole(ui.RoleMenuItem, label); !ok || a.Disabled {
			t.Fatalf("%s unavailable: %+v", label, a)
		}
	}
	profileClick(t, tt, "修改皮肤")
	waitUntil(t, tt, "model picker", func() bool { return tt.HasText("上传纤细") })
	profileClick(t, tt, "上传纤细")
	waitUntil(t, tt, "upload", func() bool { return len(f.started) > 0 })
	if <-f.started != "local.png slim" {
		t.Fatal("wrong upload")
	}
	menu()
	for _, label := range skinMenuItems {
		if a, ok := tt.AccessByRole(ui.RoleMenuItem, label); !ok || !a.Disabled {
			t.Errorf("%s should be disabled", label)
		}
	}
	tt.Key(0, ui.KeyEscape)
	close(f.resume)
	waitUntil(t, tt, "updated avatar", func() bool { return !m.skin.busy.Peek() && m.skin.avatar.Peek() != iconDefaultAvatar })
	for _, label := range []string{"刷新皮肤", "刷新披风列表"} {
		before := f.reads.Load()
		menu()
		profileClick(t, tt, label)
		waitUntil(t, tt, label, func() bool { return !m.skin.busy.Peek() && f.reads.Load() > before })
	}
	menu()
	profileClick(t, tt, "保存皮肤文件")
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://textures.minecraft.net/texture/demo" {
		t.Fatal(urls)
	}
	menu()
	profileClick(t, tt, "恢复默认皮肤", "取消")
	if f.resets.Load() != 0 {
		t.Fatal("reset without confirmation")
	}
	menu()
	profileClick(t, tt, "恢复默认皮肤", "确认恢复")
	waitUntil(t, tt, "reset", func() bool { return !m.skin.busy.Peek() && f.resets.Load() == 1 })
	menu()
	profileClick(t, tt, "修改披风", "不显示披风", "应用披风")
	waitUntil(t, tt, "hidden cape", func() bool { return !m.skin.busy.Peek() && activeCape(m.skin.profile.Peek()) == "" })
	menu()
	profileClick(t, tt, "修改披风", "MineCon", "应用披风")
	waitUntil(t, tt, "equipped cape", func() bool { return !m.skin.busy.Peek() && activeCape(m.skin.profile.Peek()) == "a" })
	profileClick(t, tt, "离线")
	if m.skin.avatar.Peek() != iconDefaultAvatar {
		t.Fatal("offline profile retained online avatar")
	}
	assertCleanTester(t, tt)
}

func TestOfficialSkinURL(t *testing.T) {
	for _, raw := range []string{"", "http://textures.minecraft.net/texture/a", "https://textures.minecraft.net.evil.test/a", "https://textures.minecraft.net@evil.test/a", "https://evil.test@textures.minecraft.net/a", "https://textures.minecraft.net:443/a", "file:///skin.png"} {
		if officialSkinURL(raw) != "" {
			t.Errorf("accepted %q", raw)
		}
	}
}
