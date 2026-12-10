//go:build windows

package fsutil

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const (
	errSharingViolation = syscall.Errno(32)

	renameMaxDuration = 1500 * time.Millisecond
	renameInitialWait = 2 * time.Millisecond
	renameMaxWait     = 50 * time.Millisecond
)

type renameRetryPolicy struct {
	maxDuration time.Duration
	initialWait time.Duration
	maxWait     time.Duration
	now         func() time.Time
	wait        func(time.Duration)
	onRetry     func(attempt int, err error)
}

func defaultRenameRetryPolicy() renameRetryPolicy {
	return renameRetryPolicy{
		maxDuration: renameMaxDuration,
		initialWait: renameInitialWait,
		maxWait:     renameMaxWait,
		now:         time.Now,
		wait:        waitWithTimer,
	}
}

func waitWithTimer(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	<-t.C
}

// Rename moves oldpath to newpath, replacing newpath if it already exists.
// On Windows it retries transient ERROR_ACCESS_DENIED and
// ERROR_SHARING_VIOLATION failures for a bounded duration when another handle
// (such as an antivirus scanner or search indexer) briefly holds either path.
func Rename(oldpath, newpath string) error {
	return renameWithPolicy(oldpath, newpath, os.Rename, defaultRenameRetryPolicy())
}

func isTransientRenameError(err error, newpath string) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	if errno == errSharingViolation {
		return true
	}
	if errno == syscall.ERROR_ACCESS_DENIED {
		if info, statErr := os.Stat(newpath); statErr == nil && info.IsDir() {
			return false
		}
		return true
	}
	return false
}

func renameWithPolicy(oldpath, newpath string, renameFn func(string, string) error, p renameRetryPolicy) error {
	start := p.now()
	wait := p.initialWait
	if wait <= 0 {
		wait = time.Millisecond
	}
	for attempt := 1; ; attempt++ {
		err := renameFn(oldpath, newpath)
		if err == nil {
			return nil
		}
		if !isTransientRenameError(err, newpath) {
			if attempt == 1 {
				return err
			}
			return fmt.Errorf("fsutil: rename %s to %s failed after %d attempts (%s): %w", oldpath, newpath, attempt, p.now().Sub(start).Round(time.Millisecond), err)
		}
		elapsed := p.now().Sub(start)
		if elapsed >= p.maxDuration {
			return fmt.Errorf("fsutil: rename %s to %s blocked after %d attempts (%s): %w", oldpath, newpath, attempt, elapsed.Round(time.Millisecond), err)
		}
		if p.onRetry != nil {
			p.onRetry(attempt, err)
		}
		sleep := wait
		if remaining := p.maxDuration - elapsed; sleep > remaining {
			sleep = remaining
		}
		p.wait(sleep)
		if wait < p.maxWait {
			wait *= 2
			if wait > p.maxWait {
				wait = p.maxWait
			}
		}
	}
}
