//go:build windows

package launch

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	// createNoWindow suppresses the console window when launching javaw.exe /
	// java.exe on Windows (audit T25).
	createNoWindow = 0x08000000

	processTerminate = 0x0001
	processSetQuota  = 0x0100

	jobObjectExtendedLimitInformationClass = 9
	jobObjectLimitKillOnJobClose           = 0x00002000

	cpACP              = 0
	cpOEMCP            = 1
	mbErrInvalidChars  = 0x00000008
	errInvalidFlagsWin = syscall.Errno(1004)
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procMultiByteToWideChar      = kernel32.NewProc("MultiByteToWideChar")
	procGetACP                   = kernel32.NewProc("GetACP")
	procGetOEMCP                 = kernel32.NewProc("GetOEMCP")
)

// jobObjectBasicLimitInformation matches Win32 JOBOBJECT_BASIC_LIMIT_INFORMATION.
type jobObjectBasicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

// ioCounters matches Win32 IO_COUNTERS.
type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

// jobObjectExtendedLimitInformation matches Win32 JOBOBJECT_EXTENDED_LIMIT_INFORMATION
// (144 bytes on 64-bit Windows).
type jobObjectExtendedLimitInformation struct {
	BasicLimitInformation jobObjectBasicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// configureProcessCmd hides the console window on Windows (audit T25).
// CREATE_BREAKAWAY_FROM_JOB is deliberately omitted so nested Job Objects work
// inside CI runners and Windows 8+ environments.
func configureProcessCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

type processTree struct {
	job syscall.Handle
}

func prepareProcessTree() (*processTree, error) {
	r1, _, _ := procCreateJobObjectW.Call(0, 0)
	if r1 == 0 {
		return &processTree{}, nil
	}
	job := syscall.Handle(r1)
	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r2, _, _ := procSetInformationJobObject.Call(
		uintptr(job),
		uintptr(jobObjectExtendedLimitInformationClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r2 == 0 {
		// Even without KILL_ON_JOB_CLOSE, TerminateJobObject still terminates
		// the process tree; keep the job handle.
	}
	return &processTree{job: job}, nil
}

func (pt *processTree) attach(pid int) {
	if pt == nil || pt.job == 0 || pid <= 0 {
		return
	}
	hProc, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(pid))
	if err != nil {
		// Process may have exited before we could attach; fall back cleanly.
		pt.close()
		return
	}
	defer syscall.CloseHandle(hProc)
	r1, _, _ := procAssignProcessToJobObject.Call(uintptr(pt.job), uintptr(hProc))
	if r1 == 0 {
		// Assignment failed (e.g., process already exited or restricted job);
		// close the job handle so kill falls back to cmd.Process.Kill.
		pt.close()
	}
}

func (pt *processTree) kill(cmd *exec.Cmd) error {
	if pt != nil && pt.job != 0 {
		r1, _, _ := procTerminateJobObject.Call(uintptr(pt.job), 1)
		if r1 != 0 {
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

func (pt *processTree) close() {
	if pt != nil && pt.job != 0 {
		_ = syscall.CloseHandle(pt.job)
		pt.job = 0
	}
}

func defaultDecodeFallback(src []byte) (string, bool) {
	if s, ok := decodeCodePage(cpACP, src, true); ok {
		return s, true
	}
	acp, _, _ := procGetACP.Call()
	oem, _, _ := procGetOEMCP.Call()
	if oem != acp {
		if s, ok := decodeCodePage(cpOEMCP, src, true); ok {
			return s, true
		}
	}
	return "", false
}

// decodeCodePage converts src from Windows code page cp into a UTF-8 string
// using kernel32 MultiByteToWideChar.
func decodeCodePage(cp uint32, src []byte, strict bool) (string, bool) {
	if len(src) == 0 {
		return "", true
	}
	flags := uint32(0)
	if strict {
		flags = mbErrInvalidChars
	}
	n, _, callErr := procMultiByteToWideChar.Call(
		uintptr(cp),
		uintptr(flags),
		uintptr(unsafe.Pointer(&src[0])),
		uintptr(len(src)),
		0,
		0,
	)
	if n == 0 && strict && callErr == errInvalidFlagsWin {
		flags = 0
		n, _, _ = procMultiByteToWideChar.Call(
			uintptr(cp),
			0,
			uintptr(unsafe.Pointer(&src[0])),
			uintptr(len(src)),
			0,
			0,
		)
	}
	if n == 0 {
		return "", false
	}
	buf := make([]uint16, n)
	r, _, _ := procMultiByteToWideChar.Call(
		uintptr(cp),
		uintptr(flags),
		uintptr(unsafe.Pointer(&src[0])),
		uintptr(len(src)),
		uintptr(unsafe.Pointer(&buf[0])),
		n,
	)
	if r == 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf[:r]), true
}
