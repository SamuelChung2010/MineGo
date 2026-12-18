package install

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/task"
)

type planRepo struct {
	meta.Repository
	version *meta.ClientJSON
}

func (r planRepo) Resolve(context.Context, string) (*meta.ClientJSON, error) {
	return r.version, nil
}

func localAssetPlan(t testing.TB, index assetIndex) (planRepo, Request) {
	t.Helper()
	req := Request{Root: t.TempDir(), VersionID: "test"}
	data, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(req.Root, "assets", "indexes")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.json"), data, 0644); err != nil {
		t.Fatal(err)
	}
	return planRepo{version: &meta.ClientJSON{
		ID:         req.VersionID,
		Downloads:  map[string]meta.Download{"client": {URL: clientURL, Size: 3}},
		AssetIndex: &meta.AssetIndex{ID: "test", URL: indexURL, Size: int64(len(data)), SHA1: digest(data)},
	}}, req
}

func BenchmarkPlanAssets4096(b *testing.B) {
	index := assetIndex{Objects: make(map[string]assetObject)}
	data := make([]byte, 16<<10)
	for i := range 4096 {
		binary.LittleEndian.PutUint64(data, uint64(i))
		index.Objects[fmt.Sprintf("sounds/%04d.ogg", i)] = assetObject{Hash: digest(data), Size: int64(len(data))}
	}
	repo, req := localAssetPlan(b, index)
	for i := range 4096 {
		binary.LittleEndian.PutUint64(data, uint64(i))
		path := filepath.Join(req.Root, "assets", "objects", objectPath(digest(data)))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			b.Fatal(err)
		}
	}
	inst := New(repo, nil, nil, nil)
	b.ReportAllocs()
	for b.Loop() {
		plan, err := inst.Plan(b.Context(), req)
		if err != nil {
			b.Fatal(err)
		}
		if len(plan.Files) != 4096+2 {
			b.Fatalf("got %d files", len(plan.Files))
		}
	}
}

// Freeze the complete result, including sorted names, a duplicate object,
// normalized hashes and the order of two distinct objects in the same bucket.
func TestPlanSharedParents(t *testing.T) {
	first, second := strings.Repeat("a", 40), "aa"+strings.Repeat("0", 38)
	repo, req := localAssetPlan(t, assetIndex{
		Virtual: true, MapResources: true,
		Objects: map[string]assetObject{
			"lang/c": {Hash: first, Size: 5},
			"lang/b": {Hash: second, Size: 7},
			"lang/a": {Hash: strings.ToUpper(first), Size: 5},
		},
	})
	file := func(rel, url, hash string, size int64) download.File {
		return download.File{Path: filepath.Join(req.Root, rel), URLs: []string{url}, Hash: download.Hash{SHA1: hash}, Size: size, Required: true}
	}
	idx := repo.version.AssetIndex
	want := &Plan{Version: repo.version, Bytes: 3 + idx.Size + 5 + 7, Files: []download.File{
		file("versions/test/test.jar", clientURL, "", 3),
		file("assets/indexes/test.json", indexURL, idx.SHA1, idx.Size),
		file("assets/objects/aa/"+first, resourcesURL+"aa/"+first, first, 5),
		file("assets/objects/aa/"+second, resourcesURL+"aa/"+second, second, 7),
	}}
	got, err := New(repo, nil, nil, nil).Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func symlinkPath(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func TestPlanRejectsSymlinks(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, rel := range []string{
		"assets", "assets/objects", "assets/objects/aa", "assets/objects/aa/" + a,
		"assets/virtual", "assets/virtual/test", "assets/virtual/test/first",
		"resources", "resources/first",
		// The first object has already validated the shared ancestors.
		"assets/objects/bb", "assets/objects/bb/" + b,
		"assets/virtual/test/second", "assets/virtual/test/second/file",
		"resources/second", "resources/second/file",
	} {
		t.Run(rel, func(t *testing.T) {
			repo, req := localAssetPlan(t, assetIndex{
				Virtual: true, MapResources: true,
				Objects: map[string]assetObject{"first/file": {Hash: a}, "second/file": {Hash: b}},
			})
			path := filepath.Join(req.Root, rel)
			if rel == "assets" {
				if err := os.Rename(path, filepath.Join(req.Root, "original")); err != nil {
					t.Fatal(err)
				}
			}
			symlinkPath(t, path)
			if _, err := New(repo, nil, nil, nil).Plan(t.Context(), req); !errors.Is(err, fsutil.ErrOutside) {
				t.Fatalf("got %v, want ErrOutside", err)
			}
		})
	}
}

func TestPlanRechecksParentsBetweenCalls(t *testing.T) {
	repo, req := localAssetPlan(t, assetIndex{Objects: map[string]assetObject{"file": {Hash: strings.Repeat("a", 40)}}})
	inst := New(repo, nil, nil, nil)
	dir := filepath.Join(req.Root, "assets", "objects", "aa")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.Plan(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	symlinkPath(t, dir)
	if _, err := inst.Plan(t.Context(), req); !errors.Is(err, fsutil.ErrOutside) {
		t.Fatalf("got %v, want ErrOutside", err)
	}
}

func TestPlanRechecksDuplicateTarget(t *testing.T) {
	root := t.TempDir()
	p := &installPlan{paths: make(map[string]int), parents: make(map[string]struct{})}
	add := func() error {
		return p.add(root, "a/b/file", meta.Download{URL: clientURL}, func(url string) []string { return []string{url} })
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	if len(p.parents) != 2 {
		t.Fatalf("recorded %d parents, want 2", len(p.parents))
	}
	symlinkPath(t, filepath.Join(root, "a", "b", "file"))
	if err := add(); !errors.Is(err, fsutil.ErrOutside) {
		t.Fatalf("duplicate target: got %v, want ErrOutside", err)
	}
}

type afterPlan struct {
	task.Handle
	swap func()
}

func (h afterPlan) SetTotal(int64, int64) { h.swap() }

func TestIntegrationRecheckParentsBeforeFetch(t *testing.T) {
	f := newFixture(t, false, nil)
	h := afterPlan{Handle: task.Nop(t.Context()), swap: func() {
		symlinkPath(t, f.local("assets/objects"))
	}}
	err := f.inst.Install(t.Context(), f.req, h)
	if !errors.Is(err, fsutil.ErrOutside) || f.engine.calls != 0 {
		t.Fatalf("got %v and %d fetches, want ErrOutside before fetch", err, f.engine.calls)
	}
	assertAbsent(t, f.local("assets/indexes/test.json"))
}

func TestPlanRejectsInvalidPaths(t *testing.T) {
	base := t.TempDir()
	parents := make(map[string]struct{})
	for _, rel := range []string{"", ".", "/file", "../file", "a/../file", "a//file", "a\\file", "a:file", "a\x00file"} {
		if _, err := planPath(base, rel, parents); !errors.Is(err, fsutil.ErrOutside) {
			t.Errorf("%q: got %v, want ErrOutside", rel, err)
		}
	}
}

func TestGamePathMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mode   os.FileMode
		parent bool
		reject bool
	}{
		{"directory", os.ModeDir, true, false},
		{"cloud directory parent", os.ModeDir | os.ModeIrregular, true, false},
		{"cloud directory target", os.ModeDir | os.ModeIrregular, false, false},
		{"irregular file needs identity check", os.ModeIrregular, false, false},
		{"junction parent", os.ModeIrregular, true, true},
		{"regular file parent", 0644, true, true},
		{"directory symlink", os.ModeDir | os.ModeSymlink, true, true},
		{"target symlink", os.ModeSymlink, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkGamePathMode("entry", tc.mode, tc.parent)
			if tc.reject && !errors.Is(err, fsutil.ErrOutside) || !tc.reject && err != nil {
				t.Fatalf("mode %v, parent %t: got %v, reject = %t", tc.mode, tc.parent, err, tc.reject)
			}
		})
	}
}

func TestRecheckParentsReportsAncestorFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "parent")
	if err := os.WriteFile(dir, nil, 0644); err != nil {
		t.Fatal(err)
	}
	p := &installPlan{parents: map[string]struct{}{filepath.Join(dir, "child"): {}, dir: {}}}
	if err := p.saveIndex(); !errors.Is(err, fsutil.ErrOutside) || !strings.Contains(err.Error(), fmt.Sprintf("%q", dir)) {
		t.Fatalf("got %v, want rejection of %q even without an asset index", err, dir)
	}
}

func TestIrregularTargetIdentity(t *testing.T) {
	dir := t.TempDir()
	file, other := filepath.Join(dir, "file"), filepath.Join(dir, "other")
	for _, path := range []string{file, other} {
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkIrregularTarget(file, info); err != nil {
		t.Fatalf("same file: %v", err)
	}
	for _, path := range []string{dir, other, filepath.Join(dir, "missing")} {
		if err := checkIrregularTarget(path, info); !errors.Is(err, fsutil.ErrOutside) {
			t.Errorf("%q: got %v, want ErrOutside", path, err)
		}
	}
}
