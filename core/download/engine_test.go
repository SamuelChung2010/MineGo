package download

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func fileAt(path, body string, urls ...string) File {
	return File{Path: path, Size: int64(len(body)), Hash: Hash{SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}, URLs: urls, Required: true}
}
func contents(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatalf("%s = %q, %v, want %q", path, b, err, want)
	}
}
func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(8 * time.Second):
		t.Fatal("timed out waiting for test event")
		var zero T
		return zero
	}
}

type counter struct {
	task.Handle
	started                    chan struct{}
	first                      chan struct{}
	once                       sync.Once
	plannedItems, plannedBytes int64
	items, total, bytes        atomic.Int64
	early                      atomic.Bool
}

func counting(ctx context.Context) *counter {
	return &counter{Handle: task.Nop(ctx), started: make(chan struct{}), first: make(chan struct{})}
}
func (h *counter) SetTotal(i, b int64) {
	h.plannedItems = i
	h.plannedBytes = b
	h.total.Store(b)
	close(h.started)
}
func (h *counter) AddTotal(_, b int64) { h.total.Add(b) }
func (h *counter) Add(i, b int64) {
	select {
	case <-h.started:
	default:
		h.early.Store(true)
	}
	h.items.Add(i)
	h.bytes.Add(b)
	if b > 0 {
		h.once.Do(func() { close(h.first) })
	}
}

func TestSingleFlight(t *testing.T) {
	var hits atomic.Int64
	gate := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-gate:
			io.WriteString(w, "payload")
		case <-r.Context().Done():
		}
	}))
	defer s.Close()
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	e := New(s.Client(), Options{})
	f := fileAt(filepath.Join(t.TempDir(), "file"), "payload", s.URL)
	const n = 50
	done := make(chan error, n)
	var bytes atomic.Int64
	for range n {
		h := counting(t.Context())
		go func() {
			report, err := e.Fetch(t.Context(), []File{f, f}, h)
			if len(report.Results) != 1 || report.Bytes != h.bytes.Load() || h.early.Load() {
				t.Errorf("bad progress/report: %+v", report)
			}
			bytes.Add(report.Bytes)
			done <- err
		}()
		waitFor(t, h.started)
	}
	release()
	for range n {
		if err := waitFor(t, done); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 || bytes.Load() != f.Size {
		t.Fatalf("hits=%d bytes=%d", hits.Load(), bytes.Load())
	}
	contents(t, f.Path, "payload")
}

func TestSingleCancelWaiterAndOwner(t *testing.T) {
	var hits atomic.Int64
	first := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(first)
			<-r.Context().Done()
			return
		}
		io.WriteString(w, "ok")
	}))
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := fileAt(filepath.Join(t.TempDir(), "target"), "ok", s.URL)
	e := New(s.Client(), Options{})
	start := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		h := counting(t.Context())
		go func() { _, err := e.Fetch(ctx, []File{f}, h); done <- err }()
		waitFor(t, h.started)
		return done
	}
	owner := start(ctx)
	waitFor(t, first)
	survivor := start(t.Context())
	other, stop := context.WithCancel(t.Context())
	waiter := start(other)
	stop()
	if err := waitFor(t, waiter); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter: %v", err)
	}
	cancel()
	if err := waitFor(t, owner); !errors.Is(err, context.Canceled) {
		t.Fatalf("owner: %v", err)
	}
	if err := waitFor(t, survivor); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("requests = %d", hits.Load())
	}
}

func TestVerifyFallbackRequiredOptionalAndProgress(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/size":
			io.WriteString(w, "too long")
		case "/hash":
			io.WriteString(w, "bad")
		case "/good":
			io.WriteString(w, "new")
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	dir := t.TempDir()
	f := fileAt(filepath.Join(dir, "target"), "new", s.URL+"/size", s.URL+"/hash?private=hidden")
	if err := os.WriteFile(f.Path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	e := New(s.Client(), Options{})
	optional := File{Path: filepath.Join(dir, "optional"), URLs: []string{s.URL + "/missing"}}
	other := fileAt(filepath.Join(dir, "required"), "new", s.URL+"/missing")
	report, err := e.Fetch(t.Context(), []File{f, optional, other}, task.Nop(t.Context()))
	if err == nil || len(report.Results) != 3 || report.Results[1].Err == nil {
		t.Fatalf("%+v %v", report, err)
	}
	for _, part := range []string{f.Path, other.Path, "/size", "size mismatch", "/hash", "SHA-256", "HTTP 404"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("missing %q in %v", part, err)
		}
	}
	if strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), optional.Path) {
		t.Fatalf("leaked optional error or query: %v", err)
	}
	contents(t, f.Path, "old")
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("leftovers: %v", entries)
	}
	f.URLs = append(f.URLs, s.URL+"/good")
	h := counting(t.Context())
	report, err = e.Fetch(t.Context(), []File{optional, f}, h)
	if err != nil || report.Results[0].Err == nil || report.Results[1].Source != s.URL+"/good" {
		t.Fatalf("%+v %v", report, err)
	}
	if h.early.Load() || h.plannedItems != 2 || h.plannedBytes != 3 || h.items.Load() != 1 || h.bytes.Load() != 6 || report.Bytes != 6 || h.total.Load() != 6 {
		t.Fatalf("incorrect progress: %+v", report)
	}
	contents(t, f.Path, "new")
}

func TestExistingHashCache(t *testing.T) {
	dir := t.TempDir()
	f := fileAt(filepath.Join(dir, "local"), "abc")
	f.Executable = true
	if err := os.WriteFile(f.Path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := Options{HashCachePath: filepath.Join(dir, "cache", "hashes.json")}
	reads := 0
	for pass := range 2 {
		e := New(&http.Client{}, opts).(*engine)
		e.cache.hashFile = func(ctx context.Context, path string, buf []byte) (fsutil.Digests, error) {
			reads++
			return fsutil.HashFileBuffer(ctx, path, buf)
		}
		for range 2 {
			h := counting(t.Context())
			r, err := e.Fetch(t.Context(), []File{f}, h)
			if err != nil || !r.Results[0].Skipped || r.Bytes != 0 || h.plannedItems != 1 || h.items.Load() != 1 || h.plannedBytes != 0 {
				t.Fatalf("skip: %+v %v", r, err)
			}
		}
		if reads != 1 {
			t.Fatalf("pass %d: hashed %d times", pass, reads)
		}
		if pass == 1 {
			info, err := os.Stat(f.Path)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode()&0100 == 0 {
				t.Fatal("missing executable bit")
			}
			if err := os.WriteFile(f.Path, []byte("bad"), 0600); err != nil {
				t.Fatal(err)
			}
			changed := info.ModTime().Add(2 * time.Second)
			if err := os.Chtimes(f.Path, changed, changed); err != nil {
				t.Fatal(err)
			}
			if _, err := e.Fetch(t.Context(), []File{f}, task.Nop(t.Context())); err == nil || reads != 2 {
				t.Fatalf("stale cache hit: %v, reads %d", err, reads)
			}
		}
	}
}

func TestDuplicateRequirementsAndEveryHash(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "abc") }))
	defer s.Close()
	e := New(s.Client(), Options{})
	f := fileAt(filepath.Join(t.TempDir(), "file"), "abc", s.URL)
	for _, bad := range []Hash{{SHA1: "bad"}, {SHA512: "bad"}} {
		extra := File{Path: f.Path, Hash: bad}
		r, err := e.Fetch(t.Context(), []File{extra, f}, task.Nop(t.Context()))
		var code interface{ ErrorCode() string }
		if !errors.As(err, &code) || code.ErrorCode() != "download.checksum" || len(r.Results) != 1 {
			t.Fatalf("weaker duplicate won: %+v %v", r, err)
		}
		if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
			t.Fatalf("bad file published: %v", err)
		}
	}
	conflict := f
	conflict.Size++
	if _, err := e.Fetch(t.Context(), []File{f, conflict}, task.Nop(t.Context())); err == nil {
		t.Fatal("conflicting sizes accepted")
	}
}

func TestPublishedBatchSkipsWithoutRehash(t *testing.T) {
	var hits atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); io.WriteString(w, "data") }))
	defer s.Close()
	dir := t.TempDir()
	files := []File{fileAt(filepath.Join(dir, "a"), "data", s.URL), fileAt(filepath.Join(dir, "sub", "b"), "data", s.URL)}
	e := New(s.Client(), Options{}).(*engine)
	if _, err := e.Fetch(t.Context(), files, task.Nop(t.Context())); err != nil {
		t.Fatal(err)
	}
	e.cache.hashFile = func(context.Context, string, []byte) (fsutil.Digests, error) {
		return fsutil.Digests{}, errors.New("unexpected rehash")
	}
	for range 2 {
		h := counting(t.Context())
		r, err := e.Fetch(t.Context(), files, h)
		if err != nil || !r.Results[0].Skipped || !r.Results[1].Skipped || r.Bytes != 0 || h.plannedItems != 2 || h.items.Load() != 2 || hits.Load() != 2 {
			t.Fatalf("cached batch: %+v %v", r, err)
		}
	}
}

func TestCancelQueuedRequest(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var hits atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		io.WriteString(w, "ok")
	}))
	defer s.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	e := New(s.Client(), Options{Concurrency: 1})
	dir := t.TempDir()
	first := fileAt(filepath.Join(dir, "first"), "ok", s.URL)
	second := fileAt(filepath.Join(dir, "second"), "ok", s.URL)
	done := make(chan error, 1)
	go func() { _, err := e.Fetch(t.Context(), []File{first}, task.Nop(t.Context())); done <- err }()
	waitFor(t, entered)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := e.Fetch(ctx, []File{second}, task.Nop(ctx)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued cancellation: %v", err)
	}
	unblock()
	if err := waitFor(t, done); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Fetch(t.Context(), []File{second}, task.Nop(t.Context())); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("requests = %d", hits.Load())
	}
}

func TestFetchHashBufferPerBatch(t *testing.T) {
	e := New(&http.Client{}, Options{}).(*engine)
	var buffers []*byte
	e.cache.hashFile = func(ctx context.Context, path string, buf []byte) (fsutil.Digests, error) {
		if len(buf) < fsutil.HashBufferSize {
			t.Fatalf("short hash buffer: %d", len(buf))
		}
		buffers = append(buffers, &buf[0])
		return fsutil.HashFileBuffer(ctx, path, buf)
	}
	for range 2 {
		dir := t.TempDir()
		files := make([]File, 2)
		for i, body := range []string{"abc", "d"} {
			files[i] = fileAt(filepath.Join(dir, fmt.Sprint(i)), body)
			if err := os.WriteFile(files[i].Path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.Fetch(t.Context(), files, task.Nop(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	if len(buffers) != 4 || buffers[0] != buffers[1] || buffers[2] != buffers[3] || buffers[0] == buffers[2] {
		t.Fatalf("expected one distinct buffer per batch, got %v", buffers)
	}
}

// BenchmarkFetchUncached starts each batch with an empty hash cache. All
// files are already present, so each one is verified without a transfer.
func BenchmarkFetchUncached(b *testing.B) {
	for _, n := range []int{128, 4096} {
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			dir := b.TempDir()
			files := make([]File, n)
			for i := range files {
				body := fmt.Sprintf("%0*d", 16<<10, i)
				files[i] = fileAt(filepath.Join(dir, fmt.Sprint(i)), body)
				if err := os.WriteFile(files[i].Path, []byte(body), 0600); err != nil {
					b.Fatal(err)
				}
			}
			ctx := b.Context()
			h := task.Nop(ctx)
			b.ReportAllocs()
			for b.Loop() {
				e := New(&http.Client{}, Options{})
				if _, err := e.Fetch(ctx, files, h); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
