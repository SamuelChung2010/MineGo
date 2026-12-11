package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/content"
	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/install"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/modpack"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// ErrNotImplemented is retained for callers checking older Core implementations.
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
	javas      *java.DefaultManager
	javaSlot   chan struct{}
	installer  install.Installer
	providers  map[modloader.Kind]modloader.Provider
	instanceMu sync.Mutex
	settings   settings.Store
	instances  instance.Store
	accounts   account.Store
	platform   platform.Platform
	// commands builds launch commands from a resolved version, the platform
	// and the launch options. It is a pure function and touches no files.
	commands launch.Builder
	// runner starts game processes and streams their output as events on bus.
	runner launch.Runner
	// launcherVersion is Deps.LauncherVersion, "0.0.0-dev" when empty.
	launcherVersion string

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
	// It names MineGo with the app's version unless the settings name a
	// User-Agent (ADR 0009).
	version := cmp.Or(deps.LauncherVersion, "0.0.0-dev")
	client := deps.HTTP
	if client == nil {
		network := cfg.Network
		if network.UserAgent == "" {
			network.UserAgent = netx.UserAgent(version)
		}
		c, err := netx.NewClient(network, deps.Proxy)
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
		Mirror:   netx.BMCLAPI,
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
		Mirror:    netx.BMCLAPI,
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
		bus:       bus,
		tasks:     task.NewManager(bus, task.Options{Clock: clock}),
		downloads: downloads,
		providers: map[modloader.Kind]modloader.Provider{
			modloader.Fabric:   modloader.NewFabric(client, netx.BMCLAPI),
			modloader.Quilt:    modloader.NewQuilt(client, netx.BMCLAPI),
			modloader.Forge:    modloader.NewForge(client, netx.BMCLAPI, downloads, deps.Platform),
			modloader.NeoForge: modloader.NewNeoForge(client, netx.BMCLAPI, downloads, deps.Platform),
		},
		javas:              javas,
		javaSlot:           make(chan struct{}, 1),
		settings:           settingsStore,
		instances:          instanceStore,
		accounts:           accountStore,
		platform:           deps.Platform,
		commands:           launch.NewBuilder(),
		runner:             launch.NewRunner(bus, launch.RunnerOptions{Clock: clock}),
		launcherVersion:    version,
		cacheDir:           deps.Paths.Cache,
		client:             client,
		clock:              clock,
		versions:           versions,
		gameRoot:           cfg.GameRoot,
		pendingSettingsErr: pendingErr,
	}
	svc.installer = install.New(dynamicVersionRepo{s: svc}, downloads, client, netx.BMCLAPI)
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
		Mirror:   netx.BMCLAPI,
		Now:      s.clock.Now,
	})
}

func (s *service) Instances(ctx context.Context) ([]instance.Instance, error) {
	return s.instances.List(ctx)
}

func (s *service) SaveInstance(ctx context.Context, in instance.Instance) error {
	s.instanceMu.Lock()
	defer s.instanceMu.Unlock()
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
			Mirror:   netx.BMCLAPI,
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

func (s *service) LoaderVersions(ctx context.Context, kind modloader.Kind, game string) ([]modloader.Version, error) {
	p := s.providers[kind]
	if p == nil {
		return nil, fmt.Errorf("core: unavailable loader %q", kind)
	}
	return p.Versions(ctx, game)
}

func (s *service) InstallGame(req InstallRequest) task.ID {
	name := "安装 Minecraft " + req.GameVersion
	if req.Loader != modloader.Vanilla {
		name += " " + req.Loader.Name() + " " + req.LoaderVersion
	}
	return s.tasks.Start(name, func(h task.Handle) error { return s.installGame(h, req) })
}

// The methods below were added to API by task #49. Each returns, or fails
// its task with, a notImplementedError that names the task wiring it.

func (s *service) Worlds(context.Context, string) ([]string, error) {
	return nil, &notImplementedError{"Worlds", "task #51"}
}

func (s *service) SearchContent(context.Context, content.Query) (*content.SearchResult, error) {
	return nil, &notImplementedError{"SearchContent", "task #51"}
}

func (s *service) ContentCategories(context.Context, content.ProjectType) ([]content.Category, error) {
	return nil, &notImplementedError{"ContentCategories", "task #51"}
}

func (s *service) ContentFiles(context.Context, content.Source, content.ProjectType, string, string, modloader.Kind) ([]content.File, error) {
	return nil, &notImplementedError{"ContentFiles", "task #51"}
}

func (s *service) Image(context.Context, string) ([]byte, error) {
	return nil, &notImplementedError{"Image", "task #51"}
}

func (s *service) InstallContent(req ContentRequest) task.ID {
	return s.failNotImplemented("安装 "+req.File.DisplayName, &notImplementedError{"InstallContent", "task #51"})
}

func (s *service) InstallModpack(req ModpackRequest) task.ID {
	label := cmp.Or(req.InstanceName, strings.TrimSuffix(filepath.Base(req.Path), filepath.Ext(req.Path)), req.ProjectID)
	if req.Path == "" {
		return s.failNotImplemented("安装整合包 "+label, &notImplementedError{"InstallModpack from a content source", "task #51"})
	}
	return s.tasks.Start("安装整合包 "+label, func(h task.Handle) error { return s.installModpack(h, req) })
}

// modpackMarker, in a modpack's version directory, holds the SHA-1 of the
// pack file being installed there, so installing the same file again after
// a cancel or a failure resumes in that directory instead of taking a new
// one.
const modpackMarker = ".minego-modpack"

// installModpack installs a local modpack file (package modpack says how).
func (s *service) installModpack(h task.Handle, req ModpackRequest) error {
	ctx := h.Context()
	cfg, err := s.Settings()
	if err != nil {
		return fmt.Errorf("core: modpack settings: %w", err)
	}
	h.SetStage("modpack-read")
	pack, err := modpack.Open(req.Path)
	if err != nil {
		return err
	}
	digest, err := fsutil.HashFile(ctx, req.Path)
	if err != nil {
		return fmt.Errorf("core: hash modpack: %w", err)
	}
	if len(pack.CurseForgeFiles) > 0 {
		h.SetStage("modpack-resolve")
		files, err := modpack.CurseForgeAPI{HTTP: s.client}.Resolve(ctx, pack.CurseForgeFiles)
		if err != nil {
			return err
		}
		pack.Files = append(pack.Files, files...)
	}
	name := cmp.Or(req.InstanceName, pack.Name, "modpack")
	id, dir, err := s.reserveModpack(ctx, cfg.GameRoot, name, pack, digest.SHA1)
	if err != nil {
		return err
	}
	h.SetStage("modpack-files")
	files := make([]download.File, 0, len(pack.Files))
	for _, f := range pack.Files {
		path, err := modpack.Target(dir, f.Path)
		if err != nil {
			return err
		}
		files = append(files, download.File{Path: path, URLs: f.URLs, Size: f.Size, Hash: download.Hash{SHA1: f.SHA1, SHA512: f.SHA512}, Required: true})
	}
	if len(files) > 0 {
		if _, err := s.downloads.Fetch(ctx, files, h); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("core: download modpack files: %w", err)
		}
	}
	h.SetStage("modpack-overrides")
	if _, err := modpack.ExtractOverrides(ctx, req.Path, dir, pack.Overrides); err != nil {
		return err
	}
	if err := s.installVersion(h, cfg, pack.GameVersion, pack.Loader, pack.LoaderVersion, id); err != nil {
		return err
	}
	s.instanceMu.Lock()
	defer s.instanceMu.Unlock()
	if _, err := s.instances.Get(ctx, id); err == nil {
		return nil
	} else if !errors.Is(err, instance.ErrNotFound) {
		return err
	}
	return s.instances.Save(ctx, instance.Instance{ID: id, Name: name, VersionID: id, Isolated: true})
}

// reserveModpack picks the version ID and directory of a modpack named name:
// modpack.DirName(name), with a "-2", "-3"… suffix while that is taken by a
// version directory, an instance, or the pack's own game or loader version.
// A directory that holds an unfinished install of the same file (its
// ".incomplete" marker and a modpackMarker with digest) is reused. A new
// directory is created with both markers, so the version lists as
// incomplete until the install succeeds.
func (s *service) reserveModpack(ctx context.Context, root, name string, pack *modpack.Pack, digest string) (string, string, error) {
	s.instanceMu.Lock()
	defer s.instanceMu.Unlock()
	list, err := s.instances.List(ctx)
	if err != nil {
		return "", "", err
	}
	used := map[string]bool{
		pack.GameVersion: true,
		modloader.VersionID(pack.GameVersion, modloader.Version{Loader: pack.Loader, Version: pack.LoaderVersion}): true,
	}
	for _, in := range list {
		used[in.ID], used[in.VersionID] = true, true
	}
	base := modpack.DirName(name)
	for n := 1; n < 1000; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		if used[id] {
			continue
		}
		dir, err := instance.VersionDir(root, id)
		if err != nil {
			return "", "", err
		}
		marker := filepath.Join(dir, modpackMarker)
		_, err = os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", "", fmt.Errorf("core: create modpack version: %w", err)
			}
			if err := fsutil.WriteFileAtomic(filepath.Join(dir, ".incomplete"), nil, 0o644); err != nil {
				return "", "", err
			}
			if err := fsutil.WriteFileAtomic(marker, []byte(digest), 0o644); err != nil {
				return "", "", err
			}
			return id, dir, nil
		}
		if err != nil {
			return "", "", err
		}
		if data, err := os.ReadFile(marker); err == nil && string(data) == digest {
			if _, err := os.Stat(filepath.Join(dir, ".incomplete")); err == nil {
				return id, dir, nil
			}
		}
	}
	return "", "", fmt.Errorf("core: no free version name for modpack %q", name)
}

// failNotImplemented starts a task that fails at once with err, so a method
// that starts work keeps returning a task ID before its module is wired.
func (s *service) failNotImplemented(name string, err *notImplementedError) task.ID {
	return s.tasks.Start(name, func(task.Handle) error { return err })
}

// notImplementedError is the error of an API method whose module is not
// wired yet. It names the method and what it waits for.
type notImplementedError struct {
	method, needs string
}

func (e *notImplementedError) Error() string {
	return fmt.Sprintf("core: %s is not implemented yet: it needs %s", e.method, e.needs)
}

func (e *notImplementedError) Unwrap() error { return ErrNotImplemented }

// ErrorCode gives a failed task its ErrorInfo code (see task.NewManager).
func (e *notImplementedError) ErrorCode() string { return CodeNotImplemented }
