// Package fsutil holds Core's file helpers: path containment, atomic writes
// and hashing. Only packages under core/ may import it.
//
// Present: Within (the path guard of reuse checklist A7: rejects "../" and
// foreign absolute paths; T31) and WriteFileAtomic. Planned, added by the
// download engine task with its tests: SHA-1/256/512 file hashing (A18) and
// the size+mtime → hash cache (docs/ARCHITECTURE.md §5.2).
package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// WriteFileAtomic writes data to path through a temporary file in the same
// directory and a rename, so readers see the old content or the new, never a
// partial file. The directory must exist.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(path, data, perm, Rename)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode, renameFn func(string, string) error) error {
	dir, base := filepath.Split(path)
	f, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	return renameFn(tmp, path)
}

// ErrOutside is returned when a path escapes the directory it must stay in.
var ErrOutside = errors.New("fsutil: path outside its directory")

// Within joins rel to dir and returns the cleaned absolute path, or
// ErrOutside when the result is not inside dir (e.g. rel holds "..", or is
// absolute elsewhere). dir must be absolute.
//
// This is the containment check every download target, extracted archive
// entry and modpack override goes through (T31 showed the reference library
// rejecting "../" correctly; this keeps that behaviour).
func Within(dir, rel string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("fsutil: base directory is not absolute")
	}
	dir = filepath.Clean(dir)
	var p string
	if filepath.IsAbs(rel) {
		p = filepath.Clean(rel)
	} else {
		p = filepath.Join(dir, rel)
	}
	r, err := filepath.Rel(dir, p)
	if err != nil {
		return "", ErrOutside
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", ErrOutside
	}
	return p, nil
}
