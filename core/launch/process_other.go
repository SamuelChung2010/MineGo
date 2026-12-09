//go:build !windows && !unix

package launch

import (
	"errors"
	"os"
	"os/exec"
)

func configureProcessCmd(*exec.Cmd) {}

type processTree struct{}

func prepareProcessTree() (*processTree, error) {
	return &processTree{}, nil
}

func (pt *processTree) attachAndResume(int) error { return nil }

func (pt *processTree) kill(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func (pt *processTree) close() {}

func closePipeReader(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}

func defaultDecodeFallback([]byte) (string, bool) {
	return "", false
}
