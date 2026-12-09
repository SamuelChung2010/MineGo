package event_test

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
)

// t0 is the fake clock's start.
var t0 = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// fakeClock is a Clock that moves only when the test calls Advance. Tests
// run it inside a synctest bubble, where synctest.Wait tells when every
// goroutine is blocked, so they can assert that nothing more will happen
// until the clock moves.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*fakeTimer]struct{}
	asked  []time.Duration // durations passed to NewTimer, in order
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: t0, timers: make(map[*fakeTimer]struct{})}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) NewTimer(d time.Duration) event.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = append(c.asked, d)
	t := &fakeTimer{c: c, at: c.now.Add(d), ch: make(chan time.Time, 1)}
	if d <= 0 {
		t.ch <- c.now
	} else {
		c.timers[t] = struct{}{}
	}
	return t
}

// Advance moves the clock and fires the timers that are due.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for t := range c.timers {
		if !t.at.After(c.now) {
			delete(c.timers, t)
			t.ch <- c.now
		}
	}
}

// lastAsked returns the duration of the newest timer.
func (c *fakeClock) lastAsked() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.asked) == 0 {
		return 0
	}
	return c.asked[len(c.asked)-1]
}

type fakeTimer struct {
	c  *fakeClock
	at time.Time
	ch chan time.Time
}

func (t *fakeTimer) C() <-chan time.Time { return t.ch }

func (t *fakeTimer) Stop() bool {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	_, ok := t.c.timers[t]
	delete(t.c.timers, t)
	return ok
}

// step waits until the bubble is idle, so every goroutine that is going to
// wait for a timer has made it, then advances clk by d and waits until the
// bubble is idle again.
func step(clk *fakeClock, d time.Duration) {
	synctest.Wait()
	clk.Advance(d)
	synctest.Wait()
}

func TestSystemClock(t *testing.T) {
	var c event.SystemClock
	before := time.Now()
	if now := c.Now(); now.Before(before) {
		t.Fatalf("Now() = %v, before %v", now, before)
	}
	if long := c.NewTimer(time.Hour); !long.Stop() {
		t.Error("Stop of a pending timer reported false")
	}
	select {
	case <-c.NewTimer(0).C():
	case <-time.After(10 * time.Second):
		t.Fatal("a zero timer did not fire")
	}
}
