package fsutil

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
)

// Digests holds lower-case hexadecimal file digests. SHA-1 is needed for
// compatibility with Mojang manifests.
type Digests struct{ SHA1, SHA256, SHA512 string }

// Hasher computes all supported digests in one pass.
type Hasher struct {
	io.Writer
	hashes [3]hash.Hash
}

// NewHasher returns an empty streaming file hasher.
func NewHasher() *Hasher {
	h := &Hasher{hashes: [3]hash.Hash{sha1.New(), sha256.New(), sha512.New()}}
	h.Writer = io.MultiWriter(h.hashes[0], h.hashes[1], h.hashes[2])
	return h
}

// Sum returns the digests of all bytes written so far.
func (h *Hasher) Sum() Digests {
	return Digests{hex.EncodeToString(h.hashes[0].Sum(nil)), hex.EncodeToString(h.hashes[1].Sum(nil)), hex.EncodeToString(h.hashes[2].Sum(nil))}
}

// HashFile reads path once, checking for cancellation between chunks.
func HashFile(ctx context.Context, path string) (Digests, error) {
	return HashFileBuffer(ctx, path, nil)
}

// HashBufferSize is the file read size between cancellation checks.
const HashBufferSize = 32 << 10

// HashFileBuffer works like HashFile, using the first HashBufferSize bytes
// of buf as scratch space. Shorter buffers are ignored. The caller may
// reuse buf once HashFileBuffer returns.
func HashFileBuffer(ctx context.Context, path string, buf []byte) (Digests, error) {
	f, err := os.Open(path)
	if err != nil {
		return Digests{}, err
	}
	defer f.Close()
	h := NewHasher()
	if len(buf) < HashBufferSize {
		buf = make([]byte, HashBufferSize)
	}
	for {
		if err := ctx.Err(); err != nil {
			return Digests{}, err
		}
		n, err := f.Read(buf[:HashBufferSize])
		h.Write(buf[:n])
		if err == io.EOF {
			return h.Sum(), nil
		}
		if err != nil {
			return Digests{}, fmt.Errorf("hash %s: %w", path, err)
		}
	}
}

// ReplaceVerified publishes a closed, verified temporary file in the target
// directory with a single rename. Never remove the old file on failure.
func ReplaceVerified(tmp, path string) error {
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("publish verified file: %w", err)
	}
	return nil
}
