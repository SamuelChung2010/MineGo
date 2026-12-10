//go:build e2e

package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
)

// watchMainThread checks, in e2e builds, that the main thread keeps up:
// four times a second it times a no-op run there (mygo.RunOnMain) and logs
// every wait of 300 ms or more. A wait of 3 s writes every goroutine's
// stack to a file in MINEGO_DIAG_DIR (when set) and the main goroutine's to
// the log, so a hang found on a real machine shows what held the thread.
func watchMainThread(ctx context.Context) {
	logger := log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)
	const (
		every = 250 * time.Millisecond
		slow  = 300 * time.Millisecond
		stuck = 3 * time.Second
	)
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		dumps := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			start := time.Now()
			ran := make(chan struct{})
			go func() {
				mygo.RunOnMain(func() {})
				close(ran)
			}()
			select {
			case <-ran:
			case <-ctx.Done():
				return
			case <-time.After(stuck):
				dumps++
				dumpStacks(logger, dumps)
				select {
				case <-ran:
				case <-ctx.Done():
					return
				}
			}
			if d := time.Since(start); d >= slow {
				logger.Printf("watchdog: main thread answered after %v", d.Round(time.Millisecond))
			}
		}
	}()
}

func dumpStacks(logger *log.Logger, n int) {
	buf := make([]byte, 64<<20)
	buf = buf[:runtime.Stack(buf, true)]
	main := buf
	if i := bytes.Index(buf, []byte("goroutine 1 [")); i >= 0 {
		main = buf[i:]
		if j := bytes.Index(main, []byte("\n\n")); j >= 0 {
			main = main[:j]
		}
	}
	states := map[string]int{}
	for _, line := range bytes.Split(buf, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("goroutine ")) {
			if i, j := bytes.IndexByte(line, '['), bytes.IndexByte(line, ']'); i >= 0 && j > i {
				state, _, _ := bytes.Cut(line[i+1:j], []byte(","))
				states[string(state)]++
			}
		}
	}
	logger.Printf("watchdog: main thread busy for 3s; goroutine states %v; main goroutine:\n%s", states, main)
	if dir := os.Getenv("MINEGO_DIAG_DIR"); dir != "" {
		path := filepath.Join(dir, fmt.Sprintf("stall-%d.txt", n))
		if err := os.WriteFile(path, buf, 0o644); err != nil {
			logger.Printf("watchdog: %v", err)
		}
	}
}
