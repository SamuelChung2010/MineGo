package modloader

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/meta"
)

func TestForgeEmbeddedLibraryReinstall(t *testing.T) {
	data := []byte("verified library")
	const entry = "maven/test/1/test-1.jar"
	raw := ForgeTestJar(t, map[string][]byte{entry: data})
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "测试库.jar")
	want := fmt.Sprintf("%x", sha1.Sum(data))
	extract := func() {
		t.Helper()
		// Old profiles can omit both size and digest. The result still needs
		// the verified metadata even when the existing file is reused.
		var art meta.LibraryArtifact
		if err := extractForgeEntry(t.Context(), z, entry, target, &art); err != nil {
			t.Fatal(err)
		}
		if art.SHA1 != want || art.Size != int64(len(data)) {
			t.Fatalf("artifact after extraction: %+v", art)
		}
	}
	extract()
	stamp := time.Unix(1000000000, 0)
	if err = os.Chtimes(target, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	// On Windows this open read handle denies delete sharing, as a running
	// game can do. Check mtime too so Unix catches an unnecessary rename.
	func() {
		held, err := os.Open(target)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		extract()
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if !stamp.Equal(info.ModTime()) {
			t.Fatal("reinstall replaced a verified library")
		}
	}()
	if err = os.WriteFile(target, bytes.Repeat([]byte{'x'}, len(data)), 0644); err != nil {
		t.Fatal(err)
	}
	extract()
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("repaired jar = %q, %v", got, err)
	}
}
