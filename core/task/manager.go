package task

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
)

// ErrNotFound is returned (wrapped) by Manager.Wait for an ID the manager
// does not know or no longer keeps (see Options.KeepEnded).
var ErrNotFound = errors.New("task not found")

// Options configure a Manager made by NewManager.
type Options struct {
	// Clock stamps Info.Started and Info.Ended and measures BytesPerSec.
	// Nil means event.SystemClock.
	Clock event.Clock
	// KeepEnded is how many ended top-level tasks, with their subtasks,
	// Snapshot and Wait still know. Zero means 32. A top-level task counts
	// as ended once it and all its subtasks have ended, so running tasks
	// are always kept.
	KeepEnded int
}

const (
	defaultKeepEnded = 32
	// rateWindow is the shortest span BytesPerSec is measured over.
	rateWindow = time.Second
	// codeFailed and codePanic are the ErrorInfo codes of failures that
	// carry no code of their own.
	codeFailed = "task.failed"
	codePanic  = "task.panic"
)

// NewManager returns a Manager that publishes the events of its tasks to pub
// (nil means event.Discard). Core makes one per process.
//
// IDs are "t1", "t2", ... for top-level tasks and "t1.1", "t1.2", ... for
// subtasks. A task publishes, all with its TaskID and, for a subtask, its
// ParentID:
//
//   - TaskStarted, with its Name, when it begins to run;
//   - TaskProgress after SetStage, SetTotal, AddTotal and Add, carrying the
//     stage and all counters, so coalescing loses nothing. When many
//     goroutines call Add at once, one of them publishes for all, and
//     successive events of a task never show smaller Items or Bytes while
//     Add gets no negative values (audit T11, T12);
//   - TaskLog for Log;
//   - exactly one terminal event, the last one, with the final progress
//     (BytesPerSec 0) and, for TaskFailed, Err.
//
// Progress belongs to the task that records it: a parent's counters do not
// include its subtasks'. BytesPerSec is measured over at least one second.
//
// A failed task's ErrorInfo.Code is the ErrorCode() string of the first
// error in its error's chain that has that method (errors.As), else
// "task.failed"; Retryable likewise comes from a Retryable() bool method.
// A panic in a Func ends its task as Failed with code "task.panic"; the
// stack goes to a TaskLog line first, as functions, files and lines. Events
// must not carry secrets (AGENTS.md §7), and a panic value or a function's
// arguments may hold anything, so neither that line, nor the error, nor
// Wait's error shows them: only the type of the panic value.
//
// A task cancelled before its Func runs ends as Cancelled without running
// it; its Wait error is context.Canceled. Handle.Run must be called before
// the parent's Func returns: once a task has ended, Run returns an error and
// starts nothing, and the other Handle methods publish and change nothing
// (Snapshot keeps the final progress). Events and the Snapshot hold copies,
// never pointers into the manager's state.
func NewManager(pub event.Publisher, opts Options) Manager {
	if pub == nil {
		pub = event.Discard
	}
	clock := opts.Clock
	if clock == nil {
		clock = event.SystemClock{}
	}
	keep := opts.KeepEnded
	if keep <= 0 {
		keep = defaultKeepEnded
	}
	return &manager{pub: pub, clock: clock, keep: keep, tasks: make(map[ID]*node)}
}

type manager struct {
	pub   event.Publisher
	clock event.Clock
	keep  int

	mu     sync.Mutex
	nextID uint64
	tasks  map[ID]*node
	roots  []*node // top-level tasks in start order
	ended  []*node // ended top-level tasks, oldest first
}

func (m *manager) Start(name string, fn Func) ID {
	n := m.newNode(nil, name)
	go n.run(fn)
	return n.id
}

func (m *manager) Cancel(id ID) bool {
	n := m.lookup(id)
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.state.Done() {
		return false
	}
	n.cancel()
	return true
}

func (m *manager) Wait(ctx context.Context, id ID) error {
	n := m.lookup(id)
	if n == nil {
		return fmt.Errorf("task %s: %w", id, ErrNotFound)
	}
	select {
	case <-n.done:
		return n.err
	default:
	}
	select {
	case <-n.done:
		return n.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *manager) Snapshot() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Info
	var walk func(*node)
	walk = func(n *node) {
		out = append(out, n.info())
		for _, c := range n.children {
			walk(c)
		}
	}
	for _, r := range m.roots {
		walk(r)
	}
	return out
}

func (m *manager) lookup(id ID) *node {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tasks[id]
}

// newNode registers a pending task. It returns nil when parent has ended.
func (m *manager) newNode(parent *node, name string) *node {
	ctx := context.Background()
	if parent != nil {
		ctx = parent.ctx
	}
	n := &node{m: m, parent: parent, name: name, state: Pending, done: make(chan struct{})}
	m.mu.Lock()
	defer m.mu.Unlock()
	if parent == nil {
		m.nextID++
		n.id = ID("t" + strconv.FormatUint(m.nextID, 10))
		n.root = n
		m.roots = append(m.roots, n)
	} else {
		if parent.over {
			return nil
		}
		parent.nextChild++
		n.id = parent.id + ID("."+strconv.Itoa(parent.nextChild))
		n.root = parent.root
		parent.children = append(parent.children, n)
	}
	n.root.live++
	n.ctx, n.cancel = context.WithCancel(ctx)
	m.tasks[n.id] = n
	return n
}

// ending stops n from starting subtasks: its Func has returned.
func (m *manager) ending(n *node) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n.over = true
}

// settle records that n has ended. When that was the last running task of
// its tree, the tree joins the history, and the oldest trees beyond the
// KeepEnded limit are forgotten. No task can start in a tree once all its
// tasks have ended: each refused new subtasks when it ended (see ending).
func (m *manager) settle(n *node) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := n.root
	r.live--
	if r.live > 0 {
		return
	}
	m.ended = append(m.ended, r)
	for len(m.ended) > m.keep {
		old := m.ended[0]
		m.ended = m.ended[1:]
		m.roots = slices.DeleteFunc(m.roots, func(r *node) bool { return r == old })
		m.forget(old)
	}
}

func (m *manager) forget(n *node) {
	delete(m.tasks, n.id)
	for _, c := range n.children {
		m.forget(c)
	}
}

// node is a task and its Handle.
type node struct {
	m      *manager
	id     ID
	parent *node
	name   string
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed after the terminal event

	items, itemsTotal, bytes, bytesTotal atomic.Int64
	// pending counts progress changes not yet published. The caller that
	// raises it from 0 publishes until it is back to 0 (see changed).
	pending atomic.Int64

	// Guarded by manager.mu.
	root      *node // the top-level task of n's tree (n itself for one)
	children  []*node
	nextChild int
	over      bool // the task has ended; no new subtasks
	live      int  // in a root: tasks of its tree that have not settled

	// mu guards the fields below and is held while publishing, so a task's
	// events are published in order and none after its terminal event.
	mu        sync.Mutex
	state     State
	stage     string
	started   time.Time
	ended     time.Time
	final     event.Progress // the progress at the end; Info shows it after
	err       error
	errInfo   *event.ErrorInfo
	rateAt    time.Time
	rateBytes int64
	rate      int64
}

func (n *node) ID() ID                   { return n.id }
func (n *node) Context() context.Context { return n.ctx }

func (n *node) SetStage(stage string) {
	n.mu.Lock()
	if n.state.Done() {
		n.mu.Unlock()
		return
	}
	n.stage = stage
	n.mu.Unlock()
	n.changed()
}

func (n *node) SetTotal(items, bytes int64) {
	n.itemsTotal.Store(items)
	n.bytesTotal.Store(bytes)
	n.changed()
}

func (n *node) AddTotal(items, bytes int64) {
	n.itemsTotal.Add(items)
	n.bytesTotal.Add(bytes)
	n.changed()
}

func (n *node) Add(items, bytes int64) {
	if items == 0 && bytes == 0 {
		return
	}
	n.items.Add(items)
	n.bytes.Add(bytes)
	n.changed()
}

func (n *node) Log(level event.Level, source, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.state != Running {
		return
	}
	n.publishLocked(event.Event{Kind: event.TaskLog, Log: &event.LogLine{Level: level, Source: source, Text: text}})
}

func (n *node) Run(name string, fn Func) error {
	c := n.m.newNode(n, name)
	if c == nil {
		return fmt.Errorf("task %s has ended: cannot run %q", n.id, name)
	}
	return c.run(fn)
}

// changed publishes the task's progress after a change. Under contention
// one caller publishes for all: a caller that finds pending at 0 publishes
// snapshots until no change is left uncovered, and the others return at
// once. Each snapshot is read after the changes it covers, and snapshots
// are published one at a time, so the published counters never go back.
func (n *node) changed() {
	if n.pending.Add(1) != 1 {
		return
	}
	for {
		k := n.pending.Load()
		n.mu.Lock()
		if n.state == Running {
			n.publishLocked(event.Event{Kind: event.TaskProgress, Stage: n.stage, Progress: n.sampleLocked()})
		}
		n.mu.Unlock()
		if n.pending.Add(-k) == 0 {
			return
		}
	}
}

// run moves n from pending to running, calls fn unless n is already
// cancelled, and ends n. It returns fn's error.
func (n *node) run(fn Func) error {
	n.mu.Lock()
	n.state = Running
	n.started = n.m.clock.Now()
	n.rateAt = n.started
	n.publishLocked(event.Event{Kind: event.TaskStarted, Name: n.name})
	n.mu.Unlock()

	var err error
	if n.ctx.Err() != nil {
		err = context.Canceled
	} else {
		err = n.call(fn)
	}
	n.finish(err)
	return err
}

// call runs fn, turning a panic into an error.
func (n *node) call(fn Func) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = &panicError{typ: fmt.Sprintf("%T", v), stack: callers(3)}
		}
	}()
	return fn(n)
}

// callers lists the calling goroutine's stack, from the frame skip names
// (as in runtime.Callers), as "function\n\tfile:line" lines. Unlike a Go
// traceback (debug.Stack) it shows no argument words: they can be any value
// a function was passed.
func callers(skip int) string {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(skip, pcs)
	var b strings.Builder
	frames := runtime.CallersFrames(pcs[:n])
	for more := n > 0; more; {
		var f runtime.Frame
		f, more = frames.Next()
		fmt.Fprintf(&b, "%s\n\t%s:%d\n", f.Function, f.File, f.Line)
	}
	if n == len(pcs) {
		b.WriteString("...\n")
	}
	return b.String()
}

// finish publishes n's terminal event and releases its context.
func (n *node) finish(err error) {
	state, kind := Succeeded, event.TaskFinished
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled) && n.ctx.Err() != nil:
		state, kind = Cancelled, event.TaskCancelled
	default:
		state, kind = Failed, event.TaskFailed
	}

	n.m.ending(n)
	n.mu.Lock()
	if pe := (*panicError)(nil); errors.As(err, &pe) {
		n.publishLocked(event.Event{Kind: event.TaskLog, Log: &event.LogLine{
			Level: event.Error, Source: "task", Text: pe.Error() + "\n" + pe.stack,
		}})
	}
	n.state = state
	n.ended = n.m.clock.Now()
	n.final = n.countersLocked()
	n.err = err
	if state == Failed {
		n.errInfo = errorInfo(err)
	}
	n.publishLocked(event.Event{
		Kind:     kind,
		Name:     n.name,
		Stage:    n.stage,
		Progress: n.final,
		Err:      copyErrorInfo(n.errInfo),
	})
	n.mu.Unlock()

	n.cancel()
	n.m.settle(n)
	close(n.done)
}

// publishLocked publishes e as an event of n. The caller holds n.mu.
func (n *node) publishLocked(e event.Event) {
	e.TaskID = string(n.id)
	if n.parent != nil {
		e.ParentID = string(n.parent.id)
	}
	n.m.pub.Publish(e)
}

// countersLocked reads the counters. The caller holds n.mu.
func (n *node) countersLocked() event.Progress {
	return event.Progress{
		Items:      n.items.Load(),
		ItemsTotal: n.itemsTotal.Load(),
		Bytes:      n.bytes.Load(),
		BytesTotal: n.bytesTotal.Load(),
	}
}

// progressLocked returns n's progress: the final one once n has ended;
// while n runs, the counters with the BytesPerSec last measured. The caller
// holds n.mu.
func (n *node) progressLocked() event.Progress {
	switch {
	case n.state.Done():
		return n.final
	case n.state != Running:
		return n.countersLocked()
	}
	p := n.countersLocked()
	p.BytesPerSec = n.rate
	return p
}

// sampleLocked returns the progress of the running task n for a
// TaskProgress event, measuring BytesPerSec again once a rate window has
// passed. Only publishing measures, so a Snapshot changes no rate. The
// caller holds n.mu.
func (n *node) sampleLocked() event.Progress {
	p := n.countersLocked()
	now := n.m.clock.Now()
	if span := now.Sub(n.rateAt); span >= rateWindow {
		n.rate = int64(float64(p.Bytes-n.rateBytes) / span.Seconds())
		n.rateAt, n.rateBytes = now, p.Bytes
	}
	p.BytesPerSec = n.rate
	return p
}

func (n *node) info() Info {
	n.mu.Lock()
	defer n.mu.Unlock()
	in := Info{
		ID:       n.id,
		Name:     n.name,
		Stage:    n.stage,
		State:    n.state,
		Progress: n.progressLocked(),
		Err:      copyErrorInfo(n.errInfo),
		Started:  n.started,
		Ended:    n.ended,
	}
	if n.parent != nil {
		in.ParentID = n.parent.id
	}
	return in
}

// errorInfo describes a failure for a front end (see NewManager).
func errorInfo(err error) *event.ErrorInfo {
	info := &event.ErrorInfo{Code: codeFailed, Message: err.Error()}
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) && coded.ErrorCode() != "" {
		info.Code = coded.ErrorCode()
	}
	var retry interface{ Retryable() bool }
	if errors.As(err, &retry) {
		info.Retryable = retry.Retryable()
	}
	return info
}

func copyErrorInfo(e *event.ErrorInfo) *event.ErrorInfo {
	if e == nil {
		return nil
	}
	c := *e
	return &c
}

// panicError is a panic in a Func, recovered. It keeps the type of the
// panic value, not the value, and a stack without arguments (see
// NewManager).
type panicError struct {
	typ   string
	stack string
}

func (e *panicError) Error() string     { return "task panicked (value of type " + e.typ + ")" }
func (e *panicError) ErrorCode() string { return codePanic }
