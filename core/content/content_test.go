package content

import "testing"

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
