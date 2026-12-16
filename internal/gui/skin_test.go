package gui

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type skinFake struct {
	*fakecore.FakeCore
	started  chan string
	resume   chan struct{}
	uploaded bool
	hidden   bool
}

func (f *skinFake) SkinProfile(context.Context, string) (account.SkinProfile, error) {
	return account.SkinProfile{URL: "texture", Variant: "SLIM", Capes: []account.Cape{{ID: "a", Alias: "MineCon", Active: !f.hidden}}}, nil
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

func TestSkinDialog(t *testing.T) {
	f := &skinFake{FakeCore: fakecore.New(fakecore.Options{ManualStep: true}), started: make(chan string, 1), resume: make(chan struct{})}
	defer f.Close()
	m := NewModel(f)
	m.LoadSync(t.Context())
	m.openFiles = func(mygo.OpenDialogOptions) ([]string, error) { return []string{"local.png"}, nil }
	tt := ui.NewTester(m.View, 780, 520)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		tt.Advance(2 * pageDuration)
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v %v", label, err, tt.Texts())
		}
	}
	click("正版")
	click("皮肤")
	waitUntil(t, tt, "avatar fallback", func() bool { return tt.HasText("读取外观失败：贴图不可用") })
	if m.skin.avatar.Peek() != iconDefaultAvatar {
		t.Fatal("missing fallback")
	}
	click("上传纤细")
	waitUntil(t, tt, "upload", func() bool { return len(f.started) > 0 })
	if <-f.started != "local.png slim" {
		t.Fatal("wrong upload")
	}
	for _, label := range []string{"上传经典", "上传纤细", "恢复默认", "刷新", "应用披风"} {
		if a, ok := tt.AccessByRole(ui.RoleButton, label); !ok || !a.Disabled {
			t.Errorf("%s should be disabled", label)
		}
	}
	close(f.resume)
	waitUntil(t, tt, "updated avatar", func() bool { return !m.skin.busy.Peek() && m.skin.avatar.Peek() != iconDefaultAvatar })
	click("选择披风")
	click("不显示披风")
	click("应用披风")
	waitUntil(t, tt, "hidden cape", func() bool { return !m.skin.busy.Peek() && activeCape(m.skin.profile.Peek()) == "" })
	click("关闭")
	click("离线")
	if m.skin.avatar.Peek() != iconDefaultAvatar {
		t.Fatal("offline profile retained online avatar")
	}
	assertCleanTester(t, tt)
}
