//go:build unix

package launch

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureProcessCmd places the game process in its own process group so Kill
// can terminate the entire process tree.
func configureProcessCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}
}

type processTree struct {
	pgid int
}

func prepareProcessTree() (*processTree, error) {
	return &processTree{}, nil
}

func (pt *processTree) attachAndResume(pid int) error {
	if pt != nil {
		pt.pgid = pid
	}
	return nil
}

func (pt *processTree) kill(cmd *exec.Cmd) error {
	if pt != nil && pt.pgid > 0 {
		err := syscall.Kill(-pt.pgid, syscall.SIGKILL)
		if err == nil || errors.Is(err, syscall.ESRCH) {
			return nil
		}
	}
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func (pt *processTree) close() {}

// closePipeReader closes the read end of an os.Pipe. On Unix, os.Pipe uses
// Go's runtime netpoller, so Close wakes any blocked Read with os.ErrClosed.
func closePipeReader(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}

func defaultDecodeFallback([]byte) (string, bool) {
	return "", false
}
