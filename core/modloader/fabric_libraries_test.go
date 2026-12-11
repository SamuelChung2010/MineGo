package modloader

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProfileLibraryIntegrity(t *testing.T) {
	const digest = "0123456789abcdef0123456789abcdef01234567"
	const path = "/maven.quiltmc.org/repository/release/org/quiltmc/loader/1.0/loader-1.0.jar"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /mirror"+path+".sha1", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "not a checksum") })
	mux.HandleFunc("GET /origin"+path+".sha1", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, strings.ToUpper(digest), " loader-1.0.jar")
	})
	mux.HandleFunc("HEAD /mirror"+path, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusMethodNotAllowed) })
	mux.HandleFunc("HEAD /origin"+path, func(w http.ResponseWriter, r *http.Request) { w.Header().Set("Content-Length", "321") })
	s := httptest.NewServer(mux)
	defer s.Close()
	m := quiltMeta(s.Client(), localSources(s.URL))
	profile := []byte(`{"libraries":[
		{"name":"org.example:asm:1","url":"https://maven.fabricmc.net/","size":123,"sha1":"` + digest + `"},
		{"name":"org.quiltmc:loader:1.0","url":"https://maven.quiltmc.org/repository/release/"}
	]}`)
	libs, err := m.profileLibraries(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 2 {
		t.Fatalf("got %d libraries", len(libs))
	}
	for i, size := range []int64{123, 321} {
		art := libs[i].Downloads.Artifact
		if art.Size != size || art.SHA1 != digest {
			t.Errorf("library %d: %+v", i, art)
		}
	}
	art := libs[1].Downloads.Artifact
	if art.URL != "https:/"+path || art.Path != "org/quiltmc/loader/1.0/loader-1.0.jar" {
		t.Errorf("Quilt artifact: %+v", art)
	}
}

func TestIncompleteIntegrityFailsPlanning(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	m := fabricMeta(s.Client(), localSources(s.URL))
	for _, lib := range []string{
		`{"name":"org.test:loader:1","size":8}`,
		`{"name":"org.test:loader:1","sha1":"0123456789abcdef0123456789abcdef01234567"}`,
		`{"name":"org.test:loader:1","size":8,"sha1":"invalid"}`,
		`{"name":"org.test:../loader:1","size":8}`,
	} {
		if _, err := m.profileLibraries(t.Context(), []byte(`{"libraries":[`+lib+`]}`)); err == nil {
			t.Errorf("accepted %s", lib)
		}
	}
}
