package content

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func localArchive(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, data := range entries {
		out, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLocalMetadata(t *testing.T) {
	const forge = "[[mods]]\ndisplayName='Demo'\nversion = \"1.2\" # comment\nauthors='Alice'\nlogoFile='icon.png'\n[[mods]]\ndisplayName='Other'"
	const pack = `{"pack":{"description":{"text":"De","extra":["mo"]},"version":"1.2","author":"Alice"}}`
	for name, data := range map[string]string{
		"fabric.mod.json":             `{"name":"Demo","version":"1.2","authors":[{"name":"Alice"}],"icon":{"16":"tiny.png","64":"icon.png"}}`,
		"quilt.mod.json":              `{"quilt_loader":{"version":"1.2","metadata":{"name":"Demo","contributors":{"Alice":"Owner"},"icon":"icon.png"}}}`,
		"META-INF/mods.toml":          forge,
		"META-INF/neoforge.mods.toml": forge,
		"mcmod.info":                  `[{"name":"Demo","version":"1.2","authorList":["Alice"],"logoFile":"icon.png"}]`,
		"pack.mcmeta":                 pack,
		"directory":                   pack,
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			typ := Mod
			switch name {
			case "directory":
				typ = Shader
				localWrite(t, filepath.Join(root, "shaderpacks", "demo.disabled", "pack.mcmeta"), pack)
				localWrite(t, filepath.Join(root, "shaderpacks", "demo.disabled", "pack.png"), "icon")
			case "pack.mcmeta":
				typ = ResourcePack
				localArchive(t, filepath.Join(root, "resourcepacks", "demo.zip.disabled"), map[string]string{name: data, "pack.png": "icon"})
			default:
				localArchive(t, filepath.Join(root, "mods", "demo.jar.disabled"), map[string]string{name: data, "icon.png": "icon"})
			}
			files, err := new(Service).InstalledContent(t.Context(), root, root, typ, "")
			if err != nil || len(files) != 1 {
				t.Fatalf("files = %+v, %v", files, err)
			}
			f := files[0]
			if f.Name != "Demo" || f.Version != "1.2" || f.Author != "Alice" || string(f.Icon) != "icon" || f.Enabled {
				t.Errorf("metadata = %+v", f)
			}
		})
	}
}

func TestLocalMetadataFallback(t *testing.T) {
	root := t.TempDir()
	mods := filepath.Join(root, "mods")
	localWrite(t, filepath.Join(mods, "bad.jar"), "not a zip")
	localArchive(t, filepath.Join(mods, "huge.jar"), map[string]string{"fabric.mod.json": strings.Repeat(" ", 1<<20) + `{"name":"too big"}`})
	localArchive(t, filepath.Join(mods, "invalid.jar"), map[string]string{"fabric.mod.json": "{"})
	localArchive(t, filepath.Join(mods, "unsafe.jar"), map[string]string{"fabric.mod.json": `{"icon":"../secret"}`, "../secret": "secret"})
	files, err := new(Service).InstalledContent(t.Context(), root, root, Mod, "")
	if err != nil || len(files) != 4 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	for _, f := range files {
		if f.FileName == "" || f.Name != "" || len(f.Icon) > 0 {
			t.Errorf("fallback = %+v", f)
		}
	}
}
