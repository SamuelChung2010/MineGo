package install

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

func (p *installPlan) finish(ctx context.Context, root, dir string) error {
	if len(p.natives) != 0 {
		if err := publishNatives(ctx, dir, p.natives); err != nil {
			return fmt.Errorf("install: extract natives: %w", err)
		}
	}
	if a := p.assetIndex; a != nil {
		if a.index.Virtual {
			if err := a.copyObjects(ctx, root, "assets/virtual/"+a.id); err != nil {
				return fmt.Errorf("install: copy virtual assets: %w", err)
			}
		}
		if a.index.MapResources {
			if err := a.copyObjects(ctx, root, "resources"); err != nil {
				return fmt.Errorf("install: copy legacy resources: %w", err)
			}
		}
	}
	return ctx.Err()
}

func (a *assetPlan) copyObjects(ctx context.Context, root, dest string) error {
	for _, name := range a.names {
		if err := ctx.Err(); err != nil {
			return err
		}
		path, err := gamePath(root, dest+"/"+name)
		if err != nil {
			return err
		}
		src, err := gamePath(root, "assets/objects/"+objectPath(a.index.Objects[name].Hash))
		if err != nil {
			return err
		}
		if err := copyObject(ctx, src, path); err != nil {
			return fmt.Errorf("%q: %w", name, err)
		}
	}
	return nil
}

func copyObject(ctx context.Context, src, target string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeStream(ctx, target, f)
}

func publishNatives(ctx context.Context, dir string, archives []nativeArchive) error {
	target, err := gamePath(dir, "natives")
	if err != nil {
		return err
	}
	if info, err := os.Lstat(target); err == nil && !info.IsDir() {
		return fmt.Errorf("%s is not a directory", target)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".natives-*")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(stage)
		}
	}()
	next := filepath.Join(stage, "new")
	if err := os.Mkdir(next, 0o755); err != nil {
		return err
	}
	for _, a := range archives {
		if err := extractNative(ctx, a, next); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(a.path), err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	old := filepath.Join(stage, "old")
	if err := os.Rename(target, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(next, target); err != nil {
		if rollback := os.Rename(old, target); rollback != nil && !errors.Is(rollback, os.ErrNotExist) {
			// Keep the previous natives available if the rollback also fails.
			cleanup = false
			return errors.Join(err, fmt.Errorf("restore %s: %w", old, rollback))
		}
		return err
	}
	return nil
}

func extractNative(ctx context.Context, archive nativeArchive, dir string) error {
	z, err := zip.OpenReader(archive.path)
	if err != nil {
		if z != nil {
			z.Close()
		}
		return err
	}
	defer z.Close()
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := strings.TrimSuffix(entry.Name, "/")
		target, err := gamePath(dir, rel)
		if err != nil {
			return err
		}
		if excludedNative(entry.Name, archive.exclude) || entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() {
			return fmt.Errorf("invalid native archive entry %q", entry.Name)
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		err = writeStream(ctx, target, r)
		r.Close()
		if err != nil {
			return fmt.Errorf("extract %q: %w", entry.Name, err)
		}
	}
	return nil
}

func excludedNative(name string, exclude []string) bool {
	for _, prefix := range exclude {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func writeStream(ctx context.Context, path string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, copyErr := io.Copy(f, contextReader{ctx: ctx, src: r})
	closeErr := f.Close()
	if err := errors.Join(copyErr, closeErr, ctx.Err()); err != nil {
		return err
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		return err
	}
	return fsutil.ReplaceVerified(f.Name(), path)
}

type contextReader struct {
	ctx context.Context
	src io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(b)
}
