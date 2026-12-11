package modloader_test

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/platform"
)

// Re-enter the test binary as the Java executable selected by Core.
func TestMain(m *testing.M) {
	mode := os.Getenv("MINEGO_TEST_FORGE_PROCESSOR")
	if mode == "" {
		os.Exit(m.Run())
	}
	if slices.Contains(os.Args, "-version") {
		fmt.Fprintln(os.Stderr, "java.version = 21.0.8\nos.arch = amd64")
		os.Exit(0)
	}
	if err := checkProcessorInvocation(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("processor started")
	if mode == "wait" {
		<-time.After(time.Minute)
		os.Exit(2)
	}
	os.Exit(0)
}

func checkProcessorInvocation(args []string) error {
	// The profile supplies game root and BINPATCH after the main class.
	if len(args) != 6 {
		return fmt.Errorf("unexpected processor arguments: %q", args)
	}
	root := args[4]
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	jar := filepath.Join(root, "libraries", "test", "proc", "1", "proc-1.jar")
	if args[0] != "-Djava.io.tmpdir="+cwd || args[1] != "-cp" || args[2] != jar || args[3] != "test.Processor" {
		return fmt.Errorf("unexpected JVM options: %q", args[:4])
	}
	if _, err := instance.ReadLauncherProfiles(root); err != nil {
		return err
	}
	patch, err := os.ReadFile(args[5])
	if err != nil {
		return err
	}
	if string(patch) != "client patch" {
		return fmt.Errorf("unexpected patch content")
	}
	return nil
}

type forgeInstallerTransport struct{ jar []byte }

func (f forgeInstallerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	data := f.jar
	switch {
	case strings.HasSuffix(req.URL.Path, "-installer.jar.sha1"):
		data = []byte(fmt.Sprintf("%x", sha1.Sum(f.jar)))
	case strings.HasSuffix(req.URL.Path, "-installer.jar"):
	default:
		return nil, fmt.Errorf("unexpected installer request %s", req.URL.Path)
	}
	res := &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: int64(len(data)), Body: http.NoBody, Request: req}
	if req.Method != http.MethodHead {
		res.Body = io.NopCloser(bytes.NewReader(data))
	}
	return res, nil
}

func TestIntegrationForgeInstallGame(t *testing.T) {
	for _, tc := range []struct {
		kind        modloader.Kind
		game, build string
		processors  bool
	}{
		{modloader.Forge, "1.12.2", "14.23.5.2864", false},
		{modloader.NeoForge, "26.1.2", "26.1.2.130", true},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "游戏 目录")
			parent := filepath.Join(root, "versions", tc.game)
			if err := os.MkdirAll(parent, 0755); err != nil {
				t.Fatal(err)
			}
			client := []byte("local vanilla client")
			version := meta.ClientJSON{ID: tc.game, MainClass: "test.Game", Downloads: map[string]meta.Download{"client": {Size: int64(len(client)), SHA1: fmt.Sprintf("%x", sha1.Sum(client)), URL: "https://example.test/client.jar"}}}
			raw, err := json.Marshal(version)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(parent, tc.game+".json"), raw, 0644); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(parent, tc.game+".jar"), client, 0644); err != nil {
				t.Fatal(err)
			}
			entries := map[string][]byte{"install_profile.json": []byte(`{}`), "version.json": []byte(`{"mainClass":"test.Loader"}`)}
			if tc.processors {
				entries["install_profile.json"] = []byte(`{"libraries":[{"name":"test:proc:1"}],"data":{"BINPATCH":{"client":"/data/client.lzma"}},"processors":[{"jar":"test:proc:1","args":["{ROOT}","{BINPATCH}"]}]}`)
				entries["maven/test/proc/1/proc-1.jar"] = modloader.ForgeTestJar(t, map[string][]byte{"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\r\nMain-Class: test.Processor\r\n\r\n")})
				entries["data/client.lzma"] = []byte("client patch")
			}
			api, err := core.New(core.Deps{Paths: core.Paths{Data: t.TempDir(), Cache: t.TempDir()}, Platform: platform.Current(), HTTP: &http.Client{Transport: forgeInstallerTransport{modloader.ForgeTestJar(t, entries)}}})
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := api.Settings()
			if err != nil {
				t.Fatal(err)
			}
			cfg.GameRoot = root
			cfg.JavaPath, err = os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if err = api.SaveSettings(cfg); err != nil {
				t.Fatal(err)
			}
			tempRoot := filepath.Join(t.TempDir(), "临时 目录")
			if err = os.Mkdir(tempRoot, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TMP", tempRoot)
			t.Setenv("TMPDIR", tempRoot)
			events := api.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
			defer events.Close()
			req := core.InstallRequest{GameVersion: tc.game, Loader: tc.kind, LoaderVersion: tc.build}
			child := modloader.VersionID(tc.game, modloader.Version{Loader: tc.kind, Version: tc.build})
			marker := filepath.Join(root, "versions", child, ".incomplete")
			install := func(cancelOnStart bool) {
				t.Helper()
				mode := "run"
				if cancelOnStart {
					mode = "wait"
				}
				t.Setenv("MINEGO_TEST_FORGE_PROCESSOR", mode)
				id := api.InstallGame(req)
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				var started bool
				for {
					select {
					case batch := <-events.C():
						for _, ev := range batch {
							if ev.TaskID != string(id) {
								continue
							}
							switch ev.Kind {
							case event.TaskLog:
								if ev.Log != nil && ev.Log.Source == "loader-processor" && ev.Log.Text == "processor started" {
									started = true
									if cancelOnStart {
										api.Cancel(id)
									}
								}
							case event.TaskFailed:
								t.Fatalf("install failed: %+v", ev.Err)
							case event.TaskFinished, event.TaskCancelled:
								if started != tc.processors || (ev.Kind == event.TaskCancelled) != cancelOnStart {
									t.Fatalf("terminal event %s, processor started=%t", ev.Kind, started)
								}
								return
							}
						}
					case <-ctx.Done():
						api.Cancel(id)
						t.Fatal(ctx.Err())
					}
				}
			}
			if tc.processors {
				install(true)
				if _, err = os.Stat(marker); err != nil {
					t.Fatalf("marker after cancellation: %v", err)
				}
			}
			install(false)
			if _, err = instance.ReadLauncherProfiles(root); err != nil {
				t.Fatalf("launcher profiles: %v", err)
			}
			if _, err = os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("marker after successful install: %v", err)
			}
		})
	}
}
