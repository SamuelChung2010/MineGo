//go:build windows

// Portions of this file are derived from syaniclauncher/minecraft-lib-golang,
// mcl/platform_windows.go lines 1-60 at commit
// bcfeaa3584e414a915d9d3fc7f6a8641aa6fc04e (reuse checklist item A13),
// Copyright (c) 2026, Syanic Launcher, under the BSD 2-Clause License.
// See THIRD_PARTY_NOTICES.md. Changes: package name and exported DetectOSVersion.

package meta

import (
	"strconv"
	"syscall"
	"unsafe"
)

// DetectOSVersion returns the host Windows version (e.g. "10.0") for populating
// platform.Platform.OSVersion. It returns "" if the version cannot be read.
func DetectOSVersion() string {
	key, err := openRegistryKey(`SOFTWARE\Microsoft\Windows NT\CurrentVersion`)
	if err != nil {
		return ""
	}
	defer syscall.RegCloseKey(key)

	major, err := readRegistryDWord(key, "CurrentMajorVersionNumber")
	if err != nil {
		return ""
	}
	minor, err := readRegistryDWord(key, "CurrentMinorVersionNumber")
	if err != nil {
		minor = 0
	}
	return strconv.FormatUint(major, 10) + "." + strconv.FormatUint(minor, 10)
}

func openRegistryKey(name string) (syscall.Handle, error) {
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	var handle syscall.Handle
	err = syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_READ|syscall.KEY_WOW64_64KEY, &handle)
	if err != nil {
		return 0, err
	}
	return handle, nil
}

func readRegistryDWord(key syscall.Handle, name string) (uint64, error) {
	valueName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	var valueType uint32
	var value uint32
	size := uint32(4)
	err = syscall.RegQueryValueEx(key, valueName, nil, &valueType, (*byte)(unsafe.Pointer(&value)), &size)
	if err != nil {
		return 0, err
	}
	return uint64(value), nil
}
