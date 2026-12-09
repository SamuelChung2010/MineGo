package fakecore

import (
	"context"
	"sync"
	"testing"

	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/task"
)

func drainEvents(sub event.Subscription) []event.Event {
	var all []event.Event
	for {
		select {
		case batch, ok := <-sub.C():
			if !ok {
				return all
			}
			all = append(all, batch...)
		default:
			return all
		}
	}
}

func TestInstallSuccess(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	sub := fc.Subscribe(event.SubscribeOptions{})
	t.Cleanup(sub.Close)

	id := fc.Install("1.12.2")
	for fc.Step(id) {
	}

	evs := drainEvents(sub)
	if len(evs) < 5 {
		t.Fatalf("expected at least 5 events, got %d: %+v", len(evs), evs)
	}
	if evs[0].Kind != event.TaskStarted {
		t.Errorf("first event = %s, want task.started", evs[0].Kind)
	}
	if evs[len(evs)-1].Kind != event.TaskFinished {
		t.Errorf("last event = %s, want task.finished", evs[len(evs)-1].Kind)
	}

	var sawSpeed bool
	var lastSeq uint64
	for _, e := range evs {
		if e.Seq <= lastSeq {
			t.Errorf("non-increasing seq %d after %d", e.Seq, lastSeq)
		}
		lastSeq = e.Seq
		if e.Kind == event.TaskProgress && e.Progress.BytesPerSec > 0 {
			sawSpeed = true
		}
	}
	if !sawSpeed {
		t.Error("expected at least one progress event with BytesPerSec > 0")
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

	sub := fc.Subscribe(event.SubscribeOptions{})
	t.Cleanup(sub.Close)

	id := fc.Install("25w13a")
	for fc.Step(id) {
	}

	evs := drainEvents(sub)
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

	sub := fc.Subscribe(event.SubscribeOptions{})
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

	evs := drainEvents(sub)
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

	sub := fc.Subscribe(event.SubscribeOptions{})
	t.Cleanup(sub.Close)

	okID := fc.Launch("inst-1.21.4")
	for fc.Step(okID) {
	}

	evs := drainEvents(sub)
	var sawStarted, sawLog, sawExited, sawFinished bool
	for _, e := range evs {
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

	failID := fc.Launch("inst-1.20.1")
	for fc.Step(failID) {
	}
	failEvs := drainEvents(sub)
	last := failEvs[len(failEvs)-1]
	if last.Kind != event.TaskFailed || last.Err == nil || last.Err.Code != "java.unavailable" {
		t.Fatalf("expected java.unavailable failure, got %+v", last)
	}
}

func TestSettingsValidation(t *testing.T) {
	fc := New(Options{ManualStep: true})
	t.Cleanup(fc.Close)

	st, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	st.Network.ProxyMode = netx.ProxyManual
	st.Network.ProxyURL = ""
	if err := fc.SaveSettings(st); err == nil {
		t.Fatal("expected error for manual proxy without URL")
	}

	st.Network.ProxyURL = "http://127.0.0.1:7897"
	st.MaxMemoryMB = 8192
	st.OfflineName = "Alex"
	if err := fc.SaveSettings(st); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}

	got, err := fc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxMemoryMB != 8192 || got.OfflineName != "Alex" || got.Network.ProxyURL != "http://127.0.0.1:7897" {
		t.Errorf("settings mismatch: %+v", got)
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
			sub := fc.Subscribe(event.SubscribeOptions{})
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
