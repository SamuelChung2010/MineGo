//go:build !windows

package fsutil

import "os"

// Rename moves oldpath to newpath, replacing newpath if it already exists.
// On non-Windows platforms it delegates directly to os.Rename.
func Rename(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}
