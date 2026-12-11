package modpack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// DefaultCurseForgeAPI is MCIM's mirror of CurseForge's API v1. MineGo has
// no CurseForge API key, so CurseForge is reached only through MCIM.
const DefaultCurseForgeAPI = "https://mod.mcimirror.top/curseforge/v1"

// CurseForgeAPI looks up CurseForge files.
type CurseForgeAPI struct {
	HTTP *http.Client
	// Base is the API root; empty means DefaultCurseForgeAPI.
	Base string
}

// MissingFilesError lists the CurseForge files that have no download
// address (or that the API does not know). The install fails with it.
type MissingFilesError struct {
	Files []string
}

func (e *MissingFilesError) Error() string {
	return fmt.Sprintf("modpack: %d CurseForge file(s) cannot be downloaded: %s", len(e.Files), strings.Join(e.Files, ", "))
}

// cfBatch is how many IDs one request asks for.
const cfBatch = 500

// maxResponse bounds an API answer.
const maxResponse = 64 << 20

// cfClassDir is the directory a file of a project of CurseForge class
// class goes in: resource packs and shaders have their own; mods, and any
// class MineGo does not know, go in mods/.
func cfClassDir(class int) string {
	switch class {
	case 12:
		return "resourcepacks"
	case 6552:
		return "shaderpacks"
	}
	return "mods"
}

type cfFile struct {
	ID          int64  `json:"id"`
	ModID       int64  `json:"modId"`
	FileName    string `json:"fileName"`
	FileLength  int64  `json:"fileLength"`
	DownloadURL string `json:"downloadUrl"`
	Hashes      []struct {
		Value string `json:"value"`
		Algo  int    `json:"algo"`
	} `json:"hashes"`
}

// Resolve turns refs into Files, each under mods/, resourcepacks/ or
// shaderpacks/ by its project's class. Files that cannot be installed fail
// Resolve with a *MissingFilesError naming each of them: files the API does
// not know or gives for another project, and files with no download address
// (their authors do not allow third-party downloads), no SHA-1 or no usable
// name. Nothing is skipped silently and no address is made up.
func (c CurseForgeAPI) Resolve(ctx context.Context, refs []CurseForgeRef) ([]File, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	fileIDs := make([]int64, 0, len(refs))
	modIDs := make([]int64, 0, len(refs))
	for _, r := range refs {
		fileIDs = append(fileIDs, r.FileID)
		modIDs = append(modIDs, r.ProjectID)
	}
	files := make(map[int64]cfFile, len(refs))
	for chunk := range chunks(fileIDs) {
		var resp struct {
			Data []cfFile `json:"data"`
		}
		if err := c.post(ctx, "/mods/files", map[string][]int64{"fileIds": chunk}, &resp); err != nil {
			return nil, err
		}
		for _, f := range resp.Data {
			files[f.ID] = f
		}
	}
	classes := make(map[int64]int, len(refs))
	for chunk := range chunks(modIDs) {
		var resp struct {
			Data []struct {
				ID      int64 `json:"id"`
				ClassID int   `json:"classId"`
			} `json:"data"`
		}
		if err := c.post(ctx, "/mods", map[string][]int64{"modIds": chunk}, &resp); err != nil {
			return nil, err
		}
		for _, m := range resp.Data {
			classes[m.ID] = m.ClassID
		}
	}
	var out []File
	var missing []string
	for _, r := range refs {
		f, ok := files[r.FileID]
		label := fmt.Sprintf("%d/%d", r.ProjectID, r.FileID)
		if !ok {
			missing = append(missing, label)
			continue
		}
		if f.FileName != "" {
			label += " (" + f.FileName + ")"
		}
		if f.ModID != r.ProjectID || f.DownloadURL == "" || strings.Contains(f.FileName, "/") || checkRel(f.FileName) != nil {
			missing = append(missing, label)
			continue
		}
		dir := cfClassDir(classes[r.ProjectID])
		file := File{Path: dir + "/" + f.FileName, URLs: []string{f.DownloadURL}, Size: f.FileLength}
		for _, h := range f.Hashes {
			if h.Algo == 1 {
				file.SHA1 = strings.ToLower(h.Value)
			}
		}
		if err := checkFile(file); err != nil {
			missing = append(missing, label)
			continue
		}
		out = append(out, file)
	}
	if len(missing) > 0 {
		return nil, &MissingFilesError{Files: missing}
	}
	if err := checkDuplicates(out); err != nil {
		return nil, err
	}
	return out, nil
}

func chunks(ids []int64) func(func([]int64) bool) {
	return func(yield func([]int64) bool) {
		for i := 0; i < len(ids); i += cfBatch {
			if !yield(ids[i:min(i+cfBatch, len(ids))]) {
				return
			}
		}
	}
}

func (c CurseForgeAPI) post(ctx context.Context, path string, body any, out any) error {
	if c.HTTP == nil {
		return errors.New("modpack: no HTTP client")
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	base := strings.TrimRight(c.Base, "/")
	if base == "" {
		base = DefaultCurseForgeAPI
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("modpack: CurseForge request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("modpack: CurseForge %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("modpack: CurseForge %s: HTTP %d", path, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("modpack: CurseForge %s: %w", path, err)
	}
	if len(raw) > maxResponse {
		return fmt.Errorf("modpack: CurseForge %s: answer too large", path)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("modpack: CurseForge %s: %w", path, err)
	}
	return nil
}
