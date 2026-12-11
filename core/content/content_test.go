package content

import (
	"slices"
	"testing"
)

// Callers may change what they get back.
func TestListsAreCopies(t *testing.T) {
	types := ProjectTypes()
	types[0] = Shader
	if ProjectTypes()[0] != Mod {
		t.Fatal("ProjectTypes returned a shared slice")
	}
	sources := Sources()
	sources[0] = CurseForge
	if Sources()[0] != Modrinth {
		t.Fatal("Sources returned a shared slice")
	}
}

func TestNames(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{AllSources.Name(), "全部"},
		{Modrinth.Name(), "Modrinth"},
		{CurseForge.Name(), "CurseForge"},
		{Source("github").Name(), "github"},
		{Mod.Name(), "Mod"},
		{Modpack.Name(), "整合包"},
		{Datapack.Name(), "数据包"},
		{ResourcePack.Name(), "资源包"},
		{Shader.Name(), "光影包"},
		{ProjectType("world").Name(), "world"},
	} {
		if tc.got != tc.want {
			t.Errorf("name %q, want %q", tc.got, tc.want)
		}
	}
}

func TestDedupKeys(t *testing.T) {
	shares := func(a, b Project) bool {
		for _, k := range DedupKeys(a) {
			if slices.Contains(DedupKeys(b), k) {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		a, b Project
		same bool
	}{
		// The same title, folded.
		{Project{Title: "Farmer's Delight", Slug: "farmers-delight"}, Project{Title: "farmers DELIGHT", Slug: "farmersdelight-cf"}, true},
		// Titles differ, slugs agree.
		{Project{Title: "Just Enough Items", Slug: "jei"}, Project{Title: "Just Enough Items (JEI)", Slug: "jei"}, true},
		{Project{Title: "钠", Slug: "sodium"}, Project{Title: "钠"}, true},
		// A title never matches a slug, and an empty fold matches nothing.
		{Project{Title: "Sodium", Slug: "x"}, Project{Title: "y", Slug: "sodium"}, false},
		{Project{Title: "!!!", Slug: ""}, Project{Title: "???", Slug: "-"}, false},
		{Project{Title: "Create", Slug: "create"}, Project{Title: "Create Deco", Slug: "create-deco"}, false},
	} {
		if got := shares(c.a, c.b); got != c.same || shares(c.b, c.a) != c.same {
			t.Errorf("DedupKeys(%q/%q) vs (%q/%q): same %v, want %v", c.a.Title, c.a.Slug, c.b.Title, c.b.Slug, got, c.same)
		}
	}
	if keys := DedupKeys(Project{Title: "!!!"}); keys != nil {
		t.Errorf("DedupKeys of a project with no letters = %q, want none", keys)
	}
}
