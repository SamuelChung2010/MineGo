package download

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/SamuelChung2010/MineGo/core/task"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// spread puts each of n files in its own directory under dir, so the number
// of directories shows how many files have reached the disk.
func spread(dir string, n int, url string) []File {
	files := make([]File, n)
	for i := range files {
		name := strconv.Itoa(i)
		files[i] = fileAt(filepath.Join(dir, name, "file"), "ok", url+"/"+name)
	}
	return files
}

func entries(t *testing.T, dir string) int {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// While every transfer waits on the network, only the 4×Concurrency files
// holding a slot have touched the disk, and the others never do once the
// batch is cancelled.
func TestSlotsBoundFilesInProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requests atomic.Int64
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests.Add(1)
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}
		e := New(client, Options{Concurrency: 2, PerHost: 2})
		dir := t.TempDir()
		files := spread(dir, 40, "http://files.test")
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := e.Fetch(ctx, files, task.Nop(ctx))
			done <- err
		}()
		synctest.Wait()
		if n := entries(t, dir); n != 8 || requests.Load() != 2 {
			t.Fatalf("waiting on the network: %d files on disk, %d requests; want 8 and 2", n, requests.Load())
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled batch: %v", err)
		}
		if n := entries(t, dir); n != 8 {
			t.Fatalf("after cancellation: %d files on disk; want 8", n)
		}
	})
}

// A batch many times larger than the slots completes: every file returns its
// slot.
func TestSlotsReturnedAfterEachFile(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer s.Close()
	e := New(s.Client(), Options{Concurrency: 1})
	dir := t.TempDir()
	files := spread(dir, 40, s.URL)
	done := make(chan error, 1)
	go func() {
		_, err := e.Fetch(t.Context(), files, task.Nop(t.Context()))
		done <- err
	}()
	if err := waitFor(t, done); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		contents(t, f.Path, "ok")
	}
}
