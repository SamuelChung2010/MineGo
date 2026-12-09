package meta

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/netx"
)

const (
	// DefaultManifestURL is Mojang's official v2 version manifest endpoint.
	DefaultManifestURL = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
	// DefaultManifestTTL is how long a cached version manifest stays fresh.
	DefaultManifestTTL = time.Hour

	maxMetadataBytes = 32 << 20 // 32 MiB cap for remote metadata responses
)

// RepoConfig configures a FileRepository.
type RepoConfig struct {
	// Root is the game root directory holding versions/, libraries/ and
	// assets/. Relative paths are normalized with filepath.Abs. May be empty
	// when only remote metadata is needed.
	Root string
	// CacheDir is where FileRepository caches the version manifest and
	// verified remote version JSON files. Relative paths are normalized with
	// filepath.Abs. May be empty to disable disk caching.
	CacheDir string
	// HTTP is the client used for all remote requests. Required when fetching
	// remote metadata; Core never falls back to http.DefaultClient.
	HTTP *http.Client
	// Mirror rewrites official URLs into ordered candidates. Nil defaults to
	// netx.Official.
	Mirror netx.Mirror
	// ManifestURL overrides DefaultManifestURL.
	ManifestURL string
	// ManifestTTL overrides DefaultManifestTTL. Zero uses DefaultManifestTTL;
	// a negative duration disables TTL caching so every call fetches fresh data.
	ManifestTTL time.Duration
	// Now returns the current time for cache freshness checks. Nil uses
	// time.Now.
	Now func() time.Time
}

// FileRepository implements Repository backed by a local game root, an
// optional cache directory, an injected HTTP client and a Mirror.
type FileRepository struct {
	root        string
	cacheDir    string
	http        *http.Client
	mirror      netx.Mirror
	manifestURL string
	manifestTTL time.Duration
	now         func() time.Time

	mu         sync.Mutex
	manifest   *VersionManifest
	manifestAt time.Time
}

var _ Repository = (*FileRepository)(nil)

// NewRepository constructs a FileRepository from cfg.
func NewRepository(cfg RepoConfig) (*FileRepository, error) {
	root := cfg.Root
	if root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("meta: resolve root path: %w", err)
		}
		root = abs
	}

	cacheDir := cfg.CacheDir
	if cacheDir != "" {
		abs, err := filepath.Abs(cacheDir)
		if err != nil {
			return nil, fmt.Errorf("meta: resolve cache path: %w", err)
		}
		cacheDir = abs
	}

	mirror := cfg.Mirror
	if mirror == nil {
		mirror = netx.Official
	}

	manifestURL := cfg.ManifestURL
	if manifestURL == "" {
		manifestURL = DefaultManifestURL
	}

	ttl := cfg.ManifestTTL
	if ttl == 0 {
		ttl = DefaultManifestTTL
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &FileRepository{
		root:        root,
		cacheDir:    cacheDir,
		http:        cfg.HTTP,
		mirror:      mirror,
		manifestURL: manifestURL,
		manifestTTL: ttl,
		now:         nowFn,
	}, nil
}

// Manifest returns Mojang's version manifest, using the in-memory and disk
// cache while fresh, and fetching through the injected HTTP client and Mirror
// otherwise.
func (r *FileRepository) Manifest(ctx context.Context) (*VersionManifest, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	now := r.now()

	if r.manifestTTL > 0 {
		r.mu.Lock()
		if r.manifest != nil && now.Sub(r.manifestAt) < r.manifestTTL {
			out := cloneManifest(r.manifest)
			r.mu.Unlock()
			return out, nil
		}
		r.mu.Unlock()

		if r.cacheDir != "" {
			if cached, cachedAt, ok := r.readCachedManifest(now); ok {
				r.mu.Lock()
				r.manifest = cloneManifest(cached)
				r.manifestAt = cachedAt
				r.mu.Unlock()
				return cached, nil
			}
		}
	}

	if r.http == nil {
		return nil, fmt.Errorf("meta: fetch version manifest: %w", ErrNoHTTPClient)
	}

	candidates := r.candidates(r.manifestURL)
	var lastErr error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := r.get(ctx, candidate)
		if err != nil {
			lastErr = err
			continue
		}
		var m VersionManifest
		if err := json.Unmarshal(body, &m); err != nil {
			lastErr = fmt.Errorf("meta: parse version manifest from %s: %w", candidate, err)
			continue
		}

		if r.cacheDir != "" {
			_ = r.writeCachedFile(filepath.Join("meta", "version_manifest_v2.json"), body)
		}

		r.mu.Lock()
		r.manifest = cloneManifest(&m)
		r.manifestAt = r.now()
		out := cloneManifest(r.manifest)
		r.mu.Unlock()
		return out, nil
	}

	return nil, fmt.Errorf("meta: fetch version manifest: %w", lastErr)
}

// Installed scans <Root>/versions/ and returns every version with a readable
// version JSON. Versions that have an ".incomplete" marker are included with
// Complete=false (audit T15).
func (r *FileRepository) Installed(ctx context.Context) ([]InstalledVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.root == "" {
		return nil, nil
	}

	versionsDir := filepath.Join(r.root, "versions")
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("meta: read versions directory: %w", err)
	}

	var list []InstalledVersion
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		verDir, err := fsutil.Within(versionsDir, entry.Name())
		if err != nil {
			continue
		}
		jsonPath, err := fsutil.Within(verDir, entry.Name()+".json")
		if err != nil {
			continue
		}
		data, err := os.ReadFile(jsonPath)
		if err != nil {
			// A directory without a readable version JSON is not a version.
			continue
		}
		var header struct {
			Type         string `json:"type"`
			InheritsFrom string `json:"inheritsFrom"`
		}
		if err := json.Unmarshal(data, &header); err != nil {
			continue
		}

		complete := true
		incompletePath := filepath.Join(verDir, ".incomplete")
		if _, err := os.Stat(incompletePath); err == nil {
			complete = false
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("meta: check incomplete marker for %s: %w", entry.Name(), err)
		}

		list = append(list, InstalledVersion{
			ID:           entry.Name(),
			Type:         header.Type,
			InheritsFrom: header.InheritsFrom,
			Complete:     complete,
		})
	}
	return list, nil
}

// Resolve loads version id and recursively merges every inheritsFrom ancestor
// into it. Missing versions or parents are fetched from the manifest through
// the injected HTTP client and Mirror and verified against the manifest SHA-1.
func (r *FileRepository) Resolve(ctx context.Context, id string) (*ClientJSON, error) {
	if err := validateVersionID(id); err != nil {
		return nil, err
	}
	return ResolveInheritance(ctx, id, r.loadRawVersion)
}

func (r *FileRepository) loadRawVersion(ctx context.Context, id string) (map[string]any, error) {
	if err := validateVersionID(id); err != nil {
		return nil, err
	}

	if r.root != "" {
		versionsDir := filepath.Join(r.root, "versions")
		localPath, err := fsutil.Within(versionsDir, filepath.Join(id, id+".json"))
		if err != nil {
			return nil, fmt.Errorf("meta: version path %q: %w", id, ErrInvalidPath)
		}
		data, err := os.ReadFile(localPath)
		if err == nil {
			var raw map[string]any
			if err := json.Unmarshal(data, &raw); err != nil {
				return nil, fmt.Errorf("meta: parse %s: %w", localPath, err)
			}
			return raw, nil
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("meta: read %s: %w", localPath, err)
		}
	}

	manifest, err := r.Manifest(ctx)
	if err != nil {
		return nil, err
	}

	var entry *ManifestVersion
	for i := range manifest.Versions {
		if manifest.Versions[i].ID == id {
			entry = &manifest.Versions[i]
			break
		}
	}
	if entry == nil {
		return nil, fmt.Errorf("meta: resolve %q: %w", id, ErrVersionNotFound)
	}

	expectedSHA1 := strings.ToLower(strings.TrimSpace(entry.SHA1))

	if r.cacheDir != "" {
		rel := filepath.Join("meta", "versions", id+".json")
		if cachePath, err := fsutil.Within(r.cacheDir, rel); err == nil {
			if data, err := os.ReadFile(cachePath); err == nil {
				if expectedSHA1 == "" || sha1Hex(data) == expectedSHA1 {
					var raw map[string]any
					if err := json.Unmarshal(data, &raw); err == nil {
						return raw, nil
					}
				}
			}
		}
	}

	if r.http == nil {
		return nil, fmt.Errorf("meta: fetch version %q: %w", id, ErrNoHTTPClient)
	}

	candidates := r.candidates(entry.URL)
	var lastErr error
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, err := r.get(ctx, candidate)
		if err != nil {
			lastErr = err
			continue
		}
		if expectedSHA1 != "" {
			actual := sha1Hex(body)
			if actual != expectedSHA1 {
				lastErr = &ChecksumError{
					VersionID: id,
					URL:       candidate,
					Expected:  expectedSHA1,
					Actual:    actual,
				}
				continue
			}
		}
		var raw map[string]any
		if err := json.Unmarshal(body, &raw); err != nil {
			lastErr = fmt.Errorf("meta: parse version %q from %s: %w", id, candidate, err)
			continue
		}
		if r.cacheDir != "" {
			_ = r.writeCachedFile(filepath.Join("meta", "versions", id+".json"), body)
		}
		return raw, nil
	}

	return nil, fmt.Errorf("meta: fetch version %q: %w", id, lastErr)
}

func (r *FileRepository) readCachedManifest(now time.Time) (*VersionManifest, time.Time, bool) {
	path, err := fsutil.Within(r.cacheDir, filepath.Join("meta", "version_manifest_v2.json"))
	if err != nil {
		return nil, time.Time{}, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	if now.Sub(info.ModTime()) >= r.manifestTTL {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	var m VersionManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, time.Time{}, false
	}
	return &m, info.ModTime(), true
}

func (r *FileRepository) writeCachedFile(rel string, data []byte) error {
	target, err := fsutil.Within(r.cacheDir, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(target, data, 0o644)
}

func (r *FileRepository) candidates(official string) []string {
	cands := r.mirror.Candidates(official)
	if len(cands) == 0 {
		return []string{official}
	}
	return cands
}

func (r *FileRepository) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("meta: request %s: %w", rawURL, err)
	}
	resp, err := r.http.Do(req)
	if err != nil {
		return nil, &NetworkError{URL: rawURL, Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{
			URL:        rawURL,
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
		}
	}

	limited := io.LimitReader(resp.Body, maxMetadataBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, &NetworkError{URL: rawURL, Err: err}
	}
	if int64(len(data)) > maxMetadataBytes {
		return nil, fmt.Errorf("meta: response from %s exceeds %d bytes", rawURL, maxMetadataBytes)
	}
	return data, nil
}

func validateVersionID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00") {
		return fmt.Errorf("meta: invalid version id %q: %w", id, ErrInvalidPath)
	}
	return nil
}

func sha1Hex(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

func cloneManifest(m *VersionManifest) *VersionManifest {
	if m == nil {
		return nil
	}
	cp := *m
	cp.Versions = slices.Clone(m.Versions)
	return &cp
}
