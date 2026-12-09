package java

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/platform"
)

type cachedProbe struct {
	Size    int64   `json:"size"`
	ModTime int64   `json:"modTime"`
	Runtime Runtime `json:"runtime"`
}

// probeCache caches probed Java runtime metadata keyed by canonical executable
// path, file size and modification time (reuse checklist B11).
type probeCache struct {
	path   string
	mu     sync.Mutex
	loaded bool
	items  map[string]cachedProbe
}

func newProbeCache(cacheDir string) *probeCache {
	var p string
	if cacheDir != "" {
		p = filepath.Join(cacheDir, "probe-cache.json")
	}
	return &probeCache{
		path:  p,
		items: make(map[string]cachedProbe),
	}
}

func (c *probeCache) loadLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.path == "" {
		return
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var loaded map[string]cachedProbe
	if err := json.Unmarshal(data, &loaded); err == nil && loaded != nil {
		c.items = loaded
	}
}

func (c *probeCache) get(key string, size, modTime int64) (Runtime, bool) {
	if c == nil {
		return Runtime{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	entry, ok := c.items[key]
	if !ok || entry.Size != size || entry.ModTime != modTime {
		return Runtime{}, false
	}
	return entry.Runtime, true
}

func (c *probeCache) put(key string, size, modTime int64, rt Runtime) {
	if c == nil {
		return
	}
	stored := rt
	stored.Source = ""
	c.mu.Lock()
	c.loadLocked()
	c.items[key] = cachedProbe{
		Size:    size,
		ModTime: modTime,
		Runtime: stored,
	}
	var data []byte
	var path string
	if c.path != "" {
		if encoded, err := json.Marshal(c.items); err == nil {
			data = encoded
			path = c.path
		}
	}
	c.mu.Unlock()

	if path != "" && len(data) > 0 {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			_ = fsutil.WriteFileAtomic(path, data, 0o644)
		}
	}
}

// probeExecutable inspects a candidate Java executable. It prefers reading the
// sibling "release" file to avoid spawning a subprocess, falls back to running
// `java -XshowSettings:properties -version` with a timeout, and caches valid
// results keyed by canonical path, size and mtime.
func probeExecutable(
	ctx context.Context,
	plat platform.Platform,
	fsys FS,
	prober Prober,
	cache *probeCache,
	timeout time.Duration,
	rawPath string,
	source string,
) (Runtime, error) {
	if err := ctx.Err(); err != nil {
		return Runtime{}, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return Runtime{}, fmt.Errorf("java: empty executable path: %w", ErrInvalidPath)
	}
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}

	javaPath := pClean(plat.OS, rawPath)
	var explicitJavaw string

	// On Windows, a user may select javaw.exe; switch to sibling java.exe for
	// probing because javaw.exe produces no console output.
	if plat.OS == platform.Windows && strings.EqualFold(pBase(plat.OS, javaPath), "javaw.exe") {
		explicitJavaw = javaPath
		sibling := pJoin(plat.OS, pDir(plat.OS, javaPath), "java.exe")
		if info, err := fsys.Stat(sibling); err == nil && !info.IsDir() {
			javaPath = sibling
		}
	}

	canon := javaPath
	if resolved, err := fsys.EvalSymlinks(javaPath); err == nil && resolved != "" {
		canon = pClean(plat.OS, resolved)
	}

	info, err := fsys.Stat(canon)
	if err != nil {
		return Runtime{}, fmt.Errorf("java: stat %s: %w", canon, err)
	}
	if info.IsDir() {
		return Runtime{}, fmt.Errorf("java: %s is a directory: %w", canon, ErrNotJava)
	}

	key := pathKey(plat.OS, canon)
	size := info.Size()
	modTime := info.ModTime().UnixNano()
	if cached, ok := cache.get(key, size, modTime); ok {
		cached.Source = source
		if plat.OS == platform.Windows && cached.Javaw == "" {
			cached.Javaw = findJavaw(plat, fsys, canon, explicitJavaw)
		}
		return cached, nil
	}

	home := inferHomeFromJava(plat.OS, canon)
	var version, vendor string
	var major int
	var arch platform.Arch

	// Fast path: read <home>/release without spawning a process.
	if home != "" {
		if data, err := fsys.ReadFile(pJoin(plat.OS, home, "release")); err == nil {
			version, major, arch, vendor = parseRelease(data)
		}
	}

	// Fallback: invoke java -XshowSettings:properties -version.
	if major <= 0 || arch == "" {
		if prober == nil {
			return Runtime{}, fmt.Errorf("java: %s lacks complete release metadata: %w", canon, ErrNotJava)
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		out, perr := prober.Probe(probeCtx, canon, "-XshowSettings:properties", "-version")
		probeDeadline := probeCtx.Err()
		cancel()

		if perr != nil {
			if errors.Is(perr, ErrProbeTimeout) || (errors.Is(probeDeadline, context.DeadlineExceeded) && ctx.Err() == nil) {
				return Runtime{}, fmt.Errorf("java: probe %s: %w", canon, ErrProbeTimeout)
			}
			if ctx.Err() != nil {
				return Runtime{}, ctx.Err()
			}
			return Runtime{}, fmt.Errorf("java: probe %s: %w: %v", canon, ErrNotJava, perr)
		}

		pVer, pMajor, pArch, pVendor, pHome, ok := parseProbeOutput(out)
		if !ok {
			return Runtime{}, fmt.Errorf("java: %s did not report a Java version: %w", canon, ErrNotJava)
		}
		if major <= 0 {
			version = pVer
			major = pMajor
		}
		if arch == "" {
			arch = pArch
		}
		if vendor == "" {
			vendor = pVendor
		}
		if home == "" && pHome != "" {
			home = pClean(plat.OS, pHome)
		}
	}

	if major <= 0 {
		return Runtime{}, fmt.Errorf("java: %s: %w", canon, ErrNotJava)
	}
	if arch == "" {
		arch = plat.Arch
	}

	rt := Runtime{
		Home:    home,
		Java:    canon,
		Javaw:   findJavaw(plat, fsys, canon, explicitJavaw),
		Major:   major,
		Version: version,
		Arch:    arch,
		Vendor:  vendor,
		Source:  source,
	}
	cache.put(key, size, modTime, rt)
	return rt, nil
}

func inferHomeFromJava(targetOS platform.OS, javaPath string) string {
	binDir := pDir(targetOS, javaPath)
	if strings.EqualFold(pBase(targetOS, binDir), "bin") {
		return pDir(targetOS, binDir)
	}
	return binDir
}

func findJavaw(plat platform.Platform, fsys FS, javaPath, explicit string) string {
	if plat.OS != platform.Windows {
		return ""
	}
	if explicit != "" {
		if resolved, err := fsys.EvalSymlinks(explicit); err == nil && resolved != "" {
			explicit = pClean(plat.OS, resolved)
		}
		if info, err := fsys.Stat(explicit); err == nil && !info.IsDir() {
			return explicit
		}
	}
	cand := pJoin(plat.OS, pDir(plat.OS, javaPath), "javaw.exe")
	if info, err := fsys.Stat(cand); err == nil && !info.IsDir() {
		return cand
	}
	return ""
}
