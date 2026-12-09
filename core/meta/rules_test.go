package meta

import (
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

func allSixDesktopPlatforms() []platform.Platform {
	return []platform.Platform{
		{OS: platform.Windows, Arch: platform.X86_64, OSVersion: "10.0.26300"},
		{OS: platform.Windows, Arch: platform.ARM64, OSVersion: "10.0.26300"},
		{OS: platform.MacOS, Arch: platform.X86_64},
		{OS: platform.MacOS, Arch: platform.ARM64},
		{OS: platform.Linux, Arch: platform.X86_64, OSVersion: "6.8.0-45-generic"},
		{OS: platform.Linux, Arch: platform.ARM64, OSVersion: "6.8.0-45-generic"},
	}
}

func TestRulesAllowMatrix(t *testing.T) {
	winX64 := platform.Platform{OS: platform.Windows, Arch: platform.X86_64, OSVersion: "10.0.26300"}
	winARM64 := platform.Platform{OS: platform.Windows, Arch: platform.ARM64, OSVersion: "10.0.26300"}
	winX86 := platform.Platform{OS: platform.Windows, Arch: platform.X86, OSVersion: "6.1.7601"}
	macX64 := platform.Platform{OS: platform.MacOS, Arch: platform.X86_64}
	macARM64 := platform.Platform{OS: platform.MacOS, Arch: platform.ARM64}
	linuxX64 := platform.Platform{OS: platform.Linux, Arch: platform.X86_64, OSVersion: "6.8.0"}
	linuxARM64 := platform.Platform{OS: platform.Linux, Arch: platform.ARM64, OSVersion: "6.8.0"}

	tests := []struct {
		name     string
		rules    []Rule
		plat     platform.Platform
		features Features
		want     bool
	}{
		{
			name:  "empty rules allow any platform",
			rules: nil,
			plat:  macARM64,
			want:  true,
		},
		{
			name:  "allow osx matches macOS x64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "osx"}}},
			plat:  macX64,
			want:  true,
		},
		{
			name:  "allow osx matches macOS arm64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "osx"}}},
			plat:  macARM64,
			want:  true,
		},
		{
			name:  "allow osx rejects windows",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "osx"}}},
			plat:  winX64,
			want:  false,
		},
		{
			name:  "allow osx rejects linux",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "osx"}}},
			plat:  linuxARM64,
			want:  false,
		},
		{
			name: "allow all disallow osx allows windows",
			rules: []Rule{
				{Action: "allow"},
				{Action: "disallow", OS: &OSRule{Name: "osx"}},
			},
			plat: winARM64,
			want: true,
		},
		{
			name: "allow all disallow osx rejects macOS",
			rules: []Rule{
				{Action: "allow"},
				{Action: "disallow", OS: &OSRule{Name: "osx"}},
			},
			plat: macARM64,
			want: false,
		},
		{
			name:  "disallow-only windows allows linux",
			rules: []Rule{{Action: "disallow", OS: &OSRule{Name: "windows"}}},
			plat:  linuxX64,
			want:  true,
		},
		{
			name:  "disallow-only windows rejects windows",
			rules: []Rule{{Action: "disallow", OS: &OSRule{Name: "windows"}}},
			plat:  winX64,
			want:  false,
		},
		{
			name: "multi-allow matches either linux or osx",
			rules: []Rule{
				{Action: "allow", OS: &OSRule{Name: "linux"}},
				{Action: "allow", OS: &OSRule{Name: "osx"}},
			},
			plat: macARM64,
			want: true,
		},
		{
			name: "multi-allow rejects windows",
			rules: []Rule{
				{Action: "allow", OS: &OSRule{Name: "linux"}},
				{Action: "allow", OS: &OSRule{Name: "osx"}},
			},
			plat: winX64,
			want: false,
		},
		{
			name:  "unknown os name does not match",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "solaris"}}},
			plat:  linuxX64,
			want:  false,
		},
		{
			name:  "arch x86 matches 32-bit x86",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "x86"}}},
			plat:  winX86,
			want:  true,
		},
		{
			name:  "arch x86 rejects x86_64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "x86"}}},
			plat:  winX64,
			want:  false,
		},
		{
			name:  "arch x86 rejects arm64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "x86"}}},
			plat:  macARM64,
			want:  false,
		},
		{
			name:  "arch arm64 matches arm64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "arm64"}}},
			plat:  winARM64,
			want:  true,
		},
		{
			name:  "arch aarch64 alias matches arm64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "aarch64"}}},
			plat:  linuxARM64,
			want:  true,
		},
		{
			name:  "arch arm64 rejects x86_64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "arm64"}}},
			plat:  linuxX64,
			want:  false,
		},
		{
			name:  "arch amd64 alias matches x86_64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "amd64"}}},
			plat:  winX64,
			want:  true,
		},
		{
			name:  "arch riscv64 rejects arm64",
			rules: []Rule{{Action: "allow", OS: &OSRule{Arch: "riscv64"}}},
			plat:  linuxARM64,
			want:  false,
		},
		{
			name:  "os version regex matches Windows 10/11",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "windows", Version: `^10\.`}}},
			plat:  winX64,
			want:  true,
		},
		{
			name:  "os version regex rejects Windows 7",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "windows", Version: `^10\.`}}},
			plat:  winX86,
			want:  false,
		},
		{
			name:  "os version regex rejects unknown empty version",
			rules: []Rule{{Action: "allow", OS: &OSRule{Name: "windows", Version: `^10\.`}}},
			plat:  platform.Platform{OS: platform.Windows, Arch: platform.X86_64},
			want:  false,
		},
		{
			name:  "os version regex is start-anchored like re.match",
			rules: []Rule{{Action: "allow", OS: &OSRule{Version: `0\.26300`}}},
			plat:  winX64,
			want:  false,
		},
		{
			name:  "invalid os version regex returns false",
			rules: []Rule{{Action: "allow", OS: &OSRule{Version: `[invalid`}}},
			plat:  winX64,
			want:  false,
		},
		{
			name:     "feature is_demo_user enabled",
			rules:    []Rule{{Action: "allow", Features: map[string]bool{FeatureDemoUser: true}}},
			plat:     winX64,
			features: Features{FeatureDemoUser: true},
			want:     true,
		},
		{
			name:     "feature is_demo_user absent",
			rules:    []Rule{{Action: "allow", Features: map[string]bool{FeatureDemoUser: true}}},
			plat:     winX64,
			features: nil,
			want:     false,
		},
		{
			name:     "feature has_custom_resolution enabled",
			rules:    []Rule{{Action: "allow", Features: map[string]bool{FeatureCustomResolution: true}}},
			plat:     macARM64,
			features: Features{FeatureCustomResolution: true},
			want:     true,
		},
		{
			name:     "feature explicitly requiring false",
			rules:    []Rule{{Action: "allow", Features: map[string]bool{FeatureDemoUser: false}}},
			plat:     linuxX64,
			features: Features{FeatureDemoUser: false},
			want:     true,
		},
		{
			name:     "feature explicitly requiring false rejects true",
			rules:    []Rule{{Action: "allow", Features: map[string]bool{FeatureDemoUser: false}}},
			plat:     linuxX64,
			features: Features{FeatureDemoUser: true},
			want:     false,
		},
		{
			name:     "quickplay feature enabled",
			rules:    []Rule{{Action: "allow", Features: map[string]bool{FeatureQuickPlayMultiplayer: true}}},
			plat:     linuxARM64,
			features: Features{FeatureQuickPlayMultiplayer: true},
			want:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RulesAllow(tc.rules, tc.plat, tc.features); got != tc.want {
				t.Errorf("RulesAllow(%+v, %+v, %+v) = %v, want %v", tc.rules, tc.plat, tc.features, got, tc.want)
			}
		})
	}
}

func TestRulesAllowAcrossAllSixDesktopTargets(t *testing.T) {
	// Combined OS + Arch rule: only macOS ARM64 should match.
	macARM64Only := []Rule{{Action: "allow", OS: &OSRule{Name: "osx", Arch: "arm64"}}}
	for _, p := range allSixDesktopPlatforms() {
		want := p.OS == platform.MacOS && p.Arch == platform.ARM64
		if got := RulesAllow(macARM64Only, p, nil); got != want {
			t.Errorf("platform %s: got %v, want %v", p, got, want)
		}
	}
}

func TestArgumentAllows(t *testing.T) {
	arg := Argument{
		Value: []string{"--demo"},
		CompatibilityRules: []Rule{
			{Action: "allow", OS: &OSRule{Name: "windows"}},
		},
		Rules: []Rule{
			{Action: "allow", Features: map[string]bool{FeatureDemoUser: true}},
		},
	}
	win := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}
	linux := platform.Platform{OS: platform.Linux, Arch: platform.X86_64}

	if !ArgumentAllows(arg, win, Features{FeatureDemoUser: true}) {
		t.Error("expected windows + demo to be allowed")
	}
	if ArgumentAllows(arg, win, nil) {
		t.Error("expected windows without demo to be disallowed")
	}
	if ArgumentAllows(arg, linux, Features{FeatureDemoUser: true}) {
		t.Error("expected linux + demo to be disallowed by compatibilityRules")
	}
}

func TestMatchOSVersion(t *testing.T) {
	if !MatchOSVersion(`^10\.`, "10.0") {
		t.Error("expected ^10\\. to match 10.0")
	}
	if !MatchOSVersion(`10\.0`, "10.0.26300") {
		t.Error("expected 10\\.0 to match start of 10.0.26300")
	}
	if MatchOSVersion(`26300`, "10.0.26300") {
		t.Error("expected MatchOSVersion to anchor at start of string")
	}
	if MatchOSVersion(`[`, "10.0") {
		t.Error("expected invalid regex to return false")
	}
}
