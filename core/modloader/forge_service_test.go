package modloader_test

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/modloader"
	"github.com/SamuelChung2010/MineGo/core/platform"
)

type forgeCatalogTransport struct{}

func (forgeCatalogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	switch req.URL.Path {
	case "/forge/minecraft/1.20.1":
		body = `[{"mcversion":"1.20.1","version":"47.4.29"}]`
	case "/forge/promos":
		body = `[{"name":"1.20.1-recommended","build":{"version":"47.4.29"}}]`
	case "/neoforge/list/26.1.2":
		body = `[{"mcversion":"26.1.2","version":"26.1.2.130"}]`
	default:
		return nil, fmt.Errorf("unexpected catalog request %s", req.URL.Path)
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestIntegrationForgeCoreRegistration(t *testing.T) {
	api, err := core.New(core.Deps{Paths: core.Paths{Data: t.TempDir(), Cache: t.TempDir()}, Platform: platform.Current(), HTTP: &http.Client{Transport: forgeCatalogTransport{}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []modloader.Version{
		{Loader: modloader.Forge, GameVersion: "1.20.1", Version: "47.4.29", Stable: true, Recommended: true},
		{Loader: modloader.NeoForge, GameVersion: "26.1.2", Version: "26.1.2.130", Stable: true},
	} {
		got, err := api.LoaderVersions(t.Context(), want.Loader, want.GameVersion)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("%s registered catalog = %+v, %v; want %+v", want.Loader, got, err, want)
		}
	}
}
