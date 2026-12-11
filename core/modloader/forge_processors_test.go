package modloader

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// ForgeTestJar builds installer and processor fixtures for package and public-API tests.
func ForgeTestJar(t *testing.T, entries map[string][]byte) []byte {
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

func TestForgeProcessorPlan(t *testing.T) {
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
	hash := fmt.Sprintf("%x", sha1.Sum([]byte("patched")))
	profileJSON := fmt.Sprintf(`{"minecraft":"1.20.1","json":"/version.json",
 "data":{"BINPATCH":{"client":"/data/client.lzma"},"OUT_SHA":{"client":"'%s'"}},
 "processors":[{"sides":["server"],"jar":"missing"},{"jar":"test:proc:1","classpath":["test:lib:2"],
 "args":["{ROOT}","{LIBRARY_DIR}","{MINECRAFT_VERSION}","{MINECRAFT_JAR}","{SIDE}","{BINPATCH}","{INSTALLER}","[test:mappings:1@txt]","{ROOT}/out.jar"],"outputs":{"{ROOT}/out.jar":"{OUT_SHA}"}}]}`, hash)
	installer := filepath.Join(dir, "安装器.jar")
	if err = os.WriteFile(installer, ForgeTestJar(t, map[string][]byte{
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
	steps, err := planForgeProcessors(t.Context(), profile, &z.Reader, root, installer, temp, "1.20.1")
	if err != nil || len(steps) != 1 {
		t.Fatalf("steps: %+v, %v", steps, err)
	}
	step := steps[0]
	lib, _ := forgeLibrary(root, "test:lib:2")
	mapping, _ := forgeLibrary(root, "test:mappings:1@txt")
	want := []string{root, filepath.Join(root, "libraries"), "1.20.1", filepath.Join(root, "versions", "1.20.1", "1.20.1.jar"), "client", filepath.Join(temp, "processor-data", "data", "client.lzma"), installer, mapping, root + "/out.jar"}
	if step.Jar != procJar || !slices.Equal(step.Classpath, []string{lib}) || !slices.Equal(step.Args, want) || step.Outputs[filepath.Join(root, "out.jar")] != hash {
		t.Fatalf("processor plan: %+v", step)
	}
}

func TestForgeLegacyProfile(t *testing.T) {
	b := ForgeTestJar(t, map[string][]byte{"install_profile.json": []byte(`{"install":{"minecraft":"1.12.2","path":"test:forge:1","filePath":"universal.jar"},"versionInfo":{"mainClass":"legacy.Main","minecraftArguments":"--tweakClass legacy.Tweak","vendor":{"unknown":[1,2]}}}`)})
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
	b := ForgeTestJar(t, map[string][]byte{name: []byte("client patch")})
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
