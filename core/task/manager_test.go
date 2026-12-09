package task_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/task"
)

// Each test names the rule of the package comment (or of NewManager) it
// checks. Most run in a synctest bubble: synctest.Wait tells when every
// task is blocked, and the bubble fails the test if a goroutine is left.

var t0 = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// clock is a Clock that moves only when the test calls Advance.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock { return &clock{now: t0} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *clock) NewTimer(time.Duration) event.Timer { panic("the task manager uses no timers") }

// recorder is a Publisher that keeps every event.
type recorder struct {
	mu     sync.Mutex
	events []event.Event
}

func (r *recorder) Publish(e event.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) all() []event.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func (r *recorder) of(id task.ID) []event.Event {
	var out []event.Event
	for _, e := range r.all() {
		if e.TaskID == string(id) {
			out = append(out, e)
		}
	}
	return out
}

func terminal(k event.Kind) bool {
	return k == event.TaskFinished || k == event.TaskFailed || k == event.TaskCancelled
}

// checkEvents checks the rules every task's events follow: TaskStarted
// first, with the name, then exactly one terminal event, the last.
func checkEvents(t *testing.T, r *recorder) {
	t.Helper()
	byTask := map[string][]event.Event{}
	var order []string
	for _, e := range r.all() {
		if e.TaskID == "" {
			t.Fatalf("event without TaskID: %+v", e)
		}
		if _, ok := byTask[e.TaskID]; !ok {
			order = append(order, e.TaskID)
		}
		byTask[e.TaskID] = append(byTask[e.TaskID], e)
	}
	for _, id := range order {
		evs := byTask[id]
		if evs[0].Kind != event.TaskStarted || evs[0].Name == "" {
			t.Fatalf("%s: first event %s %q, want task.started with the name", id, evs[0].Kind, evs[0].Name)
		}
		n := 0
		for _, e := range evs {
			if terminal(e.Kind) {
				n++
			}
		}
		if n != 1 || !terminal(evs[len(evs)-1].Kind) {
			t.Fatalf("%s: %d terminal events, last %s; want exactly one, last", id, n, evs[len(evs)-1].Kind)
		}
	}
}

// describe renders a task event as "kind id[<parent] detail".
func describe(e event.Event) string {
	s := string(e.Kind) + " " + e.TaskID
	if e.ParentID != "" {
		s += "<" + e.ParentID
	}
	switch {
	case e.Kind == event.TaskStarted:
		s += " " + e.Name
	case e.Kind == event.TaskLog:
		s += " " + e.Log.Text
	default:
		p := e.Progress
		s += fmt.Sprintf(" %s %d/%d %d/%d", e.Stage, p.Items, p.ItemsTotal, p.Bytes, p.BytesTotal)
	}
	return s
}

func describeAll(evs []event.Event) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = describe(e)
	}
	return out
}

func states(snap []task.Info) map[task.ID]task.State {
	out := map[task.ID]task.State{}
	for _, in := range snap {
		out[in.ID] = in.State
	}
	return out
}

// Rules: a task publishes TaskStarted, TaskProgress, TaskLog and exactly one
// terminal event; subtasks carry their ParentID; Run runs a child
// synchronously; nothing is published after the end.
func TestTaskEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		clk := newClock()
		m := task.NewManager(rec, task.Options{Clock: clk})
		var kept task.Handle
		id := m.Start("Install 1.20.1", func(h task.Handle) error {
			kept = h
			h.SetStage("libraries")
			h.SetTotal(3, 300)
			h.Add(1, 100)
			h.Log(event.Info, "installer", "hello")
			clk.Advance(time.Second)
			return h.Run("Java 17", func(c task.Handle) error {
				c.AddTotal(1, 10)
				c.Add(1, 10)
				c.Add(0, 0) // no change, no event
				return nil
			})
		})
		if id != "t1" {
			t.Fatalf("first ID %q, want t1", id)
		}
		if err := m.Wait(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		kept.Add(1, 1)
		kept.SetStage("late")
		kept.Log(event.Info, "installer", "after the end")

		got := describeAll(rec.all())
		want := []string{
			"task.started t1 Install 1.20.1",
			"task.progress t1 libraries 0/0 0/0",
			"task.progress t1 libraries 0/3 0/300",
			"task.progress t1 libraries 1/3 100/300",
			"task.log t1 hello",
			"task.started t1.1<t1 Java 17",
			"task.progress t1.1<t1  0/1 0/10",
			"task.progress t1.1<t1  1/1 10/10",
			"task.finished t1.1<t1  1/1 10/10",
			"task.finished t1 libraries 1/3 100/300",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("events\n got %q\nwant %q", got, want)
		}
		checkEvents(t, rec)

		snap := m.Snapshot()
		if len(snap) != 2 {
			t.Fatalf("snapshot has %d tasks, want 2", len(snap))
		}
		p, c := snap[0], snap[1]
		if p.ID != "t1" || p.ParentID != "" || p.Name != "Install 1.20.1" || p.Stage != "libraries" ||
			p.State != task.Succeeded || p.Progress.Items != 1 || p.Progress.Bytes != 100 || p.Err != nil ||
			!p.Started.Equal(t0) || !p.Ended.Equal(t0.Add(time.Second)) {
			t.Fatalf("parent info %+v", p)
		}
		if c.ID != "t1.1" || c.ParentID != "t1" || c.State != task.Succeeded || c.Progress.Bytes != 10 ||
			!c.Started.Equal(t0.Add(time.Second)) {
			t.Fatalf("child info %+v", c)
		}
	})
}

// Acceptance: cancelling a parent ends every subtask as cancelled, cancels
// Handle.Context, and Wait's error satisfies errors.Is(err,
// context.Canceled). Cancel reports whether the task existed and was not
// done.
func TestCancelCascadesToSubtasks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		m := task.NewManager(rec, task.Options{Clock: newClock()})
		var mu sync.Mutex
		var ctxs []context.Context
		id := m.Start("parent", func(h task.Handle) error {
			errs := make([]error, 3)
			var wg sync.WaitGroup
			for i := range errs {
				wg.Go(func() {
					errs[i] = h.Run("child", func(c task.Handle) error {
						return c.Run("grandchild", func(g task.Handle) error {
							mu.Lock()
							ctxs = append(ctxs, c.Context(), g.Context())
							mu.Unlock()
							<-g.Context().Done()
							return g.Context().Err()
						})
					})
				})
			}
			wg.Wait()
			return errors.Join(errs...)
		})
		synctest.Wait()
		snap := m.Snapshot()
		if len(snap) != 7 {
			t.Fatalf("%d tasks running, want 7", len(snap))
		}
		for _, in := range snap {
			if in.State != task.Running {
				t.Fatalf("%s is %s before Cancel", in.ID, in.State)
			}
		}

		if !m.Cancel(id) {
			t.Fatal("Cancel of a running task reported false")
		}
		if err := m.Wait(context.Background(), id); !errors.Is(err, context.Canceled) {
			t.Fatalf("Wait(parent) = %v, want context.Canceled", err)
		}
		for _, in := range m.Snapshot() {
			if in.State != task.Cancelled {
				t.Errorf("%s ended %s, want cancelled", in.ID, in.State)
			}
			if err := m.Wait(context.Background(), in.ID); !errors.Is(err, context.Canceled) {
				t.Errorf("Wait(%s) = %v, want context.Canceled", in.ID, err)
			}
			evs := rec.of(in.ID)
			if last := evs[len(evs)-1]; last.Kind != event.TaskCancelled {
				t.Errorf("%s ended with %s, want task.cancelled", in.ID, last.Kind)
			}
		}
		for _, ctx := range ctxs {
			if ctx.Err() == nil {
				t.Error("a subtask's Context was not cancelled")
			}
		}
		checkEvents(t, rec)

		if m.Cancel(id) {
			t.Error("Cancel of an ended task reported true")
		}
		if m.Cancel("t99") {
			t.Error("Cancel of an unknown task reported true")
		}
	})
}

// Rule: Cancel cancels the task and its children, not its parent.
func TestCancelSubtaskOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := task.NewManager(nil, task.Options{})
		id := m.Start("parent", func(h task.Handle) error {
			err := h.Run("child", func(c task.Handle) error {
				<-c.Context().Done()
				return fmt.Errorf("stopping: %w", c.Context().Err())
			})
			if !errors.Is(err, context.Canceled) {
				return fmt.Errorf("child returned %v", err)
			}
			return h.Context().Err()
		})
		synctest.Wait()
		if !m.Cancel("t1.1") {
			t.Fatal("Cancel(t1.1) reported false")
		}
		if err := m.Wait(context.Background(), id); err != nil {
			t.Fatalf("parent: %v", err)
		}
		if got := states(m.Snapshot()); got["t1"] != task.Succeeded || got["t1.1"] != task.Cancelled {
			t.Fatalf("states %v", got)
		}
	})
}

type codedError struct{}

func (codedError) Error() string     { return "checksum mismatch" }
func (codedError) ErrorCode() string { return "download.checksum" }
func (codedError) Retryable() bool   { return true }

// Rule (Func): context.Canceled after cancellation ends a task as
// Cancelled; any other error as Failed. NewManager: failure codes come from
// ErrorCode/Retryable; a panic fails the task, it does not crash.
func TestHowTasksEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		m := task.NewManager(rec, task.Options{Clock: newClock()})
		boom := errors.New("boom")
		cases := []struct {
			name   string
			cancel bool // cancel the task while it waits
			fn     task.Func
			state  task.State
			code   string
			retry  bool
		}{
			{"nil", false, func(task.Handle) error { return nil }, task.Succeeded, "", false},
			{"error", false, func(task.Handle) error { return boom }, task.Failed, "task.failed", false},
			{"coded", false, func(task.Handle) error { return fmt.Errorf("fetch x: %w", codedError{}) },
				task.Failed, "download.checksum", true},
			{"canceled without Cancel", false, func(task.Handle) error { return context.Canceled },
				task.Failed, "task.failed", false},
			{"panic", false, func(task.Handle) error { panic("bad index") }, task.Failed, "task.panic", false},
			{"cancelled", true, func(h task.Handle) error { <-h.Context().Done(); return h.Context().Err() },
				task.Cancelled, "", false},
			{"cancelled, other error", true, func(h task.Handle) error { <-h.Context().Done(); return boom },
				task.Failed, "task.failed", false},
			{"cancelled, finished anyway", true, func(h task.Handle) error { <-h.Context().Done(); return nil },
				task.Succeeded, "", false},
		}
		ids := make([]task.ID, len(cases))
		for i, c := range cases {
			ids[i] = m.Start(c.name, c.fn)
		}
		synctest.Wait()
		for i, c := range cases {
			if c.cancel && !m.Cancel(ids[i]) {
				t.Fatalf("%s: Cancel reported false", c.name)
			}
		}
		for i, c := range cases {
			err := m.Wait(context.Background(), ids[i])
			var info task.Info
			for _, in := range m.Snapshot() {
				if in.ID == ids[i] {
					info = in
				}
			}
			if info.State != c.state {
				t.Errorf("%s: state %s, want %s", c.name, info.State, c.state)
			}
			if (err == nil) != (c.state == task.Succeeded) {
				t.Errorf("%s: Wait = %v with state %s", c.name, err, info.State)
			}
			if c.state == task.Cancelled && !errors.Is(err, context.Canceled) {
				t.Errorf("%s: Wait = %v, want context.Canceled", c.name, err)
			}
			if c.code == "" {
				if info.Err != nil {
					t.Errorf("%s: Err %+v, want none", c.name, info.Err)
				}
				continue
			}
			if info.Err == nil || info.Err.Code != c.code || info.Err.Retryable != c.retry || info.Err.Message != err.Error() {
				t.Errorf("%s: Err %+v, want code %q retryable %v message %q", c.name, info.Err, c.code, c.retry, err)
			}
			evs := rec.of(ids[i])
			if last := evs[len(evs)-1]; last.Kind != event.TaskFailed || last.Err == nil || *last.Err != *info.Err {
				t.Errorf("%s: terminal event %s %+v", c.name, last.Kind, last.Err)
			}
		}
		panicked := rec.of(ids[4])
		if len(panicked) != 3 || panicked[1].Kind != event.TaskLog || panicked[1].Log.Level != event.Error ||
			!strings.Contains(panicked[1].Log.Text, "manager_test.go:") {
			t.Errorf("panic events: %q", describeAll(panicked))
		}
		checkEvents(t, rec)
	})
}

// secretArg is a number a task passes to a function that panics. A Go
// traceback prints the argument words it finds on the stack (here
// explode(0x7e57ab1e)), so the published stack must not come from one.
const secretArg = 0x7e57ab1e

//go:noinline
func pause() {}

//go:noinline
func explode(n int) int {
	pause() // n is live across the call, so it is spilled to the stack
	if n != 0 {
		panic("boom")
	}
	return n
}

// NewManager: a panic value may hold anything, so neither the TaskLog line
// with the stack nor the TaskFailed error (nor Wait's error) shows it, only
// its type; the stack lists functions, files and lines, not arguments.
func TestPanicValueIsNotPublished(t *testing.T) {
	const secret = "s3cr3t-token"
	cases := []struct {
		name  string
		value any // what fn panics with
		fn    task.Func
		frame string // a function the stack must list
	}{
		{"string", "", func(task.Handle) error { panic("refresh_token=" + secret) }, "TestPanicValueIsNotPublished"},
		{"error", errors.New(""), func(task.Handle) error { panic(errors.New("password " + secret + " rejected")) },
			"TestPanicValueIsNotPublished"},
		{"argument", "", func(task.Handle) error { return fmt.Errorf("%d", explode(secretArg)) }, "task_test.explode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rec := &recorder{}
				m := task.NewManager(rec, task.Options{Clock: newClock()})
				id := m.Start("panics", c.fn)
				err := m.Wait(context.Background(), id)
				summary := fmt.Sprintf("task panicked (value of type %T)", c.value)
				if err == nil || err.Error() != summary {
					t.Fatalf("Wait = %v, want %q", err, summary)
				}
				evs := rec.of(id)
				if len(evs) != 3 || evs[1].Kind != event.TaskLog || evs[1].Log.Level != event.Error ||
					!strings.HasPrefix(evs[1].Log.Text, summary+"\n") || !strings.Contains(evs[1].Log.Text, c.frame) ||
					!strings.Contains(evs[1].Log.Text, "manager_test.go:") {
					t.Fatalf("panic events: %q", describeAll(evs))
				}
				if last := evs[2]; last.Kind != event.TaskFailed || last.Err == nil ||
					*last.Err != (event.ErrorInfo{Code: "task.panic", Message: summary}) {
					t.Fatalf("terminal event %s %+v", last.Kind, last.Err)
				}
				for _, e := range evs {
					data, err := json.Marshal(e)
					if err != nil {
						t.Fatal(err)
					}
					if s := strings.ToLower(string(data)); strings.Contains(s, secret) || strings.Contains(s, "7e57ab1e") {
						t.Fatalf("event shows the panic value or an argument: %s", data)
					}
				}
			})
		})
	}
}

// NewManager: a task cancelled before its Func runs ends Cancelled without
// running it; Run after the parent ended starts nothing.
func TestCancelledBeforeRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		m := task.NewManager(rec, task.Options{Clock: newClock()})
		ran := false
		var parent task.Handle
		id := m.Start("parent", func(h task.Handle) error {
			parent = h
			m.Cancel(h.ID())
			return h.Run("child", func(task.Handle) error {
				ran = true
				return nil
			})
		})
		if err := m.Wait(context.Background(), id); !errors.Is(err, context.Canceled) {
			t.Fatalf("Wait = %v, want context.Canceled", err)
		}
		if ran {
			t.Fatal("the child's Func ran although its parent was cancelled")
		}
		if err := m.Wait(context.Background(), "t1.1"); err != context.Canceled {
			t.Fatalf("Wait(child) = %v, want context.Canceled", err)
		}
		if got := describeAll(rec.of("t1.1")); !slices.Equal(got, []string{"task.started t1.1<t1 child", "task.cancelled t1.1<t1  0/0 0/0"}) {
			t.Fatalf("child events %q", got)
		}

		err := parent.Run("late", func(task.Handle) error {
			ran = true
			return nil
		})
		if err == nil || ran || len(m.Snapshot()) != 2 {
			t.Fatalf("Run after the end: err %v, ran %v, %d tasks", err, ran, len(m.Snapshot()))
		}
		checkEvents(t, rec)
	})
}

// Rules: Start runs fn on its own goroutine and returns at once; Wait
// blocks until the task is done or ctx ends.
func TestStartAndWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := task.NewManager(nil, task.Options{})
		release := make(chan struct{})
		id := m.Start("blocked", func(task.Handle) error {
			<-release
			return nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := m.Wait(ctx, id); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Wait with an expiring context = %v", err)
		}
		close(release)
		if err := m.Wait(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		if err := m.Wait(context.Background(), "t404"); !errors.Is(err, task.ErrNotFound) {
			t.Fatalf("Wait(unknown) = %v, want ErrNotFound", err)
		}
	})
}

// Rule: Snapshot returns every task that is running or ended recently,
// parents before children (Options.KeepEnded bounds "recently").
func TestSnapshotOrderAndRetention(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := task.NewManager(nil, task.Options{KeepEnded: 2})
		release := make(chan struct{})
		running := m.Start("running", func(h task.Handle) error {
			return h.Run("c", func(c task.Handle) error {
				return c.Run("g", func(task.Handle) error {
					<-release
					return nil
				})
			})
		})
		for i := range 3 {
			id := m.Start(fmt.Sprint("done ", i), func(h task.Handle) error {
				return h.Run("x", func(task.Handle) error { return nil })
			})
			if err := m.Wait(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		ids := func() []task.ID {
			var out []task.ID
			seen := map[task.ID]bool{}
			for _, in := range m.Snapshot() {
				if in.ParentID != "" && !seen[in.ParentID] {
					t.Fatalf("%s listed before its parent %s", in.ID, in.ParentID)
				}
				seen[in.ID] = true
				out = append(out, in.ID)
			}
			return out
		}
		if got, want := ids(), []task.ID{"t1", "t1.1", "t1.1.1", "t3", "t3.1", "t4", "t4.1"}; !slices.Equal(got, want) {
			t.Fatalf("snapshot %v, want %v", got, want)
		}
		if err := m.Wait(context.Background(), "t2.1"); !errors.Is(err, task.ErrNotFound) {
			t.Fatalf("Wait(forgotten task) = %v, want ErrNotFound", err)
		}

		close(release)
		if err := m.Wait(context.Background(), running); err != nil {
			t.Fatal(err)
		}
		if got, want := ids(), []task.ID{"t1", "t1.1", "t1.1.1", "t4", "t4.1"}; !slices.Equal(got, want) {
			t.Fatalf("snapshot %v, want %v", got, want)
		}
	})
}

// Options.KeepEnded: a top-level task enters the history only when all of
// its subtasks have ended too, so a subtask still running after its
// parent's Func returned stays in the Snapshot and Wait finds it.
func TestRunningSubtaskOutlivesParent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := task.NewManager(nil, task.Options{KeepEnded: 1})
		started, release := make(chan struct{}), make(chan struct{})
		parent := m.Start("parent", func(h task.Handle) error {
			go h.Run("child", func(c task.Handle) error {
				close(started)
				<-c.Context().Done() // the parent's end cancels it
				<-release            // it is still cleaning up
				return c.Context().Err()
			})
			<-started
			return nil
		})
		if err := m.Wait(context.Background(), parent); err != nil {
			t.Fatal(err)
		}
		other := m.Start("other", func(task.Handle) error { return nil })
		if err := m.Wait(context.Background(), other); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		want := map[task.ID]task.State{"t1": task.Succeeded, "t1.1": task.Running, "t2": task.Succeeded}
		if got := states(m.Snapshot()); !maps.Equal(got, want) {
			t.Fatalf("snapshot %v, want %v", got, want)
		}

		close(release)
		if err := m.Wait(context.Background(), "t1.1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Wait(child) = %v, want context.Canceled", err)
		}
		synctest.Wait()
		// The parent's tree ended last, so a history of one keeps it.
		want = map[task.ID]task.State{"t1": task.Succeeded, "t1.1": task.Cancelled}
		if got := states(m.Snapshot()); !maps.Equal(got, want) {
			t.Fatalf("snapshot after the child ended %v, want %v", got, want)
		}
	})
}

// Rule: Handles are safe for concurrent use; children run in parallel when
// Run is called from several goroutines; IDs are unique.
func TestHandleConcurrentUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &recorder{}
		m := task.NewManager(rec, task.Options{Clock: newClock()})
		const workers, children = 8, 20
		id := m.Start("parent", func(h task.Handle) error {
			var wg sync.WaitGroup
			for w := range workers {
				wg.Go(func() {
					for i := range children {
						h.SetStage(fmt.Sprint("stage ", w))
						h.AddTotal(1, 10)
						h.Log(event.Info, "test", "line")
						if err := h.Run("child", func(c task.Handle) error {
							c.Add(1, 1)
							return nil
						}); err != nil {
							t.Error(err)
						}
						h.Add(1, int64(i))
					}
				})
			}
			wg.Wait()
			return nil
		})
		if err := m.Wait(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		snap := m.Snapshot()
		seen := map[task.ID]bool{}
		for _, in := range snap {
			if seen[in.ID] {
				t.Fatalf("duplicate ID %s", in.ID)
			}
			seen[in.ID] = true
		}
		if len(snap) != 1+workers*children {
			t.Fatalf("%d tasks, want %d", len(snap), 1+workers*children)
		}
		p := snap[0].Progress
		if p.Items != workers*children || p.ItemsTotal != workers*children || p.BytesTotal != 10*workers*children ||
			p.Bytes != workers*children*(children-1)/2 {
			t.Fatalf("parent progress %+v", p)
		}
		checkEvents(t, rec)
	})
}

// monotone is a Publisher that checks that no task's published Items or
// Bytes ever go back, then forwards the event.
type monotone struct {
	next event.Publisher
	mu   sync.Mutex
	last map[string]event.Progress
	bad  []string
}

func (p *monotone) Publish(e event.Event) {
	if e.Kind == event.TaskProgress || terminal(e.Kind) {
		p.mu.Lock()
		prev := p.last[e.TaskID]
		if e.Progress.Items < prev.Items || e.Progress.Bytes < prev.Bytes {
			p.bad = append(p.bad, fmt.Sprintf("%s: %+v after %+v", e.TaskID, e.Progress, prev))
		}
		p.last[e.TaskID] = e.Progress
		p.mu.Unlock()
	}
	p.next.Publish(e)
}

// Acceptance (audit T11, T12): 16 goroutines call Add 1,000,000 times in
// all: the total is exact, and neither the published events nor what a
// subscriber sees ever go back. Real clock, real bus.
func TestConcurrentAddIsExactAndMonotone(t *testing.T) {
	bus := event.NewBus(event.BusOptions{})
	defer bus.Close()
	sub := bus.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	defer sub.Close()
	check := &monotone{next: bus, last: map[string]event.Progress{}}
	m := task.NewManager(check, task.Options{})

	const workers, perWorker, chunk = 16, 62_500, 32 << 10
	const total = workers * perWorker
	id := m.Start("count", func(h task.Handle) error {
		h.SetTotal(total, total*chunk)
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for range perWorker {
					h.Add(1, chunk)
				}
			})
		}
		wg.Wait()
		return nil
	})

	var seen event.Progress
	var end *event.Event
	timeout := time.After(5 * time.Minute)
	for end == nil {
		var batch []event.Event
		select {
		case batch = <-sub.C():
		case <-timeout:
			t.Fatal("timed out waiting for the task to finish")
		}
		for _, e := range batch {
			if e.TaskID != string(id) {
				continue
			}
			switch e.Kind {
			case event.TaskProgress:
				if e.Progress.Items < seen.Items || e.Progress.Bytes < seen.Bytes {
					t.Fatalf("subscriber saw progress go back: %+v after %+v", e.Progress, seen)
				}
				seen = e.Progress
			case event.TaskFinished:
				end = &e
			}
		}
	}
	if seen.Items != total || seen.Bytes != total*chunk {
		t.Fatalf("last progress %+v, want %d items, %d bytes", seen, total, total*chunk)
	}
	if end.Progress.Items != total || end.Progress.Bytes != total*chunk {
		t.Fatalf("terminal progress %+v", end.Progress)
	}
	if err := m.Wait(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if p := m.Snapshot()[0].Progress; p.Items != total || p.Bytes != total*chunk {
		t.Fatalf("snapshot progress %+v", p)
	}
	check.mu.Lock()
	defer check.mu.Unlock()
	if len(check.bad) > 0 {
		t.Fatalf("published progress went back %d times, first: %s", len(check.bad), check.bad[0])
	}
}

// NewManager: BytesPerSec is measured over at least one second, and is 0
// once the task has ended. Only publishing measures it: a Snapshot shows
// the last rate and changes none.
func TestBytesPerSec(t *testing.T) {
	for _, snapshots := range []bool{false, true} {
		t.Run(fmt.Sprintf("snapshots=%v", snapshots), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rec := &recorder{}
				clk := newClock()
				m := task.NewManager(rec, task.Options{Clock: clk})
				var shown []int64
				snapshot := func() {
					if snapshots {
						shown = append(shown, m.Snapshot()[0].Progress.BytesPerSec)
					}
				}
				id := m.Start("download", func(h task.Handle) error {
					h.Add(0, 1000)
					clk.Advance(2 * time.Second)
					snapshot()
					h.Add(0, 3000) // 4000 bytes over 2 s
					clk.Advance(500 * time.Millisecond)
					snapshot()
					h.Add(0, 1000) // window not over: same rate
					return nil
				})
				if err := m.Wait(context.Background(), id); err != nil {
					t.Fatal(err)
				}
				var rates []int64
				for _, e := range rec.of(id) {
					if e.Kind == event.TaskProgress || e.Kind == event.TaskFinished {
						rates = append(rates, e.Progress.BytesPerSec)
					}
				}
				if want := []int64{0, 2000, 2000, 0}; !slices.Equal(rates, want) {
					t.Fatalf("BytesPerSec %v, want %v", rates, want)
				}
				if want := []int64{0, 2000}; snapshots && !slices.Equal(shown, want) {
					t.Fatalf("Snapshot BytesPerSec %v, want %v", shown, want)
				}
			})
		})
	}
}

// Nop records nothing and runs children inline.
func TestNop(t *testing.T) {
	ctx := context.Background()
	h := task.Nop(ctx)
	h.SetStage("x")
	h.SetTotal(1, 1)
	h.AddTotal(1, 1)
	h.Add(1, 1)
	h.Log(event.Info, "test", "x")
	ran := false
	err := h.Run("child", func(c task.Handle) error {
		ran = c.Context() == ctx
		return errors.ErrUnsupported
	})
	if h.ID() != "nop" || !ran || err != errors.ErrUnsupported {
		t.Fatalf("Nop: id %q, ran %v, err %v", h.ID(), ran, err)
	}
}
