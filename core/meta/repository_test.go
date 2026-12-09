package meta

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type sliceMirror struct {
	fn func(official string) []string
}

func (m sliceMirror) Candidates(official string) []string { return m.fn(official) }

func sha1Of(data []byte) string {
	s := sha1.Sum(data)
	return hex.EncodeToString(s[:])
}

func TestRepositoryManifestFetchMirrorAndCache(t *testing.T) {
	var primaryHits, fallbackHits atomic.Int32
	manifestBytes := []byte(`{
		"latest": {"release": "26.3", "snapshot": "26.3-rc1"},
		"versions": [
			{"id": "26.3", "type": "release", "url": "https://official.example/26.3.json", "sha1": "deadbeef"}
		]
	}`)

	// First mirror returns 500 on first call, corrupt JSON on second call; fallback succeeds.
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := primaryHits.Add(1)
		if n == 1 {
			http.Error(w, "mirror down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{not valid json`))
	}))
	defer primary.Close()

	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		_, _ = w.Write(manifestBytes)
	}))
	defer fallback.Close()

	now := time.Now()
	cacheDir := t.TempDir()

	repo, err := NewRepository(RepoConfig{
		CacheDir:    cacheDir,
		HTTP:        fallback.Client(),
		ManifestURL: "https://official.example/version_manifest_v2.json",
		ManifestTTL: time.Hour,
		Now:         func() time.Time { return now },
		Mirror: sliceMirror{fn: func(official string) []string {
			return []string{primary.URL + "/manifest.json", fallback.URL + "/manifest.json"}
		}},
	})
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	m1, err := repo.Manifest(context.Background())
	if err != nil {
		t.Fatalf("Manifest (cold): %v", err)
	}
	if m1.Latest.Release != "26.3" || len(m1.Versions) != 1 {
		t.Fatalf("unexpected manifest: %+v", m1)
	}
	if primaryHits.Load() != 1 || fallbackHits.Load() != 1 {
		t.Fatalf("hits primary=%d fallback=%d, want 1, 1", primaryHits.Load(), fallbackHits.Load())
	}

	// Mutating returned slice must not affect cached manifest.
	m1.Versions[0].ID = "mutated"

	// Second call within TTL hits in-memory cache (no HTTP calls).
	m2, err := repo.Manifest(context.Background())
	if err != nil {
		t.Fatalf("Manifest (mem cache): %v", err)
	}
	if m2.Versions[0].ID != "26.3" {
		t.Errorf("cached manifest was mutated: %q", m2.Versions[0].ID)
	}
	if fallbackHits.Load() != 1 {
		t.Errorf("expected memory cache hit, fallbackHits=%d", fallbackHits.Load())
	}

	// New repository pointing at same CacheDir hits disk cache without HTTP client.
	repoDisk, err := NewRepository(RepoConfig{
		CacheDir:    cacheDir,
		HTTP:        nil,
		ManifestTTL: time.Hour,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewRepository (disk): %v", err)
	}
	m3, err := repoDisk.Manifest(context.Background())
	if err != nil {
		t.Fatalf("Manifest (disk cache): %v", err)
	}
	if m3.Latest.Release != "26.3" {
		t.Errorf("disk cached manifest: %+v", m3)
	}

	// Advance clock past TTL -> refetches (primary returns corrupt JSON, falls back).
	now = now.Add(2 * time.Hour)
	m4, err := repo.Manifest(context.Background())
	if err != nil {
		t.Fatalf("Manifest (expired): %v", err)
	}
	if m4.Latest.Release != "26.3" {
		t.Errorf("refetched manifest: %+v", m4)
	}
	if primaryHits.Load() != 2 || fallbackHits.Load() != 2 {
		t.Errorf("after expiry hits primary=%d fallback=%d, want 2, 2", primaryHits.Load(), fallbackHits.Load())
	}
}

func TestRepositoryRequiresInjectedHTTPClient(t *testing.T) {
	repo, err := NewRepository(RepoConfig{
		CacheDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}
	_, err = repo.Manifest(context.Background())
	if !errors.Is(err, ErrNoHTTPClient) {
		t.Fatalf("err = %v, want ErrNoHTTPClient", err)
	}
	var coded interface{ ErrorCode() string }
	if !errors.As(err, &coded) || coded.ErrorCode() != "meta.no_http_client" {
		t.Errorf("ErrorCode = %v, want meta.no_http_client", coded)
	}
}

func TestRepositoryInstalledAndIncompleteMarker(t *testing.T) {
	root := t.TempDir()
	versionsDir := filepath.Join(root, "versions")

	// 1. Complete vanilla version.
	v1Dir := filepath.Join(versionsDir, "1.20.1")
	if err := os.MkdirAll(v1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1Dir, "1.20.1.json"), []byte(`{"id":"1.20.1","type":"release"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Incomplete loader version with .incomplete marker (T15).
	v2Dir := filepath.Join(versionsDir, "fabric-loader-0.20.1-1.20.1")
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2Dir, "fabric-loader-0.20.1-1.20.1.json"),
		[]byte(`{"id":"fabric-loader-0.20.1-1.20.1","type":"release","inheritsFrom":"1.20.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2Dir, ".incomplete"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. Non-version file and directory without JSON should be skipped.
	if err := os.WriteFile(filepath.Join(versionsDir, "stray.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(versionsDir, "empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	repo, err := NewRepository(RepoConfig{Root: root})
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	installed, err := repo.Installed(context.Background())
	if err != nil {
		t.Fatalf("Installed: %v", err)
	}
	if len(installed) != 2 {
		t.Fatalf("got %d installed versions, want 2: %+v", len(installed), installed)
	}

	byID := map[string]InstalledVersion{}
	for _, v := range installed {
		byID[v.ID] = v
	}

	v1 := byID["1.20.1"]
	if !v1.Complete || v1.Type != "release" || v1.InheritsFrom != "" {
		t.Errorf("1.20.1 = %+v, want Complete=true release", v1)
	}
	v2 := byID["fabric-loader-0.20.1-1.20.1"]
	if v2.Complete || v2.InheritsFrom != "1.20.1" {
		t.Errorf("fabric = %+v, want Complete=false InheritsFrom=1.20.1", v2)
	}

	// Missing versions/ directory returns empty slice without error.
	emptyRepo, err := NewRepository(RepoConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	none, err := emptyRepo.Installed(context.Background())
	if err != nil || len(none) != 0 {
		t.Errorf("empty root Installed = (%v, %v), want (nil, nil)", none, err)
	}
}

func TestRepositoryResolveFetchesMissingParentAndVerifiesSHA1(t *testing.T) {
	parentBytes := []byte(`{
		"id": "1.20.1",
		"type": "release",
		"mainClass": "net.minecraft.client.main.Main",
		"assets": "5",
		"libraries": [{"name": "com.mojang:patchy:2.2.10"}]
	}`)
	parentSHA1 := sha1Of(parentBytes)

	var serverURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			m := VersionManifest{}
			m.Latest.Release = "1.20.1"
			m.Versions = []ManifestVersion{
				{ID: "1.20.1", Type: "release", URL: serverURL + "/1.20.1.json", SHA1: parentSHA1},
				{ID: "bad-sha", Type: "release", URL: serverURL + "/bad-sha.json", SHA1: "0000000000000000000000000000000000000000"},
			}
			_ = json.NewEncoder(w).Encode(m)
		case "/1.20.1.json":
			_, _ = w.Write(parentBytes)
		case "/bad-sha.json":
			_, _ = w.Write([]byte(`{"id":"bad-sha","type":"release"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	serverURL = srv.URL

	root := t.TempDir()
	cacheDir := t.TempDir()

	// Write local child version that inherits missing parent "1.20.1".
	childDir := filepath.Join(root, "versions", "fabric-1.20.1")
	if err := os.MkdirAll(childDir, 0o755); err != nil {
		t.Fatal(err)
	}
	childJSON := `{"id":"fabric-1.20.1","inheritsFrom":"1.20.1","type":"release","mainClass":"net.fabricmc.loader.impl.launch.knot.KnotClient","libraries":[{"name":"net.fabricmc:fabric-loader:0.20.1"}]}`
	if err := os.WriteFile(filepath.Join(childDir, "fabric-1.20.1.json"), []byte(childJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	repo, err := NewRepository(RepoConfig{
		Root:        root,
		CacheDir:    cacheDir,
		HTTP:        srv.Client(),
		ManifestURL: serverURL + "/manifest.json",
	})
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	// 1. Resolve local child -> fetches & verifies missing parent 1.20.1.
	resolved, err := repo.Resolve(context.Background(), "fabric-1.20.1")
	if err != nil {
		t.Fatalf("Resolve(fabric-1.20.1): %v", err)
	}
	if resolved.MainClass != "net.fabricmc.loader.impl.launch.knot.KnotClient" || resolved.Assets != "5" {
		t.Errorf("merged fields: MainClass=%q Assets=%q", resolved.MainClass, resolved.Assets)
	}
	if len(resolved.Libraries) != 2 || resolved.Libraries[0].Name != "net.fabricmc:fabric-loader:0.20.1" || resolved.Libraries[1].Name != "com.mojang:patchy:2.2.10" {
		t.Errorf("merged libraries: %+v", resolved.Libraries)
	}

	// 2. SHA-1 mismatch must be rejected with ChecksumError (B13).
	_, err = repo.Resolve(context.Background(), "bad-sha")
	if !errors.Is(err, ErrInvalidChecksum) {
		t.Fatalf("Resolve(bad-sha) err = %v, want ErrInvalidChecksum", err)
	}
	var ce *ChecksumError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *ChecksumError, got %T", err)
	}
	if ce.ErrorCode() != "meta.invalid_checksum" || !ce.Retryable() {
		t.Errorf("ChecksumError code=%q retryable=%v", ce.ErrorCode(), ce.Retryable())
	}

	// 3. Unknown version -> ErrVersionNotFound.
	_, err = repo.Resolve(context.Background(), "does-not-exist")
	if !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("Resolve(does-not-exist) err = %v, want ErrVersionNotFound", err)
	}

	// 4. Path traversal version ID -> ErrInvalidPath.
	for _, badID := range []string{"", ".", "..", "../evil", "a/b", `a\b`} {
		_, err = repo.Resolve(context.Background(), badID)
		if !errors.Is(err, ErrInvalidPath) {
			t.Errorf("Resolve(%q) err = %v, want ErrInvalidPath", badID, err)
		}
	}
}

func TestRepositoryResolveMirrorFallbackOnBadSHA1(t *testing.T) {
	goodBytes := []byte(`{"id":"26.3","type":"release","mainClass":"net.minecraft.client.main.Main","libraries":[]}`)
	goodSHA1 := sha1Of(goodBytes)

	badMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"26.3","tampered":true}`))
	}))
	defer badMirror.Close()

	var officialURL string
	official := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manifest.json" {
			m := VersionManifest{}
			m.Versions = []ManifestVersion{
				{ID: "26.3", Type: "release", URL: officialURL + "/26.3.json", SHA1: goodSHA1},
			}
			_ = json.NewEncoder(w).Encode(m)
			return
		}
		_, _ = w.Write(goodBytes)
	}))
	defer official.Close()
	officialURL = official.URL

	repo, err := NewRepository(RepoConfig{
		CacheDir:    t.TempDir(),
		HTTP:        official.Client(),
		ManifestURL: officialURL + "/manifest.json",
		Mirror: sliceMirror{fn: func(u string) []string {
			if u == officialURL+"/26.3.json" {
				return []string{badMirror.URL + "/26.3.json", u}
			}
			return []string{u}
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	v, err := repo.Resolve(context.Background(), "26.3")
	if err != nil {
		t.Fatalf("Resolve with mirror fallback failed: %v", err)
	}
	if v.ID != "26.3" {
		t.Errorf("ID = %q, want 26.3", v.ID)
	}
}

func TestRepositoryConcurrentAccess(t *testing.T) {
	verBytes := []byte(`{"id":"26.3","type":"release","mainClass":"net.minecraft.client.main.Main","libraries":[]}`)
	verSHA1 := sha1Of(verBytes)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manifest.json" {
			m := VersionManifest{}
			m.Versions = []ManifestVersion{
				{ID: "26.3", Type: "release", URL: srvURL + "/26.3.json", SHA1: verSHA1},
			}
			_ = json.NewEncoder(w).Encode(m)
			return
		}
		_, _ = w.Write(verBytes)
	}))
	defer srv.Close()
	srvURL = srv.URL

	repo, err := NewRepository(RepoConfig{
		CacheDir:    t.TempDir(),
		HTTP:        srv.Client(),
		ManifestURL: srvURL + "/manifest.json",
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := repo.Manifest(context.Background()); err != nil {
				t.Errorf("concurrent Manifest: %v", err)
			}
			if _, err := repo.Resolve(context.Background(), "26.3"); err != nil {
				t.Errorf("concurrent Resolve: %v", err)
			}
		}()
	}
	wg.Wait()
}
