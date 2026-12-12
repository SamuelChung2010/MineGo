package content

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func localWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestLocalConcurrentToggle(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "mods", "demo.jar")
	localWrite(t, path, "original")
	s := new(Service)
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range cap(results) {
		wg.Go(func() {
			results <- s.SetContentEnabled(t.Context(), root, root, Mod, "", "demo.jar", false)
		})
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	if successes != 1 || mustRead(t, path+disabledSuffix) != "original" {
		t.Fatalf("%d successful renames", successes)
	}
	// A competing writer wins the name after the initial existence check.
	localWrite(t, path, "new")
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := renameLocalFile(dir, "demo.jar.disabled", "demo.jar"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("late conflict: %v", err)
	}
	if mustRead(t, path) != "new" || mustRead(t, path+disabledSuffix) != "original" {
		t.Fatal("replaced a concurrent file")
	}
}

func TestLocalContent(t *testing.T) {
	for _, tc := range []struct {
		typ              ProjectType
		sub, world, name string
		folder           bool
	}{
		{Mod, "mods", "", "a.jar", false},
		{ResourcePack, "resourcepacks", "", "资源", true},
		{Shader, "shaderpacks", "", "light", true},
		{Datapack, "saves/World 1/datapacks", "World 1", "data.zip", false},
	} {
		t.Run(string(tc.typ), func(t *testing.T) {
			s := new(Service)
			root := t.TempDir()
			game := filepath.Join(root, "versions", "example")
			ctx := t.Context()
			dir := filepath.Join(game, tc.sub)
			if tc.world != "" {
				localWrite(t, filepath.Join(game, "saves", tc.world, "level.dat"), "world")
			}
			list := func() []LocalFile {
				files, err := s.InstalledContent(ctx, root, game, tc.typ, tc.world)
				if err != nil {
					t.Fatal(err)
				}
				return files
			}
			if len(list()) != 0 {
				t.Fatal("unexpected initial entry")
			}
			if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("list created folder: %v", err)
			}
			if got, err := LocalDirectory(root, game, tc.typ, tc.world); err != nil || got != dir {
				t.Fatalf("folder = %q, %v, want %q", got, err, dir)
			}
			path := filepath.Join(dir, tc.name)
			data := func(p string) string {
				if tc.folder {
					return filepath.Join(p, "nested", "file")
				}
				return p
			}
			localWrite(t, data(path), "raw")
			localWrite(t, filepath.Join(dir, "keep.txt"), "keep")
			for _, enabled := range []bool{true, false, true} {
				files := list()
				name := tc.name
				if !enabled {
					name += disabledSuffix
				}
				if len(files) != 1 || files[0].Enabled != enabled || files[0].FileName != name || files[0].IsDir != tc.folder || files[0].ModTime.IsZero() || !tc.folder && files[0].Size != 3 {
					t.Fatalf("files: %+v", files)
				}
				if err := s.SetContentEnabled(ctx, root, game, tc.typ, tc.world, name, !enabled); err != nil {
					t.Fatal(err)
				}
			}
			localWrite(t, data(path), "other")
			for _, name := range []string{tc.name, tc.name + disabledSuffix} {
				if err := s.SetContentEnabled(ctx, root, game, tc.typ, tc.world, name, name != tc.name); !errors.Is(err, fs.ErrExist) {
					t.Fatalf("collision: %v", err)
				}
			}
			if mustRead(t, data(path+disabledSuffix)) != "raw" || mustRead(t, data(path)) != "other" {
				t.Fatal("overwritten")
			}
			if err := s.DeleteContent(ctx, root, game, tc.typ, tc.world, tc.name+disabledSuffix); err != nil {
				t.Fatal(err)
			}
			if len(list()) != 1 || mustRead(t, data(path)) != "other" || mustRead(t, filepath.Join(dir, "keep.txt")) != "keep" {
				t.Fatal("wrong deletion")
			}
		})
	}
}

func TestLocalRejectsUnsafeNames(t *testing.T) {
	root := t.TempDir()
	s := new(Service)
	ctx := t.Context()
	localWrite(t, filepath.Join(root, "mods", "a.jar"), "safe")
	for _, name := range []string{"", ".", "..", "../a.jar", "nested/a.jar", `nested\a.jar`, "C:a.jar", "a.jar:bad", "a.jar.", "a.jar ", "..disabled", "...disabled", "a.jar.disabled.disabled", filepath.Join(root, "mods", "a.jar")} {
		if s.DeleteContent(ctx, root, root, Mod, "", name) == nil || s.SetContentEnabled(ctx, root, root, Mod, "", name, true) == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, world := range []string{"", "../mods", "no such world", "a/b"} {
		if _, err := s.InstalledContent(ctx, root, root, Datapack, world); err == nil {
			t.Errorf("listed %q", world)
		}
		if s.DeleteContent(ctx, root, root, Datapack, world, "a.jar") == nil {
			t.Errorf("deleted without a world %q", world)
		}
	}
	if mustRead(t, filepath.Join(root, "mods", "a.jar")) != "safe" {
		t.Fatal("changed mod")
	}
}

func TestLocalRejectsLinks(t *testing.T) {
	s := new(Service)
	ctx := t.Context()
	for _, sub := range []string{"resourcepacks", "resourcepacks/link", "versions/example", "saves/world"} {
		t.Run(sub, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "elsewhere")
			link := filepath.Join(root, sub)
			if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
				t.Fatal(err)
			}
			game, typ, world, name := root, ResourcePack, "", "a.zip"
			victim := filepath.Join(target, "a.zip")
			switch sub {
			case "resourcepacks/link":
				name = "link"
			case "versions/example":
				game = link
				victim = filepath.Join(target, "resourcepacks", "a.zip")
			case "saves/world":
				typ, world = Datapack, "world"
				victim = filepath.Join(target, "datapacks", "a.zip")
			}
			localWrite(t, victim, "safe")
			linkDir(t, target, link)
			if files, err := s.InstalledContent(ctx, root, game, typ, world); err == nil && len(files) > 0 {
				t.Fatal("listed link")
			}
			if s.SetContentEnabled(ctx, root, game, typ, world, name, false) == nil || s.DeleteContent(ctx, root, game, typ, world, name) == nil {
				t.Fatal("accepted link")
			}
			if mustRead(t, victim) != "safe" {
				t.Fatal("changed target")
			}
		})
	}
	root := t.TempDir()
	outside := t.TempDir()
	localWrite(t, filepath.Join(outside, "keep"), "safe")
	pack := filepath.Join(root, "shaderpacks", "pack")
	localWrite(t, filepath.Join(pack, "a"), "remove")
	linkDir(t, outside, filepath.Join(pack, "link"))
	if err := s.DeleteContent(ctx, root, root, Shader, "", "pack"); err != nil {
		t.Fatal(err)
	}
	if mustRead(t, filepath.Join(outside, "keep")) != "safe" {
		t.Fatal("followed nested link")
	}
}

func TestLocalDirectoryRejectsEscapes(t *testing.T) {
	for _, tc := range []struct {
		link, game, world string
		typ               ProjectType
	}{
		{link: "resourcepacks", typ: ResourcePack},
		{link: "versions/example", game: "versions/example", typ: Mod},
		{link: "saves/world", world: "world", typ: Datapack},
		{link: "saves/world/datapacks", world: "world", typ: Datapack},
	} {
		t.Run(tc.link, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			link := filepath.Join(root, tc.link)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			linkDir(t, outside, link)
			if path, err := LocalDirectory(root, filepath.Join(root, tc.game), tc.typ, tc.world); err == nil || path != "" {
				t.Fatalf("LocalDirectory = %q, %v, want error", path, err)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatalf("link target changed: %v, %v", entries, err)
			}
		})
	}
}
