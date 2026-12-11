package netx

import (
	"slices"
	"testing"
)

func TestMCIMCandidates(t *testing.T) {
	tests := []struct {
		name, in string
		want     []string
	}{
		{
			name: "modrinth file",
			in:   "https://cdn.modrinth.com/data/AANobbMI/versions/RncWhTxD/sodium-fabric-0.5.11%2Bmc1.21.jar",
			want: []string{
				"https://cdn.modrinth.com/data/AANobbMI/versions/RncWhTxD/sodium-fabric-0.5.11%2Bmc1.21.jar",
				"https://mod.mcimirror.top/data/AANobbMI/versions/RncWhTxD/sodium-fabric-0.5.11%2Bmc1.21.jar",
			},
		},
		{
			name: "modrinth icon",
			in:   "https://cdn.modrinth.com/data/AANobbMI/icon.png",
			want: []string{"https://cdn.modrinth.com/data/AANobbMI/icon.png", "https://mod.mcimirror.top/data/AANobbMI/icon.png"},
		},
		{
			name: "curseforge edge",
			in:   "https://edge.forgecdn.net/files/9882/487/jei-1.20.1-forge-15.75.0.244.jar",
			want: []string{
				"https://edge.forgecdn.net/files/9882/487/jei-1.20.1-forge-15.75.0.244.jar",
				"https://mod.mcimirror.top/files/9882/487/jei-1.20.1-forge-15.75.0.244.jar",
			},
		},
		{name: "mediafilez is never rewritten", in: "https://mediafilez.forgecdn.net/files/9882/487/a.jar", want: []string{"https://mediafilez.forgecdn.net/files/9882/487/a.jar"}},
		{name: "curseforge icons are not mirrored", in: "https://media.forgecdn.net/avatars/29/69/x.jpeg", want: []string{"https://media.forgecdn.net/avatars/29/69/x.jpeg"}},
		{name: "other host", in: "https://example.com/a.jar", want: []string{"https://example.com/a.jar"}},
		{name: "odd port", in: "https://cdn.modrinth.com:8443/a.jar", want: []string{"https://cdn.modrinth.com:8443/a.jar"}},
		{name: "not http", in: "ftp://cdn.modrinth.com/a.jar", want: []string{"ftp://cdn.modrinth.com/a.jar"}},
		{name: "query kept", in: "https://cdn.modrinth.com/a.jar?x=1", want: []string{"https://cdn.modrinth.com/a.jar?x=1", "https://mod.mcimirror.top/a.jar?x=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MCIM.Candidates(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("Candidates(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNewMCIMBase(t *testing.T) {
	m := NewMCIM("http://127.0.0.1:9000/root/")
	got := m.Candidates("https://cdn.modrinth.com/data/x/y.jar")
	want := []string{"https://cdn.modrinth.com/data/x/y.jar", "http://127.0.0.1:9000/root/data/x/y.jar"}
	if !slices.Equal(got, want) {
		t.Errorf("Candidates = %q, want %q", got, want)
	}
	for _, bad := range []string{"", "not a url", "ftp://mirror.example"} {
		if NewMCIM(bad) != Official {
			t.Errorf("NewMCIM(%q) is not Official", bad)
		}
	}
}
