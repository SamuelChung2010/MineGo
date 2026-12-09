package instance

import (
	"fmt"
	"path/filepath"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

// VersionDir returns <gameRoot>/versions/<versionID> after verifying that
// gameRoot is absolute and versionID is a single path segment contained under
// <gameRoot>/versions.
func VersionDir(gameRoot, versionID string) (string, error) {
	if gameRoot == "" || !filepath.IsAbs(gameRoot) {
		return "", fmt.Errorf("instance: gameRoot must be an absolute path, got %q", gameRoot)
	}
	if err := validateVersionSegment(versionID); err != nil {
		return "", err
	}
	versionsDir := filepath.Join(filepath.Clean(gameRoot), "versions")
	dir, err := fsutil.Within(versionsDir, versionID)
	if err != nil {
		return "", fmt.Errorf("instance: version directory for %q: %w", versionID, err)
	}
	return dir, nil
}

// GameDir returns the game working directory for in under gameRoot.
//
// When in.Isolated is false, the game directory is gameRoot itself.
// When in.Isolated is true, the game directory is <gameRoot>/versions/<VersionID>
// (PCL-compatible version isolation).
func GameDir(gameRoot string, in Instance) (string, error) {
	if gameRoot == "" || !filepath.IsAbs(gameRoot) {
		return "", fmt.Errorf("instance: gameRoot must be an absolute path, got %q", gameRoot)
	}
	if !in.Isolated {
		return filepath.Clean(gameRoot), nil
	}
	return VersionDir(gameRoot, in.VersionID)
}
