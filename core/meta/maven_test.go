package meta

import (
	"errors"
	"testing"
)

func TestMavenPath(t *testing.T) {
	tests := []struct {
		coord string
		want  string
	}{
		{
			coord: "org.lwjgl:lwjgl:3.3.1",
			want:  "org/lwjgl/lwjgl/3.3.1/lwjgl-3.3.1.jar",
		},
		{
			coord: "org.lwjgl:lwjgl:3.3.1:natives-windows-arm64",
			want:  "org/lwjgl/lwjgl/3.3.1/lwjgl-3.3.1-natives-windows-arm64.jar",
		},
		{
			coord: "net.minecraft:client:1.20.1-20230612.114412:mappings@txt",
			want:  "net/minecraft/client/1.20.1-20230612.114412/client-1.20.1-20230612.114412-mappings.txt",
		},
		{
			coord: "net.minecraftforge:forge:1.20.1-47.4.29@zip",
			want:  "net/minecraftforge/forge/1.20.1-47.4.29/forge-1.20.1-47.4.29.zip",
		},
		{
			coord: "net.minecraftforge:mergetool:1.1.5:api",
			want:  "net/minecraftforge/mergetool/1.1.5/mergetool-1.1.5-api.jar",
		},
	}

	for _, tc := range tests {
		got, err := MavenPath(tc.coord)
		if err != nil {
			t.Errorf("MavenPath(%q) unexpected error: %v", tc.coord, err)
			continue
		}
		if got != tc.want {
			t.Errorf("MavenPath(%q) = %q, want %q", tc.coord, got, tc.want)
		}
	}
}

func TestParseMavenRejectsInvalid(t *testing.T) {
	bad := []string{
		"",
		"group:artifact",
		"group:artifact:1.0:cls:extra",
		":artifact:1.0",
		"group::1.0",
		"group:artifact:",
		"group:artifact:1.0:",
		"group:artifact:1.0@",
		"group:artifact:1.0@jar@zip",
		"../evil:artifact:1.0",
		"org..evil:artifact:1.0",
		"org.example:../evil:1.0",
		"org.example:art:1.0/../../etc",
		"org.example:art:1.0:cls\\evil",
		"org.example:art:1.0@../sh",
	}

	for _, coord := range bad {
		if got, err := ParseMaven(coord); err == nil {
			t.Errorf("ParseMaven(%q) = %+v, want error", coord, got)
		} else if !errors.Is(err, ErrInvalidMavenCoord) {
			t.Errorf("ParseMaven(%q) error = %v, want ErrInvalidMavenCoord", coord, err)
		}
	}
}

func TestLibraryKey(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"org.ow2.asm:asm:9.7.1", "org.ow2.asm:asm"},
		{"org.lwjgl:lwjgl:3.3.1:natives-windows", "org.lwjgl:lwjgl:3.3.1"},
		{"single", "single"},
	}
	for _, tc := range tests {
		if got := LibraryKey(tc.in); got != tc.want {
			t.Errorf("LibraryKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
