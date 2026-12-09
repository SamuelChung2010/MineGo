package java

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

func TestParseMajor(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"1.8.0_412", 8},
		{"1.8.0_51-b16", 8},
		{"1.8", 8},
		{"1.7.0_80", 7},
		{"8u51-cacert462b08", 8},
		{"8u202", 8},
		{"16.0.1.9.1", 16},
		{"17.0.21.1-1", 17},
		{"21.0.8", 21},
		{"21", 21},
		{"21-ea", 21},
		{"25.0.5.1-1", 25},
		{"", 0},
		{"1", 0},
		{"not-a-version", 0},
		{"0.0.0", 0},
	}
	for _, tc := range cases {
		if got := ParseMajor(tc.in); got != tc.want {
			t.Errorf("ParseMajor(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseArch(t *testing.T) {
	cases := []struct {
		in   string
		want platform.Arch
	}{
		{"x86_64", platform.X86_64},
		{"amd64", platform.X86_64},
		{"X64", platform.X86_64},
		{"x86-64", platform.X86_64},
		{"aarch64", platform.ARM64},
		{"arm64", platform.ARM64},
		{"x86", platform.X86},
		{"i386", platform.X86},
		{"i586", platform.X86},
		{"i686", platform.X86},
		{"386", platform.X86},
		{"sparc", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := ParseArch(tc.in); got != tc.want {
			t.Errorf("ParseArch(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCompareVersion(t *testing.T) {
	if CompareVersion("21.0.8", "21.0.2") <= 0 {
		t.Error("expected 21.0.8 > 21.0.2")
	}
	if CompareVersion("21.0.10", "21.0.8") <= 0 {
		t.Error("expected 21.0.10 > 21.0.8")
	}
	if CompareVersion("1.8.0_451", "1.8.0_51") <= 0 {
		t.Error("expected 1.8.0_451 > 1.8.0_51")
	}
	if CompareVersion("17.0.1", "17.0.1") != 0 {
		t.Error("expected 17.0.1 == 17.0.1")
	}
}

func TestRequirementFor(t *testing.T) {
	win64 := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}

	// Missing javaVersion (audit T21) defaults to Java 8 / jre-legacy.
	def := RequirementFor(0, "", win64)
	if def.Major != 8 || def.Component != "jre-legacy" || def.Platform != win64 {
		t.Errorf("RequirementFor(0, \"\", win64) = %+v, want Major=8 Component=jre-legacy", def)
	}

	// Explicit javaVersion preserved.
	r21 := RequirementFor(21, "java-runtime-delta", win64)
	if r21.Major != 21 || r21.Component != "java-runtime-delta" || r21.Platform != win64 {
		t.Errorf("RequirementFor(21, ...) = %+v", r21)
	}

	// Explicit major with empty component stays empty for provider resolution.
	r17 := RequirementFor(17, "", win64)
	if r17.Major != 17 || r17.Component != "" {
		t.Errorf("RequirementFor(17, \"\", ...) = %+v", r17)
	}
}

func TestParseRelease(t *testing.T) {
	data := []byte("IMPLEMENTOR=\"Eclipse Adoptium\"\r\nJAVA_VERSION=\"21.0.8\"\r\nOS_ARCH=\"x86_64\"\r\n")
	ver, major, arch, vendor := parseRelease(data)
	if ver != "21.0.8" || major != 21 || arch != platform.X86_64 || vendor != "Eclipse Adoptium" {
		t.Fatalf("parseRelease = (%q, %d, %q, %q)", ver, major, arch, vendor)
	}
}

func TestParseProbeOutput(t *testing.T) {
	out64 := `Property settings:
    java.home = C:\Program Files\Java\jdk-21
    java.vendor = Oracle Corporation
    java.version = 21.0.8
    os.arch = amd64
    sun.arch.data.model = 64

openjdk version "21.0.8" 2025-07-15
OpenJDK 64-Bit Server VM (build 21.0.8+12, mixed mode)
`
	ver, major, arch, vendor, home, ok := parseProbeOutput(out64)
	if !ok || ver != "21.0.8" || major != 21 || arch != platform.X86_64 || vendor != "Oracle Corporation" || home != `C:\Program Files\Java\jdk-21` {
		t.Fatalf("64-bit probe = (%q, %d, %q, %q, %q, %v)", ver, major, arch, vendor, home, ok)
	}

	out32 := `Property settings:
    java.vendor = Oracle Corporation
    java.version = 1.8.0_412
    os.arch = x86
    sun.arch.data.model = 32

java version "1.8.0_412"
Java HotSpot(TM) Client VM (build 25.412-b08, mixed mode)
`
	ver, major, arch, _, _, ok = parseProbeOutput(out32)
	if !ok || ver != "1.8.0_412" || major != 8 || arch != platform.X86 {
		t.Fatalf("32-bit probe = (%q, %d, %q, %v)", ver, major, arch, ok)
	}

	if _, _, _, _, _, ok := parseProbeOutput("Python 3.14.0\n"); ok {
		t.Fatal("expected non-Java output to fail parsing")
	}
}
