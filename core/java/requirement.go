package java

import "github.com/SamuelChung2010/MineGo/core/platform"

const (
	// DefaultMajor is the Java major version required when a Minecraft version
	// JSON omits javaVersion (e.g. 1.6.4 and older, audit T21).
	DefaultMajor = 8
	// DefaultComponent is Mojang's runtime component for DefaultMajor.
	DefaultComponent = "jre-legacy"
)

// RequirementFor builds a Requirement from a version JSON's javaVersion fields
// (majorVersion and component) and the target platform.
//
// When major is zero or negative (missing javaVersion, audit T21), it defaults
// to Java 8 and sets Component to "jre-legacy" when component is empty.
func RequirementFor(major int, component string, p platform.Platform) Requirement {
	if major <= 0 {
		major = DefaultMajor
		if component == "" {
			component = DefaultComponent
		}
	}
	return Requirement{
		Major:     major,
		Component: component,
		Platform:  p,
	}
}

// Matches reports whether rt satisfies req's major version and architecture.
func Matches(rt Runtime, req Requirement) bool {
	if rt.Java == "" || rt.Major <= 0 || rt.Arch == "" {
		return false
	}
	wantMajor := req.Major
	if wantMajor <= 0 {
		wantMajor = DefaultMajor
	}
	if rt.Major != wantMajor {
		return false
	}
	if req.Platform.Arch != "" && rt.Arch != req.Platform.Arch {
		return false
	}
	return true
}
