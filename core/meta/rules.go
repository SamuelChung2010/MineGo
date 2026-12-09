// Portions of this file are derived from syaniclauncher/minecraft-lib-golang,
// mcl/rules.go lines 1-107 at commit
// bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e (reuse checklist item B1),
// Copyright (c) 2026, Syanic Launcher, under the BSD 2-Clause License.
// See THIRD_PARTY_NOTICES.md. Changes: inject platform.Platform and Features
// instead of reading runtime.GOOS/strconv.IntSize, match arbitrary OS.Arch
// values, and support multi-allow rule lists alongside disallow-only lists.

package meta

import (
	"regexp"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

// Features maps Mojang rule feature names (such as "is_demo_user" or
// "has_custom_resolution") to their enabled state.
type Features map[string]bool

// Feature names used in Mojang's version metadata rules.
const (
	FeatureDemoUser              = "is_demo_user"
	FeatureCustomResolution      = "has_custom_resolution"
	FeatureQuickPlaysSupport     = "has_quick_plays_support"
	FeatureQuickPlaySingleplayer = "is_quick_play_singleplayer"
	FeatureQuickPlayMultiplayer  = "is_quick_play_multiplayer"
	FeatureQuickPlayRealms       = "is_quick_play_realms"
)

// RulesAllow reports whether rules permit the target platform p and launch
// features. An empty rule list always allows.
//
// When rules contains at least one "allow" rule, evaluation follows Mojang's
// standard last-matching-rule semantics starting from disallowed. When every
// rule in rules is "disallow", evaluation starts from allowed so a matching
// disallow rule rejects the entry while non-matching platforms remain allowed.
func RulesAllow(rules []Rule, p platform.Platform, features Features) bool {
	if len(rules) == 0 {
		return true
	}

	hasAllow := false
	for _, r := range rules {
		if r.Action == "allow" {
			hasAllow = true
			break
		}
	}

	allowed := !hasAllow
	for _, r := range rules {
		if ruleMatches(r, p, features) {
			allowed = r.Action == "allow"
		}
	}
	return allowed
}

// ArgumentAllows reports whether an Argument's rules and compatibilityRules
// both permit the target platform p and launch features.
func ArgumentAllows(arg Argument, p platform.Platform, features Features) bool {
	return RulesAllow(arg.CompatibilityRules, p, features) && RulesAllow(arg.Rules, p, features)
}

// MatchOSVersion reports whether pattern matches the start of version (as
// Python's re.match does). Invalid regular expressions return false.
func MatchOSVersion(pattern, version string) bool {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}
	loc := re.FindStringIndex(version)
	return loc != nil && loc[0] == 0
}

// CurrentPlatform returns platform.Current() with OSVersion populated by
// DetectOSVersion. Rule evaluation itself never calls this: callers construct
// and pass a platform.Platform explicitly.
func CurrentPlatform() platform.Platform {
	p := platform.Current()
	p.OSVersion = DetectOSVersion()
	return p
}

func ruleMatches(rule Rule, p platform.Platform, features Features) bool {
	if rule.OS != nil {
		if rule.OS.Name != "" && rule.OS.Name != string(p.OS) {
			return false
		}
		if rule.OS.Arch != "" && normalizeArch(rule.OS.Arch) != normalizeArch(string(p.Arch)) {
			return false
		}
		if rule.OS.Version != "" && !MatchOSVersion(rule.OS.Version, p.OSVersion) {
			return false
		}
	}
	for k, want := range rule.Features {
		if features[k] != want {
			return false
		}
	}
	return true
}

func normalizeArch(arch string) platform.Arch {
	switch strings.ToLower(arch) {
	case "x86", "386", "i386":
		return platform.X86
	case "x86_64", "amd64", "x64":
		return platform.X86_64
	case "arm64", "aarch64":
		return platform.ARM64
	default:
		return platform.Arch(strings.ToLower(arch))
	}
}
