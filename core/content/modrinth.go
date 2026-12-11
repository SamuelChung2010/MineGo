package content

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SamuelChung2010/MineGo/core/modloader"
)

// Modrinth API roots (API v2). MCIM mirrors the API at /modrinth; the
// official API is the fallback when the mirror fails or has not cached an
// item yet (Issue #51, ADR of #49).
const (
	ModrinthMCIMAPI     = "https://mod.mcimirror.top/modrinth/v2"
	ModrinthOfficialAPI = "https://api.modrinth.com/v2"
)

// modrinthMaxLimit is Modrinth's largest search page.
const modrinthMaxLimit = 100

// modrinthClient talks to Modrinth's API v2 (through MCIM first).
type modrinthClient struct {
	http  *http.Client
	bases []string
}

type mrSearchResponse struct {
	Hits      []mrHit `json:"hits"`
	TotalHits int     `json:"total_hits"`
}

type mrHit struct {
	ProjectID    string    `json:"project_id"`
	ProjectType  string    `json:"project_type"`
	Slug         string    `json:"slug"`
	Author       string    `json:"author"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	Categories   []string  `json:"categories"`
	Versions     []string  `json:"versions"`
	Downloads    int64     `json:"downloads"`
	IconURL      string    `json:"icon_url"`
	DateModified time.Time `json:"date_modified"`
	DateCreated  time.Time `json:"date_created"`
}

type mrProject struct {
	ID          string   `json:"id"`
	Slug        string   `json:"slug"`
	ProjectType string   `json:"project_type"`
	Title       string   `json:"title"`
	Loaders     []string `json:"loaders"`
}

type mrVersion struct {
	ID            string         `json:"id"`
	ProjectID     string         `json:"project_id"`
	Name          string         `json:"name"`
	VersionNumber string         `json:"version_number"`
	GameVersions  []string       `json:"game_versions"`
	VersionType   string         `json:"version_type"`
	Loaders       []string       `json:"loaders"`
	DatePublished time.Time      `json:"date_published"`
	Files         []mrFile       `json:"files"`
	Dependencies  []mrDependency `json:"dependencies"`
}

type mrFile struct {
	Hashes struct {
		SHA1   string `json:"sha1"`
		SHA512 string `json:"sha512"`
	} `json:"hashes"`
	URL      string `json:"url"`
	Filename string `json:"filename"`
	Primary  bool   `json:"primary"`
	Size     int64  `json:"size"`
}

type mrDependency struct {
	VersionID      string `json:"version_id"`
	ProjectID      string `json:"project_id"`
	DependencyType string `json:"dependency_type"`
}

// search runs one Modrinth search. categories are Modrinth category slugs,
// any of which may match; nil means no category filter.
func (c *modrinthClient) search(ctx context.Context, q Query, categories []string) (*SearchResult, error) {
	facets := [][]string{{"project_type:" + string(q.Type)}}
	if q.GameVersion != "" {
		facets = append(facets, []string{"versions:" + q.GameVersion})
	}
	if q.Loader != modloader.Vanilla && loaderApplies(q.Type) {
		facets = append(facets, []string{"categories:" + string(q.Loader)})
	}
	if len(categories) > 0 {
		any := make([]string, len(categories))
		for i, c := range categories {
			any[i] = "categories:" + c
		}
		facets = append(facets, any)
	}
	f, err := json.Marshal(facets)
	if err != nil {
		return nil, fmt.Errorf("content: modrinth facets: %w", err)
	}
	v := url.Values{}
	if q.Text != "" {
		v.Set("query", q.Text)
	}
	v.Set("facets", string(f))
	v.Set("index", modrinthIndex(q.Sort))
	v.Set("offset", strconv.Itoa(q.Offset))
	v.Set("limit", strconv.Itoa(min(q.Limit, modrinthMaxLimit)))

	resp, err := getFirst[mrSearchResponse](ctx, c.http, c.bases, "/search?"+v.Encode())
	if err != nil {
		return nil, err
	}
	res := &SearchResult{Total: resp.TotalHits, HasMore: q.Offset+len(resp.Hits) < resp.TotalHits, Projects: make([]Project, 0, len(resp.Hits))}
	for _, h := range resp.Hits {
		res.Projects = append(res.Projects, h.project(q.Type))
	}
	return res, nil
}

func modrinthIndex(s Sort) string {
	switch s {
	case SortDownloads:
		return "downloads"
	case SortUpdated:
		return "updated"
	case SortNewest:
		return "newest"
	}
	return "relevance"
}

func (h mrHit) project(t ProjectType) Project {
	pageType := h.ProjectType
	if pageType == "" {
		pageType = string(t)
	}
	p := Project{
		Source:       Modrinth,
		ID:           h.ProjectID,
		Slug:         h.Slug,
		Type:         t,
		Title:        h.Title,
		Summary:      h.Description,
		Author:       h.Author,
		IconURL:      h.IconURL,
		PageURL:      "https://modrinth.com/" + url.PathEscape(pageType) + "/" + url.PathEscape(h.Slug),
		Categories:   modrinthCategoryIDs(t, h.Categories),
		GameVersions: newestFirst(h.Versions),
		Downloads:    h.Downloads,
		Updated:      h.DateModified,
		Created:      h.DateCreated,
	}
	if loaderApplies(t) {
		p.Loaders = loaderKinds(h.Categories)
	}
	return p
}

// project returns a project's identity and type.
func (c *modrinthClient) project(ctx context.Context, id string) (mrProject, error) {
	return getFirst[mrProject](ctx, c.http, c.bases, "/project/"+url.PathEscape(id))
}

// files lists a project's files, newest first, for gameVersion and loader
// ("" = any).
func (c *modrinthClient) files(ctx context.Context, t ProjectType, projectID, gameVersion string, loader modloader.Kind) ([]File, error) {
	v := url.Values{}
	switch {
	case t == Datapack:
		// Data pack projects often publish mod jars too; keep the data packs.
		v.Set("loaders", `["datapack"]`)
	case loader != modloader.Vanilla && loaderApplies(t):
		v.Set("loaders", `["`+string(loader)+`"]`)
	}
	if gameVersion != "" {
		gv, _ := json.Marshal([]string{gameVersion})
		v.Set("game_versions", string(gv))
	}
	v.Set("include_changelog", "false")
	versions, err := getFirst[[]mrVersion](ctx, c.http, c.bases, "/project/"+url.PathEscape(projectID)+"/version?"+v.Encode())
	if err != nil {
		return nil, err
	}
	// Dependencies may name only a version; find their projects in one request.
	var pinned []string
	for _, ver := range versions {
		if len(ver.Files) == 0 {
			continue
		}
		for _, d := range ver.Dependencies {
			if (d.DependencyType == "required" || d.DependencyType == "optional") && d.ProjectID == "" && d.VersionID != "" {
				pinned = append(pinned, d.VersionID)
			}
		}
	}
	projectOf, err := c.versionProjects(ctx, pinned)
	if err != nil {
		return nil, err
	}
	files := make([]File, 0, len(versions))
	for _, ver := range versions {
		if len(ver.Files) == 0 {
			continue
		}
		f, err := ver.file(projectOf)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	slices.SortStableFunc(files, func(a, b File) int { return b.Published.Compare(a.Published) })
	return files, nil
}

// versionProjects maps version IDs to their project IDs with one batch
// request. No IDs, no request.
func (c *modrinthClient) versionProjects(ctx context.Context, versionIDs []string) (map[string]string, error) {
	if len(versionIDs) == 0 {
		return nil, nil
	}
	slices.Sort(versionIDs)
	versionIDs = slices.Compact(versionIDs)
	ids, err := json.Marshal(versionIDs)
	if err != nil {
		return nil, fmt.Errorf("content: modrinth version IDs: %w", err)
	}
	versions, err := getFirst[[]mrVersion](ctx, c.http, c.bases, "/versions?"+url.Values{"ids": {string(ids)}}.Encode())
	if err != nil {
		return nil, fmt.Errorf("content: resolve Modrinth dependencies: %w", err)
	}
	projectOf := make(map[string]string, len(versions))
	for _, v := range versions {
		projectOf[v.ID] = v.ProjectID
	}
	return projectOf, nil
}

// file turns a version into its primary file; projectOf names the projects
// of dependencies given only by version. The caller skips versions without files.
func (v mrVersion) file(projectOf map[string]string) (File, error) {
	pf := v.Files[0]
	for _, f := range v.Files {
		if f.Primary {
			pf = f
			break
		}
	}
	f := File{
		Source:        Modrinth,
		ProjectID:     v.ProjectID,
		ID:            v.ID,
		DisplayName:   v.Name,
		VersionNumber: v.VersionNumber,
		FileName:      pf.Filename,
		URL:           pf.URL,
		Size:          pf.Size,
		SHA1:          strings.ToLower(pf.Hashes.SHA1),
		SHA512:        strings.ToLower(pf.Hashes.SHA512),
		GameVersions:  v.GameVersions,
		Loaders:       loaderKinds(v.Loaders),
		Channel:       Channel(v.VersionType),
		Published:     v.DatePublished,
	}
	for _, d := range v.Dependencies {
		var required bool
		switch d.DependencyType {
		case "required":
			required = true
		case "optional":
		default: // incompatible, embedded
			continue
		}
		project := d.ProjectID
		if project == "" {
			project = projectOf[d.VersionID]
		}
		if project == "" {
			if required {
				return File{}, fmt.Errorf("content: Modrinth file %s: cannot resolve required dependency version %q", v.ID, d.VersionID)
			}
			continue
		}
		if i := slices.IndexFunc(f.Dependencies, func(x Dependency) bool { return x.ProjectID == project }); i >= 0 {
			f.Dependencies[i].Required = f.Dependencies[i].Required || required
			continue
		}
		f.Dependencies = append(f.Dependencies, Dependency{Source: Modrinth, ProjectID: project, Required: required})
	}
	return f, nil
}

// loaderApplies reports whether a project type is filtered by mod loader.
func loaderApplies(t ProjectType) bool { return t == Mod || t == Modpack }

// loaderKinds keeps the mod loaders among Modrinth's loader and category
// tags (which also hold "minecraft", "iris", "datapack", "paper", ...).
func loaderKinds(tags []string) []modloader.Kind {
	var out []modloader.Kind
	for _, t := range tags {
		switch k := modloader.Kind(t); k {
		case modloader.Fabric, modloader.Quilt, modloader.Forge, modloader.NeoForge:
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}
