package content

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalDatapackFolder(t *testing.T) {
	root := t.TempDir()
	save := filepath.Join(root, "saves", "world")
	active := filepath.Join(save, "datapacks")
	hidden := filepath.Join(save, disabledPacks)
	const meta = `{"pack":{"description":"Example","pack_format":61}}`
	localWrite(t, filepath.Join(active, "demo", "pack.mcmeta"), meta)
	localWrite(t, filepath.Join(active, "demo", "data", "nested"), "data")
	localWrite(t, filepath.Join(root, "saves", "other", "datapacks", "demo", "pack.mcmeta"), "other")
	s := new(Service)
	ctx := t.Context()
	check := func(name string, enabled bool) {
		t.Helper()
		files, err := s.InstalledContent(ctx, root, root, Datapack, "world")
		if err != nil || len(files) != 1 || files[0].FileName != name || files[0].Enabled != enabled || !files[0].IsDir || files[0].Name != "Example" {
			t.Fatalf("list = %+v, %v", files, err)
		}
	}
	toggle := func(name string, enabled bool) error {
		return s.SetContentEnabled(ctx, root, root, Datapack, "world", name, enabled)
	}
	check("demo", true)
	if _, err := os.Stat(hidden); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("browsing created storage: %v", err)
	}
	if err := toggle("demo", false); err != nil {
		t.Fatal(err)
	}
	check("demo.disabled", false)
	// A directory with pack.mcmeta would be detected under any name here.
	if entries, err := os.ReadDir(active); err != nil || len(entries) != 0 {
		t.Fatalf("game still sees %v, %v", entries, err)
	}
	if mustRead(t, filepath.Join(hidden, "demo.disabled", "pack.mcmeta")) != meta {
		t.Fatal("metadata changed")
	}
	if err := os.Remove(active); err != nil {
		t.Fatal(err)
	}
	check("demo.disabled", false)
	if err := toggle("demo.disabled", true); err != nil {
		t.Fatal(err)
	}
	check("demo", true)
	if mustRead(t, filepath.Join(active, "demo", "data", "nested")) != "data" {
		t.Fatal("lost pack data")
	}
	if err := toggle("demo", false); err != nil {
		t.Fatal(err)
	}
	localWrite(t, filepath.Join(active, "demo", "pack.mcmeta"), "replacement")
	for name, on := range map[string]bool{"demo": false, "demo.disabled": true} {
		if err := toggle(name, on); !errors.Is(err, fs.ErrExist) {
			t.Errorf("collision %q: %v", name, err)
		}
	}
	if err := s.DeleteContent(ctx, root, root, Datapack, "world", "demo.disabled"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(hidden, "demo.disabled")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("disabled pack remains: %v", err)
	}
	if mustRead(t, filepath.Join(active, "demo", "pack.mcmeta")) != "replacement" || mustRead(t, filepath.Join(root, "saves", "other", "datapacks", "demo", "pack.mcmeta")) != "other" {
		t.Fatal("changed another pack")
	}
}

func TestLocalDatapackLegacySuffix(t *testing.T) {
	root := t.TempDir()
	active := filepath.Join(root, "saves", "world", "datapacks")
	localWrite(t, filepath.Join(active, "old.disabled", "pack.mcmeta"), "metadata")
	s := new(Service)
	for _, step := range []struct {
		name    string
		enabled bool
	}{
		{"old.disabled", true}, {"old.disabled.disabled", false}, {"old.disabled", true},
	} {
		files, err := s.InstalledContent(t.Context(), root, root, Datapack, "world")
		if err != nil || len(files) != 1 || files[0].Enabled != step.enabled || files[0].FileName != step.name {
			t.Fatalf("list = %+v, %v", files, err)
		}
		if err := s.SetContentEnabled(t.Context(), root, root, Datapack, "world", step.name, !step.enabled); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalDatapackRejectsRedirects(t *testing.T) {
	for _, part := range []string{"datapacks", disabledPacks, filepath.Join(disabledPacks, "demo.disabled")} {
		t.Run(part, func(t *testing.T) {
			root := t.TempDir()
			save := filepath.Join(root, "saves", "world")
			active := filepath.Join(save, "datapacks")
			target := t.TempDir()
			localWrite(t, filepath.Join(target, "demo.disabled", "pack.mcmeta"), "safe")
			if part != "datapacks" {
				localWrite(t, filepath.Join(active, "demo", "pack.mcmeta"), "keep")
			}
			link := filepath.Join(save, part)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			linkDir(t, target, link)
			s := new(Service)
			ctx := t.Context()
			if s.SetContentEnabled(ctx, root, root, Datapack, "world", "demo", false) == nil ||
				s.SetContentEnabled(ctx, root, root, Datapack, "world", "demo.disabled", true) == nil ||
				s.DeleteContent(ctx, root, root, Datapack, "world", "demo.disabled") == nil {
				t.Fatal("accepted linked pack or folder")
			}
			if mustRead(t, filepath.Join(target, "demo.disabled", "pack.mcmeta")) != "safe" {
				t.Fatal("changed link target")
			}
		})
	}
}
