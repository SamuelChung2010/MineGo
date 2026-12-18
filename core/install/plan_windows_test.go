//go:build windows

package install

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
)

func TestPlanRejectsJunction(t *testing.T) {
	repo, req := localAssetPlan(t, assetIndex{Objects: map[string]assetObject{"file": {Hash: strings.Repeat("a", 40)}}})
	// Keep the command independent of the spelling of the temp directory.
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "objects", "indexes")
	cmd.Dir = filepath.Join(req.Root, "assets")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	if _, err := New(repo, nil, nil, nil).Plan(t.Context(), req); !errors.Is(err, fsutil.ErrOutside) {
		t.Fatalf("junction parent: got %v, want ErrOutside", err)
	}
	if _, err := gamePath(req.Root, "assets/objects"); !errors.Is(err, fsutil.ErrOutside) {
		t.Fatalf("junction target: got %v, want ErrOutside", err)
	}
}
