package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SamuelChung2010/MineGo/core/install"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// The installer's private lock serializes installs. This outer root lock
// excludes deletion for the whole operation, including Java preparation,
// publishing the instance and the gap between repair and starting Java.
// Concurrent installs still queue inside the installer as before.
type rootActivity struct {
	mu     sync.Mutex
	active map[*rootUse]bool
}

type rootUse struct {
	owner             *rootActivity
	root              string
	dir               os.FileInfo
	version           string
	deleting, running bool
}

func (a *rootActivity) acquire(root, id string, deleting bool) (*rootUse, error) {
	dir, _ := os.Stat(root) // The first install may create the directory.
	u := &rootUse{owner: a, root: filepath.Clean(root), dir: dir, version: id, deleting: deleting}
	a.mu.Lock()
	defer a.mu.Unlock()
	for other := range a.active {
		if !strings.EqualFold(other.root, u.root) && !os.SameFile(other.dir, dir) {
			continue
		}
		switch {
		case other.deleting:
			return nil, errors.New("正在删除游戏版本，请稍后重试")
		case deleting && !other.running:
			return nil, errors.New("游戏目录正在安装或修复，请稍后重试")
		case deleting && strings.EqualFold(other.version, id):
			return nil, fmt.Errorf("版本 %s 正在运行，请先退出游戏", id)
		}
	}
	if a.active == nil {
		a.active = make(map[*rootUse]bool)
	}
	a.active[u] = true
	return u, nil
}

func (u *rootUse) release() {
	u.owner.mu.Lock()
	defer u.owner.mu.Unlock()
	delete(u.owner.active, u)
}

// Carry the actual install target through to Runner.Start. Neither an
// instance's display name nor its working directory identifies the version.
type versionTasks struct{ task.Manager }
type versionTask struct {
	task.Handle
	ctx context.Context
	use *rootUse
}
type versionTaskKey struct{}

func (h *versionTask) Context() context.Context { return h.ctx }

func (m versionTasks) Start(name string, fn task.Func) task.ID {
	return m.Manager.Start(name, func(h task.Handle) error {
		v := &versionTask{Handle: h}
		v.ctx = context.WithValue(h.Context(), versionTaskKey{}, v)
		defer func() {
			if v.use != nil {
				v.use.release()
			}
		}()
		return fn(v)
	})
}

func (a *rootActivity) install(h task.Handle, root, id string) error {
	v, ok := h.(*versionTask)
	if !ok {
		return errors.New("core: missing version task")
	}
	if v.use != nil { // A modpack reserves the root before installing its base.
		if v.use.root != filepath.Clean(root) {
			return errors.New("core: install root changed")
		}
		return nil
	}
	var err error
	v.use, err = a.acquire(root, id, false)
	return err
}

type versionInstaller struct {
	install.Installer
	activity *rootActivity
}

func (i versionInstaller) Install(ctx context.Context, req install.Request, h task.Handle) error {
	if err := i.activity.install(h, req.Root, req.VersionID); err != nil {
		return err
	}
	return i.Installer.Install(ctx, req, h)
}

type versionRunner struct{ launch.Runner }

func (r versionRunner) Start(ctx context.Context, cmd *launch.Command, name string) (launch.Process, string, error) {
	v, ok := ctx.Value(versionTaskKey{}).(*versionTask)
	if !ok || v.use == nil || v.use.version == "" {
		return nil, "", errors.New("core: missing launch target")
	}
	proc, session, err := r.Runner.Start(ctx, cmd, name)
	if err != nil {
		return nil, "", err
	}
	// Transfer ownership to the process before the task can finish.
	u := v.use
	v.use = nil
	u.owner.mu.Lock()
	u.running = true
	u.owner.mu.Unlock()
	go func() {
		_ = proc.Wait()
		u.release()
	}()
	return proc, session, nil
}
