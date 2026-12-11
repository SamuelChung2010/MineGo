package modloader

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func TestMain(m *testing.M) {
	if os.Getenv("MINEGO_TEST_FORGE_PROCESSOR") == "1" {
		fmt.Println("processor started")
		if slices.Contains(os.Args, "--wait") {
			<-time.After(time.Minute)
			os.Exit(2)
		}
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(3)
		}
		args := append([]string{cwd}, os.Args[1:]...)
		b, err := json.Marshal(args)
		if err != nil {
			os.Exit(4)
		}
		fmt.Println(string(b))
		fmt.Fprintln(os.Stderr, "password=test-secret")
		output := os.Args[len(os.Args)-1]
		if err = os.WriteFile(output, []byte("patched"), 0644); err != nil {
			os.Exit(5)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func forgeTestJar(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range entries {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type processorLog struct {
	task.Handle
	mu      sync.Mutex
	lines   []string
	started chan struct{}
	once    sync.Once
}

func (l *processorLog) Log(_ event.Level, source, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if source != "forge-processor" {
		return
	}
	l.lines = append(l.lines, line)
	if line == "processor started" {
		l.once.Do(func() { close(l.started) })
	}
}

func TestIntegrationForgeProcessors(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	root := filepath.Join(dir, "游戏 目录")
	temp := filepath.Join(dir, "临时 目录")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	procJar, err := forgeLibrary(root, "test:proc:1")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(procJar), 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(procJar, forgeTestJar(t, map[string][]byte{"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\r\nMain-Class: client.\r\n Processor\r\n\r\n")}), 0644); err != nil {
		t.Fatal(err)
	}

	hash := fmt.Sprintf("%x", sha1.Sum([]byte("patched")))
	profileJSON := fmt.Sprintf(`{"minecraft":"1.20.1","json":"/version.json",
 "data":{"BINPATCH":{"client":"/data/client.lzma"},"OUT_SHA":{"client":"'%s'"}},
 "processors":[{"sides":["server"],"jar":"missing"},{"jar":"test:proc:1","classpath":["test:lib:2"],
 "args":["{ROOT}","{LIBRARY_DIR}","{MINECRAFT_VERSION}","{MINECRAFT_JAR}","{SIDE}","{BINPATCH}","{INSTALLER}","[test:mappings:1@txt]","{ROOT}/out.jar"],"outputs":{"{ROOT}/out.jar":"{OUT_SHA}"}}]}`, hash)
	installer := filepath.Join(dir, "安装器.jar")
	if err = os.WriteFile(installer, forgeTestJar(t, map[string][]byte{
		"install_profile.json": []byte(profileJSON), "version.json": []byte(`{"mainClass":"forge.Game","inheritsFrom":"1.20.1","arguments":{"game":["--launchTarget","forgeclient"]}}`), "data/client.lzma": []byte("patch"),
	}), 0644); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(installer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { z.Close() })
	profile, child, err := parseForgeProfile(&z.Reader, "1.20.1", "1.20.1-forge-47")
	if err != nil || child.ID != "1.20.1-forge-47" || child.InheritsFrom != "1.20.1" || child.Arguments.Game[1].Value[0] != "forgeclient" {
		t.Fatalf("child = %+v, %v", child, err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINEGO_TEST_FORGE_PROCESSOR", "1")
	h := &processorLog{Handle: task.Nop(t.Context()), started: make(chan struct{})}
	steps, err := planForgeProcessors(t.Context(), profile, &z.Reader, root, installer, temp, "1.20.1")
	if err != nil || len(steps) != 1 {
		t.Fatalf("steps: %+v, %v", steps, err)
	}
	p := platform.Current()
	run := func(ctx context.Context) error {
		return RunForgeProcessors(ctx, steps, exe, "游戏 目录", "临时 目录", p, h)
	}
	if err = run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var args []string
	for _, l := range h.lines {
		if strings.HasPrefix(l, "[") {
			if err = json.Unmarshal([]byte(l), &args); err != nil {
				t.Fatal(err)
			}
		}
		if strings.Contains(l, "test-secret") {
			t.Fatal("processor logs exposed a password")
		}
	}
	lib, _ := forgeLibrary(root, "test:lib:2")
	mapping, _ := forgeLibrary(root, "test:mappings:1@txt")
	if len(args) == 0 || args[0] != temp {
		t.Fatalf("processor cwd/arguments: %q", args)
	}
	work := args[0]
	want := []string{work, "-Djava.io.tmpdir=" + work, "-cp", procJar + p.ClasspathSeparator() + lib, "client.Processor", root, filepath.Join(root, "libraries"), "1.20.1", filepath.Join(root, "versions", "1.20.1", "1.20.1.jar"), "client", filepath.Join(work, "processor-data", "data", "client.lzma"), installer, mapping, root + "/out.jar"}
	if !slices.Equal(args, want) {
		t.Fatalf("processor arguments\n got %q\nwant %q", args, want)
	}
	count := len(h.lines)
	if err = run(t.Context()); err != nil || len(h.lines) != count {
		t.Fatalf("verified processor ran again: %v", err)
	}
	if _, err = os.Stat(filepath.Join(root, "launcher_profiles.json")); err != nil {
		t.Fatal(err)
	}
	steps[0].Outputs = nil
	steps[0].Args = []string{"--wait"}
	h = &processorLog{Handle: task.Nop(t.Context()), started: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	select {
	case <-h.started:
		cancel()
	case err := <-done:
		t.Fatalf("processor exited before logging: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestForgeLegacyProfile(t *testing.T) {
	b := forgeTestJar(t, map[string][]byte{"install_profile.json": []byte(`{"install":{"minecraft":"1.12.2","path":"test:forge:1","filePath":"universal.jar"},"versionInfo":{"mainClass":"legacy.Main","minecraftArguments":"--tweakClass legacy.Tweak","vendor":{"unknown":[1,2]}}}`)})
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	p, v, err := parseForgeProfile(z, "1.12.2", "local")
	if err != nil || v.InheritsFrom != "1.12.2" || v.ID != "local" || v.MinecraftArguments == "" || p.Install.FilePath != "universal.jar" {
		t.Fatalf("legacy profile: %+v, %v", v, err)
	}
	if _, _, err = parseForgeProfile(z, "1.20.1", "wrong"); err == nil {
		t.Fatal("accepted wrong parent")
	}
	var child struct {
		ID, InheritsFrom string
		Vendor           struct{ Unknown []int }
	}
	if err = json.Unmarshal(p.childJSON, &child); err != nil || child.ID != "local" || child.InheritsFrom != "1.12.2" || !slices.Equal(child.Vendor.Unknown, []int{1, 2}) {
		t.Fatalf("child JSON: %s, %v", p.childJSON, err)
	}
}

func TestForgeProcessorInputContainment(t *testing.T) {
	root := t.TempDir()
	temp := filepath.Join(root, "临时")
	if err := os.Mkdir(temp, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "data/client.lzma"
	b := forgeTestJar(t, map[string][]byte{name: []byte("client patch")})
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	profile := forgeProfile{Data: map[string]struct{ Client string }{"BINPATCH": {"/" + name}}, Processors: []forgeProcessor{{Jar: "example:tool:1", Args: []string{"{BINPATCH}"}}}}
	plan := func() ([]Processor, error) {
		return planForgeProcessors(t.Context(), &profile, z, root, filepath.Join(temp, "installer.jar"), temp, "1.20.1")
	}
	steps, err := plan()
	if err != nil || len(steps) != 1 {
		t.Fatalf("client steps %v: %v", steps, err)
	}
	input := steps[0].Args[0]
	rel, err := filepath.Rel(temp, input)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("input outside TempDir: %s", input)
	}
	contents, err := os.ReadFile(input)
	if err != nil || string(contents) != "client patch" {
		t.Fatalf("input = %q, %v", contents, err)
	}
	for _, name := range []string{"/../outside", "/data/../../outside", "/C:/outside", "/data\\..\\outside"} {
		profile.Data["BINPATCH"] = struct{ Client string }{name}
		if _, err := plan(); err == nil {
			t.Errorf("accepted installer entry %q", name)
		}
	}
}
