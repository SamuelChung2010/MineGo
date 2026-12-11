package modloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/account"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
)

type localSources string

func (s localSources) Candidates(official string) []string {
	u, err := url.Parse(official)
	if err != nil {
		panic(err)
	}
	path := "/" + u.Host + u.EscapedPath()
	return []string{string(s) + "/mirror" + path, string(s) + "/origin" + path}
}

func TestLoaderVersionsFromMeta(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/mirror/meta.fabricmc.net/v2/versions/loader/26.3", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/origin/meta.fabricmc.net/v2/versions/loader/26.3", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("[{\"loader\":{\"version\":\"0.20.1\",\"stable\":true}},{\"loader\":{\"version\":\"0.19.0\",\"stable\":false}}]"))
	})
	mux.HandleFunc("/mirror/meta.quiltmc.org/v3/versions/loader/26.3", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("[{\"loader\":{\"version\":\"0.30.2\"}},{\"loader\":{\"version\":\"0.31.0-beta.6\"}}]"))
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	m := localSources(s.URL)
	fabric := fabricMeta(s.Client(), m)
	f, err := fabric.compatible(t.Context(), "26.3")
	if err != nil || !slices.Equal(f, []metaRelease{{"0.20.1", true}, {"0.19.0", false}}) {
		t.Fatalf("Fabric versions: %v, %v", f, err)
	}
	q, err := quiltMeta(s.Client(), m).Versions(t.Context(), "26.3")
	if err != nil || len(q) != 2 || q[0].Version != "0.31.0-beta.6" || q[0].Stable || q[1].Version != "0.30.2" || !q[1].Stable {
		t.Fatalf("Quilt versions: %v, %v", q, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := fabric.compatible(ctx, "26.3"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled list: %v", err)
	}
	if _, err := fabric.profile(t.Context(), "../26.3", "0.20.1"); err == nil {
		t.Fatal("accepted path segment")
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Run the actual profiles through inheritance and the launch builder, using
// the same T32 argument goldens as core/launch with a Chinese game path.
func TestLoaderProfilesMatchLaunchGoldens(t *testing.T) {
	for _, tc := range []struct{ kind, version, endpoint string }{
		{"fabric", "0.20.1", "meta.fabricmc.net/v2"},
		{"quilt", "0.30.2", "meta.quiltmc.org/v3"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			profile := readFixture(t, filepath.Join("testdata", tc.kind+"-profile.json"))
			path := "/" + tc.endpoint + "/versions/loader/26.3/" + tc.version + "/profile/json"
			mux := http.NewServeMux()
			mux.HandleFunc("/mirror"+path, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{\"id\":\"wrong\"}")) })
			mux.HandleFunc("/origin"+path, func(w http.ResponseWriter, r *http.Request) { w.Write(profile) })
			mux.HandleFunc("/mirror/", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.Header().Set("Content-Length", "18")
					return
				}
				if strings.HasSuffix(r.URL.Path, ".sha1") {
					w.Write([]byte(strings.Repeat("a", 40)))
					return
				}
				http.NotFound(w, r)
			})
			s := httptest.NewServer(mux)
			defer s.Close()
			m := fabricMeta(s.Client(), localSources(s.URL))
			if tc.kind == "quilt" {
				m = quiltMeta(s.Client(), localSources(s.URL))
			}
			raw, err := m.profile(t.Context(), "26.3", tc.version)
			if err != nil || !bytes.Equal(raw, profile) {
				t.Fatalf("upstream profile mismatch: %v", err)
			}
			upstreamID := tc.kind + "-loader-" + tc.version + "-26.3"
			id := VersionID("26.3", Version{Loader: m.Kind(), Version: tc.version})
			result, err := m.Plan(t.Context(), PlanRequest{GameVersion: "26.3", LoaderVersion: tc.version, VersionID: id})
			if err != nil {
				t.Fatal(err)
			}
			var child meta.ClientJSON
			if err := json.Unmarshal(result.VersionJSON, &child); err != nil {
				t.Fatal(err)
			}
			if child.ID != id || result.VersionID != id || child.InheritsFrom != "26.3" || len(child.Libraries) == 0 {
				t.Fatalf("wrong child: %+v", child)
			}
			for _, lib := range child.Libraries {
				if lib.Downloads == nil || lib.Downloads.Artifact == nil {
					t.Fatalf("missing artifact for %s", lib.Name)
				}
				a := lib.Downloads.Artifact
				if a.URL == "" || a.Path == "" || len(a.SHA1) != 40 || a.Size <= 0 {
					t.Fatalf("incomplete artifact for %s: %+v", lib.Name, a)
				}
			}
			fixtures := filepath.Join("..", "launch", "testdata")
			v, err := meta.ResolveInheritance(t.Context(), id, func(_ context.Context, key string) (map[string]any, error) {
				data := result.VersionJSON
				if key != id {
					data = readFixture(t, filepath.Join(fixtures, "versions", key, key+".json"))
				}
				var doc map[string]any
				err := json.Unmarshal(data, &doc)
				return doc, err
			})
			if err != nil {
				t.Fatal(err)
			}
			root := "C:\\游戏目录\\我的世界"
			opt := launch.Options{
				Root: root, NativesDir: root + "\\versions\\" + id + "\\natives",
				Account: account.Account{Kind: account.Offline, Name: "MineGoTest", UUID: "a2e3c3c3-4a3b-4d2a-9e1b-2c3d4e5f6a7b", AccessToken: "offline-token"},
				Runtime: java.Runtime{Java: "java.exe", Javaw: "javaw.exe"}, Width: 854, Height: 480,
				LauncherName: "MineGoVerify", LauncherVersion: "0.1",
			}
			cmd, err := launch.NewBuilder().Build(v, platform.Platform{OS: platform.Windows, Arch: platform.X86_64, OSVersion: "10.0.26300"}, opt)
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			if err := json.Unmarshal(readFixture(t, filepath.Join(fixtures, "golden", upstreamID+".json")), &want); err != nil {
				t.Fatal(err)
			}
			repl := strings.NewReplacer("<root>", root, "<java>", opt.Runtime.Javaw, upstreamID, id)
			for i := range want {
				want[i] = repl.Replace(want[i])
			}
			got := append([]string{cmd.Path}, cmd.Args...)
			if !slices.Equal(got, want) {
				t.Fatalf("command differs from %s golden:\n got %q\nwant %q", id, got, want)
			}
		})
	}
}

func TestUnsupportedLoaderGame(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "meta.fabricmc.net") {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte("[]"))
			return
		}
		http.NotFound(w, r)
	}))
	defer s.Close()
	for _, p := range []Provider{NewFabric(s.Client(), localSources(s.URL)), NewQuilt(s.Client(), localSources(s.URL))} {
		got, err := p.Versions(t.Context(), "unsupported")
		if err != nil || len(got) != 0 {
			t.Fatalf("%s: versions %v, err %v", p.Kind(), got, err)
		}
	}
}
