//go:build unix

package instance

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func openLockFile(lockPath string, exclusive bool) (*os.File, error) {
	if exclusive {
		return os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	}
	f, err := os.OpenFile(lockPath, os.O_RDONLY, 0)
	if err == nil {
		return f, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		if isReadOnlyOrPermErr(err) {
			return nil, nil
		}
		return nil, err
	}
	f, err = os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		return f, nil
	}
	if isReadOnlyOrPermErr(err) {
		return nil, nil
	}
	return nil, err
}

func isReadOnlyOrPermErr(err error) bool {
	return errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EROFS) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM)
}

func lockFile(ctx context.Context, lockPath string, exclusive bool) (*os.File, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	f, err := openLockFile(lockPath, exclusive)
	if err != nil || f == nil {
		return f, err
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if ctx == nil || ctx.Done() == nil {
		for {
			err = syscall.Flock(int(f.Fd()), how)
			if err == nil {
				return f, nil
			}
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			_ = f.Close()
			return nil, err
		}
	}

	delay := time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			_ = f.Close()
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return nil, err
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
		if delay < 5*time.Millisecond {
			delay *= 2
			if delay > 5*time.Millisecond {
				delay = 5 * time.Millisecond
			}
		}
	}
}

func unlockFile(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
