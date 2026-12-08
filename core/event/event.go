// Package event is Core's outbound stream: the only way Core tells a front
// end (the MyGo GUI, the CLI, a test) what is happening. Front ends never
// poll Core state from their UI thread and never receive callbacks from
// worker goroutines.
//
// Contract (docs/decisions/0004-event-aggregation-and-ui-rate-limit.md):
//
//   - Publish never blocks on a subscriber. Producers (the download engine,
//     installers, the process manager) may publish thousands of events per
//     second from many goroutines.
//   - A Subscription delivers batches, at most one per its Interval
//     (default 100 ms, i.e. 10 Hz). Within a batch, progress events of one
//     task are coalesced to the latest; log lines are kept in order up to a
//     cap, beyond which a single Dropped count is reported; lifecycle events
//     (started, finished, failed, cancelled) are never coalesced or dropped.
//   - Events of one task arrive in publish order; Seq increases strictly.
//   - Events are plain values (JSON-serializable, no pointers into Core
//     state), so a front end may keep them.
//
// The GUI consumes batches on its own goroutine and applies each batch to
// its signals with one ui.Context.Post / mygo.Window.Update call
// (internal/gui), so the main thread runs at most ~10 small updates per
// second however busy the downloads are.
//
// Owner: shared contract. Changes need the coordinator (AGENTS.md §5).
// Implementation of Bus: task "event bus and task manager" (docs/ROADMAP.md).
package event

import "time"

// Kind is the type of an event.
type Kind string

// Event kinds. Lifecycle kinds are never coalesced or dropped.
const (
	TaskStarted   Kind = "task.started"   // lifecycle
	TaskProgress  Kind = "task.progress"  // coalesced per task
	TaskLog       Kind = "task.log"       // batched, capped
	TaskFinished  Kind = "task.finished"  // lifecycle
	TaskFailed    Kind = "task.failed"    // lifecycle
	TaskCancelled Kind = "task.cancelled" // lifecycle

	GameStarted Kind = "game.started" // lifecycle: a game process is running
	GameLog     Kind = "game.log"     // batched, capped
	GameExited  Kind = "game.exited"  // lifecycle: Message holds the exit status
)

// Lifecycle reports whether events of kind k must always be delivered.
func (k Kind) Lifecycle() bool {
	switch k {
	case TaskStarted, TaskFinished, TaskFailed, TaskCancelled, GameStarted, GameExited:
		return true
	}
	return false
}

// Event is one thing that happened in Core.
type Event struct {
	// Seq is assigned by the bus and increases strictly across all events.
	Seq  uint64    `json:"seq"`
	Time time.Time `json:"time"`
	Kind Kind      `json:"kind"`
	// TaskID identifies the task (or the game session) the event belongs to.
	TaskID   string `json:"taskId,omitempty"`
	ParentID string `json:"parentId,omitempty"`
	// Name is the task's human-readable name, set on TaskStarted.
	Name string `json:"name,omitempty"`
	// Stage is what the task is doing now: "assets", "libraries",
	// "java-runtime", "forge-processors", ...
	Stage    string     `json:"stage,omitempty"`
	Progress Progress   `json:"progress"`
	Log      *LogLine   `json:"log,omitempty"`
	Err      *ErrorInfo `json:"error,omitempty"`
	Message  string     `json:"message,omitempty"`
	// Dropped counts log lines of this task that a subscriber's cap dropped
	// since its previous batch.
	Dropped int `json:"dropped,omitempty"`
}

// Progress is a task's progress. Totals are known before work starts
// whenever a plan exists (install plans know every file and its size), so a
// front end can show bytes, not only item counts.
type Progress struct {
	Items       int64 `json:"items"`
	ItemsTotal  int64 `json:"itemsTotal"`
	Bytes       int64 `json:"bytes"`
	BytesTotal  int64 `json:"bytesTotal"`
	BytesPerSec int64 `json:"bytesPerSec"`
}

// Level is the severity of a log line.
type Level int8

// Log levels.
const (
	Debug Level = -4
	Info  Level = 0
	Warn  Level = 4
	Error Level = 8
)

// LogLine is one line of output: from an installer, a Forge processor, a
// Java probe or the game. Core redacts access tokens before publishing.
type LogLine struct {
	Level  Level  `json:"level"`
	Source string `json:"source"` // "installer", "forge-processor", "game", ...
	Text   string `json:"text"`
}

// ErrorInfo is a failure a front end can show and localize: Code is stable
// and machine-readable ("download.checksum", "java.unavailable",
// "account.not-owned", ...), Message is English detail for logs.
type ErrorInfo struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable,omitempty"`
}

// Publisher accepts events. Implementations are safe for concurrent use and
// never block on subscribers.
type Publisher interface {
	Publish(Event)
}

// SubscribeOptions shape a subscription.
type SubscribeOptions struct {
	// Interval is the shortest time between two batches. Zero means 100 ms.
	Interval time.Duration
	// MaxLogLines caps the log lines of one task in one batch. Zero means
	// 500. Lines beyond the cap are counted in Event.Dropped.
	MaxLogLines int
	// Filter, when set, receives every event before coalescing and keeps
	// those it returns true for. It must be fast and must not block.
	Filter func(Event) bool
}

// Subscription delivers batches of events.
type Subscription interface {
	// C returns the channel of batches. It is closed after Close or when
	// the bus closes. A batch is never empty.
	C() <-chan []Event
	// Close stops the subscription. It is safe to call more than once.
	Close()
}

// Bus coalesces published events and delivers them to subscribers.
type Bus interface {
	Publisher
	Subscribe(SubscribeOptions) Subscription
	// Close closes every subscription after delivering what is pending.
	Close()
}

// Discard is a Publisher that drops every event, for tests and tools that
// do not watch progress.
var Discard Publisher = discard{}

type discard struct{}

func (discard) Publish(Event) {}
