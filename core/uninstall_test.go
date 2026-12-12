package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/install"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/task"
)

type heldGame struct {
	launch.Process
	exit chan struct{}
}

func (g heldGame) Wait() error { <-g.exit; return nil }
func (g heldGame) Start(context.Context, *launch.Command, string) (launch.Process, string, error) {
	return g, "session", nil
}

type heldRepair struct {
	install.Installer
	entered, resume chan struct{}
}

func (r heldRepair) Install(ctx context.Context, _ install.Request, _ task.Handle) error {
	close(r.entered)
	select {
	case <-r.resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestVersionLockFollowsRepairAndGame(t *testing.T) {
	s := newTestService(t)
	root := t.TempDir()
	repair := heldRepair{entered: make(chan struct{}), resume: make(chan struct{})}
	game := heldGame{exit: make(chan struct{})}
	defer close(game.exit)
	id := s.tasks.Start("launch", func(h task.Handle) error {
		i := versionInstaller{repair, &s.activity}
		if err := i.Install(h.Context(), install.Request{Root: root, VersionID: "base"}, h); err != nil {
			return err
		}
		_, _, err := (versionRunner{game}).Start(h.Context(), &launch.Command{Dir: root}, "custom name")
		return err
	})
	defer s.Cancel(id)
	select {
	case <-repair.entered:
	case <-time.After(waitTimeout):
		t.Fatal("repair did not start")
	}
	checkBusy := func(reason string) {
		t.Helper()
		if u, err := s.activity.acquire(root, "base", true); err == nil {
			u.release()
			t.Fatal("delete acquired busy root")
		} else if !strings.Contains(err.Error(), reason) {
			t.Fatal(err)
		}
	}
	checkBusy("修复")
	close(repair.resume)
	if err := s.tasks.Wait(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	checkBusy("正在运行")
	other, err := s.activity.acquire(root, "different", true)
	if err != nil {
		t.Fatal(err)
	}
	defer other.release()
	if _, err := s.activity.acquire(root, "different", false); err == nil {
		t.Fatal("install acquired root while deleting")
	}
}
