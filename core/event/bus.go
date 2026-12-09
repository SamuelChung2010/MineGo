package event

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

// Defaults of SubscribeOptions.
const (
	defaultInterval    = 100 * time.Millisecond
	defaultMaxLogLines = 500
)

// BusOptions configure a Bus made by NewBus.
type BusOptions struct {
	// Clock stamps events and paces subscriptions. Nil means SystemClock.
	Clock Clock
}

// NewBus returns a Bus that follows the rules of the package comment.
//
// Publish assigns Seq (always) and Time (when it is zero), then adds the
// event to the pending batch of every subscription: it never waits for a
// subscriber. A subscriber that stops reading therefore costs memory, not
// time, and that memory is bounded per task: one progress event, at most
// MaxLogLines log lines, and its lifecycle events. A batch handed to a slow
// subscriber is not updated; newer events go into the next batch.
//
// A subscription's first batch is sent as soon as an event is pending and
// Interval has passed since Subscribe; each later batch waits until Interval
// has passed since the previous one was received.
//
// Filter runs while the bus is locked, so it must not call the bus (or
// anything that publishes). Subscribers must treat the LogLine and ErrorInfo
// an event points to as read-only: subscriptions share them.
//
// Close sends every subscription its pending events at once, closes its
// channel and returns when each subscription's goroutine has exited: it
// blocks until every subscriber has received its last batch or closed its
// subscription. After Close, Publish does nothing and Subscribe returns a
// subscription whose channel is closed.
func NewBus(opts BusOptions) Bus {
	clock := opts.Clock
	if clock == nil {
		clock = SystemClock{}
	}
	return &bus{
		clock:   clock,
		closing: make(chan struct{}),
		subs:    make(map[*subscription]struct{}),
	}
}

type bus struct {
	clock   Clock
	closing chan struct{} // closed by Close

	mu     sync.Mutex
	seq    uint64
	closed bool
	subs   map[*subscription]struct{}
}

func (b *bus) Publish(e Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.seq++
	e.Seq = b.seq
	if e.Time.IsZero() {
		e.Time = b.clock.Now()
	}
	for s := range b.subs {
		s.add(e)
	}
}

func (b *bus) Subscribe(opts SubscribeOptions) Subscription {
	s := &subscription{
		bus:      b,
		interval: opts.Interval,
		maxLogs:  opts.MaxLogLines,
		filter:   opts.Filter,
		out:      make(chan []Event),
		wake:     make(chan struct{}, 1),
		done:     make(chan struct{}),
		exited:   make(chan struct{}),
		progress: make(map[string]Event),
		logs:     make(map[string]int),
		lastLog:  make(map[string]int),
	}
	if s.interval <= 0 {
		s.interval = defaultInterval
	}
	if s.maxLogs <= 0 {
		s.maxLogs = defaultMaxLogLines
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(s.out)
		close(s.exited)
		return s
	}
	s.last = b.clock.Now()
	b.subs[s] = struct{}{}
	go s.run()
	return s
}

func (b *bus) Close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		close(b.closing)
	}
	subs := make([]*subscription, 0, len(b.subs))
	for s := range b.subs {
		subs = append(subs, s)
	}
	b.mu.Unlock()
	for _, s := range subs {
		<-s.exited
	}
}

type subscription struct {
	bus      *bus
	interval time.Duration
	maxLogs  int
	filter   func(Event) bool
	out      chan []Event
	wake     chan struct{} // gets a token when the pending batch becomes non-empty
	done     chan struct{} // closed by Close
	exited   chan struct{} // closed when run returns
	once     sync.Once
	last     time.Time // when the previous batch was received (or Subscribe); run only

	// The pending batch, guarded by bus.mu.
	events   []Event          // every pending event but progress, in Seq order
	progress map[string]Event // the latest pending TaskProgress of each task
	logs     map[string]int   // log lines kept per task
	lastLog  map[string]int   // index in events of each task's last kept log line
}

func (s *subscription) C() <-chan []Event { return s.out }

func (s *subscription) Close() {
	s.once.Do(func() {
		s.bus.mu.Lock()
		delete(s.bus.subs, s)
		s.bus.mu.Unlock()
		close(s.done)
	})
	<-s.exited
}

// add puts e into the pending batch. The caller holds bus.mu.
func (s *subscription) add(e Event) {
	if s.filter != nil && !s.filter(e) {
		return
	}
	wasEmpty := len(s.events) == 0 && len(s.progress) == 0
	switch e.Kind {
	case TaskProgress:
		s.progress[e.TaskID] = e
	case TaskLog, GameLog:
		if s.logs[e.TaskID] >= s.maxLogs {
			s.events[s.lastLog[e.TaskID]].Dropped += 1 + e.Dropped
			return
		}
		s.logs[e.TaskID]++
		s.lastLog[e.TaskID] = len(s.events)
		s.events = append(s.events, e)
	default: // lifecycle and unknown kinds: never coalesced or dropped
		s.events = append(s.events, e)
	}
	if wasEmpty {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

func (s *subscription) emptyLocked() bool { return len(s.events) == 0 && len(s.progress) == 0 }

// take empties the pending batch and returns it in Seq order.
func (s *subscription) take() []Event {
	s.bus.mu.Lock()
	events := s.events
	progress := make([]Event, 0, len(s.progress))
	for _, e := range s.progress {
		progress = append(progress, e)
	}
	s.events = nil
	clear(s.progress)
	clear(s.logs)
	clear(s.lastLog)
	s.bus.mu.Unlock()

	if len(progress) == 0 {
		return events
	}
	slices.SortFunc(progress, func(a, b Event) int { return cmp.Compare(a.Seq, b.Seq) })
	batch := make([]Event, 0, len(events)+len(progress))
	for len(events) > 0 || len(progress) > 0 {
		if len(progress) == 0 || len(events) > 0 && events[0].Seq < progress[0].Seq {
			batch = append(batch, events[0])
			events = events[1:]
		} else {
			batch = append(batch, progress[0])
			progress = progress[1:]
		}
	}
	return batch
}

// run delivers the subscription's batches until it or the bus closes.
func (s *subscription) run() {
	defer close(s.exited)
	defer close(s.out)
	clock := s.bus.clock
	for {
		s.bus.mu.Lock()
		empty, closed := s.emptyLocked(), s.bus.closed
		s.bus.mu.Unlock()
		if empty {
			if closed {
				return
			}
			select {
			case <-s.wake:
			case <-s.bus.closing:
			case <-s.done:
				return
			}
			continue
		}
		if !closed {
			if d := s.last.Add(s.interval).Sub(clock.Now()); d > 0 {
				t := clock.NewTimer(d)
				select {
				case <-t.C():
				case <-s.bus.closing:
					t.Stop()
				case <-s.done:
					t.Stop()
					return
				}
			}
		}
		batch := s.take()
		select {
		case s.out <- batch:
			s.last = clock.Now()
		case <-s.done:
			return
		}
	}
}
