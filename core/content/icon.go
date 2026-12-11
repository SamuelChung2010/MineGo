package content

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/netx"
)

// iconCache fetches project icons and keeps them on disk, one file per URL
// (named by the URL's SHA-256), evicting the least recently used when the
// directory grows past maxAll. The cache is best effort: failing to write
// it never fails a fetch.
type iconCache struct {
	http   *http.Client
	files  netx.Mirror
	dir    string // "" keeps nothing on disk
	maxOne int64
	maxAll int64

	mu    sync.Mutex
	total int64 // bytes in dir; -1 until counted
}

func (c *iconCache) get(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("content: icon URL %q is not an http(s) URL", raw)
	}
	sum := sha256.Sum256([]byte(raw))
	path := ""
	if c.dir != "" {
		path = filepath.Join(c.dir, hex.EncodeToString(sum[:]))
		if b, hit, err := c.readCached(path, raw); hit {
			if err != nil {
				return nil, err
			}
			now := time.Now()
			os.Chtimes(path, now, now) // recency for eviction; best effort
			return b, nil
		}
	}
	var last error
	for _, candidate := range c.files.Candidates(raw) {
		b, err := c.fetch(ctx, candidate)
		if err == nil {
			if path != "" {
				c.store(path, b)
			}
			return b, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		last = err
	}
	return nil, last
}

// readCached reads a cached icon with a strict c.maxOne byte bound.
func (c *iconCache) readCached(path, raw string) (b []byte, hit bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, false, nil
	}
	if info.Size() > c.maxOne {
		return nil, true, fmt.Errorf("content: icon %s is larger than %d bytes", raw, c.maxOne)
	}
	b, err = io.ReadAll(io.LimitReader(f, c.maxOne+1))
	if err != nil || len(b) == 0 {
		return nil, false, nil
	}
	if int64(len(b)) > c.maxOne {
		return nil, true, fmt.Errorf("content: icon %s is larger than %d bytes", raw, c.maxOne)
	}
	return b, true, nil
}

// fetch downloads one icon, refusing what is too large or not an image.
func (c *iconCache) fetch(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("content: icon request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("content: icon: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{URL: u, Status: resp.StatusCode}
	}
	if resp.ContentLength > c.maxOne {
		return nil, fmt.Errorf("content: icon %s is larger than %d bytes", u, c.maxOne)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, c.maxOne+1))
	if err != nil {
		return nil, fmt.Errorf("content: icon %s: %w", u, err)
	}
	if int64(len(b)) > c.maxOne {
		return nil, fmt.Errorf("content: icon %s is larger than %d bytes", u, c.maxOne)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") && !strings.HasPrefix(http.DetectContentType(b), "image/") {
		return nil, fmt.Errorf("content: %s is not an image", u)
	}
	return b, nil
}

// store writes an icon and evicts old ones when the cache is over its limit.
func (c *iconCache) store(path string, b []byte) {
	if os.MkdirAll(c.dir, 0o755) != nil || fsutil.WriteFileAtomic(path, b, 0o644) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.total < 0 {
		c.total = c.evict(-1)
	} else {
		c.total += int64(len(b))
	}
	if c.total > c.maxAll {
		c.total = c.evict(c.maxAll * 3 / 4)
	}
}

// evict removes the least recently used icons until the cache holds at most
// target bytes (target < 0 only counts) and returns the bytes left.
func (c *iconCache) evict(target int64) int64 {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return 0
	}
	type icon struct {
		path string
		size int64
		used time.Time
	}
	var icons []icon
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		icons = append(icons, icon{filepath.Join(c.dir, e.Name()), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if target < 0 {
		return total
	}
	slices.SortFunc(icons, func(a, b icon) int { return cmp.Or(a.used.Compare(b.used), strings.Compare(a.path, b.path)) })
	for _, i := range icons {
		if total <= target {
			break
		}
		if os.Remove(i.path) == nil {
			total -= i.size
		}
	}
	return total
}
