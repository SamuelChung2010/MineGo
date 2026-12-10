package main

import (
	"bytes"
	"errors"
	"io"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/task"
	"github.com/SamuelChung2010/MineGo/internal/gui/fakecore"
)

func TestOpenCore(t *testing.T) {
	config, cache := t.TempDir(), t.TempDir()
	api, root, closeCore, err := openCore(false,
		func() (string, error) { return config, nil },
		func() (string, error) { return cache, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer closeCore()
	if want := filepath.Join(config, "MineGo", ".minecraft"); root != want {
		t.Errorf("default game directory = %q, want %q", root, want)
	}
	if _, err := api.Settings(); err != nil {
		t.Errorf("Settings: %v", err)
	}

	api, root, closeCore, err = openCore(true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCore()
	if _, ok := api.(*fakecore.FakeCore); !ok || root != "" {
		t.Errorf("MINEGO_FAKE_CORE: got %T and %q, want Fake Core and no default directory", api, root)
	}

	_, _, _, err = openCore(false,
		func() (string, error) { return "", errors.New("no home") },
		func() (string, error) { return cache, nil })
	if err == nil || !strings.Contains(err.Error(), "no home") {
		t.Errorf("err = %v, want the directory error", err)
	}
}

// syncBuffer is a log destination the test reads while the watcher writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// waitFor waits for cond, re-checking at every batch the watcher receives.
func waitFor(t *testing.T, w *watcher, desc string, cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		_, _, changed := w.state()
		if cond() {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", desc)
		}
	}
}

func taskState(api core.API, id task.ID) task.State {
	for _, info := range api.Tasks() {
		if info.ID == id {
			return info.State
		}
	}
	return ""
}

// Closing the window cancels downloads but leaves a running game alone, and
// the process waits for the game to exit.
func TestQuitCancelsTasksAndWaitsForGames(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	defer fc.Close()
	var logs syncBuffer
	w := watch(fc, log.New(&logs, "", 0))

	install := fc.Install("1.12.2")
	launch := fc.Launch("inst-1.21.4")
	fc.Step(launch)
	fc.Step(launch) // the game starts
	waitFor(t, w, "the game to start", func() bool {
		games, _, _ := w.state()
		return games[string(launch)]
	})

	quit := make(chan struct{})
	go func() {
		w.quit(fc, time.Minute)
		close(quit)
	}()
	waitFor(t, w, "the install to be cancelled", func() bool {
		return taskState(fc, install) == task.Cancelled
	})
	select {
	case <-quit:
		t.Fatal("quit returned while the game runs")
	default:
	}
	if st := taskState(fc, launch); st != task.Running {
		t.Errorf("game's task state = %q, want running: quitting must not end games", st)
	}

	fc.Step(launch) // the game exits
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("quit did not return after the game exited")
	}
	for _, want := range []string{"task.cancelled " + string(install), "game.started " + string(launch), "game.exited " + string(launch)} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
}

// stuckAPI is a Core whose tasks ignore Cancel.
type stuckAPI struct {
	core.API
}

func (stuckAPI) Cancel(task.ID) bool { return false }

// A task that does not end when cancelled holds quitting up for the grace
// period only.
func TestQuitGivesUpOnStuckTasks(t *testing.T) {
	fc := fakecore.New(fakecore.Options{ManualStep: true})
	defer fc.Close()
	api := stuckAPI{fc}
	w := watch(api, log.New(&syncBuffer{}, "", 0))
	fc.Install("1.12.2")

	quit := make(chan struct{})
	go func() {
		w.quit(api, 10*time.Millisecond)
		close(quit)
	}()
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("quit waited past the grace period for a stuck task")
	}
}

// liveAPI serves what quitting reads from a real event bus and task manager.
type liveAPI struct {
	core.API
	bus   event.Bus
	tasks task.Manager
}

func (a liveAPI) Subscribe(opts event.SubscribeOptions) event.Subscription {
	return a.bus.Subscribe(opts)
}
func (a liveAPI) Tasks() []task.Info     { return a.tasks.Snapshot() }
func (a liveAPI) Cancel(id task.ID) bool { return a.tasks.Cancel(id) }

// PR #37 review: Core publishes game.started inside the launch task, and the
// watcher receives both up to a batch later. Closing the window in between
// must still wait for the game, though the launch task has ended.
func TestQuitWaitsForGameNotYetDelivered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := event.NewBus(event.BusOptions{})
		tasks := task.NewManager(bus, task.Options{})
		api := liveAPI{bus: bus, tasks: tasks}
		w := watch(api, log.New(io.Discard, "", 0))
		tasks.Start("启动 26.4", func(task.Handle) error {
			bus.Publish(event.Event{Kind: event.GameStarted, TaskID: "g1"})
			return nil
		})
		synctest.Wait() // the launch task has ended; its events wait for the batch

		quit := make(chan struct{})
		go func() {
			w.quit(api, time.Minute)
			close(quit)
		}()
		synctest.Wait()
		time.Sleep(time.Second) // the batch arrives
		select {
		case <-quit:
			t.Error("quit returned while the game was running")
		default:
		}

		bus.Publish(event.Event{Kind: event.GameExited, TaskID: "g1"})
		<-quit
		bus.Close()
		<-w.done
	})
}
