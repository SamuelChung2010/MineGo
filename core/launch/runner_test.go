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
		// 3) Mixed line: UTF-8 "正常" + space + GBK "扬声器" (CP936 accepts the whole line
		//    and would garble "正常" into "姝ｅ父" if decoded as a whole!).
		mixedSpace := append([]byte("正常 "), 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7)
		mixedSpace = append(mixedSpace, '\n')
		_, _ = os.Stdout.Write(mixedSpace)
		// 4) Mixed line with no space: UTF-8 "正常" + GBK "扬声器".
		mixedAdj := append([]byte("正常"), 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7)
		mixedAdj = append(mixedAdj, '\n')
		_, _ = os.Stdout.Write(mixedAdj)
		// 5) Reversed adjacent: GBK "扬声器" + UTF-8 "正常".
		mixedRev := append([]byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}, []byte("正常\n")...)
		_, _ = os.Stdout.Write(mixedRev)
		// 6) Pure GBK "一扬声器" (D2 BB overlaps valid 2-byte UTF-8).
		yiSpeaker := append([]byte{0xd2, 0xbb, 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}, '\n')
		_, _ = os.Stdout.Write(yiSpeaker)
		// 7) 2-byte UTF-8 Latin-1 adjacent to GBK: "café" + GBK "扬声器".
		cafeSpeaker := append([]byte("café"), 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7, '\n')
		_, _ = os.Stdout.Write(cafeSpeaker)
		// 8) GBK "扬声器" + 2-byte UTF-8 Latin-1 "élan".
		speakerElan := append([]byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}, []byte("élan\n")...)
		_, _ = os.Stdout.Write(speakerElan)
		// 9) Pure GBK "毛扬声器" (C3 AB overlaps 2-byte UTF-8 'ë' without Latin context).
		maoSpeaker := append([]byte{0xc3, 0xab, 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}, '\n')
		_, _ = os.Stdout.Write(maoSpeaker)
		// 10) Mid-span UTF-8 sandwiched between GBK spans: GBK "扬声器" + UTF-8 "正常" + GBK "扬声器".
		midUTF8 := append([]byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}, []byte("正常")...)
		midUTF8 = append(midUTF8, 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7, '\n')
		_, _ = os.Stdout.Write(midUTF8)
		// 11) GBK "扬声器" + UTF-8 "中Main" ('M'=0x4D must not be treated as a DBCS trail byte).
		gbkZhongMain := append([]byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}, []byte("中Main\n")...)
		_, _ = os.Stdout.Write(gbkZhongMain)
		// 12) Unrecognized invalid UTF-8 bytes.
		_, _ = os.Stdout.Write([]byte("raw: \xff\xfe end\n"))
		return exitCode

	case "small-utf8":
		fmt.Fprintln(os.Stdout, "a🙂b")
		return 0

	case "long-secrets":
		const (
			fakeJWT = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJsb25nX2xpbmUifQ.sig_payload_99887766" // devflow:allow-secret
		)
		var bareToken string
		for i := 0; i < len(os.Args)-1; i++ {
			if os.Args[i] == "--accessToken" {
				bareToken = os.Args[i+1]
				break
			}
		}
		// 1) --accessToken <val> crossing a 128-byte split boundary.
		fmt.Fprintf(os.Stdout, "%s --accessToken split-flag-secret-11111 %s\n",
			strings.Repeat("A", 120), strings.Repeat("B", 700))
		// 2) --accessToken=<val> crossing split boundary.
		fmt.Fprintf(os.Stdout, "%s --accessToken=split-eq-secret-22222 %s\n",
			strings.Repeat("C", 118), strings.Repeat("D", 700))
		// 3) Bare secret from cmd.Args embedded with NO spaces across split boundary.
		fmt.Fprintf(os.Stdout, "%s%s%s\n",
			strings.Repeat("E", 122), bareToken, strings.Repeat("F", 700))
		// 4) JSON "access_token": "<val>" with spaces, commas and escaped quotes crossing split boundary.
		fmt.Fprintf(os.Stdout, `%s {"access_token": "split json secret, with \"escaped\" quote 33333"} %s`+"\n",
			strings.Repeat("G", 116), strings.Repeat("H", 700))
		// 5) Standalone JWT crossing split boundary.
		fmt.Fprintf(os.Stdout, "%s %s %s\n",
			strings.Repeat("I", 120), fakeJWT, strings.Repeat("J", 700))
		// 6) Oversized non-whitespace token value larger than MaxLineBytes+holdback.
		fmt.Fprintf(os.Stdout, "%s --accessToken=%s tail-ok\n",
			strings.Repeat("K", 120), strings.Repeat("Z", 1200))
		// 7) Oversized quoted password containing spaces, commas and escaped quotes (> MaxLineBytes+holdback).
		bigQuoted := strings.Repeat(`secret part, \"quoted\" chunk `, 45)
		fmt.Fprintf(os.Stdout, `%s --password "%s" after-quoted-ok`+"\n",
			strings.Repeat("L", 120), bigQuoted)
		return 0

	case "exit-with-grandchild":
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
		// Grandchild inherits stdout/stderr and keeps them open after parent exits.
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "spawn grandchild: %v\n", err)
			return 2
		}
		fmt.Fprintf(os.Stdout, "MAIN_EXITING %d\n", child.Process.Pid)
		// Exit immediately without waiting for grandchild.
		return 0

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

	// Realistic CP936-like fallback decoder:
	//  - Decodes GBK "扬声器" (D1 EF C9 F9 C6 F7), "一" (D2 BB), "毛" (C3 AB), "茅" (C3 A9).
	//  - Deliberately ACCEPTS UTF-8 "正常" as GBK "姝ｅ父" and UTF-8 "é" (C3 A9)
	//    as GBK "茅" (just like real Windows CP936!) to prove decodeLine preserves
	//    valid UTF-8 segments before invoking fallback.
	gbkSpeaker := []byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}
	gbkYi := []byte{0xd2, 0xbb}
	gbkMao := []byte{0xc3, 0xab}  // also UTF-8 'ë'
	gbkMiao := []byte{0xc3, 0xa9} // also UTF-8 'é'
	utf8Normal := []byte("正常")
	realisticCP936 := func(b []byte) (string, bool) {
		var out bytes.Buffer
		for i := 0; i < len(b); {
			switch {
			case bytes.HasPrefix(b[i:], gbkSpeaker):
				out.WriteString("扬声器")
				i += len(gbkSpeaker)
			case bytes.HasPrefix(b[i:], gbkYi):
				out.WriteString("一")
				i += len(gbkYi)
			case bytes.HasPrefix(b[i:], gbkMao):
				out.WriteString("毛")
				i += len(gbkMao)
			case bytes.HasPrefix(b[i:], gbkMiao):
				out.WriteString("茅")
				i += len(gbkMiao)
			case bytes.HasPrefix(b[i:], utf8Normal):
				// Real CP936 misinterprets UTF-8 "正常" as "姝ｅ父".
				out.WriteString("姝ｅ父")
				i += len(utf8Normal)
			case b[i] < utf8.RuneSelf:
				out.WriteByte(b[i])
				i++
			default:
				return "", false
			}
		}
		return out.String(), true
	}

	r := NewRunner(pub, RunnerOptions{DecodeFallback: realisticCP936})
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
		"正常 扬声器",
		"正常扬声器",
		"扬声器正常",
		"一扬声器",
		"café扬声器",
		"扬声器élan",
		"毛扬声器",
		"扬声器正常扬声器",
		"扬声器中Main",
		"raw: \ufffd\ufffd end",
	}
	if !slices.Equal(lines, wantLines) {
		t.Errorf("decoded lines:\n got: %q\nwant: %q", lines, wantLines)
	}
}

func TestStreamOutputCodePageCharacterBoundaries(t *testing.T) {
	cp1252 := func(src []byte) (string, bool) {
		// CP1252 matches the Unicode code points for the bytes used here.
		var text strings.Builder
		for _, b := range src {
			text.WriteRune(rune(b))
		}
		return text.String(), true
	}
	gbk := func(src []byte) (string, bool) {
		var text strings.Builder
		for len(src) >= 2 && src[0] == 0x81 && src[1] == 0x41 {
			text.WriteRune('丄')
			src = src[2:]
		}
		return text.String(), len(src) == 0
	}
	cases := []struct {
		name     string
		padding  string
		raw      string
		want     string
		fallback func([]byte) (string, bool)
	}{
		{
			name:     "UTF-8 after CP1252",
			raw:      "caf\xe9中Main\n",
			want:     "café中Main",
			fallback: cp1252,
		},
		{
			name:     "CP936 trail after the default read boundary",
			padding:  strings.Repeat("x", defaultMaxLineBytes-1),
			raw:      "\x81\x41中Main\r\n",
			want:     "丄中Main",
			fallback: gbk,
		},
		{
			name:     "incomplete CP936 character at EOF",
			padding:  strings.Repeat("x", defaultMaxLineBytes-1),
			raw:      "\x81",
			want:     "\ufffd",
			fallback: gbk,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pub := newRecordingPublisher()
			r := NewRunner(pub, RunnerOptions{DecodeFallback: tc.fallback}).(*runner)
			r.streamOutput(strings.NewReader(tc.padding+tc.raw), "test", "Test", event.Info, true, lineRedactor{})
			var text strings.Builder
			for _, ev := range pub.snapshot() {
				if !utf8.ValidString(ev.Log.Text) {
					t.Fatal("game.log contains invalid UTF-8")
				}
				text.WriteString(ev.Log.Text)
			}
			got, ok := strings.CutPrefix(text.String(), tc.padding)
			if !ok {
				t.Fatal("game.log lost the text before the read boundary")
			}
			if got != tc.want {
				t.Errorf("game.log suffix = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDecodeLineLinearTimeOnLargeMixedInput(t *testing.T) {
	// 24 KiB line mixing invalid bytes and long UTF-8 suffixes; previously
	// O(n^2) suffix rescanning took ~34 ms on 24 KiB. With O(n) scanning it
	// finishes in sub-millisecond time.
	chunk := append([]byte{0xff, 0xfe}, []byte(strings.Repeat("正常", 30))...)
	raw := bytes.Repeat(chunk, 130) // ~24 KiB

	start := time.Now()
	decoder := logDecoder{}
	got := decoder.decodeLine(raw)
	elapsed := time.Since(start)

	if !utf8.ValidString(got) {
		t.Fatal("decodeLine returned invalid UTF-8")
	}
	if !strings.Contains(got, "\ufffd\ufffd") || !strings.Contains(got, "正常") {
		t.Fatalf("unexpected decoded output length %d", len(got))
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("decodeLine on %d-byte mixed line took %v (expected O(n))", len(raw), elapsed)
	}
}

func TestIntegrationSmallMaxLineBytesValidUTF8(t *testing.T) {
	exe := testExe(t)
	for _, limit := range []int{4, 2} {
		t.Run(fmt.Sprintf("MaxLineBytes=%d", limit), func(t *testing.T) {
			pub := newRecordingPublisher()
			r := NewRunner(pub, RunnerOptions{MaxLineBytes: limit})
			proc, _, err := r.Start(t.Context(), &Command{
				Path: exe,
				Env: []string{
					helperEnvKey + "=1",
					helperModeKey + "=small-utf8",
				},
			}, "SmallUTF8")
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			if err := proc.Wait(); err != nil {
				t.Fatalf("Wait: %v", err)
			}
			var joined strings.Builder
			for _, ev := range pub.snapshot() {
				if ev.Kind == event.GameLog && ev.Log != nil {
					if !utf8.ValidString(ev.Log.Text) {
						t.Errorf("MaxLineBytes=%d emitted invalid UTF-8 chunk: %q", limit, ev.Log.Text)
					}
					joined.WriteString(ev.Log.Text)
				}
			}
			if joined.String() != "a🙂b" {
				t.Errorf("MaxLineBytes=%d joined = %q, want %q", limit, joined.String(), "a🙂b")
			}
		})
	}
}

func TestIntegrationLongLineRedactionAcrossSplits(t *testing.T) {
	exe := testExe(t)
	pub := newRecordingPublisher()
	r := NewRunner(pub, RunnerOptions{MaxLineBytes: 128})

	const (
		bareSecret = "bare-split-secret-token-77777"
		fakeJWT    = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJsb25nX2xpbmUifQ.sig_payload_99887766" // devflow:allow-secret
	)
	proc, _, err := r.Start(t.Context(), &Command{
		Path: exe,
		Args: []string{"--accessToken", bareSecret},
		Env: []string{
			helperEnvKey + "=1",
			helperModeKey + "=long-secrets",
		},
	}, "LongSecrets")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}

	var all strings.Builder
	for _, ev := range pub.snapshot() {
		if ev.Kind == event.GameLog && ev.Log != nil {
			all.WriteString(ev.Log.Text)
			all.WriteByte('\n')
		}
	}
	got := all.String()

	forbidden := []string{
		"split-flag-secret-11111",
		"split-eq-secret-22222",
		bareSecret,
		"split json secret",
		"33333",
		fakeJWT,
		"sig_payload_99887766",
		strings.Repeat("Z", 16),
		"secret part",
		`\"quoted\" chunk`,
	}
	for _, leak := range forbidden {
		if strings.Contains(got, leak) {
			t.Errorf("long-line split leaked secret fragment %q", leak)
		}
	}
	if !strings.Contains(got, "tail-ok") {
		t.Error("expected text after oversized redacted token (tail-ok) to still be delivered")
	}
	if !strings.Contains(got, "after-quoted-ok") {
		t.Error("expected text after oversized quoted password (after-quoted-ok) to still be delivered")
	}
}

func TestIntegrationMainExitWhileGrandchildHoldsPipes(t *testing.T) {
	runtime.GC()
	baseline := runtime.NumGoroutine()

	exe := testExe(t)
	pub := newRecordingPublisher()
	r := NewRunner(pub, RunnerOptions{ExitDrainTimeout: 100 * time.Millisecond})

	proc, session, err := r.Start(t.Context(), &Command{
		Path: exe,
		Env: []string{
			helperEnvKey + "=1",
			helperModeKey + "=exit-with-grandchild",
		},
	}, "DetachedGrandchild")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	readyEv := pub.waitFor(t, "MAIN_EXITING log", func(ev event.Event) bool {
		return ev.Kind == event.GameLog && ev.TaskID == session && ev.Log != nil && strings.HasPrefix(ev.Log.Text, "MAIN_EXITING ")
	})
	fields := strings.Fields(readyEv.Log.Text)
	if len(fields) != 2 {
		t.Fatalf("unexpected MAIN_EXITING line: %q", readyEv.Log.Text)
	}
	grandchildPID, err := strconv.Atoi(fields[1])
	if err != nil || grandchildPID <= 0 {
		t.Fatalf("invalid grandchild PID in %q: %v", readyEv.Log.Text, err)
	}
	t.Cleanup(func() {
		killPIDForCleanup(grandchildPID)
	})

	waitDone := make(chan error, 1)
	go func() { waitDone <- proc.Wait() }()
	select {
	case waitErr := <-waitDone:
		if waitErr != nil {
			t.Fatalf("Wait() = %v, want nil (main exited 0)", waitErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Wait() blocked when grandchild held inherited pipes open")
	}

	evs := pub.snapshot()
	if len(evs) < 3 {
		t.Fatalf("got %d events, want at least 3: %+v", len(evs), evs)
	}
	if evs[0].Kind != event.GameStarted {
		t.Errorf("first event = %+v, want GameStarted", evs[0])
	}
	last := evs[len(evs)-1]
	if last.Kind != event.GameExited || last.TaskID != session || last.Message != "exit status 0" || last.Err != nil {
		t.Fatalf("last event = %+v, want clean GameExited (exit status 0, Err=nil)", last)
	}
	for _, ev := range evs[1 : len(evs)-1] {
		if ev.Kind != event.GameLog {
			t.Errorf("unexpected non-GameLog event before GameExited: %+v", ev)
		}
	}

	// Ensure no reader/monitor goroutines leaked after bounded pipe close.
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
			t.Fatalf("goroutine leak after bounded drain: baseline=%d current=%d", baseline, runtime.NumGoroutine())
		}
	}
}

type cancelOnNthErrCtx struct {
	context.Context
	failAt int
	calls  int
}

func (c *cancelOnNthErrCtx) Err() error {
	c.calls++
	if c.calls >= c.failAt {
		return context.Canceled
	}
	return nil
}

func TestRunnerPreStartCancelNoFDLeak(t *testing.T) {
	before, ok := countOpenFDs(t)
	if !ok {
		t.Skip("FD counting not available on this platform")
	}
	r := NewRunner(nil, RunnerOptions{})
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	for range 20 {
		// 1) Cancelled before pipe creation.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, _ = r.Start(ctx, &Command{Path: missing}, "cancelled-early")
		// 2) Cancelled on the second ctx.Err() check AFTER both pipes are created.
		lateCtx := &cancelOnNthErrCtx{Context: t.Context(), failAt: 2}
		if _, _, err := r.Start(lateCtx, &Command{Path: missing}, "cancelled-late"); !errors.Is(err, context.Canceled) {
			t.Fatalf("late cancel Start = %v, want context.Canceled", err)
		}
		// 3) Start failure after pipes are created.
		_, _, _ = r.Start(t.Context(), &Command{Path: missing}, "missing")
	}

	after, ok := countOpenFDs(t)
	if !ok {
		t.Skip("FD counting not available on this platform")
	}
	if after > before+4 {
		t.Fatalf("file descriptor leak across pre-Start failures/cancellations: before=%d after=%d", before, after)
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
