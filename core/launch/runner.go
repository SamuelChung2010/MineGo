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
	rawChunkLimit := max(r.maxLineBytes, utf8.UTFMax)
	br := bufio.NewReaderSize(pipe, rawChunkLimit)
	holdback := max(redactor.maxSecretLen+64, minRedactHoldback)
	if holdback > maxRedactHoldback {
		holdback = maxRedactHoldback
	}

	var rawLine []byte
	var rawCarry []byte
	var textPending string
	var redactState tokenRedactState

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
			cut := utf8SafeStringSplit(text, r.maxLineBytes)
			publishText(text[:cut])
			text = text[cut:]
		}
	}

	appendDecoded := func(chunk string) {
		if redactState.active {
			rest, done := redactState.consume(chunk)
			if !done {
				return
			}
			chunk = rest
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
			// No safe delimiter outside quotes in range: check if a sensitive
			// flag/key leads into an oversized (quoted or unquoted) secret value.
			if hdr, st, ok := findOversizedSensitiveValue(textPending); ok {
				out := redactor.redact(hdr) + Redacted
				if st.quote != 0 {
					out += string(st.quote)
				}
				publishChunked(out)
				textPending = ""
				redactState = st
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
			cut := utf8SafeStringSplit(redacted, limit)
			publishText(redacted[:cut])
			textPending = redacted[cut:]
		}
	}

	flushLineEnd := func() {
		if redactState.active {
			redactState = tokenRedactState{}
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
			if textPending == "" && !redactState.active {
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
			if len(rawLine) >= rawChunkLimit {
				splitAt := utf8SafeSplit(rawLine)
				if splitAt > 0 {
					appendDecoded(decodeLine(rawLine[:splitAt], r.decodeFallback))
					if splitAt < len(rawLine) {
						rawCarry = append(rawCarry[:0], rawLine[splitAt:]...)
					}
					rawLine = rawLine[:0]
					flushLongPending()
				}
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
// multi-byte UTF-8 sequence at the end of a raw byte chunk.
func utf8SafeSplit(b []byte) int {
	n := len(b)
	for back := 1; back <= 3 && back <= n; back++ {
		if utf8.RuneStart(b[n-back]) {
			if !utf8.FullRune(b[n-back:]) {
				return n - back
			}
			return n
		}
	}
	return n
}

// utf8SafeStringSplit returns a rune-aligned prefix length for s (which must
// be non-empty) of at most maxBytes bytes. If the first rune itself is wider
// than maxBytes (for example a 4-byte emoji with MaxLineBytes < 4), it returns
// that single rune's length so every published game.log event is valid UTF-8.
func utf8SafeStringSplit(s string, maxBytes int) int {
	if len(s) <= maxBytes {
		return len(s)
	}
	if maxBytes <= 0 {
		_, size := utf8.DecodeRuneInString(s)
		return size
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut == 0 {
		_, size := utf8.DecodeRuneInString(s)
		return size
	}
	return cut
}

// decodeLine converts a raw output line to a valid UTF-8 string in O(n) time.
//
// Disambiguation rules on mixed UTF-8 + code-page lines (audit T27):
//   - Pure valid UTF-8 lines pass through unchanged.
//   - Any contiguous non-ASCII run bounded by ASCII or line edges that is valid
//     UTF-8 is preserved as UTF-8.
//   - Inside or adjacent to non-UTF-8 code-page spans (at even DBCS boundaries
//     so 2-byte code-page pairs are never split): 3- and 4-byte UTF-8 runes
//     (CJK, symbols, emoji) are always preserved as UTF-8, including mid-span
//     segments such as GBK "扬声器" + UTF-8 "正常" + GBK "扬声器" or GBK "扬声器" +
//     UTF-8 "中Main"; 2-byte UTF-8 Latin-1 Supplement letters (U+00C0..U+00FF,
//     such as é, ü) are preserved when attached to an ASCII letter or an
//     adjacent preserved UTF-8 rune (e.g. "café" + GBK "扬声器", GBK "扬声器" +
//     "élan"). Bare ambiguous 2-byte sequences without Latin/UTF-8 context
//     (e.g. GBK "一扬声器" = D2 BB ... or GBK "毛扬声器" = C3 AB ...) are decoded
//     with fallback so pure code-page text is not corrupted.
func decodeLine(raw []byte, fallback func([]byte) (string, bool)) string {
	if len(raw) == 0 {
		return ""
	}
	if utf8.Valid(raw) {
		return string(raw)
	}

	var b strings.Builder
	b.Grow(len(raw))

	cpStart := -1
	prevWasUTF8 := false
	scannedCleanUntil := 0

	flushCP := func(end int) {
		if cpStart < 0 {
			return
		}
		span := raw[cpStart:end]
		cpStart = -1
		if fallback != nil {
			if s, ok := fallback(span); ok && utf8.ValidString(s) {
				b.WriteString(s)
				return
			}
		}
		writeValidOrReplacement(&b, span)
	}

	for i := 0; i < len(raw); {
		if raw[i] < utf8.RuneSelf {
			// If an active code-page span has an unpaired lead byte, accept a
			// valid DBCS trail byte in 0x40..0x7E (e.g. GBK 0x81 0x41 -> "丄").
			if cpStart >= 0 && (i-cpStart)%2 == 1 && raw[i] >= 0x40 && raw[i] <= 0x7E {
				i++
				prevWasUTF8 = false
				continue
			}
			flushCP(i)
			start := i
			for i < len(raw) && raw[i] < utf8.RuneSelf {
				i++
			}
			b.Write(raw[start:i])
			prevWasUTF8 = false
			continue
		}

		// Second byte of a 2-byte DBCS character: consume without breaking the pair.
		if cpStart >= 0 && (i-cpStart)%2 == 1 {
			i++
			prevWasUTF8 = false
			continue
		}

		// Check once per contiguous non-ASCII run whether the entire run is clean UTF-8.
		if cpStart < 0 && i >= scannedCleanUntil {
			k := i
			clean := true
			for k < len(raw) && raw[k] >= utf8.RuneSelf {
				r, size := utf8.DecodeRune(raw[k:])
				if r == utf8.RuneError && size == 1 {
					clean = false
					break
				}
				k += size
			}
			if clean && k > i {
				b.Write(raw[i:k])
				i = k
				scannedCleanUntil = k
				prevWasUTF8 = true
				continue
			}
			for k < len(raw) && raw[k] >= utf8.RuneSelf {
				k++
			}
			scannedCleanUntil = k
		}

		r, size := utf8.DecodeRune(raw[i:])
		if size >= 3 {
			flushCP(i)
			b.Write(raw[i : i+size])
			i += size
			prevWasUTF8 = true
			continue
		}
		if size == 2 && isLatin1Letter(r) {
			leftCtx := cpStart < 0 && (prevWasUTF8 || (i > 0 && isASCIILetter(raw[i-1])))
			rightCtx := (i+2 < len(raw) && isASCIILetter(raw[i+2])) ||
				(i+2 < len(raw) && raw[i+2] >= utf8.RuneSelf && nextIs3PlusUTF8(raw[i+2:]))
			if leftCtx || rightCtx {
				flushCP(i)
				b.Write(raw[i : i+2])
				i += 2
				prevWasUTF8 = true
				continue
			}
		}

		prevWasUTF8 = false
		if cpStart < 0 {
			cpStart = i
		}
		i++
	}
	flushCP(len(raw))
	return b.String()
}

func nextIs3PlusUTF8(b []byte) bool {
	_, size := utf8.DecodeRune(b)
	return size >= 3
}

func writeValidOrReplacement(b *strings.Builder, span []byte) {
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
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isLatin1Letter(r rune) bool {
	return r >= 0x00C0 && r <= 0x00FF && r != 0x00D7 && r != 0x00F7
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
