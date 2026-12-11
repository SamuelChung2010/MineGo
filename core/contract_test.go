package core

import (
	"context"
	"errors"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Until their tasks wire them, the methods task #49 added answer
// ErrNotImplemented, and the ones that start work start a task that fails
// with CodeNotImplemented, so front ends can already call them.
func TestContractMethodsNotImplementedYet(t *testing.T) {
	s := newTestService(t)
	rec := record(t, s)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"LoaderVersions": func() error {
			_, err := s.LoaderVersions(ctx, modloader.Fabric, "1.21.1")
			return err
		},
		"Worlds": func() error {
			_, err := s.Worlds(ctx, "inst-1.20.1")
			return err
		},
		"SearchContent": func() error {
			_, err := s.SearchContent(ctx, content.Query{Type: content.Mod})
			return err
		},
		"ContentCategories": func() error {
			_, err := s.ContentCategories(ctx, content.Mod)
			return err
		},
		"ContentFiles": func() error {
			_, err := s.ContentFiles(ctx, content.Modrinth, content.Mod, "AANobbMI", "1.21.1", modloader.Fabric)
			return err
		},
		"Image": func() error {
			_, err := s.Image(ctx, "https://cdn.modrinth.com/data/AANobbMI/icon.png")
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s = %v, want ErrNotImplemented", name, err)
		}
	}

	for _, c := range []struct {
		name string
		id   task.ID
	}{
		{"安装 Minecraft 1.20.1 Fabric 0.16.10", s.InstallGame(InstallRequest{GameVersion: "1.20.1", Loader: modloader.Fabric, LoaderVersion: "0.16.10"})},
		{"安装 Minecraft 1.21.1", s.InstallGame(InstallRequest{GameVersion: "1.21.1"})},
		{"安装 Sodium 0.6.5", s.InstallContent(ContentRequest{InstanceID: "inst-1.20.1", Type: content.Mod, File: content.File{DisplayName: "Sodium 0.6.5"}})},
		{"安装整合包 我的包", s.InstallModpack(ModpackRequest{Path: "pack.mrpack", InstanceName: "我的包"})},
	} {
		end := rec.waitEnd(t, c.id)
		if last := end[len(end)-1]; last.Kind != event.TaskFailed || last.Err == nil || last.Err.Code != CodeNotImplemented {
			t.Errorf("task %q ended with %+v, want %s", c.name, last, CodeNotImplemented)
		}
		if info := findTask(t, s, c.id); info.Name != c.name {
			t.Errorf("task name %q, want %q", info.Name, c.name)
		}
	}
}
