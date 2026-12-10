//go:build windows

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// openWithoutDeleteShare opens an existing file with FILE_SHARE_READ |
// FILE_SHARE_WRITE and deliberately omits FILE_SHARE_DELETE so Windows
// MoveFileExW(..., MOVEFILE_REPLACE_EXISTING) fails with ERROR_ACCESS_DENIED
// (when held on destination) or ERROR_SHARING_VIOLATION (when held on source).
func openWithoutDeleteShare(t *testing.T, path string) syscall.Handle {
	t.Helper()
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatalf("UTF16PtrFromString(%q): %v", path, err)
	}
	h, err := syscall.CreateFile(
		p,
		syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile(%q): %v", path, err)
	}
	return h
}

func TestRenameWindowsRetriesWhenTargetLocked(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := openWithoutDeleteShare(t, dst)
	closed := false
	closeHandle := func() {
		if !closed {
			closed = true
			_ = syscall.CloseHandle(h)
		}
	}
	t.Cleanup(closeHandle)

	retries := 0
	p := defaultRenameRetryPolicy()
	p.onRetry = func(attempt int, err error) {
		retries++
		if attempt != 1 {
			t.Errorf("unexpected retry attempt %d", attempt)
		}
		var errno syscall.Errno
		if !errors.As(err, &errno) || (errno != syscall.ERROR_ACCESS_DENIED && errno != errSharingViolation) {
			t.Errorf("unexpected transient error: %v (errno=%d)", err, errno)
		}
		closeHandle()
	}

	if err := renameWithPolicy(src, dst, os.Rename, p); err != nil {
		t.Fatalf("renameWithPolicy failed after target handle release: %v", err)
	}
	if retries != 1 {
		t.Errorf("retries = %d, want 1", retries)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("dst = %q, err=%v; want %q", got, err, "new")
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("src still exists: err=%v", err)
	}
}

func TestRenameWindowsRetriesWhenSourceLocked(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := openWithoutDeleteShare(t, src)
	closed := false
	closeHandle := func() {
		if !closed {
			closed = true
			_ = syscall.CloseHandle(h)
		}
	}
	t.Cleanup(closeHandle)

	retries := 0
	p := defaultRenameRetryPolicy()
	p.onRetry = func(attempt int, err error) {
		retries++
		if attempt != 1 {
			t.Errorf("unexpected retry attempt %d", attempt)
		}
		var errno syscall.Errno
		if !errors.As(err, &errno) || (errno != errSharingViolation && errno != syscall.ERROR_ACCESS_DENIED) {
			t.Errorf("unexpected transient error: %v (errno=%d)", err, errno)
		}
		closeHandle()
	}

	if err := renameWithPolicy(src, dst, os.Rename, p); err != nil {
		t.Fatalf("renameWithPolicy failed after source handle release: %v", err)
	}
	if retries != 1 {
		t.Errorf("retries = %d, want 1", retries)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("dst = %q, err=%v; want %q", got, err, "new")
	}
}

func TestWriteFileAtomicWindowsRetriesWhenTargetLocked(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "accounts.json")
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := openWithoutDeleteShare(t, dst)
	closed := false
	closeHandle := func() {
		if !closed {
			closed = true
			_ = syscall.CloseHandle(h)
		}
	}
	t.Cleanup(closeHandle)

	retries := 0
	p := defaultRenameRetryPolicy()
	p.onRetry = func(attempt int, err error) {
		retries++
		if attempt != 1 {
			t.Errorf("unexpected retry attempt %d", attempt)
		}
		closeHandle()
	}

	err := writeFileAtomic(dst, []byte("updated"), 0o600, func(oldpath, newpath string) error {
		return renameWithPolicy(oldpath, newpath, os.Rename, p)
	})
	if err != nil {
		t.Fatalf("writeFileAtomic failed after target handle release: %v", err)
	}
	if retries != 1 {
		t.Errorf("retries = %d, want 1", retries)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "updated" {
		t.Fatalf("dst = %q, err=%v; want %q", got, err, "updated")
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

func TestRenameWindowsBoundedFailureWhenTargetStaysLocked(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	dst := filepath.Join(dir, "dst.json")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := openWithoutDeleteShare(t, dst)
	t.Cleanup(func() { _ = syscall.CloseHandle(h) })

	start := time.Now()
	err := Rename(src, dst)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("Rename succeeded while target handle was held without FILE_SHARE_DELETE")
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) || errno != syscall.ERROR_ACCESS_DENIED {
		t.Errorf("err = %v (errno=%d), want wrapped ERROR_ACCESS_DENIED", err, errno)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("errors.Is(err, os.ErrPermission) = false for %v", err)
	}
	if !strings.Contains(err.Error(), "fsutil: rename") || !strings.Contains(err.Error(), "attempts") {
		t.Errorf("err = %q, want contextual message with attempt count", err.Error())
	}
	if elapsed < renameMaxDuration/2 || elapsed > 4*time.Second {
		t.Errorf("elapsed = %v, want bounded around %v", elapsed, renameMaxDuration)
	}
	got, readErr := os.ReadFile(dst)
	if readErr != nil || string(got) != "old" {
		t.Errorf("dst = %q, err=%v; want original %q", got, readErr, "old")
	}
}

func TestWriteFileAtomicWindowsBoundedFailureCleansTemp(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := openWithoutDeleteShare(t, dst)
	t.Cleanup(func() { _ = syscall.CloseHandle(h) })

	start := time.Now()
	err := WriteFileAtomic(dst, []byte("new"), 0o600)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("WriteFileAtomic succeeded while target handle was held")
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) || errno != syscall.ERROR_ACCESS_DENIED {
		t.Errorf("err = %v (errno=%d), want wrapped ERROR_ACCESS_DENIED", err, errno)
	}
	if elapsed > 4*time.Second {
		t.Errorf("elapsed = %v, exceeded expected bound", elapsed)
	}
	got, readErr := os.ReadFile(dst)
	if readErr != nil || string(got) != "old" {
		t.Errorf("dst = %q, err=%v; want original %q", got, readErr, "old")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Errorf("leftover temp file after failure: %s", entry.Name())
		}
	}
}

func TestRenameWindowsDoesNotRetryNonTransientErrors(t *testing.T) {
	t.Run("missing source", func(t *testing.T) {
		dir := t.TempDir()
		retries := 0
		p := defaultRenameRetryPolicy()
		p.onRetry = func(int, error) { retries++ }

		err := renameWithPolicy(filepath.Join(dir, "missing"), filepath.Join(dir, "dst"), os.Rename, p)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("err = %v, want os.ErrNotExist", err)
		}
		if retries != 0 {
			t.Errorf("retries = %d, want 0", retries)
		}
	})

	t.Run("destination is existing directory", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src.json")
		dstDir := filepath.Join(dir, "dst.bak")
		if err := os.WriteFile(src, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dstDir, 0o755); err != nil {
			t.Fatal(err)
		}

		retries := 0
		p := defaultRenameRetryPolicy()
		p.onRetry = func(int, error) { retries++ }

		err := renameWithPolicy(src, dstDir, os.Rename, p)
		if err == nil {
			t.Fatal("Rename onto existing directory succeeded, want error")
		}
		if retries != 0 {
			t.Errorf("retries = %d, want 0 for existing directory target", retries)
		}
	})
}

func TestRenameWithPolicyBackoffAndBudget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		errno syscall.Errno
	}{
		{"access denied", syscall.ERROR_ACCESS_DENIED},
		{"sharing violation", errSharingViolation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0)
			var waits []time.Duration
			attempts := 0
			p := renameRetryPolicy{
				maxDuration: 150 * time.Millisecond,
				initialWait: 2 * time.Millisecond,
				maxWait:     50 * time.Millisecond,
				now:         func() time.Time { return now },
				wait: func(d time.Duration) {
					waits = append(waits, d)
					now = now.Add(d)
				},
			}
			fakeErr := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: tc.errno}
			err := renameWithPolicy("a", "b", func(string, string) error {
				attempts++
				return fakeErr
			}, p)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			var gotErrno syscall.Errno
			if !errors.As(err, &gotErrno) || gotErrno != tc.errno {
				t.Errorf("err = %v (errno=%d), want %d", err, gotErrno, tc.errno)
			}
			wantWaits := []time.Duration{
				2 * time.Millisecond,
				4 * time.Millisecond,
				8 * time.Millisecond,
				16 * time.Millisecond,
				32 * time.Millisecond,
				50 * time.Millisecond,
				38 * time.Millisecond, // clamped to remaining budget (150ms total)
			}
			if !slices.Equal(waits, wantWaits) {
				t.Errorf("waits = %v, want %v", waits, wantWaits)
			}
			if attempts != len(wantWaits)+1 {
				t.Errorf("attempts = %d, want %d", attempts, len(wantWaits)+1)
			}
		})
	}

	t.Run("non-transient errno fails immediately", func(t *testing.T) {
		now := time.Unix(1_700_000_000, 0)
		waited := false
		attempts := 0
		p := renameRetryPolicy{
			maxDuration: 150 * time.Millisecond,
			initialWait: 2 * time.Millisecond,
			maxWait:     50 * time.Millisecond,
			now:         func() time.Time { return now },
			wait:        func(time.Duration) { waited = true },
		}
		fakeErr := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.ERROR_PATH_NOT_FOUND}
		err := renameWithPolicy("a", "b", func(string, string) error {
			attempts++
			return fakeErr
		}, p)
		if !errors.Is(err, fakeErr) {
			t.Fatalf("err = %v, want %v", err, fakeErr)
		}
		if attempts != 1 || waited {
			t.Errorf("attempts=%d waited=%v, want 1 and false", attempts, waited)
		}
	})
}
