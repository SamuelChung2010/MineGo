package instance

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnsureLauncherProfilesCreatesMinimalValidFile(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".minecraft")
	if err := EnsureLauncherProfiles(root); err != nil {
		t.Fatalf("EnsureLauncherProfiles: %v", err)
	}

	path := filepath.Join(root, LauncherProfilesFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read created file: %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal created file: %v", err)
	}
	if _, ok := raw["profiles"].(map[string]any); !ok {
		t.Errorf("created file lacks profiles object: %s", data)
	}
	if v, ok := raw["version"].(float64); !ok || v != 3 {
		t.Errorf("created file version = %v, want 3", raw["version"])
	}
}

func TestEnsureLauncherProfilesPreservesExistingValidFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, LauncherProfilesFile)
	original := []byte("{\n  \"selectedProfile\": \"custom\",\n  \"profiles\": {\n    \"z\": {\"name\": \"Z\"}\n  },\n  \"version\": 3\n}\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := EnsureLauncherProfiles(root); err != nil {
		t.Fatalf("EnsureLauncherProfiles: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Errorf("EnsureLauncherProfiles modified valid file:\ngot:  %s\nwant: %s", got, original)
	}
}

func TestEnsureLauncherProfilesAddsMissingProfilesKey(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, LauncherProfilesFile)
	if err := os.WriteFile(path, []byte(`{"clientToken": "abc", "version": 3}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := EnsureLauncherProfiles(root); err != nil {
		t.Fatalf("EnsureLauncherProfiles: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"clientToken": "abc"`) || !strings.Contains(string(data), `"profiles": {}`) {
		t.Errorf("unexpected repaired file:\n%s", data)
	}
}

func TestEnsureLauncherProfilesBacksUpCorruptFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"invalid json", `{corrupt`},
		{"array root", `[]`},
		{"profiles not object", `{"profiles": []}`},
		{"profiles null", `{"profiles": null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, LauncherProfilesFile)
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}

			err := EnsureLauncherProfiles(root)
			if !errors.Is(err, ErrCorrupt) {
				t.Fatalf("EnsureLauncherProfiles err = %v, want ErrCorrupt", err)
			}
			bak, readErr := os.ReadFile(path + ".bak")
			if readErr != nil || string(bak) != tc.content {
				t.Errorf("backup = %q, err=%v; want %q", bak, readErr, tc.content)
			}

			// File on disk must now be valid so installers can run.
			lp, err := ReadLauncherProfiles(root)
			if err != nil {
				t.Fatalf("ReadLauncherProfiles after repair: %v", err)
			}
			if len(lp.Names()) != 0 {
				t.Errorf("repaired profiles names = %v, want empty", lp.Names())
			}
		})
	}
}

func TestEnsureLauncherProfilesPreservesOriginalWhenBackupFails(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, LauncherProfilesFile)
	original := []byte("{corrupt-keep-me")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	// Make the backup target a directory so backup fails.
	if err := os.Mkdir(path+".bak", 0o755); err != nil {
		t.Fatal(err)
	}

	err := EnsureLauncherProfiles(root)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("EnsureLauncherProfiles err = %v, want ErrCorrupt", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatalf("read original launcher_profiles.json: %v", readErr)
	}
	if !bytes.Equal(got, original) {
		t.Errorf("original file was overwritten when backup failed: got %q, want %q", got, original)
	}
}

func TestLauncherProfilesPreservesOrderAndUnknownFields(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, LauncherProfilesFile)
	input := `{
  "selectedProfile": "beta",
  "settings": {
    "crashAssistance": true,
    "keepLauncherOpen": false
  },
  "profiles": {
    "zebra": {
      "name": "Zebra",
      "lastVersionId": "1.20.1",
      "resolution": {"width": 1920, "height": 1080},
      "customFlag": 42
    },
    "alpha": {
      "name": "Alpha",
      "lastVersionId": "1.21.4"
    }
  },
  "launcherVersion": {
    "name": "2.20.0",
    "format": 21
  },
  "version": 3
}
`
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	lp, err := ReadLauncherProfiles(root)
	if err != nil {
		t.Fatalf("ReadLauncherProfiles: %v", err)
	}
	if want := []string{"zebra", "alpha"}; !slices.Equal(lp.Names(), want) {
		t.Fatalf("Names() = %v, want %v", lp.Names(), want)
	}

	zebra, ok := lp.Get("zebra")
	if !ok || zebra.Name != "Zebra" || zebra.LastVersionID != "1.20.1" {
		t.Fatalf("Get(zebra) = (%+v, %v)", zebra, ok)
	}

	// Update zebra's version and add a new profile; unknown fields and key order must survive.
	zebra.LastVersionID = "fabric-loader-0.16.10-1.20.1"
	lp.Set("zebra", zebra)
	lp.Set("middle", LauncherProfile{Name: "Middle", LastVersionID: "26.3"})

	if err := WriteLauncherProfiles(root, lp); err != nil {
		t.Fatalf("WriteLauncherProfiles: %v", err)
	}

	outBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := string(outBytes)

	// Check preserved unknown top-level and per-profile fields.
	for _, want := range []string{
		`"selectedProfile": "beta"`,
		`"crashAssistance": true`,
		`"launcherVersion":`,
		`"width": 1920`,
		`"customFlag": 42`,
		`"lastVersionId": "fabric-loader-0.16.10-1.20.1"`,
		`"middle":`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("written launcher_profiles.json lacks %q:\n%s", want, out)
		}
	}

	// Check preserved top-level order (selectedProfile before settings before profiles before launcherVersion before version).
	topOrder := []string{`"selectedProfile"`, `"settings"`, `"profiles"`, `"launcherVersion"`, `"version"`}
	prev := -1
	for _, k := range topOrder {
		idx := strings.Index(out, k)
		if idx <= prev {
			t.Errorf("top-level key %s out of order in:\n%s", k, out)
		}
		prev = idx
	}

	// Re-read and check profile order: zebra, alpha, middle.
	lp2, err := ReadLauncherProfiles(root)
	if err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if want := []string{"zebra", "alpha", "middle"}; !slices.Equal(lp2.Names(), want) {
		t.Errorf("re-read Names() = %v, want %v", lp2.Names(), want)
	}

	if !lp2.Delete("alpha") || lp2.Delete("alpha") {
		t.Errorf("Delete(alpha) returned unexpected result")
	}
	if want := []string{"zebra", "middle"}; !slices.Equal(lp2.Names(), want) {
		t.Errorf("Names() after Delete = %v, want %v", lp2.Names(), want)
	}
}
