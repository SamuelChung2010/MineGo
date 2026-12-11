package modpack

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Target returns where the file at rel (a pack's "/"-separated path) goes
// under dir, the absolute game directory. It fails with ErrUnsafePath when
// rel could leave dir, or when a directory on the way below dir is a
// symbolic link.
func Target(dir, rel string) (string, error) {
	if err := checkRel(rel); err != nil {
		return "", err
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("modpack: game directory is not absolute")
	}
	dir = filepath.Clean(dir)
	p := filepath.Join(dir, filepath.FromSlash(rel))
	for q := p; q != dir; q = filepath.Dir(q) {
		info, err := os.Lstat(q)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: %q is a symbolic link", ErrUnsafePath, q)
		}
	}
	return p, nil
}

// ExtractOverrides unpacks the archive directories named by overrides (in
// order, a later one replacing an earlier one's files) from the modpack at
// archive into dir, and returns how many files it wrote. dir must already be
// checked by the caller (see Target): it is created if missing.
//
// Every write goes through an os.Root on dir, so nothing can land outside
// it, and every directory on the way to a file, and the file itself, is
// refused when it is already a symbolic link, even one that points inside
// dir. An entry with an unsafe name, an entry that is not a regular file or
// a directory, and an entry whose first path segment is one of reserved
// (compared without case: the installer's own files) fail the call with
// ErrUnsafePath. Each file is written to a new temporary file created
// exclusively next to it and renamed into place, so an existing file, or a
// file hard-linked to it, is never truncated, and an interrupted unpack can
// simply run again.
func ExtractOverrides(ctx context.Context, archive, dir string, overrides, reserved []string) (int, error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return 0, fmt.Errorf("modpack: open %q: %w", filepath.Base(archive), err)
	}
	defer z.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, fmt.Errorf("modpack: create game directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, fmt.Errorf("modpack: open game directory: %w", err)
	}
	defer root.Close()
	n := 0
	for _, prefix := range overrides {
		prefix = strings.TrimSuffix(prefix, "/") + "/"
		for _, f := range z.File {
			if err := ctx.Err(); err != nil {
				return n, err
			}
			// Archives made on Windows may use "\" as the separator.
			name := strings.ReplaceAll(f.Name, "\\", "/")
			rel, ok := strings.CutPrefix(name, prefix)
			if !ok || rel == "" {
				continue
			}
			isDir := strings.HasSuffix(rel, "/")
			rel = strings.TrimSuffix(rel, "/")
			if err := checkRel(rel); err != nil {
				return n, err
			}
			first, _, _ := strings.Cut(rel, "/")
			for _, r := range reserved {
				if strings.EqualFold(first, r) {
					return n, fmt.Errorf("%w: %q is the installer's own file", ErrUnsafePath, rel)
				}
			}
			if f.Mode()&os.ModeSymlink != 0 || !isDir && !f.Mode().IsRegular() {
				return n, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, f.Name)
			}
			if err := mkdirNoLinks(root, rel, isDir); err != nil {
				return n, err
			}
			if isDir {
				continue
			}
			if err := extractFile(root, f, rel); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// mkdirNoLinks creates the directories of rel under root (rel itself too
// when isDir), refusing any of them, and rel itself, that is a link.
func mkdirNoLinks(root *os.Root, rel string, isDir bool) error {
	segs := strings.Split(rel, "/")
	for i := range segs {
		p := filepath.FromSlash(strings.Join(segs[:i+1], "/"))
		last := i == len(segs)-1
		info, err := root.Lstat(p)
		switch {
		case err == nil && info.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%w: %q is a symbolic link", ErrUnsafePath, p)
		case err == nil && !info.IsDir() && (!last || isDir):
			return fmt.Errorf("modpack: %q is not a directory", p)
		case err == nil && info.IsDir() && last && !isDir:
			return fmt.Errorf("modpack: %q is a directory", p)
		case errors.Is(err, os.ErrNotExist):
			if last && !isDir {
				return nil
			}
			if err := root.Mkdir(p, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("modpack: create %q: %w", p, err)
			}
		case err != nil:
			return err
		}
	}
	return nil
}

func extractFile(root *os.Root, f *zip.File, rel string) error {
	r, err := f.Open()
	if err != nil {
		return fmt.Errorf("modpack: read %q: %w", f.Name, err)
	}
	defer r.Close()
	name := filepath.FromSlash(rel)
	var w *os.File
	var tmp string
	for range 10 {
		tmp = name + ".minego-" + rand.Text()[:12]
		w, err = root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("modpack: write %q: %w", rel, err)
	}
	// The zip reader checks the CRC-32 and the declared size as it reads.
	_, err = io.Copy(w, r)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return fmt.Errorf("modpack: write %q: %w", rel, err)
	}
	return nil
}

// VersionName turns a pack's name into the ID its version is installed
// under. Loaders accept only ASCII letters, digits and ".-_+" in a version
// ID (Forge's and NeoForge's installers among them), so every other run of
// characters becomes one "-"; dots, dashes and underscores at either end go,
// the result is at most 48 characters, a Windows device name gets a "_", and
// an empty result is "modpack". The instance keeps the pack's own name.
func VersionName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range name {
		if r < 0x80 && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || strings.ContainsRune("._+", r)) {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := b.String()
	if len(s) > 48 {
		s = s[:48]
	}
	s = strings.Trim(s, ".-_+")
	if s == "" {
		return "modpack"
	}
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		s = s[:len(base)] + "_" + s[len(base):]
	}
	return s
}

// LockFile is the file in a pack's version directory that LockDir locks.
const LockFile = ".minego-modpack.lock"

// LockDir takes the install lock of dir, a pack's version directory already
// checked by the caller (see Target): an exclusive lock on dir/LockFile, so
// one install at a time writes there, across Core services and processes,
// and whatever spelling of its name reaches it. ok is false when another
// install holds it. The lock is held until release is called; the file
// stays.
func LockDir(dir string) (release func(), ok bool, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false, fmt.Errorf("modpack: open %q: %w", dir, err)
	}
	defer root.Close()
	if info, err := root.Lstat(LockFile); err == nil && !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, LockFile)
	}
	f, err := root.OpenFile(LockFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, fmt.Errorf("modpack: open install lock: %w", err)
	}
	ok, err = tryLock(f)
	if err != nil || !ok {
		f.Close()
		return nil, false, err
	}
	// Closing the file releases the lock.
	return func() { f.Close() }, true, nil
}

// ReadMarker reads name in dir (checked by the caller, see Target) as a
// marker of at most limit bytes. It returns "" when the file is missing,
// and fails when it is a link or not a regular file.
func ReadMarker(dir, name string, limit int64) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, name)
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit))
	return string(data), err
}
