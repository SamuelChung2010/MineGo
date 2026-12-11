package modloader

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SamuelChung2010/MineGo/core/netx"
)

const forgeMaven = "https://maven.minecraftforge.net/net/minecraftforge/forge"
const neoMaven = "https://maven.neoforged.net/releases/net/neoforged/neoforge"

type forgeCatalog struct {
	client *http.Client
	mirror netx.Mirror
	neo    bool
}

type forgeBuild struct {
	version     string
	released    time.Time
	stable      bool
	recommended bool
}

func (c forgeCatalog) repository(game string) string {
	if c.neo && game == "1.20.1" {
		return "https://maven.neoforged.net/releases/net/neoforged/forge"
	}
	if c.neo {
		return neoMaven
	}
	return forgeMaven
}

func validBuildID(s string) bool {
	if s == "" || s == "." || s == ".." {
		return false
	}
	for _, ch := range s {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || strings.ContainsRune(".-_+", ch)) {
			return false
		}
	}
	return true
}

func (c forgeCatalog) versions(ctx context.Context, game string) ([]forgeBuild, error) {
	if !validBuildID(game) {
		return nil, fmt.Errorf("invalid game version %q", game)
	}
	repo := c.repository(game)
	metadata := repo + "/maven-metadata.xml"
	suffix := "/maven/net/minecraftforge/forge/maven-metadata.xml"
	endpoint := "/forge/minecraft/"
	if c.neo {
		suffix = "/maven/net/neoforged/neoforge/maven-metadata.xml"
		if game == "1.20.1" {
			suffix = "/maven/net/neoforged/forge/maven-metadata.xml"
		}
		endpoint = "/neoforge/list/"
	}
	var failures []error
	for _, u := range c.mirror.Candidates(metadata) {
		base, bmcl := strings.CutSuffix(u, suffix)
		if bmcl {
			u = base + endpoint + game
		}
		data, err := forgeMetadata(ctx, c.client, u, 16<<20)
		var builds []forgeBuild
		if err == nil {
			if bmcl {
				builds, err = c.bmclBuilds(data, game)
			} else {
				builds, err = c.mavenBuilds(data, game)
			}
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if bmcl && len(builds) == 0 {
			continue
		}
		if !c.neo && len(builds) > 0 {
			recommended := c.recommendedForge(ctx, game, base, bmcl)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for i := range builds {
				builds[i].recommended = builds[i].version == recommended
			}
		}
		slices.SortFunc(builds, func(a, b forgeBuild) int { return compareBuild(b.version, a.version) })
		return slices.CompactFunc(builds, func(a, b forgeBuild) bool { return a.version == b.version }), nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, fmt.Errorf("loader versions for %s: %w", game, errors.Join(append(failures, errors.New("exhausted catalog sources"))...))
}

func forgeMetadata(ctx context.Context, client *http.Client, u string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("oversized response from %s", u)
	}
	return b, err
}

func (c forgeCatalog) bmclBuilds(data []byte, game string) ([]forgeBuild, error) {
	var rows []struct {
		Version, MCVersion, Branch, Modified string
		Files                                []struct{ Category, Format string }
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	var builds []forgeBuild
	for _, r := range rows {
		if !validBuildID(r.Version) || r.MCVersion != game || c.neo && neoGame(r.Version) != game {
			continue
		}
		if !c.neo && r.Files != nil && !slices.ContainsFunc(r.Files, func(f struct{ Category, Format string }) bool { return f.Category == "installer" && f.Format == "jar" }) {
			continue
		}
		version := r.Version
		if r.Branch != "" {
			if !validBuildID(r.Branch) {
				continue
			}
			version += "-" + r.Branch
		}
		released, _ := time.Parse(time.RFC3339, r.Modified)
		builds = append(builds, forgeBuild{version: version, released: released, stable: releaseBuild(version)})
	}
	return builds, nil
}

// Promotions are optional metadata: an unavailable recommendation must
// not hide builds that the catalog has already returned successfully.
func (c forgeCatalog) recommendedForge(ctx context.Context, game, base string, bmcl bool) string {
	key := game + "-recommended"
	if bmcl {
		data, err := forgeMetadata(ctx, c.client, base+"/forge/promos", 4<<20)
		var rows []struct {
			Name  string
			Build struct{ Version, Branch string }
		}
		if err == nil && json.Unmarshal(data, &rows) == nil {
			for _, r := range rows {
				if r.Name == key {
					if r.Build.Branch != "" {
						return r.Build.Version + "-" + r.Build.Branch
					}
					return r.Build.Version
				}
			}
			return ""
		}
	}
	const official = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
	for _, u := range c.mirror.Candidates(official) {
		data, err := forgeMetadata(ctx, c.client, u, 1<<20)
		var doc struct{ Promos map[string]string }
		if err == nil && json.Unmarshal(data, &doc) == nil && doc.Promos != nil {
			return doc.Promos[key]
		}
	}
	return ""
}

func (c forgeCatalog) mavenBuilds(data []byte, game string) ([]forgeBuild, error) {
	var doc struct {
		XMLName  xml.Name `xml:"metadata"`
		Versions []string `xml:"versioning>versions>version"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var builds []forgeBuild
	for _, v := range doc.Versions {
		if !validBuildID(v) {
			continue
		}
		if c.neo && game != "1.20.1" {
			if neoGame(v) != game {
				continue
			}
		} else {
			var ok bool
			v, ok = strings.CutPrefix(v, game+"-")
			if !ok || !validBuildID(v) {
				continue
			}
		}
		builds = append(builds, forgeBuild{version: v, stable: releaseBuild(v)})
	}
	return builds, nil
}

func releaseBuild(s string) bool {
	s = strings.ToLower(s)
	for _, q := range []string{"alpha", "beta", "rc", "snapshot", "pre"} {
		if strings.Contains(s, q) {
			return false
		}
	}
	return true
}

// compareBuild orders decimal runs by magnitude without integer overflow.
func compareBuild(a, b string) int {
	av, aq, _ := strings.Cut(a, "-")
	bv, bq, _ := strings.Cut(b, "-")
	if n := compareBuildRuns(av, bv); n != 0 {
		return n
	}
	// Compare a prerelease against the release of the same numeric build.
	// A newer patch can still outrank the previous release.
	if aStable, bStable := releaseBuild(aq), releaseBuild(bq); aStable != bStable {
		if aStable {
			return 1
		}
		return -1
	}
	return compareBuildRuns(aq, bq)
}

func compareBuildRuns(a, b string) int {
	for len(a) > 0 && len(b) > 0 {
		if a[0] >= '0' && a[0] <= '9' && b[0] >= '0' && b[0] <= '9' {
			x, y := digitRun(a), digitRun(b)
			a, b = a[len(x):], b[len(y):]
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if n := cmp.Compare(len(x), len(y)); n != 0 {
				return n
			}
			if n := strings.Compare(x, y); n != 0 {
				return n
			}
			continue
		}
		if n := cmp.Compare(a[0], b[0]); n != 0 {
			return n
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func digitRun(s string) string {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return s[:n]
}
