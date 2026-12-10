package main

import (
	"log"
	"maps"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// watcher follows Core's lifecycle events from startup: it logs them and
// knows which games are running, so that quitting can wait for them.
type watcher struct {
	mu    sync.Mutex
	games map[string]bool // game sessions that have not exited
	// ended holds the top-level tasks whose end has arrived. Events arrive
	// in the order Core publishes them, and a launch task publishes
	// game.started before it ends: once its end has arrived, so has its game.
	ended map[task.ID]bool
	// changed is closed, and replaced, whenever a batch arrives.
	changed chan struct{}
	// done is closed once Core stops sending events.
	done chan struct{}
}

// watch subscribes to api's lifecycle events and logs them to logger.
func watch(api core.API, logger *log.Logger) *watcher {
	sub := api.Subscribe(event.SubscribeOptions{
		Interval: 100 * time.Millisecond,
		Filter: func(e event.Event) bool {
			switch e.Kind {
			case event.GameStarted, event.GameExited:
				return true
			case event.TaskStarted, event.TaskFinished, event.TaskFailed, event.TaskCancelled:
				return e.ParentID == ""
			}
			return false
		},
	})
	w := &watcher{
		games:   make(map[string]bool),
		ended:   make(map[task.ID]bool),
		changed: make(chan struct{}),
		done:    make(chan struct{}),
	}
	// Tasks that ended before the subscription send no more events.
	for _, info := range api.Tasks() {
		if info.ParentID == "" && info.State.Done() {
			w.ended[info.ID] = true
		}
	}
	go w.run(sub, logger)
	return w
}

func (w *watcher) run(sub event.Subscription, logger *log.Logger) {
	defer close(w.done)
	for batch := range sub.C() {
		w.mu.Lock()
		for _, e := range batch {
			logEvent(logger, e)
			switch e.Kind {
			case event.GameStarted:
				w.games[e.TaskID] = true
			case event.GameExited:
				delete(w.games, e.TaskID)
			case event.TaskFinished, event.TaskFailed, event.TaskCancelled:
				w.ended[task.ID(e.TaskID)] = true
			}
		}
		close(w.changed)
		w.changed = make(chan struct{})
		w.mu.Unlock()
	}
}

// logEvent writes one lifecycle event. Events carry no secrets: offline
// accounts have no token, and launch commands are not events.
func logEvent(logger *log.Logger, e event.Event) {
	line := string(e.Kind) + " " + e.TaskID
	if e.Name != "" {
		line += " " + e.Name
	}
	if e.Message != "" {
		line += ": " + e.Message
	}
	if e.Err != nil {
		line += " [" + e.Err.Code + "] " + e.Err.Message
	}
	logger.Print(line)
}

// state returns the running games, the top-level tasks whose end has
// arrived, and the channel closed at the next batch.
func (w *watcher) state() (games map[string]bool, ended map[task.ID]bool, changed <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return maps.Clone(w.games), maps.Clone(w.ended), w.changed
}

// running reports whether info is a running top-level task that is not a
// game. (Fake Core reports a game under its launch task, which runs until the
// game exits; Core's games have IDs of their own.)
func running(info task.Info, games map[string]bool) bool {
	return info.ParentID == "" && !info.State.Done() && !games[string(info.ID)]
}

// settled reports whether every top-level task in infos has ended and its
// end has arrived, so that the games the watcher knows are all there are.
func settled(infos []task.Info, games map[string]bool, ended map[task.ID]bool) bool {
	for _, info := range infos {
		if running(info, games) || info.ParentID == "" && info.State.Done() && !ended[info.ID] {
			return false
		}
	}
	return true
}

// quit cancels Core's running top-level tasks, waits up to grace for them to
// end and for their events to arrive, then waits until every game has
// exited. Games are not cancelled: quitting the launcher must not end them.
//
// Core starts a game inside the launch task, and its events arrive up to a
// batch later: a launch task may have ended before game.started arrives.
// Waiting for every ended task's end to arrive makes such a game known.
func (w *watcher) quit(api core.API, grace time.Duration) {
	games, _, _ := w.state()
	for _, info := range api.Tasks() {
		if running(info, games) {
			api.Cancel(info.ID)
		}
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()
tasks:
	for {
		// Read the watcher before the tasks: a task that ends in between
		// is then waited for until its end arrives, which closes changed.
		games, ended, changed := w.state()
		if settled(api.Tasks(), games, ended) {
			break
		}
		select {
		case <-changed:
		case <-timer.C:
			break tasks
		case <-w.done:
			return
		}
	}

	for {
		games, _, changed := w.state()
		if len(games) == 0 {
			return
		}
		select {
		case <-changed:
		case <-w.done:
			return
		}
	}
}
