// Portions of this file are derived from syaniclauncher/minecraft-lib-golang,
// mcl/install.go lines 436-461 at commit
// bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e (reuse checklist item A6),
// Copyright (c) 2026, Syanic Launcher, under the BSD 2-Clause License.
// See THIRD_PARTY_NOTICES.md. Changes: inject platform.Platform instead of
// reading runtime.GOOS/strconv.IntSize, and expose SelectedLibrary for launch
// and install callers.

package meta

import (
	"strings"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

// SelectedLibrary is a library that applies to a target platform, with its
// main and legacy native paths and download metadata resolved.
type SelectedLibrary struct {
	// Library is the original library entry from ClientJSON.
	Library Library
	// Path is the slash-separated relative path under libraries/ for the main
	// jar, taken from Downloads.Artifact.Path when valid or derived from
	// Library.Name via MavenPath. JSON-provided paths are checked against path
	// traversal, and callers writing to disk must still guard paths with
	// fsutil.Within.
	//
	// For legacy natives-only entries (such as 1.12.2 lwjgl-platform),
	// Library.Downloads != nil && Artifact == nil && NativeClassifier != ""
	// indicates there is no main jar to download: installers should skip
	// downloading the main jar, while Path remains populated from MavenPath
	// for upstream classpath parity.
	Path string
	// Artifact is the main jar download metadata, when Downloads.Artifact is
	// present. Nil for Maven-only loader libraries (Library.Downloads == nil)
	// and legacy natives-only entries (Library.Downloads != nil &&
	// NativeClassifier != "").
	Artifact *LibraryArtifact
	// NativeClassifier is the resolved legacy native classifier for the target
	// platform (with ${arch} expanded), or "" if the library has none.
	NativeClassifier string
	// NativePath is the slash-separated relative path under libraries/ for the
	// legacy native jar, when NativeClassifier is non-empty. JSON-provided
	// paths are checked against path traversal; callers writing to disk must
	// still guard paths with fsutil.Within.
	NativePath string
	// NativeArtifact is the legacy native jar download metadata, when
	// Downloads.Classifiers[NativeClassifier] is present.
	NativeArtifact *LibraryArtifact
}

// NativeClassifier returns the legacy native classifier for lib on platform p
// (for example "natives-windows" or "natives-windows-64"), expanding "${arch}"
// to "32" on x86 and "64" on 64-bit architectures (x86_64, arm64). It returns
// "" when lib has no natives for p or its rules disallow p.
func NativeClassifier(lib Library, p platform.Platform) string {
	if len(lib.Natives) == 0 {
		return ""
	}
	if len(lib.Rules) > 0 && !RulesAllow(lib.Rules, p, nil) {
		return ""
	}
	raw, ok := lib.Natives[string(p.OS)]
	if !ok || raw == "" {
		return ""
	}
	archBits := "64"
	if p.Arch == platform.X86 {
		archBits = "32"
	}
	return strings.ReplaceAll(raw, "${arch}", archBits)
}

// SelectLibraries returns the libraries of v that apply to platform p, in
// their original order, with relative paths and legacy native classifiers
// resolved.
func SelectLibraries(v *ClientJSON, p platform.Platform) []SelectedLibrary {
	if v == nil || len(v.Libraries) == 0 {
		return nil
	}

	out := make([]SelectedLibrary, 0, len(v.Libraries))
	for _, lib := range v.Libraries {
		if len(lib.Rules) > 0 && !RulesAllow(lib.Rules, p, nil) {
			continue
		}

		sel := SelectedLibrary{Library: lib}

		if lib.Downloads != nil && lib.Downloads.Artifact != nil {
			art := *lib.Downloads.Artifact
			sel.Artifact = &art
			if isSafeRelPath(art.Path) {
				sel.Path = art.Path
			}
		}
		if sel.Path == "" {
			if mp, err := MavenPath(lib.Name); err == nil {
				sel.Path = mp
			}
		}

		if classifier := NativeClassifier(lib, p); classifier != "" {
			sel.NativeClassifier = classifier
			if lib.Downloads != nil {
				if cls, ok := lib.Downloads.Classifiers[classifier]; ok {
					clsCopy := cls
					sel.NativeArtifact = &clsCopy
					if isSafeRelPath(clsCopy.Path) {
						sel.NativePath = clsCopy.Path
					}
				}
			}
			if sel.NativePath == "" {
				if mc, err := ParseMaven(lib.Name); err == nil {
					if mc.Classifier == "" {
						mc.Classifier = classifier
					} else {
						mc.Classifier += "-" + classifier
					}
					sel.NativePath = mc.Path()
				}
			}
		}

		out = append(out, sel)
	}
	return out
}

func isSafeRelPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
