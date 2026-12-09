package java

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Config configures a DefaultManager.
type Config struct {
	// Platform is the target operating system and architecture. Required.
	Platform platform.Platform
	// ManagedDir is where MineGo stores runtimes it installs (e.g.
	// <Paths.Data>/runtimes). Created lazily on install.
	ManagedDir string
	// CacheDir optionally stores the probe cache across restarts. Created
	// lazily on write.
	CacheDir string
	// GameRoot optionally points to a .minecraft directory whose runtime/
	// folder is also scanned during discovery.
	GameRoot string
	// UserJava is an optional user-configured Java executable path.
	UserJava string
	// UserJavaFunc, when non-nil, overrides UserJava dynamically (e.g. from
	// live settings).
	UserJavaFunc func() string
	// Providers is the ordered chain of runtime providers tried by Ensure
	// when no suitable local runtime exists (e.g. Mojang).
	Providers []Provider
	// FS abstracts filesystem reads for discovery and probing. Nil uses the
	// host OS filesystem.
	FS FS
	// Registry abstracts Windows registry reads. Nil uses the host registry
	// on Windows and an unsupported stub elsewhere.
	Registry Registry
	// Prober executes java binaries when release metadata is absent. Nil uses
	// os/exec with hidden console windows on Windows.
	Prober Prober
	// Getenv reads environment variables. Nil uses os.Getenv.
	Getenv func(string) string
	// ProbeTimeout bounds each subprocess probe. Zero defaults to 5s.
	ProbeTimeout time.Duration
}

// DefaultManager implements Manager using injectable discovery, probing,
// selection and a chain of runtime providers.
type DefaultManager struct {
	platform     platform.Platform
	managedDir   string
	gameRoot     string
	userJava     string
	userJavaFunc func() string
	providers    []Provider
	fs           FS
	registry     Registry
	prober       Prober
	getenv       func(string) string
	probeTimeout time.Duration
	cache        *probeCache

	installMu    sync.Mutex
	installLocks map[string]*sync.Mutex
}

var _ Manager = (*DefaultManager)(nil)

// NewManager constructs a DefaultManager from cfg without creating directories
// or starting goroutines.
func NewManager(cfg Config) (*DefaultManager, error) {
	if cfg.Platform.OS == "" || cfg.Platform.Arch == "" {
		return nil, errors.New("java: Config.Platform is required")
	}
	fsys := cfg.FS
	if fsys == nil {
		fsys = osFS{}
	}
	reg := cfg.Registry
	if reg == nil {
		reg = defaultRegistry()
	}
	prober := cfg.Prober
	if prober == nil {
		prober = execProber{}
	}
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	timeout := cfg.ProbeTimeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	return &DefaultManager{
		platform:     cfg.Platform,
		managedDir:   cfg.ManagedDir,
		gameRoot:     cfg.GameRoot,
		userJava:     cfg.UserJava,
		userJavaFunc: cfg.UserJavaFunc,
		providers:    append([]Provider(nil), cfg.Providers...),
		fs:           fsys,
		registry:     reg,
		prober:       prober,
		getenv:       getenv,
		probeTimeout: timeout,
		cache:        newProbeCache(cfg.CacheDir),
		installLocks: make(map[string]*sync.Mutex),
	}, nil
}

// Probe inspects a single Java executable path and returns its Runtime
// metadata.
func (m *DefaultManager) Probe(ctx context.Context, path string) (Runtime, error) {
	return probeExecutable(ctx, m.platform, m.fs, m.prober, m.cache, m.probeTimeout, path, "discovered")
}

// Discover lists all valid Java runtimes found on this machine, including
// MineGo-managed runtimes.
func (m *DefaultManager) Discover(ctx context.Context) ([]Runtime, error) {
	return m.discover(ctx)
}

// Ensure returns a runtime satisfying req following the selection order:
//
//  1. user-configured Java (if set),
//  2. installed Mojang runtime matching Major and Arch,
//  3. discovered Java matching Major and Arch,
//  4. download via the provider chain (calling Supports before Install).
func (m *DefaultManager) Ensure(ctx context.Context, req Requirement, h task.Handle) (Runtime, error) {
	if err := ctx.Err(); err != nil {
		return Runtime{}, err
	}
	req = m.normalizeRequirement(req)

	// 1. User-specified Java.
	userPath := m.userJava
	if m.userJavaFunc != nil {
		userPath = m.userJavaFunc()
	}
	if strings.TrimSpace(userPath) != "" {
		rt, err := probeExecutable(ctx, m.platform, m.fs, m.prober, m.cache, m.probeTimeout, userPath, "user")
		if err != nil {
			return Runtime{}, fmt.Errorf("java: configured Java %q is invalid: %w", userPath, err)
		}
		return rt, nil
	}

	// 2 & 3. Installed Mojang runtime -> matching discovered Java.
	discovered, err := m.Discover(ctx)
	if err != nil {
		return Runtime{}, err
	}
	if rt, ok := Select(req, nil, discovered); ok {
		return rt, nil
	}

	// 4. Provider chain.
	if m.managedDir == "" {
		return Runtime{}, fmt.Errorf("java: cannot install runtime without ManagedDir: %w", ErrNoRuntimeFound)
	}
	if h == nil {
		h = task.Nop(ctx)
	}

	var errs []error
	for _, provider := range m.providers {
		if err := ctx.Err(); err != nil {
			return Runtime{}, err
		}
		supported, err := provider.Supports(ctx, req)
		if err != nil {
			errs = append(errs, fmt.Errorf("provider %s supports check: %w", provider.Name(), err))
			continue
		}
		if !supported {
			continue
		}
		installDir := filepath.Join(m.managedDir, provider.Name(), installSubdir(req))
		rt, err := m.installWithLock(ctx, provider, req, installDir, h)
		if err != nil {
			if ctx.Err() != nil {
				return Runtime{}, err
			}
			errs = append(errs, fmt.Errorf("provider %s install: %w", provider.Name(), err))
			continue
		}
		return rt, nil
	}

	if len(errs) > 0 {
		return Runtime{}, fmt.Errorf("java: no runtime for Java %d on %s: %w: %v",
			req.Major, req.Platform, ErrNoRuntimeFound, errors.Join(errs...))
	}
	return Runtime{}, fmt.Errorf("java: no provider supports Java %d (component=%q) on %s: %w: %w",
		req.Major, req.Component, req.Platform, ErrNoRuntimeFound, ErrUnsupportedRuntime)
}

func (m *DefaultManager) lockInstall(dir string) func() {
	key := pathKey(m.platform.OS, dir)
	m.installMu.Lock()
	mu, ok := m.installLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		m.installLocks[key] = mu
	}
	m.installMu.Unlock()

	mu.Lock()
	return mu.Unlock
}

func (m *DefaultManager) installWithLock(ctx context.Context, provider Provider, req Requirement, installDir string, h task.Handle) (Runtime, error) {
	unlock := m.lockInstall(installDir)
	defer unlock()

	if err := ctx.Err(); err != nil {
		return Runtime{}, err
	}
	// Another goroutine may have finished installing the same runtime while we
	// waited for the lock.
	if discovered, err := m.Discover(ctx); err == nil {
		if rt, ok := Select(req, nil, discovered); ok {
			return rt, nil
		}
	}
	return provider.Install(ctx, req, installDir, h)
}

func (m *DefaultManager) normalizeRequirement(req Requirement) Requirement {
	if req.Platform.OS == "" {
		req.Platform.OS = m.platform.OS
	}
	if req.Platform.Arch == "" {
		req.Platform.Arch = m.platform.Arch
	}
	if req.Major <= 0 {
		req.Major = DefaultMajor
		if req.Component == "" {
			req.Component = DefaultComponent
		}
	}
	return req
}

func installSubdir(req Requirement) string {
	comp := req.Component
	if comp == "" {
		if defaults := defaultComponentsForMajor(req.Major); len(defaults) > 0 {
			comp = defaults[0]
		} else {
			comp = "java-" + strconv.Itoa(req.Major)
		}
	}
	platKey, ok := MojangPlatformKey(req.Platform)
	if !ok {
		platKey = req.Platform.String()
	}
	return filepath.Join(comp, platKey)
}
