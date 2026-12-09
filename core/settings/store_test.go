package settings

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/netx"
)

func TestNewFileStoreRejectsEmptyPath(t *testing.T) {
	for _, p := range []string{"", "   "} {
		if _, err := NewFileStore(p); err == nil {
			t.Errorf("NewFileStore(%q) succeeded, want error", p)
		}
	}
}

func TestFileStoreMissingReturnsDefaults(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "data")
	path := filepath.Join(dir, "settings.json")

	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load on missing file: %v", err)
	}
	if got != Defaults() {
		t.Fatalf("Load = %+v, want Defaults %+v", got, Defaults())
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected directory %s not to be created on Load, stat err = %v", dir, err)
	}
}

func TestFileStoreSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "settings.json")
	gameRoot := filepath.Join(dir, ".minecraft")
	javaPath := filepath.Join(dir, "jdk", "bin", "java")

	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	want := Settings{
		Schema:              SchemaVersion,
		GameRoot:            gameRoot,
		DownloadSource:      "official",
		DownloadConcurrency: 8,
		Network: netx.Config{
			UserAgent:             "MineGo-Test/1.0",
			ProxyMode:             netx.ProxyManual,
			ProxyURL:              "http://127.0.0.1:7890",
			DialTimeout:           10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
		},
		JavaPath:         javaPath,
		MaxMemoryMB:      4096,
		Language:         "zh-CN",
		SelectedInstance: "inst-1.21.4",
		OfflineName:      "Steve",
	}

	if err := store.Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != want {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestFileStoreSchemaUpgrade(t *testing.T) {
	t.Run("v0 upgrades to current schema", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		gameRoot := filepath.Join(dir, ".minecraft")

		raw := fmt.Sprintf(`{"gameRoot": %q, "offlineName": "Alex", "maxMemoryMB": 2048}`, gameRoot)
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}

		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := store.Load()
		if err != nil {
			t.Fatalf("Load v0: %v", err)
		}
		if got.Schema != SchemaVersion {
			t.Errorf("Schema = %d, want %d", got.Schema, SchemaVersion)
		}
		if got.GameRoot != gameRoot || got.OfflineName != "Alex" || got.MaxMemoryMB != 2048 {
			t.Errorf("upgraded settings lost fields: %+v", got)
		}
		if got.DownloadSource != DefaultDownloadSource || got.Network.ProxyMode != netx.ProxySystem {
			t.Errorf("upgraded settings did not apply defaults: %+v", got)
		}
	})

	t.Run("future schema returns UnsupportedSchemaError without backup or overwrite", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "settings.json")
		raw := []byte(`{"schema": 42, "offlineName": "Future", "extra": true}`)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}

		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.Load()
		if !errors.Is(err, ErrUnsupportedSchema) {
			t.Fatalf("Load future schema err = %v, want ErrUnsupportedSchema", err)
		}
		var use *UnsupportedSchemaError
		if !errors.As(err, &use) || use.Found != 42 || use.Supported != SchemaVersion {
			t.Errorf("UnsupportedSchemaError = %+v", use)
		}
		if err := store.Save(Defaults()); !errors.Is(err, ErrUnsupportedSchema) {
			t.Fatalf("Save over future schema err = %v, want ErrUnsupportedSchema", err)
		}
		if _, statErr := os.Stat(path + ".bak"); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("future schema should not create backup file, stat err = %v", statErr)
		}
		gotRaw, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Equal(gotRaw, raw) {
			t.Errorf("future schema file was modified: %q, err=%v", gotRaw, readErr)
		}
	})
}

func TestFileStoreValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	valid := Defaults()
	valid.GameRoot = filepath.Join(dir, ".minecraft")
	valid.OfflineName = "Steve"
	if err := store.Save(valid); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	badCases := []struct {
		name string
		mod  func(*Settings)
	}{
		{"relative gameRoot", func(s *Settings) { s.GameRoot = filepath.Join("relative", ".minecraft") }},
		{"negative downloadConcurrency", func(s *Settings) { s.DownloadConcurrency = -1 }},
		{"negative maxMemoryMB", func(s *Settings) { s.MaxMemoryMB = -512 }},
		{"future schema", func(s *Settings) { s.Schema = SchemaVersion + 1 }},
		{"negative schema", func(s *Settings) { s.Schema = -1 }},
		{"unknown proxy mode", func(s *Settings) { s.Network.ProxyMode = "bogus" }},
		{"manual proxy empty url", func(s *Settings) { s.Network.ProxyMode = netx.ProxyManual; s.Network.ProxyURL = "" }},
		{"manual proxy no host", func(s *Settings) { s.Network.ProxyMode = netx.ProxyManual; s.Network.ProxyURL = "http://" }},
		{"manual proxy bad scheme", func(s *Settings) { s.Network.ProxyMode = netx.ProxyManual; s.Network.ProxyURL = "ftp://127.0.0.1:21" }},
		{"negative dial timeout", func(s *Settings) { s.Network.DialTimeout = -time.Second }},
		{"negative response header timeout", func(s *Settings) { s.Network.ResponseHeaderTimeout = -time.Second }},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			s := valid
			tc.mod(&s)
			if err := store.Save(s); err == nil {
				t.Fatalf("Save(%s) succeeded, want error", tc.name)
			}
		})
	}

	// Previously saved valid settings must remain intact.
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load after rejected Saves: %v", err)
	}
	if got != valid {
		t.Fatalf("valid settings were altered: got %+v, want %+v", got, valid)
	}
}

func TestFileStoreCorruptBackupAndDefaults(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"truncated json", `{"schema": 1, "gameRoot":`},
		{"empty file", ``},
		{"json null", `null`},
		{"json array", `[1, 2, 3]`},
		{"wrong field type", `{"schema": 1, "maxMemoryMB": "4G"}`},
		{"negative schema", `{"schema": -2}`},
		{"manual proxy missing url", `{"schema": 1, "network": {"proxyMode": "manual"}}`},
		{"manual proxy missing host", `{"schema": 1, "network": {"proxyMode": "manual", "proxyUrl": "http://"}}`},
		{"unknown proxy mode", `{"schema": 1, "network": {"proxyMode": "bogus"}}`},
		{"relative gameRoot", `{"schema": 1, "gameRoot": "relative/.minecraft"}`},
		{"negative maxMemoryMB", `{"schema": 1, "maxMemoryMB": -1}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}

			store, err := NewFileStore(path)
			if err != nil {
				t.Fatal(err)
			}

			got, err := store.Load()
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("Load error = %v, want ErrCorrupt", err)
			}
			var ce *CorruptError
			if !errors.As(err, &ce) {
				t.Fatalf("Load error %T does not match *CorruptError", err)
			}
			wantBackup := path + ".bak"
			if ce.BackupPath != wantBackup {
				t.Errorf("BackupPath = %q, want %q", ce.BackupPath, wantBackup)
			}
			if got != Defaults() {
				t.Errorf("Load returned %+v, want Defaults %+v", got, Defaults())
			}

			bakBytes, readErr := os.ReadFile(wantBackup)
			if readErr != nil {
				t.Fatalf("read backup file: %v", readErr)
			}
			if string(bakBytes) != tc.content {
				t.Errorf("backup content = %q, want %q", string(bakBytes), tc.content)
			}

			// Subsequent Load sees no corrupt file and returns defaults cleanly.
			again, err := store.Load()
			if err != nil {
				t.Fatalf("second Load error = %v, want nil", err)
			}
			if again != Defaults() {
				t.Errorf("second Load = %+v, want Defaults", again)
			}
		})
	}
}

func TestFileStoreSaveBacksUpCorruptFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"truncated json", `{"schema": 1, "gameRoot":`},
		{"invalid proxy config", `{"schema": 1, "network": {"proxyMode": "manual"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := NewFileStore(path)
			if err != nil {
				t.Fatal(err)
			}
			want := Defaults()
			want.OfflineName = "Steve"
			if err := store.Save(want); err != nil {
				t.Fatalf("Save over corrupt settings: %v", err)
			}
			bak, err := os.ReadFile(path + ".bak")
			if err != nil || string(bak) != tc.content {
				t.Fatalf("backup = %q, err=%v; want %q", bak, err, tc.content)
			}
			got, err := store.Load()
			if err != nil || got != want {
				t.Fatalf("Load after Save = (%+v, %v), want (%+v, nil)", got, err, want)
			}
		})
	}

	t.Run("backup failure preserves original file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		original := []byte(`{"schema": 1, "gameRoot":`)
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path+".bak", 0o755); err != nil {
			t.Fatal(err)
		}
		store, err := NewFileStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Save(Defaults()); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("Save when backup fails err = %v, want ErrCorrupt", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatalf("original file altered when backup failed: got %q, err=%v; want %q", got, err, original)
		}
	})
}

func TestFileStoreConcurrentSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 12
	const iters = 25

	var wg sync.WaitGroup
	errs := make(chan error, workers*iters*2)
	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range iters {
				s := Defaults()
				s.GameRoot = filepath.Join(dir, fmt.Sprintf("root-%d", id))
				s.OfflineName = fmt.Sprintf("Player%d_%d", id, i)
				s.MaxMemoryMB = 1024 + id*100 + i
				if err := store.Save(s); err != nil {
					errs <- fmt.Errorf("worker %d iter %d save: %w", id, i, err)
					return
				}
				loaded, err := store.Load()
				if err != nil {
					errs <- fmt.Errorf("worker %d iter %d load: %w", id, i, err)
					return
				}
				if loaded.Schema != SchemaVersion || loaded.OfflineName == "" {
					errs <- fmt.Errorf("worker %d iter %d loaded unexpected %+v", id, i, loaded)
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

	// Verify final file parses cleanly and no temporary files were left behind.
	if _, err := store.Load(); err != nil {
		t.Fatalf("final Load: %v", err)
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

func TestMultipleFileStoresConcurrentSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for w := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			st, err := NewFileStore(path)
			if err != nil {
				errs <- err
				return
			}
			s := Defaults()
			s.GameRoot = filepath.Join(dir, fmt.Sprintf("root-%d", id))
			s.OfflineName = fmt.Sprintf("Player_%d", id)
			if err := st.Save(s); err != nil {
				errs <- fmt.Errorf("worker %d save: %w", id, err)
				return
			}
			loaded, err := st.Load()
			if err != nil {
				errs <- fmt.Errorf("worker %d load: %w", id, err)
				return
			}
			if loaded.Schema != SchemaVersion || loaded.OfflineName == "" {
				errs <- fmt.Errorf("worker %d loaded unexpected %+v", id, loaded)
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestFileStoreLoadFromReadOnlyDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ro-data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.OfflineName = "ReadOnlyPlayer"
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}
	// Remove lock file so Load has to work without creating a new lock file.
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

	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load from read-only dir: %v", err)
	}
	if got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}
