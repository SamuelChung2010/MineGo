package instance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNewFileStoreRejectsEmptyPath(t *testing.T) {
	for _, p := range []string{"", "   "} {
		if _, err := NewFileStore(p); err == nil {
			t.Errorf("NewFileStore(%q) succeeded, want error", p)
		}
	}
}

func TestFileStoreMissingReturnsEmpty(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "instances.json")

	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("List = %+v, want empty", list)
	}
	if _, err := store.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get missing err = %v, want ErrNotFound", err)
	}
	if err := store.Delete(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete missing err = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory %s should not be created before Save", dir)
	}
}

func TestFileStoreSaveGetListDeleteRoundTrip(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store, err := NewFileStore(filepath.Join(dir, "instances.json"))
	if err != nil {
		t.Fatal(err)
	}

	played := time.Date(2026, 12, 9, 12, 30, 0, 0, time.UTC)
	first := Instance{
		ID:          "inst-1.21.4",
		Name:        "Vanilla 1.21.4",
		VersionID:   "1.21.4",
		Isolated:    true,
		JavaPath:    filepath.Join(dir, "jdk", "bin", "java"),
		MaxMemoryMB: 4096,
		JVMArgs:     []string{"-XX:+UseG1GC", "-Dfoo=bar"},
		LastPlayed:  played,
	}
	second := Instance{
		ID:        "inst-1.20.1",
		Name:      "Fabric 1.20.1",
		VersionID: "fabric-loader-0.16.10-1.20.1",
		Isolated:  false,
	}

	if err := store.Save(ctx, first); err != nil {
		t.Fatalf("Save first: %v", err)
	}
	// Mutating caller's slice after Save must not affect stored data.
	first.JVMArgs[0] = "MUTATED"

	if err := store.Save(ctx, second); err != nil {
		t.Fatalf("Save second: %v", err)
	}

	gotFirst, err := store.Get(ctx, first.ID)
	if err != nil {
		t.Fatalf("Get first: %v", err)
	}
	if gotFirst.Name != first.Name || gotFirst.VersionID != first.VersionID || !gotFirst.Isolated ||
		gotFirst.MaxMemoryMB != 4096 || !gotFirst.LastPlayed.Equal(played) ||
		!slices.Equal(gotFirst.JVMArgs, []string{"-XX:+UseG1GC", "-Dfoo=bar"}) {
		t.Fatalf("Get first mismatch: %+v", gotFirst)
	}

	// Upsert preserves order.
	firstUpdated := gotFirst
	firstUpdated.Name = "Vanilla 1.21.4 Updated"
	if err := store.Save(ctx, firstUpdated); err != nil {
		t.Fatalf("Save update: %v", err)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ID != "inst-1.21.4" || list[0].Name != "Vanilla 1.21.4 Updated" || list[1].ID != "inst-1.20.1" {
		t.Fatalf("List order/content mismatch: %+v", list)
	}

	if err := store.Delete(ctx, first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Get(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete err = %v, want ErrNotFound", err)
	}
	list, err = store.List(ctx)
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if len(list) != 1 || list[0].ID != "inst-1.20.1" {
		t.Fatalf("List after Delete = %+v", list)
	}
}

func TestFileStoreValidationAndContext(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "instances.json"))
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	for _, tc := range []struct {
		name string
		in   Instance
	}{
		{"empty id", Instance{Name: "No ID"}},
		{"whitespace id", Instance{ID: "   "}},
		{"negative memory", Instance{ID: "a", MaxMemoryMB: -1}},
		{"traversal versionId", Instance{ID: "a", VersionID: "../evil"}},
		{"slash versionId", Instance{ID: "a", VersionID: "a/b"}},
		{"backslash versionId", Instance{ID: "a", VersionID: `a\b`}},
		{"dotdot versionId", Instance{ID: "a", VersionID: ".."}},
	} {
		if err := store.Save(ctx, tc.in); err == nil {
			t.Errorf("Save(%s) succeeded, want error", tc.name)
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.List(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("List(cancelled) = %v, want context.Canceled", err)
	}
	if _, err := store.Get(cancelled, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Get(cancelled) = %v, want context.Canceled", err)
	}
	if err := store.Save(cancelled, Instance{ID: "a"}); !errors.Is(err, context.Canceled) {
		t.Errorf("Save(cancelled) = %v, want context.Canceled", err)
	}
	if err := store.Delete(cancelled, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete(cancelled) = %v, want context.Canceled", err)
	}
}

func TestFileStoreSchemaUpgradeAndFuture(t *testing.T) {
	t.Run("v0 upgrades to v1", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "instances.json")
		raw := `{"instances":[{"id":"legacy","name":"Legacy","versionId":"1.12.2","isolated":true}]}`
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		list, err := store.List(t.Context())
		if err != nil {
			t.Fatalf("List v0: %v", err)
		}
		if len(list) != 1 || list[0].ID != "legacy" || !list[0].Isolated {
			t.Fatalf("upgraded list = %+v", list)
		}
	})

	t.Run("future schema untouched", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "instances.json")
		raw := []byte(`{"schema": 42, "instances": []}`)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.List(t.Context())
		if !errors.Is(err, ErrUnsupportedSchema) {
			t.Fatalf("List future schema err = %v, want ErrUnsupportedSchema", err)
		}
		if err := store.Save(t.Context(), Instance{ID: "new", VersionID: "1.21.4"}); !errors.Is(err, ErrUnsupportedSchema) {
			t.Fatalf("Save over future schema err = %v, want ErrUnsupportedSchema", err)
		}
		if _, statErr := os.Stat(path + ".bak"); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("future schema should not create .bak, stat err = %v", statErr)
		}
		got, _ := os.ReadFile(path)
		if !bytes.Equal(got, raw) {
			t.Errorf("future schema file was modified")
		}
	})
}

func TestFileStoreCorruptBackupAndDefaults(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"invalid json", `{broken`},
		{"empty", ``},
		{"null", `null`},
		{"array", `[]`},
		{"bad instances field", `{"schema": 1, "instances": "nope"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "instances.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := NewFileStore(path)
			if err != nil {
				t.Fatal(err)
			}

			list, err := store.List(t.Context())
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("List err = %v, want ErrCorrupt", err)
			}
			var ce *CorruptError
			if !errors.As(err, &ce) || ce.BackupPath != path+".bak" {
				t.Fatalf("CorruptError = %+v", ce)
			}
			if len(list) != 0 {
				t.Errorf("List returned %+v, want empty default", list)
			}
			bak, readErr := os.ReadFile(path + ".bak")
			if readErr != nil || string(bak) != tc.content {
				t.Errorf("backup = %q, err=%v; want %q", bak, readErr, tc.content)
			}

			// Subsequent List returns empty cleanly.
			again, err := store.List(t.Context())
			if err != nil || len(again) != 0 {
				t.Errorf("second List = (%+v, %v), want (nil, nil)", again, err)
			}
		})
	}
}

func TestFileStoreConcurrentSaveAndList(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(filepath.Join(dir, "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	const workers = 10
	const iters = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters*2)
	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range iters {
				in := Instance{
					ID:          fmt.Sprintf("inst-%d", id),
					Name:        fmt.Sprintf("Instance %d.%d", id, i),
					VersionID:   "1.21.4",
					Isolated:    i%2 == 0,
					MaxMemoryMB: 1024 + i,
				}
				if err := store.Save(ctx, in); err != nil {
					errs <- fmt.Errorf("worker %d save: %w", id, err)
					return
				}
				if _, err := store.List(ctx); err != nil {
					errs <- fmt.Errorf("worker %d list: %w", id, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("final List: %v", err)
	}
	if len(list) != workers {
		t.Fatalf("final List has %d instances, want %d", len(list), workers)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Errorf("leftover temp file: %s", entry.Name())
		}
	}
}

// Regression test for PR #34 review: concurrent Save calls across separate
// FileStore instances pointing to the same file must coordinate as one
// transaction and never drop committed records.
func TestMultipleFileStoresConcurrentSavePreservesAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instances.json")
	ctx := t.Context()

	initial, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Save(ctx, Instance{ID: "existing", Name: "Existing", VersionID: "1.21.4"}); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	const writers = 24
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			st, err := NewFileStore(path)
			if err != nil {
				errs <- err
				return
			}
			in := Instance{
				ID:        fmt.Sprintf("inst-%02d", id),
				Name:      fmt.Sprintf("Instance %d", id),
				VersionID: "1.21.4",
			}
			if err := st.Save(ctx, in); err != nil {
				errs <- fmt.Errorf("writer %d save: %w", id, err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	list, err := initial.List(ctx)
	if err != nil {
		t.Fatalf("final List: %v", err)
	}
	if len(list) != writers+1 {
		t.Fatalf("final List has %d instances, want %d", len(list), writers+1)
	}
	seen := make(map[string]bool, len(list))
	for _, in := range list {
		seen[in.ID] = true
	}
	if !seen["existing"] {
		t.Errorf("missing initial instance %q", "existing")
	}
	for i := range writers {
		id := fmt.Sprintf("inst-%02d", i)
		if !seen[id] {
			t.Errorf("missing saved instance %q", id)
		}
	}
}

func TestFileStoreListFromReadOnlyDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ro-data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "instances.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := store.Save(ctx, Instance{ID: "ro-1", Name: "RO", VersionID: "1.21.4"}); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path + ".lock")

	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if f, err := os.CreateTemp(dir, "probe-*"); err == nil {
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		t.Skip("filesystem does not enforce read-only directory permissions")
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List from read-only dir: %v", err)
	}
	if len(list) != 1 || list[0].ID != "ro-1" {
		t.Errorf("List = %+v, want [ro-1]", list)
	}
}

type spyContext struct {
	context.Context
	once    sync.Once
	checked chan struct{}
}

func (c *spyContext) Err() error {
	c.once.Do(func() { close(c.checked) })
	return c.Context.Err()
}

func TestFileStoreQueuedSaveRespectsCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "instances.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// Hold the OS file lock externally so the first Save acquires store.mu and
	// blocks waiting on the file lock.
	extLock, err := lockFile(ctx, path+".lock", true)
	if err != nil {
		t.Fatalf("acquire external lock: %v", err)
	}

	err1Ch := make(chan error, 1)
	go func() {
		err1Ch <- store.Save(ctx, Instance{ID: "first", Name: "First", VersionID: "1.21.4"})
	}()

	// Wait deterministically until goroutine 1 holds store.mu.
	for store.mu.TryLock() {
		store.mu.Unlock()
		runtime.Gosched()
	}

	ctx2, cancel2 := context.WithCancel(ctx)
	spy := &spyContext{Context: ctx2, checked: make(chan struct{})}
	err2Ch := make(chan error, 1)
	go func() {
		err2Ch <- store.Save(spy, Instance{ID: "second", Name: "Second", VersionID: "1.21.4"})
	}()

	// Wait until goroutine 2 has passed its initial ctx.Err() check, then
	// cancel before releasing the external lock.
	<-spy.checked
	cancel2()
	unlockFile(extLock)

	if err := <-err1Ch; err != nil {
		t.Fatalf("first Save failed: %v", err)
	}
	if err := <-err2Ch; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled queued Save err = %v, want context.Canceled", err)
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].ID != "first" {
		t.Fatalf("List = %+v, want only [first]", list)
	}
}

func TestGameDirAndVersionDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".minecraft")

	got, err := GameDir(root, Instance{ID: "a", VersionID: "1.21.4", Isolated: false})
	if err != nil {
		t.Fatalf("non-isolated GameDir: %v", err)
	}
	if got != root {
		t.Errorf("non-isolated GameDir = %q, want %q", got, root)
	}

	got, err = GameDir(root, Instance{ID: "a", VersionID: "1.21.4", Isolated: true})
	if err != nil {
		t.Fatalf("isolated GameDir: %v", err)
	}
	want := filepath.Join(root, "versions", "1.21.4")
	if got != want {
		t.Errorf("isolated GameDir = %q, want %q", got, want)
	}

	if _, err := GameDir("relative/.minecraft", Instance{ID: "a", VersionID: "1.21.4"}); err == nil {
		t.Error("relative gameRoot succeeded, want error")
	}

	for _, badVer := range []string{"", ".", "..", "../escape", "a/b", `a\b`, "bad\x00id"} {
		if _, err := GameDir(root, Instance{ID: "a", VersionID: badVer, Isolated: true}); err == nil {
			t.Errorf("isolated GameDir(%q) succeeded, want error", badVer)
		}
		if _, err := VersionDir(root, badVer); err == nil {
			t.Errorf("VersionDir(%q) succeeded, want error", badVer)
		}
	}
}
