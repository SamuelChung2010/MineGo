package download

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func localFiles(t *testing.T, n int) []File {
	t.Helper()
	dir := t.TempDir()
	files := make([]File, n)
	for i := range files {
		files[i] = fileAt(filepath.Join(dir, fmt.Sprint(i)), "ok")
		if err := os.WriteFile(files[i].Path, []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func checkClient(requests *atomic.Int64) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{Request: req, StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("ok")), ContentLength: 2}, nil
	})}
}

func TestFetchChecksMatchSerial(t *testing.T) {
	files := localFiles(t, minParallelChecks)
	files[0].Required = false
	files[1].Required = false
	missing := fileAt(filepath.Join(t.TempDir(), "missing"), "ok", "http://files.test/missing")
	files = append(files, missing, missing, File{Path: files[0].Path, Required: true})
	required, optional := errors.New("required check"), errors.New("optional check")
	var serial Report
	for workers := 1; workers <= 4; workers++ {
		var requests atomic.Int64
		e := New(checkClient(&requests), Options{}).(*engine)
		e.cache.hashFile = func(ctx context.Context, path string, buf []byte) (fsutil.Digests, error) {
			switch path {
			case files[0].Path:
				return fsutil.Digests{}, required
			case files[1].Path:
				return fsutil.Digests{}, optional
			}
			return fsutil.HashFileBuffer(ctx, path, buf)
		}
		h := counting(t.Context())
		r, err := e.fetch(t.Context(), files, h, workers)
		if !errors.Is(err, required) || errors.Is(err, optional) || !errors.Is(r.Results[1].Err, optional) {
			t.Fatalf("workers=%d: check failures: %v, %+v", workers, err, r)
		}
		if len(r.Results) != minParallelChecks+1 || requests.Load() != 1 || r.Bytes != missing.Size ||
			h.early.Load() || h.plannedItems != int64(len(r.Results)) || h.plannedBytes != missing.Size ||
			h.items.Load() != h.plannedItems-2 || h.bytes.Load() != r.Bytes {
			t.Fatalf("workers=%d: incorrect progress or duplicates: %+v", workers, r)
		}
		if workers == 1 {
			serial = r
		} else if !reflect.DeepEqual(r, serial) {
			t.Fatalf("workers=%d: %+v, want %+v", workers, r, serial)
		}
		if err := os.Remove(missing.Path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckCancelReleasesOwners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		files := localFiles(t, 2*minParallelChecks)
		e := New(&http.Client{}, Options{Concurrency: 1}).(*engine)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan *byte, len(files))
		e.cache.hashFile = func(c context.Context, path string, buf []byte) (fsutil.Digests, error) {
			if path == files[len(files)-1].Path && c.Err() == nil {
				// A live waiter takes over this still-unchecked file.
				return fsutil.HashFileBuffer(c, path, buf)
			}
			started <- &buf[0]
			<-c.Done()
			return fsutil.Digests{}, c.Err()
		}
		done := make(chan Report, 1)
		h := counting(t.Context())
		go func() {
			r, err := e.Fetch(ctx, files, h)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Fetch: %v", err)
			}
			done <- r
		}()
		synctest.Wait() // All workers are inside hashFile.
		if len(started) != checkWorkers || len(e.active) != len(files) || len(e.slots) != 0 {
			t.Fatalf("checks=%d flights=%d slots=%d", len(started), len(e.active), len(e.slots))
		}
		buffers := make(map[*byte]bool)
		for range checkWorkers {
			buffers[<-started] = true
		}
		if len(buffers) != checkWorkers {
			t.Fatal("workers shared a hash buffer")
		}
		select {
		case <-h.started:
			t.Fatal("SetTotal before checks finished")
		default:
		}
		flights := make([]*flight, len(files))
		for i, f := range files {
			flights[i] = e.active[f.Path]
		}
		waiter := make(chan Report, 1)
		go func() {
			r, err := e.Fetch(t.Context(), files[len(files)-1:], task.Nop(t.Context()))
			if err != nil {
				t.Errorf("takeover: %v", err)
			}
			waiter <- r
		}()
		synctest.Wait()
		cancel()
		r := <-done
		if w := <-waiter; !w.Results[0].Skipped || w.Results[0].Err != nil {
			t.Fatalf("takeover: %+v", w)
		}
		if len(e.active) != 0 || len(started) != 0 || len(r.Results) != len(files) {
			t.Fatalf("flights=%d further checks=%d results=%d", len(e.active), len(started), len(r.Results))
		}
		for i, f := range flights {
			select {
			case <-f.done:
				if !f.cancelled || f.result.Err != context.Canceled || !errors.Is(r.Results[i].Err, context.Canceled) {
					t.Fatalf("file %d: flight=%+v result=%+v", i, f, r.Results[i])
				}
			default:
				t.Fatalf("flight %d still open", i)
			}
		}
	})
}

// A owns a and pauses before claiming b. B owns b and waits for a.
// Neither may wait for the other's transfer during planning.
func TestFetchChecksOverlappingBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requests atomic.Int64
		e := New(checkClient(&requests), Options{Concurrency: 1}).(*engine)
		local := localFiles(t, minParallelChecks)
		dir := t.TempDir()
		a := fileAt(filepath.Join(dir, "a"), "ok", "http://files.test/a")
		b := fileAt(filepath.Join(dir, "b"), "ok", "http://files.test/b")
		gateA, gateB := make(chan struct{}), make(chan struct{})
		e.cache.hashFile = func(ctx context.Context, path string, buf []byte) (fsutil.Digests, error) {
			switch path {
			case local[0].Path:
				<-gateA
			case local[1].Path:
				<-gateB
			}
			return fsutil.HashFileBuffer(ctx, path, buf)
		}
		start := func(files []File) <-chan Report {
			done := make(chan Report, 1)
			go func() {
				h := counting(t.Context())
				r, err := e.Fetch(t.Context(), files, h)
				if err != nil || h.plannedBytes != 2 || h.items.Load() != int64(len(files)) {
					t.Errorf("overlap: %+v, %v, planned %d bytes", r, err, h.plannedBytes)
				}
				done <- r
			}()
			synctest.Wait()
			return done
		}
		first := start([]File{a, local[0], b})
		second := start(append([]File{b, a}, local[1:]...))
		close(gateA)
		synctest.Wait()
		if requests.Load() != 1 {
			t.Fatalf("A must transfer a while B checks: requests=%d", requests.Load())
		}
		close(gateB)
		x, y := <-first, <-second
		if requests.Load() != 2 || x.Results[0].Skipped || !x.Results[2].Skipped ||
			y.Results[0].Skipped || !y.Results[1].Skipped || len(e.active) != 0 {
			t.Fatalf("requests=%d A=%+v B=%+v", requests.Load(), x, y)
		}
	})
}
