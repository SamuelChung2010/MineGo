// Portions of this file are derived from syaniclauncher/minecraft-lib-golang,
// mcl/install.go lines 463-498 and mcl/clientjson.go lines 135-143 at commit
// bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e (reuse checklist items A5, A2),
// Copyright (c) 2026, Syanic Launcher, under the BSD 2-Clause License.
// See THIRD_PARTY_NOTICES.md. Changes: return slash-separated relative paths
// with path-traversal validation instead of joining a root directory.

package meta

import (
	"fmt"
	"strings"
)

// MavenCoord is a parsed Maven artifact coordinate
// ("group:artifact:version[:classifier][@ext]").
type MavenCoord struct {
	Group      string
	Artifact   string
	Version    string
	Classifier string
	Ext        string
}

// ParseMaven parses a Maven coordinate into its components and validates that
// none of its segments can escape a directory when converted to a path.
func ParseMaven(coord string) (MavenCoord, error) {
	if coord == "" {
		return MavenCoord{}, fmt.Errorf("meta: empty maven coordinate: %w", ErrInvalidMavenCoord)
	}

	ext := "jar"
	base := coord
	if idx := strings.IndexByte(coord, '@'); idx >= 0 {
		base, ext = coord[:idx], coord[idx+1:]
		if ext == "" || strings.IndexByte(ext, '@') >= 0 {
			return MavenCoord{}, fmt.Errorf("meta: invalid extension in %q: %w", coord, ErrInvalidMavenCoord)
		}
	}

	parts := strings.Split(base, ":")
	if len(parts) < 3 || len(parts) > 4 {
		return MavenCoord{}, fmt.Errorf("meta: expected 3 or 4 colon-separated parts in %q: %w", coord, ErrInvalidMavenCoord)
	}

	mc := MavenCoord{
		Group:    parts[0],
		Artifact: parts[1],
		Version:  parts[2],
		Ext:      ext,
	}
	if len(parts) == 4 {
		if parts[3] == "" {
			return MavenCoord{}, fmt.Errorf("meta: empty classifier in %q: %w", coord, ErrInvalidMavenCoord)
		}
		mc.Classifier = parts[3]
	}

	groupParts := strings.Split(mc.Group, ".")
	for _, seg := range groupParts {
		if !validMavenSegment(seg) {
			return MavenCoord{}, fmt.Errorf("meta: invalid group segment %q in %q: %w", seg, coord, ErrInvalidMavenCoord)
		}
	}
	if !validMavenSegment(mc.Artifact) || !validMavenSegment(mc.Version) || !validMavenSegment(mc.Ext) {
		return MavenCoord{}, fmt.Errorf("meta: invalid segment in %q: %w", coord, ErrInvalidMavenCoord)
	}
	if mc.Classifier != "" && !validMavenSegment(mc.Classifier) {
		return MavenCoord{}, fmt.Errorf("meta: invalid classifier %q in %q: %w", mc.Classifier, coord, ErrInvalidMavenCoord)
	}

	return mc, nil
}

// Path returns the slash-separated relative path of the artifact under
// libraries/ (for example "org/lwjgl/lwjgl/3.3.1/lwjgl-3.3.1.jar").
func (c MavenCoord) Path() string {
	ext := c.Ext
	if ext == "" {
		ext = "jar"
	}
	fileName := c.Artifact + "-" + c.Version
	if c.Classifier != "" {
		fileName += "-" + c.Classifier
	}
	fileName += "." + ext
	groupPath := strings.ReplaceAll(c.Group, ".", "/")
	return groupPath + "/" + c.Artifact + "/" + c.Version + "/" + fileName
}

// MavenPath converts a Maven coordinate directly into its slash-separated
// relative path under libraries/.
func MavenPath(coord string) (string, error) {
	mc, err := ParseMaven(coord)
	if err != nil {
		return "", err
	}
	return mc.Path(), nil
}

// LibraryKey strips the last colon-separated segment from a Maven coordinate
// so version inheritance can deduplicate libraries (for example
// "org.ow2.asm:asm:9.7.1" becomes "org.ow2.asm:asm").
func LibraryKey(name string) string {
	parts := strings.Split(name, ":")
	if len(parts) < 2 {
		return name
	}
	return strings.Join(parts[:len(parts)-1], ":")
}

func validMavenSegment(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	return !strings.ContainsAny(s, "/\\\x00")
}
