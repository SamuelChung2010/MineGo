package event_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
)

// Each test names the rule of the package comment (or of NewBus) it checks.

func progress(task string, items int64) event.Event {
	return event.Event{Kind: event.TaskProgress, TaskID: task, Progress: event.Progress{Items: items}}
}

func logLine(kind event.Kind, task, text string) event.Event {
	return event.Event{Kind: kind, TaskID: task, Log: &event.LogLine{Level: event.Info, Source: "test", Text: text}}
}

func life(kind event.Kind, task string) event.Event {
	return event.Event{Kind: kind, TaskID: task}
}

// describe renders an event as "kind task [items|text] [+dropped]".
func describe(e event.Event) string {
	s := string(e.Kind) + " " + e.TaskID
	switch {
	case e.Kind == event.TaskProgress:
		s += " " + strconv.FormatInt(e.Progress.Items, 10)
	case e.Log != nil:
		s += " " + e.Log.Text
	}
	if e.Dropped != 0 {
		s += fmt.Sprintf(" +%d", e.Dropped)
	}
	return s
}

// want checks a batch event by event, and that its Seq increases strictly.
func want(t *testing.T, batch []event.Event, descs ...string) {
	t.Helper()
	got := make([]string, len(batch))
	for i, e := range batch {
		got[i] = describe(e)
	}
	if !slices.Equal(got, descs) {
		t.Fatalf("batch\n got %q\nwant %q", got, descs)
	}
	seqIncreasing(t, batch)
}

func seqIncreasing(t *testing.T, batch []event.Event) {
	t.Helper()
	for i := 1; i < len(batch); i++ {
		if batch[i].Seq <= batch[i-1].Seq {
			t.Fatalf("Seq %d follows %d", batch[i].Seq, batch[i-1].Seq)
		}
	}
}

// ready returns the batch s has ready once the bubble is idle; it fails if
// there is none. Batches must never be empty. It lets the bubble settle
// again before returning, so the subscription has noted when the batch was
// received before the test moves the clock.
func ready(t *testing.T, s event.Subscription) []event.Event {
	t.Helper()
	synctest.Wait()
	select {
	case b, ok := <-s.C():
		if !ok {
			t.Fatal("subscription closed, want a batch")
		}
		if len(b) == 0 {
			t.Fatal("empty batch")
		}
		synctest.Wait()
		return b
	default:
		t.Fatal("no batch ready")
		return nil
	}
}

// none checks that s has no batch ready once the bubble is idle.
func none(t *testing.T, s event.Subscription) {
	t.Helper()
	synctest.Wait()
	select {
	case b, ok := <-s.C():
		t.Fatalf("unexpected batch %v (open %v)", b, ok)
	default:
	}
}

// isClosed checks that the channel of s is closed.
func isClosed(t *testing.T, s event.Subscription) {
	t.Helper()
	synctest.Wait()
	select {
	case b, ok := <-s.C():
		if ok {
			t.Fatalf("batch %v, want a closed channel", b)
		}
	default:
		t.Fatal("channel still open")
	}
}

// Rule: a Subscription delivers batches, at most one per its Interval
// (default 100 ms).
func TestBatchesArePacedByInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		sub := bus.Subscribe(event.SubscribeOptions{})
		defer sub.Close()

		none(t, sub) // nothing published, nothing sent
		bus.Publish(life(event.TaskStarted, "a"))
		none(t, sub)
		if got := clk.lastAsked(); got != 100*time.Millisecond {
			t.Fatalf("first batch waits %v, want the default 100ms", got)
		}
		step(clk, 99*time.Millisecond)
		none(t, sub)
		step(clk, time.Millisecond)
		want(t, ready(t, sub), "task.started a")

		// The next batch waits a whole interval after the previous one.
		bus.Publish(life(event.TaskFinished, "a"))
		none(t, sub)
		if got := clk.lastAsked(); got != 100*time.Millisecond {
			t.Fatalf("next batch waits %v, want 100ms", got)
		}
		step(clk, 100*time.Millisecond)
		want(t, ready(t, sub), "task.finished a")

		// After a quiet interval, a new event goes out at once.
		step(clk, time.Second)
		bus.Publish(life(event.TaskStarted, "b"))
		want(t, ready(t, sub), "task.started b")
	})
}

func TestCustomInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		sub := bus.Subscribe(event.SubscribeOptions{Interval: 30 * time.Millisecond})
		defer sub.Close()

		bus.Publish(life(event.TaskStarted, "a"))
		none(t, sub)
		if got := clk.lastAsked(); got != 30*time.Millisecond {
			t.Fatalf("waits %v, want 30ms", got)
		}
		step(clk, 30*time.Millisecond)
		want(t, ready(t, sub), "task.started a")
	})
}

// Rule: within a batch, progress events of one task are coalesced to the
// latest, which keeps the place of its Seq.
func TestProgressCoalescedToLatest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		sub := bus.Subscribe(event.SubscribeOptions{})
		defer sub.Close()

		bus.Publish(life(event.TaskStarted, "a"))
		for i := range 100 {
			bus.Publish(progress("a", int64(i+1)))
		}
		for i := range 50 {
			bus.Publish(progress("b", int64(i+1)))
		}
		bus.Publish(logLine(event.TaskLog, "a", "x"))
		bus.Publish(progress("a", 101))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, sub), "task.started a", "task.progress b 50", "task.log a x", "task.progress a 101")

		// The next batch starts afresh.
		bus.Publish(progress("b", 51))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, sub), "task.progress b 51")
	})
}

// Rule: log lines are kept in order up to MaxLogLines per task and batch
// (default 500); a single Dropped count on the last kept line reports the
// rest, counted since the previous batch.
func TestLogLinesCappedWithDroppedCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		three := bus.Subscribe(event.SubscribeOptions{MaxLogLines: 3})
		defer three.Close()
		def := bus.Subscribe(event.SubscribeOptions{})
		defer def.Close()

		for i := range 10 {
			bus.Publish(logLine(event.TaskLog, "a", strconv.Itoa(i+1)))
		}
		bus.Publish(logLine(event.GameLog, "g", "g1"))
		bus.Publish(logLine(event.GameLog, "g", "g2"))
		bus.Publish(life(event.TaskFinished, "a"))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, three),
			"task.log a 1", "task.log a 2", "task.log a 3 +7",
			"game.log g g1", "game.log g g2", "task.finished a")
		if b := ready(t, def); len(b) != 13 {
			t.Fatalf("default cap: %d events, want all 13", len(b))
		}

		bus.Publish(logLine(event.TaskLog, "a", "11"))
		bus.Publish(logLine(event.TaskLog, "a", "12"))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, three), "task.log a 11", "task.log a 12")
		ready(t, def)

		for i := range 600 {
			bus.Publish(logLine(event.TaskLog, "c", strconv.Itoa(i+1)))
		}
		step(clk, 100*time.Millisecond)
		b := ready(t, def)
		if len(b) != 500 || describe(b[499]) != "task.log c 500 +100" {
			t.Fatalf("default cap: %d lines ending %q, want 500 ending \"task.log c 500 +100\"", len(b), describe(b[len(b)-1]))
		}
		for i, e := range b {
			if e.Log.Text != strconv.Itoa(i+1) {
				t.Fatalf("line %d is %q: out of order", i, e.Log.Text)
			}
		}
		want(t, ready(t, three), "task.log c 1", "task.log c 2", "task.log c 3 +597")
	})
}

// Rule: lifecycle events (started, finished, failed, cancelled) are never
// coalesced or dropped, whatever the caps.
func TestLifecycleEventsNeverCoalescedOrDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		sub := bus.Subscribe(event.SubscribeOptions{MaxLogLines: 1})
		defer sub.Close()

		kinds := []event.Kind{event.TaskStarted, event.TaskFinished, event.TaskFailed,
			event.TaskCancelled, event.GameStarted, event.GameExited}
		var published []event.Kind
		for i := range 600 {
			k := kinds[i%len(kinds)]
			bus.Publish(life(k, "a"))
			published = append(published, k)
			bus.Publish(logLine(event.TaskLog, "a", "x"))
			bus.Publish(progress("a", int64(i)))
		}
		step(clk, 100*time.Millisecond)
		b := ready(t, sub)
		seqIncreasing(t, b)
		var got []event.Kind
		logs, dropped, progs := 0, 0, 0
		for _, e := range b {
			switch {
			case e.Kind.Lifecycle():
				got = append(got, e.Kind)
			case e.Kind == event.TaskLog:
				logs++
				dropped += e.Dropped
			case e.Kind == event.TaskProgress:
				progs++
			}
		}
		if !slices.Equal(got, published) {
			t.Fatalf("got %d lifecycle events, want all %d in publish order", len(got), len(published))
		}
		if logs != 1 || dropped != 599 || progs != 1 {
			t.Fatalf("logs %d (+%d dropped), progress %d; want 1 (+599), 1", logs, dropped, progs)
		}
	})
}

// Rules: events of one task arrive in publish order; Seq increases
// strictly. Many goroutines publish while the subscriber reads, on the real
// clock.
func TestOrderAndSeqUnderConcurrentPublishers(t *testing.T) {
	bus := event.NewBus(event.BusOptions{})
	defer bus.Close()
	sub := bus.Subscribe(event.SubscribeOptions{Interval: time.Millisecond, MaxLogLines: 1 << 20})
	defer sub.Close()

	const producers, each = 8, 2000
	var wg sync.WaitGroup
	for p := range producers {
		wg.Go(func() {
			task := "p" + strconv.Itoa(p)
			bus.Publish(life(event.TaskStarted, task))
			for i := range each {
				bus.Publish(logLine(event.TaskLog, task, strconv.Itoa(i)))
				bus.Publish(progress(task, int64(i)))
			}
			bus.Publish(life(event.TaskFinished, task))
		})
	}

	var lastSeq uint64
	nextLine := map[string]int{}
	lastProgress := map[string]int64{}
	started := map[string]bool{}
	finished := 0
	timeout := time.After(time.Minute)
	for finished < producers {
		var b []event.Event
		select {
		case b = <-sub.C():
		case <-timeout:
			t.Fatalf("timed out with %d of %d tasks finished", finished, producers)
		}
		if len(b) == 0 {
			t.Fatal("empty batch")
		}
		for _, e := range b {
			if e.Seq <= lastSeq {
				t.Fatalf("Seq %d after %d", e.Seq, lastSeq)
			}
			lastSeq = e.Seq
			switch e.Kind {
			case event.TaskStarted:
				started[e.TaskID] = true
			case event.TaskLog:
				if !started[e.TaskID] {
					t.Fatalf("%s: log before started", e.TaskID)
				}
				if want := strconv.Itoa(nextLine[e.TaskID]); e.Log.Text != want {
					t.Fatalf("%s: line %q, want %q", e.TaskID, e.Log.Text, want)
				}
				nextLine[e.TaskID]++
			case event.TaskProgress:
				if e.Progress.Items < lastProgress[e.TaskID] {
					t.Fatalf("%s: progress %d after %d", e.TaskID, e.Progress.Items, lastProgress[e.TaskID])
				}
				lastProgress[e.TaskID] = e.Progress.Items
			case event.TaskFinished:
				if nextLine[e.TaskID] != each || lastProgress[e.TaskID] != each-1 {
					t.Fatalf("%s finished after %d lines, progress %d", e.TaskID, nextLine[e.TaskID], lastProgress[e.TaskID])
				}
				finished++
			}
		}
	}
	wg.Wait()
}

// Acceptance: a slow subscriber does not block the publisher, and a closed
// subscription does not affect it. Rule (NewBus): a batch waiting for a slow
// subscriber is not updated; newer events go into the next batch.
func TestSlowSubscriberDoesNotBlockPublisher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		slow := bus.Subscribe(event.SubscribeOptions{MaxLogLines: 10})
		fast := bus.Subscribe(event.SubscribeOptions{})
		defer fast.Close()

		bus.Publish(progress("a", 1))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, fast), "task.progress a 1")
		// slow does not read: its goroutine holds the batch above.

		const n = 100_000
		for i := 2; i <= n; i++ {
			bus.Publish(progress("t"+strconv.Itoa(i%10), int64(i)))
			bus.Publish(logLine(event.TaskLog, "a", "x"))
		}
		bus.Publish(progress("a", n+1))
		step(clk, 100*time.Millisecond)

		count := func(b []event.Event) (progs, logs, dropped int) {
			for _, e := range b {
				switch e.Kind {
				case event.TaskProgress:
					progs++
				case event.TaskLog:
					logs++
					dropped += e.Dropped
				}
			}
			return
		}
		if p, l, d := count(ready(t, fast)); p != 11 || l != 500 || d != n-1-500 {
			t.Fatalf("fast: %d progress, %d lines +%d dropped; want 11, 500 +%d", p, l, d, n-1-500)
		}
		want(t, ready(t, slow), "task.progress a 1")
		none(t, slow) // the next batch waits a whole interval after that one
		step(clk, 100*time.Millisecond)
		if p, l, d := count(ready(t, slow)); p != 11 || l != 10 || d != n-1-10 {
			t.Fatalf("slow: %d progress, %d lines +%d dropped; want 11, 10 +%d", p, l, d, n-1-10)
		}

		slow.Close()
		isClosed(t, slow)
		bus.Publish(life(event.TaskFinished, "a"))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, fast), "task.finished a")
	})
}

// Rule: Close stops a subscription, at once, even while its goroutine waits
// for the subscriber; it is safe to call more than once.
func TestSubscriptionClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		sub := bus.Subscribe(event.SubscribeOptions{})
		other := bus.Subscribe(event.SubscribeOptions{})
		defer other.Close()

		bus.Publish(life(event.TaskStarted, "a"))
		step(clk, 100*time.Millisecond) // both goroutines now wait to send
		sub.Close()
		isClosed(t, sub)
		sub.Close()

		bus.Publish(life(event.TaskFinished, "a"))
		want(t, ready(t, other), "task.started a")
		step(clk, 100*time.Millisecond)
		want(t, ready(t, other), "task.finished a")
	})
}

// Rules: Bus.Close closes every subscription after delivering what is
// pending (without waiting for the interval); C is closed when the bus
// closes; no goroutine outlives Close (synctest.Test fails if one does).
func TestBusCloseDeliversPendingAndExits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		a := bus.Subscribe(event.SubscribeOptions{})
		b := bus.Subscribe(event.SubscribeOptions{})
		quiet := bus.Subscribe(event.SubscribeOptions{Filter: func(event.Event) bool { return false }})
		bus.Publish(life(event.TaskStarted, "x"))
		bus.Publish(progress("x", 7))

		closed := make(chan struct{})
		go func() {
			bus.Close()
			close(closed)
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Fatal("Close returned before the subscribers took their last batch")
		default:
		}
		want(t, ready(t, a), "task.started x", "task.progress x 7")
		want(t, ready(t, b), "task.started x", "task.progress x 7")
		<-closed
		isClosed(t, a)
		isClosed(t, b)
		isClosed(t, quiet)

		// After Close: Publish does nothing, Subscribe returns a closed
		// subscription, and every Close is safe.
		bus.Publish(life(event.TaskStarted, "y"))
		late := bus.Subscribe(event.SubscribeOptions{})
		isClosed(t, late)
		late.Close()
		a.Close()
		bus.Close()
	})
}

// gateClock is a fakeClock whose NewTimer waits until the test opens the
// gate, so a test can hold a delivery goroutine at a known point.
type gateClock struct {
	*fakeClock
	entered chan struct{} // gets a token when NewTimer is called
	open    chan struct{} // NewTimer returns once this is closed
}

func (c *gateClock) NewTimer(d time.Duration) event.Timer {
	c.entered <- struct{}{}
	<-c.open
	return c.fakeClock.NewTimer(d)
}

// Rule: no goroutine outlives Bus.Close, also when a subscription is being
// closed at the same time: Close waits for its goroutine too.
func TestBusCloseWaitsForClosingSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := &gateClock{fakeClock: newFakeClock(), entered: make(chan struct{}, 1), open: make(chan struct{})}
		bus := event.NewBus(event.BusOptions{Clock: clk})
		sub := bus.Subscribe(event.SubscribeOptions{})
		bus.Publish(life(event.TaskStarted, "a"))
		<-clk.entered // the delivery goroutine is about to wait for the interval

		subClosed, busClosed := make(chan struct{}), make(chan struct{})
		go func() {
			sub.Close()
			close(subClosed)
		}()
		synctest.Wait() // sub no longer gets events; its goroutine still runs
		go func() {
			bus.Close()
			close(busClosed)
		}()
		synctest.Wait()
		select {
		case <-busClosed:
			t.Fatal("Bus.Close returned while a delivery goroutine was still running")
		default:
		}
		close(clk.open)
		<-busClosed
		<-subClosed
	})
}

// Rule: Filter receives every event before coalescing and keeps those it
// returns true for.
func TestFilterRunsBeforeCoalescing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		calls := 0
		sub := bus.Subscribe(event.SubscribeOptions{Filter: func(e event.Event) bool {
			calls++
			return e.TaskID == "a" && (e.Kind != event.TaskProgress || e.Progress.Items%2 == 0)
		}})
		defer sub.Close()

		for i := range 5 {
			bus.Publish(progress("a", int64(i+1)))
		}
		for i := range 3 {
			bus.Publish(progress("b", int64(i+1)))
		}
		bus.Publish(life(event.TaskStarted, "a"))
		step(clk, 100*time.Millisecond)
		want(t, ready(t, sub), "task.progress a 4", "task.started a")
		if calls != 9 {
			t.Fatalf("Filter saw %d events, want all 9", calls)
		}
	})
}

// Rules: Seq is assigned by the bus; Time is stamped when the publisher
// left it zero; events are plain JSON-serializable values.
func TestSeqTimeAndJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		sub := bus.Subscribe(event.SubscribeOptions{})
		defer sub.Close()

		at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		bus.Publish(event.Event{Seq: 999, Kind: event.TaskStarted, TaskID: "a", ParentID: "p", Name: "Install"})
		bus.Publish(event.Event{Kind: event.TaskFailed, TaskID: "a", Time: at, Stage: "assets",
			Progress: event.Progress{Items: 1, ItemsTotal: 2, Bytes: 3, BytesTotal: 4, BytesPerSec: 5},
			Err:      &event.ErrorInfo{Code: "download.checksum", Message: "bad", Retryable: true}})
		bus.Publish(logLine(event.GameLog, "g", "Stopping!"))
		step(clk, 100*time.Millisecond)
		b := ready(t, sub)
		if b[0].Seq != 1 || b[1].Seq != 2 || b[2].Seq != 3 {
			t.Fatalf("Seq %d %d %d, want 1 2 3", b[0].Seq, b[1].Seq, b[2].Seq)
		}
		if !b[0].Time.Equal(t0) || !b[1].Time.Equal(at) {
			t.Fatalf("Time %v, %v; want %v (stamped), %v (kept)", b[0].Time, b[1].Time, t0, at)
		}

		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		var back []event.Event
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatal(err)
		}
		again, err := json.Marshal(back)
		if err != nil || !bytes.Equal(again, data) {
			t.Fatalf("JSON round trip changed the batch:\n%s\n%s", data, again)
		}
	})
}

// Rule: events are plain values a front end may keep. The bus copies what
// Log and Err point to: a producer may reuse them once Publish returns, an
// event a Filter kept does not change afterwards, and a subscriber that
// changes its batch changes nobody else's.
func TestPayloadsAreCopied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := newFakeClock()
		bus := event.NewBus(event.BusOptions{Clock: clk})
		defer bus.Close()
		var kept []event.Event
		s1 := bus.Subscribe(event.SubscribeOptions{Filter: func(e event.Event) bool {
			kept = append(kept, e)
			return true
		}})
		defer s1.Close()
		s2 := bus.Subscribe(event.SubscribeOptions{})
		defer s2.Close()

		line := &event.LogLine{Level: event.Info, Source: "test", Text: "first"}
		info := &event.ErrorInfo{Code: "x.first", Message: "first"}
		bus.Publish(event.Event{Kind: event.TaskLog, TaskID: "a", Log: line})
		bus.Publish(event.Event{Kind: event.TaskFailed, TaskID: "a", Err: info})
		line.Text = "reused"
		info.Code, info.Message = "x.reused", "reused"

		step(clk, 100*time.Millisecond)
		b1, b2 := ready(t, s1), ready(t, s2)
		for _, b := range [][]event.Event{kept, b1, b2} {
			if b[0].Log.Text != "first" || b[1].Err.Code != "x.first" || b[1].Err.Message != "first" {
				t.Fatalf("the producer's reuse changed a kept or pending event: %q, %+v", b[0].Log.Text, *b[1].Err)
			}
		}
		b1[0].Log.Text = "changed"
		b1[1].Err.Message = "changed"
		for _, b := range [][]event.Event{kept, b2} {
			if b[0].Log.Text != "first" || b[1].Err.Message != "first" {
				t.Fatalf("one subscriber's change reached another event: %q, %+v", b[0].Log.Text, *b[1].Err)
			}
		}
	})
}

func TestKindLifecycle(t *testing.T) {
	lifecycle := map[event.Kind]bool{
		event.TaskStarted: true, event.TaskProgress: false, event.TaskLog: false,
		event.TaskFinished: true, event.TaskFailed: true, event.TaskCancelled: true,
		event.GameStarted: true, event.GameLog: false, event.GameExited: true,
	}
	for k, want := range lifecycle {
		if k.Lifecycle() != want {
			t.Errorf("%s.Lifecycle() = %v, want %v", k, !want, want)
		}
	}
	event.Discard.Publish(event.Event{Kind: event.TaskStarted}) // drops, does not panic
}
