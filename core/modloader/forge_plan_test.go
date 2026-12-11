package modloader

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func TestIntegrationForgeInstallerDownload(t *testing.T) {
	const game = "1.20.1"
	embedded := []byte("universal jar")
	remote := []byte("processor jar")
	maps := []byte("official mappings")
	profile := fmt.Sprintf(`{"minecraft":"1.20.1","libraries":[
 {"name":"test:tool:1","downloads":{"artifact":{"url":"https://example.test/tool.jar","size":%d,"sha1":"%x"}}}],
 "data":{"MOJMAPS":{"client":"[test:mappings:1@txt]"}},
 "processors":[{"jar":"test:tool:1","args":["--task","DOWNLOAD_MOJMAPS","--output","{MOJMAPS}"]}]}`, len(remote), sha1.Sum(remote))
	child := fmt.Sprintf(`{"mainClass":"example.Game","inheritsFrom":"1.20.1","libraries":[{"name":"test:universal:1","downloads":{"artifact":{"size":%d,"sha1":"%x"}}}]}`, len(embedded), sha1.Sum(embedded))
	jar := forgeTestJar(t, map[string][]byte{"install_profile.json": []byte(profile), "version.json": []byte(child), "maven/test/universal/1/universal-1.jar": embedded})
	var corruptOfficial atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := jar
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, ".sha1"):
			fmt.Fprintf(w, "%x", sha1.Sum(jar))
			return
		case strings.HasSuffix(path, "-installer.jar"):
			if r.Method != "HEAD" && (strings.HasPrefix(path, "/mirror/") || corruptOfficial.Load()) {
				data = make([]byte, len(jar))
			}
		case strings.HasSuffix(path, "tool.jar"):
			data = remote
		case strings.HasSuffix(path, "client.txt"):
			data = maps
		default:
			t.Errorf("unexpected %s", path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		if r.Method != "HEAD" {
			w.Write(data)
		}
	}))
	defer server.Close()
	c := forgeCatalog{client: server.Client(), mirror: forgeMirrorFunc(func(u string) []string {
		suffix := u[strings.LastIndex(u, "/"):]
		return []string{server.URL + "/mirror" + suffix, server.URL + "/official" + suffix}
	})}
	eng := download.New(server.Client(), download.Options{})
	h := task.Nop(t.Context())
	dir := t.TempDir()
	temp := filepath.Join(dir, "临时")
	t.Chdir(dir)
	root := filepath.Join(dir, "游戏 目录")

	mapping := meta.Download{URL: "https://example.test/client.txt", SHA1: fmt.Sprintf("%x", sha1.Sum(maps)), Size: int64(len(maps))}
	parent := meta.ClientJSON{ID: game, Downloads: map[string]meta.Download{"client_mappings": mapping}}
	b, _ := json.Marshal(parent)
	parentDir := filepath.Join(root, "versions", game)
	if err := os.MkdirAll(parentDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, game+".json"), b, 0644); err != nil {
		t.Fatal(err)
	}
	provider := NewForge(c.client, c.mirror, eng, platform.Current())
	plan, err := provider.Plan(t.Context(), PlanRequest{GameVersion: game, LoaderVersion: "47", VersionID: "child", Root: "游戏 目录", TempDir: "临时"})
	if err != nil {
		t.Fatal(err)
	}
	var childVersion meta.ClientJSON
	if err = json.Unmarshal(plan.VersionJSON, &childVersion); err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 2 || len(plan.Processors) != 0 || len(childVersion.Libraries) != 1 || childVersion.Libraries[0].Downloads.Artifact.Path == "" || childVersion.Libraries[0].Downloads.Artifact.URL == "" || childVersion.Libraries[0].Downloads.Artifact.SHA1 != fmt.Sprintf("%x", sha1.Sum(embedded)) {
		t.Fatalf("plan: %+v", plan)
	}
	if _, err = eng.Fetch(t.Context(), plan.Files, h); err != nil {
		t.Fatal(err)
	}
	for coord, want := range map[string]string{"test:tool:1": string(remote), "test:universal:1": string(embedded), "test:mappings:1@txt": string(maps)} {
		path, _ := forgeLibrary(root, coord)
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Errorf("%s = %q, %v", coord, b, err)
		}
	}
	// The mappings processor must consume the verified planned file without
	// launching Java; an unusable executable proves it made no subprocess.
	if err = RunForgeProcessors(t.Context(), plan.Processors, "absent", root, temp, platform.Current(), h); err != nil {
		t.Fatal(err)
	}
	corruptOfficial.Store(true)
	bad := filepath.Join(dir, "bad.jar")
	if err = c.fetchInstaller(t.Context(), eng, game, "47", bad, h); err == nil {
		t.Fatal("corrupt installer accepted")
	}
	if _, err = os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("corrupt installer published: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = c.fetchInstaller(ctx, eng, game, "47", bad, h); err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
}

func TestForgeRejectsUnverifiedEmbeddedLibrary(t *testing.T) {
	for _, tc := range []struct{ name, coord, path, digest string }{
		{"digest", "test:lib:1", "test/lib/1/lib-1.jar", strings.Repeat("0", 40)},
		{"path", "test:lib:1", "../outside.jar", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			jar := filepath.Join(dir, "installer.jar")
			child := fmt.Sprintf(`{"mainClass":"Game","libraries":[{"name":%q,"downloads":{"artifact":{"path":%q,"sha1":%q}}}]}`, tc.coord, tc.path, tc.digest)
			b := forgeTestJar(t, map[string][]byte{"install_profile.json": []byte("{}"), "version.json": []byte(child), "maven/test/lib/1/lib-1.jar": []byte("bad")})
			if err := os.WriteFile(jar, b, 0644); err != nil {
				t.Fatal(err)
			}
			z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			profile, version, err := parseForgeProfile(z, "1.12.2", "child")
			if err != nil {
				t.Fatal(err)
			}
			p := forgeProvider{}
			if _, _, err = p.planLibraries(t.Context(), z, profile, version, dir); err == nil {
				t.Fatal("accepted invalid library")
			}
			path, _ := forgeLibrary(dir, tc.coord)
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("published invalid library: %v", err)
			}
		})
	}
}
