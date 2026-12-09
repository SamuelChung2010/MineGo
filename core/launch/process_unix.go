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

func (pt *processTree) attach(pid int) {
	if pt != nil {
		pt.pgid = pid
	}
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

func defaultDecodeFallback([]byte) (string, bool) {
	return "", false
}
