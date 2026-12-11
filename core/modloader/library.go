package modloader

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/meta"
)

// mojangLibraries is the Maven repository of a library that names none.
const mojangLibraries = "https://libraries.minecraft.net/"

// NormalizeLibrary returns lib as Result.VersionJSON must carry it, with
// Downloads.Artifact filled in: the path of the Maven coordinate lib.Name
// under libraries/, its URL in the repository lib.URL (Mojang's when empty),
// and sha1 and size. Fabric's profiles give sha1 and size at the top level
// of a library, where meta.Library does not read them; Quilt's give neither
// (then sha1 is "" and size 0). lib itself is not modified.
//
// A library that already has Downloads (an artifact, or only native
// classifiers) is returned as it is. NormalizeLibrary fails when lib.Name is
// not a Maven coordinate, the repository is not an absolute https URL
// without credentials, query or fragment, sha1 is neither empty nor 40 hex
// digits, or size is negative.
func NormalizeLibrary(lib meta.Library, sha1 string, size int64) (meta.Library, error) {
	if lib.Downloads != nil {
		return lib, nil
	}
	path, err := meta.MavenPath(lib.Name)
	if err != nil {
		return lib, fmt.Errorf("modloader: library %q: %w", lib.Name, err)
	}
	repo := lib.URL
	if repo == "" {
		repo = mojangLibraries
	}
	// Errors leave the URL out: its user info, query or fragment may hold a
	// token, and install errors reach the task's ErrorInfo.
	u, err := url.Parse(repo)
	if err != nil {
		return lib, fmt.Errorf("modloader: library %q: invalid repository URL", lib.Name)
	}
	if u.Scheme != "https" || u.Host == "" || u.Opaque != "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return lib, fmt.Errorf("modloader: library %q: repository URL must be https, without user info, query or fragment", lib.Name)
	}
	if sha1 != "" {
		if b, err := hex.DecodeString(sha1); err != nil || len(b) != 20 {
			return lib, fmt.Errorf("modloader: library %q: invalid SHA-1 %q", lib.Name, sha1)
		}
	}
	if size < 0 {
		return lib, fmt.Errorf("modloader: library %q: negative size %d", lib.Name, size)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + path
	u.RawPath = ""
	lib.Downloads = &meta.LibraryDownloads{Artifact: &meta.LibraryArtifact{
		Path: path,
		URL:  u.String(),
		SHA1: strings.ToLower(sha1),
		Size: size,
	}}
	return lib, nil
}
