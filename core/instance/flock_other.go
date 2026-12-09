//go:build !unix && !windows

package instance

import (
	"context"
	"os"
)

func lockFile(ctx context.Context, lockPath string, _ bool) (*os.File, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
}

func unlockFile(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}
