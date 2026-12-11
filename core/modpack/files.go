package modpack

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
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
// archive into dir, and returns how many files it wrote. Each file is written
// through an os.Root on dir, so neither its name nor a link already in dir
// can take it outside; an entry with an unsafe name or that is a link fails
// the call with ErrUnsafePath. A file is written under a temporary name and
// renamed into place, so an interrupted unpack can simply run again.
func ExtractOverrides(ctx context.Context, archive, dir string, overrides []string) (int, error) {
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
		prefix = strings.Trim(prefix, "/") + "/"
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
			if strings.HasSuffix(rel, "/") {
				rel = strings.TrimSuffix(rel, "/")
				if err := checkRel(rel); err != nil {
					return n, err
				}
				if err := root.MkdirAll(filepath.FromSlash(rel), 0o755); err != nil {
					return n, fmt.Errorf("modpack: create %q: %w", rel, err)
				}
				continue
			}
			if err := checkRel(rel); err != nil {
				return n, err
			}
			if !f.Mode().IsRegular() {
				return n, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, f.Name)
			}
			if err := extractFile(root, f, rel); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

func extractFile(root *os.Root, f *zip.File, rel string) error {
	if d := path.Dir(rel); d != "." {
		if err := root.MkdirAll(filepath.FromSlash(d), 0o755); err != nil {
			return fmt.Errorf("modpack: create %q: %w", d, err)
		}
	}
	r, err := f.Open()
	if err != nil {
		return fmt.Errorf("modpack: read %q: %w", f.Name, err)
	}
	defer r.Close()
	name := filepath.FromSlash(rel)
	tmp := name + ".minego-part"
	w, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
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

// DirName turns a pack's name into a version directory name that every
// platform accepts: characters Windows forbids become "_", leading and
// trailing dots and spaces go, a reserved device name gets a "_", and the
// result is at most 64 characters. An empty result is "modpack".
func DirName(name string) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.TrimSpace(name) {
		if n == 64 {
			break
		}
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r) {
			r = '_'
		}
		b.WriteRune(r)
		n++
	}
	s := strings.Trim(b.String(), ". ")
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
