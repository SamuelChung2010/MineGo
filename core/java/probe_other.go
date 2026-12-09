//go:build !windows

package java

import "os/exec"

func configureProbeCmd(*exec.Cmd) {}
