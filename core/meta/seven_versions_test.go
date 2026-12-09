package meta

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/platform"
)

// TestSevenVersionsGoldenLibraries verifies that inheritance merging, library
// deduplication, rule filtering and old/new natives selection reproduce the
// exact classpath library lists captured in research/verify/results/cmd-go-*.json
// across all 7 audited versions (vanilla 1.12.2 & 26.3, Forge 1.12.2 & 1.20.1,
// Fabric, Quilt and NeoForge).
func TestSevenVersionsGoldenLibraries(t *testing.T) {
	root := filepath.Join("testdata", "seven_versions")
	repo, err := NewRepository(RepoConfig{Root: root})
	if err != nil {
		t.Fatalf("NewRepository: %v", err)
	}

	winX64 := platform.Platform{OS: platform.Windows, Arch: platform.X86_64}

	versions := []string{
		"1.12.2",
		"1.12.2-forge-14.23.5.2864",
		"1.20.1-forge-47.4.29",
		"26.3",
		"fabric-loader-0.20.1-26.3",
		"quilt-loader-0.30.2-26.3",
		"neoforge-26.3.0.119",
	}

	for _, id := range versions {
		t.Run(id, func(t *testing.T) {
			goldenPath := filepath.Join("..", "..", "research", "verify", "results", "cmd-go-"+id+".json")
			want := extractGoldenLibraryPaths(t, goldenPath)

			resolved, err := repo.Resolve(context.Background(), id)
			if err != nil {
				t.Fatalf("Resolve(%s): %v", id, err)
			}

			selected := SelectLibraries(resolved, winX64)
			var got []string
			for _, lib := range selected {
				if lib.Path != "" {
					got = append(got, lib.Path)
				}
				if lib.NativeClassifier != "" && lib.NativePath != "" {
					got = append(got, lib.NativePath)
				}
			}

			if !slices.Equal(got, want) {
				t.Fatalf("%s library list mismatch: got %d entries, want %d entries\nfirst diff:\n%s",
					id, len(got), len(want), firstDiff(got, want))
			}
		})
	}
}

func extractGoldenLibraryPaths(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	var args []string
	if err := json.Unmarshal(data, &args); err != nil {
		t.Fatalf("parse golden %s: %v", path, err)
	}
	cpIdx := slices.Index(args, "-cp")
	if cpIdx < 0 || cpIdx+1 >= len(args) {
		t.Fatalf("golden %s missing -cp argument", path)
	}
	var libs []string
	for _, entry := range strings.Split(args[cpIdx+1], ";") {
		norm := strings.ReplaceAll(entry, "\\", "/")
		if _, after, ok := strings.Cut(norm, "/libraries/"); ok {
			libs = append(libs, after)
		}
	}
	return libs
}

func firstDiff(got, want []string) string {
	n := min(len(got), len(want))
	for i := range n {
		if got[i] != want[i] {
			return "index " + itoa(i) + ":\n  got:  " + got[i] + "\n  want: " + want[i]
		}
	}
	if len(got) > n {
		return "extra got[" + itoa(n) + "]: " + got[n]
	}
	return "missing want[" + itoa(n) + "]: " + want[n]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
