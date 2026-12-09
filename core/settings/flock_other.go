//go:build !unix && !windows

package settings

import "os"

func lockFile(lockPath string, _ bool) (*os.File, error) {
	return os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
}

func unlockFile(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}
