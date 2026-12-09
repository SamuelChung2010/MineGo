package java

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// TestIntegrationMojangOnlineL3 performs real-machine L3 acceptance (Issue #5):
// in a clean data directory, downloads Mojang's official runtimes for Java 8,
// 17, 21 and the latest Minecraft release's required Java version, then runs
// `<java> -version` on each runtime.
//
// Skipped unless MINEGO_ONLINE=1. Set MINEGO_L3_DIR to place downloads on a
// specific drive (e.g. D:\minego-test\issue5-l3 on m1).
func TestIntegrationMojangOnlineL3(t *testing.T) {
	if os.Getenv("MINEGO_ONLINE") != "1" {
		t.Skip("set MINEGO_ONLINE=1 to run real-machine Mojang runtime downloads (L3)")
	}

	baseDir := os.Getenv("MINEGO_L3_DIR")
	if baseDir == "" {
		baseDir = t.TempDir()
	} else {
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	client, err := netx.NewClient(netx.Config{}, nil)
	if err != nil {
		t.Fatalf("netx.NewClient: %v", err)
	}

	// Determine the latest official Minecraft release's required Java version.
	latestID, latestMajor, latestComp := fetchLatestReleaseJava(t, client)
	t.Logf("Latest official Minecraft release: %s (javaVersion major=%d component=%q)", latestID, latestMajor, latestComp)

	plat := platform.Current()
	engine := download.New(client, download.Options{
		Retries:       2,
		HashCachePath: filepath.Join(baseDir, "cache", "download-hashes.json"),
	})
	prov, err := NewMojangProvider(MojangConfig{
		HTTP:      client,
		Downloads: engine,
		CacheDir:  filepath.Join(baseDir, "cache", "java"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Empty environment, registry and a scoped FS restricted to managedDir so
	// Ensure must download Mojang runtimes into the clean ManagedDir rather
	// than picking up host JDKs from Program Files.
	managedDir := filepath.Join(baseDir, "data", "runtimes")
	mgr, err := NewManager(Config{
		Platform:   plat,
		ManagedDir: managedDir,
		CacheDir:   filepath.Join(baseDir, "cache", "java"),
		Providers:  []Provider{prov},
		FS:         scopedFS{root: managedDir},
		Registry:   emptyRegistry{},
		Getenv:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}

	targets := []struct {
		label string
		req   Requirement
	}{
		{"Java 8 (jre-legacy)", RequirementFor(8, "jre-legacy", plat)},
		{"Java 17 (java-runtime-gamma)", RequirementFor(17, "java-runtime-gamma", plat)},
		{"Java 21 (java-runtime-delta)", RequirementFor(21, "java-runtime-delta", plat)},
	}
	if latestMajor != 8 && latestMajor != 17 && latestMajor != 21 {
		targets = append(targets, struct {
			label string
			req   Requirement
		}{
			label: fmt.Sprintf("Latest %s Java %d (%s)", latestID, latestMajor, latestComp),
			req:   RequirementFor(latestMajor, latestComp, plat),
		})
	}

	for _, tc := range targets {
		t.Run(tc.label, func(t *testing.T) {
			ok, err := prov.Supports(t.Context(), tc.req)
			if err != nil {
				t.Fatalf("Supports: %v", err)
			}
			if !ok {
				t.Fatalf("MojangProvider does not support %+v", tc.req)
			}

			rt, err := mgr.Ensure(t.Context(), tc.req, task.Nop(t.Context()))
			if err != nil {
				t.Fatalf("Ensure(%s): %v", tc.label, err)
			}
			t.Logf("Installed %s: Home=%s Java=%s Javaw=%s Version=%s Major=%d Arch=%s Source=%s",
				tc.label, rt.Home, rt.Java, rt.Javaw, rt.Version, rt.Major, rt.Arch, rt.Source)

			if rt.Source != "mojang" || rt.Major != tc.req.Major {
				t.Errorf("unexpected runtime metadata: %+v", rt)
			}
			if plat.OS == platform.Windows && rt.Javaw == "" {
				t.Errorf("Windows runtime missing Javaw")
			}

			cmd := exec.CommandContext(t.Context(), rt.Java, "-version")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s -version failed: %v\n%s", rt.Java, err, out)
			}
			t.Logf("%s -version output:\n%s", tc.label, strings.TrimSpace(string(out)))
			_, gotMajor, _, _, _, ok := parseProbeOutput(string(out))
			if !ok || gotMajor != tc.req.Major {
				t.Errorf("parsed major=%d ok=%v from -version output, want %d", gotMajor, ok, tc.req.Major)
			}
		})
	}
}

type emptyRegistry struct{}

func (emptyRegistry) Subkeys(RegRoot, string, RegView) ([]string, error) { return nil, os.ErrNotExist }
func (emptyRegistry) StringValue(RegRoot, string, string, RegView) (string, error) {
	return "", os.ErrNotExist
}

// scopedFS exposes only paths under root so L3 tests do not discover host JDKs.
type scopedFS struct{ root string }

func (s scopedFS) allow(p string) bool {
	rel, err := filepath.Rel(s.root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (s scopedFS) Stat(name string) (fs.FileInfo, error) {
	if !s.allow(name) {
		return nil, os.ErrNotExist
	}
	return os.Stat(name)
}

func (s scopedFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !s.allow(name) {
		return nil, os.ErrNotExist
	}
	return os.ReadDir(name)
}

func (s scopedFS) ReadFile(name string) ([]byte, error) {
	if !s.allow(name) {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(name)
}

func (s scopedFS) EvalSymlinks(path string) (string, error) {
	if !s.allow(path) {
		return "", os.ErrNotExist
	}
	return filepath.EvalSymlinks(path)
}

func fetchLatestReleaseJava(t *testing.T, client *http.Client) (id string, major int, comp string) {
	t.Helper()
	resp, err := client.Get("https://launchermeta.mojang.com/mc/game/version_manifest_v2.json")
	if err != nil {
		t.Fatalf("fetch version manifest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("version manifest HTTP %s", resp.Status)
	}
	var manifest struct {
		Latest struct {
			Release string `json:"release"`
		} `json:"latest"`
		Versions []struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"versions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&manifest); err != nil {
		t.Fatalf("decode version manifest: %v", err)
	}
	var verURL string
	for _, v := range manifest.Versions {
		if v.ID == manifest.Latest.Release {
			verURL = v.URL
			break
		}
	}
	if verURL == "" {
		t.Fatalf("latest release %q not found in manifest", manifest.Latest.Release)
	}

	vResp, err := client.Get(verURL)
	if err != nil {
		t.Fatalf("fetch version JSON %s: %v", verURL, err)
	}
	defer vResp.Body.Close()
	if vResp.StatusCode != http.StatusOK {
		t.Fatalf("version JSON HTTP %s", vResp.Status)
	}
	var ver struct {
		JavaVersion *struct {
			Component    string `json:"component"`
			MajorVersion int    `json:"majorVersion"`
		} `json:"javaVersion"`
	}
	if err := json.NewDecoder(vResp.Body).Decode(&ver); err != nil {
		t.Fatalf("decode version JSON: %v", err)
	}
	if ver.JavaVersion == nil {
		return manifest.Latest.Release, DefaultMajor, DefaultComponent
	}
	return manifest.Latest.Release, ver.JavaVersion.MajorVersion, ver.JavaVersion.Component
}
