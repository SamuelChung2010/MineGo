// Package gui is MineGo's interface, drawn with MyGo's native UI
// (github.com/egoist/mygo/ui, locked at v1.0.0-beta.8; ADR 0001).
//
// The GUI owns no game logic: it shows Core's state and sends Core
// commands (core.API). Core's events reach it through Pump, which moves each
// batch (at most ~10 per second, coalesced by the bus) onto the main thread
// with one post, where Model.Apply folds it into signals.
//
// MyGo rules that apply here (MyGo's mygo-maintenance skill, docs/ui/*):
// views run once; state lives in signals; signals are written on the main
// thread only (handlers, ui.Context.Post, mygo.Window.Update); a signal read
// outside a binding reads once. Tests use ui.NewTester and must keep
// tt.Untracked() empty; `go tool mygo vet ./internal/gui` checks the rest.
package gui

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/SamuelChung2010/MineGo/core"
	"github.com/SamuelChung2010/MineGo/core/event"
	"github.com/SamuelChung2010/MineGo/core/instance"
	"github.com/SamuelChung2010/MineGo/core/java"
	"github.com/SamuelChung2010/MineGo/core/meta"
	"github.com/SamuelChung2010/MineGo/core/netx"
	"github.com/SamuelChung2010/MineGo/core/settings"
	"github.com/SamuelChung2010/MineGo/core/task"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Page IDs, the sidebar's item IDs.
const (
	PageHome      = "home"
	PageVersions  = "versions"
	PageDownloads = "downloads"
	PageSettings  = "settings"
)

// TaskRow is one task as the downloads page shows it.
type TaskRow struct {
	ID          string
	Name        string
	Stage       string
	State       string // "running", "succeeded", "failed", "cancelled"
	Bytes       int64
	BytesTotal  int64
	BytesPerSec int64
	Items       int64
	ItemsTotal  int64
	Err         string
	ErrCode     string
}

// Fraction is the task's progress from 0 to 1, or -1 when unknown.
func (r TaskRow) Fraction() float64 {
	switch {
	case r.BytesTotal > 0:
		return float64(r.Bytes) / float64(r.BytesTotal)
	case r.ItemsTotal > 0:
		return float64(r.Items) / float64(r.ItemsTotal)
	}
	return -1
}

type launchRecord struct {
	state  string
	status string
	detail string
}

type runtimeSnapshot struct {
	hasJavas bool
	javas    []java.Runtime
	hasTasks bool
	tasks    []task.Info
}

type catalogSnapshot struct {
	hasInstances bool
	instances    []instance.Instance
	hasVersions  bool
	versions     *core.VersionList
	versionsErr  string
}

// Model is the GUI's state. Create it on any goroutine; use its signals on the
// main thread.
type Model struct {
	api core.API

	postMu sync.Mutex
	post   func(func())

	ctxMu   sync.Mutex
	baseCtx context.Context

	// Independent refresh channels:
	// - settingsMu guards Settings load/reload/save.
	// - runtimeMu guards JavaRuntimes & Tasks so saving settings never cancels
	//   or discards a slower initial Java scan or task snapshot.
	// - catalogMu guards Versions & Instances so manual catalog refresh never
	//   cancels settings or runtime loads.
	settingsMu     sync.Mutex
	settingsSeq    uint64
	settingsCancel context.CancelFunc

	runtimeMu     sync.Mutex
	runtimeSeq    uint64
	runtimeCancel context.CancelFunc

	catalogMu     sync.Mutex
	catalogSeq    uint64
	catalogCancel context.CancelFunc

	// Launch attempt coordination so cancelling during SaveSettings aborts Launch.
	launchMu        sync.Mutex
	launchSeq       uint64
	launchCancelled bool

	// Main-thread-only cached full settings so saving preserves unedited fields.
	baseSettings        settings.Settings
	settingsLoadedOnce  bool
	preferredInstanceID string
	// Main-thread-only per-task launch progress records (bounded to active/recent
	// launch tasks only) so events arriving before lastLaunchTaskID is posted are
	// not missed.
	launchPending bool
	launchRecords map[string]launchRecord

	page           *ui.Signal[string]
	tasks          *ui.Store[[]TaskRow]
	settingsLoaded *ui.Signal[bool]

	// Home page state.
	instances          *ui.Signal[[]instance.Instance]
	selectedInstanceID *ui.Signal[string]
	offlineName        *ui.Signal[string]
	launchNotice       *ui.Signal[string]
	lastLaunchTaskID   *ui.Signal[string]
	launchState        *ui.Signal[string] // "idle", "running", "playing", "succeeded", "failed", "cancelled"
	launchStatus       *ui.Signal[string]
	launchDetail       *ui.Signal[string]

	// Versions page state.
	latestRelease       *ui.Signal[string]
	latestSnapshot      *ui.Signal[string]
	availableVersions   *ui.Signal[[]meta.ManifestVersion]
	installedVersions   *ui.Signal[[]meta.InstalledVersion]
	installingByVersion *ui.Signal[map[string]string] // versionID -> taskID
	versionFilter       *ui.Signal[int]               // 0: all, 1: release, 2: snapshot
	versionSearch       *ui.Signal[string]
	versionsError       *ui.Signal[string]

	// Settings page state.
	gameRoot            *ui.Signal[string]
	javaMode            *ui.Signal[int] // 0: auto, 1: manual
	javaPath            *ui.Signal[string]
	javaRuntimes        *ui.Signal[[]java.Runtime]
	memoryAuto          *ui.Signal[bool]
	maxMemoryMB         *ui.Signal[float64]
	proxyMode           *ui.Signal[int] // 0: system, 1: none, 2: manual
	proxyURL            *ui.Signal[string]
	settingsNotice      *ui.Signal[string]
	settingsNoticeError *ui.Signal[bool]
}

// NewModel returns the initial GUI state wired to api. api may be nil in tests
// that only exercise Apply.
func NewModel(api core.API) *Model {
	return &Model{
		api:            api,
		baseSettings:   settings.Settings{Schema: settings.SchemaVersion, DownloadSource: "official"},
		launchRecords:  make(map[string]launchRecord),
		page:           ui.NewSignal(PageHome),
		tasks:          ui.NewStore([]TaskRow(nil)),
		settingsLoaded: ui.NewSignal(api == nil),

		instances:          ui.NewSignalFunc([]instance.Instance(nil), nil),
		selectedInstanceID: ui.NewSignal(""),
		offlineName:        ui.NewSignal("Steve"),
		launchNotice:       ui.NewSignal(""),
		lastLaunchTaskID:   ui.NewSignal(""),
		launchState:        ui.NewSignal("idle"),
		launchStatus:       ui.NewSignal("尚未启动"),
		launchDetail:       ui.NewSignal(""),

		latestRelease:       ui.NewSignal(""),
		latestSnapshot:      ui.NewSignal(""),
		availableVersions:   ui.NewSignalFunc([]meta.ManifestVersion(nil), nil),
		installedVersions:   ui.NewSignalFunc([]meta.InstalledVersion(nil), nil),
		installingByVersion: ui.NewSignalFunc(map[string]string{}, maps.Equal),
		versionFilter:       ui.NewSignal(0),
		versionSearch:       ui.NewSignal(""),
		versionsError:       ui.NewSignal(""),

		gameRoot:            ui.NewSignal(""),
		javaMode:            ui.NewSignal(0),
		javaPath:            ui.NewSignal(""),
		javaRuntimes:        ui.NewSignalFunc([]java.Runtime(nil), nil),
		memoryAuto:          ui.NewSignal(false),
		maxMemoryMB:         ui.NewSignal(4096.0),
		proxyMode:           ui.NewSignal(0),
		proxyURL:            ui.NewSignal(""),
		settingsNotice:      ui.NewSignal(""),
		settingsNoticeError: ui.NewSignal(false),
	}
}

// SetPage switches the active sidebar page. Must run on the main thread.
func (m *Model) SetPage(page string) {
	m.page.Set(page)
}

// Post queues fn on the window's main thread if the view is mounted.
func (m *Model) Post(fn func()) {
	p := m.getPost()
	if p != nil {
		p(fn)
	}
}

func (m *Model) getPost() func(func()) {
	m.postMu.Lock()
	defer m.postMu.Unlock()
	return m.post
}

func (m *Model) setPost(fn func(func())) {
	m.postMu.Lock()
	m.post = fn
	m.postMu.Unlock()
}

func (m *Model) clearPost() {
	m.postMu.Lock()
	m.post = nil
	m.postMu.Unlock()
}

func (m *Model) setBaseContext(ctx context.Context) {
	if ctx == nil {
		return
	}
	m.ctxMu.Lock()
	m.baseCtx = ctx
	m.ctxMu.Unlock()
}

func (m *Model) baseContext() context.Context {
	m.ctxMu.Lock()
	ctx := m.baseCtx
	m.ctxMu.Unlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (m *Model) beginSettingsOp(parent context.Context) (uint64, context.Context, context.CancelFunc) {
	if parent == nil {
		parent = m.baseContext()
	}
	m.settingsMu.Lock()
	defer m.settingsMu.Unlock()
	m.settingsSeq++
	if m.settingsCancel != nil {
		m.settingsCancel()
	}
	ctx, cancel := context.WithCancel(parent)
	m.settingsCancel = cancel
	return m.settingsSeq, ctx, cancel
}

func (m *Model) isStaleSettings(seq uint64) bool {
	m.settingsMu.Lock()
	defer m.settingsMu.Unlock()
	return seq != m.settingsSeq
}

func (m *Model) beginRuntimeRefresh(parent context.Context) (uint64, context.Context, context.CancelFunc) {
	if parent == nil {
		parent = m.baseContext()
	}
	m.runtimeMu.Lock()
	defer m.runtimeMu.Unlock()
	m.runtimeSeq++
	if m.runtimeCancel != nil {
		m.runtimeCancel()
	}
	ctx, cancel := context.WithCancel(parent)
	m.runtimeCancel = cancel
	return m.runtimeSeq, ctx, cancel
}

func (m *Model) isStaleRuntime(seq uint64) bool {
	m.runtimeMu.Lock()
	defer m.runtimeMu.Unlock()
	return seq != m.runtimeSeq
}

func (m *Model) beginCatalogRefresh(parent context.Context) (uint64, context.Context, context.CancelFunc) {
	if parent == nil {
		parent = m.baseContext()
	}
	m.catalogMu.Lock()
	defer m.catalogMu.Unlock()
	m.catalogSeq++
	if m.catalogCancel != nil {
		m.catalogCancel()
	}
	ctx, cancel := context.WithCancel(parent)
	m.catalogCancel = cancel
	return m.catalogSeq, ctx, cancel
}

func (m *Model) isStaleCatalog(seq uint64) bool {
	m.catalogMu.Lock()
	defer m.catalogMu.Unlock()
	return seq != m.catalogSeq
}

func (m *Model) beginLaunchAttempt() uint64 {
	m.launchMu.Lock()
	defer m.launchMu.Unlock()
	m.launchSeq++
	m.launchCancelled = false
	return m.launchSeq
}

func (m *Model) markLaunchCancelled() {
	m.launchMu.Lock()
	defer m.launchMu.Unlock()
	m.launchCancelled = true
}

func (m *Model) isLaunchActive(seq uint64) bool {
	m.launchMu.Lock()
	defer m.launchMu.Unlock()
	return m.launchSeq == seq && !m.launchCancelled
}

// LoadSync synchronously loads settings, instances, versions, Java runtimes and
// tasks from Core. Call before opening a window or on the main thread in tests.
func (m *Model) LoadSync(ctx context.Context) {
	if m.api == nil {
		return
	}
	m.setBaseContext(ctx)
	setSeq, _, setCancel := m.beginSettingsOp(ctx)
	defer setCancel()
	rtSeq, rtCtx, rtCancel := m.beginRuntimeRefresh(ctx)
	defer rtCancel()
	catSeq, catCtx, catCancel := m.beginCatalogRefresh(ctx)
	defer catCancel()

	if st, err := m.api.Settings(); err == nil && !m.isStaleSettings(setSeq) {
		m.applySettingsToSignals(st)
	}
	rtSnap := m.fetchRuntimeSnapshot(rtCtx)
	if !m.isStaleRuntime(rtSeq) {
		m.applyRuntimeSnapshot(rtSnap)
	}
	catSnap := m.fetchCatalogSnapshot(catCtx)
	if !m.isStaleCatalog(catSeq) {
		m.applyCatalogSnapshot(catSnap)
	}
}

// RefreshAsync loads Settings, Java/Tasks, and Versions/Instances off the main
// thread in three independent channels:
//   - Settings applies immediately without waiting for JavaRuntimes disk scans.
//   - Saving settings never cancels or discards a pending JavaRuntimes/Tasks load.
//   - Manual catalog refreshes never cancel Settings or JavaRuntimes/Tasks loads.
func (m *Model) RefreshAsync(ctx context.Context, post func(func())) {
	if m.api == nil || post == nil {
		return
	}
	m.setBaseContext(ctx)

	setSeq, setCtx, setCancel := m.beginSettingsOp(ctx)
	go func() {
		defer setCancel()
		st, err := m.api.Settings()
		if err != nil || setCtx.Err() != nil || m.isStaleSettings(setSeq) {
			return
		}
		post(func() {
			if m.isStaleSettings(setSeq) {
				return
			}
			m.applySettingsToSignals(st)
		})
	}()

	rtSeq, rtCtx, rtCancel := m.beginRuntimeRefresh(ctx)
	go func() {
		defer rtCancel()
		snap := m.fetchRuntimeSnapshot(rtCtx)
		if rtCtx.Err() != nil || m.isStaleRuntime(rtSeq) {
			return
		}
		post(func() {
			if m.isStaleRuntime(rtSeq) {
				return
			}
			m.applyRuntimeSnapshot(snap)
		})
	}()

	catSeq, catCtx, catCancel := m.beginCatalogRefresh(ctx)
	go func() {
		defer catCancel()
		snap := m.fetchCatalogSnapshot(catCtx)
		if catCtx.Err() != nil || m.isStaleCatalog(catSeq) {
			return
		}
		post(func() {
			if m.isStaleCatalog(catSeq) {
				return
			}
			m.applyCatalogSnapshot(snap)
		})
	}()
}

// refreshVersionsAndInstancesAsync refreshes versions and instances off the
// main thread using the window's base context so closing the window cancels
// in-flight refreshes. Older in-flight catalog refreshes are cancelled and
// discarded, while settings and runtime loads remain unaffected.
func (m *Model) refreshVersionsAndInstancesAsync() {
	if m.api == nil {
		return
	}
	post := m.getPost()
	if post == nil {
		return
	}
	seq, reqCtx, cancel := m.beginCatalogRefresh(m.baseContext())
	go func() {
		defer cancel()
		snap := m.fetchCatalogSnapshot(reqCtx)
		if reqCtx.Err() != nil || m.isStaleCatalog(seq) {
			return
		}
		post(func() {
			if m.isStaleCatalog(seq) {
				return
			}
			m.applyCatalogSnapshot(snap)
		})
	}()
}

func (m *Model) fetchRuntimeSnapshot(ctx context.Context) runtimeSnapshot {
	var snap runtimeSnapshot
	if javas, err := m.api.JavaRuntimes(ctx); err == nil {
		snap.hasJavas = true
		snap.javas = javas
	}
	snap.hasTasks = true
	snap.tasks = m.api.Tasks()
	return snap
}

func (m *Model) fetchCatalogSnapshot(ctx context.Context) catalogSnapshot {
	var snap catalogSnapshot
	if insts, err := m.api.Instances(ctx); err == nil {
		snap.hasInstances = true
		snap.instances = insts
	}
	if vl, err := m.api.Versions(ctx); err == nil {
		snap.hasVersions = true
		snap.versions = vl
	} else if ctx.Err() == nil {
		snap.versionsErr = err.Error()
	}
	return snap
}

func (m *Model) applyRuntimeSnapshot(snap runtimeSnapshot) {
	if snap.hasJavas {
		m.javaRuntimes.Set(snap.javas)
	}
	if snap.hasTasks {
		rows := make([]TaskRow, 0, len(snap.tasks))
		doneIDs := make(map[string]struct{})
		for _, info := range snap.tasks {
			if info.ParentID != "" {
				continue
			}
			rows = append(rows, taskInfoToRow(info))
			if info.State.Done() {
				doneIDs[string(info.ID)] = struct{}{}
			}
		}
		m.tasks.Update(func(cur *[]TaskRow) {
			ui.Reconcile(cur, rows, taskRowKey)
		})
		if len(doneIDs) > 0 {
			m.pruneInstallingTasks(doneIDs)
		}
	}
}

func (m *Model) applyCatalogSnapshot(snap catalogSnapshot) {
	if snap.hasInstances {
		m.instances.Set(snap.instances)
		m.syncSelectedInstance(snap.instances, m.preferredInstanceID, false)
	}
	if snap.hasVersions && snap.versions != nil {
		m.versionsError.Set("")
		m.latestRelease.Set(snap.versions.LatestRelease)
		m.latestSnapshot.Set(snap.versions.LatestSnapshot)
		m.availableVersions.Set(snap.versions.Available)
		m.installedVersions.Set(snap.versions.Installed)
	} else if snap.versionsErr != "" {
		m.versionsError.Set(snap.versionsErr)
	}
}

func (m *Model) pruneInstallingTasks(doneIDs map[string]struct{}) {
	cur := m.installingByVersion.Peek()
	if len(cur) == 0 {
		return
	}
	var next map[string]string
	for ver, tid := range cur {
		if _, done := doneIDs[tid]; done {
			if next == nil {
				next = maps.Clone(cur)
			}
			delete(next, ver)
		}
	}
	if next != nil {
		m.installingByVersion.Set(next)
	}
}

func (m *Model) applySettingsToSignals(st settings.Settings) {
	firstLoad := !m.settingsLoadedOnce
	m.settingsLoadedOnce = true
	m.settingsLoaded.Set(true)
	m.baseSettings = st
	m.preferredInstanceID = st.SelectedInstance
	m.gameRoot.Set(st.GameRoot)
	if strings.TrimSpace(st.JavaPath) == "" {
		m.javaMode.Set(0)
		m.javaPath.Set("")
	} else {
		m.javaMode.Set(1)
		m.javaPath.Set(st.JavaPath)
	}
	if st.MaxMemoryMB <= 0 {
		m.memoryAuto.Set(true)
	} else {
		m.memoryAuto.Set(false)
		m.maxMemoryMB.Set(float64(st.MaxMemoryMB))
	}
	switch st.Network.ProxyMode {
	case netx.ProxyNone:
		m.proxyMode.Set(1)
	case netx.ProxyManual:
		m.proxyMode.Set(2)
	default:
		m.proxyMode.Set(0)
	}
	m.proxyURL.Set(st.Network.ProxyURL)
	if st.OfflineName != "" {
		m.offlineName.Set(st.OfflineName)
	}
	if firstLoad && st.SelectedInstance != "" {
		if insts := m.instances.Peek(); len(insts) > 0 {
			m.syncSelectedInstance(insts, st.SelectedInstance, true)
		}
	}
}

func (m *Model) syncSelectedInstance(insts []instance.Instance, preferredID string, forcePreferred bool) {
	if len(insts) == 0 {
		m.selectedInstanceID.Set("")
		return
	}
	hasID := func(id string) bool {
		for _, in := range insts {
			if in.ID == id {
				return true
			}
		}
		return false
	}
	curID := m.selectedInstanceID.Peek()
	if !forcePreferred && curID != "" && hasID(curID) {
		return
	}
	if preferredID != "" && hasID(preferredID) {
		m.selectedInstanceID.Set(preferredID)
		return
	}
	if curID != "" && hasID(curID) {
		return
	}
	m.selectedInstanceID.Set(insts[0].ID)
}

func taskInfoToRow(info task.Info) TaskRow {
	r := TaskRow{
		ID:          string(info.ID),
		Name:        info.Name,
		Stage:       info.Stage,
		State:       string(info.State),
		Bytes:       info.Progress.Bytes,
		BytesTotal:  info.Progress.BytesTotal,
		BytesPerSec: info.Progress.BytesPerSec,
		Items:       info.Progress.Items,
		ItemsTotal:  info.Progress.ItemsTotal,
	}
	if info.Err != nil {
		r.Err = info.Err.Message
		r.ErrCode = info.Err.Code
	}
	return r
}

func taskRowKey(r TaskRow) string { return r.ID }

// Apply folds a batch of Core events into the model. It must run on the
// main thread (inside a post), as it writes signals and stores.
func (m *Model) Apply(batch []event.Event) {
	if len(batch) == 0 {
		return
	}
	lastLaunchID := m.lastLaunchTaskID.Peek()
	shouldRefreshCatalog := false
	var finishedTaskIDs map[string]struct{}

	m.tasks.Update(func(rows *[]TaskRow) {
		index := make(map[string]int, len(*rows))
		for i, r := range *rows {
			index[r.ID] = i
		}
		for _, e := range batch {
			if e.TaskID == "" || e.ParentID != "" {
				continue // the downloads page lists top-level tasks only
			}
			i, ok := index[e.TaskID]
			if !ok {
				*rows = append(*rows, TaskRow{ID: e.TaskID, Name: e.TaskID, State: "running"})
				i = len(*rows) - 1
				index[e.TaskID] = i
			}
			r := &(*rows)[i]
			if e.Name != "" {
				r.Name = e.Name
			}
			if e.Stage != "" {
				r.Stage = e.Stage
			}
			switch e.Kind {
			case event.TaskStarted:
				r.State = "running"
				if e.Progress.BytesTotal > 0 || e.Progress.ItemsTotal > 0 {
					r.Bytes, r.BytesTotal = e.Progress.Bytes, e.Progress.BytesTotal
					r.Items, r.ItemsTotal = e.Progress.Items, e.Progress.ItemsTotal
					r.BytesPerSec = e.Progress.BytesPerSec
				}
			case event.TaskProgress:
				p := e.Progress
				r.Bytes, r.BytesTotal = p.Bytes, p.BytesTotal
				r.Items, r.ItemsTotal = p.Items, p.ItemsTotal
				r.BytesPerSec = p.BytesPerSec
			case event.TaskFinished:
				r.State = "succeeded"
				r.BytesPerSec = 0
				if finishedTaskIDs == nil {
					finishedTaskIDs = make(map[string]struct{})
				}
				finishedTaskIDs[e.TaskID] = struct{}{}
				if e.TaskID != lastLaunchID {
					shouldRefreshCatalog = true
				}
			case event.TaskFailed:
				r.State = "failed"
				r.BytesPerSec = 0
				if e.Err != nil {
					r.Err = e.Err.Message
					r.ErrCode = e.Err.Code
				}
				if finishedTaskIDs == nil {
					finishedTaskIDs = make(map[string]struct{})
				}
				finishedTaskIDs[e.TaskID] = struct{}{}
			case event.TaskCancelled:
				r.State = "cancelled"
				r.BytesPerSec = 0
				if finishedTaskIDs == nil {
					finishedTaskIDs = make(map[string]struct{})
				}
				finishedTaskIDs[e.TaskID] = struct{}{}
			}
		}
	})

	// Record per-task launch progress only for active/pending launch tasks (not
	// install tasks) so launchRecords stays bounded even after many installs.
	installingIDs := make(map[string]struct{})
	for _, tid := range m.installingByVersion.Peek() {
		installingIDs[tid] = struct{}{}
	}
	for _, e := range batch {
		if e.TaskID == "" || e.ParentID != "" {
			continue
		}
		if _, isInstall := installingIDs[e.TaskID]; isInstall {
			continue
		}
		isGameEvent := e.Kind == event.GameStarted || e.Kind == event.GameLog || e.Kind == event.GameExited
		if e.TaskID != lastLaunchID && !m.launchPending && !isGameEvent {
			if e.Kind == event.TaskFinished || e.Kind == event.TaskFailed || e.Kind == event.TaskCancelled {
				delete(m.launchRecords, e.TaskID)
			}
			continue
		}
		rec := m.launchRecords[e.TaskID]
		switch e.Kind {
		case event.TaskStarted:
			rec.state = "running"
			stage := e.Stage
			if stage == "" {
				stage = "准备启动"
			}
			rec.status = "正在启动：" + stage
		case event.TaskProgress:
			if rec.state != "playing" && e.Stage != "" {
				rec.state = "running"
				rec.status = "正在启动：" + e.Stage
			}
		case event.GameStarted:
			rec.state = "playing"
			msg := e.Message
			if msg == "" {
				msg = "游戏运行中"
			}
			rec.status = msg
		case event.GameLog:
			if e.Log != nil && e.Log.Text != "" {
				rec.detail = e.Log.Text
			}
		case event.GameExited:
			if e.Message != "" {
				rec.detail = e.Message
			}
		case event.TaskFinished:
			rec.state = "succeeded"
			if rec.detail != "" {
				rec.status = "最近一次启动：" + rec.detail
			} else {
				rec.status = "最近一次启动：已完成"
			}
		case event.TaskFailed:
			rec.state = "failed"
			msg := "未知错误"
			if e.Err != nil && e.Err.Message != "" {
				msg = e.Err.Message
			}
			rec.status = "启动失败：" + msg
			if e.Err != nil && e.Err.Code != "" {
				rec.detail = "错误码：" + e.Err.Code
			}
		case event.TaskCancelled:
			rec.state = "cancelled"
			rec.status = "启动已取消"
		default:
			continue
		}
		if e.TaskID == lastLaunchID {
			m.applyLaunchRecord(rec)
			if e.Kind == event.TaskFinished || e.Kind == event.TaskFailed || e.Kind == event.TaskCancelled {
				delete(m.launchRecords, e.TaskID)
			} else {
				m.launchRecords[e.TaskID] = rec
			}
		} else {
			m.launchRecords[e.TaskID] = rec
		}
	}

	if len(finishedTaskIDs) > 0 {
		m.pruneInstallingTasks(finishedTaskIDs)
	}

	if shouldRefreshCatalog {
		m.refreshVersionsAndInstancesAsync()
	}
}

func (m *Model) applyLaunchRecord(rec launchRecord) {
	if rec.state != "" {
		m.launchState.Set(rec.state)
	}
	if rec.status != "" {
		m.launchStatus.Set(rec.status)
	}
	m.launchDetail.Set(rec.detail)
}

func (m *Model) syncLaunchFromRecord(taskID string) {
	if rec, ok := m.launchRecords[taskID]; ok {
		m.applyLaunchRecord(rec)
		if rec.state == "succeeded" || rec.state == "failed" || rec.state == "cancelled" {
			delete(m.launchRecords, taskID)
		}
	}
	// Prune any stale non-current entries once the launch task ID is known.
	for id := range m.launchRecords {
		if id != taskID {
			delete(m.launchRecords, id)
		}
	}
}

func (m *Model) selectedInstanceDisplayLabel() string {
	insts := m.instances.Get()
	if len(insts) == 0 {
		return ""
	}
	_, labelByID := instanceOptionLabels(insts)
	if id := m.selectedInstanceID.Get(); id != "" {
		if lbl, ok := labelByID[id]; ok {
			return lbl
		}
	}
	return labelByID[insts[0].ID]
}

// View is the main window's interface. It runs once, as the window opens.
func (m *Model) View() {
	c := ui.Current()
	m.setPost(c.Post)
	ui.OnCleanup(func() {
		m.clearPost()
	})

	runningCount := m.tasks.Select(func(rows *[]TaskRow) int {
		n := 0
		for _, r := range *rows {
			if r.State == "running" {
				n++
			}
		}
		return n
	})

	ui.Row().Style(rootStyle).Children(func() {
		// PCL-style left navigation sidebar.
		ui.Column().Style(sidebarWrapStyle).Children(func() {
			ui.Column().Style(brandBoxStyle).Children(func() {
				ui.Text("MineGo").Style(brandTitleStyle)
				ui.Text("Minecraft 启动器").Style(captionStyle)
			})
			ui.Sidebar(m.page, func() {
				ui.SidebarSection("导航", nil, func() {
					ui.SidebarItem(PageHome, iconPlay, "启动")
					ui.SidebarItem(PageVersions, iconLayers, "版本")
					ui.SidebarItem(PageDownloads, iconDownload, "下载").Children(func() {
						ui.Show(func() bool { return runningCount.Get() > 0 }, func() {
							ui.Badge(func() string { return fmt.Sprint(runningCount.Get()) }).Style(badgeAccentStyle)
						})
					})
					ui.SidebarItem(PageSettings, iconSettings, "设置")
				})
			}).Label("导航").Style(sidebarListStyle)

			ui.Column().Style(sidebarFooterStyle).Children(func() {
				ui.Text("当前实例").Style(captionStyle)
				ui.Text(func() string {
					if label := m.selectedInstanceDisplayLabel(); label != "" {
						return label
					}
					return "未选择实例"
				}).Style(s.FontSize(12), s.SingleLine(true))
			})
		})

		// Right scrollable card workspace.
		ui.ScrollView().Style(contentScrollStyle).Children(func() {
			ui.Column().Style(pageContainerStyle).Children(func() {
				ui.DynamicOn(m.page.Get, func(p string) {
					switch p {
					case PageVersions:
						m.versionsPage()
					case PageDownloads:
						m.downloadsPage()
					case PageSettings:
						m.settingsPage()
					default:
						m.homePage()
					}
				})
			})
		})
	})
}

func instanceBaseLabel(in instance.Instance) string {
	if in.VersionID == "" || strings.Contains(in.Name, in.VersionID) {
		return in.Name
	}
	return fmt.Sprintf("%s (%s)", in.Name, in.VersionID)
}

// instanceOptionLabels produces globally collision-free display labels for all
// instances: unique base labels are reserved first, and colliding entries get
// " [<ID>]" (or " [<ID> #<n>]" if another instance is literally named that).
func instanceOptionLabels(insts []instance.Instance) ([]string, map[string]string) {
	counts := make(map[string]int, len(insts))
	bases := make([]string, len(insts))
	for i, in := range insts {
		b := instanceBaseLabel(in)
		bases[i] = b
		counts[b]++
	}
	used := make(map[string]bool, len(insts))
	labels := make([]string, len(insts))
	labelByID := make(map[string]string, len(insts))

	// First reserve all non-colliding base labels so disambiguated names cannot
	// collide with them.
	for i, in := range insts {
		if counts[bases[i]] == 1 {
			used[bases[i]] = true
			labels[i] = bases[i]
			labelByID[in.ID] = bases[i]
		}
	}
	// Disambiguate colliding entries while ensuring global uniqueness.
	for i, in := range insts {
		if counts[bases[i]] <= 1 {
			continue
		}
		cand := fmt.Sprintf("%s [%s]", bases[i], in.ID)
		for n := 2; used[cand]; n++ {
			cand = fmt.Sprintf("%s [%s #%d]", bases[i], in.ID, n)
		}
		used[cand] = true
		labels[i] = cand
		labelByID[in.ID] = cand
	}
	return labels, labelByID
}

func (m *Model) selectedInstancePeek() (instance.Instance, bool) {
	insts := m.instances.Peek()
	if len(insts) == 0 {
		return instance.Instance{}, false
	}
	id := m.selectedInstanceID.Peek()
	if id != "" {
		for _, in := range insts {
			if in.ID == id {
				return in, true
			}
		}
	}
	return insts[0], true
}

func (m *Model) buildSettingsFromSignals() settings.Settings {
	st := m.baseSettings
	if st.Schema == 0 {
		st.Schema = settings.SchemaVersion
	}
	st.GameRoot = strings.TrimSpace(m.gameRoot.Peek())
	if m.javaMode.Peek() == 1 {
		st.JavaPath = strings.TrimSpace(m.javaPath.Peek())
	} else {
		st.JavaPath = ""
	}
	if m.memoryAuto.Peek() {
		st.MaxMemoryMB = 0
	} else {
		st.MaxMemoryMB = int(m.maxMemoryMB.Peek())
	}
	switch m.proxyMode.Peek() {
	case 1:
		st.Network.ProxyMode = netx.ProxyNone
	case 2:
		st.Network.ProxyMode = netx.ProxyManual
	default:
		st.Network.ProxyMode = netx.ProxySystem
	}
	st.Network.ProxyURL = strings.TrimSpace(m.proxyURL.Peek())
	if inst, ok := m.selectedInstancePeek(); ok {
		st.SelectedInstance = inst.ID
	}
	st.OfflineName = strings.TrimSpace(m.offlineName.Peek())
	return st
}
