// Package task runs Core's long operations (installing, downloading a Java
// runtime, launching) as cancellable tasks that report progress through the
// event bus.
//
// Tasks form a tree: "Install Forge 1.20.1" is a parent whose children are
// "Minecraft 1.20.1 files", "Java 17", "Forge installer" and "Forge
// processors" (evaluation report §10.5). Each task moves through
//
//	pending → running → succeeded | failed | cancelled
//
// and publishes TaskStarted, TaskProgress, TaskLog and exactly one terminal
// event (TaskFinished, TaskFailed or TaskCancelled).
//
// Work functions receive a Handle. Handles are safe for concurrent use: the
// download engine calls Add from many goroutines. Progress counters are
// atomic; the bus, not the Handle, decides how often a front end hears about
// them, so calling Add per file or per 32 KiB chunk is fine.
//
// Cancellation is explicit (Manager.Cancel), flows through Handle.Context,
// and must leave the installation resumable: Core keeps the ".incomplete"
// marker of a version until its install task succeeds (reuse checklist B5).
//
// Owner: shared contract. Changes need the coordinator (AGENTS.md §5).
// Implementation of Manager: task "event bus and task manager".
package task

import (
	"context"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
)

// ID identifies a task. IDs are unique within a process.
type ID string

// State is where a task is in its life.
type State string

// Task states.
const (
	Pending   State = "pending"
	Running   State = "running"
	Succeeded State = "succeeded"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Done reports whether s is terminal.
func (s State) Done() bool { return s == Succeeded || s == Failed || s == Cancelled }

// Info is a snapshot of a task, for a front end that opens a view after the
// task started (events alone would miss the past).
type Info struct {
	ID       ID               `json:"id"`
	ParentID ID               `json:"parentId,omitempty"`
	Name     string           `json:"name"`
	Stage    string           `json:"stage,omitempty"`
	State    State            `json:"state"`
	Progress event.Progress   `json:"progress"`
	Err      *event.ErrorInfo `json:"error,omitempty"`
	Started  time.Time        `json:"started"`
	Ended    time.Time        `json:"ended"`
}

// Func is the work of a task. Returning context.Canceled (or an error
// wrapping it) after cancellation ends the task as Cancelled; any other
// error ends it as Failed.
type Func func(h Handle) error

// Handle is what work functions use to report progress and start subtasks.
type Handle interface {
	ID() ID
	// Context is cancelled when the task (or an ancestor) is cancelled.
	Context() context.Context
	// SetStage names what the task does now ("libraries", "assets", ...).
	SetStage(stage string)
	// SetTotal sets the expected totals; AddTotal grows them when work is
	// discovered late (e.g. an asset index read after the plan).
	SetTotal(items, bytes int64)
	AddTotal(items, bytes int64)
	// Add records finished work: whole items and/or bytes.
	Add(items, bytes int64)
	// Log publishes a line of output. The text must already be redacted of
	// secrets (access tokens): Handle does not inspect it.
	Log(level event.Level, source, text string)
	// Run runs fn as a child task, synchronously, and returns its error.
	// Children run in parallel when the caller calls Run from several
	// goroutines (e.g. an errgroup).
	Run(name string, fn Func) error
}

// Manager starts, tracks and cancels tasks.
type Manager interface {
	// Start runs fn as a new top-level task on its own goroutine and
	// returns at once.
	Start(name string, fn Func) ID
	// Cancel cancels the task and its children. It reports whether the task
	// existed and was not done.
	Cancel(id ID) bool
	// Wait blocks until the task is done or ctx ends, and returns the
	// task's error (nil when it succeeded).
	Wait(ctx context.Context, id ID) error
	// Snapshot returns every task that is running or ended recently,
	// parents before children.
	Snapshot() []Info
}

// Nop returns a Handle that records nothing and runs children inline. It is
// for unit tests of packages that take a Handle (the download engine, the
// installers) without a Manager.
func Nop(ctx context.Context) Handle { return nopHandle{ctx: ctx} }

type nopHandle struct{ ctx context.Context }

func (h nopHandle) ID() ID                        { return "nop" }
func (h nopHandle) Context() context.Context      { return h.ctx }
func (nopHandle) SetStage(string)                 {}
func (nopHandle) SetTotal(int64, int64)           {}
func (nopHandle) AddTotal(int64, int64)           {}
func (nopHandle) Add(int64, int64)                {}
func (nopHandle) Log(event.Level, string, string) {}
func (h nopHandle) Run(_ string, fn Func) error   { return fn(h) }
