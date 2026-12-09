//go:build unix

package settings

import (
	"errors"
	"os"
	"syscall"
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

func lockFile(lockPath string, exclusive bool) (*os.File, error) {
	f, err := openLockFile(lockPath, exclusive)
	if err != nil || f == nil {
		return f, err
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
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

func unlockFile(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
