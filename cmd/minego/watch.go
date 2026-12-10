package main

import (
	"log"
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
	w := &watcher{games: make(map[string]bool), changed: make(chan struct{}), done: make(chan struct{})}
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

// state returns the running games and the channel closed at the next batch.
func (w *watcher) state() (map[string]bool, <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	games := make(map[string]bool, len(w.games))
	for id := range w.games {
		games[id] = true
	}
	return games, w.changed
}

// quit cancels Core's running top-level tasks, waits up to grace for them to
// end, then waits until every game has exited. Games are not cancelled:
// quitting the launcher must not end them.
func (w *watcher) quit(api core.API, grace time.Duration) {
	// running lists the running top-level tasks that are not games. (Fake
	// Core reports a game under its launch task, which runs until the game
	// exits; Core's games have IDs of their own.)
	running := func(games map[string]bool) []task.ID {
		var ids []task.ID
		for _, info := range api.Tasks() {
			if info.ParentID == "" && !info.State.Done() && !games[string(info.ID)] {
				ids = append(ids, info.ID)
			}
		}
		return ids
	}
	games, _ := w.state()
	for _, id := range running(games) {
		api.Cancel(id)
	}

	timer := time.NewTimer(grace)
	defer timer.Stop()
tasks:
	for {
		games, changed := w.state()
		if len(running(games)) == 0 {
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
		games, changed := w.state()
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
