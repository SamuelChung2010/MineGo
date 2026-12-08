// Package java finds, installs and chooses Java runtimes for Minecraft.
//
// The evaluated library forced Temurin and therefore failed on platforms
// where Temurin lacks a version (Windows ARM64 has only Java 21, macOS ARM64
// no Java 8: T22). MineGo uses a chain of providers instead (evaluation
// report §10.6; reuse checklist B10, B11, C3):
//
//	user's choice → Mojang's runtime → Temurin → discovered Java
//
// Discovery reads the registry, JAVA_HOME, PATH, common install folders and
// other launchers' runtime folders; probing a java executable hides its
// console window on Windows, has a timeout and is cached (B11).
//
// Owner: shared types. Discovery, selection and the Mojang provider: task
// "java: discovery, selection and Mojang runtime" (docs/ROADMAP.md);
// the Temurin provider comes after the Alpha.
package java

import (
	"context"

	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Runtime is a Java installation MineGo can launch the game with.
type Runtime struct {
	// Home is the runtime's root directory.
	Home string `json:"home"`
	// Java is the console executable (java, java.exe).
	Java string `json:"java"`
	// Javaw is the windowless executable on Windows (javaw.exe); empty
	// elsewhere. The game is started with it so no console flashes (T25).
	Javaw   string        `json:"javaw,omitempty"`
	Major   int           `json:"major"`
	Version string        `json:"version"` // full version, e.g. "21.0.8"
	Arch    platform.Arch `json:"arch"`
	Vendor  string        `json:"vendor,omitempty"`
	// Source says where it came from: "user", "mojang", "temurin",
	// "discovered".
	Source string `json:"source"`
}

// Requirement is what a version needs, from its JSON's javaVersion
// (missing means Java 8, T21).
type Requirement struct {
	Major int
	// Component is Mojang's runtime component, e.g. "java-runtime-delta";
	// empty for versions that name none.
	Component string
	Platform  platform.Platform
}

// Provider installs runtimes from one source.
type Provider interface {
	Name() string
	// Supports reports whether Install can succeed, from the provider's
	// availability data, before downloading anything (T22).
	Supports(ctx context.Context, req Requirement) (bool, error)
	// Install installs the runtime under dir and returns it.
	Install(ctx context.Context, req Requirement, dir string, h task.Handle) (Runtime, error)
}

// Manager discovers, selects and installs runtimes.
type Manager interface {
	// Discover lists the runtimes on this machine, managed ones included.
	Discover(ctx context.Context) ([]Runtime, error)
	// Ensure returns a runtime satisfying req, installing one through the
	// provider chain when none is present.
	Ensure(ctx context.Context, req Requirement, h task.Handle) (Runtime, error)
}
