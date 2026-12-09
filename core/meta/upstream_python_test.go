// Test cases and fixtures under testdata/upstream_python/ are translated from
// JakobDev/minecraft-launcher-lib at commit 2eec8cd (tests/data/versions/ and
// tests/test_command.py, tests/test_natives.py),
// Copyright (c) 2019-2025, JakobDev and contributors, under the BSD 2-Clause
// License. See THIRD_PARTY_NOTICES.md.

package meta

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

func TestUpstreamPythonFeatureRules(t *testing.T) {
	root := filepath.Join("testdata", "upstream_python")
	repo, err := NewRepository(RepoConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}

	v, err := repo.Resolve(context.Background(), "test1")
	if err != nil {
		t.Fatalf("Resolve(test1): %v", err)
	}

	p := platform.Platform{OS: platform.Linux, Arch: platform.X86_64}

	collectGameArgs := func(f Features) []string {
		var out []string
		for _, arg := range v.Arguments.Game {
			if ArgumentAllows(arg, p, f) {
				out = append(out, arg.Value...)
			}
		}
		return out
	}

	// No features enabled: optional flags absent.
	base := collectGameArgs(nil)
	for _, flag := range []string{"--demo", "--width", "--quickPlayPath", "--quickPlaySingleplayer", "--quickPlayMultiplayer", "--quickPlayRealms"} {
		if slices.Contains(base, flag) {
			t.Errorf("base args unexpectedly contain %q", flag)
		}
	}

	// Demo enabled.
	if !slices.Contains(collectGameArgs(Features{FeatureDemoUser: true}), "--demo") {
		t.Error("expected --demo when is_demo_user=true")
	}

	// Custom resolution enabled.
	resArgs := collectGameArgs(Features{FeatureCustomResolution: true})
	if !slices.Contains(resArgs, "--width") || !slices.Contains(resArgs, "--height") {
		t.Errorf("expected --width and --height when has_custom_resolution=true: %v", resArgs)
	}

	// QuickPlay features enabled individually.
	qpChecks := []struct {
		feat string
		flag string
	}{
		{FeatureQuickPlaysSupport, "--quickPlayPath"},
		{FeatureQuickPlaySingleplayer, "--quickPlaySingleplayer"},
		{FeatureQuickPlayMultiplayer, "--quickPlayMultiplayer"},
		{FeatureQuickPlayRealms, "--quickPlayRealms"},
	}
	for _, qc := range qpChecks {
		args := collectGameArgs(Features{qc.feat: true})
		if !slices.Contains(args, qc.flag) {
			t.Errorf("expected %q when %s=true", qc.flag, qc.feat)
		}
	}
}

func TestUpstreamPythonEmptyArtifactPathFallback(t *testing.T) {
	// test2.json has downloads.artifact without a "path" field.
	root := filepath.Join("testdata", "upstream_python")
	repo, err := NewRepository(RepoConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}

	v, err := repo.Resolve(context.Background(), "test2")
	if err != nil {
		t.Fatalf("Resolve(test2): %v", err)
	}
	libs := SelectLibraries(v, platform.Platform{OS: platform.Linux, Arch: platform.X86_64})
	if len(libs) != 1 {
		t.Fatalf("got %d libs, want 1", len(libs))
	}
	want := "ca/weblite/java-objc-bridge/1.1/java-objc-bridge-1.1.jar"
	if libs[0].Path != want {
		t.Errorf("libs[0].Path = %q, want %q", libs[0].Path, want)
	}
}

func TestUpstreamPythonInheritance(t *testing.T) {
	// inherit.json inherits from test1.json.
	root := filepath.Join("testdata", "upstream_python")
	repo, err := NewRepository(RepoConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}

	v, err := repo.Resolve(context.Background(), "inherit")
	if err != nil {
		t.Fatalf("Resolve(inherit): %v", err)
	}

	// Libraries: child's icu4j first, then parent's java-objc-bridge and slf4j-api.
	wantLibs := []string{
		"com.ibm.icu:icu4j:71.1",
		"ca.weblite:java-objc-bridge:1.1",
		"org.slf4j:slf4j-api:2.0.1",
	}
	gotLibs := make([]string, len(v.Libraries))
	for i, l := range v.Libraries {
		gotLibs[i] = l.Name
	}
	if !slices.Equal(gotLibs, wantLibs) {
		t.Errorf("libraries = %v, want %v", gotLibs, wantLibs)
	}

	// Downloads map keeps parent's client URL (upstream A2 semantics).
	if got := v.Downloads["client"].URL; got != "minecraft-launcher-lib-test://client.txt" {
		t.Errorf("downloads.client.url = %q, want parent URL", got)
	}
}

func TestUpstreamPythonNativesAndInheritNatives(t *testing.T) {
	// natives.json has:
	//   - lwjgl-platform:2.9.0 with natives-windows-${arch}, natives-linux, natives-osx
	//   - lwjgl-platform:2.8.0 with empty natives {}
	//   - lwjgl-platform:2.9.1 with [{"action":"disallow","os":{"name":"windows"}}]
	// inherit-natives.json inherits from natives.json.
	root := filepath.Join("testdata", "upstream_python")
	repo, err := NewRepository(RepoConfig{Root: root})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"natives", "inherit-natives"} {
		t.Run(id, func(t *testing.T) {
			v, err := repo.Resolve(context.Background(), id)
			if err != nil {
				t.Fatalf("Resolve(%s): %v", id, err)
			}

			win64 := SelectLibraries(v, platform.Platform{OS: platform.Windows, Arch: platform.X86_64})
			if len(win64) != 2 {
				t.Fatalf("win64 got %d libs, want 2 (2.9.1 disallowed on windows)", len(win64))
			}
			if win64[0].NativeClassifier != "natives-windows-64" ||
				win64[0].NativePath != "org/lwjgl/lwjgl/lwjgl-platform/2.9.0/lwjgl-platform-2.9.0-natives-windows.jar" {
				t.Errorf("win64[0] = %+v", win64[0])
			}
			if win64[1].NativeClassifier != "" {
				t.Errorf("win64[1] empty natives should yield empty classifier, got %q", win64[1].NativeClassifier)
			}

			win32 := SelectLibraries(v, platform.Platform{OS: platform.Windows, Arch: platform.X86})
			if len(win32) != 2 || win32[0].NativeClassifier != "natives-windows-32" {
				t.Errorf("win32 = %+v", win32)
			}

			linux := SelectLibraries(v, platform.Platform{OS: platform.Linux, Arch: platform.X86_64})
			if len(linux) != 3 {
				t.Fatalf("linux got %d libs, want 3 (2.9.1 allowed on linux)", len(linux))
			}
			if linux[0].NativeClassifier != "natives-linux" {
				t.Errorf("linux[0].NativeClassifier = %q, want natives-linux", linux[0].NativeClassifier)
			}

			mac := SelectLibraries(v, platform.Platform{OS: platform.MacOS, Arch: platform.ARM64})
			if len(mac) != 3 || mac[0].NativeClassifier != "natives-osx" {
				t.Errorf("mac = %+v", mac)
			}
		})
	}
}
