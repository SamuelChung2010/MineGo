//go:build !unix && !windows

package instance

import (
	"context"
	"errors"
	"os"
)

func lockFile(ctx context.Context, lockPath string, exclusive bool) (*os.File, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if exclusive {
		return os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	}
	f, err := os.OpenFile(lockPath, os.O_RDONLY, 0)
	if err == nil {
		return f, nil
	}
	if errors.Is(err, os.ErrPermission) {
		return nil, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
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

func unlockFile(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}
