package modloader

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
)

// fabricASM is a library as Fabric's loader profile gives it: the checksum
// and size at the top level, where meta.Library does not read them.
const fabricASM = `{"name":"org.ow2.asm:asm:9.10.1","url":"https://maven.fabricmc.net/",` +
	`"md5":"9cb72080438acf27f2607002e1444a7b","sha1":"ada2141c0cc52ee8f5c48cd5fa4ce0e794f22236","size":126151}`

// profileLibrary decodes a loader profile's library the way a Provider does
// before calling NormalizeLibrary.
func profileLibrary(t *testing.T, raw string) (meta.Library, string, int64) {
	t.Helper()
	var entry struct {
		meta.Library
		SHA1 string `json:"sha1"`
		Size int64  `json:"size"`
	}
	if err := json.Unmarshal([]byte(raw), &entry); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return entry.Library, entry.SHA1, entry.Size
}

func TestNormalizeLibraryKeepsFabricChecksum(t *testing.T) {
	var plain meta.Library
	if err := json.Unmarshal([]byte(fabricASM), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.Downloads != nil {
		t.Fatalf("meta.Library read top-level fields: %+v", plain.Downloads)
	}

	lib, sha1, size := profileLibrary(t, fabricASM)
	norm, err := NormalizeLibrary(lib, sha1, size)
	if err != nil {
		t.Fatal(err)
	}
	if lib.Downloads != nil {
		t.Error("NormalizeLibrary modified its argument")
	}
	want := meta.LibraryArtifact{
		Path: "org/ow2/asm/asm/9.10.1/asm-9.10.1.jar",
		URL:  "https://maven.fabricmc.net/org/ow2/asm/asm/9.10.1/asm-9.10.1.jar",
		SHA1: "ada2141c0cc52ee8f5c48cd5fa4ce0e794f22236",
		Size: 126151,
	}
	if norm.Downloads == nil || norm.Downloads.Artifact == nil || *norm.Downloads.Artifact != want {
		t.Fatalf("normalized downloads = %+v, want artifact %+v", norm.Downloads, want)
	}

	// The pipeline writes the library into the loader's version JSON and
	// plans the download from the version merged with vanilla's: the digest
	// and size must reach meta.SelectLibraries, which core/install plans from.
	child, err := json.Marshal(map[string]any{
		"id":           "1.21.4-fabric-0.16.10",
		"inheritsFrom": "1.21.4",
		"mainClass":    "net.fabricmc.loader.impl.launch.knot.KnotClient",
		"libraries":    []meta.Library{norm},
	})
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]string{
		"1.21.4-fabric-0.16.10": string(child),
		"1.21.4": `{"id":"1.21.4","mainClass":"net.minecraft.client.main.Main","libraries":[{"name":"com.mojang:brigadier:1.3.10",` +
			`"downloads":{"artifact":{"path":"com/mojang/brigadier/1.3.10/brigadier-1.3.10.jar",` +
			`"url":"https://libraries.minecraft.net/com/mojang/brigadier/1.3.10/brigadier-1.3.10.jar",` +
			`"sha1":"0123456789abcdef0123456789abcdef01234567","size":78000}}}]}`,
	}
	merged, err := meta.ResolveInheritance(context.Background(), "1.21.4-fabric-0.16.10", func(_ context.Context, id string) (map[string]any, error) {
		doc, ok := docs[id]
		if !ok {
			return nil, fmt.Errorf("no version %q", id)
		}
		var m map[string]any
		return m, json.Unmarshal([]byte(doc), &m)
	})
	if err != nil {
		t.Fatal(err)
	}
	selected := meta.SelectLibraries(merged, platform.Platform{OS: platform.Windows, Arch: platform.X86_64})
	if len(selected) != 2 || selected[0].Library.Name != "org.ow2.asm:asm:9.10.1" {
		t.Fatalf("selected libraries = %+v, want ASM then brigadier", selected)
	}
	if a := selected[0].Artifact; a == nil || *a != want || selected[0].Path != want.Path {
		t.Errorf("planned ASM = path %q artifact %+v, want %+v", selected[0].Path, a, want)
	}
}

func TestNormalizeLibrary(t *testing.T) {
	const asmSHA1 = "ada2141c0cc52ee8f5c48cd5fa4ce0e794f22236"
	for _, tc := range []struct {
		name     string
		lib      meta.Library
		sha1     string
		size     int64
		wantPath string
		wantURL  string
		wantSHA1 string
	}{
		{
			name:     "quilt names only the repository",
			lib:      meta.Library{Name: "org.quiltmc:quilt-loader:0.28.0", URL: "https://maven.quiltmc.org/repository/release"},
			wantPath: "org/quiltmc/quilt-loader/0.28.0/quilt-loader-0.28.0.jar",
			wantURL:  "https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-loader/0.28.0/quilt-loader-0.28.0.jar",
		},
		{
			name:     "no repository means Mojang's",
			lib:      meta.Library{Name: "net.minecraft:launchwrapper:1.12"},
			sha1:     "ADA2141C0CC52EE8F5C48CD5FA4CE0E794F22236",
			size:     32999,
			wantPath: "net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar",
			wantURL:  "https://libraries.minecraft.net/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar",
			wantSHA1: asmSHA1,
		},
		{
			name:     "version with a plus",
			lib:      meta.Library{Name: "net.fabricmc:sponge-mixin:0.17.5+mixin.0.8.7", URL: "https://maven.fabricmc.net/"},
			wantPath: "net/fabricmc/sponge-mixin/0.17.5+mixin.0.8.7/sponge-mixin-0.17.5+mixin.0.8.7.jar",
			wantURL:  "https://maven.fabricmc.net/net/fabricmc/sponge-mixin/0.17.5+mixin.0.8.7/sponge-mixin-0.17.5+mixin.0.8.7.jar",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeLibrary(tc.lib, tc.sha1, tc.size)
			if err != nil {
				t.Fatal(err)
			}
			want := meta.LibraryArtifact{Path: tc.wantPath, URL: tc.wantURL, SHA1: tc.wantSHA1, Size: tc.size}
			if got.Downloads == nil || got.Downloads.Artifact == nil || *got.Downloads.Artifact != want {
				t.Errorf("downloads = %+v, want artifact %+v", got.Downloads, want)
			}
			if got.Name != tc.lib.Name || got.URL != tc.lib.URL {
				t.Errorf("name/url changed: %+v", got)
			}
		})
	}

	// A library that has downloads already, even natives only, keeps them.
	natives := meta.Library{
		Name:      "org.lwjgl.lwjgl:lwjgl-platform:2.9.4-nightly-20150209",
		Downloads: &meta.LibraryDownloads{Classifiers: map[string]meta.LibraryArtifact{"natives-windows": {Path: "a.jar"}}},
		Natives:   map[string]string{"windows": "natives-windows"},
	}
	if got, err := NormalizeLibrary(natives, asmSHA1, 1); err != nil || got.Downloads != natives.Downloads {
		t.Errorf("natives-only library = %+v, %v; want it unchanged", got.Downloads, err)
	}

	for _, tc := range []struct {
		name string
		lib  meta.Library
		sha1 string
		size int64
	}{
		{"not a coordinate", meta.Library{Name: "asm", URL: "https://maven.fabricmc.net/"}, "", 0},
		{"http", meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: "http://maven.fabricmc.net/"}, "", 0},
		{"credentials", meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: "https://user:secret@maven.example/"}, "", 0},
		{"query", meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: "https://maven.example/?x=1"}, "", 0},
		{"empty query", meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: "https://maven.example/?"}, "", 0},
		{"fragment", meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: "https://maven.example/#x"}, "", 0},
		{"relative", meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: "maven/"}, "", 0},
		{"short sha1", meta.Library{Name: "org.ow2.asm:asm:9.10.1"}, asmSHA1[:39], 0},
		{"not hex", meta.Library{Name: "org.ow2.asm:asm:9.10.1"}, "zz" + asmSHA1[2:], 0},
		{"negative size", meta.Library{Name: "org.ow2.asm:asm:9.10.1"}, asmSHA1, -1},
	} {
		if got, err := NormalizeLibrary(tc.lib, tc.sha1, tc.size); err == nil {
			t.Errorf("%s: NormalizeLibrary succeeded: %+v", tc.name, got.Downloads)
		}
	}
}

// Install errors reach the task's ErrorInfo, so a rejected repository URL
// must not show what its user info, query or fragment may hold.
func TestNormalizeLibraryErrorHidesRepositoryURL(t *testing.T) {
	for _, repo := range []string{
		"https://alice:PASSWORD7@maven.example/releases?token=QUERY7#FRAGMENT7",
		"http://maven.example/releases?token=QUERY7",
		"https://maven.example/releases?token=QUERY7",
		"https://maven.example/releases#FRAGMENT7",
		"https://alice:PASSWORD7@maven.example/releases",
		"https://maven.example/%zz?token=QUERY7", // does not parse
	} {
		_, err := NormalizeLibrary(meta.Library{Name: "org.ow2.asm:asm:9.10.1", URL: repo}, "", 0)
		if err == nil {
			t.Errorf("repository %q accepted", repo)
			continue
		}
		for _, secret := range []string{"alice", "PASSWORD7", "QUERY7", "FRAGMENT7", "maven.example"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error for %q shows %q: %v", repo, secret, err)
			}
		}
	}
}
