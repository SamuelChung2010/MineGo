package platform

import (
	"runtime"
	"testing"
)

func TestFromGo(t *testing.T) {
	tests := []struct {
		goos, goarch string
		want         Platform
		sep, exe     string
	}{
		{"windows", "amd64", Platform{OS: Windows, Arch: X86_64}, ";", ".exe"},
		{"windows", "arm64", Platform{OS: Windows, Arch: ARM64}, ";", ".exe"},
		{"darwin", "arm64", Platform{OS: MacOS, Arch: ARM64}, ":", ""},
		{"darwin", "amd64", Platform{OS: MacOS, Arch: X86_64}, ":", ""},
		{"linux", "amd64", Platform{OS: Linux, Arch: X86_64}, ":", ""},
		{"linux", "386", Platform{OS: Linux, Arch: X86}, ":", ""},
	}
	for _, tc := range tests {
		got, err := FromGo(tc.goos, tc.goarch)
		if err != nil {
			t.Fatalf("FromGo(%q, %q): %v", tc.goos, tc.goarch, err)
		}
		if got != tc.want {
			t.Errorf("FromGo(%q, %q) = %+v, want %+v", tc.goos, tc.goarch, got, tc.want)
		}
		if got.GOOS() != tc.goos || got.GOARCH() != tc.goarch {
			t.Errorf("%v maps back to %s/%s, want %s/%s", got, got.GOOS(), got.GOARCH(), tc.goos, tc.goarch)
		}
		if got.ClasspathSeparator() != tc.sep || got.ExecutableSuffix() != tc.exe {
			t.Errorf("%v: separator %q suffix %q", got, got.ClasspathSeparator(), got.ExecutableSuffix())
		}
	}
}

func TestFromGoUnsupported(t *testing.T) {
	for _, c := range [][2]string{{"plan9", "amd64"}, {"linux", "riscv64"}} {
		if _, err := FromGo(c[0], c[1]); err == nil {
			t.Errorf("FromGo(%q, %q) returned no error", c[0], c[1])
		}
	}
}

func TestCurrent(t *testing.T) {
	p := Current()
	if p.GOOS() != runtime.GOOS || p.GOARCH() != runtime.GOARCH {
		t.Errorf("Current() = %v, runtime is %s/%s", p, runtime.GOOS, runtime.GOARCH)
	}
	if got := (Platform{OS: Windows, Arch: X86_64}).String(); got != "windows-x86_64" {
		t.Errorf("String() = %q", got)
	}
}
