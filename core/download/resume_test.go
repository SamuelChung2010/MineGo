package download

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/task"
)

// T13. Wait for actual body progress before cancelling via the task, then
// create a fresh engine to prove that resume works across process lifetimes.
func TestCancelAndResume(t *testing.T) {
	for _, mode := range []string{"suffix", "ignored", "wrong-start", "wrong-end", "wrong-total", "changed-tag", "missing-tag", "unsatisfied", "bad-suffix", "weak-tag", "damaged-prefix"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int64
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hit := hits.Add(1)
				if r.Header.Get("Accept-Encoding") != "identity" {
					t.Error("range offsets need identity encoding")
				}
				w.Header().Set("ETag", `"one"`)
				if hit == 1 {
					if mode == "weak-tag" {
						w.Header().Set("ETag", `W/"one"`)
					}
					w.Header().Set("Content-Length", "6")
					io.WriteString(w, "abc")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				if hit == 3 || mode == "weak-tag" {
					if r.Header.Get("Range") != "" || r.Header.Get("If-Range") != "" {
						t.Error("expected clean restart")
					}
					io.WriteString(w, "abcdef")
					return
				}
				if r.Header.Get("Range") != "bytes=3-" || r.Header.Get("If-Range") != `"one"` {
					t.Errorf("resume headers: %v", r.Header)
				}
				if mode == "ignored" {
					io.WriteString(w, "abcdef")
					return
				}
				if mode == "unsatisfied" {
					w.WriteHeader(416)
					return
				}
				span, suffix := "bytes 3-5/6", "def"
				switch mode {
				case "wrong-start":
					span = "bytes 2-5/6"
				case "wrong-end":
					span = "bytes 3-4/6"
				case "wrong-total":
					span = "bytes 3-5/7"
				case "changed-tag":
					w.Header().Set("ETag", `"two"`)
				case "missing-tag":
					w.Header().Del("ETag")
				case "bad-suffix":
					suffix = "xyz"
				}
				w.Header().Set("Content-Range", span)
				w.WriteHeader(206)
				io.WriteString(w, suffix)
			}))
			defer s.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			dir := t.TempDir()
			f := fileAt(filepath.Join(dir, "target"), "abcdef", s.URL)
			h := counting(ctx)
			done := make(chan error, 1)
			go func() {
				report, err := New(s.Client(), Options{}).Fetch(t.Context(), []File{f}, h)
				if report.Bytes != 3 || !errors.Is(report.Results[0].Err, context.Canceled) {
					t.Errorf("cancel report: %+v", report)
				}
				done <- err
			}()
			waitFor(t, h.first)
			cancel()
			if err := waitFor(t, done); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel: %v", err)
			}
			if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
				t.Fatalf("partial target exposed: %v", err)
			}
			if mode == "damaged-prefix" {
				// Even without a manifest digest, a same-size damaged local
				// prefix must never be joined to a valid suffix.
				f.Hash = Hash{}
				if err := os.WriteFile(partialPath(f.Path), []byte("xyz"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			h2 := counting(t.Context())
			report, err := New(s.Client(), Options{}).Fetch(t.Context(), []File{f}, h2)
			if err != nil {
				t.Fatal(err)
			}
			wantHits, wantBytes, planned := int64(3), int64(6), int64(3)
			switch mode {
			case "suffix":
				wantHits = 2
				wantBytes = 3
			case "ignored":
				wantHits = 2
			case "weak-tag":
				wantHits = 2
				planned = 6
			case "bad-suffix":
				wantBytes = 9
			}
			if hits.Load() != wantHits || report.Bytes != wantBytes || h2.bytes.Load() != wantBytes || h2.total.Load() != wantBytes || h2.plannedBytes != planned {
				t.Fatalf("hits=%d bytes=%d total=%d planned=%d", hits.Load(), report.Bytes, h2.total.Load(), h2.plannedBytes)
			}
			contents(t, f.Path, "abcdef")
			if entries, _ := os.ReadDir(dir); len(entries) != 1 {
				t.Fatalf("leftovers: %v", entries)
			}
		})
	}
}

func TestStallSwitchSource(t *testing.T) {
	for _, mode := range []string{"body", "headers", "trickle"} {
		t.Run(mode, func(t *testing.T) {
			stopped := make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/good" {
					io.WriteString(w, "complete")
					return
				}
				defer close(stopped)
				if mode == "headers" {
					<-r.Context().Done()
					return
				}
				io.WriteString(w, "x")
				w.(http.Flusher).Flush()
				if mode == "body" {
					<-r.Context().Done()
					return
				}
				tick := time.NewTicker(15 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-r.Context().Done():
						return
					case <-tick.C:
						io.WriteString(w, "x")
						w.(http.Flusher).Flush()
					}
				}
			}))
			defer s.Close()
			opts := Options{Concurrency: 1, StallTimeout: 150 * time.Millisecond}
			if mode == "trickle" {
				opts.MinBytesPerSecond = 1024
			}
			// The only upper bound is ctx: a stalled source must be abandoned
			// before ctx expires, or Fetch fails. A tighter wall-clock limit
			// flaked on loaded Windows CI runners (#59).
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			f := fileAt(filepath.Join(t.TempDir(), "file"), "complete", s.URL+"/slow", s.URL+"/good")
			f.Size = 0
			h := counting(ctx)
			start := time.Now()
			report, err := New(s.Client(), opts).Fetch(ctx, []File{f}, h)
			elapsed := time.Since(start)
			if err != nil || report.Results[0].Source != s.URL+"/good" || elapsed < opts.StallTimeout {
				t.Fatalf("fallback after %v: %+v %v", elapsed, report, err)
			}
			waitFor(t, stopped)
			if report.Bytes != h.bytes.Load() || report.Bytes != h.total.Load() || mode != "headers" && report.Bytes <= 8 {
				t.Fatalf("progress: %+v", report)
			}
			contents(t, f.Path, "complete")
		})
	}
}

func TestRetryBackoffAndCancel(t *testing.T) {
	for _, abort := range []bool{false, true} {
		t.Run(fmt.Sprint(abort), func(t *testing.T) {
			var hits atomic.Int64
			first := make(chan time.Time, 1)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) == 1 {
					first <- time.Now()
					w.WriteHeader(503)
					return
				}
				io.WriteString(w, "ok")
			}))
			defer s.Close()
			f := fileAt(filepath.Join(t.TempDir(), "file"), "ok", s.URL)
			delay := 30 * time.Millisecond
			if abort {
				delay = time.Hour
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := New(s.Client(), Options{Retries: 1, Backoff: delay}).Fetch(ctx, []File{f}, task.Nop(ctx))
				done <- err
			}()
			start := waitFor(t, first)
			if abort {
				cancel()
			}
			err := waitFor(t, done)
			if abort {
				if !errors.Is(err, context.Canceled) || hits.Load() != 1 {
					t.Fatalf("cancel: %v hits=%d", err, hits.Load())
				}
			} else if err != nil || hits.Load() != 2 || time.Since(start) < delay {
				t.Fatalf("retry: %v hits=%d", err, hits.Load())
			}
		})
	}
}

func TestTruncatedBodyResumesOnRetry(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		if r.Header.Get("Range") == "" {
			w.Header().Set("Content-Length", "6")
			io.WriteString(w, "abc")
			return
		}
		if r.Header.Get("If-Range") != "Wed, 21 Oct 2015 07:28:00 GMT" {
			t.Error("missing date validator")
		}
		w.Header().Set("Content-Range", "bytes 3-5/6")
		w.WriteHeader(206)
		io.WriteString(w, "def")
	}))
	defer s.Close()
	f := fileAt(filepath.Join(t.TempDir(), "file"), "abcdef", s.URL)
	report, err := New(s.Client(), Options{Retries: 1, Backoff: time.Millisecond}).Fetch(t.Context(), []File{f}, task.Nop(t.Context()))
	if err != nil || report.Bytes != 6 {
		t.Fatalf("retry: %+v %v", report, err)
	}
	contents(t, f.Path, "abcdef")
}
