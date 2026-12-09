//go:build windows

package launch

import (
	"syscall"
	"testing"
	"unsafe"
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

func TestWindowsJobStructSize(t *testing.T) {
	// On 64-bit Windows (amd64/arm64), JOBOBJECT_EXTENDED_LIMIT_INFORMATION is 144 bytes.
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(jobObjectExtendedLimitInformation{}); got != 144 {
			t.Fatalf("sizeof(jobObjectExtendedLimitInformation) = %d, want 144", got)
		}
	}
}

func TestWindowsDecodeCodePageGBK(t *testing.T) {
	// Exact GBK bytes observed in audit T27: "扬声器" -> D1 EF C9 F9 C6 F7.
	gbkLine := append([]byte("OpenAL Soft on "), 0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7)
	gbkLine = append(gbkLine, []byte(" (Realtek(R) Audio)")...)

	got, ok := decodeCodePage(936, gbkLine, true)
	if !ok {
		t.Fatal("decodeCodePage(936) returned ok=false")
	}
	want := "OpenAL Soft on 扬声器 (Realtek(R) Audio)"
	if got != want {
		t.Errorf("decodeCodePage(936):\n got: %q\nwant: %q", got, want)
	}
}
