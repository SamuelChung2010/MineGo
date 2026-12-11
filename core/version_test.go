package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/download"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/launch"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Core names itself with the app's version, the User-Agent registered with
// MCIM (ADR 0009), unless the settings name another User-Agent.
func TestNewSendsLauncherUserAgent(t *testing.T) {
	for _, c := range []struct{ version, setting, want string }{
		{"0.1.0-alpha.1", "", "MineGo/0.1.0-alpha.1"},
		{"", "", "MineGo/0.0.0-dev"},
		{"0.1.0-alpha.1", "Custom/1.0", "Custom/1.0"},
	} {
		agents := make(chan string, 4)
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case agents <- r.UserAgent():
			default:
			}
			io.WriteString(w, "ok")
		}))

		deps := testDeps(t)
		deps.HTTP = nil
		deps.Proxy = nil
		deps.LauncherVersion = c.version
		first, err := New(deps)
		if err != nil {
			t.Fatal(err)
		}
		cfg := settings.Defaults()
		cfg.Network = netx.Config{ProxyMode: netx.ProxyManual, ProxyURL: proxy.URL, UserAgent: c.setting}
		if err := first.SaveSettings(cfg); err != nil {
			t.Fatalf("SaveSettings: %v", err)
		}
		s, err := newService(deps)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(t.TempDir(), "ua.txt")
		file := download.File{Path: dst, URLs: []string{"http://files.minego.invalid/ua.txt"}, Size: 2, Required: true}
		if _, err := s.downloads.Fetch(t.Context(), []download.File{file}, task.Nop(t.Context())); err != nil {
			t.Fatal(err)
		}
		proxy.Close() // waits for the handler
		select {
		case got := <-agents:
			if got != c.want {
				t.Errorf("LauncherVersion %q, settings User-Agent %q: sent %q, want %q", c.version, c.setting, got, c.want)
			}
		default:
			t.Fatal("no request reached the proxy")
		}
	}
}

// optionsRecorder builds commands as the real builder does and keeps the
// options Core asked for.
type optionsRecorder struct {
	launch.Builder
	opts chan launch.Options
}

func (r optionsRecorder) Build(v *meta.ClientJSON, p platform.Platform, opt launch.Options) (*launch.Command, error) {
	select {
	case r.opts <- opt:
	default:
	}
	return r.Builder.Build(v, p, opt)
}

// The game's ${launcher_version} is Deps.LauncherVersion, "0.0.0-dev" when
// the app names none (newE2E does not).
func TestIntegrationLaunchPassesLauncherVersion(t *testing.T) {
	e := newE2E(t)
	e.settings(t)
	rec := optionsRecorder{Builder: e.s.commands, opts: make(chan launch.Options, 1)}
	e.s.commands = rec
	if err := e.s.tasks.Wait(t.Context(), e.s.Launch(e.w.release.ID)); err != nil {
		t.Fatal(err)
	}
	e.rec.waitFor(t, "game exit", func(ev event.Event) bool { return ev.Kind == event.GameExited })
	if opt := <-rec.opts; opt.LauncherName != "MineGo" || opt.LauncherVersion != "0.0.0-dev" {
		t.Errorf("launch options name %q version %q, want MineGo 0.0.0-dev", opt.LauncherName, opt.LauncherVersion)
	}
}
