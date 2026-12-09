package java

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

type fakeDownloadEngine struct {
	content map[string][]byte
	calls   int
	files   []download.File
	fail    error
}

func (f *fakeDownloadEngine) Fetch(_ context.Context, files []download.File, _ task.Handle) (download.Report, error) {
	f.calls++
	f.files = append(f.files, files...)
	if f.fail != nil {
		return download.Report{}, f.fail
	}
	var report download.Report
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file.Path), 0o755); err != nil {
			return report, err
		}
		data, ok := f.content[file.URLs[0]]
		if !ok {
			return report, errors.New("unexpected URL: " + file.URLs[0])
		}
		perm := os.FileMode(0o644)
		if file.Executable {
			perm = 0o755
		}
		if err := os.WriteFile(file.Path, data, perm); err != nil {
			return report, err
		}
		report.Results = append(report.Results, download.Result{Path: file.Path, Source: file.URLs[0]})
		report.Bytes += int64(len(data))
	}
	return report, nil
}

type mirrorFunc func(string) []string

func (f mirrorFunc) Candidates(official string) []string { return f(official) }

func TestMojangSupportsMatrix(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"windows-x64": map[string]any{
				"jre-legacy":         []any{map[string]any{"manifest": map[string]any{"url": "http://example/m8.json"}, "version": map[string]any{"name": "8u51"}}},
				"java-runtime-delta": []any{map[string]any{"manifest": map[string]any{"url": "http://example/m21.json"}, "version": map[string]any{"name": "21.0.13.1-1"}}},
			},
			"windows-arm64": map[string]any{
				"jre-legacy":         []any{},
				"java-runtime-delta": []any{map[string]any{"manifest": map[string]any{"url": "http://example/m21a.json"}, "version": map[string]any{"name": "21.0.13.1-1"}}},
			},
			"mac-os-arm64": map[string]any{
				"jre-legacy":         []any{},
				"java-runtime-gamma": []any{map[string]any{"manifest": map[string]any{"url": "http://example/m17m.json"}, "version": map[string]any{"name": "17.0.21.1-1"}}},
			},
			"windows-x86": map[string]any{
				"jre-legacy":         []any{map[string]any{"manifest": map[string]any{"url": "http://example/m8x86.json"}, "version": map[string]any{"name": "8u51"}}},
				"java-runtime-delta": []any{},
			},
		})
	}))
	defer srv.Close()

	prov, err := NewMojangProvider(MojangConfig{
		HTTP:        srv.Client(),
		ManifestURL: srv.URL + "/all.json",
		ManifestTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Linux ARM64 is unsupported at the platform-key level: no HTTP request made.
	ok, err := prov.Supports(t.Context(), RequirementFor(21, "java-runtime-delta", platform.Platform{OS: platform.Linux, Arch: platform.ARM64}))
	if err != nil || ok {
		t.Fatalf("linux/arm64 Supports = (%v, %v), want (false, nil)", ok, err)
	}
	if hits.Load() != 0 {
		t.Fatalf("unsupported platform made %d HTTP requests, want 0", hits.Load())
	}

	cases := []struct {
		name string
		req  Requirement
		want bool
	}{
		{"windows-x64 java 8", RequirementFor(8, "jre-legacy", platform.Platform{OS: platform.Windows, Arch: platform.X86_64}), true},
		{"windows-x64 java 21 by major", RequirementFor(21, "", platform.Platform{OS: platform.Windows, Arch: platform.X86_64}), true},
		{"windows-arm64 java 8 empty", RequirementFor(8, "jre-legacy", platform.Platform{OS: platform.Windows, Arch: platform.ARM64}), false},
		{"windows-arm64 java 21", RequirementFor(21, "java-runtime-delta", platform.Platform{OS: platform.Windows, Arch: platform.ARM64}), true},
		{"macos-arm64 java 8 empty", RequirementFor(8, "jre-legacy", platform.Platform{OS: platform.MacOS, Arch: platform.ARM64}), false},
		{"macos-arm64 java 17", RequirementFor(17, "java-runtime-gamma", platform.Platform{OS: platform.MacOS, Arch: platform.ARM64}), true},
		{"windows-x86 java 21 empty", RequirementFor(21, "java-runtime-delta", platform.Platform{OS: platform.Windows, Arch: platform.X86}), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := prov.Supports(t.Context(), tc.req)
			if err != nil {
				t.Fatalf("Supports: %v", err)
			}
			if got != tc.want {
				t.Errorf("Supports = %v, want %v", got, tc.want)
			}
		})
	}
	if hits.Load() != 1 {
		t.Errorf("all.json fetched %d times within TTL, want 1", hits.Load())
	}
}

func TestMojangInstallWithFakeAndRealEngine(t *testing.T) {
	javaBytes := []byte("fake-java-binary")
	javawBytes := []byte("fake-javaw-binary")
	libBytes := []byte("fake-library")
	releaseBytes := []byte("IMPLEMENTOR=\"Microsoft\"\nJAVA_VERSION=\"21.0.13\"\nOS_ARCH=\"amd64\"\n")

	var srv *httptest.Server
	fileManifestBytes := func() []byte {
		m := map[string]any{
			"files": map[string]any{
				"bin": map[string]any{"type": "directory"},
				"lib": map[string]any{"type": "directory"},
				"bin/java.exe": map[string]any{
					"type":       "file",
					"executable": true,
					"downloads": map[string]any{
						"raw": map[string]any{"sha1": sha1Hex(javaBytes), "size": len(javaBytes), "url": srv.URL + "/files/java.exe"},
					},
				},
				"bin/javaw.exe": map[string]any{
					"type":       "file",
					"executable": true,
					"downloads": map[string]any{
						"raw": map[string]any{"sha1": sha1Hex(javawBytes), "size": len(javawBytes), "url": srv.URL + "/files/javaw.exe"},
					},
				},
				"release": map[string]any{
					"type": "file",
					"downloads": map[string]any{
						"raw": map[string]any{"sha1": sha1Hex(releaseBytes), "size": len(releaseBytes), "url": srv.URL + "/files/release"},
					},
				},
				"lib/real.dat": map[string]any{
					"type": "file",
					"downloads": map[string]any{
						"raw": map[string]any{"sha1": sha1Hex(libBytes), "size": len(libBytes), "url": srv.URL + "/files/real.dat"},
					},
				},
				"lib/alias.dat": map[string]any{
					"type":   "link",
					"target": "real.dat",
				},
			},
		}
		b, _ := json.Marshal(m)
		return b
	}

	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/all.json":
			fm := fileManifestBytes()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"windows-x64": map[string]any{
					"java-runtime-delta": []any{map[string]any{
						"manifest": map[string]any{
							"sha1": sha1Hex(fm),
							"size": len(fm),
							"url":  srv.URL + "/component.json",
						},
						"version": map[string]any{"name": "21.0.13.1-1"},
					}},
				},
			})
		case "/component.json":
			_, _ = w.Write(fileManifestBytes())
		case "/files/java.exe":
			_, _ = w.Write(javaBytes)
		case "/files/javaw.exe":
			_, _ = w.Write(javawBytes)
		case "/files/release":
			_, _ = w.Write(releaseBytes)
		case "/files/real.dat":
			_, _ = w.Write(libBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	req := RequirementFor(21, "java-runtime-delta", platform.Platform{OS: platform.Windows, Arch: platform.X86_64})

	// L1: fake download.Engine.
	t.Run("fake-engine", func(t *testing.T) {
		fakeDL := &fakeDownloadEngine{
			content: map[string][]byte{
				srv.URL + "/files/java.exe":  javaBytes,
				srv.URL + "/files/javaw.exe": javawBytes,
				srv.URL + "/files/release":   releaseBytes,
				srv.URL + "/files/real.dat":  libBytes,
			},
		}
		prov, err := NewMojangProvider(MojangConfig{
			HTTP:        srv.Client(),
			Downloads:   fakeDL,
			ManifestURL: srv.URL + "/all.json",
		})
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), "rt-l1")
		rt, err := prov.Install(t.Context(), req, dir, task.Nop(t.Context()))
		if err != nil {
			t.Fatalf("Install: %v", err)
		}
		if rt.Source != "mojang" || rt.Major != 21 || rt.Version != "21.0.13" || rt.Arch != platform.X86_64 {
			t.Errorf("unexpected Runtime: %+v", rt)
		}
		if rt.Javaw != filepath.Join(dir, "bin", "javaw.exe") {
			t.Errorf("Javaw = %q", rt.Javaw)
		}
		if _, err := os.Stat(filepath.Join(dir, ".incomplete")); !os.IsNotExist(err) {
			t.Errorf(".incomplete marker was not removed")
		}
		if got, err := os.ReadFile(filepath.Join(dir, "lib", "alias.dat")); err != nil || string(got) != string(libBytes) {
			t.Errorf("linked file alias.dat = %q, %v", got, err)
		}
	})

	// L2: real download.Engine against httptest.Server.
	t.Run("IntegrationRealEngine", func(t *testing.T) {
		engine := download.New(srv.Client(), download.Options{Retries: 1})
		prov, err := NewMojangProvider(MojangConfig{
			HTTP:        srv.Client(),
			Downloads:   engine,
			ManifestURL: srv.URL + "/all.json",
			CacheDir:    filepath.Join(t.TempDir(), "cache"),
		})
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), "rt-l2")
		rt, err := prov.Install(t.Context(), req, dir, task.Nop(t.Context()))
		if err != nil {
			t.Fatalf("Install (real engine): %v", err)
		}
		got, err := os.ReadFile(rt.Java)
		if err != nil || sha1Hex(got) != sha1Hex(javaBytes) {
			t.Fatalf("installed java.exe hash mismatch: err=%v", err)
		}
	})
}

func TestMojangInstallMacOSBundleAndUnixExecBit(t *testing.T) {
	javaBytes := []byte("#!/bin/sh\necho ok\n")
	var srv *httptest.Server
	fm := func() []byte {
		b, _ := json.Marshal(map[string]any{
			"files": map[string]any{
				"jre.bundle/Contents/Home/bin/java": map[string]any{
					"type":       "file",
					"executable": true,
					"downloads": map[string]any{
						"raw": map[string]any{"sha1": sha1Hex(javaBytes), "size": len(javaBytes), "url": srv.URL + "/java"},
					},
				},
			},
		})
		return b
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/all.json":
			b := fm()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"mac-os-arm64": map[string]any{
					"java-runtime-delta": []any{map[string]any{
						"manifest": map[string]any{"sha1": sha1Hex(b), "size": len(b), "url": srv.URL + "/comp.json"},
						"version":  map[string]any{"name": "21.0.13.1-1"},
					}},
				},
			})
		case "/comp.json":
			_, _ = w.Write(fm())
		case "/java":
			_, _ = w.Write(javaBytes)
		}
	}))
	defer srv.Close()

	prov, err := NewMojangProvider(MojangConfig{
		HTTP:        srv.Client(),
		Downloads:   download.New(srv.Client(), download.Options{}),
		ManifestURL: srv.URL + "/all.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "mac-rt")
	rt, err := prov.Install(t.Context(), RequirementFor(21, "java-runtime-delta", platform.Platform{OS: platform.MacOS, Arch: platform.ARM64}), dir, task.Nop(t.Context()))
	if err != nil {
		t.Fatalf("Install macOS bundle: %v", err)
	}
	wantHome := filepath.Join(dir, "jre.bundle", "Contents", "Home")
	if rt.Home != wantHome || rt.Javaw != "" || rt.Major != 21 || rt.Arch != platform.ARM64 {
		t.Errorf("unexpected macOS Runtime: %+v", rt)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(rt.Java)
		if err != nil || info.Mode()&0o111 == 0 {
			t.Errorf("expected executable bit on %s, mode=%v err=%v", rt.Java, info.Mode(), err)
		}
	}
}

func TestMojangInstallRejectsTraversalAndBadManifestHash(t *testing.T) {
	badManifest, _ := json.Marshal(map[string]any{
		"files": map[string]any{
			"../escape.txt": map[string]any{
				"type": "file",
				"downloads": map[string]any{
					"raw": map[string]any{"sha1": sha1Hex([]byte("x")), "size": 1, "url": "http://example/x"},
				},
			},
		},
	})
	badLinkManifest, _ := json.Marshal(map[string]any{
		"files": map[string]any{
			"bin/evil": map[string]any{
				"type":   "link",
				"target": "../../outside",
			},
		},
	})
	chainedLinkManifest, _ := json.Marshal(map[string]any{
		"files": map[string]any{
			"a": map[string]any{
				"type":   "link",
				"target": ".",
			},
			"a/x": map[string]any{
				"type":   "link",
				"target": "..",
			},
		},
	})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/all.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"linux": map[string]any{
					"bad-file": []any{map[string]any{
						"manifest": map[string]any{"sha1": sha1Hex(badManifest), "size": len(badManifest), "url": srv.URL + "/bad-file.json"},
						"version":  map[string]any{"name": "21.0.1"},
					}},
					"bad-link": []any{map[string]any{
						"manifest": map[string]any{"sha1": sha1Hex(badLinkManifest), "size": len(badLinkManifest), "url": srv.URL + "/bad-link.json"},
						"version":  map[string]any{"name": "21.0.1"},
					}},
					"chained-link": []any{map[string]any{
						"manifest": map[string]any{"sha1": sha1Hex(chainedLinkManifest), "size": len(chainedLinkManifest), "url": srv.URL + "/chained-link.json"},
						"version":  map[string]any{"name": "21.0.1"},
					}},
					"bad-hash": []any{map[string]any{
						"manifest": map[string]any{"sha1": "0000000000000000000000000000000000000000", "size": len(badManifest), "url": srv.URL + "/bad-file.json"},
						"version":  map[string]any{"name": "21.0.1"},
					}},
				},
			})
		case "/bad-file.json":
			_, _ = w.Write(badManifest)
		case "/bad-link.json":
			_, _ = w.Write(badLinkManifest)
		case "/chained-link.json":
			_, _ = w.Write(chainedLinkManifest)
		}
	}))
	defer srv.Close()

	fakeDL := &fakeDownloadEngine{}
	prov, err := NewMojangProvider(MojangConfig{
		HTTP:        srv.Client(),
		Downloads:   fakeDL,
		ManifestURL: srv.URL + "/all.json",
	})
	if err != nil {
		t.Fatal(err)
	}
	linux64 := platform.Platform{OS: platform.Linux, Arch: platform.X86_64}

	if _, err := prov.Install(t.Context(), RequirementFor(21, "bad-file", linux64), t.TempDir(), nil); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("traversal file err = %v, want ErrInvalidPath", err)
	}
	if _, err := prov.Install(t.Context(), RequirementFor(21, "bad-link", linux64), t.TempDir(), nil); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("traversal link err = %v, want ErrInvalidPath", err)
	}
	if _, err := prov.Install(t.Context(), RequirementFor(21, "chained-link", linux64), t.TempDir(), nil); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("chained link traversal err = %v, want ErrInvalidPath", err)
	}
	var cErr *ChecksumError
	if _, err := prov.Install(t.Context(), RequirementFor(21, "bad-hash", linux64), t.TempDir(), nil); !errors.As(err, &cErr) {
		t.Errorf("bad manifest hash err = %v, want ChecksumError", err)
	}
	if fakeDL.calls != 0 {
		t.Errorf("download engine should not have been called on rejected manifests, calls=%d", fakeDL.calls)
	}
}

func TestMojangMirrorFallbackAndIncompletePreservedOnFailure(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mirror-fail":
			http.Error(w, "mirror down", http.StatusBadGateway)
		case "/all.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"linux": map[string]any{
					"java-runtime-delta": []any{map[string]any{
						"manifest": map[string]any{"url": srv.URL + "/comp.json"},
						"version":  map[string]any{"name": "21.0.1"},
					}},
				},
			})
		case "/comp.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"files": map[string]any{
					"bin/java": map[string]any{
						"type": "file",
						"downloads": map[string]any{
							"raw": map[string]any{"sha1": sha1Hex([]byte("x")), "size": 1, "url": srv.URL + "/java"},
						},
					},
				},
			})
		}
	}))
	defer srv.Close()

	prov, err := NewMojangProvider(MojangConfig{
		HTTP:        srv.Client(),
		Downloads:   &fakeDownloadEngine{fail: errors.New("network cut")},
		ManifestURL: srv.URL + "/all.json",
		Mirror: mirrorFunc(func(official string) []string {
			if official == srv.URL+"/all.json" {
				return []string{srv.URL + "/mirror-fail", official}
			}
			return []string{official}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "partial")
	_, err = prov.Install(t.Context(), RequirementFor(21, "java-runtime-delta", platform.Platform{OS: platform.Linux, Arch: platform.X86_64}), dir, nil)
	if err == nil {
		t.Fatal("expected Install to fail when download engine fails")
	}
	if _, statErr := os.Stat(filepath.Join(dir, ".incomplete")); statErr != nil {
		t.Errorf("expected .incomplete marker to remain after failed install: %v", statErr)
	}
}
