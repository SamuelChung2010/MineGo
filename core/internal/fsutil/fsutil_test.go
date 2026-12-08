package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	for _, content := range []string{`{"a":1}`, `{"a":2,"b":"replaced"}`} {
		if err := WriteFileAtomic(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != content {
			t.Fatalf("read %q, %v; want %q", got, err, content)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
	if err := WriteFileAtomic(filepath.Join(dir, "missing", "x"), nil, 0o644); err == nil {
		t.Error("write into a missing directory succeeded")
	}
}

func TestWithin(t *testing.T) {
	base := filepath.FromSlash("/games/.minecraft")
	if runtime.GOOS == "windows" {
		base = `C:\games\.minecraft`
	}
	ok := []string{"mods/a.jar", "./config/x.toml", "a/../b.txt", "."}
	for _, rel := range ok {
		p, err := Within(base, filepath.FromSlash(rel))
		if err != nil {
			t.Errorf("Within(%q) = %v", rel, err)
			continue
		}
		if p != filepath.Join(base, filepath.FromSlash(rel)) {
			t.Errorf("Within(%q) = %q", rel, p)
		}
	}
	bad := []string{"../x", "mods/../../x", "../.minecraft-evil/x"}
	for _, rel := range bad {
		if _, err := Within(base, filepath.FromSlash(rel)); !errors.Is(err, ErrOutside) {
			t.Errorf("Within(%q) = %v, want ErrOutside", rel, err)
		}
	}
	elsewhere := filepath.FromSlash("/etc/passwd")
	if runtime.GOOS == "windows" {
		elsewhere = `D:\evil.txt`
	}
	if _, err := Within(base, elsewhere); !errors.Is(err, ErrOutside) {
		t.Errorf("absolute path elsewhere: %v", err)
	}
	if _, err := Within("relative/dir", "x"); err == nil {
		t.Error("relative base accepted")
	}
}
