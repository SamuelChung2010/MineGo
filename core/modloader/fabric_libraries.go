package modloader

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/SamuelChung2010/MineGo/core/meta"
)

// The installer consumes downloads.artifact. Fabric instead puts integrity
// fields on the library itself, while Quilt generally only names a Maven
// repository. Prepare a separate planning view so the profile stays intact.
func (m loaderMeta) profileLibraries(ctx context.Context, profile []byte) ([]meta.Library, error) {
	var doc struct {
		Libraries []struct {
			meta.Library
			Size int64
			SHA1 string
		}
	}
	if err := json.Unmarshal(profile, &doc); err != nil {
		return nil, fmt.Errorf("modloader: decode libraries: %w", err)
	}
	if len(doc.Libraries) == 0 {
		return nil, errors.New("modloader: loader profile has no libraries")
	}
	libraries := make([]meta.Library, 0, len(doc.Libraries))
	for _, lib := range doc.Libraries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		normalized, err := NormalizeLibrary(lib.Library, lib.SHA1, lib.Size)
		if err != nil {
			return nil, err
		}
		art := normalized.Downloads.Artifact
		if art == nil {
			return nil, fmt.Errorf("modloader: missing artifact for %q", lib.Name)
		}
		// NormalizeLibrary preserves pre-existing downloads. Check those
		// before using their URL for integrity metadata.
		if lib.Downloads != nil {
			want, err := meta.MavenPath(lib.Name)
			u, parseErr := url.Parse(art.URL)
			if err != nil || art.Path != want || parseErr != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
				return nil, fmt.Errorf("modloader: invalid artifact for %q", lib.Name)
			}
		}
		if err := m.completeArtifact(ctx, art); err != nil {
			return nil, fmt.Errorf("modloader: plan library %q: %w", lib.Name, err)
		}
		libraries = append(libraries, normalized)
	}
	return libraries, nil
}

func (m loaderMeta) completeArtifact(ctx context.Context, art *meta.LibraryArtifact) error {
	var err error
	if art.SHA1 == "" {
		art.SHA1, err = loaderRequest(ctx, m, http.MethodGet, art.URL+".sha1", func(resp *http.Response) (string, error) {
			data, err := loaderResponseBody(resp, 1024)
			if err != nil {
				return "", err
			}
			fields := strings.Fields(string(data))
			if len(fields) == 0 {
				return "", errors.New("empty SHA-1 sidecar")
			}
			return loaderSHA1(fields[0])
		})
	} else {
		art.SHA1, err = loaderSHA1(art.SHA1)
	}
	if err != nil {
		return err
	}
	if art.Size < 0 {
		return errors.New("negative library size")
	}
	if art.Size == 0 {
		art.Size, err = loaderRequest(ctx, m, http.MethodHead, art.URL, func(resp *http.Response) (int64, error) {
			if resp.ContentLength <= 0 {
				return 0, errors.New("missing library size")
			}
			return resp.ContentLength, nil
		})
	}
	return err
}

func loaderSHA1(value string) (string, error) {
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 20 {
		return "", errors.New("invalid library SHA-1")
	}
	return strings.ToLower(value), nil
}
