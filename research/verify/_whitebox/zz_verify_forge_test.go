// White-box verification test for the Forge processor runner (compiled in via
// -overlay; the evaluated clone is not modified).
//
// A tiny processor jar is compiled with javac and wrapped into a fake Forge
// installer that is served from a local HTTP server. The processor writes the
// arguments it received into a report file, so the placeholder replacement
// and the working-directory handling of runForgeProcessors can be observed.
package mcl

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const procSource = `public class Proc {
  public static void main(String[] a) throws Exception {
    StringBuilder b = new StringBuilder();
    for (String s : a) b.append(s).append('\n');
    java.nio.file.Files.write(java.nio.file.Paths.get(a[0]), b.toString().getBytes("UTF-8"));
  }
}`

func zipBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildProcessorJar(t *testing.T) []byte {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not found")
	}
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "Proc.java"), []byte(procSource), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(javac, "-source", "8", "-target", "8", "-d", work, filepath.Join(work, "Proc.java"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
	class, err := os.ReadFile(filepath.Join(work, "Proc.class"))
	if err != nil {
		t.Fatal(err)
	}
	return zipBytes(t, map[string][]byte{
		"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\r\nMain-Class: Proc\r\n\r\n"),
		"Proc.class":           class,
	})
}

func runFakeForgeInstall(t *testing.T, minecraftDirectory, reportPath string, server *httptest.Server) error {
	t.Helper()
	writeTestFile(t, filepath.Join(minecraftDirectory, "versions", "1.20.1", "1.20.1.json"),
		`{"id":"1.20.1","type":"release","mainClass":"net.minecraft.client.main.Main","libraries":[],"javaVersion":{"component":"java-runtime-gamma","majorVersion":17}}`)
	writeTestFile(t, filepath.Join(minecraftDirectory, "versions", "1.20.1", "1.20.1.jar"), "vanilla jar")
	fakeRuntime(t, minecraftDirectory, 17)

	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not found")
	}
	loader := forgeModLoader{mavenURL: server.URL}
	_, err = loader.Install(context.Background(), "1.20.1", minecraftDirectory, InstallOptions{
		LoaderVersion: "47.9.9",
		Java:          java,
	})
	return err
}

func TestVerifyForgeProcessorPlaceholdersAndRelativeDirectory(t *testing.T) {
	procJar := buildProcessorJar(t)
	reportDir := t.TempDir()

	profile := func(report string) []byte {
		return []byte(fmt.Sprintf(`{
  "spec": 1, "profile": "forge", "version": "1.20.1-forge-47.9.9", "minecraft": "1.20.1",
  "json": "/version.json", "path": "net.minecraftforge:forge:1.20.1-47.9.9",
  "data": {
    "REPORT": {"client": %q, "server": "unused"},
    "MOJMAPS": {"client": "[net.minecraft:client:1.20.1-20230612.114412:mappings@txt]", "server": "unused"},
    "BINPATCH": {"client": "/data/client.lzma", "server": "/data/server.lzma"}
  },
  "processors": [{
    "jar": "verify:proc:1.0",
    "classpath": [],
    "args": ["{REPORT}", "{MINECRAFT_JAR}", "{SIDE}", "{ROOT}", "{BINPATCH}", "{MOJMAPS}", "{MINECRAFT_VERSION}", "{LIBRARY_DIR}", "[verify:proc:1.0]"]
  }],
  "libraries": [{"name": "verify:proc:1.0", "downloads": {"artifact": {"path": "verify/proc/1.0/proc-1.0.jar", "url": "SERVER/proc-1.0.jar", "sha1": "", "size": 0}}}]
}`, report))
	}
	version := []byte(`{"id":"1.20.1-forge-47.9.9","inheritsFrom":"1.20.1","type":"release","mainClass":"cpw.mods.bootstraplauncher.BootstrapLauncher","libraries":[]}`)

	newServer := func(report string) *httptest.Server {
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/maven-metadata.xml":
				io.WriteString(w, `<metadata><versioning><versions><version>1.20.1-47.9.9</version></versions></versioning></metadata>`)
			case strings.HasSuffix(r.URL.Path, "-installer.jar"):
				p := bytes.ReplaceAll(profile(report), []byte("SERVER"), []byte(server.URL))
				w.Write(zipBytes(t, map[string][]byte{
					"install_profile.json": p,
					"version.json":         version,
					"data/client.lzma":     []byte("not really lzma"),
				}))
			case r.URL.Path == "/proc-1.0.jar":
				w.Write(procJar)
			default:
				http.NotFound(w, r)
			}
		}))
		return server
	}

	originalLibraries := LibrariesURL
	defer func() { LibrariesURL = originalLibraries }()

	// Case A: absolute Minecraft directory.
	reportA := filepath.Join(reportDir, "report-absolute.txt")
	serverA := newServer(reportA)
	defer serverA.Close()
	LibrariesURL = serverA.URL + "/libraries"
	absDir := t.TempDir()
	if err := runFakeForgeInstall(t, absDir, reportA, serverA); err != nil {
		t.Fatalf("absolute directory: install failed: %v", err)
	}
	report, err := os.ReadFile(reportA)
	if err != nil {
		t.Fatalf("absolute directory: processor did not run: %v", err)
	}
	t.Logf("absolute directory: install OK; arguments the processor received:\n%s", report)
	for _, placeholder := range []string{"{MINECRAFT_VERSION}", "{LIBRARY_DIR}"} {
		if strings.Contains(string(report), placeholder) {
			t.Logf("RESULT: placeholder %s was passed to the processor unreplaced", placeholder)
		}
	}

	// Case B: relative Minecraft directory, as a portable launcher would use.
	reportB := filepath.Join(reportDir, "report-relative.txt")
	serverB := newServer(reportB)
	defer serverB.Close()
	LibrariesURL = serverB.URL + "/libraries"
	parent := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(parent); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)
	err = runFakeForgeInstall(t, ".minecraft", reportB, serverB)
	if err != nil {
		var external *ExternalProgramError
		msg := err.Error()
		if asExternal(err, &external) {
			msg += "\n    program output: " + strings.TrimSpace(external.Output)
		}
		t.Errorf("RESULT: relative directory \".minecraft\": Forge install failed:\n    %s", msg)
	} else {
		t.Logf("relative directory: install OK")
	}
}

func asExternal(err error, target **ExternalProgramError) bool {
	for err != nil {
		if e, ok := err.(*ExternalProgramError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
