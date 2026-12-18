package fsutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

func TestHashFileBuffer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	const block = 32 << 10
	data := bytes.Repeat([]byte("abc"), block+1)
	buf := make([]byte, block)
	for _, size := range []int{0, block - 1, block, block + 1, len(data)} {
		if err := os.WriteFile(path, data[:size], 0600); err != nil {
			t.Fatal(err)
		}
		want, err := HashFile(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		for _, scratch := range [][]byte{nil, buf[:0], buf[:block-1], buf} {
			clear(buf)
			got, err := HashFileBuffer(t.Context(), path, scratch)
			if len(scratch) < block && buf[0] != 0 {
				t.Fatalf("wrote to short buffer of length %d", len(scratch))
			}
			if err != nil || got != want {
				t.Fatalf("size %d, buf %d: got %+v, %v, want %+v", size, len(scratch), got, err, want)
			}
		}
	}
}

// Cancel at the first check after a read, without racing the file system.
type cancelBetweenReads struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *cancelBetweenReads) Err() error {
	c.checks++
	if c.checks == 2 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestHashFileBufferCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	data := bytes.Repeat([]byte{1}, 2*HashBufferSize)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	buf := make([]byte, len(data))
	got, err := HashFileBuffer(&cancelBetweenReads{Context: ctx, cancel: cancel}, path, buf)
	if !errors.Is(err, context.Canceled) || got != (Digests{}) {
		t.Fatalf("cancel: %+v, %v", got, err)
	}
	if !bytes.Equal(buf[:HashBufferSize], data[:HashBufferSize]) || buf[HashBufferSize] != 0 {
		t.Fatal("expected exactly one block in the caller's buffer")
	}
}

func BenchmarkHashFiles(b *testing.B) {
	dir := b.TempDir()
	paths := make([]string, 128)
	data := make([]byte, 16<<10)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(paths[i], data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		buf := make([]byte, HashBufferSize)
		for _, path := range paths {
			if _, err := HashFileBuffer(ctx, path, buf); err != nil {
				b.Fatal(err)
			}
		}
	}
}
