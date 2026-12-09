//go:build windows

package settings

import (
	"os"
	"syscall"
	"unsafe"
)

const lockfileExclusiveLock = 0x00000002

func lockFile(lockPath string, exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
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
