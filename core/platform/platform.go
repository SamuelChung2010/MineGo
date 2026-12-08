// Package platform names the operating system and CPU that a Minecraft
// installation targets, in the vocabulary of Mojang's version files.
//
// Core takes a Platform as a parameter instead of reading runtime.GOOS, so
// that rules, natives and Java selection can be computed (and tested) for any
// platform on any machine: an x64 CI runner checks what an ARM64 Mac would
// install (evaluation report §10.1, principle 3; reuse checklist B1).
//
// Owner: shared contract (see docs/ARCHITECTURE.md §4). Depends on the
// standard library only.
package platform

import (
	"fmt"
	"runtime"
)

// OS is an operating system as Mojang's rules name it.
type OS string

// Operating systems of Mojang's rules.
const (
	Windows OS = "windows"
	MacOS   OS = "osx"
	Linux   OS = "linux"
)

// Arch is a CPU architecture as Mojang's rules and runtime manifests name it.
type Arch string

// Architectures of Mojang's rules and Java runtime manifests.
const (
	X86_64 Arch = "x86_64"
	ARM64  Arch = "arm64"
	X86    Arch = "x86"
)

// Platform is the target of an installation or a launch.
type Platform struct {
	OS   OS
	Arch Arch
	// OSVersion is the version that rules' "os.version" regular expressions
	// are matched against, e.g. "10.0.26300" on Windows. Empty when unknown;
	// detecting it is the job of the meta task (reuse checklist A13).
	OSVersion string
	// Emulated reports that the process runs under translation (x64 code on
	// Windows ARM64, Rosetta on macOS), so the machine's native architecture
	// differs from Arch. Current leaves it false; detection is a later task.
	Emulated bool
}

// Current returns the platform this process runs on.
func Current() Platform {
	p, err := FromGo(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		// Unsupported targets still compile; they describe themselves as
		// best they can and fail later, where a platform is required.
		return Platform{OS: OS(runtime.GOOS), Arch: Arch(runtime.GOARCH)}
	}
	return p
}

// FromGo maps Go's GOOS and GOARCH to a Platform.
func FromGo(goos, goarch string) (Platform, error) {
	var p Platform
	switch goos {
	case "windows":
		p.OS = Windows
	case "darwin":
		p.OS = MacOS
	case "linux":
		p.OS = Linux
	default:
		return Platform{}, fmt.Errorf("platform: unsupported GOOS %q", goos)
	}
	switch goarch {
	case "amd64":
		p.Arch = X86_64
	case "arm64":
		p.Arch = ARM64
	case "386":
		p.Arch = X86
	default:
		return Platform{}, fmt.Errorf("platform: unsupported GOARCH %q", goarch)
	}
	return p, nil
}

// GOOS returns Go's name of the operating system.
func (p Platform) GOOS() string {
	switch p.OS {
	case Windows:
		return "windows"
	case MacOS:
		return "darwin"
	case Linux:
		return "linux"
	}
	return string(p.OS)
}

// GOARCH returns Go's name of the architecture.
func (p Platform) GOARCH() string {
	switch p.Arch {
	case X86_64:
		return "amd64"
	case ARM64:
		return "arm64"
	case X86:
		return "386"
	}
	return string(p.Arch)
}

// String returns "<os>-<arch>", e.g. "windows-x86_64".
func (p Platform) String() string { return string(p.OS) + "-" + string(p.Arch) }

// ClasspathSeparator returns the separator of Java's -cp list.
func (p Platform) ClasspathSeparator() string {
	if p.OS == Windows {
		return ";"
	}
	return ":"
}

// ExecutableSuffix returns ".exe" on Windows and "" elsewhere.
func (p Platform) ExecutableSuffix() string {
	if p.OS == Windows {
		return ".exe"
	}
	return ""
}
