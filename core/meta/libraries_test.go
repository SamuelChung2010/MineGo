package meta

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

func TestNativeClassifier(t *testing.T) {
	lib := Library{
		Name: "org.lwjgl.lwjgl:lwjgl-platform:2.9.0",
		Natives: map[string]string{
			"linux":   "natives-linux",
			"osx":     "natives-osx",
			"windows": "natives-windows-${arch}",
		},
	}

	tests := []struct {
		plat platform.Platform
		want string
	}{
		{platform.Platform{OS: platform.Windows, Arch: platform.X86_64}, "natives-windows-64"},
		{platform.Platform{OS: platform.Windows, Arch: platform.ARM64}, "natives-windows-64"},
		{platform.Platform{OS: platform.Windows, Arch: platform.X86}, "natives-windows-32"},
		{platform.Platform{OS: platform.MacOS, Arch: platform.X86_64}, "natives-osx"},
		{platform.Platform{OS: platform.MacOS, Arch: platform.ARM64}, "natives-osx"},
		{platform.Platform{OS: platform.Linux, Arch: platform.X86_64}, "natives-linux"},
		{platform.Platform{OS: platform.Linux, Arch: platform.ARM64}, "natives-linux"},
	}

	for _, tc := range tests {
		if got := NativeClassifier(lib, tc.plat); got != tc.want {
			t.Errorf("NativeClassifier(%s) = %q, want %q", tc.plat, got, tc.want)
		}
	}

	// Disallowed by rules returns "".
	restricted := Library{
		Name:    "org.lwjgl.lwjgl:lwjgl-platform:2.9.2",
		Rules:   []Rule{{Action: "allow", OS: &OSRule{Name: "osx"}}},
		Natives: map[string]string{"osx": "natives-osx", "windows": "natives-windows"},
	}
	if got := NativeClassifier(restricted, platform.Platform{OS: platform.Windows, Arch: platform.X86_64}); got != "" {
		t.Errorf("disallowed library returned classifier %q, want empty", got)
	}
}

func TestSelectLibraries(t *testing.T) {
	v := &ClientJSON{
		ID: "test",
		Libraries: []Library{
			// 1. Cross-platform artifact with empty Path (fallback to MavenPath).
			{
				Name: "ca.weblite:java-objc-bridge:1.1",
				Downloads: &LibraryDownloads{
					Artifact: &LibraryArtifact{
						URL:  "https://example.invalid/bridge.jar",
						SHA1: "aaa",
						Size: 10,
					},
				},
			},
			// 2. Old-style natives-only entry (Artifact == nil, Classifiers present).
			{
				Name: "org.lwjgl.lwjgl:lwjgl-platform:2.9.0",
				Natives: map[string]string{
					"windows": "natives-windows-${arch}",
					"linux":   "natives-linux",
				},
				Downloads: &LibraryDownloads{
					Classifiers: map[string]LibraryArtifact{
						"natives-windows-64": {
							Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.0/lwjgl-platform-2.9.0-natives-windows.jar",
							URL:  "https://example.invalid/win64.jar",
							SHA1: "bbb",
							Size: 20,
						},
						"natives-windows-32": {
							Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.0/lwjgl-platform-2.9.0-natives-windows-32.jar",
							URL:  "https://example.invalid/win32.jar",
							SHA1: "ccc",
							Size: 21,
						},
					},
				},
			},
			// 3. ARM64-only rule.
			{
				Name:  "org.example:arm64-only:1.0",
				Rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "arm64"}}},
			},
			// 4. Loader Maven-only library (Downloads == nil, custom URL).
			{
				Name: "net.fabricmc:fabric-loader:0.20.1",
				URL:  "https://maven.fabricmc.net/",
			},
			// 5. Legacy native without Downloads (fallback NativePath).
			{
				Name:    "org.example:custom-native:1.0",
				Natives: map[string]string{"linux": "natives-linux"},
			},
		},
	}

	winARM64 := SelectLibraries(v, platform.Platform{OS: platform.Windows, Arch: platform.ARM64})
	if len(winARM64) != 5 {
		t.Fatalf("winARM64 selected %d libraries, want 5", len(winARM64))
	}
	if winARM64[0].Path != "ca/weblite/java-objc-bridge/1.1/java-objc-bridge-1.1.jar" || winARM64[0].Artifact == nil {
		t.Errorf("lib[0]: %+v", winARM64[0])
	}
	if winARM64[1].Artifact != nil {
		t.Errorf("lib[1] natives-only should have nil Artifact: %+v", winARM64[1].Artifact)
	}
	if winARM64[1].NativeClassifier != "natives-windows-64" ||
		winARM64[1].NativePath != "org/lwjgl/lwjgl/lwjgl-platform/2.9.0/lwjgl-platform-2.9.0-natives-windows.jar" ||
		winARM64[1].NativeArtifact == nil {
		t.Errorf("lib[1] native: %+v", winARM64[1])
	}
	if winARM64[2].Library.Name != "org.example:arm64-only:1.0" {
		t.Errorf("lib[2]: %+v", winARM64[2])
	}
	if winARM64[3].Path != "net/fabricmc/fabric-loader/0.20.1/fabric-loader-0.20.1.jar" || winARM64[3].Artifact != nil {
		t.Errorf("lib[3]: %+v", winARM64[3])
	}

	winX86 := SelectLibraries(v, platform.Platform{OS: platform.Windows, Arch: platform.X86})
	if len(winX86) != 4 {
		t.Fatalf("winX86 selected %d libraries, want 4 (arm64-only excluded)", len(winX86))
	}
	if winX86[1].NativeClassifier != "natives-windows-32" ||
		winX86[1].NativePath != "org/lwjgl/lwjgl/lwjgl-platform/2.9.0/lwjgl-platform-2.9.0-natives-windows-32.jar" {
		t.Errorf("winX86 lib[1]: %+v", winX86[1])
	}

	linuxX64 := SelectLibraries(v, platform.Platform{OS: platform.Linux, Arch: platform.X86_64})
	if len(linuxX64) != 4 {
		t.Fatalf("linuxX64 selected %d libraries, want 4", len(linuxX64))
	}
	if linuxX64[3].NativeClassifier != "natives-linux" ||
		linuxX64[3].NativePath != "org/example/custom-native/1.0/custom-native-1.0-natives-linux.jar" {
		t.Errorf("linuxX64 fallback native: %+v", linuxX64[3])
	}
}

func TestSelectLibrariesRejectsUnsafeJSONPaths(t *testing.T) {
	v := &ClientJSON{
		ID: "unsafe",
		Libraries: []Library{
			{
				Name:    "org.example:safe:1.0",
				Natives: map[string]string{"windows": "natives-windows"},
				Downloads: &LibraryDownloads{
					Artifact: &LibraryArtifact{
						Path: "../../escape.jar",
						URL:  "https://example.invalid/a.jar",
					},
					Classifiers: map[string]LibraryArtifact{
						"natives-windows": {
							Path: "/abs/evil.jar",
							URL:  "https://example.invalid/n.jar",
						},
					},
				},
			},
		},
	}

	libs := SelectLibraries(v, platform.Platform{OS: platform.Windows, Arch: platform.X86_64})
	if len(libs) != 1 {
		t.Fatalf("got %d libs, want 1", len(libs))
	}
	if libs[0].Path != "org/example/safe/1.0/safe-1.0.jar" {
		t.Errorf("unsafe Artifact.Path was not rejected: got %q", libs[0].Path)
	}
	if libs[0].NativePath != "org/example/safe/1.0/safe-1.0-natives-windows.jar" {
		t.Errorf("unsafe Classifier.Path was not rejected: got %q", libs[0].NativePath)
	}
}
