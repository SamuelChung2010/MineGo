package modloader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SamuelChung2010/MineGo/core/netx"
)

// Both metadata services publish launcher profiles directly for compatible
// game/loader pairs. Keep the original bytes, including Maven integrity
// fields and extension keys that the vanilla ClientJSON type doesn't model.
type loaderMeta struct {
	client *http.Client
	mirror netx.Mirror
	base   string
	prefix string
}

func fabricMeta(client *http.Client, mirror netx.Mirror) loaderMeta {
	return loaderMeta{client, mirror, "https://meta.fabricmc.net/v2/versions/loader", "fabric-loader-"}
}

type metaRelease struct {
	Version string
	Stable  bool
}

func validMetaSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\:\x00")
}

func (m loaderMeta) compatible(ctx context.Context, game string) ([]metaRelease, error) {
	if !validMetaSegment(game) {
		return nil, fmt.Errorf("modloader: invalid game version %q", game)
	}
	return fetchMeta(ctx, m, "/"+url.PathEscape(game), func(data []byte) ([]metaRelease, error) {
		var rows []struct{ Loader metaRelease }
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, err
		}
		if rows == nil {
			return nil, errors.New("expected a loader list")
		}
		versions := make([]metaRelease, 0, len(rows))
		for _, row := range rows {
			if !validMetaSegment(row.Loader.Version) {
				return nil, fmt.Errorf("invalid loader version %q", row.Loader.Version)
			}
			versions = append(versions, row.Loader)
		}
		return versions, nil
	})
}

func (m loaderMeta) profile(ctx context.Context, game, loader string) ([]byte, error) {
	if !validMetaSegment(game) || !validMetaSegment(loader) {
		return nil, fmt.Errorf("modloader: invalid game/loader pair %q/%q", game, loader)
	}
	path := "/" + url.PathEscape(game) + "/" + url.PathEscape(loader) + "/profile/json"
	return fetchMeta(ctx, m, path, func(data []byte) ([]byte, error) {
		var header struct{ ID, InheritsFrom, MainClass string }
		if err := json.Unmarshal(data, &header); err != nil {
			return nil, err
		}
		if header.ID != m.prefix+loader+"-"+game || header.InheritsFrom != game || header.MainClass == "" {
			return nil, fmt.Errorf("unexpected launcher profile %q (parent %q)", header.ID, header.InheritsFrom)
		}
		return data, nil
	})
}

func fetchMeta[T any](ctx context.Context, m loaderMeta, path string, decode func([]byte) (T, error)) (T, error) {
	var zero T
	if m.client == nil {
		return zero, errors.New("modloader: missing metadata HTTP client")
	}
	official := m.base + path
	urls := []string{official}
	if m.mirror != nil {
		if candidates := m.mirror.Candidates(official); len(candidates) > 0 {
			urls = candidates
		}
	}
	var last error
	for _, candidate := range urls {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		data, err := readLoaderMeta(ctx, m.client, candidate)
		if err == nil {
			var value T
			value, err = decode(data)
			if err == nil {
				return value, nil
			}
		}
		last = fmt.Errorf("modloader: read %s: %w", candidate, err)
	}
	return zero, last
}

func readLoaderMeta(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const limit = 16 << 20 // Per-game compatibility lists include each release's launch metadata.
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if len(data) > limit {
		return nil, errors.New("loader metadata exceeds 16 MiB")
	}
	return data, err
}
