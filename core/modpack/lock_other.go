//go:build !unix && !windows

package modpack

import "os"

// tryLock always succeeds where MineGo knows no file locks.
func tryLock(*os.File) (bool, error) { return true, nil }
