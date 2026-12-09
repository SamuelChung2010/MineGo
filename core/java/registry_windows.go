//go:build windows

package java

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	keyWOW6464Key  = 0x0100
	keyWOW6432Key  = 0x0200
	errNoMoreItems = syscall.Errno(259)
)

var (
	advapi32        = syscall.NewLazyDLL("advapi32.dll")
	procRegEnumKeyW = advapi32.NewProc("RegEnumKeyExW")
)

type windowsRegistry struct{}

func defaultRegistry() Registry { return windowsRegistry{} }

func regRootHandle(root RegRoot) (syscall.Handle, error) {
	switch root {
	case RegLocalMachine:
		return syscall.HKEY_LOCAL_MACHINE, nil
	case RegCurrentUser:
		return syscall.HKEY_CURRENT_USER, nil
	default:
		return 0, fmt.Errorf("java: unknown registry root %d", root)
	}
}

func regViewFlag(view RegView) uint32 {
	if view == RegView32 {
		return keyWOW6432Key
	}
	return keyWOW6464Key
}

func openRegKey(root RegRoot, path string, view RegView) (syscall.Handle, error) {
	hive, err := regRootHandle(root)
	if err != nil {
		return 0, err
	}
	sub, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var h syscall.Handle
	access := uint32(syscall.KEY_READ) | regViewFlag(view)
	if err := syscall.RegOpenKeyEx(hive, sub, 0, access, &h); err != nil {
		return 0, err
	}
	return h, nil
}

func (windowsRegistry) Subkeys(root RegRoot, path string, view RegView) ([]string, error) {
	h, err := openRegKey(root, path, view)
	if err != nil {
		return nil, err
	}
	defer syscall.RegCloseKey(h)

	var names []string
	buf := make([]uint16, 256)
	for idx := uint32(0); ; idx++ {
		n := uint32(len(buf))
		r1, _, _ := procRegEnumKeyW.Call(
			uintptr(h),
			uintptr(idx),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&n)),
			0, 0, 0, 0,
		)
		errno := syscall.Errno(r1)
		if errno == errNoMoreItems {
			break
		}
		if errno == syscall.ERROR_MORE_DATA {
			buf = make([]uint16, len(buf)*2)
			idx--
			continue
		}
		if errno != 0 {
			return names, errno
		}
		names = append(names, syscall.UTF16ToString(buf[:n]))
	}
	return names, nil
}

func (windowsRegistry) StringValue(root RegRoot, path, name string, view RegView) (string, error) {
	h, err := openRegKey(root, path, view)
	if err != nil {
		return "", err
	}
	defer syscall.RegCloseKey(h)

	var namePtr *uint16
	if name != "" {
		namePtr, err = syscall.UTF16PtrFromString(name)
		if err != nil {
			return "", err
		}
	}

	var valType uint32
	var size uint32
	if err := syscall.RegQueryValueEx(h, namePtr, nil, &valType, nil, &size); err != nil {
		return "", err
	}
	if valType != syscall.REG_SZ && valType != syscall.REG_EXPAND_SZ {
		return "", fmt.Errorf("java: registry value %s\\%s has non-string type %d", path, name, valType)
	}
	if size == 0 {
		return "", nil
	}
	buf := make([]uint16, (size+1)/2)
	if err := syscall.RegQueryValueEx(h, namePtr, nil, &valType, (*byte)(unsafe.Pointer(&buf[0])), &size); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buf), nil
}
