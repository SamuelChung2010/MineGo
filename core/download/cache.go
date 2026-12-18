package download

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

type cacheEntry struct {
	Size, Modified int64
	Hash           Hash
	info           os.FileInfo
}

// The optional disk snapshot is a performance hint in the caller's trusted
// cache directory. Missing, unreadable or malformed snapshots are cache misses.
type hashCache struct {
	mu       sync.Mutex
	path     string
	entries  map[string]cacheEntry
	dirty    bool
	hashFile func(context.Context, string, []byte) (fsutil.Digests, error)
}

func newCache(path string) *hashCache {
	c := &hashCache{path: path, hashFile: fsutil.HashFileBuffer}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &c.entries) != nil {
			c.entries = nil
		}
	}
	if c.entries == nil {
		c.entries = make(map[string]cacheEntry)
	}
	return c
}

func (c *hashCache) flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty || c.path == "" {
		return
	}
	b, err := json.Marshal(c.entries)
	if err == nil && os.MkdirAll(filepath.Dir(c.path), 0755) == nil && fsutil.WriteFileAtomic(c.path, b, 0600) == nil {
		c.dirty = false
	}
}

func (c *hashCache) remember(path string, entry cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[path] = entry
	c.dirty = true
}

// A fileChecker belongs to one serial pass, worker or takeover. Only the cache
// is shared across goroutines, never the scratch buffer.
type fileChecker struct {
	*hashCache
	buf []byte
}

func (c *fileChecker) lookup(ctx context.Context, path string, info os.FileInfo) (Hash, error) {
	c.mu.Lock()
	entry, ok := c.entries[path]
	c.mu.Unlock()
	if ok && entry.Size == info.Size() && entry.Modified == info.ModTime().UnixNano() && (entry.info == nil || os.SameFile(entry.info, info)) {
		if entry.info == nil {
			c.mu.Lock()
			entry.info = info
			c.entries[path] = entry
			c.mu.Unlock()
		}
		return entry.Hash, nil
	}
	if c.buf == nil {
		c.buf = make([]byte, fsutil.HashBufferSize)
	}
	got, err := c.hashFile(ctx, path, c.buf)
	if err != nil {
		return Hash{}, err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return Hash{}, err
	}
	if !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return Hash{}, errors.New("file changed during verification")
	}
	c.remember(path, cacheEntry{info.Size(), info.ModTime().UnixNano(), Hash(got), info})
	return Hash(got), nil
}

func verify(want, got Hash) error {
	for _, d := range []struct{ name, want, got string }{
		{"SHA-1", want.SHA1, got.SHA1},
		{"SHA-256", want.SHA256, got.SHA256},
		{"SHA-512", want.SHA512, got.SHA512},
	} {
		if d.want != "" && !strings.EqualFold(d.want, d.got) {
			return failure{"download.checksum", true, fmt.Errorf("%s checksum mismatch", d.name)}
		}
	}
	return nil
}

func (c *fileChecker) present(ctx context.Context, f File) (bool, error) {
	info, err := os.Lstat(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("target is not a regular file")
	}
	if f.Size > 0 && info.Size() != f.Size {
		return false, nil
	}
	if f.Hash != (Hash{}) {
		got, err := c.lookup(ctx, f.Path, info)
		if err != nil {
			return false, err
		}
		if verify(f.Hash, got) != nil {
			return false, nil
		}
	}
	if f.Executable && info.Mode().Perm()&0100 == 0 {
		if err := os.Chmod(f.Path, info.Mode().Perm()|0100); err != nil {
			return false, err
		}
	}
	return true, nil
}
