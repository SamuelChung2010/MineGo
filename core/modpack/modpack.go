// Package modpack reads modpacks: Modrinth's .mrpack and CurseForge's zip
// with a manifest.json (task #54, reuse checklist B12, test T30).
//
// It plans and unpacks; it does not install. core's InstallModpack does the
// install in one task:
//
//  1. Open the archive and read its index (Open).
//  2. For a CurseForge pack, ask MCIM for the files' download addresses
//     (CurseForgeAPI.Resolve). A file without one fails the install, naming
//     every such file (MissingFilesError); nothing is skipped silently.
//  3. Reserve the instance's version directory, versions/<ID>/, where ID
//     comes from the pack's name (DirName), and download Pack.Files into it
//     through the one download engine, every file checked by size and hash.
//  4. Unpack the overrides into it (ExtractOverrides).
//  5. Install the game version and the loader under ID, inheriting from
//     the game version, and save an isolated instance named after the pack.
//
// Every path a pack names is checked before anything is written (Target):
// no absolute path, no "..", no drive letter or colon, no backslash, and no
// symbolic link on the way inside the game directory. Overrides are written
// through an os.Root, which also refuses links leading outside it.
//
// Only Modrinth files whose env.client is not "unsupported" are installed;
// CurseForge files the manifest marks not required are left out.
//
// The package keeps no state; the HTTP client and the API address are given
// to CurseForgeAPI.
package modpack

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/modloader"
)

// Format is a modpack's format.
type Format string

// The formats MineGo installs.
const (
	Modrinth   Format = "modrinth"
	CurseForge Format = "curseforge"
)

// Pack is what a modpack asks for.
type Pack struct {
	Format  Format
	Name    string
	Version string
	// GameVersion is the vanilla version, e.g. "1.20.1".
	GameVersion string
	// Loader and LoaderVersion name the mod loader (modloader.Version's
	// Version); Vanilla and "" for none.
	Loader        modloader.Kind
	LoaderVersion string
	// Files are the files to download, relative to the game directory. A
	// CurseForge pack has none until CurseForgeAPI.Resolve fills them.
	Files []File
	// CurseForgeFiles are a CurseForge pack's required files.
	CurseForgeFiles []CurseForgeRef
	// Overrides are the archive directories unpacked into the game
	// directory, in order: a later one replaces a file of an earlier one.
	Overrides []string
}

// File is one file of a pack.
type File struct {
	// Path is relative to the game directory, with "/" separators. Target
	// checks it.
	Path string
	// URLs are the sources, tried in order.
	URLs []string
	// Size is the size in bytes. A CurseForge file may give 0 for unknown;
	// an .mrpack file always has one.
	Size int64
	// SHA1 is lower-case hex and always set; SHA512 is set for .mrpack
	// files.
	SHA1, SHA512 string
}

// CurseForgeRef names a CurseForge file.
type CurseForgeRef struct {
	ProjectID int64
	FileID    int64
}

// maxIndex bounds the size of modrinth.index.json and manifest.json.
const maxIndex = 32 << 20

// Open reads the modpack at path: a .mrpack (modrinth.index.json at the
// archive root) or a CurseForge zip (manifest.json at the root).
func Open(path string) (*Pack, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("modpack: open %q: %w", filepath.Base(path), err)
	}
	defer z.Close()
	return Read(&z.Reader)
}

// Read reads a modpack from an open archive (see Open).
func Read(z *zip.Reader) (*Pack, error) {
	if data, err := readEntry(z, "modrinth.index.json"); err == nil {
		return parseModrinth(data)
	} else if !errors.Is(err, errNoEntry) {
		return nil, err
	}
	if data, err := readEntry(z, "manifest.json"); err == nil {
		return parseCurseForge(data)
	} else if !errors.Is(err, errNoEntry) {
		return nil, err
	}
	return nil, errors.New("modpack: not a Modrinth or CurseForge modpack (no modrinth.index.json or manifest.json)")
}

var errNoEntry = errors.New("modpack: no such entry")

func readEntry(z *zip.Reader, name string) ([]byte, error) {
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		if f.UncompressedSize64 > maxIndex {
			return nil, fmt.Errorf("modpack: %s is too large", name)
		}
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("modpack: read %s: %w", name, err)
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, maxIndex+1))
		if err != nil {
			return nil, fmt.Errorf("modpack: read %s: %w", name, err)
		}
		if len(data) > maxIndex {
			return nil, fmt.Errorf("modpack: %s is too large", name)
		}
		return data, nil
	}
	return nil, errNoEntry
}

type mrIndex struct {
	FormatVersion int    `json:"formatVersion"`
	Game          string `json:"game"`
	VersionID     string `json:"versionId"`
	Name          string `json:"name"`
	Files         []struct {
		Path   string            `json:"path"`
		Hashes map[string]string `json:"hashes"`
		Env    *struct {
			Client string `json:"client"`
		} `json:"env"`
		Downloads []string `json:"downloads"`
		FileSize  *int64   `json:"fileSize"`
	} `json:"files"`
	Dependencies map[string]string `json:"dependencies"`
}

// The digests of empty content.
const (
	emptySHA1   = "da39a3ee5e6b4b0d3255bfef95601890afd80709"
	emptySHA512 = "cf83e1357eefb8bdf1542850d66d8007d620e4050b5715dc83f4a921d36ce9ce47d0d13c5d85f2b0ff8318d2877eec2f63b931bd47417a81a538327af927da3e"
)

// mrLoader maps an .mrpack dependency key to its loader.
func mrLoader(key string) (modloader.Kind, bool) {
	switch key {
	case "fabric-loader":
		return modloader.Fabric, true
	case "quilt-loader":
		return modloader.Quilt, true
	case "forge":
		return modloader.Forge, true
	case "neoforge":
		return modloader.NeoForge, true
	}
	return modloader.Vanilla, false
}

func parseModrinth(data []byte) (*Pack, error) {
	var idx mrIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("modpack: parse modrinth.index.json: %w", err)
	}
	if idx.FormatVersion != 1 || idx.Game != "minecraft" {
		return nil, fmt.Errorf("modpack: unsupported .mrpack (formatVersion %d, game %q)", idx.FormatVersion, idx.Game)
	}
	p := &Pack{
		Format:    Modrinth,
		Name:      strings.TrimSpace(idx.Name),
		Version:   idx.VersionID,
		Overrides: []string{"overrides", "client-overrides"},
	}
	for key, value := range idx.Dependencies {
		if key == "minecraft" {
			p.GameVersion = value
			continue
		}
		kind, ok := mrLoader(key)
		if !ok {
			return nil, fmt.Errorf("modpack: unknown dependency %q", key)
		}
		if p.Loader != modloader.Vanilla {
			return nil, fmt.Errorf("modpack: more than one loader (%s, %s)", p.Loader, kind)
		}
		p.Loader, p.LoaderVersion = kind, value
	}
	if p.GameVersion == "" {
		return nil, errors.New("modpack: modrinth.index.json names no Minecraft version")
	}
	for _, f := range idx.Files {
		if f.Env != nil && f.Env.Client == "unsupported" {
			continue
		}
		// The format requires both hashes and the size (Modrinth's .mrpack
		// specification); a missing size is not "unknown".
		if f.FileSize == nil {
			return nil, fmt.Errorf("modpack: %q has no fileSize", f.Path)
		}
		file := File{
			Path:   f.Path,
			URLs:   f.Downloads,
			Size:   *f.FileSize,
			SHA1:   strings.ToLower(f.Hashes["sha1"]),
			SHA512: strings.ToLower(f.Hashes["sha512"]),
		}
		if !isHex(file.SHA512, 128) {
			return nil, fmt.Errorf("modpack: %q has no valid SHA-512", f.Path)
		}
		// The download engine reads a size of 0 as unknown: an empty file
		// must say so by its hashes too.
		if file.Size == 0 && (file.SHA1 != emptySHA1 || file.SHA512 != emptySHA512) {
			return nil, fmt.Errorf("modpack: %q has size 0 but hashes of content", f.Path)
		}
		if err := checkFile(file); err != nil {
			return nil, err
		}
		p.Files = append(p.Files, file)
	}
	if err := checkDuplicates(p.Files); err != nil {
		return nil, err
	}
	return p, nil
}

type cfManifest struct {
	ManifestType    string `json:"manifestType"`
	ManifestVersion *int   `json:"manifestVersion"`
	Minecraft       struct {
		Version    string `json:"version"`
		ModLoaders []struct {
			ID      string `json:"id"`
			Primary bool   `json:"primary"`
		} `json:"modLoaders"`
	} `json:"minecraft"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Overrides string `json:"overrides"`
	Files     []struct {
		ProjectID int64 `json:"projectID"`
		FileID    int64 `json:"fileID"`
		Required  *bool `json:"required"`
	} `json:"files"`
}

// cfLoader maps a manifest.json loader ID ("forge-47.3.0") to its loader
// and version.
func cfLoader(id string) (modloader.Kind, string, bool) {
	for _, l := range [...]struct {
		prefix string
		kind   modloader.Kind
	}{
		{"neoforge-", modloader.NeoForge},
		{"forge-", modloader.Forge},
		{"fabric-", modloader.Fabric},
		{"quilt-", modloader.Quilt},
	} {
		if v, ok := strings.CutPrefix(id, l.prefix); ok && v != "" {
			return l.kind, v, true
		}
	}
	return modloader.Vanilla, "", false
}

func parseCurseForge(data []byte) (*Pack, error) {
	var m cfManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("modpack: parse manifest.json: %w", err)
	}
	if m.ManifestType != "" && m.ManifestType != "minecraftModpack" {
		return nil, fmt.Errorf("modpack: unsupported manifest type %q", m.ManifestType)
	}
	if m.ManifestVersion != nil && *m.ManifestVersion != 1 {
		return nil, fmt.Errorf("modpack: unsupported manifestVersion %d", *m.ManifestVersion)
	}
	if m.Minecraft.Version == "" {
		return nil, errors.New("modpack: manifest.json names no Minecraft version")
	}
	// Only a missing name means the default. A name given is checked as
	// given, except that one trailing "/" is allowed.
	overrides := "overrides"
	if m.Overrides != "" {
		if strings.HasPrefix(m.Overrides, "/") {
			return nil, fmt.Errorf("%w: overrides %q", ErrUnsafePath, m.Overrides)
		}
		overrides = strings.TrimSuffix(m.Overrides, "/")
		if err := checkRel(overrides); err != nil {
			return nil, err
		}
	}
	p := &Pack{
		Format:      CurseForge,
		Name:        strings.TrimSpace(m.Name),
		Version:     m.Version,
		GameVersion: m.Minecraft.Version,
		Overrides:   []string{overrides},
	}
	loaders := m.Minecraft.ModLoaders
	pick := -1
	for i, l := range loaders {
		if pick < 0 || l.Primary && !loaders[pick].Primary {
			pick = i
		}
	}
	if pick >= 0 {
		kind, version, ok := cfLoader(loaders[pick].ID)
		if !ok {
			return nil, fmt.Errorf("modpack: unknown loader %q", loaders[pick].ID)
		}
		p.Loader, p.LoaderVersion = kind, version
	}
	for _, f := range m.Files {
		if f.Required != nil && !*f.Required {
			continue
		}
		if f.ProjectID <= 0 || f.FileID <= 0 {
			return nil, fmt.Errorf("modpack: invalid CurseForge file %d/%d", f.ProjectID, f.FileID)
		}
		p.CurseForgeFiles = append(p.CurseForgeFiles, CurseForgeRef{ProjectID: f.ProjectID, FileID: f.FileID})
	}
	return p, nil
}

// isHex reports whether s is n lower-case hex digits.
func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// checkFile checks what every pack file needs: a safe path, a SHA-1 (both
// formats give one), a well-formed SHA-512 when there is one, a size that is
// not negative, and HTTPS downloads only.
func checkFile(f File) error {
	if err := checkRel(f.Path); err != nil {
		return err
	}
	if !isHex(f.SHA1, 40) {
		return fmt.Errorf("modpack: %q has no valid SHA-1", f.Path)
	}
	if f.SHA512 != "" && !isHex(f.SHA512, 128) {
		return fmt.Errorf("modpack: %q has a malformed SHA-512", f.Path)
	}
	if f.Size < 0 {
		return fmt.Errorf("modpack: %q has a negative size", f.Path)
	}
	if len(f.URLs) == 0 {
		return fmt.Errorf("modpack: %q has no download", f.Path)
	}
	for _, u := range f.URLs {
		if !strings.HasPrefix(u, "https://") {
			return fmt.Errorf("modpack: %q has a download that is not HTTPS", f.Path)
		}
	}
	return nil
}

func checkDuplicates(files []File) error {
	seen := make(map[string]File, len(files))
	for _, f := range files {
		key := strings.ToLower(path.Clean(f.Path))
		if prev, ok := seen[key]; ok && (prev.SHA1 != f.SHA1 || prev.SHA512 != f.SHA512) {
			return fmt.Errorf("modpack: %q is listed twice with different content", f.Path)
		}
		seen[key] = f
	}
	return nil
}

// ErrUnsafePath is the error of a path a pack names that would leave the
// game directory, or could on some platform.
var ErrUnsafePath = errors.New("modpack: unsafe path")

// checkRel accepts a relative "/"-separated path that stays inside its base
// directory on every platform.
func checkRel(rel string) error {
	if rel == "" || strings.ContainsAny(rel, "\\:\x00") || strings.HasPrefix(rel, "/") {
		return fmt.Errorf("%w: %q", ErrUnsafePath, rel)
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.TrimRight(seg, ". ") != seg {
			return fmt.Errorf("%w: %q", ErrUnsafePath, rel)
		}
	}
	return nil
}
