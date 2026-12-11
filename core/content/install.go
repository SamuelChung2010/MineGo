package content

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// maxDependencies bounds the dependencies one install resolves, against
// dependency loops and runaway trees.
const maxDependencies = 64

// InstallRequest is one file to install into an instance. Core fills it
// from the API's ContentRequest and the instance.
type InstallRequest struct {
	// GameDir is the instance's game directory (absolute).
	GameDir string
	// GameVersion and Loader choose dependency files.
	GameVersion string
	Loader      modloader.Kind
	// Type is the project type of File; it decides the target folder.
	Type ProjectType
	File File
	// World is the save folder a data pack goes into.
	World string
	// WithDependencies also installs required dependencies: for each, the
	// newest compatible release file for GameVersion and Loader.
	WithDependencies bool
}

// planned is one file and the folder it goes into.
type planned struct {
	file File
	dir  string
}

// Install downloads req.File (and its required dependencies) into the
// instance: mods into mods/, resource packs into resourcepacks/, shaders into
// shaderpacks/, data packs into saves/<World>/datapacks/ (a data pack
// project's .jar build is a mod and goes into mods/). Every file is verified
// against its size and SHA-1/SHA-512 before it appears under its name, and a
// file whose name is already there is not downloaded again. Dependencies are
// resolved before anything is downloaded: one that cannot be fails the
// install. Modpacks are not installed here.
func (s *Service) Install(h task.Handle, req InstallRequest) error {
	if s.downloads == nil {
		return errors.New("content: Service has no download engine")
	}
	ctx := h.Context()
	h.SetStage("prepare")
	dir, err := targetDir(req.GameDir, req.Type, req.File, req.World)
	if err != nil {
		return err
	}
	plan := []planned{{req.File, dir}}
	if req.WithDependencies {
		h.SetStage("dependencies")
		deps, err := s.dependencies(h, req)
		if err != nil {
			return err
		}
		plan = append(plan, deps...)
	}
	var files []download.File
	for _, p := range plan {
		f, exists, err := s.downloadFile(req.GameDir, p.dir, p.file)
		if err != nil {
			return err
		}
		if exists {
			h.Log(event.Info, "content", "已存在，跳过："+p.file.FileName)
			continue
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		return nil
	}
	h.SetStage("download")
	_, err = s.downloads.Fetch(ctx, files, h)
	return err
}

// dependencies resolves the required dependencies of req.File, breadth
// first, without repeating a project (or the file's own).
func (s *Service) dependencies(h task.Handle, req InstallRequest) ([]planned, error) {
	ctx := h.Context()
	seen := map[string]bool{string(req.File.Source) + "/" + req.File.ProjectID: true}
	type pending struct {
		Dependency
		fromDatapack bool
	}
	var queue []pending
	enqueue := func(t ProjectType, f File) error {
		fromDatapack := t == Datapack && !strings.EqualFold(filepath.Ext(f.FileName), ".jar")
		deps := f.Dependencies
		if f.Source == Modrinth && slices.ContainsFunc(deps, func(d Dependency) bool { return d.Required && d.ProjectID == "" }) {
			var err error
			deps, err = s.modrinth.resolveFileDependencies(ctx, f)
			if err != nil {
				return err
			}
		}
		for _, dep := range deps {
			queue = append(queue, pending{dep, fromDatapack})
		}
		return nil
	}
	if err := enqueue(req.Type, req.File); err != nil {
		return nil, err
	}
	var out []planned
	var missing []string
	attempted := 0
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		key := string(d.Source) + "/" + d.ProjectID
		if !d.Required || seen[key] {
			continue
		}
		seen[key] = true
		if attempted >= maxDependencies {
			return nil, fmt.Errorf("content: more than %d dependencies", maxDependencies)
		}
		attempted++
		info, err := s.project(ctx, d.Source, d.ProjectID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			missing = append(missing, fmt.Sprintf("%s %s（%v）", d.Source.Name(), d.ProjectID, err))
			continue
		}
		f, typ, err := s.dependencyRelease(ctx, req, d.Dependency, info, d.fromDatapack)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			missing = append(missing, fmt.Sprintf("%s（%v）", info.Title, err))
			continue
		}
		dir, err := targetDir(req.GameDir, typ, f, req.World)
		if err != nil {
			missing = append(missing, fmt.Sprintf("%s（%v）", info.Title, err))
			continue
		}
		out = append(out, planned{f, dir})
		if err := enqueue(typ, f); err != nil {
			return nil, err
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("content: required dependencies cannot be installed: %s", strings.Join(missing, "；"))
	}
	return out, nil
}

// A data pack can require another data pack even if Modrinth also lists it
// as a mod. Try its data pack builds for the selected world first.
func (s *Service) dependencyRelease(ctx context.Context, req InstallRequest, dep Dependency, info projectInfo, fromDatapack bool) (File, ProjectType, error) {
	types := []ProjectType{info.Type}
	if fromDatapack && info.Type == Mod && info.hasDatapack {
		types = []ProjectType{Datapack, Mod}
	}
	for _, typ := range types {
		if typ == Mod && req.Loader == modloader.Vanilla {
			if len(types) == 1 {
				return File{}, "", errors.New("需要模组加载器")
			}
			break
		}
		files, err := s.projectFiles(ctx, dep.Source, typ, dep.ProjectID, req.GameVersion, req.Loader, 0)
		if err != nil {
			return File{}, "", err
		}
		for _, f := range files {
			if compatibleDependencyFile(typ, f, req.Loader) {
				return f, typ, nil
			}
		}
	}
	return File{}, "", fmt.Errorf("没有适用于 %s 的正式版", describe(req.GameVersion, req.Loader))
}

func compatibleDependencyFile(typ ProjectType, f File, loader modloader.Kind) bool {
	if f.Channel != Release {
		return false
	}
	switch typ {
	case Datapack:
		if strings.EqualFold(filepath.Ext(f.FileName), ".jar") {
			return loader != modloader.Vanilla && slices.Contains(f.Loaders, loader)
		}
		return true
	case Mod:
		if loader == modloader.Vanilla {
			return false
		}
		if len(f.Loaders) > 0 && !slices.Contains(f.Loaders, loader) {
			return false
		}
		return true
	default:
		return true
	}
}

func describe(gameVersion string, loader modloader.Kind) string {
	s := cmp.Or(gameVersion, "当前版本")
	if loader != modloader.Vanilla {
		s += " " + string(loader)
	}
	return s
}

// targetDir is the folder a file of type t goes into under gameDir.
func targetDir(gameDir string, t ProjectType, f File, world string) (string, error) {
	if !filepath.IsAbs(gameDir) {
		return "", fmt.Errorf("content: game directory must be absolute, got %q", gameDir)
	}
	var sub string
	switch t {
	case Mod:
		sub = "mods"
	case ResourcePack:
		sub = "resourcepacks"
	case Shader:
		sub = "shaderpacks"
	case Datapack:
		if strings.EqualFold(filepath.Ext(f.FileName), ".jar") {
			sub = "mods" // the project's mod build
			break
		}
		if world == "" {
			return "", errors.New("content: a data pack needs a world (save) to go into")
		}
		if !validName(world) {
			return "", fmt.Errorf("content: invalid world name %q", world)
		}
		saves, err := fsutil.Within(gameDir, "saves")
		if err != nil {
			return "", err
		}
		worldDir, err := fsutil.Within(saves, world)
		if err != nil {
			return "", fmt.Errorf("content: world %q: %w", world, err)
		}
		if fi, err := os.Stat(worldDir); err != nil || !fi.IsDir() {
			return "", fmt.Errorf("content: world %q does not exist", world)
		}
		dir := filepath.Join(worldDir, "datapacks")
		if err := checkRealWithin(gameDir, dir); err != nil {
			return "", err
		}
		return dir, nil
	case Modpack:
		return "", errors.New("content: modpacks are installed as new instances, not into one")
	default:
		return "", fmt.Errorf("content: cannot install project type %q", t)
	}
	dir, err := fsutil.Within(gameDir, sub)
	if err != nil {
		return "", err
	}
	if err := checkRealWithin(gameDir, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// checkRealWithin verifies that dir still resolves inside gameDir after
// following symlinks and Windows directory junctions along existing path
// components.
func checkRealWithin(gameDir, dir string) error {
	realBase, err := resolveRealPath(gameDir)
	if err != nil {
		return fmt.Errorf("content: resolve instance directory %q: %w", gameDir, err)
	}
	realDir, err := resolveRealPath(dir)
	if err != nil {
		return fmt.Errorf("content: resolve target directory %q: %w", dir, err)
	}
	if _, err := fsutil.Within(realBase, realDir); err != nil {
		return fmt.Errorf("content: target directory %q resolves outside instance directory: %w", dir, err)
	}
	return nil
}

// resolveRealPath resolves symlinks and Windows directory junctions along p,
// including when trailing path components do not exist yet.
func resolveRealPath(p string) (string, error) {
	cur := filepath.Clean(p)
	var missing []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			resolved, err := evalAllLinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}
}

const maxLinkHops = 64

// evalAllLinks resolves symlinks and Windows directory junctions along
// existing path p. On Windows, filepath.EvalSymlinks does not follow NTFS
// directory junctions, whereas os.Readlink resolves both.
func evalAllLinks(p string) (string, error) {
	cur := filepath.Clean(p)
	for range maxLinkHops {
		resolved, err := filepath.EvalSymlinks(cur)
		if err != nil {
			return "", err
		}
		next, changed, err := followOneLink(resolved)
		if err != nil {
			return "", err
		}
		if !changed {
			return resolved, nil
		}
		cur = next
	}
	return "", fmt.Errorf("too many links resolving %q", p)
}

func followOneLink(p string) (string, bool, error) {
	var prefixes []string
	for cur := filepath.Clean(p); ; {
		prefixes = append(prefixes, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	for i := len(prefixes) - 1; i >= 0; i-- {
		prefix := prefixes[i]
		target, err := os.Readlink(prefix)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(prefix), target)
		}
		if i == 0 {
			return filepath.Clean(target), true, nil
		}
		rest, err := filepath.Rel(prefix, p)
		if err != nil {
			return "", false, err
		}
		return filepath.Clean(filepath.Join(target, rest)), true, nil
	}
	return p, false, nil
}

// downloadFile describes f for the download engine. exists is true when a
// file of that name is already in dir: it is not downloaded again.
func (s *Service) downloadFile(gameDir, dir string, f File) (df download.File, exists bool, err error) {
	if !validName(f.FileName) {
		return df, false, fmt.Errorf("content: invalid file name %q", f.FileName)
	}
	if err := checkRealWithin(gameDir, dir); err != nil {
		return df, false, err
	}
	path, err := fsutil.Within(dir, f.FileName)
	if err != nil {
		return df, false, fmt.Errorf("content: file %q: %w", f.FileName, err)
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return df, false, fmt.Errorf("content: existing destination %q is not a regular file", path)
		}
		return df, true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return df, false, fmt.Errorf("content: %w", err)
	}
	if f.URL == "" {
		return df, false, fmt.Errorf("%w: %s", ErrNoDistribution, f.FileName)
	}
	if f.SHA1 == "" && f.SHA512 == "" {
		return df, false, fmt.Errorf("content: %s has no SHA-1 or SHA-512 to verify it with", f.FileName)
	}
	return download.File{
		Path:     path,
		URLs:     s.files.Candidates(f.URL),
		Size:     f.Size,
		Hash:     download.Hash{SHA1: strings.ToLower(f.SHA1), SHA512: strings.ToLower(f.SHA512)},
		Required: true,
	}, false, nil
}

// validName reports whether name is one plain file or folder name, valid on
// every platform: no separators, no "." or "..", no characters Windows
// forbids, no trailing dot or space.
func validName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	if strings.ContainsAny(name, `/\:*?"<>|`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// Worlds lists the saves of a game directory, most recently played first:
// the folders under saves/ that hold a level.dat. A game directory without
// saves has none.
func Worlds(gameDir string) ([]string, error) {
	if !filepath.IsAbs(gameDir) {
		return nil, fmt.Errorf("content: game directory must be absolute, got %q", gameDir)
	}
	saves := filepath.Join(gameDir, "saves")
	entries, err := os.ReadDir(saves)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("content: list worlds: %w", err)
	}
	type world struct {
		name   string
		played time.Time
	}
	var worlds []world
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := os.Stat(filepath.Join(saves, e.Name(), "level.dat"))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		worlds = append(worlds, world{e.Name(), info.ModTime()})
	}
	slices.SortFunc(worlds, func(a, b world) int { return cmp.Or(b.played.Compare(a.played), strings.Compare(a.name, b.name)) })
	names := make([]string, len(worlds))
	for i, w := range worlds {
		names[i] = w.name
	}
	return names, nil
}
