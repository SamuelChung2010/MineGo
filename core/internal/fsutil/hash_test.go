package fsutil

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHashFileAndReplace(t *testing.T) {
	dir := t.TempDir()
	path, tmp := filepath.Join(dir, "target"), filepath.Join(dir, "partial")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceVerified(tmp, path); err == nil {
		t.Fatal("missing temporary file accepted")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
		t.Fatalf("old file lost: %q %v", b, err)
	}
	if err := os.WriteFile(tmp, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceVerified(tmp, path); err != nil {
		t.Fatal(err)
	}
	want := Digests{"a9993e364706816aba3e25717850c26c9cd0d89d", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f"}
	if got, err := HashFile(t.Context(), path); err != nil || got != want {
		t.Fatalf("hash = %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := HashFile(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
