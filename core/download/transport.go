package download

import (
	"container/list"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type largeFileKey struct{}

// Limit each actual HTTP hop, including redirects. Hold the slot until
// the response body closes, and never charge queue time as a network stall.
type transport struct {
	next   http.RoundTripper
	opts   Options
	mu     sync.Mutex
	hosts  map[string]int
	busy   int
	queues [2]list.List
	turn   int
}

func newTransport(next http.RoundTripper, opts Options) *transport {
	if next == nil {
		next = http.DefaultTransport
	}
	return &transport{next: next, opts: opts, hosts: make(map[string]int)}
}

type waiter struct {
	host  string
	ready chan struct{}
}

// Alternate small and large files when both are runnable. Bypass saturated
// hosts so they cannot occupy slots needed by an unrelated source.
func (t *transport) dispatch() {
	for t.busy < t.opts.Concurrency {
		var chosen *waiter
		for k := range 2 {
			i := (t.turn + k) % 2
			q := &t.queues[i]
			for el := q.Front(); el != nil; el = el.Next() {
				w := el.Value.(*waiter)
				if t.hosts[w.host] >= t.opts.PerHost {
					continue
				}
				chosen = w
				q.Remove(el)
				t.turn = 1 - i
				break
			}
			if chosen != nil {
				break
			}
		}
		if chosen == nil {
			return
		}
		t.busy++
		t.hosts[chosen.host]++
		close(chosen.ready)
	}
}

func (t *transport) acquire(ctx context.Context, host string) error {
	i := 0
	if large, _ := ctx.Value(largeFileKey{}).(bool); large {
		i = 1
	}
	w := &waiter{host, make(chan struct{})}
	t.mu.Lock()
	el := t.queues[i].PushBack(w)
	t.dispatch()
	t.mu.Unlock()
	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		t.mu.Lock()
		select {
		case <-w.ready:
			t.releaseLocked(host)
		default:
			t.queues[i].Remove(el)
		}
		t.mu.Unlock()
		return ctx.Err()
	}
}

func (t *transport) releaseLocked(host string) {
	t.busy--
	t.hosts[host]--
	if t.hosts[host] == 0 {
		delete(t.hosts, host)
	}
	t.dispatch()
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(strings.TrimSuffix(req.URL.Hostname(), "."))
	if err := t.acquire(req.Context(), host); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	done := sync.OnceFunc(func() {
		cancel(nil)
		t.mu.Lock()
		defer t.mu.Unlock()
		t.releaseLocked(host)
	})
	b := &watchedBody{ctx: ctx, done: done, activity: make(chan struct{}, 1)}
	go b.watch(cancel, t.opts)
	resp, err := t.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cause := context.Cause(ctx)
		done()
		if cause != nil {
			return nil, cause
		}
		return nil, err
	}
	b.ReadCloser = resp.Body
	resp.Body = b
	return resp, nil
}

type watchedBody struct {
	io.ReadCloser
	ctx      context.Context
	done     func()
	activity chan struct{}
	bytes    atomic.Int64
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.bytes.Add(int64(n))
		select {
		case b.activity <- struct{}{}:
		default:
		}
	}
	if cause := context.Cause(b.ctx); cause != nil {
		return n, cause
	}
	return n, err
}

func (b *watchedBody) Close() error {
	defer b.done()
	return b.ReadCloser.Close()
}

func (b *watchedBody) watch(cancel context.CancelCauseFunc, opts Options) {
	idle := time.NewTimer(opts.StallTimeout)
	defer idle.Stop()
	var ticks <-chan time.Time
	if opts.MinBytesPerSecond > 0 {
		speed := time.NewTicker(opts.StallTimeout)
		defer speed.Stop()
		ticks = speed.C
	}
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-b.activity:
			idle.Reset(opts.StallTimeout)
		case <-idle.C:
			cancel(failure{"download.stall", true, errors.New("download stalled")})
			return
		case <-ticks:
			if float64(b.bytes.Swap(0))/opts.StallTimeout.Seconds() < float64(opts.MinBytesPerSecond) {
				cancel(failure{"download.slow", true, errors.New("below minimum download speed")})
				return
			}
		}
	}
}
