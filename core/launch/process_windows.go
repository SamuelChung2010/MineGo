//go:build windows

package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	// createNoWindow suppresses the console window when launching javaw.exe /
	// java.exe on Windows (audit T25).
	createNoWindow  = 0x08000000
	createSuspended = 0x00000004

	processTerminate = 0x0001
	processSetQuota  = 0x0100

	jobObjectExtendedLimitInformationClass = 9
	jobObjectLimitKillOnJobClose           = 0x00002000

	th32csSnapThread    = 0x00000004
	threadSuspendResume = 0x0002
	invalidHandleValue  = ^uintptr(0)

	mbErrInvalidChars  = 0x00000008
	errInvalidFlagsWin = syscall.Errno(1004)
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32.NewProc("TerminateJobObject")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procThread32First            = kernel32.NewProc("Thread32First")
	procThread32Next             = kernel32.NewProc("Thread32Next")
	procOpenThread               = kernel32.NewProc("OpenThread")
	procResumeThread             = kernel32.NewProc("ResumeThread")
	procMultiByteToWideChar      = kernel32.NewProc("MultiByteToWideChar")
	procGetACP                   = kernel32.NewProc("GetACP")
	procGetOEMCP                 = kernel32.NewProc("GetOEMCP")
	procGetCPInfo                = kernel32.NewProc("GetCPInfo")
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

// threadEntry32 matches Win32 THREADENTRY32 (28 bytes).
type threadEntry32 struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePri        int32
	DeltaPri       int32
	Flags          uint32
}

// configureProcessCmd starts the game without a console window and with its
// primary thread suspended, so the process can be assigned to a Job Object
// before it executes any instruction or spawns child processes.
// CREATE_NO_WINDOW alone keeps java.exe from opening a console (audit T25).
// HideWindow must stay unset: it passes SW_HIDE in STARTUPINFO.wShowWindow,
// which the game's first ShowWindow call obeys, so an LWJGL 2 game (1.12.2)
// started straight from javaw.exe never shows its window (#47).
// CREATE_BREAKAWAY_FROM_JOB is deliberately omitted so nested Job Objects work
// inside CI runners and Windows 8+ environments.
func configureProcessCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow | createSuspended,
	}
}

type processTree struct {
	job syscall.Handle
}

func prepareProcessTree() (*processTree, error) {
	r1, _, callErr := procCreateJobObjectW.Call(0, 0)
	if r1 == 0 {
		return nil, fmt.Errorf("create Windows job object: %w", callErr)
	}
	job := syscall.Handle(r1)
	var info jobObjectExtendedLimitInformation
	info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnJobClose
	r2, _, callErr := procSetInformationJobObject.Call(
		uintptr(job),
		uintptr(jobObjectExtendedLimitInformationClass),
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	if r2 == 0 {
		_ = syscall.CloseHandle(job)
		return nil, fmt.Errorf("configure Windows job object: %w", callErr)
	}
	return &processTree{job: job}, nil
}

// attachAndResume assigns the suspended process to the Job Object and then
// resumes its primary thread. If either step fails, an error is returned so
// Runner.Start terminates the suspended process and reports that process-tree
// termination cannot be guaranteed.
func (pt *processTree) attachAndResume(pid int) error {
	if pt == nil || pt.job == 0 {
		return errors.New("Windows job object is not initialized")
	}
	if pid <= 0 {
		return fmt.Errorf("invalid process ID %d", pid)
	}
	hProc, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open process %d for job assignment: %w", pid, err)
	}
	defer syscall.CloseHandle(hProc)

	r1, _, callErr := procAssignProcessToJobObject.Call(uintptr(pt.job), uintptr(hProc))
	if r1 == 0 {
		return fmt.Errorf("assign process %d to Windows job object: %w", pid, callErr)
	}
	if err := resumeProcessThreads(uint32(pid)); err != nil {
		return fmt.Errorf("resume process %d after job assignment: %w", pid, err)
	}
	return nil
}

func resumeProcessThreads(pid uint32) error {
	snap, _, callErr := procCreateToolhelp32Snapshot.Call(uintptr(th32csSnapThread), 0)
	if snap == invalidHandleValue || snap == 0 {
		return fmt.Errorf("create thread snapshot: %w", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var te threadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	r1, _, callErr := procThread32First.Call(snap, uintptr(unsafe.Pointer(&te)))
	if r1 == 0 {
		return fmt.Errorf("enumerate first thread: %w", callErr)
	}

	resumed := 0
	for {
		if te.OwnerProcessID == pid {
			hThread, _, openErr := procOpenThread.Call(uintptr(threadSuspendResume), 0, uintptr(te.ThreadID))
			if hThread == 0 {
				return fmt.Errorf("open thread %d: %w", te.ThreadID, openErr)
			}
			prev, _, resErr := procResumeThread.Call(hThread)
			_ = syscall.CloseHandle(syscall.Handle(hThread))
			prevCount := uint32(prev)
			if prevCount == ^uint32(0) {
				return fmt.Errorf("resume thread %d: %w", te.ThreadID, resErr)
			}
			if prevCount > 1 {
				return fmt.Errorf("thread %d remained suspended after resume (previous suspend count %d)", te.ThreadID, prevCount)
			}
			resumed++
		}
		te.Size = uint32(unsafe.Sizeof(te))
		next, _, _ := procThread32Next.Call(snap, uintptr(unsafe.Pointer(&te)))
		if next == 0 {
			break
		}
	}
	if resumed == 0 {
		return fmt.Errorf("no threads found for suspended process %d", pid)
	}
	return nil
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

func closePipeReader(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}

func defaultLogDecoder() logDecoder {
	ansi, _, _ := procGetACP.Call()
	oem, _, _ := procGetOEMCP.Call()
	return windowsLogDecoder(uint32(ansi), uint32(oem))
}

func windowsLogDecoder(ansi, oem uint32) logDecoder {
	leadBytes := codePageLeadBytes(ansi)
	if oem != ansi {
		for b, oemLead := range codePageLeadBytes(oem) {
			if oemLead && !leadBytes[b] {
				// Prefer an ANSI single-byte character if the byte also happens
				// to be an OEM lead byte.
				_, standalone := decodeCodePage(ansi, []byte{byte(b)}, true)
				leadBytes[b] = !standalone
			}
		}
	}
	return logDecoder{
		leadBytes: &leadBytes,
		fallback: func(src []byte) (string, bool) {
			if text, ok := decodeCodePage(ansi, src, true); ok || ansi == oem {
				return text, ok
			}
			return decodeCodePage(oem, src, true)
		},
	}
}

func codePageLeadBytes(cp uint32) [256]bool {
	// Match the Win32 CPINFO layout. LeadByte stores inclusive range pairs.
	var info struct {
		maxCharSize uint32
		defaultChar [2]byte
		leadByte    [12]byte
	}
	var leadBytes [256]bool
	ok, _, _ := procGetCPInfo.Call(uintptr(cp), uintptr(unsafe.Pointer(&info)))
	if ok != 0 {
		for i := 0; i < len(info.leadByte) && info.leadByte[i] != 0; i += 2 {
			for b := int(info.leadByte[i]); b <= int(info.leadByte[i+1]); b++ {
				leadBytes[b] = true
			}
		}
	}
	return leadBytes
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
