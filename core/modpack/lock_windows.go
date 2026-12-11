//go:build windows

package modpack

import (
	"os"
	"syscall"
	"unsafe"
)

// tryLock takes an exclusive lock on f without waiting; false when another
// handle holds it, in this process or another.
func tryLock(f *os.File) (bool, error) {
	const (
		lockfileFailImmediately = 0x00000001
		lockfileExclusiveLock   = 0x00000002
		errLockViolation        = syscall.Errno(33)
	)
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	var ol syscall.Overlapped
	r1, _, e1 := proc.Call(uintptr(f.Fd()), lockfileExclusiveLock|lockfileFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&ol)))
	if r1 != 0 {
		return true, nil
	}
	if e1 == errLockViolation {
		return false, nil
	}
	return false, e1
}
