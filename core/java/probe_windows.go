//go:build windows

package java

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// configureProbeCmd hides the console window when probing java.exe on Windows
// (reuse checklist B11).
func configureProbeCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
