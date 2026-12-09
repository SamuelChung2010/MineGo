package account

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestOfflineUUID checks the official Minecraft offline UUID algorithm (reuse
// checklist A4, test T34).
func TestOfflineUUID(t *testing.T) {
	const wantSteve = "5627dd98-e6be-3c21-b8a8-e92344183641"
	if got := OfflineUUID("Steve"); got != wantSteve {
		t.Fatalf("OfflineUUID(\"Steve\") = %q, want %q", got, wantSteve)
	}
	if got := OfflineUUID("Steve"); got != wantSteve {
		t.Fatalf("OfflineUUID is not deterministic: %q", got)
	}
	if OfflineUUID("steve") == wantSteve {
		t.Errorf("OfflineUUID must be case-sensitive")
	}
	// Version nibble must be '3' and variant must be RFC 4122 (8, 9, a, b).
	parts := strings.Split(wantSteve, "-")
	if len(parts) != 5 || parts[2][0] != '3' {
		t.Errorf("unexpected UUID format: %q", wantSteve)
	}
}

func TestValidateOfflineName(t *testing.T) {
	for _, valid := range []string{"abc", "Steve", "Player_123", "A_0123456789abcd"} {
		if err := ValidateOfflineName(valid); err != nil {
			t.Errorf("ValidateOfflineName(%q) = %v, want nil", valid, err)
		}
	}
	for _, invalid := range []string{
		"",
		"ab",
		"12345678901234567", // 17 chars
		"bad name",
		"bad-name",
		"bad.name",
		"玩家名",
		"abc\ndef",
		"abc\x00def",
	} {
		err := ValidateOfflineName(invalid)
		if !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateOfflineName(%q) = %v, want ErrInvalidName", invalid, err)
		}
	}
}

func TestNewOffline(t *testing.T) {
	a, err := NewOffline("Steve")
	if err != nil {
		t.Fatalf("NewOffline: %v", err)
	}
	const wantUUID = "5627dd98-e6be-3c21-b8a8-e92344183641"
	if a.Kind != Offline || a.Name != "Steve" || a.UUID != wantUUID || a.ID != "offline:"+wantUUID || a.AccessToken != "" {
		t.Fatalf("NewOffline(\"Steve\") = %+v", a)
	}
	if _, err := NewOffline("no"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("NewOffline(\"no\") err = %v, want ErrInvalidName", err)
	}
}

func TestNewFileStoreRejectsEmptyPath(t *testing.T) {
	for _, p := range []string{"", "   "} {
		if _, err := NewFileStore(p); err == nil {
			t.Errorf("NewFileStore(%q) succeeded, want error", p)
		}
	}
}

func TestFileStoreSaveListDeleteRoundTrip(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "accounts.json")

	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	// Missing file returns empty list without creating directory.
	list, err := store.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("initial List = (%+v, %v), want (nil, nil)", list, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory %s should not be created before Save", dir)
	}

	steve, err := NewOffline("Steve")
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	msa := Account{
		ID:        "msa:1234",
		Kind:      Microsoft,
		Name:      "Alex",
		UUID:      "00000000-0000-4000-8000-000000000001",
		XUID:      "2535412345678901",
		ExpiresAt: expires,
	}

	if err := store.Save(ctx, steve); err != nil {
		t.Fatalf("Save steve: %v", err)
	}
	if err := store.Save(ctx, msa); err != nil {
		t.Fatalf("Save msa: %v", err)
	}

	// Upsert preserves order.
	steve2 := steve
	steve2.Name = "Steve_2"
	if err := store.Save(ctx, steve2); err != nil {
		t.Fatalf("Save update: %v", err)
	}

	list, err = store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ID != steve.ID || list[0].Name != "Steve_2" ||
		list[1].ID != msa.ID || list[1].XUID != msa.XUID || !list[1].ExpiresAt.Equal(expires) {
		t.Fatalf("List mismatch: %+v", list)
	}

	if err := store.Delete(ctx, steve.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, steve.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete err = %v, want ErrNotFound", err)
	}

	list, err = store.List(ctx)
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if len(list) != 1 || list[0].ID != msa.ID {
		t.Fatalf("List after Delete = %+v", list)
	}
}

func TestFileStoreNeverWritesAccessToken(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "accounts.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	fakeToken1 := "test-offline-token-should-never-touch-disk" // devflow:allow-secret
	fakeToken2 := "test-msa-token-should-never-touch-disk"     // devflow:allow-secret

	offlineAcc, err := NewOffline("Steve")
	if err != nil {
		t.Fatal(err)
	}
	offlineAcc.AccessToken = fakeToken1

	msaAcc := Account{
		ID:          "msa:42",
		Kind:        Microsoft,
		Name:        "Alex",
		UUID:        "00000000-0000-4000-8000-000000000042",
		XUID:        "1234567890",
		AccessToken: fakeToken2,
	}

	if err := store.Save(ctx, offlineAcc); err != nil {
		t.Fatalf("Save offline: %v", err)
	}
	if err := store.Save(ctx, msaAcc); err != nil {
		t.Fatalf("Save msa: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read accounts file: %v", err)
	}
	content := string(raw)
	for _, forbidden := range []string{fakeToken1, fakeToken2, "accessToken", "AccessToken"} {
		if strings.Contains(content, forbidden) {
			t.Errorf("accounts file contains forbidden %q:\n%s", forbidden, content)
		}
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, a := range list {
		if a.AccessToken != "" {
			t.Errorf("account %s loaded with non-empty AccessToken %q", a.ID, a.AccessToken)
		}
	}
}

func TestFileStoreValidationAndContext(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	for _, tc := range []struct {
		name string
		acc  Account
	}{
		{"empty id", Account{Kind: Offline, Name: "Steve"}},
		{"unknown kind", Account{ID: "x", Kind: "other", Name: "Steve"}},
		{"invalid offline name", Account{ID: "x", Kind: Offline, Name: "no"}},
		{"msa empty name", Account{ID: "x", Kind: Microsoft, UUID: "u"}},
		{"msa empty uuid", Account{ID: "x", Kind: Microsoft, Name: "Alex"}},
	} {
		if err := store.Save(ctx, tc.acc); err == nil {
			t.Errorf("Save(%s) succeeded, want error", tc.name)
		}
	}

	// Saving an offline account with empty UUID fills in the official offline UUID.
	if err := store.Save(ctx, Account{ID: "custom-offline", Kind: Offline, Name: "Steve"}); err != nil {
		t.Fatalf("Save offline without UUID: %v", err)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].UUID != OfflineUUID("Steve") {
		t.Errorf("loaded offline UUID = %+v, want %s", list, OfflineUUID("Steve"))
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.List(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("List(cancelled) = %v, want context.Canceled", err)
	}
	if err := store.Save(cancelled, Account{ID: "a", Kind: Offline, Name: "Steve"}); !errors.Is(err, context.Canceled) {
		t.Errorf("Save(cancelled) = %v, want context.Canceled", err)
	}
	if err := store.Delete(cancelled, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete(cancelled) = %v, want context.Canceled", err)
	}
}

func TestFileStoreSchemaUpgradeAndCorruptBackup(t *testing.T) {
	t.Run("v0 upgrades to v1", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "accounts.json")
		raw := `{"accounts":[{"id":"offline:1","kind":"offline","name":"Steve","uuid":"5627dd98-e6be-3c21-b8a8-e92344183641"}]}`
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		list, err := store.List(t.Context())
		if err != nil || len(list) != 1 || list[0].Name != "Steve" {
			t.Fatalf("List v0 = (%+v, %v)", list, err)
		}
	})

	t.Run("future schema untouched", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "accounts.json")
		raw := []byte(`{"schema": 99, "accounts": []}`)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.List(t.Context())
		if !errors.Is(err, ErrUnsupportedSchema) {
			t.Fatalf("List future schema = %v, want ErrUnsupportedSchema", err)
		}
		if err := store.Save(t.Context(), Account{ID: "new", Kind: Offline, Name: "Steve"}); !errors.Is(err, ErrUnsupportedSchema) {
			t.Fatalf("Save over future schema = %v, want ErrUnsupportedSchema", err)
		}
		if _, statErr := os.Stat(path + ".bak"); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("future schema should not create .bak")
		}
		got, _ := os.ReadFile(path)
		if !bytes.Equal(got, raw) {
			t.Errorf("future schema file was modified")
		}
	})

	for _, tc := range []struct {
		name    string
		content string
	}{
		{"invalid json", `{broken`},
		{"empty", ``},
		{"null", `null`},
		{"array", `[]`},
		{"bad accounts field", `{"schema": 1, "accounts": 123}`},
	} {
		t.Run("corrupt_"+tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "accounts.json")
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
				t.Errorf("List = %+v, want empty default", list)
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
	store, err := NewFileStore(filepath.Join(dir, "accounts.json"))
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
				name := fmt.Sprintf("User%d_%d", id, i)
				acc := Account{
					ID:          fmt.Sprintf("offline-worker-%d", id),
					Kind:        Offline,
					Name:        name,
					UUID:        OfflineUUID(name),
					AccessToken: "transient-secret", // devflow:allow-secret
				}
				if err := store.Save(ctx, acc); err != nil {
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
		t.Fatalf("final List has %d accounts, want %d", len(list), workers)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "transient-secret") {
		t.Errorf("transient secret leaked to accounts.json")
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
// transaction and never drop committed accounts.
func TestMultipleFileStoresConcurrentSavePreservesAll(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.json")
	ctx := t.Context()

	initial, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	steve, err := NewOffline("Steve")
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Save(ctx, steve); err != nil {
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
			acc, err := NewOffline(fmt.Sprintf("Player_%02d", id))
			if err != nil {
				errs <- err
				return
			}
			if err := st.Save(ctx, acc); err != nil {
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
		t.Fatalf("final List has %d accounts, want %d", len(list), writers+1)
	}
	seen := make(map[string]bool, len(list))
	for _, acc := range list {
		seen[acc.Name] = true
	}
	if !seen["Steve"] {
		t.Errorf("missing initial account %q", "Steve")
	}
	for i := range writers {
		name := fmt.Sprintf("Player_%02d", i)
		if !seen[name] {
			t.Errorf("missing saved account %q", name)
		}
	}
}

func TestFileStoreListFromReadOnlyDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ro-data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "accounts.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	steve, err := NewOffline("Steve")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, steve); err != nil {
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
	if len(list) != 1 || list[0].Name != "Steve" {
		t.Errorf("List = %+v, want [Steve]", list)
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
	path := filepath.Join(dir, "accounts.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	first, err := NewOffline("Steve")
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewOffline("Alex")
	if err != nil {
		t.Fatal(err)
	}

	extLock, err := lockFile(ctx, path+".lock", true)
	if err != nil {
		t.Fatalf("acquire external lock: %v", err)
	}

	err1Ch := make(chan error, 1)
	go func() {
		err1Ch <- store.Save(ctx, first)
	}()

	for store.mu.TryLock() {
		store.mu.Unlock()
		runtime.Gosched()
	}

	ctx2, cancel2 := context.WithCancel(ctx)
	spy := &spyContext{Context: ctx2, checked: make(chan struct{})}
	err2Ch := make(chan error, 1)
	go func() {
		err2Ch <- store.Save(spy, second)
	}()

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
	if len(list) != 1 || list[0].Name != "Steve" {
		t.Fatalf("List = %+v, want only [Steve]", list)
	}
}
