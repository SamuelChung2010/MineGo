package install

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/internal/fsutil"
	"github.com/SamuelChung2010/MineGo/core/meta"
)

const maxAssetIndexBytes = 32 << 20

type assetObject struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

type assetIndex struct {
	Objects      map[string]assetObject `json:"objects"`
	Virtual      bool                   `json:"virtual"`
	MapResources bool                   `json:"map_to_resources"`
}

type assetPlan struct {
	id        string
	index     assetIndex
	names     []string
	indexPath string
	indexData []byte
}

func (v *vanilla) planAssets(ctx context.Context, root string, p *installPlan, index *meta.AssetIndex) error {
	if !pathSegment(index.ID) || !validSHA1(index.SHA1) {
		return fmt.Errorf("invalid asset index metadata for %q", index.ID)
	}
	spec := meta.Download{URL: index.URL, Size: index.Size, SHA1: index.SHA1}
	if err := p.add(root, "assets/indexes/"+index.ID+".json", spec, v.mirror.Candidates); err != nil {
		return err
	}
	file := p.Files[len(p.Files)-1]
	parsed, data, err := v.readIndex(ctx, file)
	if err != nil {
		return fmt.Errorf("asset index %q: %w", index.ID, err)
	}
	assets := &assetPlan{id: index.ID, index: parsed, indexPath: file.Path, indexData: data}
	assets.names = make([]string, 0, len(parsed.Objects))
	for name := range parsed.Objects {
		assets.names = append(assets.names, name)
	}
	slices.Sort(assets.names)
	for _, name := range assets.names {
		if err := ctx.Err(); err != nil {
			return err
		}
		obj := parsed.Objects[name]
		if !validSHA1(obj.Hash) {
			return fmt.Errorf("invalid asset hash for %q", name)
		}
		if parsed.Virtual {
			if _, err := planPath(root, "assets/virtual/"+index.ID+"/"+name, p.parents); err != nil {
				return err
			}
		}
		if parsed.MapResources {
			if _, err := planPath(root, "resources/"+name, p.parents); err != nil {
				return err
			}
		}
		rel := objectPath(obj.Hash)
		spec := meta.Download{URL: resourcesURL + rel, Size: obj.Size, SHA1: obj.Hash}
		if err := p.add(root, "assets/objects/"+rel, spec, v.mirror.Candidates); err != nil {
			return err
		}
	}
	p.assetIndex = assets
	return nil
}

func objectPath(hash string) string {
	hash = strings.ToLower(hash)
	return hash[:2] + "/" + hash
}

// An index is metadata needed to enumerate the batch, like the version JSON.
// Reuse a verified local copy if possible. On a cache miss keep the verified
// response until Install can publish it, so the batch never fetches it twice.
func (v *vanilla) readIndex(ctx context.Context, file download.File) (assetIndex, []byte, error) {
	info, err := os.Lstat(file.Path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return assetIndex{}, nil, fmt.Errorf("%s is not a regular file", file.Path)
		}
		if info.Size() <= maxAssetIndexBytes {
			local, err := os.Open(file.Path)
			if err != nil {
				return assetIndex{}, nil, err
			}
			parsed, _, err := parseIndex(file, local)
			local.Close()
			if err == nil {
				return parsed, nil, nil
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return assetIndex{}, nil, err
	}
	if v.http == nil {
		return assetIndex{}, nil, errors.New("HTTP client is required to fetch an asset index")
	}
	if file.Size > maxAssetIndexBytes {
		return assetIndex{}, nil, fmt.Errorf("asset index exceeds %d bytes", maxAssetIndexBytes)
	}
	var attempts []error
	for _, url := range file.URLs {
		if err := ctx.Err(); err != nil {
			return assetIndex{}, nil, err
		}
		parsed, data, err := v.fetchIndex(ctx, file, url)
		if err == nil {
			return parsed, data, nil
		}
		attempts = append(attempts, err)
	}
	return assetIndex{}, nil, errors.Join(attempts...)
}

func (v *vanilla) fetchIndex(ctx context.Context, file download.File, url string) (assetIndex, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return assetIndex{}, nil, err
	}
	resp, err := v.http.Do(req)
	if err != nil {
		return assetIndex{}, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return assetIndex{}, nil, fmt.Errorf("asset index download returned HTTP %d", resp.StatusCode)
	}
	return parseIndex(file, resp.Body)
}

func parseIndex(file download.File, src io.Reader) (assetIndex, []byte, error) {
	data, err := io.ReadAll(io.LimitReader(src, maxAssetIndexBytes+1))
	if err != nil {
		return assetIndex{}, nil, err
	}
	if len(data) > maxAssetIndexBytes || file.Size > 0 && int64(len(data)) != file.Size {
		return assetIndex{}, nil, errors.New("asset index size mismatch")
	}
	sum := sha1.Sum(data)
	if hex.EncodeToString(sum[:]) != file.Hash.SHA1 {
		return assetIndex{}, nil, errors.New("asset index SHA-1 mismatch")
	}
	var parsed assetIndex
	if err := json.Unmarshal(data, &parsed); err != nil {
		return assetIndex{}, nil, err
	}
	if parsed.Objects == nil {
		return assetIndex{}, nil, errors.New("asset index has no objects map")
	}
	return parsed, data, nil
}

func (p *installPlan) saveIndex() error {
	// Install calls this before publishing the index or fetching any files,
	// even with a local or absent index. Recheck each distinct parent here:
	// a directory could have been replaced since its first use in the plan.
	for path := range p.parents {
		if err := inspectGamePath(path, true); err != nil {
			return err
		}
	}
	p.parents = nil
	if p.assetIndex == nil || p.assetIndex.indexData == nil {
		return nil
	}
	index := p.assetIndex
	if err := os.MkdirAll(filepath.Dir(index.indexPath), 0o755); err != nil {
		return fmt.Errorf("install: create asset index directory: %w", err)
	}
	if err := fsutil.WriteFileAtomic(index.indexPath, index.indexData, 0o644); err != nil {
		return fmt.Errorf("install: publish asset index: %w", err)
	}
	return nil
}
