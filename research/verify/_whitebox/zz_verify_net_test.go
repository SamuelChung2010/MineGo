// White-box verification tests for package mcl (compiled in via -overlay; the
// evaluated clone is not modified).
package mcl

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- proxy -----------------------------------------------------------------

// Run alone (-run TestVerifyProxy): http.ProxyFromEnvironment caches the
// environment on first use.
func TestVerifyProxyFromEnvironmentIgnored(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, "via-proxy")
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")

	control := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	resp, err := control.Get("http://proxy-check.invalid/control")
	if err != nil {
		t.Fatalf("control client failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("control client (Proxy: http.ProxyFromEnvironment): body=%q proxy hits=%d", body, hits.Load())

	transport := httpClient.Transport.(*http.Transport)
	t.Logf("mcl httpClient.Transport.Proxy == nil: %v", transport.Proxy == nil)

	before := hits.Load()
	_, err = cachedText(context.Background(), "http://proxy-check.invalid/mcl")
	t.Logf("mcl request error: %v", err)
	if hits.Load() == before {
		t.Errorf("RESULT: the library did not use HTTP(S)_PROXY (proxy hits unchanged: %d)", hits.Load())
	} else {
		t.Logf("RESULT: the library used the proxy")
	}
}

// --- shared fixtures ---------------------------------------------------------

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeRuntime makes InstallJVMRuntime return early, so no Temurin download
// happens in these offline tests.
func fakeRuntime(t *testing.T, dir string, major int) {
	t.Helper()
	base := filepath.Join(dir, "runtime", fmt.Sprintf("temurin-%d", major), jvmPlatformString())
	writeTestFile(t, filepath.Join(base, ".temurin"), "jre")
	writeTestFile(t, filepath.Join(base, "jre", "bin", "java.exe"), "")
	writeTestFile(t, filepath.Join(base, "jre", "bin", "java"), "")
}

func sha1Hex(b []byte) string {
	s := sha1.Sum(b)
	return hex.EncodeToString(s[:])
}

// --- several libraries resolving to the same file ---------------------------

// Since Minecraft 1.19 the natives are separate libraries such as
// "org.lwjgl:lwjgl:3.3.3:natives-windows". installLibrary derives the
// "best effort" Maven URL from the first three parts of the name only, so all
// natives variants of a library also download the plain lwjgl-3.3.3.jar, in
// parallel with the library itself, into the same ".download" file.
func TestVerifySamePathConcurrentDownloads(t *testing.T) {
	base := bytes.Repeat([]byte("lwjgl-3.3.3 base jar content "), 40000) // ~1.1 MiB
	baseSHA := sha1Hex(base)
	classifiers := []string{"natives-windows", "natives-windows-arm64", "natives-windows-x86"}
	natives := map[string][]byte{}
	for _, c := range classifiers {
		natives[c] = []byte("native jar " + c)
	}

	var inflight, maxInflight atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/lwjgl-3.3.3.jar") {
			n := inflight.Add(1)
			defer inflight.Add(-1)
			for {
				m := maxInflight.Load()
				if n <= m || maxInflight.CompareAndSwap(m, n) {
					break
				}
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(base)))
			flusher := w.(http.Flusher)
			for off := 0; off < len(base); off += 64 << 10 {
				end := min(off+64<<10, len(base))
				if _, err := w.Write(base[off:end]); err != nil {
					return
				}
				flusher.Flush()
				time.Sleep(8 * time.Millisecond)
			}
			return
		}
		for c, data := range natives {
			if strings.HasSuffix(r.URL.Path, "/lwjgl-3.3.3-"+c+".jar") {
				w.Write(data)
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	originalLibraries := LibrariesURL
	LibrariesURL = server.URL + "/libraries"
	defer func() { LibrariesURL = originalLibraries }()

	libs := []string{fmt.Sprintf(`{"name":"org.lwjgl:lwjgl:3.3.3","downloads":{"artifact":{"path":"org/lwjgl/lwjgl/3.3.3/lwjgl-3.3.3.jar","sha1":"%s","size":%d,"url":"%s/artifact/lwjgl-3.3.3.jar"}}}`, baseSHA, len(base), server.URL)}
	for _, c := range classifiers {
		libs = append(libs, fmt.Sprintf(`{"name":"org.lwjgl:lwjgl:3.3.3:%s","downloads":{"artifact":{"path":"org/lwjgl/lwjgl/3.3.3/lwjgl-3.3.3-%s.jar","sha1":"%s","size":%d,"url":"%s/artifact/lwjgl-3.3.3-%s.jar"}}}`, c, c, sha1Hex(natives[c]), len(natives[c]), server.URL, c))
	}
	versionJSON := `{"id":"samepath","type":"release","mainClass":"net.minecraft.client.main.Main","libraries":[` + strings.Join(libs, ",") + `]}`

	const iterations = 60
	outcomes := map[string]int{}
	corrupted := 0
	for i := 0; i < iterations; i++ {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "versions", "samepath", "samepath.json"), versionJSON)
		fakeRuntime(t, dir, 8)
		err := Install(context.Background(), "samepath", dir, nil)
		key := "ok"
		if err != nil {
			var checksum *InvalidChecksumError
			switch {
			case errors.As(err, &checksum):
				key = "InvalidChecksumError"
			default:
				key = "other error: " + strings.ReplaceAll(err.Error(), dir, "<dir>")
			}
		}
		outcomes[key]++
		got, readErr := os.ReadFile(filepath.Join(dir, "libraries", "org", "lwjgl", "lwjgl", "3.3.3", "lwjgl-3.3.3.jar"))
		if err == nil && (readErr != nil || sha1Hex(got) != baseSHA) {
			corrupted++
		}
	}
	keys := make([]string, 0, len(outcomes))
	for k := range outcomes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("outcome %-40q x%d", k, outcomes[k])
	}
	t.Logf("max concurrent GETs of lwjgl-3.3.3.jar observed by the server: %d", maxInflight.Load())
	t.Logf("installs that returned nil but left a wrong lwjgl-3.3.3.jar: %d", corrupted)
	if outcomes["ok"] != iterations || corrupted > 0 {
		t.Errorf("RESULT: %d of %d installs failed or left a corrupt file", iterations-outcomes["ok"]+corrupted, iterations)
	}
}

// --- progress callbacks ------------------------------------------------------

func TestVerifyProgressCallbacks(t *testing.T) {
	const assets = 400
	objects := make([]string, 0, assets)
	content := map[string][]byte{}
	for i := 0; i < assets; i++ {
		data := []byte(fmt.Sprintf("asset-%04d", i))
		h := sha1Hex(data)
		content[h] = data
		objects = append(objects, fmt.Sprintf(`"a/%d":{"hash":"%s","size":%d}`, i, h, len(data)))
	}
	index := `{"objects":{` + strings.Join(objects, ",") + `}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			io.WriteString(w, index)
			return
		}
		h := filepath.Base(r.URL.Path)
		if data, ok := content[h]; ok {
			time.Sleep(2 * time.Millisecond)
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	originalResources := ResourcesURL
	ResourcesURL = server.URL + "/res"
	defer func() { ResourcesURL = originalResources }()

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "versions", "prog", "prog.json"), fmt.Sprintf(`{"id":"prog","type":"release","mainClass":"x","assets":"prog","assetIndex":{"id":"prog","sha1":"%s","url":"%s/index.json"},"libraries":[]}`, sha1Hex([]byte(index)), server.URL))
	fakeRuntime(t, dir, 8)

	var mu sync.Mutex
	var doneValues []int
	var statusCalls, downloadCalls atomic.Int32
	var inCallback, maxInCallback atomic.Int32
	enter := func() func() {
		n := inCallback.Add(1)
		for {
			m := maxInCallback.Load()
			if n <= m || maxInCallback.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(200 * time.Microsecond)
		return func() { inCallback.Add(-1) }
	}
	progress := &Progress{
		Status:   func(string) { defer enter()(); statusCalls.Add(1) },
		Download: func(string, int64, int64) { defer enter()(); downloadCalls.Add(1) },
		Done: func(n int) {
			defer enter()()
			mu.Lock()
			doneValues = append(doneValues, n)
			mu.Unlock()
		},
	}
	if err := Install(context.Background(), "prog", dir, progress); err != nil {
		t.Fatalf("Install: %v", err)
	}
	decreases := 0
	for i := 1; i < len(doneValues); i++ {
		if doneValues[i] < doneValues[i-1] {
			decreases++
		}
	}
	t.Logf("assets=%d  Status calls=%d  Download calls=%d  Done calls=%d", assets, statusCalls.Load(), downloadCalls.Load(), len(doneValues))
	t.Logf("max callbacks running at the same time: %d", maxInCallback.Load())
	t.Logf("Done values that went backwards: %d (last value %d)", decreases, doneValues[len(doneValues)-1])
}

// --- cancellation and stalled downloads -------------------------------------

func TestVerifyCancellation(t *testing.T) {
	const assets = 300
	objects := make([]string, 0, assets)
	content := map[string][]byte{}
	for i := 0; i < assets; i++ {
		data := []byte(fmt.Sprintf("slow-asset-%04d", i))
		h := sha1Hex(data)
		content[h] = data
		objects = append(objects, fmt.Sprintf(`"a/%d":{"hash":"%s","size":%d}`, i, h, len(data)))
	}
	index := `{"objects":{` + strings.Join(objects, ",") + `}}`
	var served atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			io.WriteString(w, index)
			return
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		if data, ok := content[filepath.Base(r.URL.Path)]; ok {
			served.Add(1)
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	originalResources := ResourcesURL
	ResourcesURL = server.URL + "/res"
	defer func() { ResourcesURL = originalResources }()

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "versions", "cancel", "cancel.json"), fmt.Sprintf(`{"id":"cancel","type":"release","mainClass":"x","assets":"cancel","assetIndex":{"id":"cancel","sha1":"%s","url":"%s/index.json"},"libraries":[]}`, sha1Hex([]byte(index)), server.URL))
	fakeRuntime(t, dir, 8)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(400*time.Millisecond, cancel)
	start := time.Now()
	err := Install(ctx, "cancel", dir, nil)
	elapsed := time.Since(start)
	_, markerErr := os.Stat(filepath.Join(dir, "versions", "cancel", ".incomplete"))
	installed, _ := InstalledVersions(dir)
	t.Logf("Install returned after %v with err=%v (errors.Is Canceled: %v)", elapsed.Round(time.Millisecond), err, errors.Is(err, context.Canceled))
	t.Logf("assets served before cancel: %d/%d; .incomplete marker present: %v; listed as installed: %d", served.Load(), assets, markerErr == nil, len(installed))

	start = time.Now()
	if err := Install(context.Background(), "cancel", dir, nil); err != nil {
		t.Fatalf("second Install: %v", err)
	}
	_, markerErr = os.Stat(filepath.Join(dir, "versions", "cancel", ".incomplete"))
	t.Logf("re-run completed in %v; marker removed: %v", time.Since(start).Round(time.Millisecond), os.IsNotExist(markerErr))
}

// A server that sends headers and a few bytes and then stops sending.
func TestVerifyStalledDownloadHasNoTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := downloadFile(ctx, server.URL+"/stall.jar", filepath.Join(dir, "stall.jar"), "", dir, false, nil)
		result <- err
	}()
	const watchdog = 45 * time.Second // longer than ResponseHeaderTimeout (30s)
	select {
	case err := <-result:
		t.Logf("RESULT: download returned by itself after %v: %v", time.Since(start).Round(time.Second), err)
	case <-time.After(watchdog):
		t.Logf("RESULT: download still blocked after %v without a context deadline (no read/stall timeout)", watchdog)
		cancel()
		select {
		case err := <-result:
			t.Logf("after cancel it returned in %v: %v", time.Since(start).Round(time.Millisecond)-watchdog, err)
		case <-time.After(10 * time.Second):
			t.Errorf("did not return after cancel")
		}
	}
}

// --- SkipChecks ----------------------------------------------------------------

func TestVerifySkipChecksIgnoresIncompleteMarker(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "versions", "1.20.1", "1.20.1.json"), `{"id":"1.20.1","type":"release","mainClass":"x","libraries":[{"name":"org.example:needed:1.0","downloads":{"artifact":{"path":"org/example/needed/1.0/needed-1.0.jar","sha1":"0000000000000000000000000000000000000000","url":"http://127.0.0.1:9/needed.jar"}}}]}`)
	writeTestFile(t, filepath.Join(dir, "versions", "1.20.1", ".incomplete"), "")

	err := InstallWithOptions(context.Background(), "1.20.1", dir, MinecraftInstallOptions{SkipChecks: true})
	installed, _ := InstalledVersions(dir)
	_, libErr := os.Stat(filepath.Join(dir, "libraries", "org", "example", "needed", "1.0", "needed-1.0.jar"))
	t.Logf("InstallWithOptions(SkipChecks) on a version marked .incomplete returned: %v", err)
	t.Logf("InstalledVersions lists it: %v; required library present: %v", len(installed) == 1, libErr == nil)
	if err == nil && libErr != nil {
		t.Errorf("RESULT: SkipChecks reports success for an installation that is marked incomplete and misses a library")
	}
}
