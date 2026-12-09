package java

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

// memFS is an in-memory FS for cross-platform unit tests.
type memFS struct {
	os       platform.OS
	mu       sync.RWMutex
	files    map[string]memFile
	dirs     map[string]bool
	symlinks map[string]string
}

type memFile struct {
	data    []byte
	modTime time.Time
}

func newMemFS(targetOS platform.OS) *memFS {
	return &memFS{
		os:       targetOS,
		files:    make(map[string]memFile),
		dirs:     make(map[string]bool),
		symlinks: make(map[string]string),
	}
}

func (f *memFS) addFile(p string, content string) {
	f.addFileWithTime(p, content, time.Unix(1700000000, 0))
}

func (f *memFS) addFileWithTime(p string, content string, mt time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := pClean(f.os, p)
	k := pathKey(f.os, c)
	f.files[k] = memFile{data: []byte(content), modTime: mt}
	f.ensureParentsLocked(c)
}

func (f *memFS) addDir(p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := pClean(f.os, p)
	f.dirs[pathKey(f.os, c)] = true
	f.ensureParentsLocked(c)
}

func (f *memFS) addSymlink(linkPath, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := pClean(f.os, linkPath)
	f.symlinks[pathKey(f.os, c)] = pClean(f.os, target)
	f.ensureParentsLocked(c)
}

func (f *memFS) ensureParentsLocked(c string) {
	cur := c
	for {
		parent := pDir(f.os, cur)
		if parent == cur || parent == "." {
			break
		}
		f.dirs[pathKey(f.os, parent)] = true
		cur = parent
	}
}

func (f *memFS) Stat(name string) (fs.FileInfo, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	resolved := f.resolveLocked(name)
	k := pathKey(f.os, resolved)
	if mf, ok := f.files[k]; ok {
		return memFileInfo{name: pBase(f.os, resolved), size: int64(len(mf.data)), modTime: mf.modTime}, nil
	}
	if f.dirs[k] {
		return memFileInfo{name: pBase(f.os, resolved), dir: true}, nil
	}
	return nil, os.ErrNotExist
}

func (f *memFS) ReadDir(name string) ([]fs.DirEntry, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	resolved := pClean(f.os, f.resolveLocked(name))
	dirKey := pathKey(f.os, resolved)
	if !f.dirs[dirKey] {
		return nil, os.ErrNotExist
	}
	sep := pSep(f.os)
	prefix := dirKey
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	seen := make(map[string]fs.DirEntry)
	recordChild := func(fullKey string, isDir bool) {
		if !strings.HasPrefix(fullKey, prefix) {
			return
		}
		rest := strings.TrimPrefix(fullKey, prefix)
		if rest == "" {
			return
		}
		child, more, hasSep := strings.Cut(rest, sep)
		if child == "" {
			return
		}
		if hasSep && more != "" {
			seen[child] = memDirEntry{name: child, dir: true}
			return
		}
		if _, exists := seen[child]; !exists || isDir {
			seen[child] = memDirEntry{name: child, dir: isDir}
		}
	}
	for k := range f.dirs {
		recordChild(k, true)
	}
	for k := range f.files {
		recordChild(k, false)
	}
	for k := range f.symlinks {
		recordChild(k, false)
	}
	out := make([]fs.DirEntry, 0, len(seen))
	for _, de := range seen {
		out = append(out, de)
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})
	return out, nil
}

func (f *memFS) ReadFile(name string) ([]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	resolved := f.resolveLocked(name)
	if mf, ok := f.files[pathKey(f.os, resolved)]; ok {
		return slices.Clone(mf.data), nil
	}
	return nil, os.ErrNotExist
}

func (f *memFS) EvalSymlinks(path string) (string, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	resolved := f.resolveLocked(path)
	k := pathKey(f.os, resolved)
	if _, ok := f.files[k]; ok {
		return resolved, nil
	}
	if f.dirs[k] {
		return resolved, nil
	}
	return "", os.ErrNotExist
}

func (f *memFS) resolveLocked(p string) string {
	cur := pClean(f.os, p)
	for i := 0; i < 8; i++ {
		if target, ok := f.symlinks[pathKey(f.os, cur)]; ok {
			cur = target
			continue
		}
		break
	}
	return cur
}

type memFileInfo struct {
	name    string
	size    int64
	modTime time.Time
	dir     bool
}

func (m memFileInfo) Name() string { return m.name }
func (m memFileInfo) Size() int64  { return m.size }
func (m memFileInfo) Mode() fs.FileMode {
	if m.dir {
		return fs.ModeDir | 0o755
	}
	return 0o755
}
func (m memFileInfo) ModTime() time.Time { return m.modTime }
func (m memFileInfo) IsDir() bool        { return m.dir }
func (m memFileInfo) Sys() any           { return nil }

type memDirEntry struct {
	name string
	dir  bool
}

func (d memDirEntry) Name() string { return d.name }
func (d memDirEntry) IsDir() bool  { return d.dir }
func (d memDirEntry) Type() fs.FileMode {
	if d.dir {
		return fs.ModeDir
	}
	return 0
}
func (d memDirEntry) Info() (fs.FileInfo, error) { return memFileInfo{name: d.name, dir: d.dir}, nil }

type funcProber struct {
	fn func(ctx context.Context, javaPath string, args ...string) (string, error)
}

func (p funcProber) Probe(ctx context.Context, javaPath string, args ...string) (string, error) {
	return p.fn(ctx, javaPath, args...)
}

func TestProbeReleaseFastPathSkipsSubprocess(t *testing.T) {
	plat := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}
	fsys := newMemFS(platform.Windows)
	fsys.addFile(`C:\Program Files\Java\jdk-21\bin\java.exe`, "fake-binary")
	fsys.addFile(`C:\Program Files\Java\jdk-21\bin\javaw.exe`, "fake-binary")
	fsys.addFile(`C:\Program Files\Java\jdk-21\release`, "IMPLEMENTOR=\"Oracle\"\nJAVA_VERSION=\"21.0.8\"\nOS_ARCH=\"amd64\"\n")

	var calls atomic.Int32
	prober := funcProber{fn: func(context.Context, string, ...string) (string, error) {
		calls.Add(1)
		return "", errors.New("should not be called when release is complete")
	}}

	mgr, err := NewManager(Config{
		Platform: plat,
		FS:       fsys,
		Prober:   prober,
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := mgr.Probe(t.Context(), `C:\Program Files\Java\jdk-21\bin\java.exe`)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("prober called %d times, want 0", calls.Load())
	}
	if rt.Major != 21 || rt.Version != "21.0.8" || rt.Arch != platform.X86_64 || rt.Vendor != "Oracle" {
		t.Errorf("unexpected runtime: %+v", rt)
	}
	if rt.Javaw != `C:\Program Files\Java\jdk-21\bin\javaw.exe` {
		t.Errorf("Javaw = %q, want javaw.exe path", rt.Javaw)
	}

	// Passing javaw.exe directly should normalize to java.exe and keep Javaw.
	rt2, err := mgr.Probe(t.Context(), `C:\Program Files\Java\jdk-21\bin\javaw.exe`)
	if err != nil {
		t.Fatalf("Probe(javaw.exe): %v", err)
	}
	if rt2.Java != `C:\Program Files\Java\jdk-21\bin\java.exe` || rt2.Javaw != `C:\Program Files\Java\jdk-21\bin\javaw.exe` {
		t.Errorf("javaw normalization: %+v", rt2)
	}
}

func TestProbeTimeoutNonJavaAnd32Bit(t *testing.T) {
	plat := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}
	fsys := newMemFS(platform.Windows)
	fsys.addFile(`C:\slow\bin\java.exe`, "slow")
	fsys.addFile(`C:\notjava\bin\java.exe`, "notjava")
	fsys.addFile(`C:\exit1\bin\java.exe`, "exit1")
	fsys.addFile(`C:\jre32\bin\java.exe`, "jre32")

	prober := funcProber{fn: func(ctx context.Context, javaPath string, _ ...string) (string, error) {
		switch javaPath {
		case `C:\slow\bin\java.exe`:
			<-ctx.Done()
			return "", ctx.Err()
		case `C:\notjava\bin\java.exe`:
			return "hello from python 3.14", nil
		case `C:\exit1\bin\java.exe`:
			return "", errors.New("exit status 1")
		case `C:\jre32\bin\java.exe`:
			return "    java.version = 1.8.0_412\n    os.arch = x86\n    sun.arch.data.model = 32\n", nil
		default:
			return "", errors.New("unexpected path")
		}
	}}

	mgr, err := NewManager(Config{
		Platform:     plat,
		FS:           fsys,
		Prober:       prober,
		ProbeTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := mgr.Probe(t.Context(), `C:\slow\bin\java.exe`); !errors.Is(err, ErrProbeTimeout) {
		t.Errorf("slow probe err = %v, want ErrProbeTimeout", err)
	}
	if _, err := mgr.Probe(t.Context(), `C:\notjava\bin\java.exe`); !errors.Is(err, ErrNotJava) {
		t.Errorf("non-Java probe err = %v, want ErrNotJava", err)
	}
	if _, err := mgr.Probe(t.Context(), `C:\exit1\bin\java.exe`); !errors.Is(err, ErrNotJava) {
		t.Errorf("failing probe err = %v, want ErrNotJava", err)
	}

	rt32, err := mgr.Probe(t.Context(), `C:\jre32\bin\java.exe`)
	if err != nil {
		t.Fatalf("32-bit probe: %v", err)
	}
	if rt32.Major != 8 || rt32.Arch != platform.X86 {
		t.Errorf("32-bit runtime = %+v, want Major=8 Arch=x86", rt32)
	}
}

func TestProbeCachePersistenceAndRace(t *testing.T) {
	plat := platform.Platform{OS: platform.Linux, Arch: platform.X86_64}
	fsys := newMemFS(platform.Linux)
	javaBin := "/opt/jdk-17/bin/java"
	t1 := time.Unix(1700000000, 0)
	fsys.addFileWithTime(javaBin, "bin-v1", t1)

	var calls atomic.Int32
	prober := funcProber{fn: func(context.Context, string, ...string) (string, error) {
		calls.Add(1)
		return "    java.version = 17.0.12\n    java.vendor = Temurin\n    os.arch = amd64\n", nil
	}}

	cacheDir := filepath.Join(t.TempDir(), "cache")
	mgr, err := NewManager(Config{
		Platform: plat,
		CacheDir: cacheDir,
		FS:       fsys,
		Prober:   prober,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Concurrent probes should be race-free and populate cache.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rt, err := mgr.Probe(t.Context(), javaBin)
			if err != nil || rt.Major != 17 {
				t.Errorf("concurrent Probe: %+v, %v", rt, err)
			}
		}()
	}
	wg.Wait()

	before := calls.Load()
	if _, err := mgr.Probe(t.Context(), javaBin); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before {
		t.Errorf("cached probe invoked subprocess again (%d -> %d)", before, calls.Load())
	}

	// A new Manager pointing at the same CacheDir reuses the disk cache without probing.
	mgr2, err := NewManager(Config{
		Platform: plat,
		CacheDir: cacheDir,
		FS:       fsys,
		Prober: funcProber{fn: func(context.Context, string, ...string) (string, error) {
			t.Error("second manager should have used persisted probe cache")
			return "", errors.New("unexpected probe")
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt2, err := mgr2.Probe(t.Context(), javaBin)
	if err != nil || rt2.Version != "17.0.12" || rt2.Arch != platform.X86_64 {
		t.Fatalf("persisted cache probe = %+v, %v", rt2, err)
	}

	// Changing mtime invalidates the cache and triggers a fresh probe.
	fsys.addFileWithTime(javaBin, "bin-v1", t1.Add(time.Minute))
	if _, err := mgr.Probe(t.Context(), javaBin); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before+1 {
		t.Errorf("mtime change should invalidate cache: calls=%d, want %d", calls.Load(), before+1)
	}
}
