package download

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Hold the first wave until all slots are occupied. This proves that the
// requested concurrency is reached even on a fast loopback interface.
func TestIntegrationBatch(t *testing.T) {
	const small, parallel = 200, 8
	payloads := make(map[string]string)
	for i := range small {
		payloads[fmt.Sprintf("/asset-%03d", i)] = fmt.Sprintf("asset %d", i)
	}
	payloads["/client"] = strings.Repeat("a", 20<<20)
	payloads["/runtime"] = strings.Repeat("b", 20<<20)
	var active, hits atomic.Int64
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		if n > parallel {
			t.Errorf("global concurrency = %d", n)
		}
		if n == parallel {
			release()
		}
		select {
		case <-r.Context().Done():
			return
		case <-gate:
		}
		io.WriteString(w, payloads[r.URL.Path])
	}))
	defer s.Close()
	defer release()
	dir := t.TempDir()
	var files []File
	var total int64
	for path, data := range payloads {
		files = append(files, fileAt(filepath.Join(dir, path[1:]), data, s.URL+path))
		total += int64(len(data))
	}
	e := New(s.Client(), Options{Concurrency: parallel, PerHost: parallel})
	mgr := task.NewManager(nil, task.Options{})
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	id := mgr.Start("batch", func(h task.Handle) error {
		r, err := e.Fetch(ctx, files, h)
		if err != nil {
			return err
		}
		if len(r.Results) != len(files) || r.Bytes != total {
			return fmt.Errorf("results=%d bytes=%d", len(r.Results), r.Bytes)
		}
		for i, v := range r.Results {
			if v.Err != nil || v.Skipped || v.Path != files[i].Path || v.Source != files[i].URLs[0] {
				return fmt.Errorf("result %d: %+v", i, v)
			}
		}
		return nil
	})
	if err := mgr.Wait(ctx, id); err != nil {
		t.Fatal(err)
	}
	info := mgr.Snapshot()[0]
	p := info.Progress
	count := int64(len(files))
	if info.State != task.Succeeded || hits.Load() != count || p.Items != count || p.ItemsTotal != count || p.Bytes != total || p.BytesTotal != total {
		t.Fatalf("hits=%d task=%+v", hits.Load(), info)
	}
	for _, f := range files {
		fd, err := os.Open(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		n, err := io.Copy(h, fd)
		fd.Close()
		if err != nil || n != f.Size || fmt.Sprintf("%x", h.Sum(nil)) != f.Hash.SHA256 {
			t.Fatalf("published file %s: %d bytes, %v", f.Path, n, err)
		}
	}
	t.Logf("%d files, %d bytes, reached %d concurrent requests", count, total, parallel)
}

func TestIntegrationProxyRedirectLimitsAcrossFetch(t *testing.T) {
	var mu sync.Mutex
	active := map[string]int{}
	total := 0
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	// All synthetic hostnames terminate at this local proxy. Several distinct
	// source hosts redirect to one shared host with its own smaller limit.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "MineGo-test" {
			t.Errorf("lost injected User-Agent: %q", r.UserAgent())
		}
		host := r.URL.Hostname()
		if strings.HasPrefix(host, "mirror") {
			http.Redirect(w, r, "http://shared.invalid/file", http.StatusFound)
			return
		}
		mu.Lock()
		active[host]++
		total++
		if active[host] > 2 || total > 3 {
			t.Errorf("limit exceeded: %v total=%d", active, total)
		}
		if total == 3 {
			release()
		}
		mu.Unlock()
		// Keep the body open past the headers to exercise slot ownership.
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-gate:
		case <-r.Context().Done():
		}
		mu.Lock()
		total--
		active[host]--
		mu.Unlock()
		io.WriteString(w, "ok")
	}))
	defer proxy.Close()
	defer release()
	client, err := netx.NewClient(netx.Config{ProxyMode: netx.ProxyManual, ProxyURL: proxy.URL, UserAgent: "MineGo-test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	e := New(client, Options{Concurrency: 3, PerHost: 2})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	dir := t.TempDir()
	done := make(chan error, 20)
	for i := range 20 {
		host := fmt.Sprintf("mirror%d.invalid", i)
		if i%3 == 0 {
			host = "other.invalid"
		}
		f := fileAt(filepath.Join(dir, fmt.Sprint(i)), "ok", "http://"+host+"/file")
		go func() { _, err := e.Fetch(ctx, []File{f}, task.Nop(ctx)); done <- err }()
	}
	for range 20 {
		if err := waitFor(t, done); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIntegrationTaskError(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "bad") }))
	defer s.Close()
	e := New(s.Client(), Options{})
	f := fileAt(filepath.Join(t.TempDir(), "file"), "new", s.URL+"?signature=private")
	mgr := task.NewManager(nil, task.Options{})
	id := mgr.Start("verify", func(h task.Handle) error { _, err := e.Fetch(h.Context(), []File{f}, h); return err })
	if err := mgr.Wait(t.Context(), id); err == nil {
		t.Fatal("accepted invalid download")
	}
	info := mgr.Snapshot()[0]
	if info.State != task.Failed || info.Err == nil || info.Err.Code != "download.checksum" || !info.Err.Retryable || strings.Contains(info.Err.Message, "private") {
		t.Fatalf("task: %+v", info)
	}
}
