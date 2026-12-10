package netx

import (
	"slices"
	"testing"
)

func TestBMCLAPICandidates(t *testing.T) {
	tests := []struct {
		name     string
		official string
		want     []string
	}{
		{
			name:     "launchermeta manifest https",
			official: "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json",
			want: []string{
				"https://bmclapi2.bangbang93.com/mc/game/version_manifest_v2.json",
				"https://launchermeta.mojang.com/mc/game/version_manifest_v2.json",
			},
		},
		{
			name:     "launchermeta http",
			official: "http://launchermeta.mojang.com/v1/products/java-runtime/2ec0cc96c44e5a76b9c8b7c39df7210883d12871/all.json",
			want: []string{
				"https://bmclapi2.bangbang93.com/v1/products/java-runtime/2ec0cc96c44e5a76b9c8b7c39df7210883d12871/all.json",
				"http://launchermeta.mojang.com/v1/products/java-runtime/2ec0cc96c44e5a76b9c8b7c39df7210883d12871/all.json",
			},
		},
		{
			name:     "launcher.mojang.com",
			official: "https://launcher.mojang.com/v1/objects/abc123/client.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/v1/objects/abc123/client.jar",
				"https://launcher.mojang.com/v1/objects/abc123/client.jar",
			},
		},
		{
			name:     "piston-meta.mojang.com",
			official: "https://piston-meta.mojang.com/v1/packages/abc123/1.21.4.json",
			want: []string{
				"https://bmclapi2.bangbang93.com/v1/packages/abc123/1.21.4.json",
				"https://piston-meta.mojang.com/v1/packages/abc123/1.21.4.json",
			},
		},
		{
			name:     "piston-data.mojang.com",
			official: "https://piston-data.mojang.com/v1/objects/def456/client.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/v1/objects/def456/client.jar",
				"https://piston-data.mojang.com/v1/objects/def456/client.jar",
			},
		},
		{
			name:     "resources.download.minecraft.net",
			official: "https://resources.download.minecraft.net/ab/abcdef0123456789",
			want: []string{
				"https://bmclapi2.bangbang93.com/assets/ab/abcdef0123456789",
				"https://resources.download.minecraft.net/ab/abcdef0123456789",
			},
		},
		{
			name:     "resources http",
			official: "http://resources.download.minecraft.net/00/001122",
			want: []string{
				"https://bmclapi2.bangbang93.com/assets/00/001122",
				"http://resources.download.minecraft.net/00/001122",
			},
		},
		{
			name:     "libraries.minecraft.net",
			official: "https://libraries.minecraft.net/com/mojang/authlib/6.0.55/authlib-6.0.55.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/com/mojang/authlib/6.0.55/authlib-6.0.55.jar",
				"https://libraries.minecraft.net/com/mojang/authlib/6.0.55/authlib-6.0.55.jar",
			},
		},
		{
			name:     "meta.fabricmc.net",
			official: "https://meta.fabricmc.net/v2/versions/loader/1.21.4",
			want: []string{
				"https://bmclapi2.bangbang93.com/fabric-meta/v2/versions/loader/1.21.4",
				"https://meta.fabricmc.net/v2/versions/loader/1.21.4",
			},
		},
		{
			name:     "maven.fabricmc.net",
			official: "https://maven.fabricmc.net/net/fabricmc/fabric-loader/0.16.10/fabric-loader-0.16.10.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/net/fabricmc/fabric-loader/0.16.10/fabric-loader-0.16.10.jar",
				"https://maven.fabricmc.net/net/fabricmc/fabric-loader/0.16.10/fabric-loader-0.16.10.jar",
			},
		},
		{
			name:     "files.minecraftforge.net/maven",
			official: "https://files.minecraftforge.net/maven/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0.jar",
				"https://files.minecraftforge.net/maven/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0.jar",
			},
		},
		{
			name:     "files.minecraftforge.net/maven exact prefix",
			official: "https://files.minecraftforge.net/maven",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven",
				"https://files.minecraftforge.net/maven",
			},
		},
		{
			name:     "files.minecraftforge.net/maven2 boundary not rewritten",
			official: "https://files.minecraftforge.net/maven2/net/a.jar",
			want:     []string{"https://files.minecraftforge.net/maven2/net/a.jar"},
		},
		{
			name:     "files.minecraftforge.net other path not rewritten",
			official: "https://files.minecraftforge.net/other/a.jar",
			want:     []string{"https://files.minecraftforge.net/other/a.jar"},
		},
		{
			name:     "maven.minecraftforge.net",
			official: "https://maven.minecraftforge.net/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0.jar",
				"https://maven.minecraftforge.net/net/minecraftforge/forge/1.20.1-47.4.0/forge-1.20.1-47.4.0.jar",
			},
		},
		{
			name:     "maven.neoforged.net/releases",
			official: "https://maven.neoforged.net/releases/net/neoforged/neoforge/21.4.0/neoforge-21.4.0.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/net/neoforged/neoforge/21.4.0/neoforge-21.4.0.jar",
				"https://maven.neoforged.net/releases/net/neoforged/neoforge/21.4.0/neoforge-21.4.0.jar",
			},
		},
		{
			name:     "maven.neoforged.net/releases exact prefix",
			official: "https://maven.neoforged.net/releases",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven",
				"https://maven.neoforged.net/releases",
			},
		},
		{
			name:     "maven.neoforged.net/releases2 boundary not rewritten",
			official: "https://maven.neoforged.net/releases2/net/a.jar",
			want:     []string{"https://maven.neoforged.net/releases2/net/a.jar"},
		},
		{
			name:     "meta.quiltmc.org",
			official: "https://meta.quiltmc.org/v3/versions/loader/1.21.4",
			want: []string{
				"https://bmclapi2.bangbang93.com/quilt-meta/v3/versions/loader/1.21.4",
				"https://meta.quiltmc.org/v3/versions/loader/1.21.4",
			},
		},
		{
			name:     "maven.quiltmc.org/repository/release",
			official: "https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-loader/0.28.0/quilt-loader-0.28.0.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/org/quiltmc/quilt-loader/0.28.0/quilt-loader-0.28.0.jar",
				"https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-loader/0.28.0/quilt-loader-0.28.0.jar",
			},
		},
		{
			name:     "maven.quiltmc.org/repository/release exact prefix",
			official: "https://maven.quiltmc.org/repository/release",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven",
				"https://maven.quiltmc.org/repository/release",
			},
		},
		{
			name:     "maven.quiltmc.org/repository/releases boundary not rewritten",
			official: "https://maven.quiltmc.org/repository/releases/org/a.jar",
			want:     []string{"https://maven.quiltmc.org/repository/releases/org/a.jar"},
		},
		{
			name:     "preserves query string fragment and percent encoding",
			official: "https://libraries.minecraft.net/com/example/a%20b.jar?v=2&k=1#frag",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/com/example/a%20b.jar?v=2&k=1#frag",
				"https://libraries.minecraft.net/com/example/a%20b.jar?v=2&k=1#frag",
			},
		},
		{
			name:     "case-insensitive scheme and host with default port",
			official: "HTTPS://LIBRARIES.MINECRAFT.NET:443/com/a.jar",
			want: []string{
				"https://bmclapi2.bangbang93.com/maven/com/a.jar",
				"HTTPS://LIBRARIES.MINECRAFT.NET:443/com/a.jar",
			},
		},
		{
			name:     "custom non-default port not rewritten",
			official: "https://libraries.minecraft.net:8443/com/a.jar",
			want:     []string{"https://libraries.minecraft.net:8443/com/a.jar"},
		},
		{
			name:     "non-http scheme not rewritten",
			official: "ftp://libraries.minecraft.net/com/a.jar",
			want:     []string{"ftp://libraries.minecraft.net/com/a.jar"},
		},
		{
			name:     "unknown host not rewritten",
			official: "https://example.com/some/file.jar",
			want:     []string{"https://example.com/some/file.jar"},
		},
		{
			name:     "already bmclapi URL not duplicated",
			official: "https://bmclapi2.bangbang93.com/mc/game/version_manifest_v2.json",
			want:     []string{"https://bmclapi2.bangbang93.com/mc/game/version_manifest_v2.json"},
		},
		{
			name:     "invalid URL returned as-is",
			official: "://bad url",
			want:     []string{"://bad url"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BMCLAPI.Candidates(tc.official)
			if !slices.Equal(got, tc.want) {
				t.Errorf("BMCLAPI.Candidates(%q) = %q, want %q", tc.official, got, tc.want)
			}
			if len(got) == 0 || got[len(got)-1] != tc.official {
				t.Errorf("official URL must always be last: got %q", got)
			}
		})
	}
}

func TestNewBMCLAPICustomBase(t *testing.T) {
	t.Run("custom base without trailing slash", func(t *testing.T) {
		m := NewBMCLAPI("http://127.0.0.1:8080")
		u := "https://libraries.minecraft.net/a/b.jar?x=1"
		want := []string{"http://127.0.0.1:8080/maven/a/b.jar?x=1", u}
		if got := m.Candidates(u); !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("custom base with trailing slash and path prefix", func(t *testing.T) {
		m := NewBMCLAPI("http://127.0.0.1:8080/mirror/")
		u := "https://resources.download.minecraft.net/ab/abcdef"
		want := []string{"http://127.0.0.1:8080/mirror/assets/ab/abcdef", u}
		if got := m.Candidates(u); !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("self-same base deduplicates", func(t *testing.T) {
		m := NewBMCLAPI("https://launchermeta.mojang.com")
		u := "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"
		want := []string{u}
		if got := m.Candidates(u); !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("invalid or empty base falls back to Official", func(t *testing.T) {
		u := "https://libraries.minecraft.net/a/b.jar"
		for _, base := range []string{"", "   ", "ftp://mirror.invalid", "://bad", "/relative/path"} {
			m := NewBMCLAPI(base)
			if got := m.Candidates(u); !slices.Equal(got, []string{u}) {
				t.Errorf("NewBMCLAPI(%q).Candidates(%q) = %q, want [%q]", base, u, got, u)
			}
		}
	})
}

func TestDefaultUserAgentUnchanged(t *testing.T) {
	const want = "MineGo-Launcher/0.0 (+https://github.com/SamuelChung2010/MineGo)"
	if DefaultUserAgent != want {
		t.Errorf("DefaultUserAgent = %q, want %q", DefaultUserAgent, want)
	}
}
