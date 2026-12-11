package content

import (
	"cmp"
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
	// newest release file for GameVersion and Loader (the newest file of any
	// channel when there is no release).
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
		f, exists, err := s.downloadFile(p.dir, p.file)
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
	queue := slices.Clone(req.File.Dependencies)
	var out []planned
	var missing []string
	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]
		key := string(d.Source) + "/" + d.ProjectID
		if !d.Required || seen[key] {
			continue
		}
		seen[key] = true
		if len(out) >= maxDependencies {
			return nil, fmt.Errorf("content: more than %d dependencies", maxDependencies)
		}
		info, err := s.project(ctx, d.Source, d.ProjectID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			missing = append(missing, fmt.Sprintf("%s %s（%v）", d.Source.Name(), d.ProjectID, err))
			continue
		}
		if info.Type == Mod && req.Loader == modloader.Vanilla {
			missing = append(missing, info.Title+"（需要模组加载器）")
			continue
		}
		files, err := s.Files(ctx, d.Source, info.Type, d.ProjectID, req.GameVersion, req.Loader)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			missing = append(missing, fmt.Sprintf("%s（%v）", info.Title, err))
			continue
		}
		f, ok := newestRelease(files)
		if !ok {
			missing = append(missing, info.Title+"（没有适用于 "+describe(req.GameVersion, req.Loader)+" 的文件）")
			continue
		}
		if f.Channel != Release {
			h.Log(event.Warn, "content", "依赖 "+info.Title+" 没有正式版，使用 "+string(f.Channel)+" 版 "+f.FileName)
		}
		dir, err := targetDir(req.GameDir, info.Type, f, req.World)
		if err != nil {
			missing = append(missing, fmt.Sprintf("%s（%v）", info.Title, err))
			continue
		}
		out = append(out, planned{f, dir})
		queue = append(queue, f.Dependencies...)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("content: required dependencies cannot be installed: %s", strings.Join(missing, "；"))
	}
	return out, nil
}

// newestRelease picks the newest release file, or the newest file of any
// channel when there is no release. files are newest first.
func newestRelease(files []File) (File, bool) {
	for _, f := range files {
		if f.Channel == Release {
			return f, true
		}
	}
	if len(files) > 0 {
		return files[0], true
	}
	return File{}, false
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
		return filepath.Join(worldDir, "datapacks"), nil
	case Modpack:
		return "", errors.New("content: modpacks are installed as new instances, not into one")
	default:
		return "", fmt.Errorf("content: cannot install project type %q", t)
	}
	return fsutil.Within(gameDir, sub)
}

// downloadFile describes f for the download engine. exists is true when a
// file of that name is already in dir: it is not downloaded again.
func (s *Service) downloadFile(dir string, f File) (df download.File, exists bool, err error) {
	if !validName(f.FileName) {
		return df, false, fmt.Errorf("content: invalid file name %q", f.FileName)
	}
	path, err := fsutil.Within(dir, f.FileName)
	if err != nil {
		return df, false, fmt.Errorf("content: file %q: %w", f.FileName, err)
	}
	if _, err := os.Lstat(path); err == nil {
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
