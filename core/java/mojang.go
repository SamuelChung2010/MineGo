package java

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

const (
	// DefaultMojangManifestURL is Mojang's official Java runtime index URL.
	DefaultMojangManifestURL = "https://launchermeta.mojang.com/v1/products/java-runtime/2ec0cc96c44e5a76b9c8b7c39df7210883d12871/all.json"
	// DefaultMojangManifestTTL is how long a cached runtime index stays fresh.
	DefaultMojangManifestTTL = time.Hour

	maxMojangManifestBytes = 16 << 20 // 16 MiB
)

// MojangPlatformKey maps a platform.Platform to the platform key used in
// Mojang's java-runtime all.json index. Unsupported platforms (such as Linux
// ARM64) return ("", false).
func MojangPlatformKey(p platform.Platform) (string, bool) {
	switch p.OS {
	case platform.Windows:
		switch p.Arch {
		case platform.X86_64:
			return "windows-x64", true
		case platform.X86:
			return "windows-x86", true
		case platform.ARM64:
			return "windows-arm64", true
		}
	case platform.MacOS:
		switch p.Arch {
		case platform.X86_64:
			return "mac-os", true
		case platform.ARM64:
			return "mac-os-arm64", true
		}
	case platform.Linux:
		switch p.Arch {
		case platform.X86_64:
			return "linux", true
		case platform.X86:
			return "linux-i386", true
		}
	}
	return "", false
}

// MojangConfig configures a MojangProvider.
type MojangConfig struct {
	// HTTP is the injected HTTP client used to fetch Mojang's runtime index
	// and component manifests. Core never falls back to http.DefaultClient.
	HTTP *http.Client
	// Downloads is the download engine used to fetch runtime files with SHA-1
	// verification.
	Downloads download.Engine
	// Mirror rewrites official URLs into ordered candidates. Nil defaults to
	// netx.Official.
	Mirror netx.Mirror
	// ManifestURL overrides DefaultMojangManifestURL.
	ManifestURL string
	// CacheDir optionally caches all.json and verified component manifests.
	// Created lazily on first write.
	CacheDir string
	// ManifestTTL overrides DefaultMojangManifestTTL. Zero uses the default;
	// negative disables TTL caching.
	ManifestTTL time.Duration
	// Now returns the current time for cache TTL checks. Nil uses time.Now.
	Now func() time.Time
}

type mojangAllManifest map[string]map[string][]mojangRuntimeEntry

type mojangRuntimeEntry struct {
	Manifest struct {
		SHA1 string `json:"sha1"`
		Size int64  `json:"size"`
		URL  string `json:"url"`
	} `json:"manifest"`
	Version struct {
		Name     string `json:"name"`
		Released string `json:"released"`
	} `json:"version"`
}

type mojangFileManifest struct {
	Files map[string]mojangFileEntry `json:"files"`
}

type mojangFileEntry struct {
	Type       string `json:"type"`
	Executable bool   `json:"executable"`
	Target     string `json:"target"`
	Downloads  struct {
		Raw *struct {
			SHA1 string `json:"sha1"`
			Size int64  `json:"size"`
			URL  string `json:"url"`
		} `json:"raw"`
	} `json:"downloads"`
}

// MojangProvider installs official Java runtimes from Mojang's runtime index.
type MojangProvider struct {
	http        *http.Client
	downloads   download.Engine
	mirror      netx.Mirror
	manifestURL string
	cacheDir    string
	manifestTTL time.Duration
	now         func() time.Time

	mu      sync.Mutex
	index   mojangAllManifest
	indexAt time.Time
}

var _ Provider = (*MojangProvider)(nil)

// NewMojangProvider constructs a MojangProvider from cfg without creating
// directories or making network calls.
func NewMojangProvider(cfg MojangConfig) (*MojangProvider, error) {
	cacheDir := cfg.CacheDir
	if cacheDir != "" {
		abs, err := filepath.Abs(cacheDir)
		if err != nil {
			return nil, fmt.Errorf("java: resolve cache dir: %w", err)
		}
		cacheDir = abs
	}
	mirror := cfg.Mirror
	if mirror == nil {
		mirror = netx.Official
	}
	manifestURL := cfg.ManifestURL
	if manifestURL == "" {
		manifestURL = DefaultMojangManifestURL
	}
	ttl := cfg.ManifestTTL
	if ttl == 0 {
		ttl = DefaultMojangManifestTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &MojangProvider{
		http:        cfg.HTTP,
		downloads:   cfg.Downloads,
		mirror:      mirror,
		manifestURL: manifestURL,
		cacheDir:    cacheDir,
		manifestTTL: ttl,
		now:         nowFn,
	}, nil
}

// Name returns "mojang".
func (*MojangProvider) Name() string { return "mojang" }

// Supports reports whether Mojang publishes a runtime for req's platform and
// component/major version, before downloading any runtime files (audit T22).
func (p *MojangProvider) Supports(ctx context.Context, req Requirement) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if _, ok := MojangPlatformKey(req.Platform); !ok {
		return false, nil
	}
	index, err := p.fetchIndex(ctx)
	if err != nil {
		return false, err
	}
	_, _, ok := resolveMojangEntry(index, req)
	return ok, nil
}

// Install downloads and verifies the Mojang runtime for req under dir using
// the configured download.Engine, creating directories, setting executable
// bits, and creating symbolic links.
func (p *MojangProvider) Install(ctx context.Context, req Requirement, dir string, h task.Handle) (Runtime, error) {
	if err := ctx.Err(); err != nil {
		return Runtime{}, err
	}
	if p.downloads == nil {
		return Runtime{}, fmt.Errorf("java: mojang install: %w", ErrNoDownloadEngine)
	}
	if strings.TrimSpace(dir) == "" {
		return Runtime{}, fmt.Errorf("java: mojang install: empty target dir: %w", ErrInvalidPath)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return Runtime{}, fmt.Errorf("java: mojang install dir: %w", err)
	}
	if h == nil {
		h = task.Nop(ctx)
	}

	index, err := p.fetchIndex(ctx)
	if err != nil {
		return Runtime{}, err
	}
	entry, compName, ok := resolveMojangEntry(index, req)
	if !ok {
		return Runtime{}, fmt.Errorf("java: mojang has no runtime for %s (major=%d component=%q): %w",
			req.Platform, req.Major, req.Component, ErrUnsupportedRuntime)
	}

	manifest, err := p.fetchComponentManifest(ctx, entry, compName)
	if err != nil {
		return Runtime{}, err
	}

	// Validate every path and symlink target before touching disk.
	type filePlan struct {
		rel  string
		dst  string
		spec mojangFileEntry
	}
	keys := make([]string, 0, len(manifest.Files))
	for k := range manifest.Files {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var dirs []string
	var files []download.File
	var links []filePlan

	linkSet := make(map[string]bool)
	for _, rel := range keys {
		if manifest.Files[rel].Type == "link" {
			linkSet[path.Clean(rel)] = true
		}
	}

	for _, rel := range keys {
		spec := manifest.Files[rel]
		if rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
			return Runtime{}, fmt.Errorf("java: manifest entry %q: %w", rel, ErrInvalidPath)
		}
		cleanRel := path.Clean(rel)
		for parent := path.Dir(cleanRel); parent != "." && parent != "/"; parent = path.Dir(parent) {
			if linkSet[parent] {
				return Runtime{}, fmt.Errorf("java: manifest entry %q traverses link %q: %w", rel, parent, ErrInvalidPath)
			}
		}
		dst, err := fsutil.Within(absDir, filepath.FromSlash(rel))
		if err != nil {
			return Runtime{}, fmt.Errorf("java: manifest entry %q escapes %s: %w", rel, absDir, ErrInvalidPath)
		}
		switch spec.Type {
		case "directory":
			dirs = append(dirs, dst)
		case "file":
			if spec.Downloads.Raw == nil || spec.Downloads.Raw.URL == "" {
				return Runtime{}, fmt.Errorf("java: manifest file %q has no raw download", rel)
			}
			files = append(files, download.File{
				Path:       dst,
				URLs:       p.candidates(spec.Downloads.Raw.URL),
				Size:       spec.Downloads.Raw.Size,
				Hash:       download.Hash{SHA1: strings.ToLower(strings.TrimSpace(spec.Downloads.Raw.SHA1))},
				Required:   true,
				Executable: spec.Executable,
			})
		case "link":
			if spec.Target == "" {
				return Runtime{}, fmt.Errorf("java: manifest link %q has empty target: %w", rel, ErrInvalidPath)
			}
			if strings.HasPrefix(spec.Target, "/") || strings.HasPrefix(spec.Target, `\`) || filepath.IsAbs(spec.Target) {
				return Runtime{}, fmt.Errorf("java: manifest link %q has absolute target %q: %w", rel, spec.Target, ErrInvalidPath)
			}
			resolvedTarget := filepath.Join(filepath.Dir(dst), filepath.FromSlash(spec.Target))
			if _, err := fsutil.Within(absDir, resolvedTarget); err != nil {
				return Runtime{}, fmt.Errorf("java: manifest link %q target %q escapes %s: %w", rel, spec.Target, absDir, ErrInvalidPath)
			}
			links = append(links, filePlan{rel: rel, dst: dst, spec: spec})
		}
	}

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return Runtime{}, fmt.Errorf("java: create runtime dir %s: %w", absDir, err)
	}
	incompletePath := filepath.Join(absDir, ".incomplete")
	if err := os.WriteFile(incompletePath, []byte(compName+"\n"), 0o644); err != nil {
		return Runtime{}, fmt.Errorf("java: write incomplete marker: %w", err)
	}

	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return Runtime{}, fmt.Errorf("java: create dir %s: %w", d, err)
		}
	}

	h.SetStage("java-runtime")
	if len(files) > 0 {
		if _, err := p.downloads.Fetch(ctx, files, h); err != nil {
			return Runtime{}, fmt.Errorf("java: download mojang runtime %s: %w", compName, err)
		}
	}

	evalRoot := absDir
	if resolvedRoot, err := filepath.EvalSymlinks(absDir); err == nil && resolvedRoot != "" {
		evalRoot = resolvedRoot
	}

	for _, l := range links {
		if err := os.MkdirAll(filepath.Dir(l.dst), 0o755); err != nil {
			return Runtime{}, fmt.Errorf("java: create link parent %s: %w", l.dst, err)
		}
		_ = os.Remove(l.dst)
		target := filepath.FromSlash(l.spec.Target)
		if err := os.Symlink(target, l.dst); err != nil {
			// On Windows without Developer Mode, symlink creation may fail
			// with privilege errors. Fall back to copying the verified target
			// file if it exists inside absDir.
			if req.Platform.OS == platform.Windows {
				resolved := filepath.Join(filepath.Dir(l.dst), target)
				if copyErr := copyFile(resolved, l.dst); copyErr == nil {
					continue
				}
			}
			return Runtime{}, fmt.Errorf("java: create symlink %s -> %s: %w", l.dst, target, err)
		}
		if resolved, err := filepath.EvalSymlinks(l.dst); err == nil {
			if _, err := fsutil.Within(evalRoot, resolved); err != nil {
				_ = os.Remove(l.dst)
				return Runtime{}, fmt.Errorf("java: symlink %q resolves outside %s: %w", l.rel, absDir, ErrInvalidPath)
			}
		}
	}

	rt, err := buildInstalledMojangRuntime(absDir, req, entry)
	if err != nil {
		return Runtime{}, err
	}

	if err := os.Remove(incompletePath); err != nil && !os.IsNotExist(err) {
		return Runtime{}, fmt.Errorf("java: remove incomplete marker: %w", err)
	}
	return rt, nil
}

func buildInstalledMojangRuntime(dir string, req Requirement, entry mojangRuntimeEntry) (Runtime, error) {
	exeName := "java" + req.Platform.ExecutableSuffix()
	candidates := []string{
		filepath.Join(dir, "bin", exeName),
		filepath.Join(dir, "jre.bundle", "Contents", "Home", "bin", exeName),
		filepath.Join(dir, "Contents", "Home", "bin", exeName),
	}
	var javaExe string
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			javaExe = c
			break
		}
	}
	if javaExe == "" {
		return Runtime{}, fmt.Errorf("java: installed Mojang runtime in %s lacks %s", dir, exeName)
	}

	home := filepath.Dir(filepath.Dir(javaExe))
	var version, vendor string
	var major int
	var arch platform.Arch

	if data, err := os.ReadFile(filepath.Join(home, "release")); err == nil {
		version, major, arch, vendor = parseRelease(data)
	}
	if version == "" {
		version = entry.Version.Name
	}
	if major <= 0 {
		major = ParseMajor(entry.Version.Name)
	}
	if major <= 0 {
		if req.Major > 0 {
			major = req.Major
		} else {
			major = DefaultMajor
		}
	}
	if arch == "" {
		arch = req.Platform.Arch
	}
	if vendor == "" {
		vendor = "Mojang"
	}

	var javaw string
	if req.Platform.OS == platform.Windows {
		cand := filepath.Join(filepath.Dir(javaExe), "javaw.exe")
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			javaw = cand
		}
	}

	return Runtime{
		Home:    home,
		Java:    javaExe,
		Javaw:   javaw,
		Major:   major,
		Version: version,
		Arch:    arch,
		Vendor:  vendor,
		Source:  "mojang",
	}, nil
}

func defaultComponentsForMajor(major int) []string {
	switch major {
	case 8:
		return []string{"jre-legacy"}
	case 16:
		return []string{"java-runtime-alpha"}
	case 17:
		return []string{"java-runtime-gamma", "java-runtime-beta"}
	case 21:
		return []string{"java-runtime-delta"}
	case 25:
		return []string{"java-runtime-epsilon"}
	default:
		return nil
	}
}

func resolveMojangEntry(index mojangAllManifest, req Requirement) (mojangRuntimeEntry, string, bool) {
	platKey, ok := MojangPlatformKey(req.Platform)
	if !ok {
		return mojangRuntimeEntry{}, "", false
	}
	comps, ok := index[platKey]
	if !ok || len(comps) == 0 {
		return mojangRuntimeEntry{}, "", false
	}

	// Exact component requested.
	if req.Component != "" {
		entries := comps[req.Component]
		if len(entries) > 0 && entries[0].Manifest.URL != "" {
			return entries[0], req.Component, true
		}
		return mojangRuntimeEntry{}, "", false
	}

	major := req.Major
	if major <= 0 {
		major = DefaultMajor
	}

	// Preferred known components for major version.
	for _, comp := range defaultComponentsForMajor(major) {
		entries := comps[comp]
		if len(entries) > 0 && entries[0].Manifest.URL != "" {
			return entries[0], comp, true
		}
	}

	// Fallback: scan available components (excluding minecraft-java-exe) for a
	// version whose major matches.
	names := make([]string, 0, len(comps))
	for name := range comps {
		if name == "minecraft-java-exe" {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		entries := comps[name]
		if len(entries) == 0 || entries[0].Manifest.URL == "" {
			continue
		}
		if ParseMajor(entries[0].Version.Name) == major {
			return entries[0], name, true
		}
	}
	return mojangRuntimeEntry{}, "", false
}

func (p *MojangProvider) fetchIndex(ctx context.Context) (mojangAllManifest, error) {
	now := p.now()
	if p.manifestTTL > 0 {
		p.mu.Lock()
		if p.index != nil && now.Sub(p.indexAt) < p.manifestTTL {
			idx := p.index
			p.mu.Unlock()
			return idx, nil
		}
		p.mu.Unlock()

		if p.cacheDir != "" {
			if idx, modTime, ok := p.readCachedIndex(now); ok {
				p.mu.Lock()
				p.index = idx
				p.indexAt = modTime
				p.mu.Unlock()
				return idx, nil
			}
		}
	}

	if p.http == nil {
		return nil, fmt.Errorf("java: fetch Mojang runtime index: %w", ErrNoHTTPClient)
	}

	var lastErr error
	for _, u := range p.candidates(p.manifestURL) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := p.get(ctx, u)
		if err != nil {
			lastErr = err
			continue
		}
		var idx mojangAllManifest
		if err := json.Unmarshal(body, &idx); err != nil {
			lastErr = fmt.Errorf("java: parse Mojang runtime index from %s: %w", u, err)
			continue
		}
		if p.cacheDir != "" {
			_ = p.writeCachedFile("mojang-runtime-all.json", body)
		}
		p.mu.Lock()
		p.index = idx
		p.indexAt = p.now()
		p.mu.Unlock()
		return idx, nil
	}
	return nil, fmt.Errorf("java: fetch Mojang runtime index: %w", lastErr)
}

func (p *MojangProvider) fetchComponentManifest(ctx context.Context, entry mojangRuntimeEntry, compName string) (*mojangFileManifest, error) {
	wantSHA1 := strings.ToLower(strings.TrimSpace(entry.Manifest.SHA1))
	cacheRel := ""
	if p.cacheDir != "" && wantSHA1 != "" {
		cacheRel = filepath.Join("mojang-manifests", wantSHA1+".json")
		if full, err := fsutil.Within(p.cacheDir, cacheRel); err == nil {
			if data, err := os.ReadFile(full); err == nil {
				if sha1Hex(data) == wantSHA1 && (entry.Manifest.Size <= 0 || int64(len(data)) == entry.Manifest.Size) {
					var m mojangFileManifest
					if err := json.Unmarshal(data, &m); err == nil {
						return &m, nil
					}
				}
			}
		}
	}

	if p.http == nil {
		return nil, fmt.Errorf("java: fetch Mojang component manifest %s: %w", compName, ErrNoHTTPClient)
	}

	var lastErr error
	for _, u := range p.candidates(entry.Manifest.URL) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := p.get(ctx, u)
		if err != nil {
			lastErr = err
			continue
		}
		if entry.Manifest.Size > 0 && int64(len(body)) != entry.Manifest.Size {
			lastErr = fmt.Errorf("java: manifest %s size %d, want %d", u, len(body), entry.Manifest.Size)
			continue
		}
		if wantSHA1 != "" {
			if got := sha1Hex(body); got != wantSHA1 {
				lastErr = &ChecksumError{URL: u, Expected: wantSHA1, Actual: got}
				continue
			}
		}
		var m mojangFileManifest
		if err := json.Unmarshal(body, &m); err != nil {
			lastErr = fmt.Errorf("java: parse Mojang component manifest %s: %w", u, err)
			continue
		}
		if cacheRel != "" {
			_ = p.writeCachedFile(cacheRel, body)
		}
		return &m, nil
	}
	return nil, fmt.Errorf("java: fetch Mojang component manifest %s: %w", compName, lastErr)
}

func (p *MojangProvider) readCachedIndex(now time.Time) (mojangAllManifest, time.Time, bool) {
	full, err := fsutil.Within(p.cacheDir, "mojang-runtime-all.json")
	if err != nil {
		return nil, time.Time{}, false
	}
	info, err := os.Stat(full)
	if err != nil || now.Sub(info.ModTime()) >= p.manifestTTL {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, time.Time{}, false
	}
	var idx mojangAllManifest
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, time.Time{}, false
	}
	return idx, info.ModTime(), true
}

func (p *MojangProvider) writeCachedFile(rel string, data []byte) error {
	full, err := fsutil.Within(p.cacheDir, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(full, data, 0o644)
}

func (p *MojangProvider) candidates(official string) []string {
	cands := p.mirror.Candidates(official)
	if len(cands) == 0 {
		return []string{official}
	}
	return cands
}

func (p *MojangProvider) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("java: request %s: %w", rawURL, err)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{URL: rawURL, StatusCode: resp.StatusCode, Status: resp.Status}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMojangManifestBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxMojangManifestBytes {
		return nil, fmt.Errorf("java: response from %s exceeds %d bytes", rawURL, maxMojangManifestBytes)
	}
	return data, nil
}

func sha1Hex(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("cannot copy directory as file")
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(dst, data, info.Mode().Perm())
}
