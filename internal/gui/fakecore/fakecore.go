// Package fakecore provides an in-memory implementation of core.API for
// developing and testing the MyGo GUI without touching the filesystem, network
// or real game processes.
package fakecore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/platform"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
)

var _ core.API = (*FakeCore)(nil)

// Options configures a FakeCore instance.
type Options struct {
	// ManualStep disables background timers so tests can drive task progress
	// deterministically via Step and StepAll without sleeping.
	ManualStep bool
	// StepInterval is the interval between simulated steps when ManualStep is
	// false. Zero defaults to 250ms.
	StepInterval time.Duration
	// FailVersions maps version IDs whose Install fails partway through to the
	// reported ErrorInfo.
	FailVersions map[string]*event.ErrorInfo
	// FailInstances maps instance IDs whose Launch fails to the reported
	// ErrorInfo.
	FailInstances map[string]*event.ErrorInfo

	InitialSettings  *settings.Settings
	InitialVersions  *core.VersionList
	InitialInstances []instance.Instance
	InitialJavas     []java.Runtime

	// Optional error injections for testing UI error handling.
	VersionsErr     error
	InstancesErr    error
	SettingsErr     error
	SaveSettingsErr error
}

// DemoOptions returns options suitable for running the desktop GUI with
// realistic simulated progress, including one version configured to simulate a
// checksum failure.
func DemoOptions() Options {
	return Options{
		StepInterval: 350 * time.Millisecond,
		FailVersions: map[string]*event.ErrorInfo{
			"25w13a": {
				Code:      "download.checksum",
				Message:   "SHA-1 校验失败（模拟故障）",
				Retryable: true,
			},
		},
	}
}

type simTaskKind int

const (
	kindInstall simTaskKind = iota
	kindLaunch
)

type simTask struct {
	info       task.Info
	kind       simTaskKind
	targetID   string // versionID for install, instanceID for launch
	step       int
	cancelStop chan struct{}
	stopOnce   sync.Once
}

func (t *simTask) stopTimer() {
	if t.cancelStop != nil {
		t.stopOnce.Do(func() { close(t.cancelStop) })
	}
}

type subscription struct {
	parent      *FakeCore
	filter      func(event.Event) bool
	maxLogLines int

	mu        sync.Mutex
	closed    bool
	pending   []event.Event
	logCounts map[string]int

	notify chan struct{}
	stopCh chan struct{}
	done   chan struct{}
	out    chan []event.Event
	once   sync.Once
}

func newSubscription(parent *FakeCore, opts event.SubscribeOptions) *subscription {
	maxLogs := opts.MaxLogLines
	if maxLogs <= 0 {
		maxLogs = 500
	}
	s := &subscription{
		parent:      parent,
		filter:      opts.Filter,
		maxLogLines: maxLogs,
		logCounts:   make(map[string]int),
		notify:      make(chan struct{}, 1),
		stopCh:      make(chan struct{}),
		done:        make(chan struct{}),
		out:         make(chan []event.Event, 1),
	}
	go s.run()
	return s
}

func (s *subscription) C() <-chan []event.Event { return s.out }

func (s *subscription) Close() {
	s.once.Do(func() {
		s.parent.removeSub(s)
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.stopCh)
		<-s.done
	})
}

func (s *subscription) enqueue(events []event.Event) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	added := false
	for _, ev := range events {
		if s.filter != nil && !s.filter(ev) {
			continue
		}
		added = true
		switch {
		case ev.Kind.Lifecycle():
			// Lifecycle events are never coalesced or dropped.
			s.pending = append(s.pending, ev)
		case ev.Kind == event.TaskProgress:
			// Coalesce progress per task only after its latest lifecycle event.
			replaced := false
			for i := len(s.pending) - 1; i >= 0; i-- {
				if s.pending[i].TaskID != ev.TaskID {
					continue
				}
				if s.pending[i].Kind.Lifecycle() {
					break
				}
				if s.pending[i].Kind == event.TaskProgress {
					s.pending[i] = ev
					replaced = true
					break
				}
			}
			if !replaced {
				s.pending = append(s.pending, ev)
			}
		case ev.Kind == event.TaskLog || ev.Kind == event.GameLog:
			if s.logCounts[ev.TaskID] < s.maxLogLines {
				s.logCounts[ev.TaskID]++
				s.pending = append(s.pending, ev)
			} else {
				recorded := false
				for i := len(s.pending) - 1; i >= 0; i-- {
					if s.pending[i].TaskID == ev.TaskID && (s.pending[i].Kind == event.TaskLog || s.pending[i].Kind == event.GameLog) {
						s.pending[i].Dropped++
						recorded = true
						break
					}
				}
				if !recorded {
					ev.Log = nil
					ev.Dropped = 1
					s.pending = append(s.pending, ev)
				}
			}
		default:
			s.pending = append(s.pending, ev)
		}
	}
	s.mu.Unlock()

	if added {
		select {
		case s.notify <- struct{}{}:
		default:
		}
	}
}

func (s *subscription) run() {
	defer close(s.done)
	defer close(s.out)
	for {
		select {
		case <-s.stopCh:
			return
		case <-s.notify:
			for {
				s.mu.Lock()
				if len(s.pending) == 0 {
					s.mu.Unlock()
					break
				}
				batch := s.pending
				s.pending = nil
				clear(s.logCounts)
				s.mu.Unlock()

				select {
				case s.out <- batch:
				case <-s.stopCh:
					return
				}
			}
		}
	}
}

// FakeCore is a thread-safe in-memory double for core.API.
type FakeCore struct {
	mu           sync.Mutex
	opts         Options
	closed       bool
	seq          uint64
	nextID       uint64
	subs         map[*subscription]struct{}
	tasks        []*simTask
	taskIndex    map[task.ID]*simTask
	settings     settings.Settings
	versions     core.VersionList
	instances    []instance.Instance
	javas        []java.Runtime
	failVersions map[string]*event.ErrorInfo
	failInsts    map[string]*event.ErrorInfo
	wg           sync.WaitGroup
}

// New constructs a FakeCore with defaults for any unset Options fields.
func New(opts Options) *FakeCore {
	if opts.StepInterval <= 0 {
		opts.StepInterval = 250 * time.Millisecond
	}

	st := defaultSettings()
	if opts.InitialSettings != nil {
		st = *opts.InitialSettings
	}
	vl := defaultVersionList()
	if opts.InitialVersions != nil {
		vl = cloneVersionList(*opts.InitialVersions)
	}
	insts := defaultInstances()
	if opts.InitialInstances != nil {
		insts = cloneInstances(opts.InitialInstances)
	}
	javas := defaultJavas()
	if opts.InitialJavas != nil {
		javas = slices.Clone(opts.InitialJavas)
	}

	failV := make(map[string]*event.ErrorInfo, len(opts.FailVersions))
	for k, v := range opts.FailVersions {
		if v != nil {
			cp := *v
			failV[k] = &cp
		}
	}
	failI := make(map[string]*event.ErrorInfo, len(opts.FailInstances))
	for k, v := range opts.FailInstances {
		if v != nil {
			cp := *v
			failI[k] = &cp
		}
	}

	return &FakeCore{
		opts:         opts,
		subs:         make(map[*subscription]struct{}),
		taskIndex:    make(map[task.ID]*simTask),
		settings:     st,
		versions:     vl,
		instances:    insts,
		javas:        javas,
		failVersions: failV,
		failInsts:    failI,
	}
}

// Close stops all background task goroutines and closes all subscriptions.
func (f *FakeCore) Close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	for _, t := range f.tasks {
		t.stopTimer()
	}
	subs := make([]*subscription, 0, len(f.subs))
	for s := range f.subs {
		subs = append(subs, s)
	}
	f.mu.Unlock()

	f.wg.Wait()
	for _, s := range subs {
		s.Close()
	}
}

// Subscribe returns a subscription receiving simulated Core event batches.
func (f *FakeCore) Subscribe(opts event.SubscribeOptions) event.Subscription {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		ch := make(chan []event.Event)
		close(ch)
		return closedSub{ch: ch}
	}
	s := newSubscription(f, opts)
	f.subs[s] = struct{}{}
	f.mu.Unlock()
	return s
}

type closedSub struct{ ch <-chan []event.Event }

func (c closedSub) C() <-chan []event.Event { return c.ch }
func (closedSub) Close()                    {}

func (f *FakeCore) removeSub(s *subscription) {
	f.mu.Lock()
	delete(f.subs, s)
	f.mu.Unlock()
}

// publishLocked emits events as a single batch to every subscriber without
// blocking. Lifecycle events are never dropped; progress events are coalesced
// per task when a subscriber falls behind. Caller must hold f.mu.
func (f *FakeCore) publishLocked(events ...event.Event) {
	if len(events) == 0 || f.closed {
		return
	}
	now := time.Now()
	stamped := make([]event.Event, len(events))
	for i, ev := range events {
		f.seq++
		ev.Seq = f.seq
		if ev.Time.IsZero() {
			ev.Time = now
		}
		stamped[i] = ev
	}
	for s := range f.subs {
		s.enqueue(stamped)
	}
}

// Tasks returns a defensive snapshot of all tasks.
func (f *FakeCore) Tasks() []task.Info {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]task.Info, len(f.tasks))
	for i, t := range f.tasks {
		cp := t.info
		if cp.Err != nil {
			errCp := *cp.Err
			cp.Err = &errCp
		}
		out[i] = cp
	}
	return out
}

// Cancel cancels a running task and emits TaskCancelled.
func (f *FakeCore) Cancel(id task.ID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.taskIndex[id]
	if !ok || t.info.State.Done() {
		return false
	}
	t.info.State = task.Cancelled
	t.info.Ended = time.Now()
	t.info.Progress.BytesPerSec = 0
	t.stopTimer()
	f.publishLocked(event.Event{
		Kind:   event.TaskCancelled,
		TaskID: string(t.info.ID),
		Name:   t.info.Name,
		Stage:  t.info.Stage,
	})
	return true
}

// Versions returns a defensive copy of the simulated version list.
func (f *FakeCore) Versions(ctx context.Context) (*core.VersionList, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opts.VersionsErr != nil {
		return nil, f.opts.VersionsErr
	}
	cp := cloneVersionList(f.versions)
	return &cp, nil
}

// Install starts a simulated version installation task.
func (f *FakeCore) Install(versionID string) task.ID {
	f.mu.Lock()
	f.nextID++
	id := task.ID(fmt.Sprintf("install-%d", f.nextID))
	st := &simTask{
		info: task.Info{
			ID:      id,
			Name:    "安装 Minecraft " + versionID,
			Stage:   "准备安装计划",
			State:   task.Running,
			Started: time.Now(),
			Progress: event.Progress{
				ItemsTotal: 4,
				BytesTotal: 120 * 1024 * 1024,
			},
		},
		kind:     kindInstall,
		targetID: versionID,
	}
	f.tasks = append(f.tasks, st)
	f.taskIndex[id] = st
	f.publishLocked(event.Event{
		Kind:     event.TaskStarted,
		TaskID:   string(id),
		Name:     st.info.Name,
		Stage:    st.info.Stage,
		Progress: st.info.Progress,
	})
	shouldAuto := !f.opts.ManualStep && !f.closed
	if shouldAuto {
		st.cancelStop = make(chan struct{})
		f.wg.Add(1)
	}
	f.mu.Unlock()

	if shouldAuto {
		go f.runAuto(st)
	}
	return id
}

// Launch starts a simulated game launch task for instanceID.
func (f *FakeCore) Launch(instanceID string) task.ID {
	f.mu.Lock()
	f.nextID++
	id := task.ID(fmt.Sprintf("launch-%d", f.nextID))
	instName := instanceID
	for _, in := range f.instances {
		if in.ID == instanceID {
			instName = in.Name
			break
		}
	}
	st := &simTask{
		info: task.Info{
			ID:      id,
			Name:    "启动 " + instName,
			Stage:   "准备 Java 运行时",
			State:   task.Running,
			Started: time.Now(),
			Progress: event.Progress{
				ItemsTotal: 3,
				BytesTotal: 60 * 1024 * 1024,
			},
		},
		kind:     kindLaunch,
		targetID: instanceID,
	}
	f.tasks = append(f.tasks, st)
	f.taskIndex[id] = st
	f.publishLocked(event.Event{
		Kind:     event.TaskStarted,
		TaskID:   string(id),
		Name:     st.info.Name,
		Stage:    st.info.Stage,
		Progress: st.info.Progress,
	})
	shouldAuto := !f.opts.ManualStep && !f.closed
	if shouldAuto {
		st.cancelStop = make(chan struct{})
		f.wg.Add(1)
	}
	f.mu.Unlock()

	if shouldAuto {
		go f.runAuto(st)
	}
	return id
}

func (f *FakeCore) runAuto(t *simTask) {
	defer f.wg.Done()
	ticker := time.NewTicker(f.opts.StepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-t.cancelStop:
			return
		case <-ticker.C:
			if !f.Step(t.info.ID) {
				return
			}
		}
	}
}

// Step advances a single running task by one deterministic step. It returns
// true if the task was running and advanced.
func (f *FakeCore) Step(id task.ID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.taskIndex[id]
	if !ok || t.info.State.Done() {
		return false
	}
	t.step++
	switch t.kind {
	case kindInstall:
		f.stepInstallLocked(t)
	case kindLaunch:
		f.stepLaunchLocked(t)
	}
	return true
}

// StepAll advances every currently running task by one step and returns the
// number of tasks advanced.
func (f *FakeCore) StepAll() int {
	f.mu.Lock()
	ids := make([]task.ID, 0, len(f.tasks))
	for _, t := range f.tasks {
		if !t.info.State.Done() {
			ids = append(ids, t.info.ID)
		}
	}
	f.mu.Unlock()

	n := 0
	for _, id := range ids {
		if f.Step(id) {
			n++
		}
	}
	return n
}

func (f *FakeCore) stepInstallLocked(t *simTask) {
	const totalBytes = 120 * 1024 * 1024
	switch t.step {
	case 1:
		t.info.Stage = "下载版本文件"
		t.info.Progress = event.Progress{
			Items:       1,
			ItemsTotal:  4,
			Bytes:       30 * 1024 * 1024,
			BytesTotal:  totalBytes,
			BytesPerSec: 8_500_000,
		}
		f.publishLocked(event.Event{
			Kind:     event.TaskProgress,
			TaskID:   string(t.info.ID),
			Name:     t.info.Name,
			Stage:    t.info.Stage,
			Progress: t.info.Progress,
		})
	case 2:
		if errInfo, fail := f.failVersions[t.targetID]; fail {
			cp := *errInfo
			t.info.Stage = "校验文件"
			t.info.State = task.Failed
			t.info.Ended = time.Now()
			t.info.Err = &cp
			t.info.Progress.BytesPerSec = 0
			t.stopTimer()
			f.publishLocked(event.Event{
				Kind:   event.TaskFailed,
				TaskID: string(t.info.ID),
				Name:   t.info.Name,
				Stage:  t.info.Stage,
				Err:    &cp,
			})
			return
		}
		t.info.Stage = "下载运行库"
		t.info.Progress = event.Progress{
			Items:       2,
			ItemsTotal:  4,
			Bytes:       65 * 1024 * 1024,
			BytesTotal:  totalBytes,
			BytesPerSec: 11_200_000,
		}
		f.publishLocked(event.Event{
			Kind:     event.TaskProgress,
			TaskID:   string(t.info.ID),
			Name:     t.info.Name,
			Stage:    t.info.Stage,
			Progress: t.info.Progress,
		})
	case 3:
		t.info.Stage = "下载资源文件"
		t.info.Progress = event.Progress{
			Items:       3,
			ItemsTotal:  4,
			Bytes:       100 * 1024 * 1024,
			BytesTotal:  totalBytes,
			BytesPerSec: 9_800_000,
		}
		f.publishLocked(event.Event{
			Kind:     event.TaskProgress,
			TaskID:   string(t.info.ID),
			Name:     t.info.Name,
			Stage:    t.info.Stage,
			Progress: t.info.Progress,
		})
	default:
		t.info.Stage = "校验并整理文件"
		t.info.Progress = event.Progress{
			Items:       4,
			ItemsTotal:  4,
			Bytes:       totalBytes,
			BytesTotal:  totalBytes,
			BytesPerSec: 0,
		}
		f.markInstalledLocked(t.targetID)
		t.info.State = task.Succeeded
		t.info.Ended = time.Now()
		t.stopTimer()
		f.publishLocked(
			event.Event{
				Kind:     event.TaskProgress,
				TaskID:   string(t.info.ID),
				Name:     t.info.Name,
				Stage:    t.info.Stage,
				Progress: t.info.Progress,
			},
			event.Event{
				Kind:     event.TaskFinished,
				TaskID:   string(t.info.ID),
				Name:     t.info.Name,
				Stage:    t.info.Stage,
				Progress: t.info.Progress,
			},
		)
	}
}

func (f *FakeCore) markInstalledLocked(versionID string) {
	vType := "release"
	for _, av := range f.versions.Available {
		if av.ID == versionID {
			if av.Type != "" {
				vType = av.Type
			}
			break
		}
	}
	foundInstalled := false
	for i := range f.versions.Installed {
		if f.versions.Installed[i].ID == versionID {
			f.versions.Installed[i].Complete = true
			foundInstalled = true
			break
		}
	}
	if !foundInstalled {
		f.versions.Installed = append(f.versions.Installed, meta.InstalledVersion{
			ID:       versionID,
			Type:     vType,
			Complete: true,
		})
	}

	instID := "inst-" + versionID
	hasInst := false
	for _, in := range f.instances {
		if in.VersionID == versionID || in.ID == instID {
			hasInst = true
			break
		}
	}
	if !hasInst {
		f.instances = append(f.instances, instance.Instance{
			ID:        instID,
			Name:      "原版 " + versionID,
			VersionID: versionID,
			Isolated:  true,
		})
	}
}

func (f *FakeCore) stepLaunchLocked(t *simTask) {
	const totalBytes = 60 * 1024 * 1024
	switch t.step {
	case 1:
		var found bool
		for _, in := range f.instances {
			if in.ID == t.targetID {
				found = true
				break
			}
		}
		if !found {
			errInfo := &event.ErrorInfo{
				Code:    "instance.not-found",
				Message: "找不到实例：" + t.targetID,
			}
			t.info.State = task.Failed
			t.info.Ended = time.Now()
			t.info.Err = errInfo
			t.stopTimer()
			f.publishLocked(event.Event{
				Kind:   event.TaskFailed,
				TaskID: string(t.info.ID),
				Name:   t.info.Name,
				Stage:  t.info.Stage,
				Err:    errInfo,
			})
			return
		}
		if errInfo, fail := f.failInsts[t.targetID]; fail {
			cp := *errInfo
			t.info.State = task.Failed
			t.info.Ended = time.Now()
			t.info.Err = &cp
			t.stopTimer()
			f.publishLocked(event.Event{
				Kind:   event.TaskFailed,
				TaskID: string(t.info.ID),
				Name:   t.info.Name,
				Stage:  t.info.Stage,
				Err:    &cp,
			})
			return
		}
		t.info.Stage = "校验游戏文件"
		t.info.Progress = event.Progress{
			Items:       1,
			ItemsTotal:  3,
			Bytes:       30 * 1024 * 1024,
			BytesTotal:  totalBytes,
			BytesPerSec: 24_000_000,
		}
		f.publishLocked(event.Event{
			Kind:     event.TaskProgress,
			TaskID:   string(t.info.ID),
			Name:     t.info.Name,
			Stage:    t.info.Stage,
			Progress: t.info.Progress,
		})
	case 2:
		t.info.Stage = "游戏运行中"
		t.info.Progress = event.Progress{
			Items:       2,
			ItemsTotal:  3,
			Bytes:       totalBytes,
			BytesTotal:  totalBytes,
			BytesPerSec: 0,
		}
		player := f.settings.OfflineName
		if player == "" {
			player = "Steve"
		}
		f.publishLocked(
			event.Event{
				Kind:     event.TaskProgress,
				TaskID:   string(t.info.ID),
				Name:     t.info.Name,
				Stage:    t.info.Stage,
				Progress: t.info.Progress,
			},
			event.Event{
				Kind:    event.GameStarted,
				TaskID:  string(t.info.ID),
				Name:    t.info.Name,
				Stage:   t.info.Stage,
				Message: "游戏已启动（模拟）",
			},
			event.Event{
				Kind:   event.GameLog,
				TaskID: string(t.info.ID),
				Name:   t.info.Name,
				Log: &event.LogLine{
					Level:  event.Info,
					Source: "game",
					Text:   "Setting user: " + player,
				},
			},
		)
	default:
		t.info.Stage = "游戏已退出"
		t.info.Progress = event.Progress{
			Items:       3,
			ItemsTotal:  3,
			Bytes:       totalBytes,
			BytesTotal:  totalBytes,
			BytesPerSec: 0,
		}
		t.info.State = task.Succeeded
		t.info.Ended = time.Now()
		t.stopTimer()
		f.publishLocked(
			event.Event{
				Kind:    event.GameExited,
				TaskID:  string(t.info.ID),
				Name:    t.info.Name,
				Stage:   t.info.Stage,
				Message: "正常退出 (exit 0)",
			},
			event.Event{
				Kind:     event.TaskFinished,
				TaskID:   string(t.info.ID),
				Name:     t.info.Name,
				Stage:    t.info.Stage,
				Progress: t.info.Progress,
			},
		)
	}
}

// Instances returns a defensive copy of all instances.
func (f *FakeCore) Instances(ctx context.Context) ([]instance.Instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opts.InstancesErr != nil {
		return nil, f.opts.InstancesErr
	}
	return cloneInstances(f.instances), nil
}

// SaveInstance updates an existing instance or appends a new one.
func (f *FakeCore) SaveInstance(ctx context.Context, in instance.Instance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := in
	cp.JVMArgs = slices.Clone(in.JVMArgs)
	for i := range f.instances {
		if f.instances[i].ID == cp.ID {
			f.instances[i] = cp
			return nil
		}
	}
	f.instances = append(f.instances, cp)
	return nil
}

// JavaRuntimes returns a defensive copy of simulated discovered Java runtimes.
func (f *FakeCore) JavaRuntimes(ctx context.Context) ([]java.Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.javas), nil
}

// Settings returns the current settings.
func (f *FakeCore) Settings() (settings.Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opts.SettingsErr != nil {
		return settings.Settings{}, f.opts.SettingsErr
	}
	return f.settings, nil
}

// SaveSettings validates and saves settings in memory.
func (f *FakeCore) SaveSettings(s settings.Settings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opts.SaveSettingsErr != nil {
		return f.opts.SaveSettingsErr
	}
	if s.Network.ProxyMode == netx.ProxyManual {
		rawURL := strings.TrimSpace(s.Network.ProxyURL)
		if rawURL == "" {
			return errors.New("手动代理需要填写代理地址")
		}
		s.Network.ProxyURL = rawURL
		u, err := url.Parse(rawURL)
		if err != nil {
			return fmt.Errorf("代理地址无效：%w", err)
		}
		if u.Host == "" {
			return errors.New("代理地址无效：缺少主机地址")
		}
	}
	if _, err := netx.NewClient(s.Network, nil); err != nil {
		return fmt.Errorf("代理配置无效：%w", err)
	}
	if s.Schema == 0 {
		s.Schema = settings.SchemaVersion
	}
	f.settings = s
	return nil
}

// SetFailVersion configures or clears a simulated install failure for versionID.
func (f *FakeCore) SetFailVersion(versionID string, errInfo *event.ErrorInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if errInfo == nil {
		delete(f.failVersions, versionID)
		return
	}
	cp := *errInfo
	f.failVersions[versionID] = &cp
}

// FailVersionsSnapshot returns a copy of configured failing versions (for tests).
func (f *FakeCore) FailVersionsSnapshot() map[string]*event.ErrorInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.failVersions)
}

func defaultSettings() settings.Settings {
	return settings.Settings{
		Schema:              settings.SchemaVersion,
		GameRoot:            "D:/MineGo/.minecraft",
		DownloadSource:      "official",
		DownloadConcurrency: 8,
		Network: netx.Config{
			ProxyMode: netx.ProxySystem,
		},
		JavaPath:         "",
		MaxMemoryMB:      4096,
		SelectedInstance: "inst-1.21.4",
		OfflineName:      "Steve",
	}
}

func defaultVersionList() core.VersionList {
	return core.VersionList{
		LatestRelease:  "1.21.4",
		LatestSnapshot: "25w14a",
		Available: []meta.ManifestVersion{
			{ID: "1.21.4", Type: "release", ReleaseTime: "2024-12-03T10:12:57+00:00"},
			{ID: "1.21.1", Type: "release", ReleaseTime: "2024-08-08T12:24:45+00:00"},
			{ID: "1.20.1", Type: "release", ReleaseTime: "2023-06-12T13:25:51+00:00"},
			{ID: "1.19.4", Type: "release", ReleaseTime: "2023-03-14T12:56:18+00:00"},
			{ID: "1.12.2", Type: "release", ReleaseTime: "2017-09-18T08:39:46+00:00"},
			{ID: "25w14a", Type: "snapshot", ReleaseTime: "2025-04-01T14:00:00+00:00"},
			{ID: "25w13a", Type: "snapshot", ReleaseTime: "2025-03-25T14:00:00+00:00"},
		},
		Installed: []meta.InstalledVersion{
			{ID: "1.21.4", Type: "release", Complete: true},
			{ID: "1.20.1", Type: "release", Complete: true},
		},
	}
}

func defaultInstances() []instance.Instance {
	return []instance.Instance{
		{
			ID:          "inst-1.21.4",
			Name:        "原版 1.21.4",
			VersionID:   "1.21.4",
			Isolated:    true,
			MaxMemoryMB: 4096,
		},
		{
			ID:          "inst-1.20.1",
			Name:        "原版 1.20.1",
			VersionID:   "1.20.1",
			Isolated:    true,
			MaxMemoryMB: 2048,
		},
	}
}

func defaultJavas() []java.Runtime {
	return []java.Runtime{
		{
			Home:    "C:/Program Files/Java/jdk-21",
			Java:    "C:/Program Files/Java/jdk-21/bin/java.exe",
			Javaw:   "C:/Program Files/Java/jdk-21/bin/javaw.exe",
			Major:   21,
			Version: "21.0.5",
			Arch:    platform.X86_64,
			Vendor:  "Oracle",
			Source:  "discovered",
		},
		{
			Home:    "C:/MineGo/runtime/java-runtime-gamma",
			Java:    "C:/MineGo/runtime/java-runtime-gamma/bin/java.exe",
			Javaw:   "C:/MineGo/runtime/java-runtime-gamma/bin/javaw.exe",
			Major:   17,
			Version: "17.0.12",
			Arch:    platform.X86_64,
			Vendor:  "Mojang",
			Source:  "mojang",
		},
	}
}

func cloneVersionList(v core.VersionList) core.VersionList {
	return core.VersionList{
		LatestRelease:  v.LatestRelease,
		LatestSnapshot: v.LatestSnapshot,
		Available:      slices.Clone(v.Available),
		Installed:      slices.Clone(v.Installed),
	}
}

func cloneInstances(in []instance.Instance) []instance.Instance {
	out := make([]instance.Instance, len(in))
	for i, item := range in {
		item.JVMArgs = slices.Clone(item.JVMArgs)
		out[i] = item
	}
	return out
}
