package install

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

const (
	clientURL = "https://piston-data.mojang.com/client.jar"
	logURL    = "https://piston-data.mojang.com/client.xml"
	indexURL  = "https://piston-meta.mojang.com/assets.json"
	modernLib = "org/test/lwjgl/3/lwjgl-3-natives-windows.jar"
	legacyLib = "org/test/lwjgl/2/lwjgl-2-natives-windows-64.jar"
)

const modernArguments = `{
	"game": [
		"--username",
		{"rules":[{"action":"allow","features":{"is_demo_user":true}}],"value":"--demo"},
		{"compatibilityRules":[{"action":"allow"}],"value":["--width","854"]}
	],
	"jvm": ["-cp"]
}`

type fixture struct {
	req    Request
	repo   *meta.FileRepository
	inst   Installer
	engine *countedEngine
	want   map[string][]byte
	mu     sync.Mutex
	hits   map[string]int
}

type countedEngine struct {
	download.Engine
	calls int
}

func (e *countedEngine) Fetch(ctx context.Context, files []download.File, h task.Handle) (download.Report, error) {
	e.calls++
	return e.Engine.Fetch(ctx, files, h)
}

type localMirror string

func (m localMirror) Candidates(official string) []string {
	u, err := url.Parse(official)
	if err != nil {
		return nil
	}
	return []string{string(m) + u.Path}
}

func digest(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

func fixtureJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func testZip(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(w, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Each fake Mojang serves a version manifest, verified version metadata,
// and files matching the 1.12.2 legacy or 26.3 modern download layout.
func newFixture(t *testing.T, legacy bool, intercept func(http.ResponseWriter, *http.Request) bool) *fixture {
	t.Helper()
	f := &fixture{want: make(map[string][]byte), hits: make(map[string]int)}
	id := "26.3"
	if legacy {
		id = "1.12.2"
	}
	f.req = Request{
		VersionID: id,
		Root:      filepath.Join(t.TempDir(), ".minecraft"),
		Platform:  platform.Platform{OS: platform.Windows, Arch: platform.X86_64},
	}
	bodies := make(map[string][]byte)
	add := func(remote, target string, data []byte) meta.Download {
		u, err := url.Parse(remote)
		if err != nil {
			t.Fatal(err)
		}
		bodies[u.Path] = data
		if target != "" {
			f.want[target] = data
		}
		return meta.Download{URL: remote, Size: int64(len(data)), SHA1: digest(data)}
	}
	asset := []byte("fake asset")
	obj := objectPath(digest(asset))
	add(resourcesURL+obj, "assets/objects/"+obj, asset)
	idx := add(indexURL, "assets/indexes/test.json", fixtureJSON(t, assetIndex{
		Objects: map[string]assetObject{
			"minecraft/lang/en_us.lang": {Hash: digest(asset), Size: int64(len(asset))},
			"minecraft/lang/en_gb.lang": {Hash: digest(asset), Size: int64(len(asset))},
		},
		Virtual: legacy, MapResources: legacy,
	}))
	log := add(logURL, "assets/log_configs/client.xml", []byte("<Configuration/>"))
	client := add(clientURL, "versions/"+id+"/"+id+".jar", []byte("client jar"))
	commonPath := "org/test/common/1/common-1.jar"
	common := add(librariesURL+commonPath, "libraries/"+commonPath, []byte("shared library"))
	libs := []meta.Library{{
		Name:      "org.test:common:1",
		Downloads: &meta.LibraryDownloads{Artifact: &meta.LibraryArtifact{Path: "../wrong.jar", URL: common.URL, Size: common.Size, SHA1: common.SHA1}},
	}}
	nativePath := modernLib
	if legacy {
		nativePath = legacyLib
	}
	native := add(librariesURL+nativePath, "libraries/"+nativePath, testZip(t, "lwjgl.dll", "META-INF/MANIFEST.MF"))
	nativeMeta := meta.LibraryArtifact{Path: nativePath, URL: native.URL, Size: native.Size, SHA1: native.SHA1}
	if legacy {
		libs = append(libs, meta.Library{
			Name:    "org.test:lwjgl:2",
			Natives: map[string]string{"windows": "natives-windows-${arch}"},
			Extract: &meta.Extract{Exclude: []string{"META-INF/"}},
			Downloads: &meta.LibraryDownloads{Classifiers: map[string]meta.LibraryArtifact{
				"natives-windows-64": nativeMeta,
			}},
		})
	} else {
		libs = append(libs, meta.Library{
			Name:      "org.test:lwjgl:3:natives-windows",
			Rules:     []meta.Rule{{Action: "allow", OS: &meta.OSRule{Name: "windows", Arch: "x86_64"}}},
			Downloads: &meta.LibraryDownloads{Artifact: &nativeMeta},
		})
	}
	var arguments json.RawMessage
	if !legacy {
		arguments = json.RawMessage(modernArguments)
	}
	version := add("https://piston-meta.mojang.com/version.json", "", fixtureJSON(t, struct {
		meta.ClientJSON
		Arguments json.RawMessage `json:"arguments,omitempty"`
	}{ClientJSON: meta.ClientJSON{
		ID: id, Type: "release", MainClass: "net.minecraft.client.main.Main",
		Downloads:   map[string]meta.Download{"client": client},
		AssetIndex:  &meta.AssetIndex{ID: "test", URL: idx.URL, SHA1: idx.SHA1, Size: idx.Size},
		Libraries:   libs,
		Logging:     map[string]meta.Logging{"client": {File: meta.LoggingFile{ID: "client.xml", URL: log.URL, SHA1: log.SHA1, Size: log.Size}}},
		JavaVersion: &meta.JavaVersion{MajorVersion: 21},
	}, Arguments: arguments}))
	add(meta.DefaultManifestURL, "", fixtureJSON(t, meta.VersionManifest{
		Versions: []meta.ManifestVersion{{ID: id, Type: "release", URL: version.URL, SHA1: version.SHA1}},
	}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path]++
		f.mu.Unlock()
		if intercept != nil && intercept(w, r) {
			return
		}
		data, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	mirror := localMirror(srv.URL)
	var err error
	f.repo, err = meta.NewRepository(meta.RepoConfig{
		Root: f.req.Root, HTTP: srv.Client(), Mirror: mirror, CacheDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.engine = &countedEngine{Engine: download.New(srv.Client(), download.Options{})}
	f.inst = New(f.repo, f.engine, srv.Client(), mirror)
	return f
}

func (f *fixture) hit(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func (f *fixture) local(rel string) string {
	return filepath.Join(f.req.Root, filepath.FromSlash(rel))
}

func (f *fixture) install(t *testing.T) error {
	t.Helper()
	return f.inst.Install(t.Context(), f.req, task.Nop(t.Context()))
}

func assertFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s: SHA-1 %s, want %s (%v)", path, digest(got), digest(want), err)
	}
}

func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s should be absent, stat error = %v", path, err)
	}
}

func TestIntegrationVanillaInstall(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		f := newFixture(t, legacy, nil)
		t.Run(f.req.VersionID, func(t *testing.T) {
			p, err := f.inst.Plan(t.Context(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			assertAbsent(t, f.req.Root)
			var total int64
			for _, body := range f.want {
				total += int64(len(body))
			}
			if p.Bytes != total || len(p.Files) != len(f.want) || (len(p.NativeJars) > 0) != legacy {
				t.Fatalf("unexpected plan: %+v", p)
			}
			for _, file := range p.Files {
				rel, err := filepath.Rel(f.req.Root, file.Path)
				if err != nil {
					t.Fatal(err)
				}
				body := f.want[filepath.ToSlash(rel)]
				if body == nil || !file.Required || file.Size != int64(len(body)) || file.Hash.SHA1 != digest(body) {
					t.Errorf("incorrect download spec: %+v", file)
				}
			}
			stages := &recordProgress{Handle: task.Nop(t.Context())}
			if err := f.inst.Install(t.Context(), f.req, stages); err != nil {
				t.Fatal(err)
			}
			if f.engine.calls != 1 || !slices.Equal(stages.stages, []string{"plan", "download", "post-process"}) || stages.totals[0] != total {
				t.Fatalf("Fetch calls = %d, stages = %v, byte totals = %v", f.engine.calls, stages.stages, stages.totals)
			}
			for path, data := range f.want {
				assertFile(t, f.local(path), data)
			}
			version := "versions/" + f.req.VersionID
			assertAbsent(t, f.local(version+"/.incomplete"))
			assertAbsent(t, f.local("runtime"))
			assertAbsent(t, f.local("libraries/org/test/lwjgl/2/lwjgl-2.jar"))
			if legacy {
				assertFile(t, f.local(version+"/natives/lwjgl.dll"), []byte("lwjgl.dll"))
				assertAbsent(t, f.local(version+"/natives/META-INF/MANIFEST.MF"))
				for _, lang := range []string{"en_us", "en_gb"} {
					assertFile(t, f.local("assets/virtual/test/minecraft/lang/"+lang+".lang"), []byte("fake asset"))
					assertFile(t, f.local("resources/minecraft/lang/"+lang+".lang"), []byte("fake asset"))
				}
			} else {
				assertAbsent(t, f.local(version+"/natives"))
				assertInstalledArguments(t, f.local(version+"/"+f.req.VersionID+".json"))
				assertAbsent(t, f.local("resources"))
			}
			list, err := f.repo.Installed(t.Context())
			if err != nil || len(list) != 1 || list[0].ID != f.req.VersionID || !list[0].Complete {
				t.Fatalf("Installed = %+v, %v", list, err)
			}
			if err := f.install(t); err != nil {
				t.Fatal(err)
			}
			if f.hit("/client.jar") != 1 || f.hit("/assets.json") != 2 || f.engine.calls != 2 {
				t.Fatalf("repeat fetched files again: %v, Fetch calls = %d", f.hits, f.engine.calls)
			}
		})
	}
}

func assertInstalledArguments(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var version struct {
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(data, &version); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, []byte(modernArguments)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(version.Arguments, want.Bytes()) {
		t.Errorf("installed version arguments = %s, want %s", version.Arguments, &want)
	}
}

type recordProgress struct {
	task.Handle
	stages []string
	totals []int64
}

func (h *recordProgress) SetStage(stage string) {
	h.stages = append(h.stages, stage)
}

func (h *recordProgress) SetTotal(_, size int64) {
	h.totals = append(h.totals, size)
}

func TestIntegrationInstallResumesAfterCancellation(t *testing.T) {
	inFlight := make(chan struct{})
	var first sync.Once
	var block atomic.Bool
	block.Store(true)
	f := newFixture(t, false, func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/client.xml" || !block.Load() {
			return false
		}
		first.Do(func() { close(inFlight) })
		<-r.Context().Done()
		return true
	})
	base, timeout := context.WithTimeout(t.Context(), 10*time.Second)
	defer timeout()
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	client := f.local("versions/26.3/26.3.jar")
	clientReady := make(chan struct{})
	h := &onFileWritten{Handle: task.Nop(ctx), path: client, ready: clientReady}
	done := make(chan error, 1)
	go func() { done <- f.inst.Install(base, f.req, h) }()
	for _, ready := range []<-chan struct{}{inFlight, clientReady} {
		select {
		case <-base.Done():
			t.Fatal("client did not finish while the logging request was pending")
		case err := <-done:
			t.Fatalf("install returned before cancellation: %v", err)
		case <-ready:
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Install = %v, want cancellation", err)
		}
	case <-base.Done():
		t.Fatal("cancelled install did not return")
	}
	assertFile(t, client, []byte("client jar"))
	assertFile(t, f.local("versions/26.3/.incomplete"), nil)
	assertAbsent(t, f.local("versions/26.3/26.3.json"))

	block.Store(false)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, f.local("versions/26.3/.incomplete"))
	if f.hit("/client.jar") != 1 || f.hit("/assets.json") != 1 || f.hit("/client.xml") != 2 {
		t.Fatalf("unexpected retry requests: client %d, index %d, logging %d", f.hit("/client.jar"), f.hit("/assets.json"), f.hit("/client.xml"))
	}
}

type onFileWritten struct {
	task.Handle
	path  string
	ready chan struct{}
	once  sync.Once
}

func (h *onFileWritten) Add(items, _ int64) {
	if items == 0 {
		return
	}
	if _, err := os.Stat(h.path); err == nil {
		h.once.Do(func() { close(h.ready) })
	}
}

func TestIntegrationRequiredFailureKeepsIncomplete(t *testing.T) {
	var reject atomic.Bool
	f := newFixture(t, false, func(w http.ResponseWriter, r *http.Request) bool {
		if !reject.Load() || r.URL.Path != "/client.jar" {
			return false
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return true
	})
	// Repair an already-listed version so Installed can read its JSON while
	// the required download fails.
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	client := f.local("versions/26.3/26.3.jar")
	if err := os.Remove(client); err != nil {
		t.Fatal(err)
	}
	reject.Store(true)
	if err := f.install(t); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("Install = %v, want the required HTTP failure", err)
	}
	assertFile(t, f.local("versions/26.3/.incomplete"), nil)
	list, err := f.repo.Installed(t.Context())
	if err != nil || len(list) != 1 || list[0].Complete {
		t.Fatalf("Installed = %+v, %v, want one incomplete version", list, err)
	}
	reject.Store(false)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	assertFile(t, client, []byte("client jar"))
	assertAbsent(t, f.local("versions/26.3/.incomplete"))
}

func TestIntegrationVerifyBypassesCachedHash(t *testing.T) {
	f := newFixture(t, false, nil)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	client := f.local("versions/26.3/26.3.jar")
	info, err := os.Stat(client)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(client, bytes.Repeat([]byte("x"), int(info.Size())), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(client, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	f.req.Verify = true
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	assertFile(t, client, []byte("client jar"))
	if f.hit("/client.jar") != 2 || f.hit("/client.xml") != 1 {
		t.Fatalf("deep repair requested client %d times and logging %d times", f.hit("/client.jar"), f.hit("/client.xml"))
	}
}

func TestExtractRejectsPathTraversal(t *testing.T) {
	for _, name := range []string{"../outside.dll", "nested/../../outside.dll", "nested/../outside.dll", "C:/outside.dll", "nested\\..\\outside.dll"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, "native.jar")
			if err := os.WriteFile(archive, testZip(t, name), 0o644); err != nil {
				t.Fatal(err)
			}
			err := publishNatives(t.Context(), base, []nativeArchive{{path: archive}})
			if !errors.Is(err, fsutil.ErrOutside) && !errors.Is(err, zip.ErrInsecurePath) {
				t.Fatalf("extract %s: %v, want path rejection", name, err)
			}
			assertAbsent(t, filepath.Join(base, "outside.dll"))
			assertAbsent(t, filepath.Join(base, "natives"))
		})
	}
}

func TestIntegrationRejectsLibraryDirectorySymlink(t *testing.T) {
	f := newFixture(t, false, nil)
	if err := os.MkdirAll(f.req.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, f.local("libraries")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if err := f.install(t); !errors.Is(err, fsutil.ErrOutside) {
		t.Fatalf("Install = %v, want symlink rejection", err)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside directory changed: %v, %v", entries, err)
	}
}

func TestIntegrationSameRootInstallsSerialize(t *testing.T) {
	waiting := make(chan struct{})
	proceed := make(chan struct{})
	var first sync.Once
	f := newFixture(t, true, func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/client.jar" {
			first.Do(func() { close(waiting) })
			select {
			case <-proceed:
			case <-r.Context().Done():
			}
		}
		return false
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.inst.Install(ctx, f.req, task.Nop(ctx)) }()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("first install returned early: %v", err)
	case <-ctx.Done():
		t.Fatal("first install did not reach the download stage")
	}

	waitCtx, stop := context.WithCancel(ctx)
	defer stop()
	second := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		h := &planStarted{Handle: task.Nop(waitCtx), started: started}
		second <- f.inst.Install(waitCtx, f.req, h)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("second install did not start")
	}
	stop()
	select {
	case err := <-second:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("second install = %v, want cancellation", err)
		}
	case <-ctx.Done():
		t.Fatal("second install is still waiting for the first")
	}
	assertFile(t, f.local("versions/1.12.2/.incomplete"), nil)

	close(proceed)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("first install did not complete")
	}
	assertAbsent(t, f.local("versions/1.12.2/.incomplete"))
	if f.engine.calls != 1 {
		t.Errorf("got %d fetches, want one", f.engine.calls)
	}
}

type planStarted struct {
	task.Handle
	started chan struct{}
}

func (h *planStarted) SetStage(stage string) {
	if stage == "plan" {
		close(h.started)
	}
}

func TestIntegrationPlanSelectsTargetNatives(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		f := newFixture(t, legacy, nil)
		for _, osName := range []platform.OS{platform.Windows, platform.Linux, platform.MacOS} {
			for _, arch := range []platform.Arch{platform.X86_64, platform.ARM64} {
				req := f.req
				req.Platform = platform.Platform{OS: osName, Arch: arch}
				p, err := f.inst.Plan(t.Context(), req)
				if err != nil {
					t.Fatalf("%s %s/%s: %v", req.VersionID, osName, arch, err)
				}
				// Only the Windows natives appear in these fixtures. Mojang's
				// old 64-bit classifier ignores the architecture family.
				want := osName == platform.Windows && (legacy || arch == platform.X86_64)
				got := slices.ContainsFunc(p.Files, func(file download.File) bool {
					return strings.Contains(filepath.Base(file.Path), "-natives-")
				})
				if got != want {
					t.Errorf("%s %s/%s: native selected = %v, want %v", req.VersionID, osName, arch, got, want)
				}
			}
		}
	}
}
