package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/task"
)

type vanilla struct {
	repo   meta.Repository
	engine download.Engine
	http   *http.Client
	mirror netx.Mirror

	mu     sync.Mutex
	active map[string]chan struct{}
}

// New builds the vanilla installer. It uses client and mirror to read asset
// indexes during planning, and engine for the batch of planned game files.
// A nil mirror uses the official endpoints.
func New(repo meta.Repository, engine download.Engine, client *http.Client, mirror netx.Mirror) Installer {
	if mirror == nil {
		mirror = netx.Official
	}
	return &vanilla{repo: repo, engine: engine, http: client, mirror: mirror, active: make(map[string]chan struct{})}
}

func (v *vanilla) Plan(ctx context.Context, req Request) (*Plan, error) {
	dir, err := versionDir(req)
	if err != nil {
		return nil, err
	}
	p, err := v.makePlan(ctx, req, dir)
	if err != nil {
		return nil, err
	}
	return &p.Plan, nil
}

func (v *vanilla) Install(ctx context.Context, req Request, h task.Handle) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(h.Context(), cancel)
	defer stop()
	if h.Context().Err() != nil {
		cancel()
	}

	h.SetStage("plan")
	dir, err := versionDir(req)
	if err != nil {
		return err
	}
	unlock, err := v.lockRoot(ctx, filepath.Clean(req.Root))
	if err != nil {
		return err
	}
	defer unlock()

	if layer := req.Layer; layer != nil && (layer.Prepare == nil || !pathSegment(layer.VersionID) || layer.VersionID == req.VersionID) {
		return fmt.Errorf("install: invalid child of %q", req.VersionID)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("install: create version directory: %w", err)
	}
	marker, err := gamePath(dir, ".incomplete")
	if err != nil {
		return err
	}
	// A launch-time repair cannot replay an unfinished installer. Only a
	// successful layer install may clear its processor completion marker.
	if info, err := os.Stat(marker); err == nil && info.Size() == int64(len(pendingLayer)) {
		data, err := os.ReadFile(marker)
		if err != nil {
			return err
		}
		if string(data) == pendingLayer {
			return fmt.Errorf("install: retry InstallGame to complete %q", req.VersionID)
		}
	}
	if err := fsutil.WriteFileAtomic(marker, nil, 0o644); err != nil {
		return fmt.Errorf("install: write incomplete marker: %w", err)
	}

	p, err := v.makePlan(ctx, req, dir)
	if err != nil {
		return err
	}
	if req.Layer != nil && p.Version.InheritsFrom != "" {
		return fmt.Errorf("install: %q is not a vanilla parent", req.VersionID)
	}
	h.SetTotal(int64(len(p.Files)), p.Bytes)
	if err := p.saveIndex(); err != nil {
		return err
	}
	files := p.Files
	if req.Verify {
		files, err = deepDiff(ctx, files)
		if err != nil {
			return err
		}
	}

	h.SetStage("download")
	// The engine uses its persistent size+mtime hash cache for the quick
	// difference and only transfers files that need work.
	if _, err := v.engine.Fetch(ctx, files, h); err != nil {
		return fmt.Errorf("install %q: fetch required files: %w", req.VersionID, err)
	}

	h.SetStage("post-process")
	if err := p.finish(ctx, req.Root, dir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// An installed child already has its raw profile. Writing the merged
	// document back would add inherited arguments again on every launch.
	file := filepath.Join(dir, req.VersionID+".json")
	_, statErr := os.Stat(file)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if p.Version.InheritsFrom == "" || errors.Is(statErr, os.ErrNotExist) {
		// A custom repository may supply only the resolved version. If
		// there is no raw child on disk, save it as a standalone document.
		version := *p.Version
		version.InheritsFrom = ""
		data, err := json.Marshal(&version)
		if err != nil {
			return fmt.Errorf("install: encode version JSON: %w", err)
		}
		if err := fsutil.WriteFileAtomic(file, data, 0644); err != nil {
			return fmt.Errorf("install: write version JSON: %w", err)
		}
	}
	if err := os.Remove(marker); err != nil {
		return fmt.Errorf("install: remove incomplete marker: %w", err)
	}
	if req.Layer != nil {
		return v.installLayer(ctx, req, p, h)
	}
	return nil
}

// Installations under the same root can write shared legacy resources. Keep
// the marker and post-processing under one lock, with cancellable waiters.
func (v *vanilla) lockRoot(ctx context.Context, root string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v.mu.Lock()
		done := v.active[root]
		if done == nil {
			done = make(chan struct{})
			v.active[root] = done
			v.mu.Unlock()
			return func() {
				v.mu.Lock()
				defer v.mu.Unlock()
				delete(v.active, root)
				close(done)
			}, nil
		}
		v.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func versionDir(req Request) (string, error) {
	if !pathSegment(req.VersionID) {
		return "", fmt.Errorf("install: invalid version ID %q", req.VersionID)
	}
	return gamePath(req.Root, "versions/"+req.VersionID)
}

func deepDiff(ctx context.Context, files []download.File) ([]download.File, error) {
	pending := make([]download.File, 0, len(files))
	var buf []byte
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Lstat(f.Path)
		if errors.Is(err, os.ErrNotExist) {
			pending = append(pending, f)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("install: inspect %s: %w", f.Path, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("install: %s is not a regular file", f.Path)
		}
		if f.Hash.SHA1 == "" || f.Size > 0 && info.Size() != f.Size {
			pending = append(pending, f)
			continue
		}
		if buf == nil {
			buf = make([]byte, fsutil.HashBufferSize)
		}
		digests, err := fsutil.HashFileBuffer(ctx, f.Path, buf)
		if err != nil {
			return nil, fmt.Errorf("install: verify %s: %w", f.Path, err)
		}
		if digests.SHA1 == f.Hash.SHA1 {
			continue
		}
		// Discard a proven corrupt file so the engine cannot skip it using
		// a cached hash for the same size and timestamp.
		if err := os.Remove(f.Path); err != nil {
			return nil, fmt.Errorf("install: discard corrupt %s: %w", f.Path, err)
		}
		pending = append(pending, f)
	}
	return pending, nil
}
