package content

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/netx"
)

// fakeMCIM serves MCIM's paths (/modrinth/v2/..., /curseforge/v1/...) and
// file URLs from fixed answers, and records every request's query.
type fakeMCIM struct {
	t   *testing.T
	srv *httptest.Server

	mu     sync.Mutex
	routes map[string]http.HandlerFunc
	hits   map[string][]url.Values
}

func newFake(t *testing.T) *fakeMCIM {
	f := &fakeMCIM{t: t, routes: map[string]http.HandlerFunc{}, hits: map[string][]url.Values{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path] = append(f.hits[r.URL.Path], r.URL.Query())
		h := f.routes[r.URL.Path]
		f.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMCIM) handle(path string, h http.HandlerFunc) {
	f.mu.Lock()
	f.routes[path] = h
	f.mu.Unlock()
}

// json answers path with body.
func (f *fakeMCIM) json(path, body string) {
	f.handle(path, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	})
}

// file answers path with a testdata file.
func (f *fakeMCIM) file(path, name string) {
	f.json(path, string(readTestdata(f.t, name)))
}

func (f *fakeMCIM) status(path string, code int) {
	f.handle(path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
}

func (f *fakeMCIM) queries(path string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func (f *fakeMCIM) count(path string) int { return len(f.queries(path)) }

// service returns a Service that talks only to f.
func (f *fakeMCIM) service(cacheDir string) *Service {
	f.t.Helper()
	s, err := New(Config{
		HTTP:          f.srv.Client(),
		Downloads:     download.New(f.srv.Client(), download.Options{}),
		CacheDir:      cacheDir,
		ModrinthAPI:   []string{f.srv.URL + "/modrinth/v2"},
		CurseForgeAPI: f.srv.URL + "/curseforge/v1",
		Files:         netx.Official,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
