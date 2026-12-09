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
	"time"
	"unicode/utf8"

	"github.com/SamuelChung2010/MineGo/core/event"
)

const (
	defaultMaxLineBytes     = 64 * 1024
	defaultExitDrainTimeout = 250 * time.Millisecond
	minRedactHoldback       = 512
	maxRedactHoldback       = 32 * 1024
)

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
	// ExitDrainTimeout bounds how long the runner waits for stdout/stderr
	// pipes to close after the main game process exits (for example when a
	// detached grandchild still holds inherited pipe handles open). Zero or
	// negative uses 250 ms.
	ExitDrainTimeout time.Duration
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
	drainTimeout := opts.ExitDrainTimeout
	if drainTimeout <= 0 {
		drainTimeout = defaultExitDrainTimeout
	}
	fallback := opts.DecodeFallback
	if fallback == nil {
		fallback = defaultDecodeFallback
	}
	return &runner{
		pub:              pub,
		clock:            clock,
		decodeFallback:   fallback,
		maxLineBytes:     maxLine,
		exitDrainTimeout: drainTimeout,
	}
}

type runner struct {
	pub              event.Publisher
	clock            event.Clock
	decodeFallback   func([]byte) (string, bool)
	maxLineBytes     int
	exitDrainTimeout time.Duration
	nextID           atomic.Uint64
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

	// Create explicit os.Pipe pairs instead of exec.Cmd.StdoutPipe/StderrPipe so:
	//  1. Every pre-Start error or cancellation closes all pipe ends immediately.
	//  2. execCmd.Wait() can run independently of pipe draining when a descendant
	//     still holds inherited stdout/stderr handles after the main process exits.
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, "", &runError{
			code: "launch.start_failed",
			msg:  "launch: stdout pipe",
			err:  err,
		}
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = outR.Close()
		_ = outW.Close()
		return nil, "", &runError{
			code: "launch.start_failed",
			msg:  "launch: stderr pipe",
			err:  err,
		}
	}

	var tree *processTree
	cleanupPreStart := func() {
		_ = outR.Close()
		_ = outW.Close()
		_ = errR.Close()
		_ = errW.Close()
		if tree != nil {
			tree.close()
		}
	}

	tree, err = prepareProcessTree()
	if err != nil {
		cleanupPreStart()
		return nil, "", &runError{
			code: "launch.job_failed",
			msg:  "launch: cannot guarantee process tree termination",
			err:  err,
		}
	}

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			cleanupPreStart()
			return nil, "", err
		}
	}

	// Do not use exec.CommandContext: the game must outlive the launch task's ctx.
	execCmd := exec.Command(cmd.Path, cmd.Args...)
	if cmd.Dir != "" {
		execCmd.Dir = cmd.Dir
	}
	if len(cmd.Env) > 0 {
		execCmd.Env = append(os.Environ(), cmd.Env...)
	}
	execCmd.Stdout = outW
	execCmd.Stderr = errW
	configureProcessCmd(execCmd)

	if err := execCmd.Start(); err != nil {
		cleanupPreStart()
		return nil, "", &runError{
			code: "launch.start_failed",
			msg:  fmt.Sprintf("launch: start %q", cmd.Path),
			err:  err,
		}
	}

	// Parent no longer needs the write ends; closing them ensures EOF when the
	// child (and any descendants) exit.
	_ = outW.Close()
	_ = errW.Close()

	pid := execCmd.Process.Pid
	if err := tree.attachAndResume(pid); err != nil {
		_ = execCmd.Process.Kill()
		_ = execCmd.Wait()
		tree.close()
		_ = outR.Close()
		_ = errR.Close()
		return nil, "", &runError{
			code: "launch.job_failed",
			msg:  "launch: cannot guarantee process tree termination",
			err:  err,
		}
	}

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
		r.streamOutput(outR, sessionID, name, event.Info, true, redactor)
	}()
	go func() {
		defer pipesWG.Done()
		r.streamOutput(errR, sessionID, name, event.Error, false, redactor)
	}()

	pipesDone := make(chan struct{})
	go func() {
		pipesWG.Wait()
		close(pipesDone)
	}()

	go func() {
		// Wait for the main game process independently of pipe EOF so Wait()
		// cannot hang indefinitely if a detached grandchild keeps stdout/stderr open.
		waitErr := execCmd.Wait()

		p.mu.Lock()
		p.exited = true
		wasKilled := p.killed
		p.mu.Unlock()

		// Give pipe readers a bounded window to drain any final buffered output
		// from the exited game, then force-close readers if a descendant still
		// holds the pipes open. Always wait for pipesDone before publishing
		// game.exited so no game.log can arrive after game.exited.
		drainTimer := time.NewTimer(r.exitDrainTimeout)
		select {
		case <-pipesDone:
			drainTimer.Stop()
			p.mu.Lock()
			p.tree.close()
			p.mu.Unlock()
			closePipeReader(outR)
			closePipeReader(errR)
		case <-drainTimer.C:
			p.mu.Lock()
			p.tree.close()
			p.mu.Unlock()
			closePipeReader(outR)
			closePipeReader(errR)
			<-pipesDone
		}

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
	holdback := max(redactor.maxSecretLen+64, minRedactHoldback)
	if holdback > maxRedactHoldback {
		holdback = maxRedactHoldback
	}

	var rawLine []byte
	var rawCarry []byte
	var textPending string
	var inRedactedToken bool

	publishText := func(text string) {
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

	publishChunked := func(text string) {
		if len(text) <= r.maxLineBytes {
			publishText(text)
			return
		}
		for len(text) > 0 {
			if len(text) <= r.maxLineBytes {
				publishText(text)
				return
			}
			cut := utf8SafeStringSplit(text[:r.maxLineBytes])
			if cut == 0 {
				cut = r.maxLineBytes
			}
			publishText(text[:cut])
			text = text[cut:]
		}
	}

	appendDecoded := func(chunk string) {
		if inRedactedToken {
			idx := strings.IndexFunc(chunk, func(c rune) bool {
				return c < utf8.RuneSelf && isTokenDelimiter(byte(c))
			})
			if idx < 0 {
				// Still inside an oversized redacted token value; discard safely.
				return
			}
			inRedactedToken = false
			chunk = chunk[idx:]
		}
		textPending += chunk
	}

	flushLongPending := func() {
		for len(textPending) >= r.maxLineBytes+holdback {
			maxCut := len(textPending) - holdback
			minCut := min(r.maxLineBytes/2, maxCut)
			if cut, ok := splitSafeRedactionCut(textPending, minCut, maxCut); ok {
				publishChunked(redactor.redact(textPending[:cut]))
				textPending = textPending[cut:]
				continue
			}
			// No safe delimiter in range: check if a sensitive flag/key leads
			// into an oversized non-whitespace token value.
			if hdr, ok := findOversizedSensitiveValue(textPending); ok {
				publishChunked(redactor.redact(hdr) + Redacted)
				textPending = ""
				inRedactedToken = true
				return
			}
			// Giant non-whitespace run without a sensitive flag prefix: redact
			// the entire buffer (which contains any secret up to holdback bytes
			// crossing the split point) and emit only the safe prefix.
			redacted := redactor.redact(textPending)
			if len(redacted) <= holdback {
				textPending = redacted
				return
			}
			limit := min(r.maxLineBytes, len(redacted)-holdback)
			cut := utf8SafeStringSplit(redacted[:limit])
			if cut == 0 {
				cut = limit
			}
			publishText(redacted[:cut])
			textPending = redacted[cut:]
		}
	}

	flushLineEnd := func() {
		if inRedactedToken {
			inRedactedToken = false
			if textPending == "" {
				return
			}
		}
		publishChunked(redactor.redact(textPending))
		textPending = ""
	}

	for {
		frag, err := br.ReadSlice('\n')
		if len(frag) > 0 {
			if len(rawCarry) > 0 {
				rawLine = append(rawLine, rawCarry...)
				rawCarry = rawCarry[:0]
			}
			rawLine = append(rawLine, frag...)
		}

		if err == nil {
			// Complete line ending with '\n'.
			trimmed := bytes.TrimSuffix(rawLine[:len(rawLine)-1], []byte{'\r'})
			if textPending == "" && !inRedactedToken {
				// Fast path for normal lines (< maxLineBytes): decode, redact, publish.
				publishChunked(redactor.redact(decodeLine(trimmed, r.decodeFallback)))
			} else {
				appendDecoded(decodeLine(trimmed, r.decodeFallback))
				flushLineEnd()
			}
			rawLine = rawLine[:0]
			continue
		}

		if errors.Is(err, bufio.ErrBufferFull) {
			if len(rawLine) >= r.maxLineBytes {
				splitAt := utf8SafeSplit(rawLine)
				appendDecoded(decodeLine(rawLine[:splitAt], r.decodeFallback))
				if splitAt < len(rawLine) {
					rawCarry = append(rawCarry[:0], rawLine[splitAt:]...)
				}
				rawLine = rawLine[:0]
				flushLongPending()
			}
			continue
		}

		// EOF or pipe closed/error: flush any trailing partial line without '\n'.
		if len(rawCarry) > 0 {
			rawLine = append(rawLine, rawCarry...)
			rawCarry = rawCarry[:0]
		}
		if len(rawLine) > 0 {
			if rawLine[len(rawLine)-1] == '\n' {
				rawLine = rawLine[:len(rawLine)-1]
			}
			rawLine = bytes.TrimSuffix(rawLine, []byte{'\r'})
			appendDecoded(decodeLine(rawLine, r.decodeFallback))
		}
		if len(textPending) > 0 {
			flushLineEnd()
		}
		return
	}
}

// utf8SafeSplit returns an index <= len(b) that avoids splitting a valid
// multi-byte UTF-8 sequence at the end of a long byte chunk.
func utf8SafeSplit(b []byte) int {
	n := len(b)
	if n <= 4 {
		return n
	}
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

func utf8SafeStringSplit(s string) int {
	n := len(s)
	if n <= 4 {
		return n
	}
	for back := 1; back <= 3 && back < n; back++ {
		if utf8.RuneStart(s[n-back]) {
			if !utf8.FullRuneInString(s[n-back:]) {
				return n - back
			}
			return n
		}
	}
	return n
}

// decodeLine converts a raw output line to a valid UTF-8 string. Valid UTF-8
// lines pass through unchanged. On mixed lines (audit T27), valid UTF-8 runs
// are preserved before decoding non-UTF-8 spans with fallback, so a system
// code page like CP936 cannot misinterpret valid UTF-8 text (such as "正常")
// as code-page characters.
func decodeLine(raw []byte, fallback func([]byte) (string, bool)) string {
	if len(raw) == 0 {
		return ""
	}
	if utf8.Valid(raw) {
		return string(raw)
	}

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

		// Scan a valid multi-byte UTF-8 run starting at i.
		j := i
		all3Plus := true
		for j < len(raw) && raw[j] >= utf8.RuneSelf {
			r, size := utf8.DecodeRune(raw[j:])
			if r == utf8.RuneError && size == 1 {
				break
			}
			if size < 3 {
				all3Plus = false
			}
			j += size
		}

		// Case 1: The entire contiguous non-ASCII run is valid UTF-8.
		if j > i && (j == len(raw) || raw[j] < utf8.RuneSelf) {
			b.Write(raw[i:j])
			i = j
			continue
		}
		// Case 2: Valid 3/4-byte UTF-8 prefix immediately adjacent to code-page bytes.
		if j > i && all3Plus {
			b.Write(raw[i:j])
			i = j
			continue
		}

		// Case 3: Non-UTF-8 code-page span. Include a DBCS trail byte in 0x40..0x7E
		// when the span has an odd byte count, and stop before a trailing clean
		// 3/4-byte UTF-8 run on an even boundary.
		start := i
		end := start
		for end < len(raw) {
			if raw[end] < utf8.RuneSelf {
				if (end-start)%2 == 1 && raw[end] >= 0x40 && raw[end] <= 0x7E {
					end++
					continue
				}
				break
			}
			if end > start && (end-start)%2 == 0 && startsClean3PlusUTF8(raw[end:]) {
				break
			}
			end++
		}

		span := raw[start:end]
		if fallback != nil {
			if s, ok := fallback(span); ok && utf8.ValidString(s) {
				b.WriteString(s)
				i = end
				continue
			}
		}
		for k := 0; k < len(span); {
			r, size := utf8.DecodeRune(span[k:])
			if r == utf8.RuneError && size == 1 {
				b.WriteRune(utf8.RuneError)
				k++
			} else {
				b.WriteRune(r)
				k += size
			}
		}
		i = end
	}
	return b.String()
}

// startsClean3PlusUTF8 reports whether b starts with one or more valid
// 3- or 4-byte UTF-8 runes continuing cleanly to an ASCII byte or EOF.
func startsClean3PlusUTF8(b []byte) bool {
	k := 0
	for k < len(b) && b[k] >= utf8.RuneSelf {
		r, size := utf8.DecodeRune(b[k:])
		if (r == utf8.RuneError && size == 1) || size < 3 {
			return false
		}
		k += size
	}
	return k > 0 && (k == len(b) || b[k] < utf8.RuneSelf)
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
