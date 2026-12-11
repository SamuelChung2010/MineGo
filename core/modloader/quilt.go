package modloader

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/netx"
)

func quiltMeta(client *http.Client, mirror netx.Mirror) loaderMeta {
	return loaderMeta{client, mirror, "https://meta.quiltmc.org/v3/versions/loader", "quilt-loader-"}
}

// Quilt's game-specific endpoint returns compatible versions in unspecified
// order. Its global loader endpoint lists releases newest first (T26).
func (m loaderMeta) quiltVersions(ctx context.Context, game string) ([]metaRelease, error) {
	compatible, err := m.compatible(ctx, game)
	if err != nil || len(compatible) == 0 {
		return compatible, err
	}
	order, err := fetchMeta(ctx, m, "", func(data []byte) ([]metaRelease, error) {
		var versions []metaRelease
		if err := json.Unmarshal(data, &versions); err != nil {
			return nil, err
		}
		if len(versions) == 0 {
			return nil, errors.New("empty Quilt release list")
		}
		for _, v := range versions {
			if !validMetaSegment(v.Version) {
				return nil, errors.New("invalid Quilt release list")
			}
		}
		return versions, nil
	})
	if err != nil {
		return nil, err
	}
	remaining := make(map[string]bool, len(compatible))
	for _, v := range compatible {
		remaining[v.Version] = true
	}
	sorted := make([]metaRelease, 0, len(remaining))
	appendCompatible := func(versions []metaRelease) {
		for _, v := range versions {
			if remaining[v.Version] {
				delete(remaining, v.Version)
				// Quilt publishes SemVer without a separate stable flag.
				number, _, _ := strings.Cut(v.Version, "+")
				v.Stable = !strings.Contains(number, "-")
				sorted = append(sorted, v)
			}
		}
	}
	appendCompatible(order)
	// The mirror's two snapshots may be slightly out of sync.
	appendCompatible(compatible)
	return sorted, nil
}
