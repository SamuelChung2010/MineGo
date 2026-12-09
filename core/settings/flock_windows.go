//go:build windows

package settings

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

const lockfileExclusiveLock = 0x00000002

func openLockFile(lockPath string, exclusive bool) (*os.File, error) {
	if exclusive {
		return os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	}
	f, err := os.OpenFile(lockPath, os.O_RDONLY, 0)
	if err == nil {
		return f, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		if errors.Is(err, os.ErrPermission) {
			return nil, nil
		}
		return nil, err
	}
	f, err = os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		return f, nil
	}
	if errors.Is(err, os.ErrPermission) {
		return nil, nil
	}
	return nil, err
}

func lockFile(lockPath string, exclusive bool) (*os.File, error) {
	f, err := openLockFile(lockPath, exclusive)
	if err != nil || f == nil {
		return f, err
	}
	var flags uint32
	if exclusive {
		flags = lockfileExclusiveLock
	}
	procLockFileEx := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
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
