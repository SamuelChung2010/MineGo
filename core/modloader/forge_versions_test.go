package modloader

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type forgeMirrorFunc func(string) []string

func (f forgeMirrorFunc) Candidates(u string) []string { return f(u) }

func TestForgeCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, game, mirrorRows string
		neo                    bool
		want                   []string
	}{
		{"forge", "1.20.1", `[{"mcversion":"1.20.1","version":"47.9"},{"mcversion":"1.20.1","version":"47.10-rc1"},{"mcversion":"1.20.1","version":"47.10"}]`, false, []string{"47.10", "47.10-rc1", "47.9"}},
		{"year", "26.1", "[]", true, []string{"26.1.0.10", "26.1.0.2"}},
		{"first patch", "26.1.1", "broken mirror", true, []string{"26.1.1.9"}},
		{"second patch", "26.1.2", `[{"version":"26.1.2.9","mcversion":"26.1.2"},{"version":"26.1.1.9","mcversion":"26.1.2"}]`, true, []string{"26.1.2.9"}},
		{"legacy number", "1.21.1", "[]", true, []string{"21.1.3"}},
		{"first NeoForge Maven artifact", "1.20.1", "[]", true, []string{"47.1.106"}},
		{"forge fallback", "1.12.2", "[]", false, []string{"14.23.5.2864"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := "/forge/minecraft/" + tc.game
			group := "/net/minecraftforge/forge"
			if tc.neo {
				endpoint = "/neoforge/list/" + tc.game
				group = "/net/neoforged/neoforge"
				if tc.game == "1.20.1" {
					group = "/net/neoforged/forge"
				}
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case endpoint:
					fmt.Fprint(w, tc.mirrorRows)
				case "/forge/promos":
					fmt.Fprint(w, `[{"name":"1.20.1-recommended","build":{"version":"47.9"}}]`)
				case "/official/promotions_slim.json":
					fmt.Fprint(w, `{"promos":{"1.12.2-recommended":"14.23.5.2864"}}`)
				case "/official/maven-metadata.xml":
					fmt.Fprint(w, "<metadata><versioning><versions><version>"+strings.Join([]string{"1.20.1-47.1.106", "1.12.2-14.23.5.2864", "21.1.3", "26.1.0.2", "26.1.0.10", "26.1.1.9", "26.1.2.9"}, "</version><version>")+"</version></versions></versioning></metadata>")
				default:
					t.Errorf("unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer s.Close()
			c := forgeCatalog{s.Client(), forgeMirrorFunc(func(u string) []string {
				if strings.HasSuffix(u, "/promotions_slim.json") {
					return []string{s.URL + "/official/promotions_slim.json"}
				}
				if !strings.HasSuffix(u, group+"/maven-metadata.xml") {
					t.Fatalf("unexpected URL %s", u)
				}
				return []string{s.URL + "/maven" + group + "/maven-metadata.xml", s.URL + "/official/maven-metadata.xml"}
			}), tc.neo}
			builds, err := c.versions(t.Context(), tc.game)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, b := range builds {
				if b.recommended != (b.version == "47.9" || b.version == "14.23.5.2864") {
					t.Errorf("recommendation: %+v", b)
				}
				got = append(got, b.version)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("versions %v, want %v", got, tc.want)
			}
		})
	}
}

func TestForgePatchPrereleaseOrder(t *testing.T) {
	versions := []string{"47.10", "47.10.1-rc2", "47.10.1-rc10", "47.10.1"}
	for i := range versions {
		for j := i + 1; j < len(versions); j++ {
			if compareBuild(versions[i], versions[j]) >= 0 || compareBuild(versions[j], versions[i]) <= 0 {
				t.Errorf("%s should precede %s", versions[i], versions[j])
			}
		}
	}
}
