//go:build windows

package launch

import (
	"os/exec"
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

func killPIDForCleanup(pid int) {
	if pid <= 0 {
		return
	}
	h, err := syscall.OpenProcess(processTerminate, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	_ = syscall.TerminateProcess(h, 1)
}

func countOpenFDs(*testing.T) (int, bool) {
	return 0, false
}

func TestWindowsStructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(jobObjectExtendedLimitInformation{}); got != 144 {
			t.Fatalf("sizeof(jobObjectExtendedLimitInformation) = %d, want 144", got)
		}
	}
	if got := unsafe.Sizeof(threadEntry32{}); got != 28 {
		t.Fatalf("sizeof(threadEntry32) = %d, want 28", got)
	}
}

// TestConfigureProcessCmdShowsGameWindow guards #47: HideWindow passes SW_HIDE
// to the game and hides LWJGL 2 windows; CREATE_NO_WINDOW alone keeps the
// console away, and CREATE_SUSPENDED is needed for the Job Object.
func TestConfigureProcessCmdShowsGameWindow(t *testing.T) {
	cmd := &exec.Cmd{Path: "javaw.exe"}
	configureProcessCmd(cmd)
	attr := cmd.SysProcAttr
	if attr == nil {
		t.Fatal("configureProcessCmd left SysProcAttr nil")
	}
	if attr.HideWindow {
		t.Error("HideWindow = true: it passes SW_HIDE to the game and hides LWJGL 2 windows (#47)")
	}
	for _, flag := range []struct {
		name string
		bit  uint32
	}{
		{"CREATE_NO_WINDOW", createNoWindow},
		{"CREATE_SUSPENDED", createSuspended},
	} {
		if attr.CreationFlags&flag.bit == 0 {
			t.Errorf("CreationFlags = %#x, missing %s", attr.CreationFlags, flag.name)
		}
	}
}

func TestWindowsDecodeCodePageGBKAndMixedUTF8(t *testing.T) {
	// Exact GBK bytes observed in audit T27: "扬声器" -> D1 EF C9 F9 C6 F7.
	gbkSpeaker := []byte{0xd1, 0xef, 0xc9, 0xf9, 0xc6, 0xf7}
	gbkYiSpeaker := append([]byte{0xd2, 0xbb}, gbkSpeaker...)  // "一扬声器"
	gbkMaoSpeaker := append([]byte{0xc3, 0xab}, gbkSpeaker...) // "毛扬声器" (C3 AB overlaps 2-byte UTF-8 'ë')
	gbkTrailASCII := []byte{0x81, 0x41}                        // "丄" (U+4E04, trail byte 'A' = 0x41)

	decoder := windowsLogDecoder(936, 936)

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{
			name: "pure T27 GBK line",
			raw:  append(append([]byte("OpenAL Soft on "), gbkSpeaker...), []byte(" (Realtek(R) Audio)")...),
			want: "OpenAL Soft on 扬声器 (Realtek(R) Audio)",
		},
		{
			name: "UTF-8 正常 plus space plus GBK 扬声器 (CP936 accepts whole line)",
			raw:  append([]byte("正常 "), gbkSpeaker...),
			want: "正常 扬声器",
		},
		{
			name: "UTF-8 正常 adjacent to GBK 扬声器",
			raw:  append([]byte("正常"), gbkSpeaker...),
			want: "正常扬声器",
		},
		{
			name: "GBK 扬声器 adjacent to UTF-8 正常",
			raw:  append(append([]byte(nil), gbkSpeaker...), []byte("正常")...),
			want: "扬声器正常",
		},
		{
			name: "GBK 一扬声器 (D2 BB overlaps 2-byte UTF-8)",
			raw:  gbkYiSpeaker,
			want: "一扬声器",
		},
		{
			name: "GBK 毛扬声器 (C3 AB overlaps 2-byte UTF-8 without Latin context)",
			raw:  gbkMaoSpeaker,
			want: "毛扬声器",
		},
		{
			name: "UTF-8 café adjacent to GBK 扬声器",
			raw:  append([]byte("café"), gbkSpeaker...),
			want: "café扬声器",
		},
		{
			name: "GBK 扬声器 adjacent to UTF-8 élan",
			raw:  append(append([]byte(nil), gbkSpeaker...), []byte("élan")...),
			want: "扬声器élan",
		},
		{
			name: "GBK 扬声器 + UTF-8 正常 + GBK 扬声器",
			raw:  append(append(append([]byte(nil), gbkSpeaker...), []byte("正常")...), gbkSpeaker...),
			want: "扬声器正常扬声器",
		},
		{
			name: "GBK 扬声器 + UTF-8 中Main",
			raw:  append(append([]byte(nil), gbkSpeaker...), []byte("中Main")...),
			want: "扬声器中Main",
		},
		{
			name: "GBK char with ASCII trail byte 0x41 (丄)",
			raw:  append(append([]byte(nil), gbkTrailASCII...), []byte(" test")...),
			want: "丄 test",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decoder.decodeLine(tc.raw); got != tc.want {
				t.Errorf("decodeLine:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestWindowsDecodeUTF8AfterSingleByteCodePage(t *testing.T) {
	// ACP takes precedence over an OEM lead byte when it can decode the
	// byte on its own. CP936 treats 0xE9 as a lead byte, while CP1252 has é.
	decoder := windowsLogDecoder(1252, 936)
	raw := []byte("caf\xe9中Main")
	if got := decoder.decodeLine(raw); got != "café中Main" {
		t.Errorf("decodeLine = %q, want %q", got, "café中Main")
	}
}
