package launch

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/SamuelChung2010/MineGo/core/event"
)

const (
	helperEnvKey  = "MINEGO_LAUNCH_TEST_HELPER"
	helperModeKey = "MINEGO_LAUNCH_TEST_MODE"
	helperExitKey = "MINEGO_LAUNCH_TEST_EXIT"
	helperLineKey = "MINEGO_LAUNCH_TEST_LINES"
)

// TestMain lets the test binary re-enter itself as a fake Java process so L2
// runner tests work identically on Windows, Linux and macOS without external
// binaries.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnvKey) == "1" {
		os.Exit(runHelperProcess())
	}
	os.Exit(m.Run())
}

func runHelperProcess() int {
	mode := os.Getenv(helperModeKey)
	exitCode, _ := strconv.Atoi(os.Getenv(helperExitKey))

	switch mode {
	case "multiline":
		var token string
		for i := 0; i < len(os.Args)-1; i++ {
			if os.Args[i] == "--accessToken" {
				token = os.Args[i+1]
				break
			}
		}
		fmt.Fprint(os.Stdout, "[12:00:00] [Render thread/INFO]: Setting user: Steve\r\n")
		fmt.Fprint(os.Stdout, "[12:00:01] [Render thread/WARN]: Low memory warning 0 MB\n")
		if token != "" {
			fmt.Fprintf(os.Stdout, "launch arg: --accessToken %s\n", token)
			fmt.Fprintf(os.Stdout, "bare token echo: %s\n", token)
		}
		// Long line exceeding a small test MaxLineBytes (256 bytes).
		fmt.Fprintln(os.Stdout, "LONG:"+strings.Repeat("世", 120))
		fmt.Fprintln(os.Stderr, "[12:00:02] [Worker/ERROR]: stderr failure line")
		// Final line without trailing newline.
		fmt.Fprint(os.Stdout, "Stopping!")
		return exitCode

	case "mixed-encoding":
		// 1) Pure UTF-8 line.
		_, _ = os.Stdout.Write([]byte("[21:45:15] [Render thread/INFO]: 启动成功 UTF-8\n"))
		// 2) Pure GBK line matching audit T27: "扬声器" = D1 EF C9 F9 C6 F7.
		t27 := append([]byte("[21:45:16] [Render thread/INFO]: OpenAL Soft on "), 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7)
		t27 = append(t27, []byte(" (Realtek(R) Audio)\n")...)
		_, _ = os.Stdout.Write(t27)
		// 3) Same line mixing UTF-8 Chinese and GBK bytes.
		mixed := append([]byte("[日志] 设备: "), 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7)
		mixed = append(mixed, '\n')
		_, _ = os.Stdout.Write(mixed)
		// 4) Unrecognized invalid UTF-8 bytes.
		_, _ = os.Stdout.Write([]byte("raw: \xff\xfe end\n"))
		return exitCode

	case "flood":
		n, _ := strconv.Atoi(os.Getenv(helperLineKey))
		if n <= 0 {
			n = 100000
		}
		w := bufio.NewWriterSize(os.Stdout, 64*1024)
		for i := 1; i <= n; i++ {
			fmt.Fprintf(w, "[12:00:00] [Render thread/INFO]: chunk loaded %d\n", i)
		}
		_ = w.Flush()
		return 0

	case "spawn-tree":
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "executable: %v\n", err)
			return 2
		}
		child := exec.Command(exe)
		child.Env = append(os.Environ(),
			helperEnvKey+"=1",
			helperModeKey+"=grandchild",
		)
		// Inherit stdout/stderr so killing only the parent would leave the
		// pipes open if the grandchild survived.
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "spawn grandchild: %v\n", err)
			return 2
		}
		fmt.Fprintf(os.Stdout, "TREE_READY %d %d\n", os.Getpid(), child.Process.Pid)
		_ = child.Wait()
		return 0

	case "grandchild":
		// Stay alive until terminated by process tree Kill.
		time.Sleep(60 * time.Second)
		return 0

	case "sleep-until-killed":
		fmt.Fprintln(os.Stdout, "READY")
		time.Sleep(60 * time.Second)
		return 0

	case "env-dir":
		wd, _ := os.Getwd()
		fmt.Fprintf(os.Stdout, "WD=%s\n", wd)
		fmt.Fprintf(os.Stdout, "ARGS=%s\n", strings.Join(os.Args[1:], "|"))
		fmt.Fprintf(os.Stdout, "INHERITED=%s\n", os.Getenv("MINEGO_TEST_INHERITED"))
		fmt.Fprintf(os.Stdout, "EXTRA=%s\n", os.Getenv("MINEGO_TEST_EXTRA"))
		return 0

	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", mode)
		return 2
	}
}

func testExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return exe
}

// recordingPublisher is a thread-safe fake event.Publisher for tests.
type recordingPublisher struct {
	mu      sync.Mutex
	events  []event.Event
	changed chan struct{}
}

func newRecordingPublisher() *recordingPublisher {
	return &recordingPublisher{changed: make(chan struct{}, 1)}
}

func (p *recordingPublisher) Publish(e event.Event) {
	p.mu.Lock()
	p.events = append(p.events, e)
	p.mu.Unlock()
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

func (p *recordingPublisher) snapshot() []event.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

func (p *recordingPublisher) waitFor(t *testing.T, what string, match func(event.Event) bool) event.Event {
	t.Helper()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		p.mu.Lock()
		for _, ev := range p.events {
			if match(ev) {
				p.mu.Unlock()
				return ev
			}
		}
		p.mu.Unlock()
		select {
		case <-p.changed:
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

var testExitCodeRe = regexp.MustCompile(`\bexit (?:status )?(-?\d+)\b`)

func TestIntegrationRunnerMultilineAndNonZeroExit(t *testing.T) {
	exe := testExe(t)

	t.Run("nonzero exit and token redaction", func(t *testing.T) {
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{MaxLineBytes: 256})

		const secretToken = "real-secret-access-token-987654"
		proc, session, err := r.Start(t.Context(), &Command{
			Path: exe,
			Args: []string{"--username", "Steve", "--accessToken", secretToken},
			Env: []string{
				helperEnvKey + "=1",
				helperModeKey + "=multiline",
				helperExitKey + "=42",
			},
		}, "Minecraft 1.20.1")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if proc.PID() <= 0 {
			t.Errorf("PID() = %d, want > 0", proc.PID())
		}
		if session == "" {
			t.Fatal("empty session ID")
		}

		waitErr := proc.Wait()
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) || exitErr.ExitCode() != 42 {
			t.Fatalf("Wait() = %v, want exit code 42", waitErr)
		}
		// Wait is idempotent.
		if err2 := proc.Wait(); err2 != waitErr {
			t.Errorf("second Wait() = %v, want %v", err2, waitErr)
		}

		evs := pub.snapshot()
		if len(evs) < 4 {
			t.Fatalf("got %d events, want at least 4: %+v", len(evs), evs)
		}
		if evs[0].Kind != event.GameStarted || evs[0].TaskID != session || evs[0].Name != "Minecraft 1.20.1" {
			t.Errorf("first event = %+v, want GameStarted for %s", evs[0], session)
		}
		last := evs[len(evs)-1]
		if last.Kind != event.GameExited || last.TaskID != session {
			t.Fatalf("last event = %+v, want GameExited for %s", last, session)
		}
		if m := testExitCodeRe.FindStringSubmatch(last.Message); m == nil || m[1] != "42" {
			t.Errorf("GameExited Message = %q, want exit status 42", last.Message)
		}
		if last.Err == nil || last.Err.Code != "launch.exited" {
			t.Errorf("GameExited Err = %+v, want launch.exited", last.Err)
		}

		var joined strings.Builder
		var sawWarn, sawStderr, sawStopping bool
		for _, ev := range evs[1 : len(evs)-1] {
			if ev.Kind != event.GameLog || ev.TaskID != session || ev.Log == nil {
				t.Errorf("middle event = %+v, want GameLog for %s", ev, session)
				continue
			}
			if ev.Log.Source != "game" {
				t.Errorf("Log.Source = %q, want game", ev.Log.Source)
			}
			if strings.Contains(ev.Log.Text, secretToken) {
				t.Errorf("token leaked in game.log: %q", ev.Log.Text)
			}
			if strings.Contains(ev.Log.Text, "Low memory warning") && ev.Log.Level == event.Warn {
				sawWarn = true
			}
			if strings.Contains(ev.Log.Text, "stderr failure line") && ev.Log.Level == event.Error {
				sawStderr = true
			}
			if ev.Log.Text == "Stopping!" {
				sawStopping = true
			}
			joined.WriteString(ev.Log.Text)
		}
		all := joined.String()
		if !strings.Contains(all, "Setting user: Steve") {
			t.Errorf("missing Setting user line in %q", all)
		}
		if !strings.Contains(all, "--accessToken ***") || !strings.Contains(all, "bare token echo: ***") {
			t.Errorf("missing redacted token markers in %q", all)
		}
		if !strings.Contains(all, "LONG:"+strings.Repeat("世", 120)) {
			t.Errorf("long UTF-8 line was corrupted or truncated across splits")
		}
		if !sawWarn {
			t.Error("expected WARN level for /WARN] stdout line")
		}
		if !sawStderr {
			t.Error("expected ERROR level for stderr line")
		}
		if !sawStopping {
			t.Error("missing final line without trailing newline (Stopping!)")
		}
	})

	t.Run("clean exit 0 and offline token 0 does not corrupt logs", func(t *testing.T) {
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{})
		proc, session, err := r.Start(t.Context(), &Command{
			Path: exe,
			Args: []string{"--username", "Steve", "--accessToken", "0"},
			Env: []string{
				helperEnvKey + "=1",
				helperModeKey + "=multiline",
				helperExitKey + "=0",
			},
		}, "Offline")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := proc.Wait(); err != nil {
			t.Fatalf("Wait() = %v, want nil", err)
		}
		evs := pub.snapshot()
		last := evs[len(evs)-1]
		if last.Kind != event.GameExited || last.TaskID != session {
			t.Fatalf("last event = %+v", last)
		}
		if last.Message != "exit status 0" || last.Err != nil {
			t.Errorf("clean exit: Message=%q Err=%+v, want %q and nil", last.Message, last.Err, "exit status 0")
		}
		var sawZeroTimestamp, sawRedactedFlag bool
		for _, ev := range evs {
			if ev.Kind == event.GameLog && ev.Log != nil {
				if strings.Contains(ev.Log.Text, "[12:00:00]") && strings.Contains(ev.Log.Text, "Low memory warning 0 MB") ||
					strings.Contains(ev.Log.Text, "[12:00:00]") {
					sawZeroTimestamp = true
				}
				if strings.Contains(ev.Log.Text, "--accessToken ***") {
					sawRedactedFlag = true
				}
			}
		}
		if !sawZeroTimestamp {
			t.Error("offline --accessToken 0 corrupted '0' in timestamps")
		}
		if !sawRedactedFlag {
			t.Error("expected --accessToken 0 to still be redacted in flag form")
		}
	})
}

func TestIntegrationRunnerMixedEncoding(t *testing.T) {
	exe := testExe(t)
	pub := newRecordingPublisher()

	// Test fallback decoder recognizing T27's GBK bytes for "扬声器" (D1 EF C9 F9 C6 F7).
	// Runs on all platforms (macOS, Linux, Windows) regardless of host locale.
	gbkSpeaker := []byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}
	testGBKFallback := func(b []byte) (string, bool) {
		if bytes.Equal(b, gbkSpeaker) {
			return "扬声器", true
		}
		// Reject lines containing UTF-8 Chinese so mixed-segment decoding is exercised,
		// while accepting pure ASCII + gbkSpeaker lines (simulating strict CP936).
		if bytes.Contains(b, gbkSpeaker) {
			replaced := bytes.ReplaceAll(b, gbkSpeaker, []byte("扬声器"))
			// Check that everything outside gbkSpeaker was pure ASCII.
			without := bytes.ReplaceAll(b, gbkSpeaker, nil)
			allASCII := true
			for _, c := range without {
				if c >= utf8.RuneSelf {
					allASCII = false
					break
				}
			}
			if allASCII {
				return string(replaced), true
			}
		}
		return "", false
	}

	r := NewRunner(pub, RunnerOptions{DecodeFallback: testGBKFallback})
	proc, _, err := r.Start(t.Context(), &Command{
		Path: exe,
		Env: []string{
			helperEnvKey + "=1",
			helperModeKey + "=mixed-encoding",
		},
	}, "NeoForge 26.3")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}

	var lines []string
	for _, ev := range pub.snapshot() {
		if ev.Kind == event.GameLog && ev.Log != nil {
			if !utf8.ValidString(ev.Log.Text) {
				t.Errorf("non-UTF-8 text published in game.log: %q", ev.Log.Text)
			}
			lines = append(lines, ev.Log.Text)
		}
	}

	wantLines := []string{
		"[21:45:15] [Render thread/INFO]: 启动成功 UTF-8",
		"[21:45:16] [Render thread/INFO]: OpenAL Soft on 扬声器 (Realtek(R) Audio)",
		"[日志] 设备: 扬声器",
		"raw: \ufffd\ufffd end",
	}
	if !slices.Equal(lines, wantLines) {
		t.Errorf("decoded lines:\n got: %q\nwant: %q", lines, wantLines)
	}
}

func TestIntegrationKillProcessTree(t *testing.T) {
	exe := testExe(t)
	pub := newRecordingPublisher()
	r := NewRunner(pub, RunnerOptions{})

	proc, session, err := r.Start(t.Context(), &Command{
		Path: exe,
		Env: []string{
			helperEnvKey + "=1",
			helperModeKey + "=spawn-tree",
		},
	}, "TreeTest")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	readyEv := pub.waitFor(t, "TREE_READY log", func(ev event.Event) bool {
		return ev.Kind == event.GameLog && ev.TaskID == session && ev.Log != nil && strings.HasPrefix(ev.Log.Text, "TREE_READY ")
	})
	fields := strings.Fields(readyEv.Log.Text)
	if len(fields) != 3 {
		t.Fatalf("unexpected TREE_READY line: %q", readyEv.Log.Text)
	}
	grandchildPID, err := strconv.Atoi(fields[2])
	if err != nil || grandchildPID <= 0 {
		t.Fatalf("invalid grandchild PID in %q: %v", readyEv.Log.Text, err)
	}
	if !processAlive(grandchildPID) {
		t.Fatalf("grandchild PID %d is not alive before Kill", grandchildPID)
	}

	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- proc.Wait()
	}()
	select {
	case waitErr := <-waitDone:
		if waitErr == nil {
			t.Fatal("Wait() after Kill returned nil, want non-nil error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Wait() timed out after Kill (grandchild may still hold pipes open)")
	}

	// Verify both parent and grandchild OS processes are dead.
	waitProcessDead(t, "child", proc.PID())
	waitProcessDead(t, "grandchild", grandchildPID)

	// Kill after exit must be a safe no-op.
	if err := proc.Kill(); err != nil {
		t.Errorf("Kill after exit returned %v, want nil", err)
	}

	evs := pub.snapshot()
	last := evs[len(evs)-1]
	if last.Kind != event.GameExited || last.TaskID != session {
		t.Fatalf("last event = %+v, want GameExited", last)
	}
	if last.Err == nil || last.Err.Code != "launch.killed" {
		t.Errorf("GameExited after Kill: Message=%q Err=%+v, want launch.killed", last.Message, last.Err)
	}
}

func waitProcessDead(t *testing.T, label string, pid int) {
	t.Helper()
	if !processAlive(pid) {
		return
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-ticker.C:
			if !processAlive(pid) {
				return
			}
		case <-deadline.C:
			t.Fatalf("%s process (PID %d) is still alive after Kill", label, pid)
		}
	}
}

func TestIntegrationFlood100kLinesNoBlockNoLeak(t *testing.T) {
	// Capture baseline goroutine count before starting bus/runner.
	runtime.GC()
	baseline := runtime.NumGoroutine()

	bus := event.NewBus(event.BusOptions{})
	// Stalled subscriber: never reads during the flood, proving Publish never blocks.
	stalled := bus.Subscribe(event.SubscribeOptions{
		Interval:    50 * time.Millisecond,
		MaxLogLines: 50,
	})
	// Active subscriber: consumes batches concurrently.
	active := bus.Subscribe(event.SubscribeOptions{
		Interval:    10 * time.Millisecond,
		MaxLogLines: 200,
	})

	var activeDone sync.WaitGroup
	activeDone.Add(1)
	var sawStarted, sawExited bool
	var activeLogs, activeDropped int
	go func() {
		defer activeDone.Done()
		for batch := range active.C() {
			for _, ev := range batch {
				switch ev.Kind {
				case event.GameStarted:
					sawStarted = true
				case event.GameLog:
					activeLogs++
					activeDropped += ev.Dropped
				case event.GameExited:
					sawExited = true
				}
			}
		}
	}()

	r := NewRunner(bus, RunnerOptions{})
	proc, _, err := r.Start(t.Context(), &Command{
		Path: testExe(t),
		Env: []string{
			helperEnvKey + "=1",
			helperModeKey + "=flood",
			helperLineKey + "=100000",
		},
	}, "FloodTest")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- proc.Wait() }()
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
	case <-time.After(30 * time.Second):
		_ = proc.Kill()
		t.Fatal("100k-line flood blocked or timed out")
	}

	// Drain stalled subscriber in background while closing bus so bus.Close() completes.
	var stalledDone sync.WaitGroup
	stalledDone.Add(1)
	var stalledDropped int
	var stalledStarted, stalledExited bool
	go func() {
		defer stalledDone.Done()
		for batch := range stalled.C() {
			for _, ev := range batch {
				switch ev.Kind {
				case event.GameStarted:
					stalledStarted = true
				case event.GameLog:
					stalledDropped += ev.Dropped
				case event.GameExited:
					stalledExited = true
				}
			}
		}
	}()

	bus.Close()
	activeDone.Wait()
	stalledDone.Wait()

	if !sawStarted || !sawExited {
		t.Errorf("active subscriber: started=%v exited=%v, want both true", sawStarted, sawExited)
	}
	if activeLogs+activeDropped != 100000 {
		t.Errorf("active subscriber accounted for %d lines (kept %d + dropped %d), want 100000",
			activeLogs+activeDropped, activeLogs, activeDropped)
	}
	if !stalledStarted || !stalledExited {
		t.Errorf("stalled subscriber: started=%v exited=%v, want both lifecycle events delivered", stalledStarted, stalledExited)
	}
	if stalledDropped == 0 {
		t.Error("expected stalled subscriber to report Dropped > 0 under 100k-line flood")
	}

	// Verify no goroutine leak: poll until goroutine count returns to baseline (+1 slack for runtime).
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if runtime.NumGoroutine() <= baseline+1 {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("goroutine leak: baseline=%d, current=%d", baseline, runtime.NumGoroutine())
		}
	}
}

func TestRunnerStartContextValidationEnvAndDir(t *testing.T) {
	exe := testExe(t)

	t.Run("invalid commands", func(t *testing.T) {
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{})
		for _, cmd := range []*Command{nil, {}, {Path: "   "}} {
			if _, _, err := r.Start(t.Context(), cmd, "bad"); !errors.Is(err, ErrInvalidCommand) {
				t.Errorf("Start(%+v) err = %v, want ErrInvalidCommand", cmd, err)
			}
		}
		if len(pub.snapshot()) != 0 {
			t.Errorf("published %d events on invalid command, want 0", len(pub.snapshot()))
		}
	})

	t.Run("cancelled context before Start spawns nothing", func(t *testing.T) {
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, err := r.Start(ctx, &Command{Path: exe}, "cancelled"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Start with cancelled ctx = %v, want context.Canceled", err)
		}
		if len(pub.snapshot()) != 0 {
			t.Errorf("published %d events on cancelled Start, want 0", len(pub.snapshot()))
		}
	})

	t.Run("missing executable error does not leak token", func(t *testing.T) {
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{})
		const secret = "never-leak-this-token"
		_, _, err := r.Start(t.Context(), &Command{
			Path: filepath.Join(t.TempDir(), "no-such-java-binary"),
			Args: []string{"--accessToken", secret},
		}, "missing")
		if err == nil {
			t.Fatal("Start of missing binary succeeded, want error")
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Start error leaked access token: %v", err)
		}
		if len(pub.snapshot()) != 0 {
			t.Errorf("published %d events on failed Start, want 0", len(pub.snapshot()))
		}
	})

	t.Run("process survives Start context cancellation", func(t *testing.T) {
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{})
		ctx, cancel := context.WithCancel(t.Context())
		proc, session, err := r.Start(ctx, &Command{
			Path: exe,
			Env: []string{
				helperEnvKey + "=1",
				helperModeKey + "=sleep-until-killed",
			},
		}, "SurviveCancel")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer func() {
			_ = proc.Kill()
			_ = proc.Wait()
		}()

		pub.waitFor(t, "READY", func(ev event.Event) bool {
			return ev.Kind == event.GameLog && ev.TaskID == session && ev.Log != nil && ev.Log.Text == "READY"
		})
		// Cancel the Start context (as task.Manager does when the Launch task ends).
		cancel()
		if !processAlive(proc.PID()) {
			t.Fatal("game process died when Start ctx was cancelled")
		}
	})

	t.Run("Env inheritance, extra Env, Dir and Args contract", func(t *testing.T) {
		t.Setenv("MINEGO_TEST_INHERITED", "from-parent")
		workDir := t.TempDir()
		pub := newRecordingPublisher()
		r := NewRunner(pub, RunnerOptions{})

		proc, _, err := r.Start(t.Context(), &Command{
			Path: exe,
			Args: []string{"arg1", "arg2"},
			Dir:  workDir,
			Env: []string{
				helperEnvKey + "=1",
				helperModeKey + "=env-dir",
				"MINEGO_TEST_EXTRA=extra-val",
			},
		}, "EnvDir")
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := proc.Wait(); err != nil {
			t.Fatalf("Wait: %v", err)
		}

		kv := make(map[string]string)
		for _, ev := range pub.snapshot() {
			if ev.Kind == event.GameLog && ev.Log != nil {
				if k, v, ok := strings.Cut(ev.Log.Text, "="); ok {
					kv[k] = v
				}
			}
		}
		if kv["ARGS"] != "arg1|arg2" {
			t.Errorf("ARGS = %q, want %q", kv["ARGS"], "arg1|arg2")
		}
		if kv["INHERITED"] != "from-parent" {
			t.Errorf("INHERITED = %q, want %q", kv["INHERITED"], "from-parent")
		}
		if kv["EXTRA"] != "extra-val" {
			t.Errorf("EXTRA = %q, want %q", kv["EXTRA"], "extra-val")
		}
		wantInfo, err := os.Stat(workDir)
		if err != nil {
			t.Fatal(err)
		}
		gotInfo, err := os.Stat(kv["WD"])
		if err != nil || !os.SameFile(wantInfo, gotInfo) {
			t.Errorf("WD = %q, want same dir as %q", kv["WD"], workDir)
		}
	})
}
