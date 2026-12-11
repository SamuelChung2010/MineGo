package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLauncherMatchesMygoJSON(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("mygo.json: %v", err)
	}
	if cfg.Version != Launcher {
		t.Errorf("version.Launcher = %q but mygo.json has version %q: change them together", Launcher, cfg.Version)
	}
}
