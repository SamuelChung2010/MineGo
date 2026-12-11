package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/install"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func (s *service) Install(versionID string) task.ID {
	return s.tasks.Start("安装 Minecraft "+versionID, func(h task.Handle) error {
		cfg, err := s.Settings()
		if err != nil {
			return fmt.Errorf("core: install settings: %w", err)
		}
		_, err = s.prepare(h, cfg.GameRoot, versionID, cfg.JavaPath)
		return err
	})
}

func (s *service) Launch(id string) task.ID {
	return s.tasks.Start("启动 "+id, func(h task.Handle) error {
		ctx := h.Context()
		cfg, err := s.Settings()
		if err != nil {
			return fmt.Errorf("core: launch settings: %w", err)
		}
		in, err := s.instances.Get(ctx, id)
		if errors.Is(err, instance.ErrNotFound) {
			// Allow an installed version to be launched without creating a profile.
			in = instance.Instance{ID: id, Name: id, VersionID: id}
		} else if err != nil {
			return fmt.Errorf("core: load instance %q: %w", id, err)
		}
		player, err := account.NewOffline(cfg.OfflineName)
		if err != nil {
			return fmt.Errorf("core: offline player: %w", err)
		}
		dir, err := instance.GameDir(cfg.GameRoot, in)
		if err != nil {
			return fmt.Errorf("core: game directory for %q: %w", id, err)
		}
		path := in.JavaPath
		if path == "" {
			path = cfg.JavaPath
		}
		memory := in.MaxMemoryMB
		if memory <= 0 {
			memory = cfg.MaxMemoryMB
		}
		game, err := s.prepare(h, cfg.GameRoot, in.VersionID, path)
		if err != nil {
			return fmt.Errorf("core: prepare instance %q: %w", id, err)
		}
		h.SetStage("launch")
		cmd, err := s.commands.Build(game.version, game.platform, launch.Options{
			Root: cfg.GameRoot, GameDir: dir, Account: player, Runtime: game.runtime,
			MaxMemoryMB: memory, ExtraJVMArgs: in.JVMArgs, LauncherName: "MineGo", LauncherVersion: s.launcherVersion,
		})
		if err != nil {
			return fmt.Errorf("core: build command for %q: %w", id, err)
		}
		// Start publishes game.started before returning. The runner owns the
		// process, drains both pipes and publishes game.exited after this task ends.
		if _, _, err := s.runner.Start(ctx, cmd, in.Name); err != nil {
			return fmt.Errorf("core: start instance %q: %w", id, err)
		}
		return nil
	})
}

type preparedGame struct {
	version  *meta.ClientJSON
	platform platform.Platform
	runtime  java.Runtime
}

// Pin the exact metadata used by the installer for the rest of this task.
// Normally Resolve runs under the installer's root lock. On Apple Silicon
// we also need it before planning, to choose the architecture of the natives.
type taskVersion struct {
	meta.Repository
	version *meta.ClientJSON
}

func (r *taskVersion) Resolve(ctx context.Context, id string) (*meta.ClientJSON, error) {
	if r.version != nil && r.version.ID == id {
		return r.version, ctx.Err()
	}
	v, err := r.Repository.Resolve(ctx, id)
	if err == nil {
		r.version = v
	}
	return v, err
}

// Both operations run the installer's quick diff. Its shared engine verifies
// cached files, repairs missing ones and joins all transfers before returning.
func (s *service) prepare(h task.Handle, root, id, path string) (preparedGame, error) {
	if _, err := instance.VersionDir(root, id); err != nil {
		return preparedGame{}, fmt.Errorf("core: version directory: %w", err)
	}
	repo, err := s.versionRepoForRoot(root)
	if err != nil {
		return preparedGame{}, fmt.Errorf("core: version repository: %w", err)
	}
	bound := &taskVersion{Repository: repo}
	ctx := context.WithValue(h.Context(), repoContextKey{}, bound)
	p := s.platform
	if p.OS == platform.MacOS && p.Arch == platform.ARM64 {
		h.SetStage("resolve")
		v, err := bound.Resolve(ctx, id)
		if err != nil {
			return preparedGame{}, fmt.Errorf("core: resolve %q: %w", id, err)
		}
		p = runtimeRequirement(v, p).Platform
	}
	if err := s.installer.Install(ctx, install.Request{Root: root, VersionID: id, Platform: p}, h); err != nil {
		if ctx.Err() != nil {
			return preparedGame{}, ctx.Err()
		}
		return preparedGame{}, fmt.Errorf("core: install %q: %w", id, err)
	}
	rt, err := s.ensureJava(h, runtimeRequirement(bound.version, s.platform), path)
	if err != nil {
		return preparedGame{}, fmt.Errorf("core: Java for %q: %w", id, err)
	}
	return preparedGame{version: bound.version, platform: p, runtime: rt}, ctx.Err()
}
