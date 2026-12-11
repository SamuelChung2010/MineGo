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
		artifact, err := m.loaderArtifact(ctx, lib.Name, lib.URL, lib.Size, lib.SHA1)
		if err != nil {
			return nil, fmt.Errorf("modloader: plan library %q: %w", lib.Name, err)
		}
		lib.Downloads = &meta.LibraryDownloads{Artifact: artifact}
		libraries = append(libraries, lib.Library)
	}
	return libraries, nil
}

func (m loaderMeta) loaderArtifact(ctx context.Context, name, repo string, size int64, sha1 string) (*meta.LibraryArtifact, error) {
	path, err := meta.MavenPath(name)
	if err != nil {
		return nil, err
	}
	if repo == "" {
		repo = "https://libraries.minecraft.net/"
	}
	u, err := url.Parse(repo)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid Maven repository URL")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + path
	official := u.String()
	if sha1 == "" {
		sha1, err = loaderRequest(ctx, m, http.MethodGet, official+".sha1", func(resp *http.Response) (string, error) {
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
		sha1, err = loaderSHA1(sha1)
	}
	if err != nil {
		return nil, err
	}
	if size < 0 {
		return nil, errors.New("negative library size")
	}
	if size == 0 {
		size, err = loaderRequest(ctx, m, http.MethodHead, official, func(resp *http.Response) (int64, error) {
			if resp.ContentLength <= 0 {
				return 0, errors.New("missing library size")
			}
			return resp.ContentLength, nil
		})
		if err != nil {
			return nil, err
		}
	}
	return &meta.LibraryArtifact{Path: path, URL: official, Size: size, SHA1: sha1}, nil
}

func loaderSHA1(value string) (string, error) {
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 20 {
		return "", errors.New("invalid library SHA-1")
	}
	return strings.ToLower(value), nil
}
