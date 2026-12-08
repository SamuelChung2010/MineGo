// Package core is MineGo Core's front door: the one API that front ends (the
// MyGo GUI in internal/gui, the headless CLI in cmd/minego-cli, tests) use.
//
// Rules for everything under core/ (docs/ARCHITECTURE.md, ADR 0002):
//
//   - No import of github.com/egoist/mygo or of internal/gui. CI checks it
//     (go run ./tools/devflow archcheck).
//   - No package-level mutable state: dependencies (HTTP client, platform,
//     paths, event bus, clock) are injected through Deps.
//   - Long work runs as tasks (package task) and is observed through events
//     (package event); API methods that start work return a task ID at once.
//   - Front ends never touch files, processes or the network for game work:
//     they call API and render events.
//
// The API below is the first version of the GUI/Core seam. It is a shared
// contract: change it only through a task the coordinator approved, and keep
// every fake that implements it (the GUI's test double) compiling with it.
//
// Owner: shared contract. Implementation (wiring of the services): task
// "core: facade wiring and CLI".
package core

import (
	"context"
	"net/http"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// API is what a front end can ask of Core. Methods are safe for concurrent
// use and never block on long work: Install and Launch start tasks.
type API interface {
	// Subscribe streams Core's events (see package event).
	Subscribe(opts event.SubscribeOptions) event.Subscription
	// Tasks returns the running and recently ended tasks.
	Tasks() []task.Info
	// Cancel cancels a task and its children.
	Cancel(id task.ID) bool

	// Versions lists installable versions (manifest) and installed ones.
	Versions(ctx context.Context) (*VersionList, error)
	// Install starts installing a version (and its Java runtime).
	Install(versionID string) task.ID
	// Launch starts an instance: ensure Java, verify files, start the game.
	Launch(instanceID string) task.ID

	Instances(ctx context.Context) ([]instance.Instance, error)
	SaveInstance(ctx context.Context, in instance.Instance) error

	JavaRuntimes(ctx context.Context) ([]java.Runtime, error)

	Settings() (settings.Settings, error)
	SaveSettings(s settings.Settings) error
}

// VersionList is what the version page shows.
type VersionList struct {
	LatestRelease  string                  `json:"latestRelease"`
	LatestSnapshot string                  `json:"latestSnapshot"`
	Available      []meta.ManifestVersion  `json:"available"`
	Installed      []meta.InstalledVersion `json:"installed"`
}

// Paths are the directories Core works in. All are absolute.
type Paths struct {
	// Data holds MineGo's own files: settings, instances, accounts (without
	// secrets), managed Java runtimes.
	Data string
	// Cache holds re-downloadable data: manifests, the hash cache.
	Cache string
}

// Deps are Core's injected dependencies.
type Deps struct {
	Platform platform.Platform
	Paths    Paths
	// HTTP, when nil, is built from the settings' netx.Config and Proxy.
	HTTP *http.Client
	// Proxy resolves the system proxy (the app passes MyGo's netproxy.Proxy
	// through internal/mygoadapter); nil falls back to the environment.
	Proxy netx.ProxyFunc
}
