package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"

	"github.com/SamuelChung2010/MineGo/core/account"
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
	// Store filenames under Paths.Data.
	settingsFile  = "settings.json"
	instancesFile = "instances.json"
	accountsFile  = "accounts.json"
)

// New builds Core from deps.
//
// Wiring order (docs/ROADMAP.md §3, docs/TESTING.md §7): task #10 created this
// file with the modules on main at the time, the event bus and the task
// manager (one Clock for both) and the download engine; task #26 wired the
// version repository of task #3; task #5 wired Java discovery and the Mojang
// runtime provider. Task #7 wired the vanilla installer. Task #6 added the
// launch command builder. Task #8 wired the settings, instance and account
// stores. Task #9 added the launch process runner. Launch uses the builder and
// runner once the orchestration (task #15) is there. Each later module task
// wires its own module here in its own PR. Task #15 wires the rest. Until a
// method's module is wired, it returns an error wrapping ErrNotImplemented.
//
// New creates no directories and starts no goroutines; the only files it reads
// are Paths.Data/settings.json (if present) and the download engine's hash
// cache. Modules create their directories under deps.Paths when they first
// write.
func New(deps Deps) (API, error) {
	s, err := newService(deps)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// service implements API. The bus, task manager, download engine and stores
// are set by newService and are safe for concurrent use. mu protects versions,
// gameRoot and pendingSettingsErr so SaveSettings can replace the version
// repository when GameRoot changes (PR #27 review).
type service struct {
	bus   event.Bus
	tasks task.Manager
	// downloads is the one engine every file goes through (install, Java
	// runtimes): its concurrency limits and hash cache are process-wide.
	downloads download.Engine
	// javas discovers local and MineGo-managed Java runtimes and installs
	// Mojang's official runtimes through downloads and client.
	javas     *java.DefaultManager
	javaSlot  chan struct{}
	installer install.Installer
	settings  settings.Store
	instances instance.Store
	accounts  account.Store
	platform  platform.Platform
	// commands builds launch commands from a resolved version, the platform
	// and the launch options. It is a pure function and touches no files.
	commands launch.Builder
	// runner starts game processes and streams their output as events on bus.
	runner launch.Runner

	cacheDir string
	client   *http.Client
	clock    event.Clock

	mu sync.RWMutex
	// versions fetches Mojang's version manifest with client and caches it
	// under Paths.Cache (meta/), so a restart or GameRoot change within the
	// manifest's TTL makes no request. Replaced when SaveSettings changes
	// GameRoot; installer stays a single instance reading through
	// dynamicVersionRepo so its per-root lock table is preserved.
	versions meta.Repository
	gameRoot string
	// pendingSettingsErr holds a settings.ErrCorrupt encountered during
	// newService so the first Settings() call can surface it to the caller
	// while Core continues with defaults.
	pendingSettingsErr error
}

func newService(deps Deps) (*service, error) {
	if err := deps.check(); err != nil {
		return nil, err
	}
	settingsStore, err := settings.NewFileStore(filepath.Join(deps.Paths.Data, settingsFile))
	if err != nil {
		return nil, fmt.Errorf("core: settings store: %w", err)
	}
	instanceStore, err := instance.NewFileStore(filepath.Join(deps.Paths.Data, instancesFile))
	if err != nil {
		return nil, fmt.Errorf("core: instance store: %w", err)
	}
	accountStore, err := account.NewFileStore(filepath.Join(deps.Paths.Data, accountsFile))
	if err != nil {
		return nil, fmt.Errorf("core: account store: %w", err)
	}
	cfg, pendingErr := settingsStore.Load()
	if pendingErr != nil && !errors.Is(pendingErr, settings.ErrCorrupt) {
		return nil, fmt.Errorf("core: load settings: %w", pendingErr)
	}

	// Modules that fetch (meta, java, the download engine) all use client.
	client := deps.HTTP
	if client == nil {
		c, err := netx.NewClient(cfg.Network, deps.Proxy)
		if err != nil {
			return nil, fmt.Errorf("core: HTTP client: %w", err)
		}
		client = c
	}
	clock := event.SystemClock{}
	versions, err := meta.NewRepository(meta.RepoConfig{
		Root:     cfg.GameRoot,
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
	svc := &service{
		bus:                bus,
		tasks:              task.NewManager(bus, task.Options{Clock: clock}),
		downloads:          downloads,
		javas:              javas,
		javaSlot:           make(chan struct{}, 1),
		settings:           settingsStore,
		instances:          instanceStore,
		accounts:           accountStore,
		platform:           deps.Platform,
		commands:           launch.NewBuilder(),
		runner:             launch.NewRunner(bus, launch.RunnerOptions{Clock: clock}),
		cacheDir:           deps.Paths.Cache,
		client:             client,
		clock:              clock,
		versions:           versions,
		gameRoot:           cfg.GameRoot,
		pendingSettingsErr: pendingErr,
	}
	svc.installer = install.New(dynamicVersionRepo{s: svc}, downloads, client, nil)
	return svc, nil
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

func (s *service) versionRepo() meta.Repository {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.versions
}

func (s *service) Versions(ctx context.Context) (*VersionList, error) {
	repo := s.versionRepo()
	m, err := repo.Manifest(ctx)
	if err != nil {
		return nil, err
	}
	installed, err := repo.Installed(ctx)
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

// repoContextKey binds an install task's context to the meta.Repository for
// its target GameRoot, so switching GameRoot while a task is queued on the
// shared installer lock cannot make it resolve metadata from another root.
type repoContextKey struct{}

// dynamicVersionRepo delegates every meta.Repository call to the repository
// bound to ctx (when set by Install), or otherwise to the service's current
// version repository. This lets install.Installer stay a single instance with
// one shared per-root lock table across GameRoot changes.
type dynamicVersionRepo struct {
	s *service
}

func (d dynamicVersionRepo) repoFor(ctx context.Context) meta.Repository {
	if r, ok := ctx.Value(repoContextKey{}).(meta.Repository); ok && r != nil {
		return r
	}
	return d.s.versionRepo()
}

func (d dynamicVersionRepo) Manifest(ctx context.Context) (*meta.VersionManifest, error) {
	return d.repoFor(ctx).Manifest(ctx)
}

func (d dynamicVersionRepo) Installed(ctx context.Context) ([]meta.InstalledVersion, error) {
	return d.repoFor(ctx).Installed(ctx)
}

func (d dynamicVersionRepo) Resolve(ctx context.Context, id string) (*meta.ClientJSON, error) {
	return d.repoFor(ctx).Resolve(ctx, id)
}

func (s *service) versionRepoForRoot(root string) (meta.Repository, error) {
	clean := root
	if clean != "" {
		clean = filepath.Clean(clean)
	}
	s.mu.RLock()
	if clean == s.gameRoot && s.versions != nil {
		repo := s.versions
		s.mu.RUnlock()
		return repo, nil
	}
	s.mu.RUnlock()
	return meta.NewRepository(meta.RepoConfig{
		Root:     clean,
		CacheDir: s.cacheDir,
		HTTP:     s.client,
		Now:      s.clock.Now,
	})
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
		repo, err := s.versionRepoForRoot(cfg.GameRoot)
		if err != nil {
			return fmt.Errorf("core: version repository: %w", err)
		}
		ctx := context.WithValue(h.Context(), repoContextKey{}, repo)
		return s.installer.Install(ctx, install.Request{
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

func (s *service) Instances(ctx context.Context) ([]instance.Instance, error) {
	return s.instances.List(ctx)
}

func (s *service) SaveInstance(ctx context.Context, in instance.Instance) error {
	return s.instances.Save(ctx, in)
}

func (s *service) JavaRuntimes(ctx context.Context) ([]java.Runtime, error) {
	return s.javas.Discover(ctx)
}

func (s *service) Settings() (settings.Settings, error) {
	s.mu.Lock()
	pending := s.pendingSettingsErr
	s.pendingSettingsErr = nil
	s.mu.Unlock()

	cfg, err := s.settings.Load()
	if err != nil {
		return cfg, err
	}
	return cfg, pending
}

func (s *service) SaveSettings(cfg settings.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.settings.Save(cfg); err != nil {
		return err
	}
	s.pendingSettingsErr = nil

	newRoot := cfg.GameRoot
	if newRoot != "" {
		newRoot = filepath.Clean(newRoot)
	}
	if newRoot != s.gameRoot {
		repo, err := meta.NewRepository(meta.RepoConfig{
			Root:     newRoot,
			CacheDir: s.cacheDir,
			HTTP:     s.client,
			Now:      s.clock.Now,
		})
		if err != nil {
			return fmt.Errorf("core: version repository: %w", err)
		}
		s.versions = repo
		s.gameRoot = newRoot
	}
	return nil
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
