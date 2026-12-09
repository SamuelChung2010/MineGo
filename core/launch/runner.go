package launch

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/SamuelChung2010/MineGo/core/event"
)

const defaultMaxLineBytes = 64 * 1024

// runError is a typed failure returned by Runner.Start. It carries a stable
// ErrorCode for task failures and never embeds command arguments or tokens.
type runError struct {
	code string
	msg  string
	err  error
}

func (e *runError) Error() string {
	if e.err != nil {
		return e.msg + ": " + e.err.Error()
	}
	return e.msg
}

func (e *runError) Unwrap() error { return e.err }

// ErrorCode returns the stable machine-readable code for task failures.
func (e *runError) ErrorCode() string { return e.code }

// Retryable reports false: re-running the same failing launch command immediately
// will not fix the underlying problem.
func (e *runError) Retryable() bool { return false }

// ErrInvalidCommand is returned by Runner.Start when cmd is nil or has no
// executable path.
var ErrInvalidCommand error = &runError{
	code: "launch.invalid_command",
	msg:  "launch: invalid command",
}

// RunnerOptions configures a Runner created by NewRunner. A zero value uses
// the defaults for the current operating system.
type RunnerOptions struct {
	// Clock stamps published events. Nil uses event.SystemClock.
	Clock event.Clock
	// DecodeFallback decodes non-UTF-8 bytes from the game's output. When nil,
	// Windows falls back to the system ANSI/OEM code page (audit T27) and
	// other platforms replace invalid bytes with U+FFFD.
	DecodeFallback func([]byte) (string, bool)
	// MaxLineBytes caps the length of one output line before it is split into
	// consecutive game.log events so a very long line never aborts reading.
	// Zero or negative uses 64 KiB.
	MaxLineBytes int
}

// NewRunner returns a Runner that starts game processes, streams redacted
// stdout and stderr lines as game.log events, and publishes game.started and
// game.exited lifecycle events to pub.
//
// In Start(ctx, cmd, name), ctx governs starting the process (if ctx is
// already cancelled, Start returns ctx.Err() without spawning). Once started,
// the game process runs independently of ctx until it exits or Process.Kill is
// called, because a launch task's context is cancelled when the launch task
// itself finishes while the game keeps running.
func NewRunner(pub event.Publisher, opts RunnerOptions) Runner {
	if pub == nil {
		pub = event.Discard
	}
	clock := opts.Clock
	if clock == nil {
		clock = event.SystemClock{}
	}
	maxLine := opts.MaxLineBytes
	if maxLine <= 0 {
		maxLine = defaultMaxLineBytes
	}
	fallback := opts.DecodeFallback
	if fallback == nil {
		fallback = defaultDecodeFallback
	}
	return &runner{
		pub:            pub,
		clock:          clock,
		decodeFallback: fallback,
		maxLineBytes:   maxLine,
	}
}

type runner struct {
	pub            event.Publisher
	clock          event.Clock
	decodeFallback func([]byte) (string, bool)
	maxLineBytes   int
	nextID         atomic.Uint64
}

// Start implements Runner.
//
// Per the Builder contract, cmd.Args must not repeat cmd.Path, and an empty
// cmd.Env inherits the current environment; non-empty cmd.Env entries are
// appended to os.Environ().
func (r *runner) Start(ctx context.Context, cmd *Command, name string) (Process, string, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
	}
	if cmd == nil || strings.TrimSpace(cmd.Path) == "" {
		return nil, "", ErrInvalidCommand
	}

	// Do not use exec.CommandContext: the game must outlive the launch task's ctx.
	execCmd := exec.Command(cmd.Path, cmd.Args...)
	if cmd.Dir != "" {
		execCmd.Dir = cmd.Dir
	}
	if len(cmd.Env) > 0 {
		execCmd.Env = append(os.Environ(), cmd.Env...)
	}
	configureProcessCmd(execCmd)

	stdout, err := execCmd.StdoutPipe()
	if err != nil {
		return nil, "", &runError{
			code: "launch.start_failed",
			msg:  "launch: stdout pipe",
			err:  err,
		}
	}
	stderr, err := execCmd.StderrPipe()
	if err != nil {
		return nil, "", &runError{
			code: "launch.start_failed",
			msg:  "launch: stderr pipe",
			err:  err,
		}
	}

	tree, _ := prepareProcessTree()
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			tree.close()
			return nil, "", err
		}
	}

	if err := execCmd.Start(); err != nil {
		tree.close()
		return nil, "", &runError{
			code: "launch.start_failed",
			msg:  fmt.Sprintf("launch: start %q", cmd.Path),
			err:  err,
		}
	}

	pid := execCmd.Process.Pid
	tree.attach(pid)

	sessionID := "g" + strconv.FormatUint(r.nextID.Add(1), 10)
	redactor := newLineRedactor(extractSecrets(cmd))

	// Publish game.started synchronously before spawning pipe readers so it is
	// guaranteed to precede every game.log and game.exited event of this session.
	r.pub.Publish(event.Event{
		Time:   r.clock.Now(),
		Kind:   event.GameStarted,
		TaskID: sessionID,
		Name:   name,
	})

	p := &process{
		pid:  pid,
		cmd:  execCmd,
		tree: tree,
		done: make(chan struct{}),
	}

	var pipesWG sync.WaitGroup
	pipesWG.Add(2)
	go func() {
		defer pipesWG.Done()
		r.streamOutput(stdout, sessionID, name, event.Info, true, redactor)
	}()
	go func() {
		defer pipesWG.Done()
		r.streamOutput(stderr, sessionID, name, event.Error, false, redactor)
	}()

	go func() {
		// Drain both pipes before calling cmd.Wait (required by os/exec) and
		// before publishing game.exited so no game.log arrives after exit.
		pipesWG.Wait()
		waitErr := execCmd.Wait()

		p.mu.Lock()
		p.exited = true
		p.tree.close()
		wasKilled := p.killed
		p.mu.Unlock()

		msg, errInfo := exitEventInfo(execCmd.ProcessState, waitErr, wasKilled)
		r.pub.Publish(event.Event{
			Time:    r.clock.Now(),
			Kind:    event.GameExited,
			TaskID:  sessionID,
			Name:    name,
			Message: msg,
			Err:     errInfo,
		})

		p.waitErr = waitErr
		close(p.done)
	}()

	return p, sessionID, nil
}

type process struct {
	pid  int
	cmd  *exec.Cmd
	done chan struct{}

	// waitErr is written before done is closed and read only after <-done.
	waitErr error

	mu     sync.Mutex
	tree   *processTree
	killed bool
	exited bool
}

func (p *process) PID() int { return p.pid }

func (p *process) Wait() error {
	<-p.done
	return p.waitErr
}

func (p *process) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exited {
		return nil
	}
	p.killed = true
	return p.tree.kill(p.cmd)
}

func exitEventInfo(ps *os.ProcessState, waitErr error, wasKilled bool) (string, *event.ErrorInfo) {
	if waitErr == nil {
		msg := "exit status 0"
		if ps != nil && ps.String() != "" {
			msg = ps.String()
		}
		return msg, nil
	}

	msg := waitErr.Error()
	if ps != nil && ps.String() != "" {
		msg = ps.String()
	}

	if wasKilled {
		return msg, &event.ErrorInfo{
			Code:    "launch.killed",
			Message: "game process was killed",
		}
	}

	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		if exitErr.ExitCode() >= 0 {
			return msg, &event.ErrorInfo{
				Code:    "launch.exited",
				Message: "game exited with " + msg,
			}
		}
		return msg, &event.ErrorInfo{
			Code:    "launch.signaled",
			Message: "game terminated by " + msg,
		}
	}

	return msg, &event.ErrorInfo{
		Code:    "launch.wait_failed",
		Message: waitErr.Error(),
	}
}

func (r *runner) streamOutput(
	pipe io.Reader,
	sessionID, name string,
	defaultLevel event.Level,
	inferLevel bool,
	redactor lineRedactor,
) {
	br := bufio.NewReaderSize(pipe, r.maxLineBytes)
	var line []byte
	var carry []byte

	emit := func(raw []byte) {
		raw = bytes.TrimSuffix(raw, []byte{'\r'})
		text := decodeLine(raw, r.decodeFallback)
		text = redactor.redact(text)
		lvl := defaultLevel
		if inferLevel {
			lvl = inferLogLevel(text, defaultLevel)
		}
		r.pub.Publish(event.Event{
			Time:   r.clock.Now(),
			Kind:   event.GameLog,
			TaskID: sessionID,
			Name:   name,
			Log: &event.LogLine{
				Level:  lvl,
				Source: "game",
				Text:   text,
			},
		})
	}

	for {
		frag, err := br.ReadSlice('\n')
		if len(frag) > 0 {
			if len(carry) > 0 {
				line = append(line, carry...)
				carry = carry[:0]
			}
			line = append(line, frag...)
		}

		if err == nil {
			// Complete line ending with '\n'.
			emit(line[:len(line)-1])
			line = line[:0]
			continue
		}

		if errors.Is(err, bufio.ErrBufferFull) {
			if len(line) >= r.maxLineBytes {
				splitAt := utf8SafeSplit(line)
				emit(line[:splitAt])
				if splitAt < len(line) {
					carry = append(carry[:0], line[splitAt:]...)
				}
				line = line[:0]
			}
			continue
		}

		// EOF or pipe read error: flush any trailing partial line without '\n'.
		if len(carry) > 0 {
			line = append(line, carry...)
			carry = carry[:0]
		}
		if len(line) > 0 {
			if line[len(line)-1] == '\n' {
				line = line[:len(line)-1]
			}
			emit(line)
		}
		return
	}
}

// utf8SafeSplit returns an index <= len(b) that avoids splitting a valid
// multi-byte UTF-8 sequence at the end of a long line chunk.
func utf8SafeSplit(b []byte) int {
	n := len(b)
	if n <= 4 {
		return n
	}
	// Check up to the last 3 bytes for an incomplete UTF-8 rune start.
	for back := 1; back <= 3 && back < n; back++ {
		if utf8.RuneStart(b[n-back]) {
			if !utf8.FullRune(b[n-back:]) {
				return n - back
			}
			return n
		}
	}
	return n
}

// decodeLine converts a raw output line to a valid UTF-8 string. Valid UTF-8
// passes through untouched; invalid UTF-8 is decoded as a whole with fallback
// first (preserving code pages like GBK on Windows, audit T27), and otherwise
// decoded segment by segment with invalid bytes replaced by U+FFFD.
func decodeLine(raw []byte, fallback func([]byte) (string, bool)) string {
	if len(raw) == 0 {
		return ""
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	if fallback != nil {
		if s, ok := fallback(raw); ok && utf8.ValidString(s) {
			return s
		}
	}
	return decodeMixedSegments(raw, fallback)
}

func decodeMixedSegments(raw []byte, fallback func([]byte) (string, bool)) string {
	var b strings.Builder
	b.Grow(len(raw))

	i := 0
	for i < len(raw) {
		if raw[i] < utf8.RuneSelf {
			start := i
			for i < len(raw) && raw[i] < utf8.RuneSelf {
				i++
			}
			b.Write(raw[start:i])
			continue
		}
		r, size := utf8.DecodeRune(raw[i:])
		if r != utf8.RuneError || size > 1 {
			b.WriteRune(r)
			i += size
			continue
		}
		// Collect a contiguous span of non-UTF-8 bytes until the next ASCII or
		// valid multi-byte UTF-8 rune.
		start := i
		i++
		for i < len(raw) && raw[i] >= utf8.RuneSelf {
			r2, s2 := utf8.DecodeRune(raw[i:])
			if r2 != utf8.RuneError || s2 > 1 {
				break
			}
			i++
		}
		span := raw[start:i]
		if fallback != nil {
			if s, ok := fallback(span); ok && utf8.ValidString(s) {
				b.WriteString(s)
				continue
			}
		}
		for range len(span) {
			b.WriteRune(utf8.RuneError)
		}
	}
	return b.String()
}

func inferLogLevel(text string, fallback event.Level) event.Level {
	// Fast path: Minecraft Log4j2 lines contain "[Thread/LEVEL]".
	if strings.IndexByte(text, '/') < 0 {
		return fallback
	}
	switch {
	case strings.Contains(text, "/FATAL]"), strings.Contains(text, "/ERROR]"):
		return event.Error
	case strings.Contains(text, "/WARN]"):
		return event.Warn
	case strings.Contains(text, "/DEBUG]"), strings.Contains(text, "/TRACE]"):
		return event.Debug
	default:
		return fallback
	}
}
