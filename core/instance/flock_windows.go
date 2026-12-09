//go:build windows

package instance

import (
	"context"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errLockViolation        = syscall.Errno(33)
)

func lockFile(ctx context.Context, lockPath string, exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var flags uint32
	if exclusive {
		flags = lockfileExclusiveLock
	}
	procLockFileEx := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	if ctx == nil || ctx.Done() == nil {
		var ol syscall.Overlapped
		r1, _, e1 := procLockFileEx.Call(
			uintptr(f.Fd()),
			uintptr(flags),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&ol)),
		)
		if r1 == 0 {
			_ = f.Close()
			return nil, e1
		}
		return f, nil
	}

	delay := time.Millisecond
	for {
		var ol syscall.Overlapped
		r1, _, e1 := procLockFileEx.Call(
			uintptr(f.Fd()),
			uintptr(flags|lockfileFailImmediately),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&ol)),
		)
		if r1 != 0 {
			return f, nil
		}
		if e1 != errLockViolation {
			_ = f.Close()
			return nil, e1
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
	procUnlockFileEx := syscall.NewLazyDLL("kernel32.dll").NewProc("UnlockFileEx")
	var ol syscall.Overlapped
	_, _, _ = procUnlockFileEx.Call(
		uintptr(f.Fd()),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	_ = f.Close()
}
