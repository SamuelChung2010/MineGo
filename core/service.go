package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/install"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// ErrNotImplemented is wrapped by the errors of API methods whose module is
// not wired into New yet, so front ends can tell "not there yet" from a real
// failure with errors.Is. Install and Launch start a task that fails with it;
// the task's ErrorInfo.Code is then CodeNotImplemented.
var ErrNotImplemented = errors.New("not implemented")

// CodeNotImplemented is the event.ErrorInfo code of a task that failed with
// ErrNotImplemented.
const CodeNotImplemented = "core.not-implemented"

const (
	// downloadRetries is how many extra rounds the download engine makes over
	// a file's sources: with only the official source, one network hiccup
	// must not fail a required file (review of task #2, PR #23).
	downloadRetries = 2
	// hashCacheFile, under Paths.Cache, keeps the download engine's
	// size+mtime → hash cache across starts, so unchanged files are not
	// hashed again on every launch (audit T26).
	hashCacheFile = "download-hashes.json"
)

// New builds Core from deps.
//
// Wiring order (docs/ROADMAP.md §3, docs/TESTING.md §7): task #10 created this
// file with the modules on main at the time, the event bus and the task
// manager (one Clock for both) and the download engine; task #26 wired the
// version repository of task #3; task #5 wired Java discovery and the Mojang
// runtime provider; task #6 added the launch command builder; task #9 added
// the launch process runner. Launch uses both once the orchestration
// (task #15) is there. Each later module task wires its own module here in
// its own PR; task #15 wires the rest. Until a method's module is wired, the
// method returns an error wrapping ErrNotImplemented.
//
// New creates no directories and starts no goroutines; the only file it reads
// is the download engine's hash cache. Modules create their directories under
// deps.Paths when they first write.
func New(deps Deps) (API, error) {
	s, err := newService(deps)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// service implements API. Every field is set by newService and never
// changes, so methods need no lock: the bus, the task manager, the download
// engine and the version repository are safe for concurrent use. A module
// task adds the field of its module here and builds it in newService.
type service struct {
	bus   event.Bus
	tasks task.Manager
	// downloads is the one engine every file goes through (install, Java
	// runtimes): its concurrency limits and hash cache are process-wide.
	downloads download.Engine
	// versions fetches Mojang's version manifest with the client below and
	// caches it under Paths.Cache (meta/), so a restart within the manifest's
	// TTL makes no request. It has no game root: the root comes from the
	// settings store (task #8), and until that is wired no version is listed
	// as installed.
	versions meta.Repository
	// javas discovers local and MineGo-managed Java runtimes and installs
	// Mojang's official runtimes through downloads and client.
	javas java.Manager

	installer install.Installer
	platform  platform.Platform
	// commands builds launch commands from a resolved version, the platform
	// and the launch options. It is a pure function and touches no files.
	commands launch.Builder
	// runner starts game processes and streams their output as events on bus.
	runner launch.Runner
}

func newService(deps Deps) (*service, error) {
	if err := deps.check(); err != nil {
		return nil, err
	}
	// Modules that fetch (meta, java, the download engine) all use client.
	client := deps.HTTP
	if client == nil {
		// The settings store (task #8) will pass the saved netx.Config here;
		// until then the defaults apply: the system proxy through deps.Proxy.
		c, err := netx.NewClient(netx.Config{}, deps.Proxy)
		if err != nil {
			return nil, fmt.Errorf("core: HTTP client: %w", err)
		}
		client = c
	}
	clock := event.SystemClock{}
	versions, err := meta.NewRepository(meta.RepoConfig{
		CacheDir: deps.Paths.Cache,
		HTTP:     client,
		Now:      clock.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("core: version repository: %w", err)
	}
	downloads := download.New(client, download.Options{
		Retries:       downloadRetries,
		HashCachePath: filepath.Join(deps.Paths.Cache, hashCacheFile),
	})
	javaCache := filepath.Join(deps.Paths.Cache, "java")
	mojangJava, err := java.NewMojangProvider(java.MojangConfig{
		HTTP:      client,
		Downloads: downloads,
		CacheDir:  javaCache,
		Now:       clock.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("core: Mojang Java provider: %w", err)
	}
	javas, err := java.NewManager(java.Config{
		Platform:   deps.Platform,
		ManagedDir: filepath.Join(deps.Paths.Data, "runtimes"),
		CacheDir:   javaCache,
		Providers:  []java.Provider{mojangJava},
	})
	if err != nil {
		return nil, fmt.Errorf("core: Java manager: %w", err)
	}
	bus := event.NewBus(event.BusOptions{Clock: clock})
	return &service{
		bus:       bus,
		tasks:     task.NewManager(bus, task.Options{Clock: clock}),
		downloads: downloads,
		versions:  versions,
		javas:     javas,
		installer: install.New(versions, downloads, client, nil),
		platform:  deps.Platform,
		commands:  launch.NewBuilder(),
		runner:    launch.NewRunner(bus, launch.RunnerOptions{Clock: clock}),
	}, nil
}

// check reports what New cannot work without.
func (d Deps) check() error {
	if d.Platform.OS == "" || d.Platform.Arch == "" {
		return errors.New("core: Deps.Platform is not set")
	}
	for _, p := range []struct{ name, dir string }{
		{"Data", d.Paths.Data},
		{"Cache", d.Paths.Cache},
	} {
		if !filepath.IsAbs(p.dir) {
			return fmt.Errorf("core: Deps.Paths.%s must be an absolute directory, got %q", p.name, p.dir)
		}
	}
	return nil
}

func (s *service) Subscribe(opts event.SubscribeOptions) event.Subscription {
	return s.bus.Subscribe(opts)
}

func (s *service) Tasks() []task.Info { return s.tasks.Snapshot() }

func (s *service) Cancel(id task.ID) bool { return s.tasks.Cancel(id) }

func (s *service) Versions(ctx context.Context) (*VersionList, error) {
	m, err := s.versions.Manifest(ctx)
	if err != nil {
		return nil, err
	}
	installed, err := s.versions.Installed(ctx)
	if err != nil {
		return nil, err
	}
	return &VersionList{
		LatestRelease:  m.Latest.Release,
		LatestSnapshot: m.Latest.Snapshot,
		Available:      m.Versions,
		Installed:      installed,
	}, nil
}

func (s *service) Install(versionID string) task.ID {
	return s.tasks.Start("安装 Minecraft "+versionID, func(h task.Handle) error {
		cfg, err := s.Settings()
		if errors.Is(err, ErrNotImplemented) {
			return notImplemented("Install", "the game directory from the settings store (task #8) for the vanilla installer (task #7)")
		}
		if err != nil {
			return fmt.Errorf("core: load game directory: %w", err)
		}
		return s.installer.Install(h.Context(), install.Request{
			VersionID: versionID,
			Root:      cfg.GameRoot,
			Platform:  s.platform,
		}, h)
	})
}

func (s *service) Launch(instanceID string) task.ID {
	err := notImplemented("Launch", "the launch orchestration (task #15)")
	return s.tasks.Start("启动 "+instanceID, func(task.Handle) error { return err })
}

func (s *service) Instances(context.Context) ([]instance.Instance, error) {
	return nil, notImplemented("Instances", "the instance store (package instance, task #8)")
}

func (s *service) SaveInstance(context.Context, instance.Instance) error {
	return notImplemented("SaveInstance", "the instance store (package instance, task #8)")
}

func (s *service) JavaRuntimes(ctx context.Context) ([]java.Runtime, error) {
	return s.javas.Discover(ctx)
}

func (s *service) Settings() (settings.Settings, error) {
	return settings.Settings{}, notImplemented("Settings", "the settings store (package settings, task #8)")
}

func (s *service) SaveSettings(settings.Settings) error {
	return notImplemented("SaveSettings", "the settings store (package settings, task #8)")
}

// notImplementedError is the error of an API method whose module is not
// wired yet. It names the method and what it waits for.
type notImplementedError struct {
	method, needs string
}

func notImplemented(method, needs string) error {
	return &notImplementedError{method: method, needs: needs}
}

func (e *notImplementedError) Error() string {
	return fmt.Sprintf("core: %s is not implemented yet: it needs %s", e.method, e.needs)
}

func (e *notImplementedError) Unwrap() error { return ErrNotImplemented }

// ErrorCode gives a failed task its ErrorInfo code (see task.NewManager).
func (e *notImplementedError) ErrorCode() string { return CodeNotImplemented }
