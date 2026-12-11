package content

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCategoryTablesWellFormed(t *testing.T) {
	for _, typ := range ProjectTypes() {
		defs := categoryTables[typ]
		if len(defs) == 0 {
			t.Errorf("%s: no categories", typ)
		}
		index := map[string]int{}
		for i, d := range defs {
			if d.id == "" || d.name == "" {
				t.Errorf("%s: category %d has no ID or name", typ, i)
			}
			if _, dup := index[d.id]; dup {
				t.Errorf("%s: duplicate category %q", typ, d.id)
			}
			index[d.id] = i
			if d.parent == "" {
				continue
			}
			// Two levels, each child right after its parent and its siblings.
			p, ok := index[d.parent]
			if !ok || defs[p].parent != "" {
				t.Errorf("%s/%s: parent %q is not a top-level category before it", typ, d.id, d.parent)
				continue
			}
			for _, between := range defs[p+1 : i] {
				if between.parent != d.parent {
					t.Errorf("%s/%s: not grouped under %q (%q in between)", typ, d.id, d.parent, between.id)
				}
			}
		}
		for _, d := range defs {
			mr, cf, err := categoryFilter(typ, d.id)
			if err != nil || (len(mr) == 0 && len(cf) == 0) {
				t.Errorf("%s/%s cannot be searched on any source (%v)", typ, d.id, err)
			}
		}
		if got := Categories(typ); len(got) != len(defs) || got[0].ID != defs[0].id {
			t.Errorf("Categories(%s) = %d entries, want %d", typ, len(got), len(defs))
		}
	}
}

// Every category the sources list (as of 2026-12-11, see testdata) maps to a
// unified one, so no project loses all its categories.
func TestCategoryMappingCoversSources(t *testing.T) {
	var mrTags []struct {
		Name        string `json:"name"`
		ProjectType string `json:"project_type"`
	}
	if err := json.Unmarshal(readTestdata(t, "modrinth-categories.json"), &mrTags); err != nil {
		t.Fatal(err)
	}
	for _, tag := range mrTags {
		types := []ProjectType{ProjectType(tag.ProjectType)}
		if tag.ProjectType == "mod" {
			types = append(types, Datapack) // Modrinth's data packs use mod categories
		}
		for _, typ := range types {
			if len(modrinthCategoryIDs(typ, []string{tag.Name})) == 0 {
				t.Errorf("Modrinth %s category %q maps to nothing", typ, tag.Name)
			}
		}
	}

	var cf struct {
		Data []struct {
			ID      int    `json:"id"`
			Name    string `json:"name"`
			ClassID int    `json:"classId"`
			IsClass bool   `json:"isClass"`
		} `json:"data"`
	}
	if err := json.Unmarshal(readTestdata(t, "curseforge-categories.json"), &cf); err != nil {
		t.Fatal(err)
	}
	typeOf := map[int]ProjectType{}
	for _, typ := range ProjectTypes() {
		class, _ := curseForgeClass(typ)
		typeOf[class] = typ
	}
	for _, c := range cf.Data {
		typ, ok := typeOf[c.ClassID]
		if c.IsClass || !ok {
			continue
		}
		if len(curseForgeCategoryIDs(typ, []int{c.ID})) == 0 {
			t.Errorf("CurseForge %s category %d %q maps to nothing", typ, c.ID, c.Name)
		}
	}
}

func TestCategoryFilter(t *testing.T) {
	tests := []struct {
		typ ProjectType
		id  string
		mr  []string
		cf  []int
	}{
		{Mod, "", nil, nil},
		{Mod, "worldgen", []string{"worldgen"}, []int{406, 407, 410, 409, 408}},
		{Mod, "biomes", nil, []int{407}},
		{Mod, "technology", []string{"technology"}, []int{412, 418, 415, 4843, 417, 4558, 413, 416}},
		{Mod, "server", []string{"management", "economy", "minigame", "social"}, []int{435}},
		{Mod, "game-mechanics", []string{"game-mechanics"}, nil},
		{Mod, "information", nil, []int{423}},
		{Datapack, "technology", []string{"technology"}, []int{6951}},
		{ResourcePack, "resolution", []string{"8x-", "16x", "32x", "48x", "64x", "128x", "256x", "512x+"}, []int{393, 394, 395, 396, 397, 398}},
		{Shader, "realistic", []string{"realistic"}, []int{6553}},
		{Modpack, "challenging", []string{"challenging"}, []int{4479, 9243}},
	}
	for _, tt := range tests {
		mr, cf, err := categoryFilter(tt.typ, tt.id)
		if err != nil || !slices.Equal(mr, tt.mr) || !slices.Equal(cf, tt.cf) {
			t.Errorf("categoryFilter(%s, %q) = %q, %d, %v; want %q, %d", tt.typ, tt.id, mr, cf, err, tt.mr, tt.cf)
		}
	}
	if _, _, err := categoryFilter(Mod, "no-such"); err == nil {
		t.Error("unknown category: no error")
	}
}

func TestSourceCategoriesMapped(t *testing.T) {
	if got := modrinthCategoryIDs(Mod, []string{"fabric", "optimization", "management", "nope"}); !slices.Equal(got, []string{"optimization", "server"}) {
		t.Errorf("modrinthCategoryIDs = %q", got)
	}
	if got := curseForgeCategoryIDs(Mod, []int{421, 423, 407, 6}); !slices.Equal(got, []string{"biomes", "information", "library"}) {
		t.Errorf("curseForgeCategoryIDs = %q", got)
	}
}

func TestCompareGameVersions(t *testing.T) {
	ordered := []string{"1.16.5", "1.20", "1.20.1", "1.21-pre1", "1.21", "1.21.1", "1.21.9", "1.21.10", "26.2-rc-1", "26.2-rc-2", "26.2", "26.10"}
	for i := range ordered {
		for j := range ordered {
			want := strings.Compare(string(rune('a'+i)), string(rune('a'+j)))
			if got := compareGameVersions(ordered[i], ordered[j]); got != want {
				t.Errorf("compareGameVersions(%q, %q) = %d, want %d", ordered[i], ordered[j], got, want)
			}
		}
	}
	if got := newestFirst([]string{"1.21.10", "26.1", "1.21.2", "26.1-rc-1"}); !slices.Equal(got, []string{"26.1", "26.1-rc-1", "1.21.10", "1.21.2"}) {
		t.Errorf("newestFirst = %q", got)
	}
}
