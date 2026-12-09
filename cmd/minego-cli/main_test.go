package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
)

// testCLI is a cli writing to buffers, with the user's directories in a
// temporary directory.
type testCLI struct {
	*cli
	out, err bytes.Buffer
	dir      string
}

func newCLI(t *testing.T, newCore func(core.Deps) (core.API, error)) *testCLI {
	t.Helper()
	tc := &testCLI{dir: t.TempDir()}
	tc.cli = &cli{
		stdout:    &tc.out,
		stderr:    &tc.err,
		newCore:   newCore,
		configDir: func() (string, error) { return filepath.Join(tc.dir, "config"), nil },
		cacheDir:  func() (string, error) { return filepath.Join(tc.dir, "cache"), nil },
	}
	return tc
}

// offlineCore is core.New with an HTTP client that refuses every request, so
// tests never reach the network.
func offlineCore(d core.Deps) (core.API, error) {
	d.HTTP = &http.Client{Transport: refuse{}}
	return core.New(d)
}

type refuse struct{}

func (refuse) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("tests have no network: " + r.URL.String())
}

// fakeCore is a Core whose tasks are real tasks (package task) running run,
// for the paths of the CLI that real Core cannot take yet. Methods a test
// does not need are left to the nil API and panic.
type fakeCore struct {
	core.API
	bus      event.Bus
	tasks    task.Manager
	versions *core.VersionList
	javas    []java.Runtime
	err      error // returned by Versions and JavaRuntimes
	settings settings.Settings
	run      task.Func // Install's and Launch's task
	deps     core.Deps // what newCore got
}

func newFakeCore() *fakeCore {
	bus := event.NewBus(event.BusOptions{})
	return &fakeCore{bus: bus, tasks: task.NewManager(bus, task.Options{})}
}

func (f *fakeCore) newCore(d core.Deps) (core.API, error) {
	f.deps = d
	return f, nil
}

func (f *fakeCore) Subscribe(opts event.SubscribeOptions) event.Subscription {
	return f.bus.Subscribe(opts)
}
func (f *fakeCore) Cancel(id task.ID) bool { return f.tasks.Cancel(id) }
func (f *fakeCore) Versions(context.Context) (*core.VersionList, error) {
	return f.versions, f.err
}
func (f *fakeCore) JavaRuntimes(context.Context) ([]java.Runtime, error) { return f.javas, f.err }
func (f *fakeCore) Settings() (settings.Settings, error)                 { return f.settings, nil }
func (f *fakeCore) SaveSettings(s settings.Settings) error {
	f.settings = s
	return nil
}
func (f *fakeCore) Install(id string) task.ID { return f.tasks.Start("安装 Minecraft "+id, f.run) }
func (f *fakeCore) Launch(id string) task.ID  { return f.tasks.Start("启动 "+id, f.run) }

func TestUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, exitUsage, "Usage: minego-cli"},
		{[]string{"-h"}, exitOK, "Usage: minego-cli"},
		{[]string{"frobnicate"}, exitUsage, `unknown command "frobnicate"`},
		{[]string{"install"}, exitUsage, "install takes one argument: the version"},
		{[]string{"launch", "a", "b"}, exitUsage, "launch takes one argument: the instance"},
		{[]string{"versions", "extra"}, exitUsage, "versions takes no arguments"},
		{[]string{"--name", "Steve", "versions"}, exitUsage, "--name is for launch"},
		{[]string{"java", "--bogus"}, exitUsage, "flag provided but not defined: -bogus"},
	} {
		c := newCLI(t, func(core.Deps) (core.API, error) {
			t.Errorf("%q: Core built for a usage error", tc.args)
			return nil, errors.New("unexpected")
		})
		if code := c.run(t.Context(), tc.args); code != tc.code || !strings.Contains(c.err.String(), tc.want) {
			t.Errorf("%q: status %d, stderr:\n%s\nwant status %d and %q", tc.args, code, c.err.String(), tc.code, tc.want)
		}
	}
}

// Until a module is wired into core.New, the commands that need it fail with
// status 1 and Core's message, which names the task they wait for. The list
// is kept by hand, like Core's TestUnwiredMethodsReturnNotImplemented: a
// module task that wires its module removes its commands here
// (docs/TESTING.md §7), and Core's end-to-end test covers them from then on.
func TestUnwiredCommandsFail(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string // in stderr
	}{
		{[]string{"java"}, []string{"minego-cli: core: JavaRuntimes is not implemented yet", "task #5"}},
		{[]string{"install", "1.20.1"}, []string{
			"[t1] failed: 安装 Minecraft 1.20.1: core: Install is not implemented yet", "task #7", "(core.not-implemented)",
		}},
		{[]string{"launch", "e2e"}, []string{
			"[t1] failed: 启动 e2e: core: Launch is not implemented yet", "tasks #6 and #9", "(core.not-implemented)",
		}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			c := newCLI(t, offlineCore)
			code := c.run(t.Context(), tc.args)
			for _, want := range tc.want {
				if !strings.Contains(c.err.String(), want) {
					t.Errorf("stderr lacks %q:\n%s", want, c.err.String())
				}
			}
			if code != exitFailed || c.out.Len() > 0 {
				t.Errorf("status %d, stdout %q; want status 1 and nothing on stdout", code, c.out.String())
			}
		})
	}
}

func TestPaths(t *testing.T) {
	f := newFakeCore()
	f.versions = &core.VersionList{}
	c := newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"versions"}); code != exitOK {
		t.Fatalf("status %d, stderr:\n%s", code, c.err.String())
	}
	want := core.Paths{Data: filepath.Join(c.dir, "config", "MineGo"), Cache: filepath.Join(c.dir, "cache", "MineGo")}
	if f.deps.Paths != want || f.deps.Platform != platform.Current() || f.deps.Proxy == nil {
		t.Errorf("Core got %+v, want paths %+v, this platform and the system proxy", f.deps, want)
	}

	c = newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"--data", "d", "versions", "--cache", "c"}); code != exitOK {
		t.Fatalf("status %d, stderr:\n%s", code, c.err.String())
	}
	data, _ := filepath.Abs("d")
	cache, _ := filepath.Abs("c")
	if want := (core.Paths{Data: data, Cache: cache}); f.deps.Paths != want {
		t.Errorf("relative flags gave %+v, want %+v", f.deps.Paths, want)
	}
}

func TestVersionsAndJava(t *testing.T) {
	f := newFakeCore()
	f.versions = &core.VersionList{
		LatestRelease:  "1.21.4",
		LatestSnapshot: "25w02a",
		Available: []meta.ManifestVersion{
			{ID: "25w02a", Type: "snapshot", ReleaseTime: "2025-01-08T12:00:00+00:00"},
			{ID: "1.21.4", Type: "release", ReleaseTime: "2024-12-03T10:12:57+00:00"},
		},
		Installed: []meta.InstalledVersion{
			{ID: "1.20.1", Type: "release", Complete: true},
			{ID: "fabric-loader-0.16.10-1.20.1", Type: "release", InheritsFrom: "1.20.1"},
		},
	}
	f.javas = []java.Runtime{{Java: "/opt/jdk-21/bin/java", Version: "21.0.8", Arch: platform.X86_64, Vendor: "Eclipse Adoptium", Source: "discovered"}}

	c := newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"versions"}); code != exitOK {
		t.Fatalf("versions: status %d, stderr:\n%s", code, c.err.String())
	}
	for _, want := range []string{
		"Latest release:   1.21.4", "Installed (2):", "1.20.1", "inherits 1.20.1, incomplete",
		"Available (2):", "  25w02a  snapshot  2025-01-08\n", "  1.21.4  release   2024-12-03\n",
	} {
		if !strings.Contains(c.out.String(), want) {
			t.Errorf("versions output lacks %q:\n%s", want, c.out.String())
		}
	}

	c = newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"java"}); code != exitOK {
		t.Fatalf("java: status %d, stderr:\n%s", code, c.err.String())
	}
	if want := "21.0.8   x86_64  Eclipse Adoptium  discovered  /opt/jdk-21/bin/java"; !strings.Contains(c.out.String(), want) {
		t.Errorf("java output lacks %q:\n%s", want, c.out.String())
	}

	f.err = errors.New("manifest: HTTP 503")
	c = newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"versions"}); code != exitFailed || !strings.Contains(c.err.String(), "minego-cli: manifest: HTTP 503") {
		t.Errorf("failing versions: status %d, stderr:\n%s", code, c.err.String())
	}
}

func TestInstallShowsProgressAndLogs(t *testing.T) {
	f := newFakeCore()
	f.run = func(h task.Handle) error {
		h.SetStage("libraries")
		h.SetTotal(2, 3<<20)
		h.Log(event.Warn, "installer", "mirror is slow")
		h.Add(2, 3<<20)
		return nil
	}
	c := newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"install", "1.21.4"}); code != exitOK {
		t.Fatalf("status %d, stderr:\n%s", code, c.err.String())
	}
	for _, want := range []string{
		"[t1] 安装 Minecraft 1.21.4\n", "[t1] libraries", "[t1] warn installer: mirror is slow\n", "[t1] done: 安装 Minecraft 1.21.4\n",
	} {
		if !strings.Contains(c.err.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, c.err.String())
		}
	}
}

type checksumError struct{}

func (checksumError) Error() string     { return "client.jar: SHA-1 mismatch" }
func (checksumError) ErrorCode() string { return "download.checksum" }

func TestInstallFailure(t *testing.T) {
	f := newFakeCore()
	f.run = func(task.Handle) error { return checksumError{} }
	c := newCLI(t, f.newCore)
	code := c.run(t.Context(), []string{"install", "1.21.4"})
	want := "[t1] failed: 安装 Minecraft 1.21.4: client.jar: SHA-1 mismatch (download.checksum)\n"
	if code != exitFailed || !strings.Contains(c.err.String(), want) {
		t.Errorf("status %d, stderr:\n%s\nwant status 1 and %q", code, c.err.String(), want)
	}
	if strings.Contains(c.err.String(), "minego-cli:") {
		t.Errorf("the failure is reported twice:\n%s", c.err.String())
	}
}

func TestInterruptCancelsTheTask(t *testing.T) {
	f := newFakeCore()
	started := make(chan struct{})
	f.run = func(h task.Handle) error {
		close(started)
		<-h.Context().Done()
		return h.Context().Err()
	}
	ctx, interrupt := context.WithCancel(t.Context())
	go func() {
		<-started
		interrupt()
	}()
	c := newCLI(t, f.newCore)
	code := c.run(ctx, []string{"install", "1.21.4"})
	for _, want := range []string{"Interrupted: cancelling.", "[t1] cancelled: 安装 Minecraft 1.21.4"} {
		if code != exitFailed || !strings.Contains(c.err.String(), want) {
			t.Errorf("status %d, stderr lacks %q:\n%s", code, want, c.err.String())
		}
	}
}

// launch saves --root (made absolute) and --name, and shows the game's
// output until the game exits, also after the launch task has ended.
func TestLaunchSavesChoicesAndWaitsForTheGame(t *testing.T) {
	f := newFakeCore()
	f.run = func(h task.Handle) error {
		f.bus.Publish(event.Event{Kind: event.GameStarted, TaskID: "g1"})
		f.bus.Publish(event.Event{Kind: event.GameLog, TaskID: "g1", Log: &event.LogLine{Source: "game", Text: "Setting user: " + f.settings.OfflineName}})
		go func() {
			<-h.Context().Done() // the launch task has ended
			f.bus.Publish(event.Event{Kind: event.GameLog, TaskID: "g1", Log: &event.LogLine{Source: "game", Text: "Stopping!"}})
			f.bus.Publish(event.Event{Kind: event.GameExited, TaskID: "g1", Message: "exit status 0"})
		}()
		return nil
	}
	c := newCLI(t, f.newCore)
	if code := c.run(t.Context(), []string{"launch", "e2e", "--root", "game", "--name", "Steve"}); code != exitOK {
		t.Fatalf("status %d, stderr:\n%s", code, c.err.String())
	}
	root, _ := filepath.Abs("game")
	if f.settings.GameRoot != root || f.settings.OfflineName != "Steve" {
		t.Errorf("saved root %q and name %q, want %q and Steve", f.settings.GameRoot, f.settings.OfflineName, root)
	}
	for _, want := range []string{"[t1] done: 启动 e2e\n", "[game g1] started\n", "Setting user: Steve\n", "Stopping!\n", "[game g1] exited: exit status 0\n"} {
		if !strings.Contains(c.err.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, c.err.String())
		}
	}
}

// launch fails when a game does not exit cleanly, though the launch task
// succeeded: a status other than "exit status 0" is enough, and so is Err.
func TestLaunchFailsWhenTheGameFails(t *testing.T) {
	crashed := &event.ErrorInfo{Code: "game.crashed", Message: "the game crashed"}
	for _, tc := range []struct {
		exit event.Event
		want string
	}{
		{event.Event{Message: "exit status 1"}, "[game g1] exited: exit status 1\n"},
		{event.Event{Message: "signal: killed"}, "[game g1] exited: signal: killed\n"},
		{event.Event{Message: "exit status 1", Err: crashed}, "[game g1] exited: exit status 1: the game crashed (game.crashed)\n"},
		{event.Event{Message: "exit status 0", Err: crashed}, "[game g1] exited: exit status 0: the game crashed (game.crashed)\n"},
		{event.Event{}, "[game g1] exited: \n"},
	} {
		f := newFakeCore()
		f.run = func(task.Handle) error {
			f.bus.Publish(event.Event{Kind: event.GameStarted, TaskID: "g1"})
			exit := tc.exit
			exit.Kind, exit.TaskID = event.GameExited, "g1"
			f.bus.Publish(exit)
			return nil
		}
		c := newCLI(t, f.newCore)
		code := c.run(t.Context(), []string{"launch", "e2e"})
		if code != exitFailed || !strings.Contains(c.err.String(), tc.want) || !strings.Contains(c.err.String(), "[t1] done: 启动 e2e") {
			t.Errorf("exit %+v: status %d, stderr:\n%s\nwant status 1 after the task's success, and %q", tc.exit, code, c.err.String(), tc.want)
		}
	}
}

// The exit code is "exit status N" (os.ProcessState.String()) or "exit N"
// (the GUI's fake Core) in Message; only code 0 without Err is clean.
func TestExitedCleanly(t *testing.T) {
	crashed := &event.ErrorInfo{Code: "game.crashed", Message: "the game crashed"}
	for _, tc := range []struct {
		exit event.Event
		want bool
	}{
		{event.Event{Message: "exit status 0"}, true},
		{event.Event{Message: "正常退出 (exit 0)"}, true},
		{event.Event{Message: "exit status 1"}, false},
		{event.Event{Message: "exit status 10"}, false},
		{event.Event{Message: "exit status -1"}, false},
		{event.Event{Message: "异常退出 (exit 1)"}, false},
		{event.Event{Message: "signal: killed"}, false},
		{event.Event{Message: "正常退出"}, false}, // no exit code
		{event.Event{}, false},
		{event.Event{Message: "exit status 0", Err: crashed}, false},
	} {
		if got := exitedCleanly(tc.exit); got != tc.want {
			t.Errorf("exitedCleanly(Message %q, Err %v) = %v, want %v", tc.exit.Message, tc.exit.Err, got, tc.want)
		}
	}
}

// The desktop app runs on the GUI's fake Core (internal/gui/fakecore) until
// task #11 wires real Core. Its launch reports a clean exit as
// "正常退出 (exit 0)", which launch counts as a success, as the GUI does.
func TestLaunchWithTheGUIFakeCore(t *testing.T) {
	f := fakecore.New(fakecore.Options{StepInterval: time.Millisecond})
	t.Cleanup(f.Close)
	c := newCLI(t, func(core.Deps) (core.API, error) { return f, nil })
	code := c.run(t.Context(), []string{"launch", "inst-1.21.4"})
	for _, want := range []string{"Setting user: Steve\n", "exited: 正常退出 (exit 0)\n", "done: 启动 "} {
		if code != exitOK || !strings.Contains(c.err.String(), want) {
			t.Errorf("status %d, stderr lacks %q:\n%s", code, want, c.err.String())
		}
	}
}

func TestRootAndNameSaveToRealCoreSettings(t *testing.T) {
	c := newCLI(t, offlineCore)
	root := filepath.Join(t.TempDir(), ".minecraft")

	// launch itself is still unwired, so exit status is 1, but --root and --name
	// are persisted in settings before Launch runs.
	code := c.run(t.Context(), []string{"launch", "e2e", "--root", root, "--name", "Steve"})
	if code != exitFailed {
		t.Fatalf("status %d, stderr:\n%s", code, c.err.String())
	}
	if !strings.Contains(c.err.String(), "Launch is not implemented yet") {
		t.Fatalf("stderr = %q, want Launch not implemented error after saving settings", c.err.String())
	}

	dataDir := filepath.Join(c.dir, "config", "MineGo")
	cacheDir := filepath.Join(c.dir, "cache", "MineGo")
	api, err := offlineCore(core.Deps{
		Platform: platform.Current(),
		Paths:    core.Paths{Data: dataDir, Cache: cacheDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := api.Settings()
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if got.GameRoot != root || got.OfflineName != "Steve" {
		t.Errorf("saved settings: GameRoot=%q OfflineName=%q, want %q and Steve", got.GameRoot, got.OfflineName, root)
	}
}
