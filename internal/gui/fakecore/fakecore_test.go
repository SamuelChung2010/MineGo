package fakecore

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func collectUntil(t *testing.T, sub event.Subscription, stop func([]event.Event) bool) []event.Event {
	t.Helper()
	var all []event.Event
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case batch, ok := <-sub.C():
			if !ok {
				return all
			}
			all = append(all, batch...)
			if stop(all) {
				return all
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for expected events; got %+v", all)
		}
	}
}

func hasKind(evs []event.Event, kind event.Kind) bool {
	for _, e := range evs {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

func TestInstallSuccess(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	t.Cleanup(sub.Close)

	id := fc.Install("1.12.2")
	if !fc.Step(id) {
		t.Fatal("expected first install step to run")
	}
	if tasks := fc.Tasks(); len(tasks) != 1 || tasks[0].Stage != "download" {
		t.Fatalf("stage after step 1 = %+v, want download", tasks)
	}
	for fc.Step(id) {
	}

	evs := collectUntil(t, sub, func(all []event.Event) bool {
		return hasKind(all, event.TaskFinished)
	})
	if evs[0].Kind != event.TaskStarted || evs[0].Stage != "plan" {
		t.Errorf("first event = %s (stage %q), want task.started (plan)", evs[0].Kind, evs[0].Stage)
	}
	if evs[len(evs)-1].Kind != event.TaskFinished || evs[len(evs)-1].Stage != "post-process" {
		t.Errorf("last event = %s (stage %q), want task.finished (post-process)", evs[len(evs)-1].Kind, evs[len(evs)-1].Stage)
	}

	var lastSeq uint64
	for _, e := range evs {
		if e.Seq <= lastSeq {
			t.Errorf("non-increasing seq %d after %d", e.Seq, lastSeq)
		}
		lastSeq = e.Seq
	}

	vl, err := fc.Versions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, iv := range vl.Installed {
		if iv.ID == "1.12.2" && iv.Complete {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("1.12.2 not marked installed: %+v", vl.Installed)
	}

	insts, err := fc.Instances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	foundInst := false
	for _, in := range insts {
		if in.VersionID == "1.12.2" {
			foundInst = true
			break
		}
	}
	if !foundInst {
		t.Errorf("instance for 1.12.2 not created: %+v", insts)
	}
}

func TestInstallFailure(t *testing.T) {
	fc := New(Options{
		ManualStep: true,
		FailVersions: map[string]*event.ErrorInfo{
			"25w13a": {Code: "download.checksum", Message: "checksum mismatch", Retryable: true},
		},
	})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	t.Cleanup(sub.Close)

	id := fc.Install("25w13a")
	for fc.Step(id) {
	}

	evs := collectUntil(t, sub, func(all []event.Event) bool {
		return hasKind(all, event.TaskFailed)
	})
	last := evs[len(evs)-1]
	if last.Kind != event.TaskFailed {
		t.Fatalf("last event = %s, want task.failed", last.Kind)
	}
	if last.Err == nil || last.Err.Code != "download.checksum" || last.Err.Message != "checksum mismatch" {
		t.Errorf("unexpected error info: %+v", last.Err)
	}

	vl, err := fc.Versions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, iv := range vl.Installed {
		if iv.ID == "25w13a" {
			t.Fatalf("failed version should not be installed: %+v", iv)
		}
	}
}

func TestInstallCancel(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	t.Cleanup(sub.Close)

	id := fc.Install("25w14a")
	if !fc.Step(id) {
		t.Fatal("expected first step to run")
	}
	if !fc.Cancel(id) {
		t.Fatal("expected Cancel to return true")
	}
	if fc.Cancel(id) {
		t.Fatal("expected second Cancel to return false")
	}
	if fc.Step(id) {
		t.Fatal("cancelled task should not advance")
	}

	evs := collectUntil(t, sub, func(all []event.Event) bool {
		return hasKind(all, event.TaskCancelled)
	})
	if evs[len(evs)-1].Kind != event.TaskCancelled {
		t.Fatalf("last event = %s, want task.cancelled", evs[len(evs)-1].Kind)
	}
	tasks := fc.Tasks()
	if len(tasks) != 1 || tasks[0].State != task.Cancelled {
		t.Errorf("unexpected tasks snapshot: %+v", tasks)
	}
}

func TestLaunchLifecycleAndFailure(t *testing.T) {
	fc := New(Options{
		ManualStep: true,
		FailInstances: map[string]*event.ErrorInfo{
			"inst-1.20.1": {Code: "java.unavailable", Message: "Java 17 not found"},
		},
	})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	t.Cleanup(sub.Close)

	okID := fc.Launch("inst-1.21.4")
	if !fc.Step(okID) {
		t.Fatal("expected first launch step to run")
	}
	if tasks := fc.Tasks(); len(tasks) != 1 || tasks[0].Stage != "download" {
		t.Fatalf("launch stage after step 1 = %+v, want download", tasks)
	}
	for fc.Step(okID) {
	}

	evs := collectUntil(t, sub, func(all []event.Event) bool {
		return hasKind(all, event.TaskFinished)
	})
	var sawStarted, sawLog, sawExited, sawFinished, sawPlan, sawLaunch bool
	for _, e := range evs {
		switch e.Stage {
		case "plan":
			sawPlan = true
		case "launch":
			sawLaunch = true
		}
		switch e.Kind {
		case event.GameStarted:
			sawStarted = true
		case event.GameLog:
			sawLog = e.Log != nil && e.Log.Text != ""
		case event.GameExited:
			sawExited = true
		case event.TaskFinished:
			sawFinished = true
		}
	}
	if !sawStarted || !sawLog || !sawExited || !sawFinished {
		t.Fatalf("missing launch lifecycle events: started=%v log=%v exited=%v finished=%v", sawStarted, sawLog, sawExited, sawFinished)
	}
	if !sawPlan || !sawLaunch {
		t.Fatalf("missing launch stages: plan=%v launch=%v", sawPlan, sawLaunch)
	}

	failID := fc.Launch("inst-1.20.1")
	for fc.Step(failID) {
	}
	failEvs := collectUntil(t, sub, func(all []event.Event) bool {
		return hasKind(all, event.TaskFailed)
	})
	last := failEvs[len(failEvs)-1]
	if last.Kind != event.TaskFailed || last.Stage != "java" || last.Err == nil || last.Err.Code != "java.unavailable" {
		t.Fatalf("expected java.unavailable failure at java stage, got %+v", last)
	}
}

func TestSettingsValidationAndInvalidManualProxyURL(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	st, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}

	// Empty, unparseable, unsupported scheme, and hostless manual proxy URLs must all fail.
	badURLs := []string{
		"",
		"not-a-url",
		"ftp://127.0.0.1:7897",
		"http://",
		"://broken",
	}
	for _, raw := range badURLs {
		bad := st
		bad.Network.ProxyMode = netx.ProxyManual
		bad.Network.ProxyURL = raw
		if err := fc.SaveSettings(bad); err == nil {
			t.Errorf("SaveSettings(%q) succeeded, want error", raw)
		}
	}

	// Valid HTTP and SOCKS5 proxy URLs must succeed.
	for _, valid := range []string{"http://127.0.0.1:7897", "socks5://127.0.0.1:1080"} {
		ok := st
		ok.Network.ProxyMode = netx.ProxyManual
		ok.Network.ProxyURL = valid
		ok.MaxMemoryMB = 8192
		ok.OfflineName = "Alex"
		if err := fc.SaveSettings(ok); err != nil {
			t.Fatalf("SaveSettings(%q) failed: %v", valid, err)
		}
		got, err := fc.Settings()
		if err != nil {
			t.Fatal(err)
		}
		if got.MaxMemoryMB != 8192 || got.OfflineName != "Alex" || got.Network.ProxyURL != valid {
			t.Errorf("settings mismatch: %+v", got)
		}
	}
}

// Slow subscribers must never lose terminal lifecycle events even when
// hundreds of events accumulate before the subscriber reads from C().
func TestSlowSubscriberPreservesLifecycleEvents(t *testing.T) {
	fc := New(Options{
		ManualStep: true,
		FailVersions: map[string]*event.ErrorInfo{
			"25w13a": {Code: "download.checksum", Message: "checksum mismatch"},
		},
	})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
	t.Cleanup(sub.Close)

	// Publish far more than 64 batches without reading sub.C() at all.
	const totalTasks = 30
	wantTerminal := make(map[string]event.Kind, totalTasks)
	for i := range totalTasks {
		switch i % 3 {
		case 0:
			id := fc.Install("1.12.2")
			wantTerminal[string(id)] = event.TaskFinished
			for fc.Step(id) {
			}
		case 1:
			id := fc.Install("25w13a")
			wantTerminal[string(id)] = event.TaskFailed
			for fc.Step(id) {
			}
		case 2:
			id := fc.Install("25w14a")
			wantTerminal[string(id)] = event.TaskCancelled
			fc.Step(id)
			fc.Cancel(id)
		}
	}

	// Now drain from the slow subscriber and verify every terminal event arrived in order.
	gotTerminal := make(map[string]event.Kind, totalTasks)
	evs := collectUntil(t, sub, func(all []event.Event) bool {
		for _, e := range all {
			if e.Kind == event.TaskFinished || e.Kind == event.TaskFailed || e.Kind == event.TaskCancelled {
				gotTerminal[e.TaskID] = e.Kind
			}
		}
		return len(gotTerminal) == totalTasks
	})

	var lastSeq uint64
	for _, e := range evs {
		if e.Seq <= lastSeq {
			t.Fatalf("out-of-order seq %d after %d", e.Seq, lastSeq)
		}
		lastSeq = e.Seq
	}
	for id, want := range wantTerminal {
		if got := gotTerminal[id]; got != want {
			t.Errorf("task %s terminal event = %q, want %q", id, got, want)
		}
	}
}

// Re-review #4: Coalescing interleaved progress events across tasks must keep
// event Seq strictly increasing in the delivered batch.
func TestInterleavedProgressKeepsStrictSeqOrder(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{Interval: 80 * time.Millisecond})
	t.Cleanup(sub.Close)

	// Interleave: A start, A progress #1, B start, A progress #2 — all within one interval.
	idA := fc.Install("1.12.2")
	fc.Step(idA) // A progress #1
	idB := fc.Install("1.19.4")
	fc.Step(idA) // A progress #2 (coalesces A progress #1, newer Seq than B start)
	_ = idB

	evs := collectUntil(t, sub, func(all []event.Event) bool {
		var sawBStart, sawAProgress2 bool
		for _, e := range all {
			if e.TaskID == string(idB) && e.Kind == event.TaskStarted {
				sawBStart = true
			}
			if e.TaskID == string(idA) && e.Kind == event.TaskProgress && e.Progress.Items == 2 {
				sawAProgress2 = true
			}
		}
		return sawBStart && sawAProgress2
	})

	var lastSeq uint64
	for _, e := range evs {
		if e.Seq <= lastSeq {
			t.Fatalf("event Seq regressed: %d after %d in %+v", e.Seq, lastSeq, evs)
		}
		lastSeq = e.Seq
	}
}

// Re-review #5: Subscribe must honor SubscribeOptions.Interval for batch pacing.
func TestSubscribeIntervalPacing(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	const interval = 200 * time.Millisecond
	sub := fc.Subscribe(event.SubscribeOptions{Interval: interval})
	t.Cleanup(sub.Close)

	fc.Install("1.12.2")

	// Must not deliver immediately before the requested interval has elapsed.
	early := time.NewTimer(80 * time.Millisecond)
	defer early.Stop()
	select {
	case batch := <-sub.C():
		t.Fatalf("received batch before Interval (%v): %+v", interval, batch)
	case <-early.C:
	}

	// Must deliver once the interval elapses.
	wait := time.NewTimer(500 * time.Millisecond)
	defer wait.Stop()
	select {
	case batch, ok := <-sub.C():
		if !ok || len(batch) == 0 {
			t.Fatalf("expected non-empty batch after Interval, got ok=%v batch=%+v", ok, batch)
		}
	case <-wait.C:
		t.Fatal("timed out waiting for paced batch")
	}
}

func TestConcurrentAccess(t *testing.T) {
	fc := New(Options{ManualStep: true})
	defer fc.Close()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sub := fc.Subscribe(event.SubscribeOptions{Interval: time.Millisecond})
			defer sub.Close()
			id := fc.Install("1.19.4")
			fc.Step(id)
			fc.Cancel(id)
			_, _ = fc.Versions(context.Background())
			_, _ = fc.Instances(context.Background())
			_ = fc.Tasks()
		}()
	}
	wg.Wait()
}
