package modloader

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
)

// forgePlan contains only loader-specific inputs. The caller owns the
// vanilla installation and the final publication of the child version.
type forgePlan struct {
	child   *meta.ClientJSON
	profile *forgeProfile
	files   []download.File
}

func (c forgeCatalog) readPlan(ctx context.Context, installer, game, id, root string, p platform.Platform, mappings meta.Download) (*forgePlan, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	z, err := zip.OpenReader(installer)
	if err != nil {
		return nil, fmt.Errorf("open Forge installer: %w", err)
	}
	defer z.Close()
	profile, child, err := parseForgeProfile(&z.Reader, game, id)
	if err != nil {
		return nil, err
	}
	plan := &forgePlan{child: child, profile: profile}
	if profile.Install.FilePath != "" {
		target, err := forgeLibrary(root, profile.Install.Path)
		if err != nil {
			return nil, err
		}
		if err = extractForgeEntry(&z.Reader, profile.Install.FilePath, target, nil); err != nil {
			return nil, err
		}
	}
	seen := map[string]meta.LibraryArtifact{}
	// Include processor-only tools in the download plan, never in the game classpath.
	libs := slices.Concat(profile.Libraries, child.Libraries)
	for _, lib := range libs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(lib.Rules) > 0 && !meta.RulesAllow(lib.Rules, p, nil) {
			continue
		}
		if profile.Install.FilePath != "" && lib.Name == profile.Install.Path {
			continue
		}
		rel, err := meta.MavenPath(lib.Name)
		if err != nil {
			return nil, err
		}
		var art meta.LibraryArtifact
		if lib.Downloads != nil && lib.Downloads.Artifact != nil {
			art = *lib.Downloads.Artifact
			if art.Path != "" && art.Path != rel {
				return nil, fmt.Errorf("library path %q does not match coordinate %s", art.Path, lib.Name)
			}
		}
		if prev, ok := seen[rel]; ok {
			if prev.Size > 0 && art.Size > 0 && prev.Size != art.Size || prev.SHA1 != "" && art.SHA1 != "" && !strings.EqualFold(prev.SHA1, art.SHA1) {
				return nil, fmt.Errorf("conflicting metadata for %s", lib.Name)
			}
			continue
		}
		seen[rel] = art
		target, err := forgePath(root, "libraries/"+rel)
		if err != nil {
			return nil, err
		}
		entry := "maven/" + rel
		if _, err = fs.Stat(&z.Reader, entry); err == nil {
			if err = extractForgeEntry(&z.Reader, entry, target, &art); err != nil {
				return nil, err
			}
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if art.URL == "" {
			if lib.Downloads != nil {
				return nil, fmt.Errorf("missing embedded library %s", lib.Name)
			}
			base := lib.URL
			if base == "" {
				base = "https://libraries.minecraft.net"
			}
			art.URL = strings.TrimRight(base, "/") + "/" + rel
		}
		f, err := c.libraryFile(ctx, art.URL, target, art.Size, art.SHA1)
		if err != nil {
			return nil, err
		}
		plan.files = append(plan.files, f)
	}
	// Forge 1.20.1 normally fetches Mojang mappings from within Java. Plan
	// that transfer from the parent manifest so mirror, size and digest apply.
	for _, proc := range profile.Processors {
		if !proc.client() || !slices.Contains(proc.Args, "DOWNLOAD_MOJMAPS") {
			continue
		}
		i := slices.Index(proc.Args, "--output")
		if i < 0 || i+1 >= len(proc.Args) {
			return nil, fmt.Errorf("missing mapping output")
		}
		raw := proc.Args[i+1]
		if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
			raw = profile.Data[raw[1:len(raw)-1]].Client
		}
		if !strings.HasPrefix(raw, "[") || !strings.HasSuffix(raw, "]") {
			return nil, fmt.Errorf("invalid mappings coordinate %q", raw)
		}
		path, err := forgeLibrary(root, raw[1:len(raw)-1])
		if err != nil {
			return nil, err
		}
		if mappings.URL == "" || mappings.Size <= 0 || !validForgeSHA1(mappings.SHA1) {
			return nil, fmt.Errorf("missing verified client_mappings for %s", game)
		}
		f, err := c.libraryFile(ctx, mappings.URL, path, mappings.Size, mappings.SHA1)
		if err != nil {
			return nil, err
		}
		plan.files = append(plan.files, f)
	}
	return plan, nil
}
