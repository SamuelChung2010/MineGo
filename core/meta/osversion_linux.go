//go:build linux

// Portions of this file are derived from syaniclauncher/minecraft-lib-golang,
// mcl/platform_unix.go lines 1-24 at commit
// bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e (reuse checklist item A13),
// Copyright (c) 2026, Syanic Launcher, under the BSD 2-Clause License.
// See THIRD_PARTY_NOTICES.md. Changes: package name, linux build tag and
// exported DetectOSVersion.

package meta

import (
	"os"
	"strings"
)

// DetectOSVersion returns the host Linux kernel release from
// /proc/sys/kernel/osrelease for populating platform.Platform.OSVersion.
func DetectOSVersion() string {
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
