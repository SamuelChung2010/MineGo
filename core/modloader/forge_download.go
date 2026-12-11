package modloader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func (c forgeCatalog) installerURL(game, version string) (string, error) {
	if !validBuildID(game) || !validBuildID(version) {
		return "", fmt.Errorf("invalid game or loader version")
	}
	artifact := "forge"
	build := game + "-" + version
	if c.neo {
		if neoGame(version) != game {
			return "", fmt.Errorf("NeoForge %q does not target %s", version, game)
		}
		if game != "1.20.1" {
			artifact = "neoforge"
			build = version
		}
	}
	return c.repository(game) + "/" + build + "/" + artifact + "-" + build + "-installer.jar", nil
}

func (c forgeCatalog) fetchInstaller(ctx context.Context, engine download.Engine, game, version, path string, h task.Handle) error {
	official, err := c.installerURL(game, version)
	if err != nil {
		return err
	}
	urls := c.mirror.Candidates(official)
	var failures []error
	for i, u := range urls {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := c.mavenFile(ctx, u, path, 0, "")
		if err == nil {
			f.URLs = urls[i:]
			_, err = engine.Fetch(ctx, []download.File{f}, h)
		}
		if err == nil {
			return nil
		}
		failures = append(failures, err)
	}
	return fmt.Errorf("fetch installer %s: %w", official, errors.Join(append(failures, errors.New("exhausted installer sources"))...))
}

// mavenFile fills in legacy metadata before anything is written. Modern
// install profiles already carry both fields and need no metadata request.
func (c forgeCatalog) mavenFile(ctx context.Context, u, target string, size int64, hash string) (download.File, error) {
	if hash == "" {
		b, err := forgeMetadata(ctx, c.client, u+".sha1", 1024)
		if err != nil {
			return download.File{}, err
		}
		fields := strings.Fields(string(b))
		if len(fields) > 0 {
			hash = fields[0]
		}
	}
	if !validForgeSHA1(hash) {
		return download.File{}, fmt.Errorf("invalid SHA-1 for %s", u)
	}
	if size == 0 {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
		if err != nil {
			return download.File{}, err
		}
		res, err := c.client.Do(req)
		if err != nil {
			return download.File{}, err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return download.File{}, fmt.Errorf("HEAD %s: %s", u, res.Status)
		}
		size = res.ContentLength
	}
	if size <= 0 {
		return download.File{}, fmt.Errorf("missing file size for %s", u)
	}
	return download.File{Path: target, URLs: []string{u}, Size: size, Hash: download.Hash{SHA1: strings.ToLower(hash)}, Required: true}, nil
}

func (c forgeCatalog) libraryFile(ctx context.Context, official, target string, size int64, hash string) (download.File, error) {
	urls := c.mirror.Candidates(official)
	var failures []error
	for _, u := range urls {
		f, err := c.mavenFile(ctx, u, target, size, hash)
		if err == nil {
			f.URLs = urls
			return f, nil
		}
		failures = append(failures, err)
	}
	return download.File{}, fmt.Errorf("library metadata for %s: %w", official, errors.Join(append(failures, errors.New("exhausted library sources"))...))
}
